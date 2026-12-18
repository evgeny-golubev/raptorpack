package cli

import (
	"context"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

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
	run := func(v string) <-chan error {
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

	if replaced, err := replaceDaemon(t.Context(), p); replaced || err != nil || len(started) > 0 {
		t.Errorf("without a daemon: %v, %v, %q", replaced, err, started)
	}

	ended := run(version)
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

	ended = run("another")
	if replaced, err := replaceDaemon(t.Context(), p); !replaced || err != nil || len(started) != 1 || started[0] != p.Socket() {
		t.Errorf("of another version: %v, %v, %q", replaced, err, started)
	}
	if err := <-ended; err != nil {
		t.Errorf("the other daemon: %v", err)
	}
}
