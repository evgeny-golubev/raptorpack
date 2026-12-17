package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/view"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const viewCall = time.Second // to the daemon, while the file waits

// runView has only --install-leaf and runDiff no flags, so that a path may start
// with a dash.
func runView(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if slices.Equal(args, []string{"--install-leaf"}) {
		return show("view", stdin, stdout, stderr, func(s view.Screen) error {
			return view.InstallLeaf(context.Background(), s)
		})
	}
	line := 0
	if len(args) == 2 {
		line, _ = strconv.Atoi(args[1])
	}
	if len(args) == 0 || len(args) > 2 || args[0] == "" || len(args) == 2 && line < 1 {
		printf(stderr, "Usage: raptorpack view <file> [line]\n       raptorpack view --install-leaf\n")
		return 2
	}
	return show("view", stdin, stdout, stderr, func(s view.Screen) error {
		return view.File(context.Background(), s, args[0], line)
	})
}

func runDiff(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	diff, err := view.ParseDiff(args)
	if err != nil {
		printf(stderr, "raptorpack diff: %s\n", ui.Clean(err.Error()))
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
			err = run(view.Screen{In: stdin, Out: stdout, Err: stderr, Daemon: callDaemon})
		}
	}
	if err != nil {
		printf(stderr, "raptorpack %s: %s\n", name, ui.Clean(err.Error()))
		return 1
	}
	return 0
}

var morePath = daemon.Path // replaced in tests

// addPath finds the viewers, since Rex starts a float with a short PATH.
func addPath() error {
	p, err := paths.New()
	if err != nil {
		return err
	}
	return os.Setenv("PATH", morePath(os.Getenv("PATH"), p.Home))
}

// callDaemon never starts the daemon, since the viewers work without it.
func callDaemon(ctx context.Context, method string, params, result any) error {
	p, err := paths.New()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, viewCall)
	defer cancel()
	c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Version: version, Role: "view", Block: os.Getenv("REX_BLOCK")})
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Call(ctx, method, params, result)
}
