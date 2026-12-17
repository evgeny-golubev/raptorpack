package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/view"
)

// runView and runDiff have no flags, so that a path may start with a dash.
func runView(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	line := 0
	if len(args) == 2 {
		line, _ = strconv.Atoi(args[1])
	}
	if len(args) == 0 || len(args) > 2 || args[0] == "" || len(args) == 2 && line < 1 {
		printf(stderr, "Usage: raptorpack view <file> [line]\n")
		return 2
	}
	return show("view", stdin, stdout, stderr, func(s view.Screen) error {
		return view.File(context.Background(), s, args[0], line)
	})
}

func runDiff(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	diff, err := view.ParseDiff(args)
	if err != nil {
		printf(stderr, "raptorpack diff: %s\n", plain(err.Error()))
		printf(stderr, "Usage: raptorpack diff staged|unstaged|head|untracked <path>\n"+
			"       raptorpack diff base <path> <commit>\n       raptorpack diff patch <file>\n")
		return 2
	}
	return show("diff", stdin, stdout, stderr, func(s view.Screen) error {
		return diff.Show(context.Background(), s)
	})
}

func show(name string, stdin io.Reader, stdout, stderr io.Writer, run func(view.Screen) error) int {
	err := errors.New("this needs a terminal")
	if out, ok := stdout.(*os.File); ok && isTerminal(stdin) && isTerminal(out) {
		err = addPath()
		if err == nil {
			err = run(view.Screen{In: stdin, Out: stdout, Err: stderr})
		}
	}
	if err != nil {
		printf(stderr, "raptorpack %s: %s\n", name, plain(err.Error()))
		return 1
	}
	return 0
}

// addPath finds the viewers, since Rex starts a float with a short PATH.
func addPath() error {
	p, err := paths.New()
	if err != nil {
		return err
	}
	return os.Setenv("PATH", daemon.Path(os.Getenv("PATH"), p.Home))
}
