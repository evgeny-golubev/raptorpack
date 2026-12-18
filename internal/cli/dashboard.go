package cli

import (
	"errors"
	"flag"
	"io"
	"os"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// runDashboard has the daemon open the Dashboard, or focus the open one.
func runDashboard(args []string, _ io.Reader, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack dashboard [--tab|--float] [--for block]\n") }
	tab, float := flags.Bool("tab", false, ""), flags.Bool("float", false, "")
	var open wire.DashboardOpen
	flags.StringVar(&open.For, "for", "", "")
	if code, done := parseFlags(flags, args); done {
		return code
	}
	switch {
	case *tab && *float:
		flags.Usage()
		return 2
	case *tab:
		open.Place = wire.DashboardTab
	case *float:
		open.Place = wire.DashboardFloat
	}
	var err error
	if open.For == "" {
		if open.Block = os.Getenv("REX_BLOCK"); open.Block == "" {
			err = errors.New("$REX_BLOCK isn't set, run this in a Rex pane or pass --for")
		}
	}
	if err == nil {
		err = callOrStart(wire.MethodDashboardOpen, open, nil)
	}
	return exitCode("dashboard", err, stderr)
}
