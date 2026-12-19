package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	pluginEvents = 50 * time.Millisecond   // between two of a plugin, or it could fill its client's queue
	pluginsEnd   = 4500 * time.Millisecond // a plugin.Host takes up to 4 s, and takeLock waits for 5
	maxBadge     = 20                      // columns
)

var (
	actionLimit = wire.ActionLimit // for the result of an action
	actionIdle  = 5 * time.Minute  // before a plugin's own process for actions ends
)

// plugins is what all open sidecars share of the plugins.
type plugins struct {
	paths   paths.Paths
	binary  string // ours, which has the built-in ones
	log     *slog.Logger
	running sync.WaitGroup  // the processes, which can outlast their sidecar by some seconds
	floats  *floats         // nil in some tests
	daemon  context.Context // ends the processes for actions; nil in tests without them

	mu       sync.Mutex
	enabled  []string // in the order of their tabs
	sidecars map[*pluginTabs]bool
	actions  map[string]*actionProcess // by the plugin's name
}

// actionProcess runs a plugin for actions while no sidecar runs it.
type actionProcess struct {
	host   *plugin.Host
	end    context.CancelFunc
	busy   int // calls that wait for it
	rested int // times that busy came down to 0, so an older timer leaves it
}

func newPlugins(p paths.Paths, binary string, log *slog.Logger) *plugins {
	return &plugins{paths: p, binary: binary, log: log, sidecars: map[*pluginTabs]bool{}, actions: map[string]*actionProcess{}}
}

// enable takes the setting, also an unchanged one.
func (p *plugins) enable(names []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if slices.Equal(names, p.enabled) {
		return
	}
	p.enabled = names
	for t := range p.sidecars {
		t.enable(names)
	}
	for name, a := range p.actions {
		if !slices.Contains(names, name) {
			p.endActionsLocked(name, a)
		}
	}
}

// call runs an action in a process of an open sidecar, else in one of its own.
func (p *plugins) call(ctx context.Context, c wire.PluginCall) (json.RawMessage, error) {
	found, err := plugin.Find(p.binary, p.paths.Plugins(), c.Plugin)
	if err == nil {
		err = found.CheckCall(c.Action, c.Args)
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, actionLimit, fmt.Errorf("the plugin %q didn't answer within %v. %s", c.Plugin, actionLimit, plugin.MayBeDone))
	defer cancel()
	hosts, err := p.sidecarHosts(c.Plugin)
	if err != nil {
		return nil, err
	}
	for _, host := range hosts {
		if result, err := host.Call(ctx, c.Action, c.Args); !errors.Is(err, plugin.ErrNotTaken) {
			return result, err
		}
	}
	a, err := p.startActions(found)
	if err != nil {
		return nil, err
	}
	defer p.rest(c.Plugin, a)
	return a.host.Call(ctx, c.Action, c.Args)
}

func (p *plugins) isOnLocked(name string) error {
	if !slices.Contains(p.enabled, name) {
		return fmt.Errorf("the plugin %q is off, so its actions can't be called", name)
	}
	return nil
}

// sidecarHosts are the processes of the plugin that run in open sidecars.
func (p *plugins) sidecarHosts(name string) ([]*plugin.Host, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var hosts []*plugin.Host
	for t := range p.sidecars {
		t.mu.Lock()
		// Only one that runs: a host that never starts, as its tab is behind, would keep the call.
		if tab := t.tab(name); tab != nil && tab.end != nil {
			hosts = append(hosts, tab.host)
		}
		t.mu.Unlock()
	}
	return hosts, p.isOnLocked(name)
}

// startActions starts the plugin's own process when it has none.
func (p *plugins) startActions(found plugin.Plugin) (*actionProcess, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.isOnLocked(found.Name); err != nil { // it may have been turned off meanwhile
		return nil, err
	}
	a := p.actions[found.Name]
	if a == nil {
		ctx, end := context.WithCancel(p.daemon)
		a = &actionProcess{end: end}
		// After a crash the next call starts a new one. The host would wait for a
		// tab to be shown after the last of its restarts.
		a.host = plugin.NewHost(found, p.paths.PluginData(found.Name), p.log.With("for", "actions"),
			func(plugin.Message) {},
			func(string, bool) { p.ended(found.Name, a) })
		p.actions[found.Name] = a
		p.running.Go(func() { a.host.Run(ctx) })
	}
	a.busy++
	return a, nil
}

// rest ends the process after actionIdle without a call.
func (p *plugins) rest(name string, a *actionProcess) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if a.busy--; a.busy > 0 {
		return
	}
	a.rested++
	rested := a.rested
	time.AfterFunc(actionIdle, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if a.busy == 0 && a.rested == rested {
			p.endActionsLocked(name, a)
		}
	})
}

func (p *plugins) ended(name string, a *actionProcess) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.endActionsLocked(name, a)
}

func (p *plugins) endActionsLocked(name string, a *actionProcess) {
	if p.actions[name] == a {
		delete(p.actions, name)
	}
	a.end()
}

// open is for a new sidecar, until close. send gets its events and must not wait,
// and follower is woken when pluginTabs.follow has something to do.
func (p *plugins) open(block string, send func(event string, data json.RawMessage), follower chan struct{}) *pluginTabs {
	t := &pluginTabs{
		shared: p, block: block, log: p.log.With("pane", block), send: send,
		follower: follower, woken: make(chan struct{}, 1),
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	t.enable(p.enabled)
	t.changed = false // the client asks for the first list
	p.sidecars[t] = true
	return t
}

func (p *plugins) close(t *pluginTabs) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.sidecars, t)
}

// handlePlugins adds the methods for a sidecar's plugins, and for their actions.
func handlePlugins(s *server, current *settings) {
	handlePlugin(s, wire.MethodPluginShow, (*pluginTabs).show)
	handlePlugin(s, wire.MethodPluginKey, (*pluginTabs).key)
	handlePlugin(s, wire.MethodPluginClick, (*pluginTabs).click)
	handlePlugin(s, wire.MethodPluginInput, (*pluginTabs).input)
	s.handle(wire.MethodPluginCall, func(ctx context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var c wire.PluginCall
		if json.Unmarshal(params, &c) != nil || c.Plugin == "" || c.Action == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: wire.MethodPluginCall + " needs a plugin and an action"}
		}
		current.load() // so a plugin that was just turned off doesn't run
		result, err := current.plugins.call(ctx, c)
		switch {
		case err == nil:
			return result, nil
		case ctx.Err() != nil:
			return nil, &wire.Error{Code: "stopping", Message: "the daemon is stopping"}
		}
		return nil, &wire.Error{Code: wire.CodeFailed, Message: ui.Clean(err.Error())}
	})
}

func handlePlugin[P any](s *server, method string, do func(*pluginTabs, P)) {
	s.handleInOrder(method, func(_ context.Context, c *client, params json.RawMessage) (any, *wire.Error) {
		var p P
		if json.Unmarshal(params, &p) != nil || c.follower == nil {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: method + " needs its params, after " + wire.MethodSessionFollow}
		}
		do(c.follower.plugins, p)
		return nil, nil
	})
}

// pluginTabs are the plugins of one open sidecar. Nothing in here waits while it
// holds mu, since the plugins' processes wait for it.
type pluginTabs struct {
	shared   *plugins
	block    string // the sidecar's pane
	log      *slog.Logger
	send     func(event string, data json.RawMessage)
	follower chan struct{}
	woken    chan struct{} // there is something to send
	info     *tabInfo      // of the sidecar's tab; nil without a follower

	mu      sync.Mutex
	tabs    []*pluginTab
	changed bool           // the list of tabs, since it was sent
	shown   string         // a name, or empty for Session
	active  bool           // the sidecar's tab in Rex isn't behind another one
	context plugin.Context // the last one for the plugins
	tabData *plugin.Tab    // the last one for the plugins, nil before the first
	toOpen  []pluginOpen

	opening sync.Mutex // held while a float opens, without mu
}

// pluginOpen is a wish of a plugin, with what was known when it came.
type pluginOpen struct {
	tab *pluginTab
	plugin.Open
	context plugin.Context
	data    string // the plugin's folder
}

type pluginTab struct {
	wire.PluginTab
	host     *plugin.Host       // nil before the tab is shown
	end      context.CancelFunc // nil until the host runs
	needsTab bool               // its plugin has the need "tab"
	size     plugin.Resize
	visible  bool
	pending  map[string]any // the data of events to send, by their name
}

func (t *pluginTabs) enable(names []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	old := t.tabs
	t.tabs = nil
	for _, name := range names {
		i := slices.IndexFunc(old, func(tab *pluginTab) bool { return tab.Name == name })
		if i >= 0 {
			t.tabs = append(t.tabs, old[i])
			continue
		}
		tab := &pluginTab{PluginTab: wire.PluginTab{Name: name}, pending: map[string]any{}}
		if p, ok := t.load(tab); ok && p.Place == "pane" { // its strip runs it
			continue
		}
		t.tabs = append(t.tabs, tab)
	}
	for _, tab := range old {
		if tab.end != nil && !slices.Contains(t.tabs, tab) {
			tab.end()
		}
	}
	if t.tab(t.shown) == nil {
		t.shown = ""
	}
	t.listChanged()
}

// load reads the plugin again, as it may have been installed since.
func (t *pluginTabs) load(tab *pluginTab) (p plugin.Plugin, ok bool) {
	p, err := plugin.Find(t.shared.binary, t.shared.paths.Plugins(), tab.Name)
	next := wire.PluginTab{Name: tab.Name, Title: p.Title}
	if err != nil {
		next = wire.PluginTab{Name: tab.Name, Title: tab.Name, Error: ui.Clean(err.Error()), Stopped: true}
	}
	if next != tab.PluginTab {
		tab.PluginTab = next
		t.listChanged()
	}
	return p, err == nil
}

// tab is nil for Session and for a plugin that is off.
func (t *pluginTabs) tab(name string) *pluginTab {
	for _, tab := range t.tabs {
		if tab.Name == name {
			return tab
		}
	}
	return nil
}

func (t *pluginTabs) show(p wire.PluginShow) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.shown = ""
	if tab := t.tab(p.Plugin); tab != nil {
		t.shown = p.Plugin
		if tab.host == nil {
			found, ok := t.load(tab)
			switch {
			case ok && found.Place == "pane": // installed since it was turned on: its strip runs it
				t.tabs = slices.DeleteFunc(t.tabs, func(other *pluginTab) bool { return other == tab })
				t.shown = ""
				t.listChanged()
			case ok:
				tab.host = t.newHost(tab, found)
			}
		}
		if size := (plugin.Resize{Cols: p.Cols, Rows: p.Rows}); tab.host != nil && size != tab.size {
			tab.size = size
			tab.host.Send(size)
		}
	}
	t.tellVisible()
	wake(t.follower)
}

func (t *pluginTabs) newHost(tab *pluginTab, p plugin.Plugin) *plugin.Host {
	host := plugin.NewHost(p, t.shared.paths.PluginData(p.Name), t.log,
		func(m plugin.Message) { t.received(tab, m) },
		func(text string, final bool) { t.crashed(tab, text, final) })
	host.Send(t.context)
	if tab.needsTab = slices.Contains(p.Needs, "tab"); tab.needsTab && t.tabData != nil {
		host.Send(*t.tabData)
	}
	return host
}

func (t *pluginTabs) tellVisible() {
	for _, tab := range t.tabs {
		visible := t.active && tab.Name == t.shown
		if tab.host == nil || visible == tab.visible {
			continue
		}
		tab.visible = visible
		tab.host.Send(plugin.Visible{Visible: visible})
		if visible && tab.Stopped { // that starts it
			tab.Stopped = false
			t.listChanged()
		}
	}
}

// key gives the key back when no process can take it.
func (t *pluginTabs) key(k plugin.Key) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tab := t.tab(t.shown); tab != nil && (tab.host == nil || !tab.host.Send(k)) {
		t.unused(tab, k.Key)
	}
}

func (t *pluginTabs) click(c plugin.Click) { t.toShown(c) }

func (t *pluginTabs) input(i plugin.Input) { t.toShown(i) }

func (t *pluginTabs) toShown(m plugin.Message) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tab := t.tab(t.shown)
	if tab == nil || tab.host == nil {
		return
	}
	tab.host.Send(m)
}

// used tells whether any plugin needs a context.
func (t *pluginTabs) used() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.ContainsFunc(t.tabs, func(tab *pluginTab) bool { return tab.host != nil })
}

// needsTab tells whether a running plugin needs the tab's data.
func (t *pluginTabs) needsTab() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.ContainsFunc(t.tabs, func(tab *pluginTab) bool { return tab.host != nil && tab.needsTab })
}

// follow takes what the follower knows: whether the sidecar can be seen, and the
// context and the tab's data, each nil while that isn't known. A plugin starts
// here, until ctx ends.
func (t *pluginTabs) follow(ctx context.Context, active bool, c *plugin.Context, data *plugin.Tab) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c != nil && !reflect.DeepEqual(*c, t.context) {
		t.context = *c
		for _, tab := range t.tabs {
			if tab.host != nil {
				tab.host.Send(*c)
			}
		}
	}
	if data != nil && (t.tabData == nil || !reflect.DeepEqual(*data, *t.tabData)) {
		t.tabData = data
		for _, tab := range t.tabs {
			if tab.host != nil && tab.needsTab {
				tab.host.Send(*data)
			}
		}
	}
	t.active = active
	t.tellVisible()
	for _, tab := range t.tabs {
		if tab.visible && tab.end == nil && c != nil {
			var running context.Context
			running, tab.end = context.WithCancel(ctx)
			t.shared.running.Go(func() { tab.host.Run(running) })
		}
	}
}

func (t *pluginTabs) received(tab *pluginTab, m plugin.Message) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch m := m.(type) {
	case plugin.Render:
		problem := ""
		if data, _ := json.Marshal(m); len(data) <= snapshotLimit { // text and numbers can't fail
			t.later(tab, wire.EventPluginRender, wire.PluginRender{Plugin: tab.Name, Render: data})
		} else {
			problem = "this plugin has too much to show"
		}
		if problem != tab.Error {
			tab.Error, tab.Stopped = problem, false
			t.listChanged()
		}
	case plugin.Badge:
		if badge := ui.Clip(m.Text, maxBadge); badge != tab.Badge {
			tab.Badge = badge
			t.listChanged()
		}
	case plugin.Unused:
		t.unused(tab, m.Key)
	case plugin.AskInput:
		t.later(tab, wire.EventPluginAsk, wire.PluginAsk{
			Plugin: tab.Name, Question: &wire.PluginQuestion{ID: m.ID, Title: m.Title, Value: m.Value},
		})
	case plugin.Notify:
		t.later(tab, wire.EventPluginNotice, wire.PluginNotice{Plugin: tab.Name, Text: m.Text})
	case plugin.Open:
		t.open(tab, m)
	case plugin.Focus:
		if t.info != nil {
			t.shared.running.Go(func() {
				if err := t.info.focus(context.Background(), t.block, m.Block); err != nil {
					t.log.Warn("pane not focused", "plugin", tab.Name, "pane", m.Block, "err", err)
				}
			})
		}
	}
}

// open shows a file or a diff for a plugin. It holds mu, so it must not wait.
func (t *pluginTabs) open(tab *pluginTab, o plugin.Open) {
	t.toOpen = append(t.toOpen, pluginOpen{tab, o, t.context, t.shared.paths.PluginData(tab.Name)})
	if len(t.toOpen) == 1 {
		t.shared.running.Go(t.openLast)
	}
}

// openLast skips all but the last, as each would replace the one before.
func (t *pluginTabs) openLast() {
	t.opening.Lock()
	defer t.opening.Unlock()
	t.mu.Lock()
	all := t.toOpen
	t.toOpen = nil
	t.mu.Unlock()

	last := len(all) - 1
	p, err := all[last].float()
	if err == nil {
		p.pane = t.block
		err = t.shared.floats.open(p)
	}
	for _, o := range all[:last] {
		if p, err := o.float(); err == nil {
			t.shared.floats.discard(p)
		}
	}
	if err != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		tab := all[last].tab
		t.later(tab, wire.EventPluginNotice, wire.PluginNotice{Plugin: tab.Name, Text: ui.Clean(err.Error())})
	}
}

func (o pluginOpen) float() (float, error) { return pluginFloat(o.Open, o.context, o.data) }

func (t *pluginTabs) crashed(tab *pluginTab, text string, final bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tab.Error, tab.Stopped, tab.Badge = text, final, ""
	t.listChanged()
	t.later(tab, wire.EventPluginAsk, wire.PluginAsk{Plugin: tab.Name})
}

func (t *pluginTabs) unused(tab *pluginTab, key string) {
	before, _ := tab.pending[wire.EventPluginUnused].(wire.PluginUnused)
	t.later(tab, wire.EventPluginUnused, wire.PluginUnused{Plugin: tab.Name, Keys: append(before.Keys, key)})
}

// later sends an event in place of one with the same name that still waits.
func (t *pluginTabs) later(tab *pluginTab, event string, data any) {
	tab.pending[event] = data
	wake(t.woken)
}

func (t *pluginTabs) listChanged() {
	t.changed = true
	wake(t.woken)
}

func (t *pluginTabs) list() wire.PluginTabs {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.listLocked()
}

func (t *pluginTabs) listLocked() wire.PluginTabs {
	list := wire.PluginTabs{Plugins: []wire.PluginTab{}}
	for _, tab := range t.tabs {
		list.Plugins = append(list.Plugins, tab.PluginTab)
	}
	return list
}

// run sends the events until ctx ends.
func (t *pluginTabs) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.woken:
		}
		for _, e := range t.take() {
			data, err := json.Marshal(e.data)
			if err != nil {
				t.log.Error("event not sent", "event", e.name, "err", err)
				continue
			}
			t.send(e.name, data)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pluginEvents):
		}
	}
}

type pluginEvent struct {
	name string
	data any
}

// take gives what waits, with the list of tabs before all that is about one.
func (t *pluginTabs) take() []pluginEvent {
	t.mu.Lock()
	defer t.mu.Unlock()
	var events []pluginEvent
	if t.changed {
		t.changed = false
		events = append(events, pluginEvent{wire.EventPluginTabs, t.listLocked()})
	}
	for _, tab := range t.tabs {
		for name, data := range tab.pending {
			events = append(events, pluginEvent{name, data})
		}
		clear(tab.pending)
	}
	return events
}

// turnFiles are the files that a turn changed, in the order of their first
// change. The agent runs in cwd, and a patch names them as seen from root.
func turnFiles(turn transcript.Turn, cwd, root string) []plugin.TurnFile {
	files := make([]plugin.TurnFile, 0, len(turn.Order))
	for _, path := range turn.Order {
		edit := turn.Files[path]
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		file := plugin.TurnFile{
			Path: path, Status: "M", Added: edit.Added, Removed: edit.Removed,
			Cut: edit.Cut || len(edit.Hunks) == 0, // not every agent tells what it changed
		}
		switch {
		case edit.Deleted:
			file.Status = "D"
		case edit.Created:
			file.Status = "A"
		}
		if len(edit.Hunks) > 0 {
			file.Patch = turnPatch(transcript.ShortPath(path, root), edit.Hunks)
		}
		files = append(files, file)
	}
	return files
}

func turnPatch(name string, hunks []transcript.Hunk) string {
	var b strings.Builder
	// Without the first line, delta takes a/ and b/ for two names, as a rename.
	fmt.Fprintf(&b, "diff --git a/%[1]s b/%[1]s\n--- a/%[1]s\n+++ b/%[1]s\n", name)
	for _, h := range hunks {
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
		for _, line := range h.Lines {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
