package cli

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var pager = []string{"/usr/bin/less", "-R"}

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
	err := callDaemon("diff", wire.MethodSidecarDiff, wire.SidecarDiff{Sidecar: *sidecar, Scope: *scope, Path: flags.Arg(0)})
	if err != nil {
		printf(stderr, "raptorpack diff: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}

func viewDiff(file string, stdout, stderr io.Writer) int {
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
