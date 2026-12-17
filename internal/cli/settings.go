package cli

import (
	"context"
	"flag"
	"io"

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
	here := tabFlags(flags)
	if code, done := parseFlags(flags, args); done {
		return code
	}
	session, block, err := here()
	if err == nil {
		err = callSidecar(method, wire.FloatOver{Session: session, Block: block}, nil)
	}
	return installCode(command, err, stderr)
}

func drawSettings(ctx context.Context, o pane.Options) error {
	store, err := newPluginStore()
	if err != nil {
		return err
	}
	return pane.Settings(ctx, o, store.Settings(), store.forSettings)
}

func (s pluginStore) forSettings() ([]pane.Plugin, error) {
	infos, err := s.infos()
	var list []pane.Plugin
	for _, i := range infos {
		list = append(list, pane.Plugin{Name: i.Name, Title: i.Title, Error: i.Error})
	}
	return list, err
}
