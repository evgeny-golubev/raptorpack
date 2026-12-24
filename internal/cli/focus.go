package cli

import (
	"flag"
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func runFocus(args []string, _ io.Reader, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("focus", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack focus --agent BLOCK [--dashboard BLOCK]\n") }
	agent := flags.String("agent", "", "")
	dashboard := flags.String("dashboard", "", "")
	if code, done := parseFlags(flags, args); done {
		return code
	}
	if *agent == "" {
		flags.Usage()
		return 2
	}
	err := callDaemon("focus", wire.MethodDashboardJump, wire.DashboardJump{Block: *agent, Dashboard: *dashboard})
	if err != nil {
		printf(stderr, "raptorpack focus: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}
