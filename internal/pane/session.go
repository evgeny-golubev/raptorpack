package pane

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// Session draws the Session tab of the tab that the pane is in.
func Session(ctx context.Context, o Options) error {
	return run(ctx, o, newSessionTab(), wire.EventFolds)
}

type sessionTab struct {
	last   *session.Snapshot // nil until the first one
	state  session.Pane
	pinned string // the member to show, or "" to follow the focus

	// What the log and the lanes in state.Open belong to.
	selected, session string

	// What this connection has said.
	folds  bool // an event with the folds came
	hidden bool // the tab is behind another one
}

func newSessionTab() *sessionTab {
	return &sessionTab{state: session.Pane{Folded: map[string]bool{}, Open: map[string]bool{}}}
}

func (t *sessionTab) rows(cols, height int, now time.Time) []ui.Row {
	if t.last == nil {
		return []ui.Row{{ui.Text("Reading the session…", ui.Style{Dim: true})}}
	}
	t.state.Rows = height
	return session.Rows(t.last, cols, now, t.state)
}

// wait is the time to the next picture of the turn line. Where nobody sees it
// move, the clocks only need one a second, and a hidden tab hardly any.
func (t *sessionTab) wait(p *pane, now time.Time) time.Duration {
	if t.last == nil || p.client != nil && t.hidden {
		return maxWait
	}
	wait := session.NextRedraw(t.last, now)
	if p.client == nil || !t.turnInView(p) {
		wait = max(wait, time.Second-time.Duration(now.Nanosecond()))
	}
	return wait
}

const receipt = "Receipt" // the box whose colours move with the turn

func (t *sessionTab) turnInView(p *pane) bool {
	top := slices.IndexFunc(p.drawn, func(r ui.Row) bool { return boxOf(r) == receipt })
	if top < 0 || t.state.Folded[receipt] {
		return false
	}
	end := top
	for end < len(p.drawn) && len(p.drawn[end]) > 0 {
		end++
	}
	return top < p.scroll+p.page() && end > p.scroll
}

// boxOf is the name of the box that this is the top row of, or "".
func boxOf(row ui.Row) string {
	if len(row) == 0 {
		return ""
	}
	if name, ok := strings.CutPrefix(row[0].ID, ui.FoldPrefix); ok {
		return name
	}
	return ""
}

func (t *sessionTab) connected(p *pane) {
	t.folds, t.hidden = false, false
	p.call(wire.MethodSessionFollow, nil, func(result json.RawMessage) {
		// An event is never older than this answer, even when it came first.
		if !t.folds {
			t.setFolds(p, result)
		}
	})
	if t.pinned != "" {
		p.call(wire.MethodSessionPin, wire.SessionPin{Block: t.pinned}, nil)
	}
	p.call(wire.MethodSubscribe, wire.Subscription{Event: wire.EventStatus}, nil)
	t.askStatus(p)
}

func (t *sessionTab) event(p *pane, e wire.Event) {
	switch e.Name {
	case wire.EventFolds:
		t.folds = true
		t.setFolds(p, e.Data)
	case wire.EventSessionSnapshot:
		var s session.Snapshot
		if p.decode(e.Data, &s) {
			t.show(&s)
		}
	case wire.EventSessionHidden:
		var tab wire.SessionHidden
		if p.decode(e.Data, &tab) {
			t.hidden = tab.Hidden
		}
	case wire.EventStatus:
		t.askStatus(p)
	}
}

func (t *sessionTab) setFolds(p *pane, data json.RawMessage) {
	var folds wire.Folds
	if !p.decode(data, &folds) {
		return
	}
	t.state.Folded = map[string]bool{}
	for _, name := range folds.Folded {
		t.state.Folded[name] = true
	}
}

// askStatus has the pane say that the daemon has lost Rex.
func (t *sessionTab) askStatus(p *pane) {
	p.call(wire.MethodStatus, nil, func(result json.RawMessage) {
		var status wire.Status
		if !p.decode(result, &status) {
			return
		}
		p.notice = ""
		if !status.Rex.Connected {
			p.notice = strings.TrimSuffix("Not connected to Rex: "+status.Rex.Error, ": ")
		}
	})
}

func (t *sessionTab) show(s *session.Snapshot) {
	t.last = s
	// The session is unknown for a moment when the daemon or the agent restarts.
	if s.Session != "" && (s.Session != t.session || s.Selected != t.selected) {
		t.session, t.selected = s.Session, s.Selected
		t.close(session.LogPrefix)
		t.close(session.AgentPrefix)
	}
	// The daemon has dropped the pin of a member that left the tab.
	if len(s.Members) > 0 && !slices.ContainsFunc(s.Members, func(m session.Member) bool { return m.Block == t.pinned }) {
		t.pinned = ""
	}
}

func (t *sessionTab) close(prefix string) {
	maps.DeleteFunc(t.state.Open, func(id string, _ bool) bool { return strings.HasPrefix(id, prefix) })
}

func (t *sessionTab) key(p *pane, key string) {
	switch key {
	case "f":
		t.click(p, session.GatePrefix+"file")
	case "s":
		t.click(p, session.GatePrefix+"shell")
	case "o":
		t.click(p, session.GatePrefix+"other")
	case "n":
		t.moveFocus(p, 1)
	case "p":
		t.moveFocus(p, -1)
	case "enter":
		if focus := t.state.Focus; focus != "" && slices.ContainsFunc(p.drawn, func(r ui.Row) bool { return boxOf(r) == focus }) {
			t.fold(p, focus)
		} else {
			t.moveFocus(p, 1)
		}
	case "esc":
		if t.pinned != "" {
			t.pin(p, "")
		}
	}
}

func (t *sessionTab) click(p *pane, id string) {
	kind, what, _ := strings.Cut(id, ":")
	open := t.state.Open[id]
	switch kind += ":"; kind {
	case ui.FoldPrefix:
		t.fold(p, what)
	case session.MemberPrefix:
		t.pin(p, what)
	case session.GatePrefix, session.ShowPrefix:
		t.close(kind) // one at a time
		t.state.Open[id] = !open
	case session.AgentPrefix, session.LogPrefix:
		t.state.Open[id] = !open
	}
}

func (t *sessionTab) pin(p *pane, block string) {
	t.pinned = block
	p.call(wire.MethodSessionPin, wire.SessionPin{Block: block}, nil)
}

func (t *sessionTab) fold(p *pane, box string) {
	folded := !t.state.Folded[box]
	t.state.Folded[box] = folded
	p.call(wire.MethodSessionFold, wire.SessionFold{Box: box, Folded: folded}, nil)
}

// moveFocus highlights the next or the previous box and scrolls it into view.
func (t *sessionTab) moveFocus(p *pane, step int) {
	var tops []int
	at := -1
	for i, row := range p.drawn {
		if name := boxOf(row); name != "" {
			if name == t.state.Focus {
				at = len(tops)
			}
			tops = append(tops, i)
		}
	}
	if len(tops) == 0 {
		return
	}
	top := tops[max(0, min(at+step, len(tops)-1))]
	t.state.Focus = boxOf(p.drawn[top])
	if top < p.scroll || top >= p.scroll+p.page() {
		p.scroll = top
	}
}
