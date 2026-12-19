package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// stripAbove is the share of the tab that the panes above a strip keep, as in 1.x.
const stripAbove = 0.912

// strips opens a strip along the bottom of each tab with an agent for every
// enabled pane plugin, and closes it with the tab's last agent. As with the
// sidecars, only panes that ui.json lists are ever closed or resized, and a tab
// with another program's pane of the strip's label, as 1.x's crab pond, gets none.
type strips struct {
	model    *model
	settings *settings
	ui       *uiState
	opener   *opener
	log      *slog.Logger
	home     string
	every    time.Duration
	woken    chan struct{}

	find      func(name string) (plugin.Plugin, error)
	connected func(block string) bool // a pane's program to this daemon
	hosts     *stripHosts

	// The sidecars' one, held for a whole update or toggle, so that each sees the
	// other's new pane: a strip opened beside a stale anchor wouldn't span the tab.
	mu       *sync.Mutex
	instance string                 // Rex's
	tries    map[string]int         // by stripKey of a tab with an agent; none are left once it's decided
	lost     map[string]lostSidecar // by stripKey
	auto     map[string]bool        // our strips that opened without a toggle
	shapes   map[string]string      // the panes of each strip's tab when it was last sized
	failures map[string]string      // the logged ones, by the message
}

// stripKey names a plugin's strip in a tab. A plugin's name has no colon.
func stripKey(plugin, tab string) string { return plugin + ":" + tab }

func stripTab(key string) string {
	_, tab, _ := strings.Cut(key, ":")
	return tab
}

func stripPlugin(key string) string {
	name, _, _ := strings.Cut(key, ":")
	return name
}

// newStrips gets the channel that is also woken when the model's status changes,
// as newSidecars does.
func newStrips(side *sidecars, binary string, p paths.Paths, woken chan struct{}) *strips {
	m, ui := side.model, side.ui
	find := func(name string) (plugin.Plugin, error) { return plugin.Find(binary, p.Plugins(), name) }
	return &strips{
		model: m, settings: side.settings, ui: ui, opener: newOpener(nil, binary, m.log, ui), log: m.log, home: p.Home,
		every: sidecarEvery, woken: woken, mu: &side.mu, find: find,
		hosts: newStripHosts(m, side.from, ui, p, find, &side.settings.plugins.running, woken),
		lost:  map[string]lostSidecar{}, auto: map[string]bool{}, failures: map[string]string{},
	}
}

// handle adds the strips' methods and those of their panes. ctx is the
// daemon's: what a toggle began goes on when its client leaves, and the strips'
// plugins run until it ends.
func (s *strips) handle(ctx context.Context, to *server) {
	s.hosts.daemon = ctx
	s.hosts.handle(to)
	s.connected = func(block string) bool { return to.paneConnected(block) || s.hosts.attached(block) }
	to.handle(wire.MethodStripToggle, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.StripToggle
		if json.Unmarshal(params, &p) != nil || p.Plugin == "" || p.Tab == "" && p.Block == "" && p.Session == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a plugin, and a tab, a pane or a session are needed"}
		}
		shown, failed := s.toggle(ctx, p)
		if failed != nil {
			return nil, failed
		}
		return wire.SidecarShown{Shown: shown}, nil
	})
	to.handle(wire.MethodPondAutoShow, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.SidecarAutoShow
		if len(params) > 0 && json.Unmarshal(params, &p) != nil {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "on must be true or false"}
		}
		if p.On != nil {
			if err := s.settings.setPondAutoShow(*p.On); err != nil {
				return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
			}
		}
		on := s.settings.load().Pond.AutoShow
		return wire.SidecarAutoShow{On: &on}, nil
	})
}

func (s *strips) run(ctx context.Context) {
	defer s.model.watch(s.woken)()
	for ctx.Err() == nil {
		s.update(ctx)
		select {
		case <-ctx.Done():
		case <-s.woken:
		case <-time.After(s.every):
		}
	}
}

// ready gives the model's agents and our strips, unless Rex isn't connected.
func (s *strips) ready() ([]wire.AgentPane, map[string]uiPane, bool) {
	now := s.model.status()
	if !now.Rex.Connected {
		return nil, nil, false
	}
	if s.opener.rex == nil {
		s.opener.rex = s.model.connection()
	}
	if s.instance != now.Rex.InstanceID || s.tries == nil {
		s.instance, s.tries, s.shapes = now.Rex.InstanceID, map[string]int{}, map[string]string{}
		clear(s.lost)
	}
	ours := map[string]uiPane{}
	for block, p := range s.ui.panes(s.instance) {
		if p.Plugin != "" {
			ours[block] = p
		}
	}
	return now.Agents, ours, true
}

// plugins are the enabled pane plugins, by name.
func (s *strips) plugins(enabled []string) map[string]plugin.Plugin {
	found := map[string]plugin.Plugin{}
	for _, name := range enabled {
		p, err := s.find(name)
		s.note("plugin "+name+" not read", err)
		if err == nil && p.Place == "pane" {
			found[name] = p
		}
	}
	return found
}

func (s *strips) look(ctx context.Context, agents []wire.AgentPane, ours map[string]uiPane, more ...string) sidecarLayout {
	sessions := map[string]bool{}
	for _, id := range more {
		sessions[id] = true
	}
	for _, a := range agents {
		sessions[a.SessionID] = true
	}
	for _, p := range ours {
		sessions[p.Session] = true
	}
	for _, lost := range s.lost {
		sessions[lost.pane.session] = true
	}
	return readTabs(ctx, s.opener, s.model, sessions, s.note)
}

// note logs a failure once, as most things are tried again.
func (s *strips) note(problem string, err error) {
	switch {
	case err == nil:
		delete(s.failures, problem)
	case errors.Is(err, rex.ErrDisconnected) || errors.Is(err, context.Canceled):
	case s.failures[problem] != err.Error():
		s.failures[problem] = err.Error()
		s.log.Warn(problem, "err", err)
	}
}

func (s *strips) update(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.settings.load()
	agents, ours, ok := s.ready()
	if !ok {
		return
	}
	found := s.plugins(current.Plugins)
	s.forgetOff(found)
	if len(found) == 0 && len(ours) == 0 && len(s.lost) == 0 {
		s.hosts.sync(nil)
		return
	}
	l := s.look(ctx, agents, ours)
	waiting := s.findLost(ctx, l, ours)
	inUse := func(tab string) bool { return len(l.tabs[tab].agents) > 0 }
	// The model wakes us once it has caught up.
	empty := func(tab string) bool {
		if _, found := l.tabs[tab]; !found {
			_, agents := s.model.inTab(tab)
			return len(agents) == 0
		}
		return !inUse(tab) && !l.tabs[tab].stale
	}

	open, gone := map[string][]string{}, map[string]string{} // our strips by stripKey
	for block, p := range ours {
		key := stripKey(p.Plugin, p.Tab)
		_, on := found[p.Plugin]
		switch {
		case !l.sessions[p.Session]:
		case !on || empty(p.Tab) && (!p.Stays || !l.has(block)):
			s.note("pane "+block+" not closed", s.close(ctx, p.Session, block))
		case !inUse(p.Tab) && !p.Stays:
		case l.has(block):
			open[key] = append(open[key], block)
			s.setClosed(key, false)
		case inUse(p.Tab):
			gone[key] = block
		}
	}
	for key, block := range gone {
		if len(open[key]) == 0 && !s.ui.stripClosed(s.instance, key) {
			// Its record stays, since Rex can bring back a pane that a person closed.
			s.log.Info("strip closed in its tab", "pane", block)
			s.setClosed(key, true)
		}
	}
	if l.complete {
		for _, key := range s.ui.closedStrips(s.instance) {
			if empty(stripTab(key)) {
				s.setClosed(key, false)
			}
		}
		maps.DeleteFunc(s.tries, func(key string, _ int) bool { return empty(stripTab(key)) })
	}

	known, fresh := s.known(ours), map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(l.tabs)) {
		if !inUse(id) {
			continue
		}
		tab := l.tabs[id]
		for _, name := range slices.Sorted(maps.Keys(found)) {
			key := stripKey(name, id)
			if waiting[key] || s.tries[key] == sidecarTries {
				continue
			}
			// As for a sidecar, this is the tab's one chance.
			if len(open[key]) > 0 || !current.Pond.AutoShow || s.ui.stripClosed(s.instance, key) || foreign(tab, found[name].Title, known) {
				s.tries[key] = sidecarTries
				continue
			}
			block, err := s.open(ctx, id, tab, found[name], false)
			s.note("no strip opened in "+id, err)
			if err == nil {
				s.auto[block], ours[block], fresh[block] = true, uiPane{Session: tab.session, Tab: id, Plugin: name}, true
			}
			if refused(err, rex.CodeNotFound) || errors.Is(err, rex.ErrDisconnected) {
				s.tries[key]++ // another pane that opened at once can have replaced the anchor
			} else {
				s.tries[key] = sidecarTries
			}
		}
	}
	s.resize(ctx, l, ours, open)
	s.keepHosts(l, fresh)
}

// forgetOff drops what was decided for the strips of plugins that are off, so
// that one turned on again starts afresh, as the tabs it was decided for may
// have had their last agent meanwhile.
func (s *strips) forgetOff(found map[string]plugin.Plugin) {
	off := func(key string) bool { _, on := found[stripPlugin(key)]; return !on }
	maps.DeleteFunc(s.tries, func(key string, _ int) bool { return off(key) })
	for _, key := range s.ui.closedStrips(s.instance) {
		if off(key) {
			s.setClosed(key, false)
		}
	}
}

// keepHosts runs the plugins of the strips that Rex shows or that just opened,
// and of those in a session that couldn't be read, and ends the others.
func (s *strips) keepHosts(l sidecarLayout, fresh map[string]bool) {
	want := map[string]string{}
	for block, p := range s.ui.panes(s.instance) {
		if p.Plugin != "" && (l.has(block) || fresh[block] || !l.sessions[p.Session] && s.hosts.has(block)) {
			want[block] = p.Plugin
		}
	}
	s.hosts.sync(want)
}

// known are our strips, and our panes in the Rex server before, which the
// sidecars close once Rex has brought them back.
func (s *strips) known(ours map[string]uiPane) map[string]uiPane {
	known := map[string]uiPane{}
	maps.Copy(known, s.ui.earlierPanes(s.instance))
	maps.Copy(known, ours)
	return known
}

// foreign tells whether the tab has a pane with the label that isn't known.
func foreign(tab sidecarTab, label string, known map[string]uiPane) bool {
	for _, layer := range tab.window.Layers {
		for _, b := range layer.Blocks {
			if _, own := known[b.BlockID]; !own && b.Label == label {
				return true
			}
		}
	}
	return false
}

// findLost takes over the strips that Rex opened without our getting to know, as
// the sidecars' findLost does.
func (s *strips) findLost(ctx context.Context, l sidecarLayout, ours map[string]uiPane) (waiting map[string]bool) {
	waiting = map[string]bool{}
	for key, lost := range s.lost {
		tab, found := l.tabs[lost.pane.tab]
		if !found && l.sessions[lost.pane.session] {
			delete(s.lost, key)
			continue
		}
		waiting[key] = time.Now().Before(lost.until)
		for _, layer := range tab.window.Layers {
			for _, b := range layer.Blocks {
				if _, known := ours[b.BlockID]; known || b.Label != lost.pane.label {
					continue
				}
				if s.connected(b.BlockID) {
					s.log.Info("found the strip that got no answer", "pane", b.BlockID)
					s.opener.own(ctx, lost.pane, b.BlockID)
					ours[b.BlockID] = uiPane{
						Session: tab.session, Tab: lost.pane.tab, Label: b.Label, Plugin: lost.pane.strip, Stays: lost.pane.stays,
					}
					s.auto[b.BlockID] = true
				}
			}
		}
	}
	return waiting
}

// resize sets a strip's share again once Rex.app has evened out its tab after a
// pane came or went. A height that the user dragged stays until then, also one
// from before this daemon.
func (s *strips) resize(ctx context.Context, l sidecarLayout, ours map[string]uiPane, open map[string][]string) {
	maps.DeleteFunc(s.shapes, func(block, _ string) bool { _, found := ours[block]; return !found })
	for _, blocks := range open {
		for _, block := range blocks {
			tab := l.tabs[ours[block].Tab]
			shape := tiledPanes(tab.window)
			before, known := s.shapes[block]
			s.shapes[block] = shape
			above := neighbour(tab.window, rex.SplitVertical, block)
			if above == "" {
				continue
			}
			// A strip with too few rows gets a larger share, which a re-balance keeps.
			if due := s.hosts.takeShareDue(block); !due && (!known || before == shape) {
				continue
			}
			p := openPane{session: tab.session, direction: rex.SplitVertical, beside: above, share: func() float64 { return s.hosts.share(block) }}
			go s.opener.settleShare(ctx, p, block)
		}
	}
}

// stripShare is what a strip leaves to the panes above it.
func stripShare() float64 { return stripAbove }

// tiledPanes lists the panes of the tab's tiled layer.
func tiledPanes(w rex.Window) string {
	var blocks []string
	for _, l := range w.Layers {
		if l.Kind == rex.LayerTiled {
			for _, b := range l.Blocks {
				blocks = append(blocks, b.BlockID)
			}
		}
	}
	return strings.Join(blocks, " ")
}

// firstPane is the first pane of the tab's tiled layer, which a strip opened
// below the whole layer is sized against.
func firstPane(w rex.Window) string {
	for _, l := range w.Layers {
		if l.Kind != rex.LayerTiled || l.Layout == nil {
			continue
		}
		n := l.Layout
		for n.Split != nil && n.Split.Before != nil {
			n = n.Split.Before
		}
		return n.BlockID
	}
	return ""
}

// aboveStrips is the top of the tab's tiled layer without our strips at its
// bottom, so that a pane opened beside it leaves them the whole width.
func aboveStrips(w rex.Window, ours map[string]uiPane) string {
	for _, l := range w.Layers {
		if l.Kind != rex.LayerTiled || l.Layout == nil {
			continue
		}
		n := l.Layout
		for n.Split != nil && n.Split.Direction == rex.SplitVertical && n.Split.Before != nil && n.Split.After != nil &&
			ours[n.Split.After.BlockID].Plugin != "" {
			n = n.Split.Before
		}
		if n.Split != nil {
			return n.Split.SplitID
		}
		return n.BlockID
	}
	return ""
}

func (s *strips) open(ctx context.Context, id string, tab sidecarTab, p plugin.Plugin, stays bool) (string, error) {
	anchor := tab.window.Top()
	if anchor == "" { // the opener would make it a float
		return "", errors.New("the tab has no layout")
	}
	pane := openPane{
		instance: s.instance, session: tab.session, tab: id, label: p.Title, folder: s.home,
		args: []string{"pane", "plugin", p.Name}, anchor: anchor, direction: rex.SplitVertical,
		beside: firstPane(tab.window), share: stripShare, strip: p.Name, stays: stays,
	}
	key := stripKey(p.Name, id)
	block, err := s.opener.open(ctx, pane)
	switch {
	case err == nil:
		s.setClosed(key, false)
		s.hosts.start(block, p.Name)
	case unanswered(err):
		s.lost[key] = lostSidecar{pane: pane, until: time.Now().Add(sidecarWait)}
	}
	return block, err
}

// close is only for a pane that ui.json lists. It also ends one that Rex keeps
// for an undo.
func (s *strips) close(ctx context.Context, session, block string) error {
	err := s.opener.call(ctx, "block.close", map[string]any{"session_id": session, "block_id": block}, nil)
	if err != nil && !refused(err, rex.CodeNotFound, rex.CodeSessionNotFound) {
		return err
	}
	delete(s.auto, block)
	s.hosts.stop(block)
	s.note("ui.json not saved", s.ui.removePane(s.instance, block))
	return nil
}

func (s *strips) setClosed(key string, closed bool) {
	s.note("ui.json not saved", s.ui.setStripClosed(s.instance, key, closed))
}

// tabWith is the tab with the pane, or empty.
func (l sidecarLayout) tabWith(block string) string {
	for id, tab := range l.tabs {
		for _, layer := range tab.window.Layers {
			for _, b := range layer.Blocks {
				if b.BlockID == block {
					return id
				}
			}
		}
	}
	return ""
}

// toggle tells whether the tab has the plugin's strip now. It reads every session,
// as a tab without an agent may be in one that nothing else names.
func (s *strips) toggle(ctx context.Context, p wire.StripToggle) (bool, *wire.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	agents, ours, ok := s.ready()
	if !ok {
		return false, &wire.Error{Code: wire.CodeNoAgent, Message: "the daemon isn't connected to Rex"}
	}
	found, on := s.plugins(s.settings.load().Plugins)[p.Plugin]
	if !on {
		return false, &wire.Error{Code: wire.CodeFailed, Message: fmt.Sprintf("the plugin %q is off or has no strip", p.Plugin)}
	}
	var list struct {
		Sessions []rex.Session `json:"sessions"`
	}
	if err := s.opener.call(ctx, "session.list", nil, &list); err != nil {
		return false, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
	}
	var sessions []string
	for _, session := range list.Sessions {
		sessions = append(sessions, session.SessionID)
	}
	l := s.look(ctx, agents, ours, sessions...)
	id := cmp.Or(p.Tab, l.tabWith(p.Block), l.active[p.Session])
	tab, known := l.tabs[id]
	switch {
	case !known && !l.complete:
		return false, &wire.Error{Code: wire.CodeFailed, Message: "Rex didn't show its tabs, try again"}
	case !known:
		return false, &wire.Error{Code: wire.CodeFailed, Message: "Rex has no such tab"}
	case tab.dashboard:
		return false, &wire.Error{Code: wire.CodeFailed, Message: "the Agent Dashboard's tab has no strip"}
	}
	key := stripKey(p.Plugin, id)
	waiting := s.findLost(ctx, l, ours)

	for block, pane := range ours {
		if p.Started && stripKey(pane.Plugin, pane.Tab) == key && l.has(block) && s.auto[block] {
			return true, nil
		}
	}

	// A pane that the user closed goes for good, or an undo would bring a second one.
	shown := false
	for block, pane := range ours {
		if stripKey(pane.Plugin, pane.Tab) != key {
			continue
		}
		if err := s.close(ctx, pane.Session, block); err != nil {
			return false, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
		shown = shown || l.has(block)
	}
	switch {
	case shown:
		s.setClosed(key, true)
	case waiting[key]:
		return false, &wire.Error{Code: wire.CodeFailed, Message: "a strip is just opening here, try again"}
	case foreign(tab, found.Title, s.known(ours)):
		return false, &wire.Error{Code: wire.CodeFailed, Message: fmt.Sprintf("another program's %q pane is in this tab", found.Title)}
	default:
		if _, err := s.open(ctx, id, tab, found, len(tab.agents) == 0); err != nil {
			return false, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
	}
	s.tries[key] = sidecarTries
	return !shown, nil
}
