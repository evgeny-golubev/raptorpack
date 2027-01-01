package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// fakeDaemon gives its texts to hooks, with the claims "claim-1" and so on, and
// keeps the calls as lines. Without a text a wait stays open.
type fakeDaemon struct {
	socket   string
	listener net.Listener

	mu      sync.Mutex
	version string
	replace bool   // the next wait
	refusal string // the code that the next wait gets
	texts   []string
	given   int
	calls   []string
	conns   []net.Conn
}

func newFakeDaemon(t *testing.T, texts ...string) *fakeDaemon {
	t.Helper()
	testenv.Isolate(t)
	t.Setenv("REX_BLOCK", "b")
	d := &fakeDaemon{socket: filepath.Join(os.Getenv("RAPTORPACK_HOME"), "s"), version: "1", texts: texts}
	d.start(t)
	t.Cleanup(d.stop)
	return d
}

func (d *fakeDaemon) start(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("unix", d.socket)
	if err != nil {
		t.Fatal(err)
	}
	d.listener = listener
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			d.mu.Lock()
			d.conns = append(d.conns, conn)
			d.mu.Unlock()
			go d.serve(conn)
		}
	}()
}

func (d *fakeDaemon) stop() {
	_ = d.listener.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, conn := range d.conns {
		_ = conn.Close()
	}
}

func (d *fakeDaemon) serve(conn net.Conn) {
	lines := wire.NewReader(conn)
	hello, err := lines.Read()
	if err != nil || hello.Hello == nil {
		return
	}
	send := func(m wire.Message) {
		line, _ := wire.Encode(m)
		_, _ = conn.Write(line)
	}
	d.mu.Lock()
	version := d.version
	d.mu.Unlock()
	send(wire.Message{Welcome: &wire.Welcome{Version: version}})
	for {
		m, err := lines.Read()
		if err != nil {
			return
		}
		d.mu.Lock()
		d.calls = append(d.calls, fmt.Sprintf("%s %s %s", hello.Hello.Block, m.Method, m.Params))
		var got wire.HookText
		var refused *wire.Error
		switch {
		case m.Method == wire.MethodHookConfirm, m.Method == wire.MethodHookSession:
		case m.Method == wire.MethodHookWait && d.replace:
			got.Replaced = true
		case m.Method == wire.MethodHookWait && d.refusal != "":
			refused, d.refusal = &wire.Error{Code: d.refusal}, ""
		case len(d.texts) > 0:
			d.given++
			got = wire.HookText{Claim: fmt.Sprintf("claim-%d", d.given), Text: d.texts[0]}
			d.texts = d.texts[1:]
		case m.Method == wire.MethodHookWait:
			d.mu.Unlock()
			continue
		}
		d.mu.Unlock()
		raw, _ := json.Marshal(got)
		send(wire.Message{ID: m.ID, Result: raw, Error: refused})
	}
}

func (d *fakeDaemon) set(change func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change()
}

func (d *fakeDaemon) called() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls)
}

// result is a hook's output and exit code.
type result struct {
	code           int
	stdout, stderr string
}

// listed has the hook run in a shell, under process pid.
func listed(pid int, started int64, argv0 string) func(context.Context, int) (map[int]agent.Process, error) {
	return func(context.Context, int) (map[int]agent.Process, error) {
		return map[int]agent.Process{
			os.Getppid(): {Parent: pid, Started: started, Argv0: "/bin/sh"},
			pid:          {Parent: 1, Started: started, Argv0: argv0},
			1:            {Started: started, Argv0: "/sbin/launchd"},
		}, nil
	}
}

const started = 100

func newHook(socket, stdin, args string, stdout, stderr io.Writer) *Hook {
	h := New("1", socket, strings.NewReader(stdin), stdout, stderr)
	argv0, _, _ := strings.Cut(args, " ")
	h.processes = listed(os.Getpid(), started, argv0)
	h.args = func(context.Context, int) (string, error) { return args + "\n", nil }
	h.retry, h.aliveCheck = 5*time.Millisecond, 5*time.Millisecond
	return h
}

func run(t *testing.T, socket, stdin, args string, hookArgs ...string) result {
	t.Helper()
	var stdout, stderr strings.Builder
	code := newHook(socket, stdin, args, &stdout, &stderr).Run(t.Context(), hookArgs)
	return result{code, stdout.String(), stderr.String()}
}

func callLine(method, kind, event string) string {
	return fmt.Sprintf(`b %s {"agent":%q,"pid":%d,"started":100,"event":%q}`, method, kind, os.Getpid(), event)
}

const confirmLine = `b hook_confirm {"claim":"claim-1"}`

func TestEvents(t *testing.T) {
	const text = "Look at <this> & \"that\"\nnow"
	quoted, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ agent, event, stdin, want string }{
		{"claude", "post-tool", `{"agent_type":"reviewer"}`, `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":%s}}`},
		{"agy", "pre-invocation", `{"conversationId":"root","rootConversationId":"root"}`, `{"injectSteps":[{"systemMessage":{"systemMessage":%s}}]}`},
		{"grok", "post-tool", `{"session_id":"a","tool_name":"Read"}`, `{"hookSpecificOutput":{"additionalContext":%s,"hookEventName":"PostToolUse"}}`},
		{"grok", "stop", `{"session_id":"a","reason":"end_turn"}`, `{"hookSpecificOutput":{"additionalContext":%s,"hookEventName":"Stop"}}`},
		{"agy", "stop", `{"conversationId":"root","rootConversationId":"root","terminationReason":"NO_TOOL_CALL"}`, `{"decision":"continue","reason":%s}`},
		{"pi", "", "", `{"id":"claim-1","text":%s}`},
		{"opencode", "", "", `{"id":"claim-1","text":%s}`},
	} {
		t.Run(c.agent+" "+c.event, func(t *testing.T) {
			d := newFakeDaemon(t, text)
			args, event, calls := []string{c.agent, c.event}, c.event, 2
			if c.event == "" {
				args, event, calls = args[:1], "poll", 1
			}
			got := run(t, d.socket, c.stdin, "/bin/"+c.agent+" --resume", args...)
			var out, want any
			if err := json.Unmarshal([]byte(got.stdout), &out); err != nil {
				t.Fatalf("%+v: %v", got, err)
			}
			if err := json.Unmarshal(fmt.Appendf(nil, c.want, quoted), &want); err != nil {
				t.Fatal(err)
			}
			if got.code != 0 || got.stderr != "" || !reflect.DeepEqual(out, want) {
				t.Errorf("got %+v", got)
			}
			all := []string{callLine("hook_claim", c.agent, event), confirmLine}
			if called := d.called(); !slices.Equal(called, all[:calls]) {
				t.Errorf("calls: %q", called)
			}
			if got := run(t, d.socket, c.stdin, c.agent, args...); got != (result{}) {
				t.Errorf("nothing waits: %+v", got)
			}
		})
	}
}

func TestCodexOnlyTellsItsSession(t *testing.T) {
	d := newFakeDaemon(t, "text")
	var want []string
	for _, event := range []string{"session-start", "pre-tool", "post-tool", "stop"} {
		if got := run(t, d.socket, `{"session_id":"0199-aa"}`, "codex", "codex", event); got != (result{}) {
			t.Errorf("%s: got %+v", event, got)
		}
		want = append(want, strings.TrimSuffix(callLine("hook_session", "codex", event), "}")+`,"session_id":"0199-aa"}`)
	}
	if got := run(t, d.socket, `{}`, "codex", "codex", "stop"); got != (result{}) {
		t.Errorf("without a session: got %+v", got)
	}
	want = append(want, callLine("hook_session", "codex", "stop"))
	if called := d.called(); !slices.Equal(called, want) {
		t.Errorf("calls: %q", called)
	}
}

func TestPluginConfirms(t *testing.T) {
	d := newFakeDaemon(t, "text")
	for _, kind := range []string{"pi", "opencode"} {
		if got := run(t, d.socket, "", "", kind, "done", "claim-1"); got != (result{}) {
			t.Errorf("got %+v", got)
		}
	}
	if called := d.called(); !slices.Equal(called, []string{confirmLine, confirmLine}) {
		t.Errorf("calls: %q", called)
	}
}

func TestIgnored(t *testing.T) {
	d := newFakeDaemon(t, "text")
	for name, c := range map[string]struct {
		args, stdin, process string
		env                  [2]string
	}{
		"Claude's subagent":        {args: "claude post-tool", stdin: `{"agent_id":"a","agent_type":"reviewer"}`},
		"a waiter of a subagent":   {args: "claude wait", stdin: `{"agent_id":"a"}`},
		"Codex's subagent":         {args: "codex stop", stdin: `{"agent_id":"a","session_id":"sub"}`},
		"Codex's subagent by type": {args: "codex stop", stdin: `{"agent_type":"worker","session_id":"sub"}`},
		"agy's subagent":           {args: "agy stop", stdin: `{"conversationId":"sub","rootConversationId":"root"}`},
		"agy without a root":       {args: "agy stop", stdin: `{"conversationId":"a"}`},
		"agy was cancelled":        {args: "agy stop", stdin: `{"conversationId":"root","rootConversationId":"root","terminationReason":"USER_CANCELED"}`},
		"no pane":                  {args: "claude post-tool", stdin: `{}`, env: [2]string{"REX_BLOCK", ""}},
		"a plugin without a pane":  {args: "pi", env: [2]string{"REX_BLOCK", ""}},
		"broken input":             {args: "claude post-tool", stdin: `{"agent_id":`},
		"no input":                 {args: "claude post-tool"},
		"Grok's subagent":          {args: "grok post-tool", stdin: `{"agent_id":"a","agent_type":"explore"}`},
		"Grok quits":               {args: "grok stop", stdin: `{"reason":"shutdown"}`},
		"Claude's hooks in Grok":   {args: "claude post-tool", stdin: `{}`, process: "grok"},
		"Claude's waiter in Grok":  {args: "claude wait", stdin: `{}`, process: "grok"},
		"no agent":                 {args: "claude post-tool", stdin: `{}`, process: "-zsh"},
		"an unknown event":         {args: "claude stop", stdin: `{}`},
		"Codex's unknown event":    {args: "codex wait", stdin: `{"session_id":"a"}`},
		"an unknown agent":         {args: "gemini stop", stdin: `{}`},
		"claude -p":                {args: "claude wait", stdin: `{}`, process: "claude --model opus -p hi"},
		"no arguments":             {},
	} {
		t.Run(name, func(t *testing.T) {
			if c.env[0] != "" {
				t.Setenv(c.env[0], c.env[1])
			}
			args := strings.Fields(c.args)
			if c.process == "" && len(args) > 0 {
				c.process = args[0]
			}
			if got := run(t, d.socket, c.stdin, c.process, args...); got != (result{}) {
				t.Errorf("got %+v", got)
			}
		})
	}
	if called := d.called(); len(called) != 0 {
		t.Errorf("calls: %q", called)
	}
}

func TestTrouble(t *testing.T) {
	d := newFakeDaemon(t, "text")
	hook := func(stdout io.Writer) *Hook { return newHook(d.socket, "{}", "claude", stdout, io.Discard) }
	args := []string{"claude", "post-tool"}
	expectNothing := func(name string, h *Hook, out *strings.Builder) {
		t.Helper()
		h.limit = 50 * time.Millisecond
		if code := h.Run(t.Context(), args); code != 0 || out.Len() > 0 {
			t.Errorf("%s: %d, %q", name, code, out)
		}
	}

	var out strings.Builder
	h := hook(&out)
	h.processes = func(context.Context, int) (map[int]agent.Process, error) { return nil, errors.New("no ps") }
	expectNothing("no ps", h, &out)
	h = hook(&out)
	h.processes = func(context.Context, int) (map[int]agent.Process, error) { panic("broken") }
	expectNothing("a panic", h, &out)
	h = hook(&out)
	open, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	h.stdin = open
	expectNothing("an input that stays open", h, &out)
	d.set(func() { d.version = "2" })
	expectNothing("another version", hook(&out), &out)
	d.set(func() { d.version = "1" })
	if called := d.called(); len(called) != 0 {
		t.Errorf("calls: %q", called)
	}

	_, closed := io.Pipe()
	_ = closed.Close()
	expectNothing("a closed output", hook(closed), &out)
	if called := d.called(); len(called) != 1 {
		t.Errorf("confirmed what wasn't printed: %q", called)
	}

	d.stop()
	expectNothing("a stopped daemon", hook(&out), &out)
	silent, err := net.Listen("unix", d.socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	expectNothing("a daemon that doesn't answer", hook(&out), &out)
}

func TestWithTheDaemon(t *testing.T) {
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "editor")
	s.SetProcess(pane, rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: "claude"}})
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	t.Setenv("REX_BLOCK", pane)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- daemon.Run(ctx, p, "1", false) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	eventually(t, "the test text", func() bool {
		c, err := wire.Dial(t.Context(), p.Socket(), wire.Hello{Role: "hook-test"})
		if err != nil {
			return false
		}
		defer c.Close()
		return c.Call(t.Context(), wire.MethodHookTest, wire.HookTest{Block: pane, Text: "secret"}, nil) == nil
	})

	me, err := agent.Processes(t.Context(), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	var stdout strings.Builder
	h := newHook(p.Socket(), "{}", "", &stdout, io.Discard)
	h.processes = listed(os.Getpid(), me[os.Getpid()].Started, "claude")
	if code := h.Run(t.Context(), []string{"claude", "post-tool"}); code != 0 || !strings.Contains(stdout.String(), "secret") {
		t.Errorf("%d, %q", code, stdout.String())
	}
	log, err := os.ReadFile(p.Log())
	if err != nil || strings.Contains(string(log), "secret") {
		t.Errorf("the log: %v, or the text is in it", err)
	}
}

var eventually = testenv.Eventually

// The background process that goes on with a pane's conversation runs the hooks.
func TestHookInBackground(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	sessions := filepath.Join(home, ".claude", "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	for pid, text := range map[int]string{os.Getpid(): `{"sessionId":"new","jobId":"j1"}`, 4242: `{"sessionId":"old","parkedJobId":"j1"}`} {
		if err := os.WriteFile(filepath.Join(sessions, fmt.Sprintf("%d.json", pid)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := newHook("", "{}", "", io.Discard, io.Discard)
	background := listed(os.Getpid(), started, "claude bg-spare")
	for _, c := range []struct {
		what, pane string
		want       int
	}{{"the pane's Claude runs", "claude", 4242}, {"it ended", "", 0}} {
		h.processes = func(ctx context.Context, pid int) (map[int]agent.Process, error) {
			all, err := background(ctx, pid)
			if c.pane != "" {
				all[4242] = agent.Process{Parent: 1, Started: 50, Argv0: c.pane}
			}
			return all, err
		}
		call, err := h.caller(t.Context(), agent.Claude, "post-tool")
		if call.PID != c.want || (err == nil) != (c.want != 0) || c.want != 0 && call.Started != 50 {
			t.Errorf("%s: got %+v, %v", c.what, call, err)
		}
	}
}
