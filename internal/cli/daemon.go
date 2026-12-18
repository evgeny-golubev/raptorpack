package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

func runDaemon(args []string, _ io.Reader, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("daemon", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(stderr, "Usage: raptorpack daemon [--replace]\n       raptorpack daemon stop\n")
	}
	replace := flags.Bool("replace", false, "")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	stop := flags.NArg() == 1 && flags.Arg(0) == "stop" && !*replace
	if flags.NArg() > 0 && !stop {
		flags.Usage()
		return 2
	}

	p, err := paths.New()
	if err == nil && stop {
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
