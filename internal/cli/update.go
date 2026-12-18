package cli

import (
	"context"
	"flag"
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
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
	if *refresh && o.Check {
		flags.Usage()
		return 2
	}
	env, err := setupEnv()
	if err != nil {
		return exitCode("update", err, stderr)
	}
	ctx := context.Background()
	if *refresh {
		replace := func() (bool, error) { return replaceDaemon(ctx, env.Paths) }
		err = setup.Refresh(env, setup.RefreshOptions{Yes: o.Yes, ReplaceDaemon: replace}, stdin, stdout)
	} else {
		o.Version = buildversion.Version
		err = setup.Update(ctx, env, o, stdin, stdout, stderr)
	}
	return exitCode("update", err, stderr)
}

// replaceDaemon stops a daemon of another version and starts this binary's.
// Only the dial's success counts, since a daemon that is starting doesn't
// listen yet: Stop knows it by the lock.
func replaceDaemon(ctx context.Context, p paths.Paths) (replaced bool, err error) {
	if c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Version: version, Role: "update"}); err == nil {
		c.Close()
		return false, nil
	}
	ran, err := daemon.Stop(ctx, p)
	if err != nil || !ran {
		return ran, err
	}
	return true, startDaemon(ctx, p.Socket())
}
