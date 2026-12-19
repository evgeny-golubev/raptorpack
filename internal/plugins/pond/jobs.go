package pond

import (
	"cmp"
	"context"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

// job is a shell that an agent started in the background.
type job struct {
	name   string // the monitor's description, the program's name, "monitor", "waiting" or "shell"
	kind   string // "monitor", "program" or "shell"
	detail string
	age    int64 // seconds
	state  state
}

// jobCarriers only carry a task's real program.
var jobCarriers = map[string]bool{"zsh": true, "bash": true, "sh": true, "sleep": true, "env": true, "timeout": true, "caffeinate": true}

// jobs finds the background jobs of a tab's agents.
type jobs struct {
	processes func(context.Context) (map[int]agent.Process, error)
	readers   map[string]*transcript.Reader // of Claude transcripts, by path
}

func newJobs() *jobs {
	return &jobs{
		processes: func(ctx context.Context) (map[int]agent.Process, error) { return agent.Processes(ctx, 0) },
		readers:   map[string]*transcript.Reader{},
	}
}

// of returns the jobs of each agent, by its pane. It forgets the transcripts of
// agents no longer listed.
func (j *jobs) of(ctx context.Context, agents []plugin.TabAgent, now int64) (map[string][]job, error) {
	running, err := j.processes(ctx)
	if err != nil {
		return nil, err
	}
	listed := map[string]bool{}
	out := map[string][]job{}
	for _, a := range agents {
		if a.Pid == 0 {
			continue
		}
		var monitors []transcript.BackgroundTask
		// A Codex runs its commands under its app-server, so only a Claude's
		// shells can be Monitors.
		if agent.Kind(a.Agent) == agent.Claude && a.Transcript != "" {
			listed[a.Transcript] = true
			monitors = j.monitors(a.Transcript)
		}
		if found := jobsOf(a.Pid, running, monitors, now, agent.Kind(a.Agent)); len(found) > 0 {
			out[a.Block] = found
		}
	}
	for path := range j.readers {
		if !listed[path] {
			delete(j.readers, path)
		}
	}
	return out, nil
}

// monitors are the Monitors that a transcript started, read on from where the
// last read stopped. An unreadable transcript has none.
func (j *jobs) monitors(path string) []transcript.BackgroundTask {
	r := j.readers[path]
	if r == nil {
		r = transcript.NewReader(path, "claude")
		j.readers[path] = r
	}
	for {
		left, err := r.Read()
		if err != nil {
			delete(j.readers, path)
			return nil
		}
		if left <= 0 {
			break
		}
	}
	var monitors []transcript.BackgroundTask
	for _, task := range r.State.TasksBG {
		if task.Monitor {
			monitors = append(monitors, task)
		}
	}
	slices.SortFunc(monitors, func(a, b transcript.BackgroundTask) int {
		return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.ID, b.ID))
	})
	return monitors
}

// jobsOf are the shells that the agent with this pid started, each named by the
// monitor it runs or else by its program. Only executable names are read, never
// arguments, which can hold secrets.
func jobsOf(pid int, running map[int]agent.Process, monitors []transcript.BackgroundTask, now int64, of agent.Kind) []job {
	who := of.Name()
	children := map[int][]int{}
	for p, proc := range running {
		children[proc.Parent] = append(children[proc.Parent], p)
	}
	for _, pids := range children {
		slices.Sort(pids)
	}
	used := map[string]bool{}
	var out []job
	for _, shell := range children[pid] {
		kind, name := programKind(running[shell].Argv0)
		// Claude Code runs its own helpers, such as git's fsmonitor daemon, under
		// /bin/sh, and the commands of its Bash tool under the user's zsh or bash.
		if kind != "shell" || of == agent.Claude && name == "sh" {
			continue
		}
		var program string
		var sleeps, tails bool
		for queue := slices.Clone(children[shell]); len(queue) > 0; queue = queue[1:] {
			_, name := programKind(running[queue[0]].Argv0)
			queue = append(queue, children[queue[0]]...)
			switch {
			case name == "tail":
				tails = true
			case name == "sleep":
				sleeps = true
			case program == "" && !jobCarriers[name]:
				program = name
			}
		}
		age := now - running[shell].Started
		j := job{kind: "shell", name: "shell", detail: who + "'s shell", age: age, state: busy}
		switch monitor := monitorOf(age, monitors, used, now); {
		case monitor != nil:
			j.kind, j.name, j.detail = "monitor", monitor.Name, who+"'s monitor"
		case tails:
			j.kind, j.name, j.detail = "monitor", "monitor", "watching output"
		case program != "":
			j.kind, j.name = "program", program
		case sleeps:
			j.name, j.state = "waiting", asleep
		}
		out = append(out, j)
	}
	return out
}

// monitorOf is the monitor that a shell of this age runs. A process only has
// its program's name, so it's matched by start time: a monitor starts its shell
// as it's recorded.
func monitorOf(age int64, monitors []transcript.BackgroundTask, used map[string]bool, now int64) *transcript.BackgroundTask {
	var best *transcript.BackgroundTask
	var closest int64
	for i, m := range monitors {
		if used[m.ID] || m.Expires != 0 && now > m.Expires {
			continue
		}
		apart := now - m.At - age
		apart = max(apart, -apart)
		if apart <= 10 && (best == nil || apart < closest) {
			best, closest = &monitors[i], apart
		}
	}
	if best != nil {
		used[best.ID] = true
	}
	return best
}
