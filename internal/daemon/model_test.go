package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func program(pid int, argv0, folder string) rex.Process {
	return rex.Process{Foreground: &rex.Proc{PID: pid, Argv0: argv0, Cwd: folder}}
}

// followed is a model of a fake Rex, where a process started at 10 times its PID.
func followed(t *testing.T, s *rextest.Server, adjust func(*model), wrap func(rex.API) rex.API) (*model, *atomic.Int64) {
	t.Helper()
	isolate(t)
	var changes atomic.Int64
	m := newModel("1", slog.New(slog.NewTextHandler(io.Discard, nil)), func() { changes.Add(1) })
	m.processes = func(_ context.Context, pid int) (map[int]agent.Process, error) {
		if pid == 0 {
			return nil, errors.New("not in this test")
		}
		return map[int]agent.Process{pid: {Started: int64(pid) * 10}}, nil
	}
	if adjust != nil {
		adjust(m)
	}
	client, err := rex.Dial(testContext(t), s.Socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	api := rex.API(client)
	if wrap != nil {
		api = wrap(client)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.follow(ctx, api); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "the first picture", func() bool { return m.status().Rex.Connected })
	return m, &changes
}

// expect waits until the model has exactly these agents.
func expect(t *testing.T, m *model, what string, want ...wire.AgentPane) {
	t.Helper()
	if want == nil {
		want = []wire.AgentPane{}
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		got := m.status()
		if got.Rex.Connected && reflect.DeepEqual(got.Agents, want) {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%s:\ngot  %+v\nwant %+v", what, got, want)
		}
	}
}

func TestAgentInAnOpenShell(t *testing.T) {
	s := rextest.New(t)
	session := s.AddSession("work")
	tab, pane := s.AddTab(session, "editor")
	m, _ := followed(t, s, nil, nil)
	expect(t, m, "a shell")

	want := wire.AgentPane{
		SessionID: session, Session: "work", TabID: tab, Tab: "editor", BlockID: pane, Label: "shell",
		Agent: "claude", PID: 7, Started: 70, Folder: "/src", Focused: true, State: "unknown",
	}
	s.SetProcess(pane, program(7, "claude", "/src"))
	expect(t, m, "started", want)

	want.State, want.Title = "working", "Fix it"
	s.SetStatus(pane, rex.StatusRecord{State: "working"})
	s.SetTitle(pane, "Fix it")
	expect(t, m, "works", want)

	want.State = "blocked"
	s.SetStatus(pane, rex.StatusRecord{State: "working"}, rex.StatusRecord{ID: "tool", State: "blocked"})
	expect(t, m, "blocked by a tool", want)
	want.State = "working"
	s.SetStatus(pane, rex.StatusRecord{State: "working"})
	expect(t, m, "works again", want)
	want.State = "unknown"
	s.SetStatus(pane)
	expect(t, m, "no status", want)

	tool := program(8, "rg", "/tmp")
	tool.Ancestors = []rex.Proc{*program(7, "claude", "/src").Foreground}
	s.SetProcess(pane, tool)
	s.SetTitle(pane, "rg")
	want.Title = "rg"
	expect(t, m, "runs a tool", want)

	s.SetProcess(pane, program(1, "-zsh", "/src"))
	expect(t, m, "ended")
	if calls := s.Calls("session.view"); len(calls) != 0 {
		t.Errorf("the layout was read %d times", len(calls))
	}
}

func TestLayout(t *testing.T) {
	s := rextest.New(t)
	session := s.AddSession("work")
	one, shell := s.AddTab(session, "one")
	pane := s.AddSplit(shell)
	s.SetProcess(pane, program(7, "codex", "/src"))
	two, other := s.AddTab(session, "two")
	m, _ := followed(t, s, nil, nil)

	want := wire.AgentPane{
		SessionID: session, Session: "work", TabID: one, Tab: "one", BlockID: pane, Label: "shell",
		Agent: "codex", PID: 7, Started: 70, Folder: "/src", State: "unknown",
	}
	expect(t, m, "at the start", want)
	s.Focus(pane)
	want.Focused = true
	expect(t, m, "focused", want)
	s.Focus(other)
	want.Focused = false
	expect(t, m, "another tab is active", want)
	s.MovePane(pane, two)
	want.TabID, want.Tab = two, "two"
	expect(t, m, "moved", want)
	s.LabelSession(session, "play")
	s.LabelTab(two, "2")
	s.LabelPane(pane, "helper")
	want.Session, want.Tab, want.Label = "play", "2", "helper"
	expect(t, m, "renamed", want)
	s.ClosePane(pane)
	expect(t, m, "closed")
}

func TestChangesDuringTheStart(t *testing.T) {
	s := rextest.New(t)
	session := s.AddSession("work")
	tab, pane := s.AddTab(session, "old")
	var late, lateTab, latePane string
	s.BeforeAnswer("session.bootstrap", func() {
		late = s.AddSession("late")
		lateTab, latePane = s.AddTab(late, "tab")
		s.SetProcess(latePane, program(8, "pi", "/late"))
	})
	s.BeforeAnswer("session.attach", func() { s.LabelTab(tab, "new") })
	s.BeforeAnswer("process", func() { s.SetProcess(pane, program(7, "claude", "/src")) })
	s.BeforeAnswer("program_status", func() { s.SetStatus(pane, rex.StatusRecord{State: "working"}) })
	s.BeforeAnswer("title", func() { s.SetTitle(pane, "Fix it") })
	m, _ := followed(t, s, func(m *model) { m.second = time.Hour }, nil) // no second look

	both := []wire.AgentPane{{
		SessionID: session, Session: "work", TabID: tab, Tab: "new", BlockID: pane, Label: "shell", Title: "Fix it",
		Agent: "claude", PID: 7, Started: 70, Folder: "/src", Focused: true, State: "working",
	}, {
		SessionID: late, Session: "late", TabID: lateTab, Tab: "tab", BlockID: latePane, Label: "shell",
		Agent: "pi", PID: 8, Started: 80, Folder: "/late", Focused: true, State: "unknown",
	}}
	expect(t, m, "both sessions", both...)
}

func TestSessionComesAndGoes(t *testing.T) {
	s := rextest.New(t)
	m, _ := followed(t, s, nil, nil)
	session := s.AddSession("new")
	tab, pane := s.AddTab(session, "tab")
	s.SetProcess(pane, program(7, "agy", "/src"))
	expect(t, m, "created", wire.AgentPane{
		SessionID: session, Session: "new", TabID: tab, Tab: "tab", BlockID: pane, Label: "shell",
		Agent: "agy", PID: 7, Started: 70, Folder: "/src", Focused: true, State: "unknown",
	})
	s.RemoveSession(session)
	expect(t, m, "ended")

	s.ReopenSession(session, "new")
	tab, pane = s.AddTab(session, "tab")
	s.SetProcess(pane, program(8, "agy", "/src"))
	expect(t, m, "reopened", wire.AgentPane{
		SessionID: session, Session: "new", TabID: tab, Tab: "tab", BlockID: pane, Label: "shell",
		Agent: "agy", PID: 8, Started: 80, Folder: "/src", Focused: true, State: "unknown",
	})
}

func TestReconnect(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(7, "claude", "/src"))
	s.SetStatus(pane, rex.StatusRecord{State: "working"})
	var run atomic.Int64 // another process with the same PID
	lookups := make(chan struct{}, 10)
	m, changes := followed(t, s, func(m *model) {
		m.processes = func(_ context.Context, pid int) (map[int]agent.Process, error) {
			lookups <- struct{}{}
			return map[int]agent.Process{pid: {Started: 70 + run.Load()}}, nil
		}
	}, nil)
	eventually(t, "the agent", func() bool { a := m.status().Agents; return len(a) == 1 && a[0].Started == 70 })
	<-lookups

	before, heard := m.status(), changes.Load()
	s.DropConnections()
	eventually(t, "the loss", func() bool { return !m.status().Rex.Connected })
	if got := m.status(); got.Rex.Error == "" || !reflect.DeepEqual(got.Agents, before.Agents) {
		t.Errorf("without a connection: %+v", got)
	}
	eventually(t, "the connection", func() bool { return m.status().Rex.Connected })
	result(t, "the second check of the start time", lookups)
	if got := m.status(); !reflect.DeepEqual(got, before) {
		t.Errorf("after the reconnect:\ngot  %+v\nwant %+v", got, before)
	}
	if got := changes.Load() - heard; got != 2 {
		t.Errorf("%d changes, want only the loss and the return", got)
	}

	run.Store(1)
	s.Restart()
	s.SetStatus(pane, rex.StatusRecord{State: "done"})
	want := before.Agents[0]
	want.State, want.Started = "done", 71
	eventually(t, "the new server", func() bool { return m.status().Rex.InstanceID != before.Rex.InstanceID })
	expect(t, m, "changed while disconnected", want)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(data)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// edited is a connection whose events a test leaves out or adds.
type edited struct {
	rex.API
	events chan rex.Event
}

func (e edited) Events() <-chan rex.Event { return e.events }

func TestChangesWithoutTheirEvent(t *testing.T) {
	s := rextest.New(t)
	session := s.AddSession("work")
	_, pane := s.AddTab(session, "tab")
	// After the first look at the process, and before the only second one.
	s.BeforeAnswer("title", func() { s.SetProcess(pane, program(7, "claude", "/src")) })
	events := make(chan rex.Event)
	m, _ := followed(t, s, func(m *model) { m.second = 50 * time.Millisecond }, func(api rex.API) rex.API {
		go func() {
			defer close(events)
			for e := range api.Events() {
				if e.Type != "process_changed" {
					events <- e
				}
			}
		}()
		return edited{api, events}
	})
	has := func(kind string) func() bool {
		return func() bool { a := m.status().Agents; return len(a) == 1 && a[0].Agent == kind }
	}
	eventually(t, "the second look", has("claude"))
	s.SetProcess(pane, program(7, "codex", "/src"))
	events <- rex.Event{Type: "event_dropped"}
	eventually(t, "the new reading", has("codex"))
	if n := len(s.Calls("session.bootstrap")); n != 1 {
		t.Errorf("%d bootstraps on one connection", n)
	}
}

// A launcher in an open shell becomes the agent under its own PID, which Rex
// doesn't tell.
func TestLauncherBecomesTheAgent(t *testing.T) {
	const second = 50 * time.Millisecond
	for became := range agentLooks + 1 { // the look that finds it, or 0 for none
		t.Run(fmt.Sprint("look ", became), func(t *testing.T) {
			t.Parallel()
			m := newModel("1", slog.New(slog.DiscardHandler), func() {})
			m.second = second
			var lookups int
			m.processes = func(_ context.Context, pid int) (map[int]agent.Process, error) {
				lookups++
				return map[int]agent.Process{pid: {Started: 70}}, nil
			}
			fake := &launcher{argv0: "/bin/zsh", pid: 1}
			m.rex, m.attached = fake, map[string]bool{}
			at := place{"s", "b"}
			p := &pane{seq: map[string]uint64{}, unknown: map[string]error{}}
			m.sessions = map[string]*session{"s": {panes: map[string]*pane{"b": p}}}
			changed := func(argv0 string, pid int) {
				fake.argv0, fake.pid = argv0, pid
				m.apply(t.Context(), rex.Event{Type: "process_changed", SessionID: at.session, BlockID: at.block, Seq: fake.seq + 1})
			}
			// looks returns how many there are until they stop.
			looks := func(before func(n int)) int {
				for n := 1; ; n++ {
					next := m.nextLook()
					if next == nil {
						return n - 1
					}
					if n > 10 {
						t.Fatal("the looks don't stop")
					}
					<-next
					before(n)
					calls := len(fake.calls)
					if err := m.look(t.Context()); err != nil {
						t.Fatal(err)
					}
					if got := fake.calls[calls:]; !slices.Equal(got, []string{"process"}) {
						t.Errorf("look %d called %q", n, got)
					}
				}
			}
			changed("/bin/zsh", 1)
			if n := looks(func(int) {}); n != agentLooks {
				t.Errorf("%d looks at a shell, want %d", n, agentLooks)
			}

			changed("bash", 7)
			n := looks(func(n int) {
				if n == became {
					fake.argv0 = "/x/cursor-agent"
				}
			})
			// The start of the first shell, of the second one if a look comes before
			// the agent, and of the agent.
			want, found, wantLookups := became, agent.Cursor, 3
			switch became {
			case 0:
				want, found, wantLookups = agentLooks, "", 2
			case 1:
				wantLookups = 2
			}
			if n != want || p.agent.Kind != found || lookups != wantLookups {
				t.Errorf("%d looks, %d lookups with ps, agent %+v", n, lookups, p.agent)
			}
		})
	}
}

// launcher is a Rex that only knows the process of one pane.
type launcher struct {
	rex.API
	argv0 string
	pid   int
	seq   uint64
	calls []string
}

func (l *launcher) Block(_ context.Context, _, _, method string, _, out any) (uint64, error) {
	l.calls = append(l.calls, method)
	l.seq++
	data, err := json.Marshal(program(l.pid, l.argv0, "/src"))
	if err != nil {
		return 0, err
	}
	return l.seq, json.Unmarshal(data, out)
}

func TestStartTimeFails(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(7, "claude", "/src"))
	s.SetTitle(pane, "secret")
	var log syncBuffer
	var broken atomic.Bool
	broken.Store(true)
	var lookups atomic.Int64
	m, _ := followed(t, s, func(m *model) {
		m.second = 20 * time.Millisecond
		m.log = slog.New(slog.NewTextHandler(&log, nil))
		m.processes = func(context.Context, int) (map[int]agent.Process, error) {
			lookups.Add(1)
			if broken.Load() {
				return nil, errors.New("no ps")
			}
			return map[int]agent.Process{7: {Started: 70}}, nil
		}
	}, nil)
	started := func(at int64) func() bool {
		return func() bool {
			a := m.status().Agents
			return m.status().Rex.Connected && len(a) == 1 && a[0].PID == 7 && a[0].Started == at
		}
	}
	eventually(t, "the agent without its start time", started(0))
	eventually(t, "more lookups", func() bool { return lookups.Load() >= 3 })
	broken.Store(false)
	eventually(t, "the start time", started(70))

	broken.Store(true)
	before := lookups.Load()
	s.DropConnections()
	eventually(t, "the check after a reconnect", func() bool { return lookups.Load() > before+1 })
	if !started(70)() {
		t.Errorf("the known start time is gone: %+v", m.status())
	}
	if got := log.String(); !strings.Contains(got, "no ps") || strings.Contains(got, "secret") {
		t.Errorf("log: %s", got)
	}
}

func TestPaneThatRexCannotDescribe(t *testing.T) {
	for what, trouble := range map[string]func(s *rextest.Server, pane string) (end func()){
		"refused": func(s *rextest.Server, pane string) func() {
			s.Refuse("process", pane, rex.CodeBadRequest)
			return func() { s.Refuse("process", pane, "") }
		},
		"no answer": func(s *rextest.Server, _ string) func() {
			wait := make(chan struct{})
			s.BeforeAnswer("process", func() { <-wait })
			return func() { close(wait) }
		},
	} {
		t.Run(what, func(t *testing.T) {
			s := rextest.New(t)
			session := s.AddSession("work")
			_, bad := s.AddTab(session, "one")
			_, good := s.AddTab(session, "two")
			s.SetProcess(bad, program(7, "claude", "/src"))
			s.SetProcess(good, program(8, "codex", "/src"))
			end := trouble(s, bad)
			m, _ := followed(t, s, func(m *model) { m.second, m.limit = 100*time.Millisecond, 500*time.Millisecond }, nil)
			if a := m.status().Agents; !slices.ContainsFunc(a, func(a wire.AgentPane) bool { return a.PID == 8 }) {
				t.Errorf("the first picture: %+v", a)
			}
			end()
			eventually(t, "both agents", func() bool { return len(m.status().Agents) == 2 })
		})
	}
}

// A failed read says nothing about the pane, so what was known stays.
func TestFailedReadKeepsTheAgent(t *testing.T) {
	for what, reconnect := range map[string]bool{"after an event": false, "after a reconnect": true} {
		for reason, trouble := range map[string]func(s *rextest.Server, pane string) (end func()){
			"not supported": func(s *rextest.Server, pane string) func() {
				s.Refuse("process", pane, rex.CodeNotSupported)
				return func() { s.Refuse("process", pane, "") }
			},
			"refused": func(s *rextest.Server, pane string) func() {
				for _, method := range terminalMethods {
					s.Refuse(method, pane, rex.CodeBadRequest)
				}
				return func() {
					for _, method := range terminalMethods {
						s.Refuse(method, pane, "")
					}
				}
			},
			"no answer": func(s *rextest.Server, _ string) func() {
				wait := make(chan struct{})
				s.BeforeAnswer("process", func() { <-wait })
				return func() { close(wait) }
			},
		} {
			t.Run(what+" "+reason, func(t *testing.T) {
				s := rextest.New(t)
				_, pane := s.AddTab(s.AddSession("work"), "tab")
				s.SetProcess(pane, program(7, "claude", "/src"))
				s.SetStatus(pane, rex.StatusRecord{State: "working"})
				s.SetTitle(pane, "Fix it")
				var run atomic.Int64 // another process with the same PID
				var log syncBuffer
				m, _ := followed(t, s, func(m *model) {
					m.second, m.limit, m.log = 200*time.Millisecond, time.Second, slog.New(slog.NewTextHandler(&log, nil))
					m.processes = func(_ context.Context, pid int) (map[int]agent.Process, error) {
						return map[int]agent.Process{pid: {Started: 70 + run.Load()}}, nil
					}
				}, nil)
				before := m.status().Agents
				if len(before) != 1 || before[0].State != "working" || before[0].Title != "Fix it" {
					t.Fatalf("at the start: %+v", before)
				}
				end := trouble(s, pane)
				if reconnect {
					run.Store(1)
					s.DropConnections()
				} else {
					s.SetProcess(pane, program(1, "-zsh", "/"))
				}
				eventually(t, "the failed read", func() bool { return strings.Contains(log.String(), "missing=process") })
				expect(t, m, "after a failed read", before...)
				end()
				if reconnect {
					before[0].Started = 71
					expect(t, m, "the next run under the same PID", before...)
					s.SetProcess(pane, program(1, "-zsh", "/"))
				}
				expect(t, m, "a read without an agent")
			})
		}
	}
}

func TestNewServerForgetsTheOldAgents(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(7, "claude", "/src"))
	m, _ := followed(t, s, nil, nil)
	before := m.status()
	if len(before.Agents) != 1 {
		t.Fatalf("at the start: %+v", before)
	}
	s.Refuse("process", pane, rex.CodeBadRequest)
	s.Restart()
	eventually(t, "the new server", func() bool {
		now := m.status()
		return now.Rex.Connected && now.Rex.InstanceID != before.Rex.InstanceID
	})
	if got := m.status().Agents; len(got) != 0 {
		t.Errorf("still has %+v", got)
	}
}

func TestRefusedSession(t *testing.T) {
	for _, code := range []string{rex.CodeBadRequest, rex.CodeNotSupported} {
		t.Run(code, func(t *testing.T) { testRefusedSession(t, code) })
	}
}

func testRefusedSession(t *testing.T, code string) {
	s := rextest.New(t)
	session := s.AddSession("work")
	tab, pane := s.AddTab(session, "old")
	s.SetProcess(pane, program(7, "claude", "/src"))
	m, _ := followed(t, s, func(m *model) { m.second = 20 * time.Millisecond }, nil)
	s.Refuse("session.view", session, code)
	s.LabelTab(tab, "new")
	eventually(t, "the error", func() bool {
		now := m.status()
		return !now.Rex.Connected && strings.Contains(now.Rex.Error, code) && len(now.Agents) == 1
	})
	s.Refuse("session.view", session, "")
	eventually(t, "the new label", func() bool {
		now := m.status()
		return now.Rex.Connected && now.Rex.Error == "" && now.Agents[0].Tab == "new"
	})

	s.Refuse("session.attach", session, code)
	s.DropConnections()
	eventually(t, "the error after a reconnect", func() bool {
		now := m.status()
		return !now.Rex.Connected && strings.Contains(now.Rex.Error, code) && len(now.Agents) == 1
	})
	s.Refuse("session.attach", session, "")
	eventually(t, "the session", func() bool { now := m.status(); return now.Rex.Connected && len(now.Agents) == 1 })
}

func TestHubPane(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(6, "bash", "/src"))
	var running, hub atomic.Bool
	var listings atomic.Int64
	m, _ := followed(t, s, func(m *model) {
		m.second = 10 * time.Millisecond
		m.processes = func(_ context.Context, pid int) (map[int]agent.Process, error) {
			if pid != 0 {
				if hub.Load() {
					t.Errorf("looked up process %d in a Hub pane", pid)
				}
				return map[int]agent.Process{pid: {Started: 60}}, nil // the shell's start
			}
			listings.Add(1)
			if !running.Load() {
				return map[int]agent.Process{}, nil
			}
			return map[int]agent.Process{7: {Parent: 6, Started: 70, Argv0: "codex"}}, nil
		}
	}, nil)
	expect(t, m, "not a Hub pane")
	if n := listings.Load(); n != 0 {
		t.Errorf("%d listings without a Hub pane", n)
	}
	eventually(t, "the shell's start", func() bool { return m.tab(pane).panes[0].started == 60 })
	hub.Store(true)
	s.LabelPane(pane, "Hub: Codex")
	eventually(t, "several looks", func() bool { return listings.Load() >= 4 })
	running.Store(true)
	eventually(t, "the wrapper's agent", func() bool {
		a := m.status().Agents
		return len(a) == 1 && a[0].Agent == "codex" && a[0].PID == 7 && a[0].Started == 70 && a[0].Folder == "/src"
	})
	found := listings.Load()
	time.Sleep(50 * time.Millisecond)
	if n := listings.Load(); n != found {
		t.Errorf("%d listings after the agent was found", n-found)
	}
	s.SetProcess(pane, rex.Process{})
	expect(t, m, "ended")
}

// Rex runs the wrapper under login, and can't tell the folder of that.
func TestHubPaneUnderLogin(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.LabelPane(pane, "Hub: claude")
	s.SetProcess(pane, rex.Process{Foreground: &rex.Proc{PID: 61192, Name: "login", Path: "/usr/bin/login"}})
	var asked atomic.Int64
	var broken atomic.Bool
	broken.Store(true)
	m, _ := followed(t, s, func(m *model) {
		m.second = 10 * time.Millisecond
		m.processes = func(context.Context, int) (map[int]agent.Process, error) {
			return map[int]agent.Process{
				61192: {Parent: 58293, Started: 80, Argv0: "/usr/bin/login"}, 61204: {Parent: 61192, Started: 90, Argv0: "/x/raptorpack"},
				61820: {Parent: 61204, Started: 100, Argv0: "claude"}, 100: {Parent: 61820, Started: 110, Argv0: "codex"},
			}, nil
		}
		m.folder = func(_ context.Context, pid int) (string, error) {
			asked.Add(1)
			if pid != 61820 || broken.Load() {
				return "", errors.New("not told")
			}
			return "/src", nil
		}
	}, nil)
	agentIn := func(folder string) func() bool {
		return func() bool {
			a := m.status().Agents
			return len(a) == 1 && a[0].Agent == "claude" && a[0].PID == 61820 && a[0].Started == 100 && a[0].Folder == folder
		}
	}
	eventually(t, "the agent, also without its folder", agentIn(""))
	broken.Store(false)
	eventually(t, "its folder", agentIn("/src"))
	n := asked.Load()
	time.Sleep(50 * time.Millisecond)
	if again := asked.Load() - n; again != 0 {
		t.Errorf("asked %d times after the folder was found", again)
	}
	// A failure later keeps what was known.
	broken.Store(true)
	s.SetProcess(pane, rex.Process{Foreground: &rex.Proc{PID: 61192, Name: "login"}})
	eventually(t, "another look", func() bool { return asked.Load() > n })
	if !agentIn("/src")() {
		t.Errorf("the agents are %+v", m.status().Agents)
	}
}

func TestLooksSlowDown(t *testing.T) {
	m := newModel("1", slog.New(slog.DiscardHandler), func() {})
	p := &pane{unknown: map[string]error{"agent": errNoHubAgent}}
	for _, want := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		p.lookAt = time.Time{}
		m.lookLater(p)
		at := p.lookAt
		m.lookLater(p) // as after an event
		if p.delay != want*time.Second || p.lookAt != at {
			t.Errorf("delay %v, want %ds", p.delay, want)
		}
	}
	m.processes = func(context.Context, int) (map[int]agent.Process, error) { return nil, nil }
	p.hub = true
	m.setProcess(t.Context(), place{}, p, program(6, "bash", ""))
	m.lookLater(p)
	if p.delay != time.Second {
		t.Errorf("delay %v after another program came", p.delay)
	}
}

func TestDaemonStartsBeforeRex(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(os.Getpid(), "claude", "/src"))
	s.SetTitle(pane, "secret title")
	p := isolate(t)
	socket := filepath.Join(os.Getenv("RAPTORPACK_HOME"), "rex.sock")
	t.Setenv("REX_SERVER", "unix://"+socket)
	start(t, p, "1", false)

	c, ctx := dial(t, p.Socket(), "pane"), testContext(t)
	if err := c.Subscribe(ctx, wire.EventStatus); err != nil {
		t.Fatal(err)
	}
	var status wire.Status
	fetch := func() wire.Status {
		t.Helper()
		status = wire.Status{}
		if err := c.Call(ctx, wire.MethodStatus, nil, &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	eventually(t, "the reason", func() bool { return fetch().Rex.Error != "" })
	if status.Version != "1" || status.Rex.Connected || status.Agents == nil {
		t.Errorf("without Rex: %+v", status)
	}

	if err := os.Symlink(s.Socket, socket); err != nil {
		t.Fatal(err)
	}
	for len(fetch().Agents) == 0 || status.Agents[0].Started == 0 {
		if e := result(t, "a change", c.Events()); e.Name != wire.EventStatus {
			t.Fatalf("event %q", e.Name)
		}
	}
	if !status.Rex.Connected || status.Rex.Version != "0.0.0-fake" || status.Agents[0].Title != "secret title" {
		t.Errorf("with Rex: %+v", status)
	}
	if log := readLog(t, p); strings.Contains(log, "secret") || !strings.Contains(log, "following Rex") {
		t.Errorf("log: %s", log)
	}
}

// Codex animates its title while it works.
func TestTitleAloneWakesNobody(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(7, "codex", "/src"))
	m, changes := followed(t, s, nil, nil)
	woken := make(chan struct{}, 1)
	defer m.watch(woken)()
	before := changes.Load()
	title := func(want string) func() bool {
		return func() bool { return m.status().Agents[0].Title == want && m.tab(pane).agents[0].Title == want }
	}
	s.SetTitle(pane, "⠋ Fix it")
	eventually(t, "the title", title("⠋ Fix it"))
	s.SetTitle(pane, "⠙ Fix it")
	eventually(t, "the next title", title("⠙ Fix it"))
	if n := changes.Load() - before; n != 0 || len(woken) != 0 {
		t.Errorf("%d events, %d woken", n, len(woken))
	}
	s.SetStatus(pane, rex.StatusRecord{State: "working"})
	result(t, "a wake for the state", woken)
	eventually(t, "an event for the state", func() bool { return changes.Load() == before+1 })
}

func exitCode(n int) *int { return &n }

// panesAre waits until the tab of pane has exactly these.
func panesAre(t *testing.T, m *model, pane, what string, want ...paneInfo) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		got := m.tab(pane).panes
		if reflect.DeepEqual(got, want) {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%s:\ngot  %+v\nwant %+v", what, got, want)
		}
	}
}

func portReads(s *rextest.Server, pane string) int {
	n := 0
	for _, c := range s.Calls("ports") {
		if c.BlockID == pane {
			n++
		}
	}
	return n
}

func TestModelPaneInfo(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	shell := *program(0, "-zsh", "/").Foreground
	m, _ := followed(t, s, func(m *model) { m.second = 10 * time.Millisecond }, nil)
	woken, plain := make(chan struct{}, 1), make(chan struct{}, 1)
	var asked atomic.Bool
	defer m.watchPanes(woken, func() bool { asked.Store(true); return true })()
	defer m.watch(plain)()

	shell.PID = m.tab(pane).panes[0].pid
	info := paneInfo{block: pane, label: "shell", program: "-zsh", pid: shell.PID, started: int64(shell.PID) * 10, cwd: "/"}
	panesAre(t, m, pane, "a shell", info)
	if n := portReads(s, pane); n != 1 {
		t.Errorf("%d reads of the ports of a new pane", n)
	}

	for _, c := range []chan struct{}{woken, plain} {
		select {
		case <-c:
		default:
		}
	}
	s.SetProcess(pane, program(9, "node", "/src"))
	panesAre(t, m, pane, "a server", paneInfo{block: pane, label: "shell", program: "node", pid: 9, started: 90, cwd: "/src"})
	result(t, "a wake for the new program", woken)
	select {
	case <-plain:
		t.Error("a watcher without the panes woke for a new program")
	default:
	}
	if !asked.Load() {
		t.Error("the panes' watcher wasn't asked")
	}
	if n := portReads(s, pane); n != 2 {
		t.Errorf("%d reads of the ports after one new program", n)
	}
	s.SetPorts(pane, rex.Port{Port: 9, Protocol: "quic"}, rex.Port{Port: 5173, Address: "::1", Protocol: "tcp"})
	panesAre(t, m, pane, "listens", paneInfo{block: pane, label: "shell", program: "node", pid: 9, started: 90, cwd: "/src", port: 5173})
	s.SetStatus(pane, rex.StatusRecord{State: "working"})
	s.SetTitle(pane, "node")
	eventually(t, "the status read", func() bool { return len(s.Calls("title")) > 1 })
	if n := portReads(s, pane); n != 3 {
		t.Errorf("%d reads of the ports, want one more for ports_changed only", n)
	}

	s.SetPorts(pane)
	failed := rex.Process{Foreground: &shell, LastExit: 2}
	s.SetProcess(pane, failed)
	info.exit = exitCode(2)
	panesAre(t, m, pane, "the command failed", info)

	s.SetProcess(pane, program(10, "make", "/"))
	s.SetProcess(pane, rex.Process{Foreground: &shell, LastExit: map[string]any{"code": 0}})
	info.exit = exitCode(0)
	panesAre(t, m, pane, "the next one worked", info)
}

// A new program is shown before ps tells its start, which waits for a look.
func TestStartedWaitsForALook(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(9, "node", "/src"))
	var lookups atomic.Int64
	m, _ := followed(t, s, func(m *model) {
		m.second = time.Hour
		m.processes = func(context.Context, int) (map[int]agent.Process, error) {
			lookups.Add(1)
			return nil, errors.New("not before a look")
		}
	}, nil)
	panesAre(t, m, pane, "a new pane", paneInfo{block: pane, label: "shell", program: "node", pid: 9, cwd: "/src"})
	s.SetProcess(pane, program(10, "make", "/"))
	panesAre(t, m, pane, "a new program", paneInfo{block: pane, label: "shell", program: "make", pid: 10, cwd: "/"})
	if n := lookups.Load(); n != 0 {
		t.Errorf("%d lookups with ps before a look", n)
	}
}

func TestModelPaneOfAnAgent(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(7, "claude", "/src"))
	m, _ := followed(t, s, func(m *model) { m.second = 10 * time.Millisecond }, nil)
	woken := make(chan struct{}, 1)
	defer m.watch(woken)()
	panesAre(t, m, pane, "the agent's pane", paneInfo{block: pane, label: "shell"})
	reads := portReads(s, pane)

	tool := program(8, "rg", "/src")
	tool.Ancestors = []rex.Proc{*program(7, "claude", "/src").Foreground}
	s.SetProcess(pane, tool)
	s.SetTitle(pane, "rg")
	eventually(t, "the tool", func() bool { return m.tab(pane).agents[0].Title == "rg" })
	if len(woken) != 0 || portReads(s, pane) != reads {
		t.Errorf("an agent's tool woke the watchers (%d) or had its ports read (%d)", len(woken), portReads(s, pane)-reads)
	}

	s.SetProcess(pane, program(1, "-zsh", "/src"))
	panesAre(t, m, pane, "the agent ended", paneInfo{block: pane, label: "shell", program: "-zsh", pid: 1, started: 10, cwd: "/src"})
	if n := portReads(s, pane) - reads; n != 1 {
		t.Errorf("%d reads of the ports after the agent ended", n)
	}
}

// A failed read of the ports keeps the last ones, also over a reconnect, and
// they're read again later.
func TestModelPortsReadFails(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(9, "node", "/src"))
	s.SetPorts(pane, rex.Port{Port: 3000, Protocol: "tcp"})
	m, _ := followed(t, s, func(m *model) { m.second = 20 * time.Millisecond }, nil)
	listens := func(port int) paneInfo {
		return paneInfo{block: pane, label: "shell", program: "node", pid: 9, started: 90, cwd: "/src", port: port}
	}
	panesAre(t, m, pane, "at the start", listens(3000))

	s.Refuse("ports", pane, rex.CodeBadRequest)
	s.SetPorts(pane, rex.Port{Port: 4000, Protocol: "tcp"})
	eventually(t, "the refused read", func() bool { return portReads(s, pane) >= 2 })
	s.DropConnections()
	eventually(t, "the reconnect", func() bool {
		return len(s.Calls("session.bootstrap")) == 2 && m.status().Rex.Connected
	})
	panesAre(t, m, pane, "after failed reads", listens(3000))

	s.Refuse("ports", pane, "")
	panesAre(t, m, pane, "read again", listens(4000))
}

func TestPluginPID(t *testing.T) {
	s := rextest.New(t)
	s.AddTab(s.AddSession("work"), "tab")
	s.SetPlugins(rex.Plugin{Name: "other", PID: 7}, rex.Plugin{Name: "raptorpack", PID: 50851})
	m, _ := followed(t, s, nil, nil)
	ctx := testContext(t)
	check := func(what string, fresh bool, want, reads int) {
		t.Helper()
		if got := m.pluginPID(ctx, fresh); got != want {
			t.Errorf("%s: PID %d, want %d", what, got, want)
		}
		if got := len(s.Calls("server.status")); got != reads {
			t.Errorf("%s: %d reads of server.status, want %d", what, got, reads)
		}
	}
	check("the first read", false, 50851, 1)
	check("the second read", false, 50851, 1)
	check("a fresh read", true, 50851, 2)

	s.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 50900})
	check("after a plugin restart", false, 50851, 2)
	check("a fresh read after a plugin restart", true, 50900, 3)

	s.SetPlugins(rex.Plugin{Name: "other", PID: 7})
	check("without RaptorPack's plugin", true, 0, 4)
	check("asked again without it", false, 0, 5)

	before := m.status().Rex.InstanceID
	s.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 61000})
	check("before the new server", false, 61000, 6)
	s.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 62000})
	s.Restart()
	eventually(t, "the new server", func() bool {
		now := m.status().Rex
		return now.Connected && now.InstanceID != before
	})
	if got := m.pluginPID(ctx, false); got != 62000 {
		t.Errorf("the new server's plugin: PID %d, want 62000", got)
	}
}

func TestPluginPIDWithoutRex(t *testing.T) {
	m := newModel("1", slog.New(slog.NewTextHandler(io.Discard, nil)), func() {})
	if got := m.pluginPID(context.Background(), false); got != 0 {
		t.Errorf("PID %d before the first connection", got)
	}
}

func TestPluginPIDWhileFollowing(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 50851})
	m, _ := followed(t, s, nil, nil)
	ctx := testContext(t)
	var readers sync.WaitGroup
	for i := range 4 {
		readers.Go(func() {
			for range 20 {
				if got := m.pluginPID(ctx, i%2 == 0); got != 50851 {
					t.Errorf("PID %d, want 50851", got)
					return
				}
			}
		})
	}
	for i := range 20 {
		s.SetTitle(pane, fmt.Sprint("title ", i))
		s.SetProcess(pane, program(100+i, "zsh", "/src"))
	}
	readers.Wait()
}
