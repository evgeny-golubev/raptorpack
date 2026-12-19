package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	sidecarLimit = 20 * time.Second // less than the plugin's, which is less than Rex's 30
	sidecarReady = 4 * time.Second  // for a new daemon to find the tab's agent
	sidecarAgain = 100 * time.Millisecond
)

var sidecarStart = startDaemon // replaced in tests, where the binary is the test

// runSidecar prints one word, which raptorpack.lua reads.
func runSidecar(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("sidecar", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(stderr, "Usage: raptorpack sidecar toggle [--session id] [--block id]\n       raptorpack sidecar auto-show [on|off]\n")
	}
	here := tabFlags(flags)
	action := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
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
			word, err = toggleSidecar(wire.SidecarToggle{Session: session, Block: block})
		}
	case "auto-show":
		word, err = autoShowSidecar(auto)
	default:
		flags.Usage()
		return 2
	}
	if err != nil {
		printf(stderr, "raptorpack sidecar: %s\n", ui.Clean(err.Error()))
		return 1
	}
	printf(stdout, "%s\n", word)
	return 0
}

// tabFlags adds the flags that name a tab. Once they are parsed, here gives them,
// or else this pane's.
func tabFlags(flags *flag.FlagSet) (here func() (session, block string, err error)) {
	session, block := flags.String("session", "", ""), flags.String("block", "", "")
	return func() (string, string, error) {
		if *session != "" || *block != "" {
			return *session, *block, nil // without this pane's other one, or --session would lose to it
		}
		s, b := os.Getenv("REX_SESSION"), os.Getenv("REX_BLOCK")
		if s == "" && b == "" {
			return "", "", errors.New("$REX_BLOCK isn't set, run this in a Rex pane or pass --block")
		}
		return s, b, nil
	}
}

func toggleSidecar(tab wire.SidecarToggle) (string, error) {
	var now wire.SidecarShown
	if err := callOrStart(wire.MethodSidecarToggle, tab, &now); err != nil {
		return "", err
	}
	if now.Shown {
		return "shown", nil
	}
	return "hidden", nil
}

func autoShowSidecar(auto wire.SidecarAutoShow) (string, error) {
	var now wire.SidecarAutoShow
	if err := callOrStart(wire.MethodSidecarAutoShow, auto, &now); err != nil {
		return "", err
	}
	if now.On != nil && *now.On {
		return "on", nil
	}
	return "off", nil
}

func callOrStart(method string, params, result any) error {
	p, err := paths.New()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), sidecarLimit)
	defer cancel()
	hello := wire.Hello{Version: version, Role: "sidecar"}
	c, err := wire.Dial(ctx, p.Socket(), hello)
	started := errors.Is(err, wire.ErrNotRunning)
	if started {
		if err = sidecarStart(ctx, p.Socket()); err == nil {
			c, err = wire.Dial(ctx, p.Socket(), hello)
		}
	}
	if err != nil {
		return err
	}
	defer c.Close()
	switch tab := params.(type) {
	case wire.SidecarToggle:
		tab.Started = started
		params = tab
	case wire.StripToggle:
		tab.Started = started
		params = tab
	}

	for end := time.Now().Add(sidecarReady); ; time.Sleep(sidecarAgain) {
		err := c.Call(ctx, method, params, result)
		// Any other failure may come after the sidecar opened or closed, and a
		// second toggle would undo that.
		refusal, ok := errors.AsType[*wire.Error](err)
		if !started || !ok || refusal.Code != wire.CodeNoAgent || time.Now().After(end) {
			return err
		}
	}
}
