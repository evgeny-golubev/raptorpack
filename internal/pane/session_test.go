package pane

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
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
	for y := range p.height {
		for x := range p.width {
			if p.at(x, y) == id {
				press(p, x, y)
				return
			}
		}
	}
	t.Fatalf("nothing to click for %s in:\n%s", id, strings.Join(screen(t, p), "\n"))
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
		for y := range p.page {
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
