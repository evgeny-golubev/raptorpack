package pane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// full has something in every box.
func full() session.Snapshot {
	now := time.Now().Unix()
	done := int64(7000)
	return session.Snapshot{
		Tab: "api", Agent: agent.Claude, Session: "s1", Selected: "a", Title: "Fix the login form",
		Members: []session.Member{
			{Block: "a", Agent: agent.Claude, Title: "First"},
			{Block: "b", Agent: agent.Codex, Title: "Second"},
		},
		Gate: transcript.Gate{
			Total: 2, Verdicts: map[string]int{"allowed": 2}, Families: map[string]int{"file": 1, "shell": 1},
			Checks: []transcript.Check{
				{Family: "file", Verdict: "allowed", Tool: "Read", Target: "gate-file"},
				{Family: "shell", Verdict: "allowed", Tool: "Bash", Target: "gate-shell"},
			},
		},
		Agents: []*transcript.Agent{{
			ID: "lane", Type: "Explore", Description: "Look around", Finished: true, Start: now - 60, Last: now - 30,
			Answer: "lane-answer",
		}},
		Turn:        session.Turn{At: now - 60, MS: &done},
		TestsPassed: 1, Tests: []transcript.TestRun{{Command: "go test ./seen", OK: true}},
		FailedTotal: 1, Failed: []transcript.Failure{{Command: "make broken", Error: "no rule"}},
		Log: []transcript.LogEntry{
			{ID: 1, At: now, Who: "agent", Kind: "cmd", Text: "List the files", Detail: "ls -la"},
		},
	}
}

func encode(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func snapshot(t *testing.T, s session.Snapshot) wire.Event {
	t.Helper()
	return wire.Event{Name: wire.EventSessionSnapshot, Data: encode(t, s)}
}

// sessionPane shows s without a daemon.
func sessionPane(t *testing.T, s session.Snapshot) (*pane, *sessionTab) {
	t.Helper()
	tab := newSessionTab()
	p := &pane{content: tab}
	p.Update(tea.WindowSizeMsg{Width: 61, Height: 60})
	has(t, p, "Reading the session…")
	p.Update(snapshot(t, s))
	return p, tab
}

// clickID clicks the first span on the screen with this ID.
func clickID(t *testing.T, p *pane, id string) {
	t.Helper()
	p.Update(clickOn(t, p, id))
}

func clickOn(t *testing.T, p *pane, id string) tea.MouseClickMsg {
	t.Helper()
	for y := range p.height {
		for x := range p.width {
			if p.at(x, y) == id {
				return tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
			}
		}
	}
	t.Fatalf("nothing to click for %s in:\n%s", id, strings.Join(screen(t, p), "\n"))
	return tea.MouseClickMsg{}
}

func TestSessionClicks(t *testing.T) {
	p, tab := sessionPane(t, full())
	for _, c := range []struct{ id, shows string }{
		{"gate:file", "gate-file"},
		{"gate:shell", "gate-shell"},
		{"agent:lane", "lane-answer"},
		{"show:tests", "go test ./seen"},
		{"show:failed", "make broken"},
		{"log:1", "$ ls -la"},
	} {
		hasnt(t, p, c.shows)
		clickID(t, p, c.id)
		has(t, p, c.shows)
		clickID(t, p, c.id)
		hasnt(t, p, c.shows)
	}

	// Of GATE's and the Receipt's lists only one is open at a time.
	clickID(t, p, "gate:file")
	clickID(t, p, "gate:shell")
	clickID(t, p, "show:tests")
	clickID(t, p, "show:failed")
	has(t, p, "gate-shell")
	has(t, p, "make broken")
	hasnt(t, p, "gate-file")
	hasnt(t, p, "go test ./seen")

	clickID(t, p, "fold:Gate")
	hasnt(t, p, "gate-shell")
	has(t, p, "▸ GATE")
	clickID(t, p, "fold:Gate")
	has(t, p, "gate-shell")

	clickID(t, p, "member:b")
	if tab.pinned != "b" {
		t.Errorf("pinned %q", tab.pinned)
	}
}

func TestSessionKeys(t *testing.T) {
	p, tab := sessionPane(t, full())
	keys(p, "f")
	has(t, p, "gate-file")
	keys(p, "s")
	has(t, p, "gate-shell")
	hasnt(t, p, "gate-file")
	keys(p, "s", "o")
	if !tab.state.Open["gate:other"] || tab.state.Open["gate:shell"] {
		t.Errorf("open: %v", tab.state.Open)
	}

	p.Update(tea.WindowSizeMsg{Width: 61, Height: 8})
	keys(p, "enter")
	focus := func(want string) {
		t.Helper()
		if tab.state.Focus != want {
			t.Errorf("%s is highlighted, want %s", tab.state.Focus, want)
		}
		seen := false
		for y := range p.height {
			seen = seen || p.at(5, y) == ui.FoldPrefix+want
		}
		if !seen {
			t.Errorf("%s isn't on the screen:\n%s", want, strings.Join(screen(t, p), "\n"))
		}
	}
	focus("Members")
	for _, want := range []string{"Main", "Gate", "Agents", "Receipt", "Log", "Log"} {
		keys(p, "n")
		focus(want)
	}
	keys(p, "p")
	focus("Receipt")
	keys(p, "enter")
	has(t, p, "▸ ✓ last turn 7s")
	keys(p, "enter")
	hasnt(t, p, "▸ ✓ last turn 7s")
	keys(p, "p", "p", "p", "p", "p")
	focus("Members")
}

func TestSettingsKey(t *testing.T) {
	s := newSidecar(t, 41, 20)
	keys(s.pane, ",")
	s.called("settings_open null")
	s.plugins(changes)
	keys(s.pane, ",")
	s.called("settings_open null")
}

func TestWhatASessionKeeps(t *testing.T) {
	p, tab := sessionPane(t, full())
	for _, id := range []string{"gate:file", "agent:lane", "show:tests", "log:1", "member:a"} {
		clickID(t, p, id)
	}
	open := func(want ...string) {
		t.Helper()
		for _, id := range []string{"gate:file", "agent:lane", "show:tests", "log:1"} {
			if wanted := strings.Contains(strings.Join(want, " "), id); tab.state.Open[id] != wanted {
				t.Errorf("%s open is %v", id, !wanted)
			}
		}
	}
	s := full()
	s.Title = "Another title"
	p.Update(snapshot(t, s))
	s.Session = ""
	p.Update(snapshot(t, s))
	open("gate:file", "agent:lane", "show:tests", "log:1")
	s.Session = "s2"
	p.Update(snapshot(t, s))
	open("gate:file", "show:tests")

	clickID(t, p, "log:1")
	s.Selected = "b"
	p.Update(snapshot(t, s))
	open("gate:file", "show:tests")

	s.Members = nil // for a moment, while the daemon starts
	p.Update(snapshot(t, s))
	if tab.pinned != "a" {
		t.Errorf("pinned %q", tab.pinned)
	}
	s.Members = full().Members[1:]
	p.Update(snapshot(t, s))
	if tab.pinned != "" {
		t.Errorf("%q is still pinned after it left", tab.pinned)
	}
}

func TestEscapeSequencesFromAgents(t *testing.T) {
	const bad = "a\x1b[2Jb\x1b]0;title\x07c\x1b]52;c;aGk=\x1b\\d\re\u009b31mf\x00\u202eg"
	s := full()
	s.Tab, s.Title, s.Error, s.Branch, s.Model, s.Mode = bad, bad, bad, bad, bad, bad
	s.Members[0].Title = bad
	s.Questions = []string{bad + "?"}
	s.Agents[0].Answer, s.Agents[0].Description = bad, bad
	s.Tests[0].Command = bad
	s.Failed[0].Error = bad
	s.Log = append(s.Log, transcript.LogEntry{ID: 2, Who: "agent", Text: bad, Detail: bad + bad})
	p, _ := sessionPane(t, s)
	for _, id := range []string{"agent:lane", "show:tests", "log:2"} {
		clickID(t, p, id)
	}
	has(t, p, "abcd e31mfg?")
	clickID(t, p, "show:failed")
	screen(t, p)

	p.Update(answerMsg{err: &wire.Error{Code: "failed", Message: bad}})
	has(t, p, "The daemon says: abcd e31mfg")
}

func TestTurnTimer(t *testing.T) {
	s := full()
	s.Turn = session.Turn{At: time.Now().Unix() - 5}
	p, tab := sessionPane(t, s)
	p.client = &wire.Client{}
	// Early in a second, so that the next one isn't near.
	now := time.Unix(time.Now().Unix(), 0)
	fast := func(what string, want bool) {
		t.Helper()
		if got := tab.wait(p, now); got < 100*time.Millisecond != want || got > time.Second {
			t.Errorf("%s: %v", what, got)
		}
	}
	fast("in view", true)
	clickID(t, p, "fold:Receipt")
	fast("folded", false)
	clickID(t, p, "fold:Receipt")
	p.Update(tea.WindowSizeMsg{Width: 61, Height: 5})
	fast("below the screen", false)
	keys(p, "n", "n", "n", "n", "n")
	fast("in view again", true)
	p.client = nil
	fast("without a daemon", false)

	before := screen(t, p)
	time.Sleep(150 * time.Millisecond)
	p.Update(tickMsg(p.due))
	if after := screen(t, p); strings.Join(before, "\n") == strings.Join(after, "\n") {
		t.Error("the turn line doesn't move by the pane's own clock")
	}
}

func TestLogMakesRoomForTheNotice(t *testing.T) {
	s := full()
	for i := range 80 {
		s.Log = append(s.Log, transcript.LogEntry{ID: 10 + i, Who: "agent", Kind: "cmd", Text: fmt.Sprintf("command %d", i)})
	}
	p, _ := sessionPane(t, s)
	has(t, p, "command 79")
	p.Update(lostMsg{wire.ErrGone})
	has(t, p, "command 79")
	has(t, p, "reconnecting…")
}

func TestHiddenTab(t *testing.T) {
	testenv.Isolate(t)
	results := map[string]string{wire.MethodSessionFollow: `{"folded":null}`, wire.MethodStatus: rexUp}
	fake := startFake(t, "1", results)
	tab := newSessionTab()
	d := drive(t, tab, wire.EventFolds)
	conn := <-fake.conns
	hide := func(hidden bool) {
		t.Helper()
		send(conn, wire.Message{Event: wire.EventSessionHidden, Data: encode(t, wire.SessionHidden{Hidden: hidden})})
		d.untilTrue("hidden", func() bool { return tab.hidden == hidden })
	}
	// wait is the time that the pane would sleep now.
	wait := func(what string, least, most time.Duration) {
		t.Helper()
		if got := tab.wait(d.p, time.Unix(time.Now().Unix(), 0)); got < least || got > most {
			t.Errorf("%s: %v", what, got)
		}
	}
	const fast = 100 * time.Millisecond

	hide(true)
	s := full()
	s.Turn = session.Turn{At: time.Now().Unix() - 5}
	d.update(snapshot(t, s))
	wait("hidden at the start", maxWait, maxWait)
	hide(false)
	wait("shown", 0, fast)

	hide(true)
	wait("hidden again", maxWait, maxWait)
	d.p.due = time.Now().Add(maxWait) // the timer that then runs
	before := screen(t, d.p)
	time.Sleep(150 * time.Millisecond)
	hide(false)
	if strings.Join(before, "\n") == strings.Join(screen(t, d.p), "\n") {
		t.Error("the turn line is still old when the tab is shown")
	}
	if left := time.Until(d.p.due); left > fast {
		t.Errorf("the turn line moves only in %v", left)
	}

	hide(true)
	fake.stop(conn)
	d.until("reconnecting…")
	wait("without a daemon", 900*time.Millisecond, time.Second)
	fake = startFake(t, "1", results)
	conn = <-fake.conns
	d.untilTrue("connected", func() bool { return d.p.client != nil })
	wait("connected, not told yet", 0, fast)
	hide(true)
	wait("connected while hidden", maxWait, maxWait)
}

const (
	rexUp   = `{"version":"1","rex":{"connected":true},"agents":[]}`
	rexDown = `{"version":"1","rex":{"connected":false,"error":"refused"},"agents":[]}`
)

func TestRexComesAndGoes(t *testing.T) {
	testenv.Isolate(t)
	fake := startFake(t, "1", map[string]string{wire.MethodSessionFollow: `{"folded":null}`, wire.MethodStatus: rexUp})
	d := drive(t, newSessionTab(), wire.EventFolds)
	conn := <-fake.conns
	d.untilTrue("connected", func() bool { return d.p.client != nil })
	d.idle()
	status := func(result string) {
		t.Helper()
		fake.set(func() { fake.results[wire.MethodStatus] = result })
		send(conn, wire.Message{Event: wire.EventStatus})
	}
	status(rexDown)
	d.until("Not connected to Rex: refused")

	// Another error goes first, and a status doesn't take it away.
	refuse := func() {
		d.p.Update(answerMsg{client: d.p.client, err: &wire.Error{Code: wire.CodeFailed, Message: "no"}})
		has(t, d.p, "The daemon says: no")
	}
	refuse()
	keys(d.p, "j")
	has(t, d.p, "Not connected to Rex: refused")
	refuse()
	status(rexUp)
	d.untilTrue("the status", func() bool { return d.p.noRex == "" })
	has(t, d.p, "The daemon says: no")
	press(d.p, 1, 1)
	hasnt(t, d.p, "The daemon says")
}

func TestDaemonThatDoesntAnswer(t *testing.T) {
	testenv.Isolate(t)
	old := callTimeout
	t.Cleanup(func() { callTimeout = old })
	callTimeout = 200 * time.Millisecond
	fake := startFake(t, "1", map[string]string{wire.MethodSessionFollow: `{"folded":["Gate"]}`, wire.MethodStatus: rexUp})
	fake.set(func() { fake.mute = wire.MethodSessionFollow })
	tab := newSessionTab()
	d := drive(t, tab, wire.EventFolds)
	d.untilTrue("the folds", func() bool { return tab.state.Folded["Gate"] })
	if len(fake.conns) != 2 {
		t.Errorf("%d connections", len(fake.conns))
	}
}

func TestSettingsMayOpenSlowly(t *testing.T) {
	testenv.Isolate(t)
	old := callTimeout
	t.Cleanup(func() { callTimeout = old })
	callTimeout = 200 * time.Millisecond
	fake := startFake(t, "1", map[string]string{wire.MethodSessionFollow: `{"folded":[]}`, wire.MethodStatus: rexUp})
	fake.set(func() { fake.mute = wire.MethodSettingsOpen })
	d := drive(t, newSessionTab(), wire.EventFolds)
	<-fake.conns
	d.untilTrue("connected", func() bool { return d.p.client != nil })
	d.idle()
	d.update(tea.KeyPressMsg{Code: ',', Text: ","})
	began, limit := time.Now(), 2*callTimeout
	d.start(func() tea.Msg { time.Sleep(limit); return nil })
	d.untilTrue("more than the usual limit", func() bool { return time.Since(began) >= limit })
	if !d.p.calling {
		t.Error("it didn't wait for the answer")
	}
}

func TestSessionConnection(t *testing.T) {
	testenv.Isolate(t)
	fake := startFake(t, "1", map[string]string{
		wire.MethodSessionFollow: `{"folded":["Gate"]}`, wire.MethodStatus: rexUp,
	})
	tab := newSessionTab()
	d := drive(t, tab, wire.EventFolds)
	const (
		subscribed = `subscribe {"event":"folds_changed"}`
		status     = `subscribe {"event":"status_changed"}`
	)
	conn := <-fake.conns
	fake.called(subscribed)
	d.untilTrue("folds", func() bool { return tab.state.Folded["Gate"] })
	d.idle()
	fake.called("session_follow", status, "status")

	s := full()
	event := func(name string, data any) {
		send(conn, wire.Message{Event: name, Data: encode(t, data)})
	}
	event(wire.EventSessionSnapshot, s)
	d.until("▸ GATE")
	event(wire.EventFolds, wire.Folds{Folded: []string{"Log"}})
	d.until("▸ LOG")
	has(t, d.p, "GATE")
	hasnt(t, d.p, "▸ GATE")

	// Quick keys reach the daemon in their order.
	for i := range 6 {
		tab.pin(d.p, fmt.Sprint(i))
	}
	tab.pin(d.p, "b")
	tab.fold(d.p, "Plan")
	d.update(nil)
	d.update(tea.WindowSizeMsg{Width: 61, Height: 60})
	d.idle()
	for i := range 6 {
		fake.called(fmt.Sprintf(`session_pin {"block":"%d"}`, i))
	}
	fake.called(`session_pin {"block":"b"}`, `session_fold {"box":"Plan","folded":true}`)

	// The last picture stays without a daemon, and can still be used.
	fake.stop(conn)
	d.until("reconnecting…")
	has(t, d.p, "Fix the login form")
	clickID(t, d.p, "show:tests")
	has(t, d.p, "go test ./seen")

	fake = startFake(t, "1", map[string]string{
		wire.MethodSessionFollow: `{"folded":null}`,
		wire.MethodStatus:        `{"version":"1","rex":{"connected":false,"error":"refu\u001b[2Jsed"},"agents":[]}`,
	})
	conn = <-fake.conns
	d.until("Not connected to Rex: refused")
	hasnt(t, d.p, "reconnecting…")
	fake.called(subscribed, "session_follow", `session_pin {"block":"b"}`, status, "status")

	d.update(tea.KeyPressMsg{Code: tea.KeyEscape})
	d.idle()
	fake.called(`session_pin {"block":""}`)
	d.update(tea.KeyPressMsg{Code: tea.KeyEscape})
	d.idle()
	if len(fake.calls) != 0 {
		t.Errorf("Esc without a pin called %s", <-fake.calls)
	}

	// Another version is final.
	fake.stop(conn)
	fake = startFake(t, "2", nil)
	d.until("but the daemon is 2")
	<-fake.conns
	select {
	case <-fake.conns:
		t.Error("connected again")
	case <-time.After(300 * time.Millisecond):
	}
}

// talking is full with a conversation, where two requests wait for the user.
func talking() session.Snapshot {
	s := full()
	s.Talk = session.Talk{
		Chat: []session.ChatLine{
			{Post: 7, From: "claude-1", To: "codex-1", Asked: 1, Text: "May I drop it?"},
			{Post: 8, Reply: true, From: "codex-1", State: "held", Text: "ask the user"},
		},
		Held: []session.Held{
			{Request: 42, Name: "codex-1", From: "claude-1", Why: "ask the user"},
			{Request: 43, Name: "pi-1", From: "claude-1", Why: "too risky"},
		},
	}
	return s
}

func newTalking(t *testing.T) *sidecar {
	t.Helper()
	s := newSidecar(t, 61, 60)
	s.Update(snapshot(t, talking()))
	return s
}

// answers gives the last call its answer, or with an error a refusal.
func (s *sidecar) answers(result any, err error) {
	s.t.Helper()
	c := s.calls[len(s.calls)-1]
	s.calls = s.calls[:len(s.calls)-1]
	s.Update(answerMsg{client: s.client, call: c, result: encode(s.t, result), err: err})
	s.calling = true // so that the next call stays in the list too
}

func question42(state, text string) wire.TalkPosts {
	return wire.TalkPosts{Threads: []wire.TalkThread{{ID: 3, Posts: []wire.TalkPost{
		{ID: 7, Kind: "ask", Text: text, Requests: []wire.TalkRequest{{ID: 41, State: "answered"}, {ID: 42, State: state}}},
		{ID: 8, Kind: "hold", Request: 42, Text: "ask the user"},
	}}}}
}

const readsHeld = `talk_read {"request":42,"json":true}`

// opensHeld is a pane with the input for request 42.
func opensHeld(t *testing.T) *sidecar {
	t.Helper()
	s := newTalking(t)
	clickID(t, s.pane, "held:42")
	s.answers(question42("held", "May I drop it?"), nil)
	has(t, s.pane, "claude-1 asks codex-1 · request 42\nMay I drop it?\n› ▏\n")
	return s
}

func TestClickOnAMessage(t *testing.T) {
	s := newTalking(t)
	clickID(t, s.pane, "post:8")
	s.called(`view_open {"post":8}`)
	clickID(t, s.pane, "post:7")
	s.answers(nil, &wire.Error{Code: "failed", Message: "post 7 isn't in this tab"})
	has(t, s.pane, "The daemon says: post 7 isn't in this tab")
}

func TestDashboardFromChat(t *testing.T) {
	const opens = `dashboard_open {"for":"sidecar-1"}`
	s := newTalking(t)
	s.tab.block = "sidecar-1"
	clickID(t, s.pane, session.DashboardPrefix)
	s.called(opens)
	clickID(t, s.pane, "post:8")
	s.called(`view_open {"post":8}`)

	keys(s.pane, "n", "n")
	if s.tab.state.Focus != "Chat" {
		t.Fatalf("%s is highlighted", s.tab.state.Focus)
	}
	keys(s.pane, "enter")
	s.called(opens)
	has(t, s.pane, "May I drop it?") // still open

	clickID(t, s.pane, "fold:Chat")
	s.called(`session_fold {"box":"Chat","folded":true}`)
	keys(s.pane, "enter")
	s.called(opens)
	keys(s.pane, "n", "enter")
	s.called(`session_fold {"box":"Main","folded":true}`)
}

func TestAnswerAHeldRequest(t *testing.T) {
	s := newTalking(t)
	clickID(t, s.pane, "held:42")
	hasnt(t, s.pane, "› ▏") // not before there is the question
	s.called(readsHeld)
	s = opensHeld(t)

	// Every key is text, also those of the tabs and of Session.
	s.plugins(changes)
	keys(s.pane, "y", "space", "1", ",", "f", "é", "tab", "left", "backspace")
	s.Update(tea.PasteMsg{Content: "o\x1b[2Jk\n"})
	s.calls = slices.DeleteFunc(s.calls, func(c call) bool { return c.method == wire.MethodPluginShow })
	s.called()
	has(t, s.pane, "› y 1,fok▏")

	// Another tab has its own keys, and a new snapshot changes nothing.
	clickID(t, s.pane, "tab:changes")
	hasnt(t, s.pane, "› y 1,fok▏")
	keys(s.pane, "1")
	s.Update(snapshot(t, full()))
	has(t, s.pane, "› y 1,fok▏")
	s.calls = nil

	keys(s.pane, "enter", "enter", "x", "backspace")
	s.Update(tea.PasteMsg{Content: "more"})
	has(t, s.pane, "Sending…")
	has(t, s.pane, "The daemon hasn't answered yet, so this wasn't added.")
	if len(s.calls) != 1 || s.calls[0].params != (wire.TalkReply{Request: 42, Text: "y 1,fok"}) || s.calls[0].method != "held_answer" {
		t.Fatalf("calls %+v", s.calls)
	}
	s.answers(wire.TalkPosted{}, nil)
	has(t, s.pane, "Request 42 is answered.")
	hasnt(t, s.pane, "y 1,fok")
	keys(s.pane, "f")
	has(t, s.pane, "gate-file")
}

func TestCancelledInput(t *testing.T) {
	s := opensHeld(t)
	keys(s.pane, "n", "o", "esc")
	hasnt(t, s.pane, "May I drop it?\n›")
	keys(s.pane, "enter")
	s.called()

	// Nothing is sent without a text either.
	s = opensHeld(t)
	keys(s.pane, "space", "enter", "backspace", "backspace", "enter")
	s.called()
	has(t, s.pane, "› ▏")
}

func TestCancelAHeldRequest(t *testing.T) {
	s := opensHeld(t)
	press(s.pane, 50, s.height-1) // beside the words
	s.called()
	clickID(t, s.pane, "cancel:42")
	clickID(t, s.pane, "cancel:42")
	if len(s.calls) != 1 {
		t.Errorf("%d calls", len(s.calls))
	}
	s.answers(nil, nil)
	has(t, s.pane, "Request 42 is cancelled.")
	hasnt(t, s.pane, "✗ Cancel")

	s = opensHeld(t)
	clickID(t, s.pane, "cancel:42")
	s.called(`held_cancel {"request":42}`)
}

func TestRequestAnsweredMeanwhile(t *testing.T) {
	for _, state := range []string{"answered", "cancelled", "expired"} {
		s := newTalking(t)
		clickID(t, s.pane, "held:42")
		s.answers(question42(state, "May I drop it?"), nil)
		has(t, s.pane, "Request 42 is already "+state+".")
		hasnt(t, s.pane, "› ▏")
	}

	// What is typed stays, also when nobody knows whether it was saved.
	s := opensHeld(t)
	keys(s.pane, "n", "o", "enter")
	s.answers(nil, &wire.Error{Code: "failed", Message: "request 42 is already answered, so nothing was changed"})
	has(t, s.pane, "The daemon says: request 42 is already answered")
	has(t, s.pane, "› no▏")
	has(t, s.pane, "Enter answers")
	keys(s.pane, "!", "enter")
	s.Update(lostMsg{wire.ErrGone})
	has(t, s.pane, "reconnecting…")
	keys(s.pane, "!", "enter")
	has(t, s.pane, "› no!!▏")
	s.client, s.calling = &wire.Client{}, true
	keys(s.pane, "enter")
	s.called(`held_answer {"request":42,"text":"no!!"}`)
}

func TestTypedAnswerIsKept(t *testing.T) {
	s := opensHeld(t)
	clickID(t, s.pane, "held:43") // without a text the other one takes its place
	s.called(`talk_read {"request":43,"json":true}`)
	keys(s.pane, "n", "o")
	clickID(t, s.pane, "held:43")
	has(t, s.pane, "Send or close your answer to request 42 first.")
	clickID(t, s.pane, "held:42")
	s.called()
	has(t, s.pane, "› no▏")

	s.Update(tea.PasteMsg{Content: strings.Repeat("a", maxTyped)})
	has(t, s.pane, "An answer can have 10000 bytes here, so this wasn't added.")
	has(t, s.pane, "› no▏")

	// The text was typed between the click and the question.
	s = opensHeld(t)
	clickID(t, s.pane, "held:42")
	keys(s.pane, "n", "o")
	s.answers(question42("held", "May I drop it?"), nil)
	has(t, s.pane, "› no▏")
}

func TestLongQuestionFromAnAgent(t *testing.T) {
	s := newTalking(t)
	clickID(t, s.pane, "held:42")
	s.answers(question42("held", "a\x1b[2Jb\u202e\x00 TOKEN=abcdef\r\nend "+strings.Repeat("word ", 40_000)), nil)
	has(t, s.pane, "\nab TOKEN=••• end word")
	has(t, s.pane, "\n… click to read it all\n› ▏\n")
	clickID(t, s.pane, "question:42")
	s.called(`view_open {"request":42}`)
	has(t, s.pane, "› ▏")
	for _, size := range [][2]int{{1, 1}, {3, 2}, {12, 8}, {200, 300}} {
		s.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if got := screen(t, s.pane); len(got) != size[1] {
			t.Errorf("%d rows of %d", len(got), size[1])
		}
	}
}

// realSidecar has everything real but Rex and the agents: the sidecar that the daemon
// opened, the daemon, and its database.
type realSidecar struct {
	*driver
	t     *testing.T
	paths paths.Paths
	rex   *rextest.Server
	shell *wire.Client // in the pane of claude-1
}

func newRealSidecar(t *testing.T) *realSidecar {
	t.Helper()
	testenv.Isolate(t)
	t.Setenv("TMPDIR", t.TempDir())
	server := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+server.Socket)
	p, err := paths.New()
	must(t, err)
	_, asked := server.AddTab(server.AddSession("work"), "api")
	ourselves := func(argv0 string) rex.Process {
		return rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: argv0, Cwd: p.Home}}
	}
	server.SetProcess(asked, ourselves("claude"))
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- daemon.Run(ctx, p, "1", false) }()
	t.Cleanup(func() { stop(); must(t, <-ended) })
	r := &realSidecar{t: t, paths: p, rex: server}
	testenv.Eventually(t, "the sidecar", func() bool { return r.panes()["Sidecar: api"] != "" })
	sidecar := r.panes()["Sidecar: api"]
	server.SetProcess(sidecar, ourselves("raptorpack"))
	r.shell, err = wire.Dial(t.Context(), p.Socket(), wire.Hello{Version: "1", Role: "cli", Block: asked})
	must(t, err)
	t.Cleanup(r.shell.Close)
	tab := newSessionTab()
	tab.block = sidecar
	r.driver = driveAt(t, Options{Socket: p.Socket(), Version: "1", Block: sidecar}, tab, wire.EventFolds)
	r.update(tea.WindowSizeMsg{Width: 100, Height: 60})
	return r
}

// panes are ours, by label.
func (r *realSidecar) panes() map[string]string {
	var ui struct {
		Panes map[string]struct{ Label string }
	}
	data, _ := os.ReadFile(r.paths.UI())
	_ = json.Unmarshal(data, &ui) // there is none before the sidecar
	found := map[string]string{}
	for block, pane := range ui.Panes {
		found[pane.Label] = block
	}
	return found
}

func (r *realSidecar) click(id string) {
	r.t.Helper()
	r.idle()
	r.update(clickOn(r.t, r.p, id))
	r.idle()
}

func TestUserAnswersThroughTheDaemon(t *testing.T) {
	d := newRealSidecar(t)
	shell, panes, click := d.shell, d.panes, d.click
	holds := func(question string) (request int64) {
		t.Helper()
		var posted wire.TalkPosted
		testenv.Eventually(t, "the agent's name", func() bool {
			return shell.Call(t.Context(), wire.MethodTalkAsk, wire.TalkAsk{Agents: "claude-1", Text: question}, &posted) == nil
		})
		request = posted.Requests[0].ID
		must(t, shell.Call(t.Context(), wire.MethodTalkHold, wire.TalkReply{Request: request, Text: "may I"}, nil))
		return request
	}
	last := func(request int64) wire.TalkPost {
		t.Helper()
		var found wire.TalkPosts
		must(t, shell.Call(t.Context(), wire.MethodTalkRead, wire.TalkRead{Request: request, JSON: true}, &found))
		return found.Threads[0].Posts[len(found.Threads[0].Posts)-1]
	}

	first := holds("drop the table?")
	d.until("holds request")
	click("post:1")
	if panes()["View: post 1"] == "" {
		t.Errorf("no float in %v", panes())
	}
	pages, err := filepath.Glob(filepath.Join(os.TempDir(), "raptorpack-*.txt"))
	if must(t, err); len(pages) != 1 {
		t.Fatalf("%d files", len(pages))
	}
	if text, err := os.ReadFile(pages[0]); err != nil || !strings.Contains(string(text), "\n  drop the table?\n") {
		t.Errorf("the float shows %q, %v", text, err)
	}

	types := func(text string) {
		for _, key := range text {
			d.update(tea.KeyPressMsg{Code: key, Text: string(key)})
		}
	}
	click(fmt.Sprintf("held:%d", first))
	has(t, d.p, "drop the table?\n› ▏")
	types("no, keep it")
	d.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	d.until(fmt.Sprintf("Request %d is answered.", first))
	if got := last(first); got.From.Author != "user" || got.Kind != "answer" || got.Text != "no, keep it" {
		t.Errorf("saved %+v", got)
	}
	d.until("↳ you  no, keep it")

	second := holds("and now?")
	d.until(fmt.Sprintf("holds request %d", second))
	click(fmt.Sprintf("held:%d", second))
	types("yes")
	must(t, shell.Call(t.Context(), wire.MethodTalkAnswer, wire.TalkReply{Request: second, Text: "done"}, nil))
	d.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	d.until(fmt.Sprintf("request %d is already answered, so nothing was changed", second))
	has(t, d.p, "› yes▏")
	if got := last(second); got.Text != "done" {
		t.Errorf("saved %+v", got)
	}
	d.update(tea.KeyPressMsg{Code: tea.KeyEscape})

	third := holds("sure?")
	d.until(fmt.Sprintf("holds request %d", third))
	click(fmt.Sprintf("held:%d", third))
	click(fmt.Sprintf("cancel:%d", third))
	d.until(fmt.Sprintf("Request %d is cancelled.", third))
	err = shell.Call(t.Context(), wire.MethodTalkAnswer, wire.TalkReply{Request: third, Text: "late"}, nil)
	if failed, ok := errors.AsType[*wire.Error](err); !ok || !strings.Contains(failed.Message, "already cancelled") {
		t.Errorf("an answer after that gives %v", err)
	}
}

func TestSidecarOpensTheDashboard(t *testing.T) {
	d := newRealSidecar(t)
	testenv.Eventually(t, "the agent's name", func() bool {
		return d.shell.Call(t.Context(), wire.MethodTalkAsk, wire.TalkAsk{Agents: "claude-1", Text: "ready?"}, nil) == nil
	})
	d.until("ready?")
	d.click(session.DashboardPrefix)
	if d.panes()["Agent Dashboard"] == "" {
		t.Errorf("no Dashboard in %v, the pane says %q", d.panes(), d.p.notice)
	}
}

// withRuns is full with Hub runs, where b is the pane of a partner.
func withRuns() session.Snapshot {
	s := full()
	now := time.Now().Unix()
	s.Runs = []session.Run{
		{ID: "agy-1", External: true, Agent: agent.Agy, State: hub.Done, Start: now - 50, End: now - 20, Answer: true, Output: "All good."},
		{ID: "codex-1", External: true, Agent: agent.Codex, Kind: hub.Interactive, State: hub.Running, Start: now - 40, Open: true, Docked: true},
		{ID: "codex-2", External: true, Agent: agent.Codex, Kind: hub.Interactive, State: hub.Running, Start: now - 30, Open: true, Minimized: true},
		{ID: "codex-p", Block: "b", Agent: agent.Codex, Kind: hub.Partner, State: hub.Running, Start: now - 30, Open: true},
	}
	return s
}

func TestClicksOnRuns(t *testing.T) {
	s := newSidecar(t, 61, 60)
	s.Update(snapshot(t, withRuns()))
	for _, id := range []string{"agy-1", "codex-1", "codex-2"} {
		clickID(t, s.pane, "run:"+id)
	}
	s.called() // only opens the lane
	has(t, s.pane, "All good.")
	for _, c := range []struct{ id, calls string }{
		{"run-open:codex-1", `hub_toggle {"id":"codex-1","open":true}`},
		{"run-float:codex-1", `hub_float {"id":"codex-1"}`},
		{"run-dock:codex-2", `hub_dock {"id":"codex-2"}`},
		{"run-stop:codex-2", `hub_stop {"id":"codex-2"}`},
		{"run-read:agy-1", `view_open {"run":"agy-1"}`},
	} {
		clickID(t, s.pane, c.id)
		s.called(c.calls)
	}

	stop := clickOn(t, s.pane, "run-stop:codex-2")
	s.Update(tea.MouseClickMsg{X: stop.X - 1, Y: stop.Y, Button: tea.MouseLeft}) // between two buttons
	s.called()
	clickID(t, s.pane, "run-stop:codex-2")
	s.answers(nil, &wire.Error{Code: "failed", Message: "the run's pane didn't close"})
	has(t, s.pane, "The daemon says: the run's pane didn't close")

	clickID(t, s.pane, "run:agy-1")
	hasnt(t, s.pane, "All good.")

	partner := withRuns()
	partner.Selected = "b"
	s.Update(snapshot(t, partner))
	clickID(t, s.pane, "run-stop:codex-p")
	s.called(`hub_stop {"id":"codex-p"}`)

	// Another session starts with closed lanes.
	partner.Session = "s2"
	s.Update(snapshot(t, partner))
	hasnt(t, s.pane, "run-float")
	hasnt(t, s.pane, "[Float]")
}

// The keys and clicks of the input for a held request stay its own beside open lanes.
func TestRunsBesideAnOpenInput(t *testing.T) {
	s := opensHeld(t)
	both := talking()
	both.Runs = withRuns().Runs
	s.Update(snapshot(t, both))
	keys(s.pane, "n", "o")
	clickID(t, s.pane, "run:codex-2")
	clickID(t, s.pane, "run-stop:codex-2")
	s.called(`hub_stop {"id":"codex-2"}`)
	has(t, s.pane, "› no▏")
}

func TestHubRunsThroughTheDaemon(t *testing.T) {
	d := newRealSidecar(t)
	starts := func(task string) string {
		t.Helper()
		var run wire.HubStarted
		testenv.Eventually(t, "a run", func() bool {
			return d.shell.Call(t.Context(), wire.MethodHubStart, wire.HubStart{Agent: "codex", Task: task}, &run) == nil
		})
		return run.ID
	}
	ends := func(run, how string) {
		t.Helper()
		must(t, os.MkdirAll(d.paths.Hub(), 0o700))
		must(t, os.WriteFile(filepath.Join(d.paths.Hub(), run+".exit"), fmt.Appendf(nil, "%s %d\n", how, time.Now().Unix()), 0o600))
	}

	first := starts("review")
	d.until("● 1: ↗ codex review")
	click := d.click
	click("run:" + first)
	d.until("  running · float open")
	must(t, os.MkdirAll(d.paths.Hub(), 0o700))
	must(t, os.WriteFile(d.paths.HubAnswer(first), []byte("All good.\n"), 0o600))
	ends(first, "done 0")
	d.until("✓ 1: ↗ codex review")
	d.until("  All good.")
	click("run-read:" + first)
	if d.panes()["View: answer of "+first] == "" {
		t.Errorf("no float in %v", d.panes())
	}

	second := starts("look")
	d.until("● 2: ↗ codex look")
	click("run:" + second)
	d.until("  running · float open")
	click("run-stop:" + second)
	must(t, d.shell.Call(t.Context(), wire.MethodHubStop, wire.HubStop{ID: second}, nil)) // as a second click would
	d.until("■ 2: ↗ codex look")
	d.until("  stopped · float closed")
	var found wire.HubRuns
	must(t, d.shell.Call(t.Context(), wire.MethodHubStatus, wire.HubStatus{ID: second}, &found))
	if got := found.Runs[0]; got.Status != "stopped" || got.StoppedBy != "hub" || got.Layer != "closed" {
		t.Errorf("after the click it is %+v", got)
	}

	third := starts("fix")
	must(t, os.WriteFile(d.paths.HubErr(third), []byte("Reading\nno access\n"), 0o600))
	ends(third, "failed 1")
	d.until("✗ 3: ↗ codex fix")
	click("run:" + third)
	d.until("  no access")
}
