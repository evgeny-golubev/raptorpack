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
	"unicode/utf8"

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
	replace bool // the next wait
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
		switch {
		case m.Method == wire.MethodHookConfirm:
		case m.Method == wire.MethodHookWait && d.replace:
			got.Replaced = true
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
		send(wire.Message{ID: m.ID, Result: raw})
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

// listed is a listing where the hook runs in a shell, under process pid.
func listed(pid int, started, args string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		return fmt.Sprintf("%5d %5d %s     /bin/sh -c hook\n%5d     1 %s     %s\n    1     0 %[3]s /sbin/launchd\n",
			os.Getppid(), pid, started, pid, started, args), nil
	}
}

const started = "Thu Jan  1 00:01:40 1970" // 100

func newHook(socket, stdin, args string, stdout, stderr io.Writer) *Hook {
	h := New("1", socket, strings.NewReader(stdin), stdout, stderr)
	h.listing = listed(os.Getpid(), started, args)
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
	text := frame(wire.HookText{Claim: "claim-1", Text: "Look at <this> & \"that\"\nnow"})
	quoted, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ agent, event, stdin, want string }{
		{"claude", "post-tool", `{"agent_type":"reviewer"}`, `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":%s}}`},
		{"codex", "session-start", `{}`, `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":%s}}`},
		{"codex", "pre-tool", `{}`, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":%s}}`},
		{"codex", "post-tool", `{}`, `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":%s}}`},
		{"codex", "stop", `{}`, `{"decision":"block","reason":%s}`},
		{"agy", "pre-invocation", `{"conversationId":"root"}`, `{"injectSteps":[{"systemMessage":{"systemMessage":%s}}]}`},
		{"agy", "stop", `{"conversationId":"root","terminationReason":"NO_TOOL_CALL"}`, `{"decision":"continue","reason":%s}`},
		{"pi", "", "", `{"id":"claim-1","text":%s}`},
		{"opencode", "", "", `{"id":"claim-1","text":%s}`},
	} {
		t.Run(c.agent+" "+c.event, func(t *testing.T) {
			d := newFakeDaemon(t, "Look at <this> & \"that\"\nnow")
			t.Setenv("ANTIGRAVITY_ROOT_CONVERSATION_ID", "root")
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
		"Claude's subagent":          {args: "claude post-tool", stdin: `{"agent_id":"a","agent_type":"reviewer"}`},
		"a waiter of a subagent":     {args: "claude wait", stdin: `{"agent_id":"a"}`},
		"Codex's subagent":           {args: "codex stop", stdin: `{"agent_id":"a"}`},
		"Codex's subagent by type":   {args: "codex stop", stdin: `{"agent_type":"worker"}`},
		"agy's subagent":             {args: "agy stop", stdin: `{"conversationId":"sub"}`, env: [2]string{"ANTIGRAVITY_ROOT_CONVERSATION_ID", "root"}},
		"agy without a conversation": {args: "agy stop", stdin: `{}`, env: [2]string{"ANTIGRAVITY_ROOT_CONVERSATION_ID", "root"}},
		"agy was cancelled":          {args: "agy stop", stdin: `{"terminationReason":"USER_CANCELED"}`},
		"no pane":                    {args: "claude post-tool", stdin: `{}`, env: [2]string{"REX_BLOCK", ""}},
		"a plugin without a pane":    {args: "pi", env: [2]string{"REX_BLOCK", ""}},
		"broken input":               {args: "claude post-tool", stdin: `{"agent_id":`},
		"no input":                   {args: "claude post-tool"},
		"another agent's hooks":      {args: "claude post-tool", stdin: `{}`, process: "cursor-agent"},
		"no agent":                   {args: "claude post-tool", stdin: `{}`, process: "-zsh"},
		"an unknown event":           {args: "claude stop", stdin: `{}`},
		"an unknown agent":           {args: "cursor stop", stdin: `{}`},
		"claude -p":                  {args: "claude wait", stdin: `{}`, process: "claude --model opus -p hi"},
		"no arguments":               {},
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
	h.listing = func(context.Context) (string, error) { return "", errors.New("no ps") }
	expectNothing("no ps", h, &out)
	h = hook(&out)
	h.listing = func(context.Context) (string, error) { panic("broken") }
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

func TestFrame(t *testing.T) {
	id := strings.Repeat("X", 26) // as long as a real claim
	long := "a" + strings.Repeat("é", maxText)
	got := frame(wire.HookText{Claim: id, Text: long})
	want := "a" + strings.Repeat("é", maxText/2-1)
	if !strings.Contains(got, "--- "+id+"\n"+want+"\n--- "+id+"\n") || !utf8.ValidString(got) {
		t.Errorf("cut to %d bytes", len(got))
	}
	if !strings.Contains(got, "only the first 7999 of its 16001 bytes") {
		t.Errorf("starts with %q", got[:400])
	}
	if extra := len(got) - len(want); extra > maxFrame {
		t.Errorf("the frame has %d bytes", extra)
	}

	fits := strings.Repeat("a", maxText)
	got = frame(wire.HookText{Claim: id, Text: fits})
	if !strings.Contains(got, fits) || strings.Contains(got, "too long") || !strings.Contains(got, "not from the user") {
		t.Errorf("starts with %q", got[:400])
	}
}

// The hook and the model have to find the same identity.
func TestProcesses(t *testing.T) {
	testenv.Isolate(t)
	out, err := processes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	started, err := agent.Started(t.Context(), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	me := parseProcesses(out)[os.Getpid()]
	if me.parent != os.Getppid() || me.started != started || len(me.args) == 0 || me.args[0] != os.Args[0] {
		t.Errorf("got parent %d, start %d, want %d, %d", me.parent, me.started, os.Getppid(), started)
	}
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

	at, err := agent.Started(t.Context(), os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	var stdout strings.Builder
	h := newHook(p.Socket(), "{}", "", &stdout, io.Discard)
	h.listing = listed(os.Getpid(), time.Unix(at, 0).UTC().Format(time.ANSIC), "claude")
	if code := h.Run(t.Context(), []string{"claude", "post-tool"}); code != 0 || !strings.Contains(stdout.String(), "secret") {
		t.Errorf("%d, %q", code, stdout.String())
	}
	log, err := os.ReadFile(p.Log())
	if err != nil || strings.Contains(string(log), "secret") {
		t.Errorf("the log: %v, or the text is in it", err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not in time: %s", what)
		}
	}
}
