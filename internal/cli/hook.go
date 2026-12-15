package cli

import (
	"context"
	"io"
	"os/signal"
	"syscall"

	"github.com/evgeny-golubev/raptorpack/internal/hook"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

// runHook says nothing about wrong arguments either, since an agent would take
// that as the hook's answer.
func runHook(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// Otherwise an agent that closed the pipe ends the hook with a signal.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	defer stop()
	p, err := paths.New()
	if err != nil {
		return 0
	}
	return hook.New(version, p.Socket(), stdin, stdout, stderr).Run(ctx, args)
}
