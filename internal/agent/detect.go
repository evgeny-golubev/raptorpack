package agent

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

const psTimeout = 5 * time.Second

// Detect finds the agent in a pane's foreground program or the programs it runs
// under, and the agent's folder. started is Started, except in tests. When it
// fails, the identity still has its kind and PID.
func Detect(ctx context.Context, p rex.Process, started func(context.Context, int) (int64, error)) (Identity, string, error) {
	procs := p.Ancestors
	var cwd string
	if p.Foreground != nil {
		procs = append([]rex.Proc{*p.Foreground}, procs...)
		cwd = p.Foreground.Cwd
	}
	for _, proc := range procs {
		kind := kindOf(proc)
		if kind == "" {
			continue
		}
		if proc.Cwd != "" {
			cwd = proc.Cwd
		}
		id := Identity{Kind: kind, PID: proc.PID}
		var err error
		id.Started, err = started(ctx, proc.PID)
		return id, cwd, err
	}
	return Identity{}, "", nil
}

// IsHub tells whether a pane's label is a Hub run's.
func IsHub(label string) bool {
	return strings.HasPrefix(label, "Hub: ")
}

// DetectHub is Detect for a Hub pane, where the agent can also be a child of the
// wrapper script in the foreground. children is Children, except in tests.
func DetectHub(
	ctx context.Context, p rex.Process,
	children func(context.Context, int) ([]rex.Proc, error),
	started func(context.Context, int) (int64, error),
) (Identity, string, error) {
	id, cwd, err := Detect(ctx, p, started)
	if id.Kind != "" || p.Foreground == nil || p.Foreground.PID == 0 {
		return id, cwd, err
	}
	procs, err := children(ctx, p.Foreground.PID)
	if err != nil {
		return Identity{}, "", err
	}
	return Detect(ctx, rex.Process{Foreground: &rex.Proc{Cwd: p.Foreground.Cwd}, Ancestors: procs}, started)
}

func kindOf(p rex.Proc) Kind {
	switch strings.ToLower(p.Argv0[strings.LastIndex(p.Argv0, "/")+1:]) {
	case "claude":
		return Claude
	case "codex":
		return Codex
	case "agy":
		return Agy
	case "pi":
		return Pi
	case "opencode", ".opencode":
		return OpenCode
	case "cursor-agent", "agent":
		return Cursor
	}
	return ""
}

// Started is when a process started, in seconds since 1970.
func Started(ctx context.Context, pid int) (int64, error) {
	out, err := ps(ctx, "-o", "lstart=", "-p", strconv.Itoa(pid))
	if err != nil {
		return 0, fmt.Errorf("start time of process %d: %w", pid, err)
	}
	return parseStarted(out)
}

// Children are a process's direct children, with only their PID and Argv0.
func Children(ctx context.Context, pid int) ([]rex.Proc, error) {
	out, err := ps(ctx, "-axww", "-o", "pid=,ppid=,args=")
	if err != nil {
		return nil, fmt.Errorf("children of process %d: %w", pid, err)
	}
	return parseChildren(out, pid), nil
}

func ps(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, psTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ps", args...)
	// ps prints dates in the user's language and time zone, and a start time
	// must stay the same when either changes.
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC"}
	out, err := cmd.Output()
	return string(out), err
}

func parseStarted(out string) (int64, error) {
	t, err := time.Parse(time.ANSIC, strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("start time from ps: %w", err)
	}
	return t.Unix(), nil
}

func parseChildren(out string, parent int) []rex.Proc {
	var procs []rex.Proc
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != strconv.Itoa(parent) {
			continue
		}
		if pid, err := strconv.Atoi(fields[0]); err == nil {
			procs = append(procs, rex.Proc{PID: pid, Argv0: fields[2]})
		}
	}
	return procs
}
