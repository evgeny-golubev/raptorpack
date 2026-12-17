package cli

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/evgeny-golubev/raptorpack/internal/pane"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func runPane(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	draw := map[string]func(context.Context, pane.Options) error{"session": pane.Session, "settings": drawSettings}
	if len(args) != 1 || draw[args[0]] == nil {
		printf(stderr, "Usage: raptorpack pane session|settings\n")
		return 2
	}
	if err := drawPane(draw[args[0]], stdin, stdout); err != nil {
		printf(stderr, "raptorpack pane: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}

func drawPane(draw func(context.Context, pane.Options) error, stdin io.Reader, stdout io.Writer) error {
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return errors.New("$REX_BLOCK isn't set, run this in a Rex pane")
	}
	in, _ := stdin.(*os.File)
	out, _ := stdout.(*os.File)
	if in == nil || out == nil || !isTerminal(in) || !isTerminal(out) {
		return errors.New("this needs a terminal")
	}
	p, err := paths.New()
	if err != nil {
		return err
	}
	ctx := context.Background()
	if err := startDaemon(ctx, p.Socket()); err != nil {
		return err
	}
	return draw(ctx, pane.Options{Socket: p.Socket(), Version: version, Block: block, Input: in, Output: out})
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
