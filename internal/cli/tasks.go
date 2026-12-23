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

// tasksBinary is the binary a detached login runs.
var tasksBinary = os.Executable

func runTasks(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	p, err := paths.New()
	if err != nil {
		printf(stderr, "raptorpack tasks: %s\n", ui.Clean(err.Error()))
		return 1
	}
	if login, ok := detachedLogin(args); ok {
		if err := startLogin(login); err != nil {
			printf(stderr, "raptorpack tasks: start the sign-in: %s\n", ui.Clean(err.Error()))
			return 1
		}
		args = append(login[:len(login)-1:len(login)-1], "list")
	}
	return tasks.Run(args, stdout, stderr, p.PluginData)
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

// startLogin runs `raptorpack tasks login` in its own session, which
// outlives this command; the next list shows the sign-in.
func startLogin(login []string) error {
	bin, err := tasksBinary()
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, append([]string{"tasks"}, login...)...)
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
