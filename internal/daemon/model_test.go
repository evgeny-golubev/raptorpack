package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	m.started = func(_ context.Context, pid int) (int64, error) { return int64(pid) * 10, nil }
	m.children = func(context.Context, int) ([]rex.Proc, error) { return nil, errors.New("not in this test") }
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
	m, _ := followed(t, s, nil, nil)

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
}

func TestReconnect(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(7, "claude", "/src"))
	s.SetStatus(pane, rex.StatusRecord{State: "working"})
	var run atomic.Int64 // another process with the same PID
	lookups := make(chan struct{}, 10)
	m, changes := followed(t, s, func(m *model) {
		m.started = func(context.Context, int) (int64, error) {
			lookups <- struct{}{}
			return 70 + run.Load(), nil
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
	s.SetProcess(pane, program(7, "claude", "/src"))
	eventually(t, "the second look", has("claude"))
	s.SetProcess(pane, program(7, "codex", "/src"))
	events <- rex.Event{Type: "event_dropped"}
	eventually(t, "the new reading", has("codex"))
	if n := len(s.Calls("session.bootstrap")); n != 1 {
		t.Errorf("%d bootstraps on one connection", n)
	}
}

func TestLateStartTime(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	answer, answered := make(chan struct{}), make(chan struct{})
	m, _ := followed(t, s, func(m *model) {
		m.started = func(_ context.Context, pid int) (int64, error) {
			if pid == 7 {
				<-answer
				defer close(answered)
			}
			return int64(pid) * 10, nil
		}
	}, nil)
	agents := func() []wire.AgentPane { return m.status().Agents }
	s.SetProcess(pane, program(7, "claude", "/src"))
	eventually(t, "the agent before its start time", func() bool { a := agents(); return len(a) == 1 && a[0].Started == 0 })
	s.SetProcess(pane, program(8, "claude", "/src"))
	eventually(t, "the next agent", func() bool { a := agents(); return len(a) == 1 && a[0].Started == 80 })
	close(answer)
	result(t, "the late answer", answered)
	s.SetTitle(pane, "later")
	eventually(t, "a later event", func() bool { return agents()[0].Title == "later" })
	if a := agents()[0]; a.PID != 8 || a.Started != 80 {
		t.Errorf("the late answer was used: %+v", a)
	}
}

func TestHubPane(t *testing.T) {
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "tab")
	s.SetProcess(pane, program(6, "bash", "/src"))
	m, _ := followed(t, s, func(m *model) {
		m.children = func(_ context.Context, parent int) ([]rex.Proc, error) {
			return []rex.Proc{{PID: parent + 1, Argv0: "codex"}}, nil
		}
	}, nil)
	expect(t, m, "not a Hub pane")
	s.LabelPane(pane, "Hub: Codex")
	eventually(t, "the wrapper's agent", func() bool {
		a := m.status().Agents
		return len(a) == 1 && a[0].Agent == "codex" && a[0].PID == 7 && a[0].Started == 70 && a[0].Folder == "/src"
	})
	s.SetProcess(pane, rex.Process{})
	expect(t, m, "ended")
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
