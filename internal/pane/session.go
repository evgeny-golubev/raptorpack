package pane

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// Session draws the sidecar of the tab that the pane is in: Session and the
// plugins.
func Session(ctx context.Context, o Options) error {
	tab := newSessionTab()
	tab.block = o.Block
	return run(ctx, o, tab, wire.EventFolds)
}

type sessionTab struct {
	block  string            // the sidecar's own pane
	last   *session.Snapshot // nil until the first one
	state  session.Pane
	pinned string // the member to show, or "" to follow the focus

	// What the log and the lanes in state.Open belong to.
	selected, session string

	// What this connection has said.
	folds  bool // an event with the folds came
	hidden bool // the tab is behind another one

	tabs tabs
	held *heldInput // nil while the user answers no held request
}

func newSessionTab() *sessionTab {
	return &sessionTab{
		state: session.Pane{Folded: map[string]bool{}, Open: map[string]bool{}},
		tabs:  tabs{positions: map[string]position{}},
	}
}

// layout is the shown tab, under a tab bar while there is a plugin.
func (t *sessionTab) layout(p *pane, cols, height int, now time.Time) layout {
	if len(t.tabs.plugins) > 0 {
		height = max(1, height-barRows)
	}
	var l layout
	var show wire.PluginShow
	if tab := t.tabs.plugin(); tab != nil {
		var kind agent.Kind
		if t.last != nil {
			kind = t.last.Agent
		}
		show.Plugin, show.Cols = tab.Name, cols
		l, show.Rows = tab.layout(cols, height, kind)
	} else {
		if t.held != nil {
			l.bottom = t.held.rows(p, cols, height, ui.ThemeOf(t.last.Agent))
		}
		l.rows = t.rows(cols, max(1, height-len(l.bottom)), now)
	}
	if len(t.tabs.plugins) > 0 {
		l.bar = func(position string) ui.Row { return t.tabs.bar(cols, position) }
	}
	t.tabs.tell(p, show)
	return l
}

func (t *sessionTab) rows(cols, height int, now time.Time) []ui.Row {
	if t.last == nil {
		return []ui.Row{{ui.Text("Reading the session…", ui.Style{Dim: true})}}
	}
	t.state.Rows = height
	return session.Rows(t.last, cols, now, t.state)
}

// wait is the time to the next picture of the turn line. Where nobody sees it
// move, the clocks only need one a second, and a hidden tab hardly any. A plugin
// sends its rows itself.
func (t *sessionTab) wait(p *pane, now time.Time) time.Duration {
	if t.last == nil || t.tabs.shown != "" || p.client != nil && t.hidden {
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
	return top < p.scroll+p.page && end > p.scroll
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
	t.tabs.connected()
	p.call(wire.MethodSessionFollow, nil, func(result json.RawMessage) {
		// An event is never older than this answer, even when it came first.
		if !t.folds {
			t.setFolds(p, result)
		}
		if !t.tabs.listed {
			t.tabs.setPlugins(p, result)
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
	case wire.EventPluginUnused:
		var unused wire.PluginUnused
		if p.decode(e.Data, &unused) && unused.Plugin == t.tabs.shown {
			p.back = false
			for _, key := range unused.Keys {
				t.commonKey(p, key)
			}
		}
	default:
		t.tabs.event(p, e)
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
		p.noRex = ""
		if !status.Rex.Connected {
			p.noRex = strings.TrimSuffix("Not connected to Rex: "+status.Rex.Error, ": ")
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
		t.close(session.RunPrefix)
	}
	// The daemon has dropped the pin of a member that left the tab.
	if len(s.Members) > 0 && !slices.ContainsFunc(s.Members, func(m session.Member) bool { return m.Block == t.pinned }) {
		t.pinned = ""
	}
}

func (t *sessionTab) close(prefix string) {
	maps.DeleteFunc(t.state.Open, func(id string, _ bool) bool { return strings.HasPrefix(id, prefix) })
}

func (t *sessionTab) key(p *pane, msg tea.KeyPressMsg) {
	switch key := msg.String(); {
	case t.tabs.shown == "" && t.held != nil:
		t.heldKey(p, msg)
	case t.tabs.key(p, msg):
	case t.tabs.shown == "":
		t.sessionKey(p, key)
	default: // the plugin can't be reached
		t.commonKey(p, key)
	}
}

// commonKey does what a key does on every tab that has no other use for it.
func (t *sessionTab) commonKey(p *pane, key string) {
	switch key {
	case "esc":
		if t.pinned != "" {
			t.pin(p, "")
		}
	case ",":
		openSettings(p)
	default:
		p.scrollKey(key)
	}
}

// openSettings has the daemon open the settings over this pane's tab.
func openSettings(p *pane) { p.call(wire.MethodSettingsOpen, nil, nil) }

func (t *sessionTab) paste(p *pane, text string) {
	if t.tabs.shown == "" && t.held != nil {
		t.held.add(p, strings.TrimRight(text, "\r\n"))
		return
	}
	t.tabs.paste(text)
}

func (t *sessionTab) sessionKey(p *pane, key string) {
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
		switch focus := t.state.Focus; {
		case focus == "" || !slices.ContainsFunc(p.drawn, func(r ui.Row) bool { return boxOf(r) == focus }):
			t.moveFocus(p, 1)
		case focus == "Chat":
			t.openDashboard(p)
		default:
			t.fold(p, focus)
		}
	default:
		t.commonKey(p, key)
	}
}

func (t *sessionTab) click(p *pane, id string) {
	if t.tabs.click(p, id) {
		return
	}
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
	case session.AgentPrefix, session.RunPrefix, session.LogPrefix:
		t.state.Open[id] = !open
	case session.DashboardPrefix:
		t.openDashboard(p)
	case session.PostPrefix:
		p.call(wire.MethodViewOpen, wire.ViewOpen{Post: number(what)}, nil)
	case questionPrefix:
		p.call(wire.MethodViewOpen, wire.ViewOpen{Request: number(what)}, nil)
	case session.RunOpenPrefix:
		p.call(wire.MethodHubToggle, wire.HubToggle{ID: what, Open: true}, nil)
	case session.RunStopPrefix:
		p.call(wire.MethodHubStop, wire.HubStop{ID: what}, nil)
	case session.RunDockPrefix:
		p.call(wire.MethodHubDock, wire.HubDock{ID: what}, nil)
	case session.RunFloatPrefix:
		p.call(wire.MethodHubFloat, wire.HubFloat{ID: what}, nil)
	case session.RunReadPrefix:
		p.call(wire.MethodViewOpen, wire.ViewOpen{Run: what}, nil)
	case session.HeldPrefix:
		t.openHeld(p, number(what))
	case cancelPrefix:
		t.cancelHeld(p)
	}
}

// openDashboard has the daemon open the Dashboard on this tab.
func (t *sessionTab) openDashboard(p *pane) {
	p.call(wire.MethodDashboardOpen, wire.DashboardOpen{For: t.block}, nil)
}

func number(id string) int64 {
	n, _ := strconv.ParseInt(id, 10, 64)
	return n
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
	if top < p.scroll || top >= p.scroll+p.page {
		p.scroll = top
	}
}

// Click IDs in the input for a held request, with its number.
const (
	questionPrefix = "question:"
	cancelPrefix   = "cancel:"
)

const maxAsks = 4000 // columns of a question, more than has room above the input

// heldInput is where the user answers a held request.
type heldInput struct {
	session.Held
	asks  string // the start of the question, on one line
	input question
	sent  bool // an answer or a cancel, which may have failed since
}

// openHeld opens the input once there is the question to show above it.
func (t *sessionTab) openHeld(p *pane, request int64) {
	i := slices.IndexFunc(t.last.Talk.Held, func(h session.Held) bool { return h.Request == request })
	if i < 0 || t.keepsHeld(p, request) {
		return
	}
	h := &heldInput{Held: t.last.Talk.Held[i]}
	p.call(wire.MethodTalkRead, wire.TalkRead{Request: request, JSON: true}, func(result json.RawMessage) {
		var found wire.TalkPosts
		if !p.decode(result, &found) || t.keepsHeld(p, request) {
			return
		}
		state := "gone"
		for _, thread := range found.Threads {
			for _, post := range thread.Posts {
				for _, r := range post.Requests {
					if r.ID == request {
						state, h.asks = r.State, transcript.Mask(ui.Clean(post.Text))
					}
				}
			}
		}
		if state != string(threads.Held) {
			p.notice = fmt.Sprintf("Request %d is already %s.", request, state)
			return
		}
		if start := ui.Clip(h.asks, maxAsks); start != h.asks {
			h.asks = start + " …"
		}
		t.held = h
	})
}

// keepsHeld tells whether the open input has to stay for what is typed there.
func (t *sessionTab) keepsHeld(p *pane, request int64) bool {
	if t.held == nil || t.held.input.text == "" {
		return false
	}
	if t.held.Request != request {
		p.notice = fmt.Sprintf("Send or close your answer to request %d first.", t.held.Request)
	}
	return true
}

func (t *sessionTab) heldKey(p *pane, msg tea.KeyPressMsg) {
	h := t.held
	switch msg.String() {
	case "esc":
		t.held = nil
	case "enter":
		if strings.TrimSpace(h.input.text) != "" {
			t.sendHeld(p, "answered", wire.MethodHeldAnswer, wire.TalkReply{Request: h.Request, Text: h.input.text})
		}
	case "backspace":
		if !h.sending(p) {
			h.input.text = h.input.text[:lastChar(h.input.text)]
		}
	default:
		h.add(p, msg.Text)
	}
}

func (t *sessionTab) cancelHeld(p *pane) {
	if t.held != nil {
		t.sendHeld(p, "cancelled", wire.MethodHeldCancel, wire.TalkCancel{Request: t.held.Request})
	}
}

// sendHeld keeps the input until the daemon has saved it, so that a refusal or a lost
// connection loses no text.
func (t *sessionTab) sendHeld(p *pane, done, method string, params any) {
	h := t.held
	if h.sending(p) {
		return
	}
	h.sent = true
	p.call(method, params, func(json.RawMessage) {
		p.notice = "" // such as that of add
		p.say(fmt.Sprintf("Request %d is %s.", h.Request, done))
		if t.held == h {
			t.held = nil
		}
	})
}

// sending is over when no call waits for its answer, whatever that was.
func (h *heldInput) sending(p *pane) bool {
	h.sent = h.sent && (p.calling || len(p.calls) > 0)
	return h.sent
}

func (h *heldInput) add(p *pane, text string) {
	switch {
	case text == "":
	case h.sending(p):
		p.notice = "The daemon hasn't answered yet, so this wasn't added."
	case len(h.input.text)+len(text) > maxTyped:
		p.notice = fmt.Sprintf("An answer can have %d bytes here, so this wasn't added.", maxTyped)
	default:
		h.input.add(text)
	}
}

func (h *heldInput) rows(p *pane, cols, height int, theme ui.Theme) []ui.Row {
	dim, hint := ui.Style{Dim: true}, "Enter answers · Esc closes"
	if h.sending(p) {
		hint = "Sending…"
	}
	rows := ui.Wrap(fmt.Sprintf("%s asks %s · request %d", h.From, h.Name, h.Request), cols, ui.Style{Colour: theme.Accent, Bold: true})
	asks, most := ui.Wrap(h.asks, cols, ui.Style{}), max(1, height/4)
	if len(asks) > most {
		asks = append(asks[:most], ui.Wrap("… click to read it all", cols, dim)...)
	}
	for _, row := range asks {
		rows = append(rows, row.WithID(questionPrefix+fmt.Sprint(h.Request)))
	}
	rows = append(rows, h.input.rows(cols, theme)[1])
	rows = append(rows, ui.Wrap(hint, cols, dim)...)
	cancel := ui.Row{ui.Text("✗ Cancel the request", ui.Style{Colour: ui.Red})}.WithID(cancelPrefix + fmt.Sprint(h.Request))
	return append(rows, append(cancel, ui.Text(" ", ui.Style{}))) // so that the rest of the row isn't clickable
}
