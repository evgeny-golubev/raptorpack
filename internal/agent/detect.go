package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

const psTimeout = 5 * time.Second

// Detect finds the agent in a pane's foreground program or the programs it runs
// under, and the agent's folder. Its start time is left unknown.
func Detect(p rex.Process) (Identity, string) {
	procs := p.Ancestors
	var cwd string
	if p.Foreground != nil {
		procs = append([]rex.Proc{*p.Foreground}, procs...)
		cwd = p.Foreground.Cwd
	}
	for _, proc := range procs {
		if kind := kindOf(proc); kind != "" {
			if proc.Cwd != "" {
				cwd = proc.Cwd
			}
			return Identity{Kind: kind, PID: proc.PID}, cwd
		}
	}
	return Identity{}, ""
}

// IsHub tells whether a pane's label is a Hub run's.
func IsHub(label string) bool {
	return strings.HasPrefix(label, "Hub: ")
}

// DetectHub is for a Hub pane without an agent of its own: it looks at the
// children of the wrapper script in the foreground.
func DetectHub(p rex.Process, running map[int]Process) (Identity, string) {
	if p.Foreground == nil || p.Foreground.PID == 0 {
		return Identity{}, ""
	}
	var children []rex.Proc
	for _, pid := range slices.Sorted(maps.Keys(running)) {
		if running[pid].Parent == p.Foreground.PID {
			children = append(children, rex.Proc{PID: pid, Argv0: running[pid].Argv0})
		}
	}
	id, cwd := Detect(rex.Process{Foreground: &rex.Proc{Cwd: p.Foreground.Cwd}, Ancestors: children})
	id.Started = running[id.PID].Started
	return id, cwd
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

// Process is a running process as ps shows it.
type Process struct {
	Parent  int
	Started int64 // seconds since 1970
	Argv0   string
}

// Processes are the running processes by PID. With a pid other than 0 it's only
// that one, which is much faster.
func Processes(ctx context.Context, pid int) (map[int]Process, error) {
	which := []string{"-ax"}
	if pid != 0 {
		which = []string{"-p", strconv.Itoa(pid)}
	}
	// comm is all of argv0, but only in the last column.
	out, err := ps(ctx, append(which, "-ww", "-o", "pid=,ppid=,lstart=,comm=")...)
	if err != nil {
		return nil, err
	}
	return parseProcesses(out), nil
}

// Args are a process's arguments, with argv0, joined by spaces.
func Args(ctx context.Context, pid int) (string, error) {
	return ps(ctx, "-ww", "-o", "args=", "-p", strconv.Itoa(pid))
}

func ps(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, psTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ps", args...)
	// ps prints dates in the user's language and time zone, and a start time
	// must stay the same when either changes.
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC"}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ps: %w", err)
	}
	return string(out), nil
}

var processLine = regexp.MustCompile(`(?m)^ *(\d+) +(\d+) +(.{24}) +(.*)$`)

func parseProcesses(out string) map[int]Process {
	running := map[int]Process{}
	for _, line := range processLine.FindAllStringSubmatch(out, -1) {
		pid, err := strconv.Atoi(line[1])
		parent, parentErr := strconv.Atoi(line[2])
		started, startErr := time.Parse(time.ANSIC, line[3])
		if errors.Join(err, parentErr, startErr) == nil {
			running[pid] = Process{parent, started.Unix(), line[4]}
		}
	}
	return running
}
