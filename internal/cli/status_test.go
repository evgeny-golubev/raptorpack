package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func status(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, failed strings.Builder
	code = Main(append([]string{"status"}, args...), strings.NewReader(""), &out, &failed)
	return code, out.String(), failed.String()
}

func TestStatusWithoutDaemon(t *testing.T) {
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"--json"}} {
		code, stdout, stderr := status(t, args...)
		if code != 1 || stdout != "" || stderr != "raptorpack status: the RaptorPack daemon isn't running\n" {
			t.Errorf("%v: %d, %q, %q", args, code, stdout, stderr)
		}
	}
	if _, err := os.Stat(p.State); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("status made a state folder: %v", err)
	}
	if code, _, _ := status(t, "more"); code != 2 {
		t.Errorf("an unknown argument: %d", code)
	}
}

func TestStatus(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "editor")
	s.SetProcess(pane, rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: "claude", Cwd: "/src"}})
	s.SetStatus(pane, rex.StatusRecord{State: "blocked", Kind: "permission"})
	s.SetTitle(pane, "Fix\x1b[2J it")
	s.SetScreen(pane, "screen text")
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- daemon.Run(ctx, p, "1.2.3", false) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})

	var got wire.Status
	for end := time.Now().Add(10 * time.Second); len(got.Agents) == 0 || got.Agents[0].Started == 0; time.Sleep(10 * time.Millisecond) {
		code, stdout, stderr := status(t, "--json")
		if code == 0 {
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatal(err)
			}
		}
		if time.Now().After(end) {
			t.Fatalf("not in time: %d, %s%s", code, stdout, stderr)
		}
	}
	if a := got.Agents[0]; got.Version != "1.2.3" || a.BlockID != pane || a.PID != os.Getpid() || a.Title != "Fix\x1b[2J it" {
		t.Errorf("got %+v", got)
	}

	code, stdout, stderr := status(t)
	if code != 0 || stderr != "" {
		t.Errorf("%d, %q", code, stderr)
	}
	for _, want := range []string{
		"Daemon  1.2.3\n", "Rex     0.0.0-fake connected\n", "Claude", "blocked", "work", "editor", pane + " shell *", "/src", "Fix it",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("%q is missing in:\n%s", want, stdout)
		}
	}
	if strings.ContainsAny(stdout, "\x1b") || strings.Contains(stdout, "screen text") {
		t.Errorf("output: %q", stdout)
	}
}

// Only this command has the agents' own files read, and no pane does.
func TestStatusAsksForOwnStates(t *testing.T) {
	testenv.Isolate(t)
	s := newTalkStub(t, func(int, string) (any, *wire.Error, bool) {
		return wire.Status{Agents: []wire.AgentPane{{Agent: "cursor", State: "idle"}}}, nil, false
	})
	if code, stdout, _ := status(t); code != 0 || !strings.Contains(stdout, "idle") {
		t.Errorf("%d, %s", code, stdout)
	}
	s.want(t, "status", `status {"own_states":true}`)
}
