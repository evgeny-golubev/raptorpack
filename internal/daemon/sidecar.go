package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	sidecarLabel  = "Sidecar: "
	sidecarFlavor = "dev.raptorpack.sidecar" // the Lua block type of the RaptorPack plugin
	sidecarEvery  = 2 * time.Second          // for changed settings, and an agent's pane that became a float
	sidecarTries  = 2                        // to open one in a tab
	sidecarWait   = 5 * time.Second          // for one whose opening got no answer
)

// sidecars opens one sidecar block in each tab with an agent, and closes it with
// the tab's last one. Only blocks that ui.json lists are ever closed or resized,
// and only the sidecar's flavor makes a block ours.
type sidecars struct {
	model    *model
	from     *sources
	settings *settings
	ui       *uiState
	opener   *opener
	log      *slog.Logger
	home     string
	state    string // the daemon's folder, for the diffs' patch files
	every    time.Duration
	woken    chan struct{}
	recorder chan struct{} // woken when the settings changed. Nil in most tests
	feed     sidecarFeed

	mu       sync.Mutex     // held for a whole update or toggle
	instance string         // Rex's
	widths   map[string]int // what each of our panes has been set to
	tries    map[string]int // by tab with an agent; none are left once it's decided
	lost     map[string]lostSidecar
	auto     map[string]bool   // our panes that opened without a toggle
	failures map[string]string // the logged ones, by the message
	fed      map[string]string // the tab of each sidecar that the feed has
	diffs    map[string]string // the diff split of each sidecar that has one
	answer   string            // the float with a routine's answer, or empty
	done     bool              // closeAll ran, so none opens again
}

// sidecarFeed gives each sidecar block the data of its tab.
type sidecarFeed interface {
	start(block, window string)
	stop(block string)
	refresh() // the settings changed
	pin(sidecar, agent string) bool
	changes(sidecar string) (changes.Data, bool) // those it shows, and false without a feed
}

type noFeed struct{}

func (noFeed) start(string, string)    {}
func (noFeed) stop(string)             {}
func (noFeed) refresh()                {}
func (noFeed) pin(string, string) bool { return false }

func (noFeed) changes(string) (changes.Data, bool) { return changes.Data{}, false }

// sidecarTab is a tab as Rex has it now.
type sidecarTab struct {
	session   string
	window    rex.Window
	agents    []wire.AgentPane // those that a sidecar is for
	stale     bool             // the model has other panes in it, so maybe other agents
	dashboard bool             // the tab has our Dashboard in a split
}

// lostSidecar is a call to open one in a tab that got no answer, so Rex may have
// opened it.
type lostSidecar struct {
	pane  openPane
	width int
	until time.Time // no other is opened before
}

type sidecarLayout struct {
	tabs     map[string]sidecarTab
	labels   map[string]string // by pane
	sessions map[string]bool   // those that could be read
	active   map[string]string // the tab that each of them shows
	complete bool
}

func (l sidecarLayout) has(block string) bool {
	_, found := l.labels[block]
	return found
}

// newSidecars gets the channel that is also woken when the model's status
// changes, as the model wakes its watchers before that.
func newSidecars(m *model, from *sources, current *settings, ui *uiState, binary, home, state string, woken chan struct{}) *sidecars {
	return &sidecars{
		model: m, from: from, settings: current, ui: ui, opener: newOpener(nil, binary, m.log, ui), log: m.log, home: home,
		state: state, every: sidecarEvery, woken: woken, feed: noFeed{}, lost: map[string]lostSidecar{}, auto: map[string]bool{},
		failures: map[string]string{}, fed: map[string]string{}, diffs: map[string]string{},
	}
}

// handle adds the sidecar's methods. ctx is the daemon's: what a toggle began
// goes on when its client leaves.
func (s *sidecars) handle(ctx context.Context, to *server) {
	to.handle(wire.MethodSidecarToggle, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.SidecarToggle
		if json.Unmarshal(params, &p) != nil || p == (wire.SidecarToggle{}) {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a tab, a pane or a session is needed"}
		}
		shown, failed := s.toggle(ctx, p)
		if failed != nil {
			return nil, failed
		}
		return wire.SidecarShown{Shown: shown}, nil
	})
	to.handle(wire.MethodSidecarAutoShow, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.SidecarAutoShow
		if len(params) > 0 && json.Unmarshal(params, &p) != nil {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "on must be true or false"}
		}
		if p.On != nil {
			if err := s.settings.setAutoShow(*p.On); err != nil {
				return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
			}
		}
		on := s.settings.load().Sidecar.AutoShow
		if p.On != nil {
			s.feed.refresh()
		}
		return wire.SidecarAutoShow{On: &on}, nil
	})
	to.handle(wire.MethodSettingsChanged, func(context.Context, wire.Hello, json.RawMessage) (any, *wire.Error) {
		s.settings.load()
		s.feed.refresh()
		wake(s.recorder)
		return nil, nil
	})
	to.handle(wire.MethodSidecarSelect, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.SidecarSelect
		if json.Unmarshal(params, &p) != nil || p.Sidecar == "" || p.Agent == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a sidecar and an agent are needed"}
		}
		if !s.feed.pin(p.Sidecar, p.Agent) {
			return nil, &wire.Error{Code: wire.CodeNoAgent, Message: "no sidecar " + p.Sidecar}
		}
		return nil, nil
	})
	to.handle(wire.MethodSidecarDiff, func(req context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.SidecarDiff
		if json.Unmarshal(params, &p) != nil || p.Sidecar == "" || p.Scope == "" || p.Path == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a sidecar, a scope and a path are needed"}
		}
		return nil, s.diff(ctx, req, p)
	})
}

func (s *sidecars) run(ctx context.Context) {
	defer s.model.watch(s.woken)()
	for ctx.Err() == nil {
		s.update(ctx)
		select {
		case <-ctx.Done():
		case <-s.woken:
		case <-time.After(s.every):
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopFeeds()
}

func (s *sidecars) startFeed(block, window string) {
	if was, fed := s.fed[block]; fed && was == window {
		return
	} else if fed {
		s.feed.stop(block)
	}
	s.fed[block] = window
	s.feed.start(block, window)
}

func (s *sidecars) stopFeed(block string) {
	if _, fed := s.fed[block]; fed {
		delete(s.fed, block)
		s.feed.stop(block)
	}
}

func (s *sidecars) stopFeeds() {
	for block := range s.fed {
		s.stopFeed(block)
	}
}

// ready gives the model's agents and our sidecars, unless Rex isn't connected.
func (s *sidecars) ready() ([]wire.AgentPane, map[string]uiPane, bool) {
	now := s.model.status()
	if !now.Rex.Connected {
		return nil, nil, false
	}
	if s.opener.rex == nil {
		s.opener.rex = s.model.connection()
	}
	if s.instance != now.Rex.InstanceID || s.tries == nil {
		s.instance, s.tries, s.widths = now.Rex.InstanceID, map[string]int{}, map[string]int{}
		clear(s.lost)
		clear(s.diffs)
		s.answer = ""
		s.stopFeeds()
	}
	return now.Agents, flavoredSidecars(s.ui.panes(s.instance)), true
}

func flavoredSidecars(panes map[string]uiPane) map[string]uiPane {
	found := map[string]uiPane{}
	for block, p := range panes {
		if p.Flavor == sidecarFlavor {
			found[block] = p
		}
	}
	return found
}

// closeOld closes the terminal panes that RaptorPack 2.0 opened (sidecars, strips,
// the Dashboard, floats), as their commands are gone. Hub runs' panes, diff
// splits and routines' answers are the only flavorless ones still opened. It also closes the
// diff splits and answers that this daemon didn't open.
func (s *sidecars) closeOld(ctx context.Context) {
	owned := map[string]bool{s.answer: true}
	for _, split := range s.diffs {
		owned[split] = true
	}
	for block, p := range s.ui.panes(s.instance) {
		if p.Flavor == "" && !agent.IsHub(p.Label) && !owned[block] {
			s.note("pane "+block+" not closed", s.close(ctx, p.Session, block))
		}
	}
}

func (s *sidecars) look(ctx context.Context, agents []wire.AgentPane, ours map[string]uiPane, more ...rex.Session) sidecarLayout {
	sessions := map[string]bool{}
	for _, m := range more {
		sessions[m.SessionID] = true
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

// allSessions also has those that no agent or block of ours names.
func (s *sidecars) allSessions(ctx context.Context) ([]rex.Session, error) {
	var list struct {
		Sessions []rex.Session `json:"sessions"`
	}
	err := s.opener.call(ctx, "session.list", nil, &list)
	return list.Sessions, err
}

// readTabs asks Rex itself, since the model may be behind and doesn't tell splits
// from floats.
func readTabs(ctx context.Context, o *opener, m *model, sessions map[string]bool, note func(string, error)) sidecarLayout {
	l := sidecarLayout{
		tabs: map[string]sidecarTab{}, labels: map[string]string{}, sessions: map[string]bool{}, active: map[string]string{},
		complete: true,
	}
	for id := range sessions {
		var view rex.View
		err := o.call(ctx, "session.view", map[string]any{"session_id": id}, &view)
		if refused(err, rex.CodeSessionNotFound) {
			err = nil
		}
		note("session "+id+" not read", err)
		if err != nil {
			l.complete = false
			continue
		}
		l.sessions[id], l.active[id] = true, view.ActiveWindowID
		for _, w := range view.Windows {
			tab := sidecarTab{session: id, window: w}
			known, inTab := m.inTab(w.WindowID)
			panes := 0
			for _, layer := range w.Layers {
				for _, b := range layer.Blocks {
					l.labels[b.BlockID] = b.Label
					panes++
					tab.stale = tab.stale || !known[b.BlockID]
					tab.dashboard = tab.dashboard || layer.Kind == rex.LayerTiled && b.Flavor == dashboardFlavor
					i := slices.IndexFunc(inTab, func(a wire.AgentPane) bool { return a.BlockID == b.BlockID })
					if i >= 0 && layer.Kind == rex.LayerTiled && !agent.IsHub(b.Label) && !helperPane(b.Label) {
						tab.agents = append(tab.agents, inTab[i])
					}
				}
			}
			if tab.dashboard {
				tab.agents = nil
			}
			tab.stale = tab.stale || panes != len(known)
			l.tabs[w.WindowID] = tab
		}
	}
	return l
}

// note logs a failure once, as most things are tried again.
func (s *sidecars) note(problem string, err error) { noteOnce(s.log, s.failures, problem, err) }

// noteOnce logs a failure unless failures has it already, and forgets it once
// it's over. A lost connection to Rex is shown elsewhere.
func noteOnce(log *slog.Logger, failures map[string]string, problem string, err error) {
	switch {
	case err == nil:
		delete(failures, problem)
	case errors.Is(err, rex.ErrDisconnected) || errors.Is(err, context.Canceled):
	case failures[problem] != err.Error():
		failures[problem] = err.Error()
		log.Warn(problem, "err", err)
	}
}

func (s *sidecars) update(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}
	current := s.settings.load().Sidecar
	agents, ours, ok := s.ready()
	if !ok {
		return
	}
	s.closeOld(ctx)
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

	open, gone := map[string][]string{}, map[string]string{} // our panes by tab
	for block, p := range ours {
		switch {
		case !l.sessions[p.Session]:
		case empty(p.Tab):
			s.note("pane "+block+" not closed", s.close(ctx, p.Session, block))
		case !inUse(p.Tab):
		case l.has(block):
			open[p.Tab] = append(open[p.Tab], block)
			s.setClosed(p.Tab, false)
			s.startFeed(block, p.Tab)
		default:
			gone[p.Tab] = block
			s.stopFeed(block)
			s.closeDiff(ctx, p.Session, block)
		}
	}
	for tab, block := range gone {
		if len(open[tab]) == 0 && !s.ui.sidecarClosed(s.instance, tab) {
			// Its record stays, since Rex can bring back a pane that a person closed.
			s.log.Info("sidecar closed in its tab", "pane", block)
			s.setClosed(tab, true)
		}
	}
	if l.complete {
		for _, tab := range s.ui.closedSidecars(s.instance) {
			if empty(tab) {
				s.setClosed(tab, false)
			}
		}
		maps.DeleteFunc(s.tries, func(tab string, _ int) bool { return empty(tab) })
	}

	for _, id := range slices.Sorted(maps.Keys(l.tabs)) {
		if !inUse(id) || waiting[id] || s.tries[id] == sidecarTries {
			continue
		}
		// This is the tab's one chance, so a setting turned on later or a program
		// that fails at once opens nothing.
		if len(open[id]) > 0 || !current.AutoShow || s.ui.sidecarClosed(s.instance, id) {
			s.tries[id] = sidecarTries
			continue
		}
		block, err := s.open(ctx, id, l.tabs[id], int(current.Width))
		s.note("no sidecar opened in "+id, err)
		if err == nil {
			s.auto[block], ours[block] = true, uiPane{Session: l.tabs[id].session, Tab: id}
		}
		if notLoaded(err) {
			continue
		}
		if refused(err, rex.CodeNotFound) || errors.Is(err, rex.ErrDisconnected) {
			s.tries[id]++ // another pane that opened at once can have replaced the anchor
		} else {
			s.tries[id] = sidecarTries
		}
	}
	s.resize(ctx, l, ours, open, int(current.Width))
}

// findLost takes over the sidecars that Rex has without our knowing: one whose
// opening got no answer, or one that Rex brought back after its restart. The tabs
// it returns may still get one, so they get no other.
func (s *sidecars) findLost(ctx context.Context, l sidecarLayout, ours map[string]uiPane) (waiting map[string]bool) {
	waiting = map[string]bool{}
	for id, lost := range s.lost {
		if _, found := l.tabs[id]; !found && l.sessions[lost.pane.session] {
			delete(s.lost, id)
			continue
		}
		waiting[id] = time.Now().Before(lost.until)
	}
	for id, tab := range l.tabs {
		for _, layer := range tab.window.Layers {
			for _, b := range layer.Blocks {
				if _, known := ours[b.BlockID]; known || b.Flavor != sidecarFlavor {
					continue
				}
				s.log.Info("found a sidecar", "pane", b.BlockID)
				pane := openPane{instance: s.instance, session: tab.session, tab: id, label: b.Label, flavor: sidecarFlavor}
				if lost, found := s.lost[id]; found {
					pane = lost.pane
					s.widths[b.BlockID], s.auto[b.BlockID] = lost.width, true
				}
				s.opener.own(ctx, pane, b.BlockID)
				ours[b.BlockID] = uiPane{Session: tab.session, Tab: id, Label: b.Label, Flavor: sidecarFlavor}
			}
		}
	}
	return waiting
}

// resize follows a changed setting, and tries again what failed. Until a change a
// width that the user dragged stays, also one from before this daemon.
func (s *sidecars) resize(ctx context.Context, l sidecarLayout, ours map[string]uiPane, open map[string][]string, width int) {
	maps.DeleteFunc(s.widths, func(block string, _ int) bool { _, found := ours[block]; return !found })
	for block := range ours {
		if s.widths[block] == 0 {
			s.widths[block] = width
		}
	}
	for id, blocks := range open {
		tab := l.tabs[id]
		for _, block := range blocks {
			if s.widths[block] == width {
				continue
			}
			if left := neighbour(tab.window, rex.SplitHorizontal, block); left != "" {
				err := s.opener.resize(ctx, tab.session, rex.SplitHorizontal, left, block, sidecarShare(width))
				s.note("pane "+block+" not resized", err)
				if err != nil {
					continue
				}
			}
			s.widths[block] = width
		}
	}
}

// sidecarShare is what the sidecar leaves to the panes on its left.
func sidecarShare(width int) float64 { return float64(100-width) / 100 }

// neighbour is the first pane before the split in direction whose second part is
// pane alone, or empty when there is none.
func neighbour(w rex.Window, direction, pane string) string {
	var find func(*rex.Layout) string
	find = func(n *rex.Layout) string {
		if n == nil || n.Split == nil {
			return ""
		}
		if n.Split.Direction == direction && n.Split.After != nil && n.Split.After.BlockID == pane {
			left := n.Split.Before
			for left != nil && left.Split != nil {
				left = left.Split.Before
			}
			if left != nil {
				return left.BlockID
			}
		}
		return cmp.Or(find(n.Split.Before), find(n.Split.After))
	}
	for _, l := range w.Layers {
		if left := find(l.Layout); l.Kind == rex.LayerTiled && left != "" {
			return left
		}
	}
	return ""
}

func (s *sidecars) open(ctx context.Context, id string, tab sidecarTab, width int) (block string, err error) {
	anchor := abovePond(tab.window)
	if anchor == "" { // the opener would make it a float
		return "", errors.New("the tab has no layout")
	}
	beside := tab.agents[0]
	for _, a := range tab.agents {
		if a.BlockID == tab.window.FocusedBlockID {
			beside = a
		}
	}
	name := tab.window.Label
	if name == "" || unnamedTab.MatchString(name) {
		folder := beside.Folder
		if !filepath.IsAbs(folder) {
			folder = s.home
		}
		limited, cancel := context.WithTimeout(ctx, sourceLimit)
		name = filepath.Base(s.from.gitState(limited, gitState{}, folder).root)
		cancel()
	}
	pane := openPane{
		instance: s.instance, session: tab.session, tab: id, label: sidecarLabel + name, flavor: sidecarFlavor,
		anchor: anchor, beside: beside.BlockID,
		share: func(string) float64 { return sidecarShare(int(s.settings.load().Sidecar.Width)) },
	}
	block, err = s.opener.open(ctx, pane)
	switch {
	case err == nil:
		s.widths[block] = width
		s.setClosed(id, false)
		s.startFeed(block, id)
	case unanswered(err):
		s.lost[id] = lostSidecar{pane: pane, width: width, until: time.Now().Add(sidecarWait)}
	}
	return block, err
}

// abovePond is the top of the tab's tiled layer without our pond at its bottom, so that a
// pane opened beside it leaves the pond the whole width.
func abovePond(w rex.Window) string {
	for _, l := range w.Layers {
		if l.Kind != rex.LayerTiled || l.Layout == nil || l.Layout.Split == nil || l.Layout.Split.Direction != rex.SplitVertical {
			continue
		}
		before, after := l.Layout.Split.Before, l.Layout.Split.After
		if before != nil && after != nil && slices.ContainsFunc(l.Blocks, func(b rex.Block) bool { return b.BlockID == after.BlockID && b.Flavor == pondFlavor }) {
			if before.Split != nil {
				return before.Split.SplitID
			}
			return before.BlockID
		}
	}
	return w.Top()
}

// close is only for a pane that ui.json lists. It also ends one that Rex keeps
// for an undo, and a sidecar's diff split.
func (s *sidecars) close(ctx context.Context, session, block string) error {
	err := s.opener.call(ctx, "block.close", map[string]any{"session_id": session, "block_id": block}, nil)
	if err != nil && !refused(err, rex.CodeNotFound, rex.CodeSessionNotFound) {
		return err
	}
	s.note("ui.json not saved", s.ui.removePane(s.instance, block))
	s.stopFeed(block)
	s.closeDiff(ctx, session, block)
	return nil
}

func (s *sidecars) closeDiff(ctx context.Context, session, sidecar string) {
	if split, found := s.diffs[sidecar]; found {
		delete(s.diffs, sidecar)
		s.note("pane "+split+" not closed", s.close(ctx, session, split))
	}
}

// closeAll closes our sidecars for good, before the daemon stops, also those that Rex
// brought back in a session without an agent.
func (s *sidecars) closeAll(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
	agents, ours, ok := s.ready()
	if !ok {
		return
	}
	s.note("answer not closed", s.closeAnswer(ctx))
	all, err := s.allSessions(ctx)
	s.note("sidecars not looked for", err)
	s.findLost(ctx, s.look(ctx, agents, ours, all...), ours)
	for block, p := range ours {
		s.note("pane "+block+" not closed", s.close(ctx, p.Session, block))
	}
}

func (s *sidecars) setClosed(tab string, closed bool) {
	s.note("ui.json not saved", s.ui.setSidecarClosed(s.instance, tab, closed))
}

// toggle tells whether the tab has a sidecar now.
func (s *sidecars) toggle(ctx context.Context, p wire.SidecarToggle) (bool, *wire.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	agents, ours, ok := s.ready()
	if !ok {
		return false, &wire.Error{Code: wire.CodeNoAgent, Message: "the daemon isn't connected to Rex"}
	}
	id := cmp.Or(p.Tab, s.model.tab(p.Block).id)
	for _, a := range agents {
		if id == "" && a.SessionID == p.Session && s.model.tab(a.BlockID).active {
			id = a.TabID
		}
	}
	l := s.look(ctx, agents, ours)
	waiting := s.findLost(ctx, l, ours)
	tab, found := l.tabs[id]
	if !found && !l.complete {
		return false, &wire.Error{Code: wire.CodeFailed, Message: "Rex didn't show its tabs, try again"}
	}
	if len(tab.agents) == 0 {
		return false, &wire.Error{Code: wire.CodeNoAgent, Message: "no agent runs in a split of this tab"}
	}

	for block, pane := range ours {
		if p.Started && pane.Tab == id && l.has(block) && s.auto[block] {
			return true, nil
		}
	}

	// A pane that the user closed goes for good, or an undo would bring a second one.
	shown := false
	for block, pane := range ours {
		if pane.Tab != id {
			continue
		}
		if err := s.close(ctx, pane.Session, block); err != nil {
			return false, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
		shown = shown || l.has(block)
	}
	if shown {
		s.setClosed(id, true)
	} else if waiting[id] {
		return false, &wire.Error{Code: wire.CodeFailed, Message: "a sidecar is just opening here, try again"}
	} else if _, err := s.open(ctx, id, tab, int(s.settings.load().Sidecar.Width)); err != nil {
		return false, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
	}
	s.tries[id] = sidecarTries
	return !shown, nil
}
