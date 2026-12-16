package hook

import (
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// TestMain lets the test binary also play Claude: a process that runs until its
// input ends.
func TestMain(m *testing.M) {
	if os.Getenv("HOOK_TEST_CLAUDE") != "" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func waiting(t *testing.T, socket string, adjust func(*Hook)) <-chan result {
	t.Helper()
	var stdout, stderr strings.Builder
	h := newHook(socket, `{}`, "claude --resume", &stdout, &stderr)
	if adjust != nil {
		adjust(h)
	}
	ended := make(chan result, 1)
	go func() {
		code := h.Run(t.Context(), []string{"claude", "wait"})
		ended <- result{code, stdout.String(), stderr.String()}
	}()
	return ended
}

func expectEnd(t *testing.T, what string, ended <-chan result, want result) {
	t.Helper()
	select {
	case got := <-ended:
		if got != want {
			t.Errorf("%s: got %+v", what, got)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: still waits", what)
	}
}

func (d *fakeDaemon) waits(t *testing.T, count int) {
	t.Helper()
	eventually(t, "the wait", func() bool {
		waits := slices.DeleteFunc(d.called(), func(call string) bool { return call != callLine("hook_wait", "claude", "wait") })
		return len(waits) == count
	})
}

func TestWaitGivesTheText(t *testing.T) {
	d := newFakeDaemon(t, "one", "two")
	want := frame(wire.HookText{Claim: "claim-1", Text: "one"}) + frame(wire.HookText{Claim: "claim-2", Text: "two"})
	expectEnd(t, "two texts", waiting(t, d.socket, nil), result{2, "", want})
	claim := callLine("hook_claim", "claude", "wait")
	if called := d.called(); !slices.Equal(called, []string{
		callLine("hook_wait", "claude", "wait"), claim, claim, confirmLine, `b hook_confirm {"claim":"claim-2"}`,
	}) {
		t.Errorf("calls: %q", called)
	}
}

func TestWaitLimit(t *testing.T) {
	long := strings.Repeat("a", maxText+1)
	d := newFakeDaemon(t, long, long, long)
	got := <-waiting(t, d.socket, nil)
	calls := len(d.called()) // a wait, a claim and two confirmations
	if got.code != 2 || len(got.stderr) > maxWait || strings.Count(got.stderr, "too long") != 2 || calls != 4 {
		t.Errorf("%d, %d bytes, %d calls", got.code, len(got.stderr), calls)
	}
}

func TestWaitAcrossARestart(t *testing.T) {
	d := newFakeDaemon(t)
	// Longer away than a waiter looks for a daemon at its start.
	ended := waiting(t, d.socket, func(h *Hook) { h.limit = 300 * time.Millisecond })
	d.waits(t, 1)
	d.stop()
	time.Sleep(600 * time.Millisecond)
	d.set(func() { d.texts = []string{"after"} })
	d.start(t)
	expectEnd(t, "after the restart", ended, result{2, "", frame(wire.HookText{Claim: "claim-1", Text: "after"})})
}

func TestWaitRefused(t *testing.T) {
	d := newFakeDaemon(t)
	d.set(func() { d.refusal = "stopping" })
	ended := waiting(t, d.socket, nil)
	d.waits(t, 2)
	d.stop()
	d.set(func() { d.texts = []string{"after"} })
	d.start(t)
	expectEnd(t, "the daemon stopped", ended, result{2, "", frame(wire.HookText{Claim: "claim-1", Text: "after"})})

	d.set(func() { d.refusal = "bad_params" })
	expectEnd(t, "a call the daemon doesn't take", waiting(t, d.socket, nil), result{})
}

func TestWaitEndsSilently(t *testing.T) {
	d := newFakeDaemon(t)
	ended := waiting(t, d.socket, func(h *Hook) { h.waitLimit = 50 * time.Millisecond })
	expectEnd(t, "its time is up", ended, result{})

	d.set(func() { d.replace = true })
	expectEnd(t, "replaced", waiting(t, d.socket, nil), result{})
	d.set(func() { d.replace, d.calls = false, nil })

	ended = waiting(t, d.socket, func(h *Hook) { h.limit = time.Minute })
	d.waits(t, 1)
	d.stop()
	d.set(func() { d.version = "2" })
	d.start(t)
	expectEnd(t, "the daemon has another version now", ended, result{})

	d.set(func() { d.version, d.texts = "1", []string{"text"} })
	_, closed := io.Pipe()
	_ = closed.Close()
	expectEnd(t, "a closed output", waiting(t, d.socket, func(h *Hook) { h.stderr = closed }), result{})
	if called := strings.Join(d.called(), "\n"); strings.Contains(called, "hook_confirm") {
		t.Errorf("confirmed what wasn't printed: %s", called)
	}

	d.stop()
	short := func(h *Hook) { h.limit = 20 * time.Millisecond }
	expectEnd(t, "no daemon", waiting(t, d.socket, short), result{})
	silent, err := net.Listen("unix", d.socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	start := time.Now()
	expectEnd(t, "a daemon that doesn't answer", waiting(t, d.socket, short), result{})
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestWaitEndsWithClaude(t *testing.T) {
	d := newFakeDaemon(t)
	claude := exec.Command(os.Args[0])
	claude.Env = append(os.Environ(), "HOOK_TEST_CLAUDE=1")
	stdin, err := claude.StdinPipe()
	if err == nil {
		err = claude.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	ended := waiting(t, d.socket, func(h *Hook) { h.processes = listed(claude.Process.Pid, started, "claude") })
	eventually(t, "the wait", func() bool { return len(d.called()) == 1 })
	select {
	case got := <-ended:
		t.Errorf("ended while Claude runs: %+v", got)
	case <-time.After(30 * time.Millisecond):
	}
	_ = stdin.Close()
	if err := claude.Wait(); err != nil {
		t.Fatal(err)
	}
	expectEnd(t, "Claude is gone", ended, result{})
}
