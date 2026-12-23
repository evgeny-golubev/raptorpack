package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func runDaemon(args []string, _ io.Reader, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("daemon", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(stderr, "Usage: raptorpack daemon [--replace]\n       raptorpack daemon --ensure\n       raptorpack daemon stop\n")
	}
	replace := flags.Bool("replace", false, "")
	ensure := flags.Bool("ensure", false, "")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	stop := flags.NArg() == 1 && flags.Arg(0) == "stop" && !*replace && !*ensure
	if flags.NArg() > 0 && !stop || *ensure && *replace {
		flags.Usage()
		return 2
	}

	p, err := paths.New()
	if err == nil && *ensure {
		err = ensureDaemon(p.Socket())
	} else if err == nil && stop {
		_, err = daemon.Stop(context.Background(), p)
	} else if err == nil {
		// Not in daemon.Run, or its tests would find the real programs.
		err = os.Setenv("PATH", daemon.Path(os.Getenv("PATH"), p.Home))
		if err == nil {
			err = daemon.Run(context.Background(), p, version, *replace)
		}
	}
	if err != nil {
		printf(stderr, "raptorpack daemon: %v\n", err)
		return 1
	}
	return 0
}

const (
	ensureAnswer = 300 * time.Millisecond // for a running daemon to answer status
	ensureLimit  = 6 * time.Second        // for a new one to start
)

// ensureDaemon starts the daemon unless one runs, and fails when that one doesn't
// answer quickly or is of another version.
func ensureDaemon(socket string) error {
	ctx, cancel := context.WithTimeout(context.Background(), ensureAnswer)
	c, err := wire.Dial(ctx, socket, wire.Hello{Version: version, Role: "ensure"})
	if err == nil {
		err = c.Call(ctx, wire.MethodStatus, nil, nil)
		c.Close()
	}
	cancel()
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*wire.VersionError](err); ok {
		return fmt.Errorf("%w. Run raptorpack daemon --replace", err)
	}
	if errors.Is(err, wire.ErrSandboxed) {
		return err
	}
	if !errors.Is(err, wire.ErrNotRunning) {
		return fmt.Errorf("the daemon doesn't answer: %w. Run raptorpack daemon --replace", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), ensureLimit)
	defer cancel()
	return startDaemon(ctx, socket)
}

var runDaemonProgram = wire.Start // replaced in tests, where the binary is the test

// startDaemon starts the daemon when none runs. Whatever else is wrong with it
// shows at the next connection.
func startDaemon(ctx context.Context, socket string) error {
	c, err := wire.Dial(ctx, socket, wire.Hello{Role: "start"})
	if err == nil {
		c.Close()
	}
	if !errors.Is(err, wire.ErrNotRunning) {
		return nil
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	return runDaemonProgram(ctx, binary, socket)
}
