// Package hook is what the agents' own hooks run: it passes on a text that
// waits for their agent, or for Codex only tells its session. It must never
// disturb the agent, so without a text, and with any error, it ends with exit
// code 0 and no output.
package hook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var errNoAgent = errors.New("the hook wasn't called by its agent")

type Hook struct {
	version string
	socket  string
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer

	processes  func(context.Context, int) (map[int]agent.Process, error)
	args       func(context.Context, int) (string, error)
	limit      time.Duration // for all but the waiting
	waitLimit  time.Duration
	retry      time.Duration
	aliveCheck time.Duration
}

func New(version, socket string, stdin io.Reader, stdout, stderr io.Writer) *Hook {
	return &Hook{
		version: version, socket: socket, stdin: stdin, stdout: stdout, stderr: stderr,
		processes:  agent.Processes,
		args:       agent.Args,
		limit:      2 * time.Second,
		waitLimit:  24*time.Hour - time.Minute, // just under the installed hook's timeout
		retry:      time.Second,
		aliveCheck: 5 * time.Second,
	}
}

// Run is `raptorpack hook` with its arguments, and returns the exit code. Only a
// text for `claude wait` gives another one than 0.
func (h *Hook) Run(ctx context.Context, args []string) (code int) {
	// A panic would exit with 2, which agents take as a decision.
	defer func() {
		if recover() != nil {
			code = 0
		}
	}()
	if len(args) == 0 {
		return 0
	}
	limited, cancel := context.WithTimeout(ctx, h.limit)
	defer cancel()
	kind, block := agent.Kind(args[0]), os.Getenv("REX_BLOCK")

	if isPlugin(kind) {
		switch {
		case block == "":
		case len(args) == 1:
			h.pass(limited, block, kind, "poll", input{}, forPlugin)
		case len(args) == 3 && args[1] == "done":
			h.confirm(limited, block, args[2])
		}
		return 0
	}

	// Read even when it isn't needed: Claude shows an error when a hook ends
	// before it took all its input.
	in, err := h.input(limited)
	if err != nil || block == "" || len(args) != 2 || in.ignored(kind) {
		return 0
	}
	if kind == agent.Claude && args[1] == "wait" {
		return h.wait(ctx, block)
	}
	if kind == agent.Claude && args[1] == "question" {
		return h.question(ctx, block, in)
	}
	if kind == agent.Codex && codexEvents[args[1]] {
		h.tellSession(limited, block, args[1], in.SessionID)
	} else if format := formats[kind][args[1]]; format != nil {
		h.pass(limited, block, kind, args[1], in, format)
	}
	return 0
}

func isPlugin(kind agent.Kind) bool { return kind == agent.Pi || kind == agent.OpenCode }

type input struct {
	AgentID           string `json:"agent_id"`
	AgentType         string `json:"agent_type"`
	SessionID         string `json:"session_id"`
	ConversationID    string `json:"conversationId"`
	RootConversation  string `json:"rootConversationId"`
	TerminationReason string `json:"terminationReason"`
	Reason            string `json:"reason"`

	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
}

func (h *Hook) input(ctx context.Context) (input, error) {
	var in input
	read := make(chan error, 1)
	go func() {
		data, err := io.ReadAll(h.stdin)
		if err == nil {
			err = json.Unmarshal(data, &in)
		}
		read <- err
	}()
	select {
	case err := <-read:
		return in, err
	case <-ctx.Done():
		return input{}, ctx.Err()
	}
}

// ignored tells whether a subagent called, which would take its parent's text or
// tell its own session, or whether agy or Grok stopped for another reason than being
// done: a text must not continue what the user cancelled.
func (in input) ignored(kind agent.Kind) bool {
	switch kind {
	case agent.Claude:
		// The main agent of `claude --agent` has an agent_type too.
		return in.AgentID != ""
	case agent.Codex:
		return in.AgentID != "" || in.AgentType != ""
	case agent.Grok:
		// It runs its stop hooks once more when it quits, and takes no text then.
		return in.AgentID != "" || in.AgentType != "" || in.Reason != "" && in.Reason != "end_turn"
	case agent.Agy:
		// agy before 1.5.22 sends no root, so a subagent can't be told apart.
		return in.RootConversation == "" || in.RootConversation != in.ConversationID ||
			in.TerminationReason != "" && in.TerminationReason != "NO_TOOL_CALL"
	}
	return false
}

// pass claims a text, prints it and confirms. A plugin confirms by itself.
func (h *Hook) pass(ctx context.Context, block string, kind agent.Kind, event string, in input, format format) {
	c, err := h.dial(ctx, block)
	if err != nil {
		return
	}
	defer c.Close()
	call, err := h.caller(ctx, kind, event)
	if err != nil {
		return
	}
	if kind == agent.Claude {
		call.Tool = in.ToolName
	}
	var got wire.HookText
	if c.Call(ctx, wire.MethodHookClaim, call, &got) != nil || got.Claim == "" {
		return
	}
	out, err := json.Marshal(format(got.Claim, got.Text))
	if err != nil {
		return
	}
	if _, err := h.stdout.Write(append(out, '\n')); err != nil || isPlugin(kind) {
		return
	}
	_ = c.Call(ctx, wire.MethodHookConfirm, wire.HookConfirm{Claim: got.Claim}, nil)
}

// tellSession tells the daemon which session `codex queue` can wake. Codex doesn't follow
// a text at the end of its turn, so its hooks take none.
func (h *Hook) tellSession(ctx context.Context, block, event, session string) {
	c, err := h.dial(ctx, block)
	if err != nil {
		return
	}
	defer c.Close()
	call, err := h.caller(ctx, agent.Codex, event)
	if err != nil {
		return
	}
	call.SessionID = session
	_ = c.Call(ctx, wire.MethodHookSession, call, nil)
}

func (h *Hook) confirm(ctx context.Context, block, claim string) {
	c, err := h.dial(ctx, block)
	if err != nil {
		return
	}
	defer c.Close()
	_ = c.Call(ctx, wire.MethodHookConfirm, wire.HookConfirm{Claim: claim}, nil)
}

func (h *Hook) dial(ctx context.Context, block string) (*wire.Client, error) {
	return wire.Dial(ctx, h.socket, wire.Hello{Version: h.version, Role: "hook", Block: block})
}

// caller finds the agent that runs this hook. It is the nearest one above:
// another kind than the hook's means that an agent runs another one's hooks.
func (h *Hook) caller(ctx context.Context, kind agent.Kind, event string) (wire.HookCall, error) {
	running, err := h.processes(ctx, 0)
	if err != nil {
		return wire.HookCall{}, err
	}
	home, _ := os.UserHomeDir()
	var above []rex.Proc
	for pid := os.Getppid(); len(above) < len(running); {
		p, ok := running[pid]
		if !ok {
			break
		}
		proc := rex.Proc{PID: pid, Argv0: p.Argv0}
		if kind == agent.Claude {
			if pane := agent.ClaudeInPane(home, pid); pane != 0 {
				proc = rex.Proc{PID: pane, Argv0: running[pane].Argv0}
			}
		}
		above = append(above, proc)
		pid = p.Parent
	}
	id, _ := agent.Detect(rex.Process{Ancestors: above})
	if id.Kind != kind {
		return wire.HookCall{}, errNoAgent
	}
	return wire.HookCall{Agent: string(id.Kind), PID: id.PID, Started: running[id.PID].Started, Event: event}, nil
}
