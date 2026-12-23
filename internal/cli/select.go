package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func runSelect(args []string, _ io.Reader, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("select", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack select --sidecar BLOCK --agent BLOCK\n") }
	sidecar := flags.String("sidecar", "", "")
	agent := flags.String("agent", "", "")
	if code, done := parseFlags(flags, args); done {
		return code
	}
	if *sidecar == "" || *agent == "" {
		flags.Usage()
		return 2
	}
	err := selectAgent(wire.SidecarSelect{Sidecar: *sidecar, Agent: *agent})
	if errors.Is(err, wire.ErrNotRunning) {
		err = wire.ErrNotRunning // without the socket's path
	}
	if err != nil {
		printf(stderr, "raptorpack select: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}

func selectAgent(params wire.SidecarSelect) error {
	p, err := paths.New()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Version: version, Role: "select"})
	if _, ok := errors.AsType[*wire.VersionError](err); ok {
		return fmt.Errorf("%w. Run raptorpack daemon --replace", err)
	}
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Call(ctx, wire.MethodSidecarSelect, params, nil)
}
