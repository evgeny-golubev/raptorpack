package cli

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func sidecar(args ...string) (code int, stdout, stderr string) {
	var out, failed strings.Builder
	code = Main(append([]string{"sidecar"}, args...), strings.NewReader(""), &out, &failed)
	return code, out.String(), failed.String()
}

// sidecarStub makes the command start start instead of the binary, and counts.
func sidecarStub(t *testing.T, start func()) *int {
	t.Helper()
	count := 0
	old := sidecarStart
	t.Cleanup(func() { sidecarStart = old })
	sidecarStart = func(ctx context.Context, socket string) error {
		count++
		start()
		for ctx.Err() == nil {
			if _, err := os.Stat(socket); err == nil {
				return nil
			}
			time.Sleep(5 * time.Millisecond)
		}
		return ctx.Err()
	}
	return &count
}

func TestSidecarArguments(t *testing.T) {
	testenv.Isolate(t)
	starts := sidecarStub(t, func() { t.Error("started") })
	const usage = "Usage: raptorpack sidecar toggle"
	for _, c := range []struct {
		args   string
		code   int
		stderr string
	}{
		{"", 2, usage},
		{"--help", 0, usage},
		{"nope", 2, usage},
		{"toggle on", 2, usage},
		{"toggle --nope", 2, usage},
		{"auto-show maybe", 2, usage},
		{"auto-show on off", 2, usage},
		{"toggle", 1, "$REX_BLOCK isn't set"},
	} {
		code, stdout, stderr := sidecar(strings.Fields(c.args)...)
		if code != c.code || stdout != "" {
			t.Errorf("%q: %d, %q", c.args, code, stdout)
		}
		check(t, c.args, stderr, c.stderr)
	}
	if *starts != 0 {
		t.Errorf("%d starts", *starts)
	}
}

func TestSidecar(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	session := s.AddSession("work")
	_, one := s.AddTab(session, "one")
	_, two := s.AddTab(session, "two")
	s.SetProcess(two, rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: "zsh", Cwd: "/src"}})
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	// Otherwise the daemon opens the sidecar before the toggle comes.
	if err := os.MkdirAll(p.Config, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Settings(), []byte("[sidecar]\nauto_show = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	running := false
	t.Cleanup(func() {
		cancel()
		if running {
			if err := <-ended; err != nil {
				t.Error(err)
			}
		}
	})
	starts := sidecarStub(t, func() {
		running = true
		go func() { ended <- daemon.Run(ctx, p, version, false) }()
		time.AfterFunc(300*time.Millisecond, func() {
			s.SetProcess(one, rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: "claude", Cwd: "/src"}})
		})
	})
	expect := func(want string, args ...string) {
		t.Helper()
		code, stdout, stderr := sidecar(args...)
		if code != 0 || stdout != want+"\n" || stderr != "" {
			t.Fatalf("%v: %d, %q, %q, want %s", args, code, stdout, stderr, want)
		}
	}

	expect("shown", "toggle", "--session", session, "--block", one)
	expect("hidden", "toggle", "--block", one)
	if *starts != 1 {
		t.Errorf("%d starts", *starts)
	}

	t.Setenv("REX_SESSION", session)
	t.Setenv("REX_BLOCK", one)
	expect("shown", "toggle")
	before := time.Now()
	code, stdout, stderr := sidecar("toggle", "--block", two)
	if code != 1 || stdout != "" || stderr != "raptorpack sidecar: no agent runs in a split of this tab\n" {
		t.Errorf("a tab without an agent: %d, %q, %q", code, stdout, stderr)
	}
	if took := time.Since(before); took >= sidecarReady {
		t.Errorf("a daemon that ran already was asked for %s", took)
	}
	t.Setenv("REX_BLOCK", two)
	s.Focus(one)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		// The daemon has to see the focus first.
		if code, stdout, _ = sidecar("toggle", "--session", session); code == 0 || time.Now().After(end) {
			break
		}
	}
	if stdout != "hidden\n" {
		t.Errorf("--session with another pane's $REX_BLOCK: %d, %q", code, stdout)
	}

	expect("off", "auto-show")
	expect("on", "auto-show", "on", "--session", session, "--block", one)
	expect("on", "auto-show")
	expect("off", "auto-show", "off")
	if *starts != 1 {
		t.Errorf("%d starts", *starts)
	}
}

func TestToggleAfterAutoShow(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "one")
	s.SetProcess(pane, rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: "claude", Cwd: "/src"}})
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	running := false
	sidecarStub(t, func() {
		running = true
		go func() { ended <- daemon.Run(ctx, p, version, false) }()
		for end := time.Now().Add(10 * time.Second); len(s.Calls("session.disown_block")) == 0; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Error("no sidecar by itself")
				return
			}
		}
	})
	t.Cleanup(func() {
		cancel()
		if running {
			if err := <-ended; err != nil {
				t.Error(err)
			}
		}
	})
	for _, want := range []string{"shown\n", "hidden\n"} {
		if code, stdout, stderr := sidecar("toggle", "--block", pane); code != 0 || stdout != want {
			t.Errorf("%d, %q, %q, want %q", code, stdout, stderr, want)
		}
	}
}
