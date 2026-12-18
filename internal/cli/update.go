package cli

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/setup"
	buildversion "github.com/evgeny-golubev/raptorpack/internal/version"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func runUpdate(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("update", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack update [--check] [--yes]\n") }
	var o setup.UpdateOptions
	flags.BoolVar(&o.Check, "check", false, "")
	flags.BoolVar(&o.Yes, "yes", false, "")
	refresh := flags.Bool(setup.RefreshFlag, false, "") // what the new binary is started with
	if code, done := parseInstall(flags, args, stdin, stderr, &o.Yes, &o.Check); done {
		return code
	}
	env, err := setupEnv()
	if err != nil {
		return exitCode("update", err, stderr)
	}
	ctx := context.Background()
	if *refresh {
		replace := func() (bool, error) {
			c, err := wire.Dial(ctx, env.Paths.Socket(), wire.Hello{Role: "stop"})
			if errors.Is(err, wire.ErrNotRunning) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			c.Close()
			if err := daemon.Stop(ctx, env.Paths); err != nil {
				return true, err
			}
			return true, startDaemon(ctx, env.Paths.Socket())
		}
		err = setup.Refresh(env, setup.RefreshOptions{Yes: o.Yes, ReplaceDaemon: replace}, stdin, stdout)
	} else {
		o.Binary, o.Version = env.Binary, buildversion.Version
		err = setup.Update(ctx, o, stdin, stdout, stderr)
	}
	return exitCode("update", err, stderr)
}
