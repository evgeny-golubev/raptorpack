package setup

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

const loginPathLimit = 3 * time.Second

// loginPath asks the user's login shell for its PATH. It is false when that is unknown.
func loginPath(shell string, limit time.Duration) (string, bool) {
	if shell == "" {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	// Not "$PATH": printenv gives the same format in every shell.
	cmd := exec.CommandContext(ctx, shell, "-l", "-c", "/usr/bin/printenv PATH")
	cmd.WaitDelay = time.Second // a program from the user's profile may hold the output open
	out, err := cmd.Output()
	path := strings.TrimSuffix(string(out), "\n")
	if err != nil || !strings.HasPrefix(path, "/") || strings.Contains(path, "\n") {
		return "", false
	}
	return path, true
}
