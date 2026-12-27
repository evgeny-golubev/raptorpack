package daemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// messageTrial serves dashboard_message of a hubTrial's Hub on a socket of its own, for
// a Dashboard of ours whose commands the plugin runs.
type messageTrial struct {
	*hubTrial
	messageSocket string
	dash          talkPane
}

func newMessageTrial(t *testing.T) *messageTrial {
	t.Helper()
	d := &messageTrial{hubTrial: newHubTrial(t)}
	d.rex.SetPlugins(rex.Plugin{Name: "raptorpack", PID: pluginPID})
	d.runBy(pluginPID, noTerminal)
	eventually(t, "the agents", func() bool { return len(d.model.status().Agents) == 4 })
	d.dash = d.talkTrial.opens(dashboardLabel, dashboardFlavor)
	d.messageSocket = filepath.Join(d.p.State, "message.sock")
	s := newServer("1", slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.h.handleMessage(s)
	listener, err := listen(d.messageSocket)
	uiMust(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { _ = s.serve(ctx, listener) })
	t.Cleanup(func() { cancel(); running.Wait() })
	return d
}

func (d *messageTrial) sends(from talkPane, block, message string) error {
	d.t.Helper()
	c := hook(d.t, d.messageSocket, from.block)
	defer c.Close()
	return c.Call(testContext(d.t), wire.MethodDashboardMessage, wire.DashboardMessage{Block: block, Message: message}, nil)
}

func (d *messageTrial) wantTyped(block string, want ...string) {
	d.t.Helper()
	if got := d.typed(block); !slices.Equal(got, want) {
		d.t.Errorf("typed %q, want %q", got, want)
	}
}

func TestMessage(t *testing.T) {
	for _, c := range []struct {
		name  string
		state string // by Rex
		own   agent.State
		since func(d *messageTrial, block string)
		want  string // empty when it is sent
	}{
		{name: "idle", state: "idle", own: agent.Idle},
		{name: "done", state: "done", own: agent.Idle},
		{name: "idle only by Rex", state: "idle"},
		{name: "idle only by its files", state: "nothing", own: agent.Idle},
		{name: "working", state: "working", own: agent.Idle, want: "the agent is working"},
		{name: "working by its files", state: "idle", own: agent.Working, want: "the agent is working"},
		{name: "blocked", state: "blocked", own: agent.Idle, want: "waits for you"},
		{name: "blocked by its files", state: "idle", own: agent.Blocked, want: "waits for you"},
		{name: "failed", state: "error", own: agent.Idle, want: "has failed"},
		{name: "unknown", state: "nothing", want: "can't tell whether"},
		{name: "a shell in its place", state: "idle", want: "isn't in front", since: func(d *messageTrial, block string) {
			d.rex.SetProcess(block, program(1, "-zsh", "/src"))
		}},
		{name: "another agent in its place", state: "idle", want: "isn't in front", since: func(d *messageTrial, block string) {
			d.rex.SetProcess(block, program(105, "claude", "/src"))
		}},
	} {
		for _, pasted := range []bool{false, true} { // whether it's so only after the paste
			t.Run(fmt.Sprintf("%s, pasted %v", c.name, pasted), func(t *testing.T) {
				d := newMessageTrial(t)
				block := d.partner("idle").BlockID
				change := func() {
					if c.state == "nothing" {
						d.rex.SetStatus(block)
					} else {
						d.rex.SetStatus(block, rex.StatusRecord{State: c.state})
					}
					d.says(c.own)
					if c.since != nil {
						c.since(d, block)
					}
				}
				if pasted {
					d.rex.BeforeAnswer("input", change)
				} else {
					// After the daemon has looked the agent up, but its files tell their state right then.
					d.says(c.own)
					processes, once := d.h.talk.processes, sync.OnceFunc(change)
					d.h.talk.processes = func(ctx context.Context, pid int) (map[int]agent.Process, error) {
						once()
						return processes(ctx, pid)
					}
				}
				err := d.sends(d.dash, block, "go\non")
				switch {
				case c.want == "":
					uiMust(t, err)
					d.wantTyped(block, "go\non", "enter")
				case pasted:
					wantRefused(t, "Enter", err, wire.CodeFailed, "without Enter")
					wantRefused(t, "Enter", err, wire.CodeFailed, c.want)
					d.wantTyped(block, "go\non")
				default:
					wantRefused(t, "the paste", err, wire.CodeFailed, "nothing was typed: ")
					wantRefused(t, "the paste", err, wire.CodeFailed, c.want)
					d.wantTyped(block)
				}
			})
		}
	}
}

// A prompt from a sidecar's Prompts tab.
func TestMessageInserted(t *testing.T) {
	for _, c := range []struct {
		state string
		own   agent.State
		want  string
	}{
		{state: "idle", own: agent.Idle},
		{state: "working", own: agent.Working},
		{state: "blocked", own: agent.Idle, want: "waits for you"},
		{state: "working", own: agent.Blocked, want: "waits for you"},
	} {
		d := newMessageTrial(t)
		side := d.talkTrial.opens(sidecarLabel, sidecarFlavor)
		block := d.partner("idle").BlockID
		d.rex.SetStatus(block, rex.StatusRecord{State: c.state})
		d.says(c.own)
		client := hook(t, d.messageSocket, side.block)
		err := client.Call(testContext(t), wire.MethodDashboardMessage, wire.DashboardMessage{Block: block, Message: "go\non", Insert: true}, nil)
		client.Close()
		if c.want == "" {
			uiMust(t, err)
			d.wantTyped(block, "go\non")
		} else {
			wantRefused(t, c.state, err, wire.CodeFailed, c.want)
			d.wantTyped(block)
		}
	}
}

// The same kind and PID, started at another time, is another program.
func TestMessageToAChangedProgram(t *testing.T) {
	d := newMessageTrial(t)
	block := d.partner("idle").BlockID
	before := d.h.talk.processes
	d.h.talk.processes = func(ctx context.Context, pid int) (map[int]agent.Process, error) {
		running, err := before(ctx, pid)
		if a, ok := running[201]; ok {
			a.Started++
			running[201] = a
		}
		return running, err
	}
	wantRefused(t, "a new start", d.sends(d.dash, block, "x"), wire.CodeFailed, "nothing was typed: the agent isn't in front")
	d.wantTyped(block)
}

// Its files can take seconds to read, and in that time it can end.
func TestMessageToAnAgentThatEndsWhileItsFilesAreRead(t *testing.T) {
	d := newMessageTrial(t)
	block := d.partner("idle").BlockID
	d.h.adapters = agentFiles{agent.Codex: slowFiles{d.h.adapters[agent.Codex], func() {
		d.rex.SetProcess(block, program(1, "-zsh", "/src"))
	}}}
	wantRefused(t, "a shell", d.sends(d.dash, block, "x"), wire.CodeFailed, "nothing was typed: the agent isn't in front")
	d.wantTyped(block)
}

type slowFiles struct {
	agent.Adapter
	meanwhile func()
}

func (f slowFiles) Session(ctx context.Context, p agent.Pane) (*agent.Session, error) {
	f.meanwhile()
	return f.Adapter.Session(ctx, p)
}

// As in a daemon that just started, when nothing has asked Rex yet.
func TestMessageIsTheFirstCallToRex(t *testing.T) {
	d := newMessageTrial(t)
	d.rex.SetStatus(d.claude.block, rex.StatusRecord{State: "idle"})
	d.h.mu.Lock()
	d.h.opener.rex = nil
	d.h.mu.Unlock()
	uiMust(t, d.sends(d.dash, d.claude.block, "x"))
	d.wantTyped(d.claude.block, "x", "enter")
}

func TestMessageToAnAgentThatIsNoRun(t *testing.T) {
	d := newMessageTrial(t)
	d.rex.SetStatus(d.claude.block, rex.StatusRecord{State: "idle"})
	d.rex.Focus(d.claude.block)
	uiMust(t, d.sends(d.dash, d.claude.block, "x"))
	d.wantTyped(d.claude.block, "x", "enter")
}

func TestMessageOnlyFromOurPanels(t *testing.T) {
	d := newMessageTrial(t)
	block := d.partner("idle").BlockID
	pond := d.talkTrial.opens("Pond: api", pondFlavor)
	refused := func(what string, from talkPane) {
		t.Helper()
		wantRefused(t, what, d.sends(from, block, "x"), wire.CodeFailed, "only a Dashboard or a sidecar that RaptorPack opened")
	}
	for what, from := range map[string]talkPane{"no pane": {}, "an agent": d.claude, "a shell": d.shell, "a pond": pond} {
		refused(what, from)
	}
	theirs := talkPane{d.rex.AddSplit(d.shell.block), 0}
	d.rex.FlavorPane(theirs.block, dashboardFlavor)
	eventually(t, "the pane", func() bool { return d.model.tab(theirs.block).id != "" })
	refused("a Dashboard that we didn't open", theirs)
	d.runBy(101, noTerminal)
	refused("an agent that names our Dashboard", d.dash)
	d.runBy(pluginPID, "ttys000")
	refused("a program with a terminal", d.dash)
	d.wantTyped(block)

	d.runBy(pluginPID, noTerminal)
	d.rex.Refuse("server.status", "", rex.CodeBadRequest)
	wantRefused(t, "without Rex's plugins", d.sends(d.dash, block, "x"), wire.CodeFailed, "can't tell who calls")
	d.wantTyped(block)
}

func TestMessageRefuses(t *testing.T) {
	d := newMessageTrial(t)
	block := d.partner("idle").BlockID
	for what, to := range map[string]string{"a shell": d.shell.block, "an unknown pane": "block:999"} {
		wantRefused(t, what, d.sends(d.dash, to, "x"), wire.CodeFailed, "isn't in Rex")
	}
	wantRefused(t, "no agent", d.sends(d.dash, "", "x"), wire.CodeBadParams, "a pane is needed")
	wantRefused(t, "no text", d.sends(d.dash, block, " \n\x1b[0m"), wire.CodeFailed, "there is no message")
	wantRefused(t, "a long text", d.sends(d.dash, block, strings.Repeat("a", hubMaxTask+1)), wire.CodeFailed, "200001 bytes")
	d.typing.Store(block, true)
	wantRefused(t, "beside a doorbell", d.sends(d.dash, block, "x"), wire.CodeFailed, "is just being typed")
	d.typing.Delete(block)
	for _, method := range []string{"process", "program_status"} {
		d.rex.Refuse(method, block, rex.CodeNotFound)
		wantRefused(t, "a pane gone at "+method, d.sends(d.dash, block, "x"), wire.CodeFailed, "isn't in Rex")
		d.rex.Refuse(method, block, "")
	}
	d.wantTyped(block)
}

func TestMessageToAOneshot(t *testing.T) {
	d := newMessageTrial(t)
	block := d.starts(wire.HubStart{Agent: "codex", Task: "x"}).BlockID
	d.agentIn(block, "idle")
	wantRefused(t, "a oneshot", d.sends(d.dash, block, "x"), wire.CodeFailed, "a oneshot takes no messages")
	d.wantTyped(block)
}
