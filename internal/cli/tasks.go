package cli

import (
	"io"
	"os"
	"os/exec"
	"slices"
	"syscall"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/tasks"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// tasksBinary is the binary a detached login or refresh runs.
var tasksBinary = os.Executable

func runTasks(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	p, err := paths.New()
	if err != nil {
		printf(stderr, "raptorpack tasks: %s\n", ui.Clean(err.Error()))
		return 1
	}
	if login, ok := detachedLogin(args); ok {
		if err := startDetached(append([]string{"tasks"}, login...), nil); err != nil {
			printf(stderr, "raptorpack tasks: start the sign-in: %s\n", ui.Clean(err.Error()))
			return 1
		}
		args = append(login[:len(login)-1:len(login)-1], "list", "--cached")
	}
	if reminders, force, ok := cachedList(args); ok {
		if err := tasks.Cached(reminders, force, stdout, p.PluginData, detachedRefresh(reminders)); err != nil {
			printf(stderr, "raptorpack tasks: %s\n", ui.Clean(err.Error()))
			return 1
		}
		return 0
	}
	code := tasks.Run(args, stdout, stderr, p.PluginData)
	if reminders, ok := changeCall(args); ok && code == 0 {
		if err := tasks.Refresh(reminders, p.PluginData, detachedRefresh(reminders)); err != nil {
			printf(stderr, "raptorpack tasks: start the refresh: %s\n", ui.Clean(err.Error()))
		}
	}
	return code
}

// detachedRefresh starts the `tasks list` that refreshes the saved view.
func detachedRefresh(reminders bool) func(lock *os.File) error {
	list := []string{"tasks", "list"}
	if reminders {
		list = []string{"tasks", "--reminders", "list"}
	}
	return func(lock *os.File) error { return startDetached(list, lock) }
}

// changeCall is true for `[--reminders] add|done ...`, which prints the saved
// view with its change and leaves the full list to a refresh.
func changeCall(args []string) (reminders, ok bool) {
	reminders = len(args) > 0 && args[0] == "--reminders"
	if reminders {
		args = args[1:]
	}
	return reminders, len(args) > 0 && (args[0] == "add" || args[0] == "done")
}

// cachedList reads `[--reminders] list --cached [--refresh]`, which the
// sidecar runs, as a block plugin waits on every command it runs and handles
// no keys meanwhile.
func cachedList(args []string) (reminders, force, ok bool) {
	reminders = len(args) > 0 && args[0] == "--reminders"
	if reminders {
		args = args[1:]
	}
	switch {
	case slices.Equal(args, []string{"list", "--cached"}):
		return reminders, false, true
	case slices.Equal(args, []string{"list", "--cached", "--refresh"}):
		return reminders, true, true
	}
	return false, false, false
}

// detachedLogin gives the login args of `[--reminders] login --detach`. The
// sidecar runs it: a block plugin can neither run a detached command nor wait
// minutes for the browser without freezing.
func detachedLogin(args []string) ([]string, bool) {
	login := slices.Clone(args)
	if len(login) > 0 && login[0] == "--reminders" {
		login = login[1:]
	}
	if !slices.Equal(login, []string{"login", "--detach"}) {
		return nil, false
	}
	return args[:len(args)-1], true
}

// startDetached runs `raptorpack args...` in its own session, which outlives
// this command. A refresh gets the lock it holds till it ends, as its fd 3.
func startDetached(args []string, lock *os.File) error {
	bin, err := tasksBinary()
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if lock != nil {
		cmd.ExtraFiles = []*os.File{lock}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
