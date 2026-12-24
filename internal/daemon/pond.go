package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	pondLabel   = "Crabs"
	pondFlavor  = "dev.raptorpack.pond"  // the Lua block type of the RaptorPack plugin
	pondAbove   = 0.912                  // the share of the tab above a strip, as in 1.x
	pondMinRows = 3                      // that a strip shows
	pondAgain   = 200 * time.Millisecond // until the sidecars have decided about a tab
)

// ponds opens a crab pond in a strip along the bottom of each tab with an agent, and
// closes it with the tab's last one, by the sidecars' rules: only blocks that ui.json
// lists are ever closed or resized, and only the pond's flavor makes a block ours. It
// shares the sidecars' opener and lock, so each sees the other's new block: a strip
// opened beside a stale anchor wouldn't span the tab.
type ponds struct {
	side  *sidecars
	woken chan struct{}
	feed  sidecarFeed

	instance string         // Rex's
	tries    map[string]int // by tab with an agent; none are left once it's decided
	lost     map[string]lostPond
	auto     map[string]bool      // our strips that opened without a toggle
	fed      map[string]bool      // our strips that the feed has
	shapes   map[string]string    // the panes of each strip's tab when it was last seen
	shares   map[string]float64   // above each strip that needs more height than pondAbove leaves
	held     map[string]time.Time // how long each strip that Rex brought back waits for its agent
	done     bool                 // closeAll ran, so none opens again
}

// lostPond is a call to open one that got no answer, as a lostSidecar.
type lostPond struct {
	pane  openPane
	until time.Time
}

// newPonds gets the channel that is also woken when the model's status changes, as
// newSidecars does.
func newPonds(side *sidecars, woken chan struct{}) *ponds {
	return &ponds{
		side: side, woken: woken, feed: side.feed,
		lost: map[string]lostPond{}, auto: map[string]bool{}, fed: map[string]bool{},
	}
}

// handle adds the pond's method. ctx is the daemon's: what a toggle began goes on
// when its client leaves.
func (p *ponds) handle(ctx context.Context, to *server) {
	to.handle(wire.MethodPondToggle, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var q wire.SidecarToggle
		if json.Unmarshal(params, &q) != nil || q.Tab == "" && q.Block == "" && q.Session == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a tab, a pane or a session is needed"}
		}
		shown, failed := p.toggle(ctx, q)
		if failed != nil {
			return nil, failed
		}
		return wire.SidecarShown{Shown: shown}, nil
	})
}

func (p *ponds) run(ctx context.Context) {
	defer p.side.model.watch(p.woken)()
	for ctx.Err() == nil {
		next := p.side.every
		if p.update(ctx) {
			next = pondAgain
		}
		select {
		case <-ctx.Done():
		case <-p.woken:
		case <-time.After(next):
		}
	}
	p.side.mu.Lock()
	defer p.side.mu.Unlock()
	p.stopFeeds()
}

func (p *ponds) startFeed(block, window string) {
	p.fed[block] = true
	p.feed.start(block, window)
}

func (p *ponds) stopFeed(block string) {
	if p.fed[block] {
		delete(p.fed, block)
		p.feed.stop(block)
	}
}

func (p *ponds) stopFeeds() {
	for block := range p.fed {
		p.stopFeed(block)
	}
}

// ready gives the model's agents and our strips, unless Rex isn't connected.
func (p *ponds) ready() ([]wire.AgentPane, map[string]uiPane, bool) {
	now := p.side.model.status()
	if !now.Rex.Connected {
		return nil, nil, false
	}
	if p.side.opener.rex == nil {
		p.side.opener.rex = p.side.model.connection()
	}
	if p.instance != now.Rex.InstanceID || p.tries == nil {
		p.instance, p.tries = now.Rex.InstanceID, map[string]int{}
		p.shapes, p.shares, p.held = map[string]string{}, map[string]float64{}, map[string]time.Time{}
		clear(p.lost)
		p.stopFeeds()
	}
	return now.Agents, pondPanes(p.side.ui.panes(p.instance)), true
}

func pondPanes(panes map[string]uiPane) map[string]uiPane {
	found := map[string]uiPane{}
	for block, pane := range panes {
		if pane.Flavor == pondFlavor {
			found[block] = pane
		}
	}
	return found
}

func (p *ponds) look(ctx context.Context, agents []wire.AgentPane, ours map[string]uiPane, more ...rex.Session) sidecarLayout {
	sessions := map[string]bool{}
	for _, s := range more {
		sessions[s.SessionID] = true
	}
	for _, a := range agents {
		sessions[a.SessionID] = true
	}
	for _, pane := range ours {
		sessions[pane.Session] = true
	}
	// Rex may bring back one in a session without an agent.
	for _, pane := range pondPanes(p.side.ui.earlierPanes(p.instance)) {
		sessions[pane.Session] = true
	}
	for _, lost := range p.lost {
		sessions[lost.pane.session] = true
	}
	return readTabs(ctx, p.side.opener, p.side.model, sessions, p.side.note)
}

// lookEverywhere also reads the sessions that no agent or strip names.
func (p *ponds) lookEverywhere(ctx context.Context, agents []wire.AgentPane, ours map[string]uiPane) (sidecarLayout, error) {
	var list struct {
		Sessions []rex.Session `json:"sessions"`
	}
	if err := p.side.opener.call(ctx, "session.list", nil, &list); err != nil {
		return sidecarLayout{}, err
	}
	return p.look(ctx, agents, ours, list.Sessions...), nil
}

// update tells whether to look again soon, for a tab whose sidecar comes first.
func (p *ponds) update(ctx context.Context) (again bool) {
	p.side.mu.Lock()
	defer p.side.mu.Unlock()
	if p.done {
		return false
	}
	autoShow := p.side.settings.load().Pond.AutoShow
	agents, ours, ok := p.ready()
	if !ok {
		return false
	}
	l := p.look(ctx, agents, ours)
	waiting := p.findLost(ctx, l, ours)
	inUse := func(tab string) bool { return len(l.tabs[tab].agents) > 0 }
	// The model wakes us once it has caught up.
	empty := func(tab string) bool {
		if _, found := l.tabs[tab]; !found {
			_, agents := p.side.model.inTab(tab)
			return len(agents) == 0
		}
		return !inUse(tab) && !l.tabs[tab].stale
	}

	open, gone := map[string]bool{}, map[string]string{} // by tab
	for block, pane := range ours {
		if inUse(pane.Tab) {
			delete(p.held, block)
		}
		pane.Stays = pane.Stays || time.Now().Before(p.held[block])
		switch {
		case !l.sessions[pane.Session]:
		case l.tabs[pane.Tab].dashboard || empty(pane.Tab) && (!pane.Stays || !l.has(block)):
			p.side.note("pane "+block+" not closed", p.close(ctx, pane.Session, block))
		case l.has(block) && (inUse(pane.Tab) || pane.Stays):
			open[pane.Tab] = true
			p.setClosed(pane.Tab, false)
			p.startFeed(block, pane.Tab)
			p.fit(ctx, l.tabs[pane.Tab], block)
		case !l.has(block) && inUse(pane.Tab):
			gone[pane.Tab] = block
			p.stopFeed(block)
		}
	}
	for tab, block := range gone {
		if !open[tab] && !p.side.ui.pondClosed(p.instance, tab) {
			// Its record stays, since Rex can bring back a pane that a person closed.
			p.side.log.Info("pond closed in its tab", "pane", block)
			p.setClosed(tab, true)
		}
	}
	if l.complete {
		for _, tab := range p.side.ui.closedPonds(p.instance) {
			if empty(tab) {
				p.setClosed(tab, false)
			}
		}
		maps.DeleteFunc(p.tries, func(tab string, _ int) bool { return empty(tab) })
	}

	for _, id := range slices.Sorted(maps.Keys(l.tabs)) {
		// Another program's pond stays until the user closes it, and ours can come then.
		if !inUse(id) || waiting[id] || p.tries[id] == sidecarTries || foreignPond(l.tabs[id]) {
			continue
		}
		// As for a sidecar, this is the tab's one chance.
		if open[id] || !autoShow || p.side.ui.pondClosed(p.instance, id) {
			p.tries[id] = sidecarTries
			continue
		}
		// A sidecar that opened after the strip would cut its width.
		if p.side.instance != p.instance || p.side.tries[id] != sidecarTries {
			again = true
			continue
		}
		block, err := p.open(ctx, id, l.tabs[id], false)
		p.side.note("no pond opened in "+id, err)
		if err == nil {
			p.auto[block] = true
		}
		if refused(err, rex.CodeNotFound) || errors.Is(err, rex.ErrDisconnected) {
			p.tries[id]++ // another pane that opened at once can have replaced the anchor
		} else {
			p.tries[id] = sidecarTries
		}
	}
	return again
}

// foreignPond tells whether the tab has a 1.x or v3 pond.
func foreignPond(tab sidecarTab) bool {
	for _, layer := range tab.window.Layers {
		if slices.ContainsFunc(layer.Blocks, func(b rex.Block) bool { return b.Label == pondLabel && b.Flavor != pondFlavor }) {
			return true
		}
	}
	return false
}

// findLost takes over the strips that Rex has without our knowing, as the sidecars'
// findLost does.
func (p *ponds) findLost(ctx context.Context, l sidecarLayout, ours map[string]uiPane) (waiting map[string]bool) {
	waiting = map[string]bool{}
	for id, lost := range p.lost {
		if _, found := l.tabs[id]; !found && l.sessions[lost.pane.session] {
			delete(p.lost, id)
			continue
		}
		waiting[id] = time.Now().Before(lost.until)
	}
	earlier := p.side.ui.earlierPanes(p.instance)
	for id, tab := range l.tabs {
		for _, layer := range tab.window.Layers {
			for _, b := range layer.Blocks {
				if _, known := ours[b.BlockID]; known || b.Flavor != pondFlavor {
					continue
				}
				p.side.log.Info("found a pond", "pane", b.BlockID)
				pane := openPane{instance: p.instance, session: tab.session, tab: id, label: b.Label, flavor: pondFlavor}
				was, restored := earlier[b.BlockID]
				pane.stays = was.Stays
				if restored && p.side.settings.cached().Resume.Enabled {
					p.held[b.BlockID] = time.Now().Add(resumeTypes)
				}
				if lost, found := p.lost[id]; found {
					pane = lost.pane
					p.auto[b.BlockID] = true
					delete(p.lost, id)
					delete(waiting, id)
				}
				p.side.opener.own(ctx, pane, b.BlockID)
				ours[b.BlockID] = uiPane{Session: pane.session, Tab: id, Label: pane.label, Flavor: pondFlavor, Stays: pane.stays}
			}
		}
	}
	return waiting
}

// fit sets a strip's share again when it shows too few rows, and once Rex.app has
// evened out its tab after a pane came or went. A height that the user dragged stays
// until then, also one from before this daemon.
func (p *ponds) fit(ctx context.Context, tab sidecarTab, block string) {
	shape := tiledPanes(tab.window)
	before, known := p.shapes[block]
	p.shapes[block] = shape
	due := known && before != shape

	var size struct {
		Rows int `json:"rows"`
	}
	limited, cancel := context.WithTimeout(ctx, p.side.opener.limit)
	_, err := p.side.opener.rex.Block(limited, tab.session, block, "size", nil, &size)
	cancel()
	p.side.note("pane "+block+" not measured", err)
	share := cmp.Or(p.shares[block], pondAbove)
	if err == nil && size.Rows > 0 && size.Rows < pondMinRows {
		// Reckoned from pondAbove and not from the share now, since the rows of a tab
		// that isn't on show are old, and the strip would grow at each look.
		if more := 1 - (1-pondAbove)*pondMinRows/float64(size.Rows); more < share {
			share, due = more, true
			p.shares[block] = more
		}
	}
	if above := neighbour(tab.window, rex.SplitVertical, block); due && above != "" {
		pane := openPane{
			session: tab.session, direction: rex.SplitVertical, beside: above, share: func(string) float64 { return share },
		}
		go p.side.opener.settleShare(ctx, pane, block)
	}
}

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

// open opens a strip below the whole tab. One that stays doesn't close without an agent.
func (p *ponds) open(ctx context.Context, id string, tab sidecarTab, stays bool) (string, error) {
	anchor := tab.window.Top()
	if anchor == "" { // the opener would make it a float
		return "", errors.New("the tab has no layout")
	}
	first, _, _ := strings.Cut(tiledPanes(tab.window), " ")
	pane := openPane{
		instance: p.instance, session: tab.session, tab: id, label: pondLabel, flavor: pondFlavor,
		anchor: anchor, direction: rex.SplitVertical, beside: first, share: func(string) float64 { return pondAbove },
		stays: stays,
	}
	block, err := p.side.opener.open(ctx, pane)
	switch {
	case err == nil:
		p.setClosed(id, false)
		p.startFeed(block, id)
	case unanswered(err):
		p.lost[id] = lostPond{pane: pane, until: time.Now().Add(sidecarWait)}
	}
	return block, err
}

// close is only for a strip that ui.json lists. It also ends one that Rex keeps for an
// undo.
func (p *ponds) close(ctx context.Context, session, block string) error {
	err := p.side.opener.call(ctx, "block.close", map[string]any{"session_id": session, "block_id": block}, nil)
	if err != nil && !refused(err, rex.CodeNotFound, rex.CodeSessionNotFound) {
		return err
	}
	delete(p.auto, block)
	delete(p.shapes, block)
	delete(p.shares, block)
	delete(p.held, block)
	p.stopFeed(block)
	p.side.note("ui.json not saved", p.side.ui.removePane(p.instance, block))
	return nil
}

// closeAll closes our strips for good, before the daemon stops.
func (p *ponds) closeAll(ctx context.Context) {
	p.side.mu.Lock()
	defer p.side.mu.Unlock()
	p.done = true
	agents, ours, ok := p.ready()
	if !ok {
		return
	}
	l, err := p.lookEverywhere(ctx, agents, ours)
	p.side.note("ponds not looked for", err)
	p.findLost(ctx, l, ours)
	for block, pane := range ours {
		p.side.note("pane "+block+" not closed", p.close(ctx, pane.Session, block))
	}
}

func (p *ponds) setClosed(tab string, closed bool) {
	p.side.note("ui.json not saved", p.side.ui.setPondClosed(p.instance, tab, closed))
}

// tabWith is the tab with the pane, or empty.
func (l sidecarLayout) tabWith(block string) string {
	for id, tab := range l.tabs {
		for _, layer := range tab.window.Layers {
			if slices.ContainsFunc(layer.Blocks, func(b rex.Block) bool { return b.BlockID == block }) {
				return id
			}
		}
	}
	return ""
}

// toggle tells whether the tab has a strip now.
func (p *ponds) toggle(ctx context.Context, q wire.SidecarToggle) (bool, *wire.Error) {
	p.side.mu.Lock()
	defer p.side.mu.Unlock()
	agents, ours, ok := p.ready()
	if !ok {
		return false, &wire.Error{Code: wire.CodeNoAgent, Message: "the daemon isn't connected to Rex"}
	}
	l, err := p.lookEverywhere(ctx, agents, ours)
	if err != nil {
		return false, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
	}
	id := cmp.Or(q.Tab, l.tabWith(q.Block), l.active[q.Session])
	tab, known := l.tabs[id]
	switch {
	case !known && !l.complete:
		return false, &wire.Error{Code: wire.CodeFailed, Message: "Rex didn't show its tabs, try again"}
	case !known:
		return false, &wire.Error{Code: wire.CodeFailed, Message: "Rex has no such tab"}
	case tab.dashboard:
		return false, &wire.Error{Code: wire.CodeFailed, Message: "the Agent Dashboard's tab has no pond"}
	}
	waiting := p.findLost(ctx, l, ours)

	for block, pane := range ours {
		if q.Started && pane.Tab == id && l.has(block) && p.auto[block] {
			return true, nil
		}
	}

	// A strip that the user closed goes for good, or an undo would bring a second one.
	shown := false
	for block, pane := range ours {
		if pane.Tab != id {
			continue
		}
		if err := p.close(ctx, pane.Session, block); err != nil {
			return false, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
		shown = shown || l.has(block)
	}
	switch {
	case shown:
		p.setClosed(id, true)
	case waiting[id]:
		return false, &wire.Error{Code: wire.CodeFailed, Message: "a pond is just opening here, try again"}
	case foreignPond(tab):
		return false, &wire.Error{Code: wire.CodeFailed, Message: "another program's pond is in this tab"}
	default:
		if _, err := p.open(ctx, id, tab, len(tab.agents) == 0); err != nil {
			return false, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
	}
	p.tries[id] = sidecarTries
	return !shown, nil
}
