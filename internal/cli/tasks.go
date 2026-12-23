package cli

import (
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/tasks"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

func runTasks(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	p, err := paths.New()
	if err != nil {
		printf(stderr, "raptorpack tasks: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return tasks.Run(args, stdout, stderr, p.PluginData)
}
