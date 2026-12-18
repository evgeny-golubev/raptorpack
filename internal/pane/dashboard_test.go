package pane

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// fourAgents are in two sessions: a blocked and a working one in work › api, a
// done one in home › site and an idle one in home › docs, which reported last.
func fourAgents() dashboard.Snapshot {
	now := time.Now().Unix()
	used := 41.0
	agents := []dashboard.Agent{
		{SessionID: "s1", Session: "work", TabID: "w1", Tab: "api", BlockID: "b1", Agent: agent.Claude, Name: "claude-1",
			Chat: "work/api", Title: "Release notes", State: rex.PaneBlocked, Msg: "Allow Bash: git push?", Updated: now - 120,
			Model: "Opus 5.5", Effort: "high", Used: &used, Folder: "/src/app", Order: 0,
			Runs: []dashboard.Run{{At: now - 300, Text: "Write the notes", Last: true}}},
		{SessionID: "s1", Session: "work", TabID: "w1", Tab: "api", BlockID: "b2", Agent: agent.Codex, Name: "codex-1",
			Chat: "work/api", Title: "Parser", State: rex.PaneWorking, Updated: now - 60, Order: 1},
		{SessionID: "s2", Session: "home", TabID: "w2", Tab: "site", BlockID: "b3", Agent: agent.Pi, Name: "pi-1",
			Chat: "home/site", Title: "Styles", State: rex.PaneDone, Updated: now - 30, Order: 2},
		{SessionID: "s2", Session: "home", TabID: "w3", Tab: "docs", BlockID: "b4", Agent: agent.Claude,
			Title: "Guide", State: rex.PaneIdle, Updated: now - 10, Order: 3},
	}
	dashboard.Sort(agents)
	return dashboard.Snapshot{Agents: agents, RunsRead: true}
}

// board is a Dashboard without a daemon, whose calls stay in pane.calls.
type board struct {
	*pane
	t      *testing.T
	view   *dashboardView
	closed int
}

func newBoard(t *testing.T, at DashboardPlace, width, height int) *board {
	t.Helper()
	b := &board{t: t}
	b.view = newDashboardView(at, func() { b.closed++ })
	b.pane = &pane{content: b.view, client: &wire.Client{}, calling: true}
	b.Update(tea.WindowSizeMsg{Width: width, Height: height})
	has(t, b.pane, "Looking for agents…")
	b.show(fourAgents())
	return b
}

func (b *board) show(s dashboard.Snapshot) {
	b.t.Helper()
	b.Update(wire.Event{Name: wire.EventDashboardSnapshot, Data: encode(b.t, s)})
}

func (b *board) selects(want string) {
	b.t.Helper()
	if b.view.selected != want {
		b.t.Errorf("%s is selected, want %s", b.view.selected, want)
	}
}

func (b *board) called(want ...string) {
	b.t.Helper()
	var got []string
	for _, c := range b.calls {
		got = append(got, c.method+" "+string(encode(b.t, c.params)))
	}
	b.calls = nil
	if !slices.Equal(got, want) {
		b.t.Errorf("called\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// answer gives the last call its answer, or with an error a refusal.
func (b *board) answer(result any, err error) {
	b.t.Helper()
	c := b.calls[len(b.calls)-1]
	b.calls = b.calls[:len(b.calls)-1]
	b.Update(answerMsg{client: b.client, call: c, result: encode(b.t, result), err: err})
	b.calling = true // so that the next call stays in the list too
}

// readsChat has the Dashboard ask for the selected tab's threads at once.
func (b *board) readsChat(address string) {
	b.t.Helper()
	b.calling, b.calls, b.view.chatAt = false, nil, time.Time{}
	s := b.view.shown()
	b.view.follow(b.pane, s.spaces[s.space], time.Now())
	b.calling = true
	want := `talk_read {"tab":"` + address + `","json":true}`
	if len(b.calls) != 1 || b.calls[0].method+" "+string(encode(b.t, b.calls[0].params)) != want {
		b.t.Fatalf("%d calls, want %s", len(b.calls), want)
	}
}

func TestDashboardLayout(t *testing.T) {
	b := newBoard(t, DashboardPlace{}, 160, 40)
	got := screen(t, b.pane)
	if len(got) != 40 || !strings.HasPrefix(got[0], " Agent Dashboard") || !strings.Contains(got[39], "q close") {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
	if !strings.HasPrefix(got[2], "1 needs you · 1 working · 1 done · 1 idle") || !strings.HasSuffix(got[2], "All sessions · a") {
		t.Errorf("counts %q", got[2])
	}
	b.selects("b4") // the newest
	for _, part := range []string{"TABS · 3", "work", "home", "› ○ docs", "IDLE · 1", "Claude · Guide", "CHAT", "LAST ACTIVITY (1 HOUR)", "Write the notes"} {
		has(t, b.pane, part)
	}
	hasnt(t, b.pane, "Allow Bash") // another tab's card
	keys(b.pane, "k", "k")
	has(t, b.pane, "Allow Bash: git push?")
	has(t, b.pane, "codex-1 · Parser")
	has(t, b.pane, "work › api") // all sessions, so the card names its session
}

func TestDashboardKeys(t *testing.T) {
	b := newBoard(t, DashboardPlace{}, 160, 40)
	// The tabs, the most urgent first: api, then site and docs.
	for _, c := range []struct{ key, want string }{
		{"k", "b3"}, {"up", "b1"}, {"k", "b1"}, {"l", "b2"}, {"right", "b2"}, {"h", "b1"}, {"left", "b1"},
		{"l", "b2"}, {"j", "b3"}, {"down", "b4"}, {"j", "b4"},
	} {
		keys(b.pane, c.key)
		if b.view.selected != c.want {
			t.Errorf("after %s %s is selected, want %s", c.key, b.view.selected, c.want)
		}
	}
	b.called()

	keys(b.pane, "enter")
	b.called(`dashboard_jump {"block_id":"b4"}`)

	keys(b.pane, "k", "k") // api, which has a chat
	b.readsChat("work/api")
	var posts []wire.TalkPost
	for i := range 40 {
		posts = append(posts, wire.TalkPost{ID: int64(i + 1), From: wire.TalkSpeaker{Author: "user"}, Kind: "say", At: time.Now().Unix(), Text: "post"})
	}
	b.answer(threadsOf(posts...), nil)
	keys(b.pane, "tab")
	has(t, b.pane, "Tab agents")
	if !b.view.chat.Focus {
		t.Error("Tab didn't move to the chat")
	}
	page := b.view.chat.Page - 1
	for _, c := range []struct {
		key    string
		scroll int
	}{{"k", 1}, {"up", 2}, {"j", 1}, {"down", 0}, {"down", 0}, {"pgup", page}, {"pgup", 2 * page}, {"pgdown", page}, {"pgdown", 0}} {
		keys(b.pane, c.key)
		if b.view.chat.Scroll != c.scroll {
			t.Errorf("after %s the chat is %d back, want %d", c.key, b.view.chat.Scroll, c.scroll)
		}
	}
	keys(b.pane, "l") // only the agents take it
	b.selects("b1")
	keys(b.pane, "enter")
	b.called(`dashboard_jump {"block_id":"b1"}`)
	keys(b.pane, "tab")
	has(t, b.pane, "↑↓ tab · ←→ agent")

	keys(b.pane, "a")
	has(t, b.pane, "This session · a")
	keys(b.pane, "a")
	has(t, b.pane, "All sessions · a")

	if b.closed != 0 {
		t.Fatal("closed early")
	}
	keys(b.pane, "q")
	keys(b.pane, "esc")
	if b.closed != 2 {
		t.Errorf("q and Esc closed it %d times", b.closed)
	}
	b.called()
}

func TestDashboardScrolls(t *testing.T) {
	b := newBoard(t, DashboardPlace{}, 100, 14)
	keys(b.pane, "k", "k") // api, with two cards
	b.selects("b1")
	keys(b.pane, "space")
	if b.scroll == 0 {
		t.Error("space didn't scroll")
	}
	keys(b.pane, "l") // the selected card comes back into view
	has(t, b.pane, "codex-1 · Parser")
	keys(b.pane, "g")
	if b.scroll != 0 {
		t.Errorf("g left it at %d", b.scroll)
	}
	keys(b.pane, "tab")
	has(t, b.pane, "CHAT")
}

func TestDashboardClicks(t *testing.T) {
	b := newBoard(t, DashboardPlace{}, 160, 40)
	clickID(t, b.pane, dashboard.SpacePrefix+"s1/w1")
	b.selects("b1")
	clickID(t, b.pane, dashboard.SpacePrefix+"s1/w1") // the same tab keeps its agent
	b.selects("b1")
	clickID(t, b.pane, dashboard.AgentPrefix+"b2")
	b.selects("b2")
	b.called()
	clickID(t, b.pane, dashboard.AgentPrefix+"b2")
	b.called(`dashboard_jump {"block_id":"b2"}`)

	// In the chat no card looks selected, so a click only selects.
	keys(b.pane, "tab")
	clickID(t, b.pane, dashboard.AgentPrefix+"b2")
	b.called()
	if b.view.chat.Focus {
		t.Error("a click on a card left the focus in the chat")
	}

	clickID(t, b.pane, scopeID)
	has(t, b.pane, "This session · a")
	clickID(t, b.pane, scopeID)
	has(t, b.pane, "All sessions · a")
}

func TestDashboardGoesToAnAgent(t *testing.T) {
	for _, float := range []bool{false, true} {
		b := newBoard(t, DashboardPlace{Float: float}, 160, 40)
		keys(b.pane, "enter")
		b.answer(nil, &wire.Error{Code: wire.CodeFailed, Message: "the agent isn't in Rex: it may have closed"})
		has(t, b.pane, "The daemon says: the agent isn't in Rex")
		keys(b.pane, "enter")
		b.answer(nil, nil)
		if want := map[bool]int{false: 0, true: 1}[float]; b.closed != want {
			t.Errorf("float %v: closed %d times, want %d", float, b.closed, want)
		}
	}
}

func TestDashboardResize(t *testing.T) {
	b := newBoard(t, DashboardPlace{}, 160, 40)
	keys(b.pane, "k", "k", "l")
	for _, size := range [][2]int{{1, 1}, {2, 3}, {20, 5}, {40, 12}, {60, 20}, {100, 30}, {160, 40}, {240, 60}} {
		b.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if got := screen(t, b.pane); len(got) != size[1] {
			t.Errorf("%v: %d rows", size, len(got))
		}
		if size[0] >= 60 && size[1] >= 20 {
			has(t, b.pane, "codex-1 · Parser") // the selected card stays in view
		}
	}
	b.selects("b2")
}

func TestDashboardSessions(t *testing.T) {
	b := newBoard(t, DashboardPlace{Session: "s1"}, 160, 40)
	b.selects("b4")
	keys(b.pane, "a")
	b.selects("b2") // b4 isn't in this session: the newest of it
	got := screen(t, b.pane)
	if !strings.HasPrefix(got[2], "1 needs you · 1 working  ") || !strings.HasSuffix(got[2], "This session · a") {
		t.Errorf("counts %q", got[2])
	}
	has(t, b.pane, "TABS · 1")
	hasnt(t, b.pane, "work › api") // one session: the card has only its tab
	keys(b.pane, "j")
	b.selects("b2")
	keys(b.pane, "a")
	b.selects("b2") // still shown
	has(t, b.pane, "TABS · 3")

	b = newBoard(t, DashboardPlace{}, 160, 40) // the session isn't known
	keys(b.pane, "a")
	has(t, b.pane, "No agents")
	has(t, b.pane, "No coding agents are running in this session. Press a for all sessions.")
	keys(b.pane, "enter", "j", "l")
	b.called()
	keys(b.pane, "a")
	b.selects("b4")
}

func TestDashboardStartsOnATab(t *testing.T) {
	b := newBoard(t, DashboardPlace{Tab: "w1"}, 160, 40)
	b.selects("b1")
	b.show(fourAgents())
	b.selects("b1")

	b = newBoard(t, DashboardPlace{Tab: "gone"}, 160, 40)
	b.selects("b4")
}

func TestDashboardAgentCloses(t *testing.T) {
	b := newBoard(t, DashboardPlace{}, 160, 40)
	keys(b.pane, "k") // site
	b.selects("b3")
	s := fourAgents()
	s.Agents = slices.DeleteFunc(s.Agents, func(a dashboard.Agent) bool { return a.BlockID == "b3" })
	b.show(s)
	b.selects("b4") // the one in its place
	hasnt(t, b.pane, "site")
	keys(b.pane, "enter")
	b.called(`dashboard_jump {"block_id":"b4"}`)

	s.Agents = s.Agents[:2]
	b.show(s)
	b.selects("b2") // the last one
	b.show(dashboard.Snapshot{RunsRead: true})
	has(t, b.pane, "No coding agents are running in Rex.")
	keys(b.pane, "enter", "j", "h", "tab", "k")
	b.called()
	b.show(fourAgents())
	b.selects("b2") // still selected
}

func TestDashboardRunsCut(t *testing.T) {
	b := newBoard(t, DashboardPlace{}, 160, 40)
	s := fourAgents()
	for i := range s.Agents {
		s.Agents[i].Runs = nil
	}
	s.RunsCut = true
	b.show(s)
	has(t, b.pane, "Too many runs to show.")
}

func threadsOf(posts ...wire.TalkPost) wire.TalkPosts {
	return wire.TalkPosts{Threads: []wire.TalkThread{{ID: 1, Posts: posts}}}
}

func TestDashboardChat(t *testing.T) {
	b := newBoard(t, DashboardPlace{}, 160, 40)
	has(t, b.pane, "No chat: raptorpack doesn't know this tab yet.") // docs
	keys(b.pane, "k", "k")
	b.readsChat("work/api")
	now := time.Now().Unix()
	b.answer(threadsOf(wire.TalkPost{ID: 1, From: wire.TalkSpeaker{Author: "user"}, Kind: "say", At: now, Text: "Ship it today"}), nil)
	has(t, b.pane, "Ship it today")

	// A refusal shows in CHAT, and the next answer takes it away.
	b.readsChat("work/api")
	b.answer(nil, &wire.Error{Code: wire.CodeFailed, Message: "the conversation is broken"})
	has(t, b.pane, "✗ the conversation is broken")
	hasnt(t, b.pane, "The daemon says")
	b.readsChat("work/api")
	b.answer(threadsOf(wire.TalkPost{ID: 2, From: wire.TalkSpeaker{Author: "user"}, Kind: "say", At: now, Text: "Fixed"}), nil)
	has(t, b.pane, "Fixed")
	hasnt(t, b.pane, "broken")

	// Another tab starts from its newest line, and an answer for the one before is
	// dropped.
	b.view.chat.Scroll = 3
	b.readsChat("work/api")
	keys(b.pane, "j") // site
	b.selects("b3")
	if b.view.chat.Scroll != 0 || b.view.chat.Address != "home/site" {
		t.Errorf("chat %+v", b.view.chat)
	}
	b.answer(threadsOf(wire.TalkPost{ID: 3, From: wire.TalkSpeaker{Author: "user"}, Kind: "say", At: now, Text: "Old tab"}), nil)
	hasnt(t, b.pane, "Old tab")
	has(t, b.pane, "No posts yet.")
}

func TestDashboardChatReadsOnItsOwn(t *testing.T) {
	b := newBoard(t, DashboardPlace{Tab: "w1"}, 160, 40)
	b.calling = false
	b.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	// pane.nextCall has sent it: nothing waits, and a read is under way.
	if !b.view.reading || !b.calling || len(b.calls) != 0 {
		t.Errorf("reading %v, calling %v, %d calls", b.view.reading, b.calling, len(b.calls))
	}
	b.Update(lostMsg{wire.ErrGone})
	b.Update(connectedMsg{&wire.Client{}})
	if b.view.reading {
		t.Error("a lost connection left the read waiting")
	}
	b.calling, b.calls = false, nil // dashboard_follow and status have their answers
	b.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	if !b.view.reading {
		t.Error("no read after the connection came back")
	}
}

func TestDashboardEscapes(t *testing.T) {
	const bad = "a\x1b[2Jb\x1b]0;title\x07c\x1b]52;c;aGk=\x1b\\d\re\u009b31mf\x00\u202eg"
	s := fourAgents()
	for i := range s.Agents {
		a := &s.Agents[i]
		a.Session, a.Tab, a.Name, a.Title, a.Task, a.Msg, a.Model, a.Folder = bad, bad, bad, bad, bad, bad, bad, bad
		a.Runs = []dashboard.Run{{At: time.Now().Unix() - 60, Text: bad}}
	}
	b := newBoard(t, DashboardPlace{}, 160, 40)
	b.show(s)
	has(t, b.pane, "abcd e31mfg")
	keys(b.pane, "k", "k")
	b.readsChat("work/api")
	b.answer(threadsOf(wire.TalkPost{ID: 1, From: wire.TalkSpeaker{Author: "agent", Name: bad}, Kind: "say", At: time.Now().Unix(), Text: bad}), nil)
	b.readsChat("work/api")
	b.answer(nil, &wire.Error{Code: wire.CodeFailed, Message: bad})
	has(t, b.pane, "✗ abcd e31mfg")
}

func TestDashboardConnection(t *testing.T) {
	testenv.Isolate(t)
	fake := startFake(t, "1", map[string]string{wire.MethodStatus: rexUp, wire.MethodTalkRead: `{"threads":[]}`})
	view := newDashboardView(DashboardPlace{Tab: "w1"}, func() {})
	d := drive(t, view, wire.EventStatus)
	conn := <-fake.conns
	fake.called(`subscribe {"event":"status_changed"}`)
	d.untilTrue("connected", func() bool { return d.p.client != nil })
	d.idle()
	fake.called("dashboard_follow", "status")

	send(conn, wire.Message{Event: wire.EventDashboardSnapshot, Data: encode(t, fourAgents())})
	d.until("Allow Bash")
	d.idle()
	fake.called(`talk_read {"tab":"work/api","json":true}`)

	fake.set(func() { fake.results[wire.MethodStatus] = rexDown })
	send(conn, wire.Message{Event: wire.EventStatus})
	d.until("Not connected to Rex: refused")
	fake.called("status")

	// The last picture stays without a daemon, and it follows again on the next.
	fake.stop(conn)
	d.until("reconnecting…")
	has(t, d.p, "Allow Bash")
	fake = startFake(t, "1", map[string]string{wire.MethodStatus: rexUp, wire.MethodTalkRead: `{"threads":[]}`})
	<-fake.conns
	d.untilTrue("connected again", func() bool { return d.p.client != nil })
	d.idle()
	fake.called(`subscribe {"event":"status_changed"}`, "dashboard_follow", "status", `talk_read {"tab":"work/api","json":true}`)
}

// TestDashboardThroughTheDaemon has a Dashboard in a tab without agents read
// another tab's chat: the daemon takes it for neither the user nor an agent, and
// still gives it the threads of the tab that it names.
func TestDashboardThroughTheDaemon(t *testing.T) {
	testenv.Isolate(t)
	server := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+server.Socket)
	p, err := paths.New()
	must(t, err)
	work := server.AddSession("work")
	_, asked := server.AddTab(work, "api")
	server.SetProcess(asked, rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: "claude", Cwd: p.Home}})
	_, board := server.AddTab(work, "board")
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- daemon.Run(ctx, p, "1", false) }()
	t.Cleanup(func() { stop(); must(t, <-ended) })

	var shell *wire.Client
	testenv.Eventually(t, "the daemon", func() bool {
		shell, err = wire.Dial(t.Context(), p.Socket(), wire.Hello{Version: "1", Role: "cli", Block: asked})
		return err == nil
	})
	t.Cleanup(shell.Close)
	testenv.Eventually(t, "the agent's name", func() bool {
		return shell.Call(t.Context(), wire.MethodTalkSay, wire.TalkSay{Text: "hello from claude"}, nil) == nil
	})

	d := driveAt(t, Options{Socket: p.Socket(), Version: "1", Block: board}, newDashboardView(DashboardPlace{Session: work}, func() {}), wire.EventStatus)
	d.update(tea.WindowSizeMsg{Width: 120, Height: 40})
	d.until("hello from claude")
}
