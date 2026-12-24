package cli

import (
	"context"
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

// runDaemonOf runs a daemon of that version in this process.
func runDaemonOf(t *testing.T, p paths.Paths, v string) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- daemon.Run(ctx, p, v, false) }()
	t.Cleanup(cancel)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if c, err := wire.Dial(t.Context(), p.Socket(), wire.Hello{Version: v}); err == nil {
			c.Close()
			return ended
		}
		if time.Now().After(end) {
			t.Fatalf("daemon %s isn't there in time", v)
		}
	}
}

func TestReplaceDaemon(t *testing.T) {
	testenv.Isolate(t)
	t.Setenv("REX_SERVER", "unix://"+rextest.New(t).Socket)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	var started []string
	old := runDaemonProgram
	t.Cleanup(func() { runDaemonProgram = old })
	runDaemonProgram = func(_ context.Context, _, socket string) error {
		started = append(started, socket)
		return nil
	}
	if replaced, err := replaceDaemon(t.Context(), p); replaced || err != nil || len(started) > 0 {
		t.Errorf("without a daemon: %v, %v, %q", replaced, err, started)
	}

	ended := runDaemonOf(t, p, version)
	if replaced, err := replaceDaemon(t.Context(), p); replaced || err != nil || len(started) > 0 {
		t.Errorf("of this version: %v, %v, %q", replaced, err, started)
	}
	select {
	case err := <-ended:
		t.Fatalf("this version's daemon ended: %v", err)
	default:
	}
	if _, err := daemon.Stop(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil {
		t.Errorf("this version's daemon: %v", err)
	}

	ended = runDaemonOf(t, p, "another")
	if replaced, err := replaceDaemon(t.Context(), p); !replaced || err != nil || len(started) != 1 || started[0] != p.Socket() {
		t.Errorf("of another version: %v, %v, %q", replaced, err, started)
	}
	if err := <-ended; err != nil {
		t.Errorf("the other daemon: %v", err)
	}
}

// The new binary's `update --refresh`, and its `setup`, start its daemon before Rex
// loads the plugin.
func TestUpdateRefresh(t *testing.T) {
	testenv.Home(t)
	server := rextest.New(t)
	server.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 1})
	t.Setenv("REX_SERVER", "unix://"+server.Socket)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if code, out, errs := runMain("setup", "--yes", "--only", "rex-plugin"); code != 0 {
		t.Fatalf("setup: %d\n%s%s", code, out, errs)
	}
	reloads := func() int { return len(server.Calls("server.config_reload")) }
	var before, started int
	old := runDaemonProgram
	t.Cleanup(func() { runDaemonProgram = old })
	runDaemonProgram = func(context.Context, string, string) error {
		if started++; reloads() != before {
			t.Error("Rex loaded the plugin before the new daemon")
		}
		return nil
	}
	for _, args := range [][]string{{"update", "--refresh", "--yes"}, {"setup", "--yes", "--only", "rex-plugin"}} {
		before, started = reloads(), 0
		ended := runDaemonOf(t, p, "another")
		code, out, errs := runMain(args...)
		if code != 0 || !strings.Contains(out, "Replaced the daemon, and Hub agents keep running.") {
			t.Errorf("%q: %d\n%s%s", args, code, out, errs)
		}
		if started != 1 || reloads() != before+1 {
			t.Errorf("%q: %d daemons started, %d reloads", args, started, reloads()-before)
		}
		if err := <-ended; err != nil {
			t.Errorf("%q: the other daemon: %v", args, err)
		}
	}
}
