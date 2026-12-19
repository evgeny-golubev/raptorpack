package cli

import (
	"flag"
	"io"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// runStrip prints one word, as runSidecar does.
func runStrip(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("strip", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(stderr, "Usage: raptorpack strip toggle [<plugin>] [--session id] [--block id]\n       raptorpack strip auto-show [on|off]\n")
	}
	here := tabFlags(flags)
	action := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	plugin := "pond"
	if action == "toggle" && len(args) > 0 && config.PluginName.MatchString(args[0]) {
		plugin, args = args[0], args[1:]
	}
	var auto wire.SidecarAutoShow
	if action == "auto-show" && len(args) > 0 && (args[0] == "on" || args[0] == "off") {
		on := args[0] == "on"
		auto.On, args = &on, args[1:]
	}
	if code, done := parseFlags(flags, args); done {
		return code
	}

	var word string
	var err error
	switch action {
	case "toggle":
		var session, block string
		if session, block, err = here(); err == nil {
			word, err = toggleStrip(wire.StripToggle{Plugin: plugin, Session: session, Block: block})
		}
	case "auto-show":
		word, err = autoShowPond(auto)
	default:
		flags.Usage()
		return 2
	}
	if err != nil {
		printf(stderr, "raptorpack strip: %s\n", ui.Clean(err.Error()))
		return 1
	}
	printf(stdout, "%s\n", word)
	return 0
}

func toggleStrip(tab wire.StripToggle) (string, error) {
	var now wire.SidecarShown
	if err := callOrStart(wire.MethodStripToggle, tab, &now); err != nil {
		return "", err
	}
	if now.Shown {
		return "shown", nil
	}
	return "hidden", nil
}

func autoShowPond(auto wire.SidecarAutoShow) (string, error) {
	var now wire.SidecarAutoShow
	if err := callOrStart(wire.MethodPondAutoShow, auto, &now); err != nil {
		return "", err
	}
	if now.On != nil && *now.On {
		return "on", nil
	}
	return "off", nil
}
