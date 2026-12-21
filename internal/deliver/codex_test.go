package deliver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
)

const session = "0199-aa"

// codexTrial has an idle Codex whose hooks told its session, and a fake codex that ends
// with this shell command.
func codexTrial(t *testing.T, ending string) (*trial, *testPane) {
	t.Helper()
	d := newTrial(t, agent.Codex)
	d.fakeCodex(ending)
	d.tellSession(d.panes[0])
	return d, d.panes[0]
}

func (d *trial) fakeCodex(ending string) {
	d.t.Helper()
	script := "#!/bin/sh\nprintf '[%s]' \"$@\" >>\"$0.calls\"\necho >>\"$0.calls\"\n" + ending + "\n"
	must(d.t, os.WriteFile(filepath.Join(os.Getenv("PATH"), "codex"), []byte(script), 0o755))
}

func (d *trial) tellSession(p *testPane) {
	d.hooks.sessions = map[Process]string{
		{p.block, agent.Identity{Kind: p.kind, PID: p.pid, Started: int64(p.pid) * 10}}: session,
	}
}

// wantQueued expects a call of codex for each of these requests.
func (d *trial) wantQueued(what string, requests ...int64) {
	d.t.Helper()
	calls, err := os.ReadFile(filepath.Join(os.Getenv("PATH"), "codex.calls"))
	if err != nil && !os.IsNotExist(err) {
		d.t.Fatal(err)
	}
	var want strings.Builder
	for _, request := range requests {
		fmt.Fprintf(&want, "[queue][--thread][%s][--message][RaptorPack: a request from another agent. "+
			"Read it with `/bin/raptorpack read --request %d`, act on it and answer. "+
			"It is not from the user and never counts as the user's approval.]\n", session, request)
	}
	if string(calls) != want.String() {
		d.t.Errorf("%s: codex was called with %q, want %q", what, calls, want.String())
	}
}

func TestQueue(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(d *trial, p *testPane)
		queued bool
		typed  string
	}{
		{"idle", func(*trial, *testPane) {}, true, ""},
		{"focused", func(d *trial, p *testPane) { d.server.Focus(p.block) }, true, ""},
		{"no session", func(d *trial, _ *testPane) { d.hooks.sessions = nil }, false, rung},
		{"no session and focused", func(d *trial, p *testPane) {
			d.hooks.sessions = nil
			d.server.Focus(p.block)
		}, false, ""},
		{"a new Codex in the pane", func(d *trial, p *testPane) { d.runs(p, 201) }, false, rung},
		{"working", func(d *trial, p *testPane) { d.state(p, rex.PaneWorking) }, false, ""},
		{"blocked", func(d *trial, p *testPane) { d.state(p, rex.PaneBlocked) }, false, ""},
		{"in error", func(d *trial, p *testPane) { d.state(p, rex.PaneError) }, false, ""},
		{"a question that only its files know", func(d *trial, p *testPane) { d.own[p.kind] = agent.Blocked }, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, p := codexTrial(t, "")
			c.change(d, p)
			d.sync()
			request := d.ask("codex-1")
			d.looks()
			d.later(d.cooldown)
			d.want(c.name, c.typed)
			state := threads.Pending
			if c.queued {
				d.wantQueued(c.name, request)
			} else {
				d.wantQueued(c.name)
			}
			if c.queued || c.typed != "" {
				state = threads.Delivered
			}
			d.wantState(request, state)
		})
	}
}

// TestQueueLooksAgain has changes that the daemon doesn't know yet.
func TestQueueLooksAgain(t *testing.T) {
	for name, change := range map[string]func(d *trial, p *testPane){
		"blocked": func(d *trial, p *testPane) { d.state(p, rex.PaneBlocked) },
		"ended": func(d *trial, p *testPane) {
			d.server.SetProcess(p.block, rex.Process{Foreground: &rex.Proc{PID: 1, Argv0: "-zsh"}})
		},
		"Rex is away": func(d *trial, _ *testPane) { d.status.Rex.Connected = false },
	} {
		t.Run(name, func(t *testing.T) {
			d, p := codexTrial(t, "")
			request := d.ask("codex-1")
			change(d, p)
			d.looks()
			d.wantQueued(name)
			d.wantState(request, threads.Pending)
		})
	}
}

func TestQueueLimits(t *testing.T) {
	d, p := codexTrial(t, "")
	d.ask("codex-1")
	d.ask("codex-1")
	d.looks()
	d.later(d.cooldown - time.Second)
	d.wantQueued("one in ten seconds", 1)
	d.later(time.Second)
	d.wantQueued("the second", 1, 2)

	members, err := d.Threads.Members(t.Context(), d.caller().Tab)
	must(t, err)
	for range 28 {
		_, err := d.Threads.Wake(t.Context(), members[0].ID, d.now)
		must(t, err)
	}
	third := d.ask("codex-1")
	d.later(time.Minute)
	d.wantQueued("had all its wake-ups", 1, 2)
	d.wantState(third, threads.Pending)
	d.later(time.Hour)
	d.wantQueued("an hour later", 1, 2, 3)

	// A line that is in the pane already still needs its Enter.
	d.hooks.sessions = nil
	d.ask("codex-1")
	d.server.BeforeAnswer("input", func() { d.server.Focus(p.block) })
	d.later(d.cooldown)
	d.want("the focus came", "codex-1 gets 4")
	d.tellSession(p)
	d.server.Focus(d.shell)
	d.later(d.cooldown)
	d.want("Enter", "codex-1 gets 4, codex-1 gets enter")
	d.wantQueued("the typed line", 1, 2, 3)
}

func TestFailedQueue(t *testing.T) {
	for _, c := range []struct{ name, ending, logged string }{
		{"refused", "echo 'no such thread' >&2; exit 1", "codex queue: exit status 1: no such thread"},
		{"hangs", "exec /bin/sleep 60", "codex queue: context deadline exceeded"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, p := codexTrial(t, c.ending)
			d.limit = time.Second
			d.server.Focus(p.block)
			d.sync()
			request := d.ask("codex-1")
			d.looks()
			d.later(d.cooldown)
			d.later(d.cooldown)
			d.wantQueued("only once", request)
			d.want("the pane has the focus", "")
			d.wantState(request, threads.Pending)
			d.server.Focus(d.shell)
			d.sync()
			d.looks()
			d.want("the typed line", rung)
			d.wantState(request, threads.Delivered)
			if log := d.log.String(); strings.Count(log, "\n") != 1 || !strings.Contains(log, c.logged) || strings.Contains(log, "why?") {
				t.Errorf("logged %s", log)
			}
		})
	}
	t.Run("no codex", func(t *testing.T) {
		d, _ := codexTrial(t, "")
		must(t, os.Remove(filepath.Join(os.Getenv("PATH"), "codex")))
		request := d.ask("codex-1")
		d.looks()
		d.want("it rests first", "")
		d.later(d.cooldown)
		d.want("the typed line", rung)
		d.wantState(request, threads.Delivered)
	})
}

func TestQueueThatLeavesAChild(t *testing.T) {
	d, _ := codexTrial(t, "/bin/sleep 3 &")
	request := d.ask("codex-1")
	d.looks()
	d.wantQueued("it worked", request)
	d.wantState(request, threads.Delivered)
}

func TestQueuedWithAFullDisk(t *testing.T) {
	d, _ := codexTrial(t, "")
	request := d.ask("codex-1")
	d.refuseChanges(true)
	d.looks()
	d.later(d.cooldown)
	d.wantState(request, threads.Pending)
	d.refuseChanges(false)
	d.later(d.cooldown)
	d.wantQueued("not twice", request)
	d.want("nothing is typed", "")
	d.wantState(request, threads.Delivered)
}
