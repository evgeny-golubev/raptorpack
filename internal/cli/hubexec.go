package cli

import (
	"errors"
	"io"
	"os"

	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// runHubExec works without the daemon, so that a run survives its restart.
func runHubExec(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	in, _ := stdin.(*os.File)
	out, _ := stdout.(*os.File)
	errOut, _ := stderr.(*os.File)
	run, err := hub.ParseExec(args)
	if err == nil && (in == nil || out == nil || errOut == nil) {
		err = errors.New("this needs a terminal")
	}
	if err != nil {
		printf(stderr, "raptorpack hub-exec: %s\n", ui.Clean(err.Error()))
		printf(stderr, "Usage: raptorpack hub-exec <state folder> <run ID> oneshot|interactive|partner"+
			" <work folder> <seconds> <label> [--claude-stream] -- <agent> [arguments]\n")
		return 2
	}
	return run.Run(in, out, errOut)
}
