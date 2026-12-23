package cli

import (
	"flag"
	"io"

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
	err := callDaemon("select", wire.MethodSidecarSelect, wire.SidecarSelect{Sidecar: *sidecar, Agent: *agent})
	if err != nil {
		printf(stderr, "raptorpack select: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}
