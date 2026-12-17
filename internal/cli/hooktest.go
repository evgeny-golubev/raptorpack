package cli

import (
	"context"
	"errors"
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// runHookTest has no flags: the flag package would print a text that starts
// with a dash in its error.
func runHookTest(args []string, _ io.Reader, _, stderr io.Writer) int {
	if len(args) != 2 {
		printf(stderr, "Usage: raptorpack hook-test <pane> 'text'\n")
		return 2
	}
	err := sendHookTest(wire.HookTest{Block: args[0], Text: args[1]})
	if errors.Is(err, wire.ErrNotRunning) {
		err = wire.ErrNotRunning // without the socket's path
	}
	if err != nil {
		printf(stderr, "raptorpack hook-test: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}

func sendHookTest(test wire.HookTest) error {
	p, err := paths.New()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Version: version, Role: "hook-test"})
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Call(ctx, wire.MethodHookTest, test, nil)
}
