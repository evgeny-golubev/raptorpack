package cli

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var pager = []string{"/usr/bin/less", "-R"}

// diffTimeout is above the daemon's 15 s for reading a diff, so its answer
// comes in time.
const diffTimeout = 20 * time.Second

func runDiff(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("diff", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(stderr, "Usage: raptorpack diff --sidecar BLOCK --scope ID PATH\n       raptorpack diff --view FILE\n")
	}
	sidecar := flags.String("sidecar", "", "")
	scope := flags.String("scope", "", "")
	view := flags.String("view", "", "")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if *view != "" && *sidecar == "" && *scope == "" && flags.NArg() == 0 {
		return viewDiff(*view, stdout, stderr)
	}
	if *view != "" || *sidecar == "" || *scope == "" || flags.NArg() != 1 || flags.Arg(0) == "" {
		flags.Usage()
		return 2
	}
	err := callDaemonWithin(diffTimeout, "diff", wire.MethodSidecarDiff, wire.SidecarDiff{Sidecar: *sidecar, Scope: *scope, Path: flags.Arg(0)})
	if err != nil {
		printf(stderr, "raptorpack diff: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}

func viewDiff(file string, stdout, stderr io.Writer) int {
	p, err := paths.New()
	if err != nil {
		printf(stderr, "raptorpack diff: %s\n", ui.Clean(err.Error()))
		return 1
	}
	// It removes the file, so only one of the daemon's patch files.
	folder := filepath.Join(p.State, "diff")
	if filepath.Dir(filepath.Clean(file)) != folder || filepath.Ext(file) != ".patch" {
		printf(stderr, "raptorpack diff: --view takes a .patch file in %s\n", ui.Clean(folder))
		return 2
	}
	text, err := os.ReadFile(file)
	if err == nil {
		err = os.Remove(file)
	}
	if err != nil {
		printf(stderr, "raptorpack diff: %s\n", ui.Clean(err.Error()))
		return 1
	}
	if len(text) == 0 {
		text = []byte("No differences.\n")
	}
	cmd := exec.Command(pager[0], pager[1:]...)
	cmd.Stdin = bytes.NewReader(text)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		printf(stderr, "raptorpack diff: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}
