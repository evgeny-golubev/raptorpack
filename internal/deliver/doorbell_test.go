package deliver

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
)

const rung = "codex-1 gets 1, codex-1 gets enter"

func TestMayType(t *testing.T) {
	for _, c := range []struct {
		state string
		own   agent.State
		want  bool
	}{
		{rex.PaneIdle, agent.Unknown, true},
		{rex.PaneDone, agent.Unknown, true},
		{rex.PaneIdle, agent.Working, true},
		{rex.PaneUnknown, agent.Idle, true},
		{rex.PaneUnknown, agent.Working, false},
		{rex.PaneUnknown, agent.Unknown, false},
		{rex.PaneWorking, agent.Idle, false},
		{rex.PaneBlocked, agent.Idle, false},
		{rex.PaneError, agent.Idle, false},
		{rex.PaneIdle, agent.Blocked, false},
		{rex.PaneUnknown, agent.Blocked, false},
	} {
		if got := mayType(c.state, c.own); got != c.want {
			t.Errorf("%s by Rex and %q by its files: %v", c.state, c.own, got)
		}
	}
}

func TestWhenItRings(t *testing.T) {
	for _, c := range []struct {
		name    string
		prepare func(d *trial, p *testPane) // before the daemon's last picture
		since   func(d *trial, p *testPane) // after it
		want    string
	}{
		{name: "idle", want: rung},
		{name: "done", prepare: func(d *trial, p *testPane) { d.state(p, rex.PaneDone) }, want: rung},
		{name: "working", prepare: func(d *trial, p *testPane) { d.state(p, rex.PaneWorking) }},
		{name: "blocked", prepare: func(d *trial, p *testPane) { d.state(p, rex.PaneBlocked) }},
		{name: "in error", prepare: func(d *trial, p *testPane) { d.state(p, rex.PaneError) }},
		{name: "unknown", prepare: func(d *trial, p *testPane) { d.state(p, rex.PaneUnknown) }},
		{name: "unknown, idle by its files", prepare: func(d *trial, p *testPane) {
			d.state(p, rex.PaneUnknown)
			d.own[p.kind] = agent.Idle
		}, want: rung},
		{name: "focused", prepare: func(d *trial, p *testPane) { d.server.Focus(p.block) }},
		{name: "in front in a tab behind", prepare: func(d *trial, p *testPane) {
			d.server.Focus(p.block)
			d.server.AddTab(d.session, "web")
		}, want: rung},
		{name: "Rex is away", since: func(d *trial, _ *testPane) { d.status.Rex.Connected = false }},

		// What the daemon doesn't know yet.
		{name: "focused just now", since: func(d *trial, p *testPane) { d.server.Focus(p.block) }},
		{name: "blocked just now", since: func(d *trial, p *testPane) { d.state(p, rex.PaneBlocked) }},
		{name: "blocked by a tool just now", since: func(d *trial, p *testPane) {
			d.server.SetStatus(p.block, rex.StatusRecord{State: rex.PaneIdle}, rex.StatusRecord{ID: "tool", State: rex.PaneBlocked})
		}},
		{name: "ended just now", since: func(d *trial, p *testPane) {
			d.server.SetProcess(p.block, rex.Process{Foreground: &rex.Proc{PID: 1, Argv0: "-zsh"}})
		}},
		{name: "another run with the same PID", since: func(d *trial, p *testPane) {
			d.running[p.pid] = agent.Process{Started: 7, Argv0: string(p.kind)}
		}},
		{name: "its editor is open", since: func(d *trial, p *testPane) {
			d.server.SetProcess(p.block, rex.Process{
				Foreground: &rex.Proc{PID: 9, Argv0: "vim"}, Ancestors: []rex.Proc{{PID: p.pid, Argv0: string(p.kind)}},
			})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newTrial(t, agent.Codex)
			p := d.panes[0]
			if c.prepare != nil {
				c.prepare(d, p)
			}
			request := d.ask("codex-1")
			d.sync()
			if c.since != nil {
				c.since(d, p)
			}
			d.looks()
			d.want(c.name, c.want)
			state := threads.Pending
			if c.want != "" {
				state = threads.Delivered
			}
			d.wantState(request, state)
		})
	}
}

func TestHubPane(t *testing.T) {
	d := newTrial(t, agent.Codex)
	p := d.panes[0]
	request := d.ask("codex-1")
	p.label = "Hub: codex"
	d.server.LabelPane(p.block, p.label)
	wrapper := &rex.Proc{PID: 50, Argv0: "raptorpack"}
	d.running[50] = agent.Process{Parent: 1, Argv0: "raptorpack"}
	d.running[p.pid] = agent.Process{Parent: 50, Started: int64(p.pid) * 10, Argv0: "codex"}
	d.server.SetProcess(p.block, rex.Process{Foreground: wrapper})
	d.sync()
	d.looks()
	d.want("the wrapper's agent", rung)
	d.wantState(request, threads.Delivered)
}

// Rex runs the wrapper under login, which it shows instead.
func TestHubPaneUnderLogin(t *testing.T) {
	for name, c := range map[string]struct {
		first string // the wrapper's first child
		agent agent.Process
		want  string
	}{
		"the same agent":     {"tee", agent.Process{Parent: 50, Started: 1010, Argv0: "codex"}, rung},
		"a later agent":      {"tee", agent.Process{Parent: 50, Started: 1011, Argv0: "codex"}, ""},
		"an agent's own one": {"claude", agent.Process{Parent: 51, Started: 1010, Argv0: "codex"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			d := newTrial(t, agent.Codex)
			p := d.panes[0]
			d.ask("codex-1")
			p.label = "Hub: codex"
			d.server.LabelPane(p.block, p.label)
			d.running[40] = agent.Process{Parent: 1, Argv0: "/usr/bin/login"}
			d.running[50] = agent.Process{Parent: 40, Argv0: "raptorpack"}
			d.running[51] = agent.Process{Parent: 50, Argv0: c.first}
			d.running[p.pid] = c.agent
			d.server.SetProcess(p.block, rex.Process{Foreground: &rex.Proc{PID: 40, Name: "login", Path: "/usr/bin/login"}})
			d.sync()
			d.looks()
			d.want(name, c.want)
		})
	}
}

// TestBetweenPasteAndEnter changes something right after the paste.
func TestBetweenPasteAndEnter(t *testing.T) {
	for _, c := range []struct {
		name         string
		change, back func(d *trial, p *testPane)
	}{
		{"the focus", func(d *trial, p *testPane) { d.server.Focus(p.block) }, func(d *trial, _ *testPane) { d.server.Focus(d.shell) }},
		{"a question to the user", func(d *trial, p *testPane) { d.state(p, rex.PaneBlocked) },
			func(d *trial, p *testPane) { d.state(p, rex.PaneIdle) }},
		{"a question that only its files know", func(d *trial, p *testPane) { d.own[p.kind] = agent.Blocked },
			func(d *trial, p *testPane) { d.own[p.kind] = agent.Idle }},
		{"its editor", func(d *trial, p *testPane) {
			d.server.SetProcess(p.block, rex.Process{Foreground: &rex.Proc{PID: 9, Argv0: "vim"}})
		}, func(d *trial, p *testPane) { d.runs(p, p.pid) }},
	} {
		for _, restart := range []bool{false, true} {
			name := c.name
			if restart {
				name += ", and a restart"
			}
			t.Run(name, func(t *testing.T) {
				d := newTrial(t, agent.Codex)
				p := d.panes[0]
				request := d.ask("codex-1")
				second := d.ask("codex-1")
				d.server.BeforeAnswer("input", func() { c.change(d, p) })
				d.looks()
				d.want("the change", "codex-1 gets 1")
				if restart {
					d.start()
				}
				d.sync()
				d.looks()
				d.want("still so", "codex-1 gets 1")
				d.wantState(request, threads.Pending)
				c.back(d, p)
				d.sync()
				d.looks()
				d.want("only Enter was missing", rung)
				d.wantState(request, threads.Delivered)
				d.wantState(second, threads.Pending)
			})
		}
	}
}

func TestSettlesBeforeALine(t *testing.T) {
	d := newTrial(t, agent.Cursor)
	d.settle = time.Second
	p := d.panes[0]
	d.state(p, rex.PaneBlocked)
	d.sync()
	d.ask("cursor-1")
	d.looks()
	d.state(p, rex.PaneIdle)
	d.sync()
	d.looks()
	d.want("idle just now, as while it quits", "")
	d.later(d.settle)
	d.want("still idle", "cursor-1 gets 1, cursor-1 gets enter")
}

func TestStopBetweenPasteAndEnter(t *testing.T) {
	d := newTrial(t, agent.Codex)
	request := d.ask("codex-1")
	d.pause = time.Minute
	ctx, stop := context.WithCancel(t.Context())
	d.server.BeforeAnswer("input", stop)
	must(t, d.look(ctx))
	d.want("stopped", "codex-1 gets 1")
	d.start()
	d.looks()
	d.want("the next daemon", rung)
	d.wantState(request, threads.Delivered)
}

func TestNewAgentAfterThePaste(t *testing.T) {
	d := newTrial(t, agent.Codex)
	p := d.panes[0]
	request := d.ask("codex-1")
	d.server.BeforeAnswer("input", func() {
		d.server.SetProcess(p.block, rex.Process{Foreground: &rex.Proc{PID: 1, Argv0: "-zsh"}})
	})
	d.looks()
	d.looks()
	d.want("a shell has the pane", "codex-1 gets 1")
	d.runs(p, 201)
	d.looks()
	d.want("before the daemon knows the new one", "codex-1 gets 1")
	d.sync()
	d.looks()
	d.want("the new one doesn't have the line", "codex-1 gets 1, "+rung)
	d.wantState(request, threads.Delivered)
}

func TestNoHookForAPastedLine(t *testing.T) {
	d := newTrial(t, agent.Claude)
	p := d.panes[0]
	d.ask("claude-1")
	d.looks()
	d.server.BeforeAnswer("input", func() { d.server.Focus(p.block) })
	d.later(d.patience)
	d.looks()
	d.want("the focus came", "claude-1 gets 1")
	if got := d.offered(); got != "" {
		t.Errorf("a hook may still take %s", got)
	}
}

func TestCancelledAfterThePaste(t *testing.T) {
	d := newTrial(t, agent.Codex)
	p := d.panes[0]
	request := d.ask("codex-1")
	d.server.BeforeAnswer("input", func() { d.server.Focus(p.block) })
	d.looks()
	must(t, d.Threads.Cancel(t.Context(), d.caller(), request, d.now))
	d.server.Focus(d.shell)
	d.looks()
	d.looks()
	d.want("the line is still there", rung)
	d.wantState(request, threads.Cancelled)
}

func TestOneLineInTenSeconds(t *testing.T) {
	d := newTrial(t, agent.Codex, agent.Cursor)
	d.ask("codex-1")
	d.ask("codex-1")
	d.ask("cursor-1")
	d.looks()
	d.looks()
	if got := d.typed(); strings.Count(got, "codex-1 gets 1") != 1 || strings.Count(got, "cursor-1 gets 3") != 1 || strings.Count(got, "enter") != 2 {
		t.Errorf("one line in each pane: %q", got)
	}
	before := d.typed()
	d.later(d.cooldown - time.Second)
	d.want("too early", before)
	d.later(time.Second)
	before += ", codex-1 gets 2, codex-1 gets enter"
	d.want("the second", before)

	d.ask("codex-1")
	d.runs(d.panes[0], 201)
	d.sync()
	d.looks()
	d.want("a new agent in the same pane", before)
	d.later(d.cooldown)
	d.want("and later", before+", codex-1 gets 4, codex-1 gets enter")
}

func TestRefusedText(t *testing.T) {
	d := newTrial(t, agent.Codex)
	p := d.panes[0]
	request := d.ask("codex-1")
	d.server.Refuse("input", p.block, "internal")
	d.looks()
	d.looks()
	d.want("refused once, and then it rests", "codex-1 gets 1")
	d.wantState(request, threads.Pending)
	d.later(d.cooldown)
	if got := strings.Count(d.log.String(), "doorbell not rung"); got != 1 || strings.Contains(d.log.String(), "why?") {
		t.Errorf("logged %d times: %s", got, d.log.String())
	}
	d.server.Refuse("input", p.block, "")
	d.server.BeforeAnswer("input", func() { d.server.Refuse("input", p.block, "internal") })
	d.later(d.cooldown)
	d.want("then Enter is refused", "codex-1 gets 1, codex-1 gets 1, codex-1 gets 1, codex-1 gets enter")
	d.wantState(request, threads.Pending)
	d.server.Refuse("input", p.block, "")
	d.later(d.cooldown)
	d.want("only Enter again", "codex-1 gets 1, codex-1 gets 1, "+rung+", codex-1 gets enter")
	d.wantState(request, threads.Delivered)
}

func TestFullDisk(t *testing.T) {
	d := newTrial(t, agent.Codex)
	request := d.ask("codex-1")
	d.refuseChanges(true)
	d.looks()
	d.later(d.cooldown)
	d.want("the paste can't be saved", "codex-1 gets 1")
	d.refuseChanges(false)
	d.later(d.cooldown)
	d.want("it isn't pasted twice", rung)
	d.wantState(request, threads.Delivered)

	second := d.ask("codex-1")
	d.now = d.now.Add(d.cooldown)
	calls := 0
	tell := d.Tell
	d.Tell = func() { // after the paste was saved
		if calls++; calls == 1 {
			d.refuseChanges(true)
		}
		tell()
	}
	d.looks()
	d.later(d.cooldown)
	want := rung + ", codex-1 gets 2, codex-1 gets enter"
	d.want("Enter can't be saved", want)
	d.wantState(second, threads.Pending)
	d.refuseChanges(false)
	d.later(d.cooldown)
	d.want("Enter isn't sent twice", want)
	d.wantState(second, threads.Delivered)
}

// As while a text of `hub send` waits for its Enter.
func TestPaneWhereSomeoneTypes(t *testing.T) {
	d := newTrial(t, agent.Codex, agent.Cursor)
	d.ask("codex-1")
	d.ask("cursor-1")
	block := d.panes[0].block
	d.Typing.Store(block, true)
	d.looks()
	before := "cursor-1 gets 2, cursor-1 gets enter"
	d.want("only the other pane", before)

	d.Typing.Delete(block)
	kept := false
	d.server.BeforeAnswer("input", func() { _, kept = d.Typing.Load(block) })
	d.looks()
	d.want("the pane is free", before+", "+rung)
	if _, still := d.Typing.Load(block); !kept || still {
		t.Errorf("kept for itself from the paste on: %v, and after Enter: %v", kept, still)
	}
}

func TestRexServerWithoutInput(t *testing.T) {
	d := newTrial(t, agent.Codex, agent.Claude)
	d.server.BeRex101()
	client, err := rex.Dial(t.Context(), d.server.Socket)
	must(t, err)
	t.Cleanup(client.Close)
	go func() {
		for range client.Events() {
		}
	}()
	_, err = client.Call(t.Context(), "session.attach", map[string]any{"session_id": d.session}, nil)
	must(t, err)
	d.client = client
	codex, claude := d.ask("codex-1"), d.ask("claude-1")
	d.sync()
	d.status.Rex.Version, d.status.Rex.InstanceID = "1.0.1", "i"

	d.looks()
	d.later(d.patience)
	d.later(d.cooldown)
	d.want("nothing typed", "")
	d.wantState(codex, threads.Pending)
	d.wantState(claude, threads.Pending)
	if got := d.offered(); !strings.Contains(got, fmt.Sprintf("%d to claude-1", claude)) {
		t.Errorf("hooks may take %s", got)
	}
	const line = "Rex Server 1.0.1 can't type into panes; update Rex Server to 1.1 or later"
	if got := strings.Count(d.log.String(), line); got != 1 || strings.Contains(d.log.String(), "doorbell not rung") {
		t.Errorf("logged %d times, or tried to type: %s", got, d.log.String())
	}
}

// Rex Server's help document may not tell, and then the first refused line does.
func TestRexServerRefusesInput(t *testing.T) {
	d := newTrial(t, agent.Claude)
	p := d.panes[0]
	request := d.ask("claude-1")
	d.server.Refuse("input", p.block, rex.CodeMethodNotFound)
	d.looks()
	d.later(d.patience)
	d.later(d.cooldown)
	d.later(d.cooldown)
	if got := len(d.server.Calls("input")); got != 1 {
		t.Errorf("%d input calls", got)
	}
	d.wantState(request, threads.Pending)
	if got := d.offered(); got != fmt.Sprintf("%d to claude-1", request) {
		t.Errorf("hooks may take %q", got)
	}
	if got := strings.Count(d.log.String(), "can't type into panes; update Rex Server to 1.1 or later"); got != 1 {
		t.Errorf("logged %d times: %s", got, d.log.String())
	}
}
