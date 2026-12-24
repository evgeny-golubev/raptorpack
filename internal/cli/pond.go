package cli

import (
	"flag"
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func runPond(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("pond", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack pond toggle [--session id] [--block id]\n") }
	here := tabFlags(flags)
	toggle := len(args) > 0 && args[0] == "toggle"
	if toggle {
		args = args[1:]
	}
	if code, done := parseFlags(flags, args); done {
		return code
	}
	if !toggle {
		flags.Usage()
		return 2
	}
	session, block, err := here()
	if err != nil {
		printf(stderr, "raptorpack pond: %s\n", err)
		flags.Usage()
		return 2
	}

	var now wire.SidecarShown
	if err := callOrStart(wire.MethodPondToggle, wire.SidecarToggle{Session: session, Block: block}, &now); err != nil {
		return exitCode("pond", err, stderr)
	}
	word := "hidden"
	if now.Shown {
		word = "shown"
	}
	printf(stdout, "%s\n", word)
	return 0
}
