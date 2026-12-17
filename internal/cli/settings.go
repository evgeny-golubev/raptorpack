package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"

	"github.com/evgeny-golubev/raptorpack/internal/pane"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func runSettings(args []string, _ io.Reader, _, stderr io.Writer) int {
	return openFloat("settings", wire.MethodSettingsOpen, args, stderr)
}

func runInstallLeaf(args []string, _ io.Reader, _, stderr io.Writer) int {
	return openFloat("install-leaf", wire.MethodLeafInstall, args, stderr)
}

// openFloat has the daemon open a float of ours, so it needs no terminal.
func openFloat(command, method string, args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack %s [--session id] [--block id]\n", command) }
	var over wire.FloatOver
	flags.StringVar(&over.Session, "session", "", "")
	flags.StringVar(&over.Block, "block", "", "")
	if code, done := parseFlags(flags, args); done {
		return code
	}
	// A flag replaces both variables, or --session would lose to this pane.
	if over == (wire.FloatOver{}) {
		over = wire.FloatOver{Session: os.Getenv("REX_SESSION"), Block: os.Getenv("REX_BLOCK")}
	}
	err := errors.New("$REX_BLOCK isn't set, run this in a Rex pane or pass --block")
	if over != (wire.FloatOver{}) {
		err = callSidecar(method, over, nil)
	}
	if err != nil {
		printf(stderr, "raptorpack %s: %s\n", command, plain(err.Error()))
		return 1
	}
	return 0
}

func drawSettings(ctx context.Context, o pane.Options) error {
	store, err := newPluginStore()
	if err != nil {
		return err
	}
	return pane.Settings(ctx, o, store.Settings(), store.forSettings)
}

// forSettings has what `plugin list` shows.
func (s pluginStore) forSettings() ([]pane.Plugin, error) {
	var text bytes.Buffer
	if err := s.list(true, &text); err != nil {
		return nil, err
	}
	var list struct{ Plugins []pane.Plugin }
	err := json.Unmarshal(text.Bytes(), &list)
	return list.Plugins, err
}
