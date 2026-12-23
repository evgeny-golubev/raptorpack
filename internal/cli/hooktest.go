package cli

import (
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// runHookTest has no flags: the flag package would print a text that starts
// with a dash in its error.
func runHookTest(args []string, _ io.Reader, _, stderr io.Writer) int {
	if len(args) != 2 {
		printf(stderr, "Usage: raptorpack hook-test <pane> 'text'\n")
		return 2
	}
	err := callDaemon("hook-test", wire.MethodHookTest, wire.HookTest{Block: args[0], Text: args[1]})
	if err != nil {
		printf(stderr, "raptorpack hook-test: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}
