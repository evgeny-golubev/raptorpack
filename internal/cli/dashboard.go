package cli

import (
	"errors"
	"flag"
	"io"
	"os"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const dashboardUsage = "Usage: raptorpack dashboard [--float|--tab] [--for BLOCK] [--sidecar BLOCK]\n" +
	"       raptorpack dashboard close --block BLOCK\n"

// runDashboard has the daemon open the Dashboard, or focus the open one.
func runDashboard(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "close" {
		return runDashboardClose(args[1:], stdin, stdout, stderr)
	}
	flags := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, dashboardUsage) }
	tab, float := flags.Bool("tab", false, ""), flags.Bool("float", false, "")
	sidecar := flags.String("sidecar", "", "")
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
	if *sidecar != "" {
		// The sidecar's CHAT link waits for this, and its block can't draw meanwhile.
		open.Block = *sidecar
		return exitCode("dashboard", callDaemonWithin(sidecarTalkLimit, "sidecar", wire.MethodDashboardOpen, open), stderr)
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

// runDashboardClose is for the Dashboard's own Lua, since a block can't close itself.
func runDashboardClose(args []string, _ io.Reader, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("dashboard close", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, dashboardUsage) }
	block := flags.String("block", "", "")
	if code, done := parseFlags(flags, args); done {
		return code
	}
	if *block == "" {
		flags.Usage()
		return 2
	}
	err := callDaemonWithin(sidecarTalkLimit, "sidecar", wire.MethodDashboardClose, wire.DashboardClose{Block: *block})
	return exitCode("dashboard", err, stderr)
}
