package daemon

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/resume"
)

const (
	resumeEvery = 5 * time.Second // for sessions, as no event comes from the agents' files
	resumeLeast = time.Second     // between two looks
	resumeKeeps = 10 * time.Second
	resumeTypes = 5 * time.Minute // after Rex's start Lua types nothing more, as M.LIMIT in resume.lua
)

var shells = []string{"zsh", "bash", "fish", "sh", "dash", "ksh", "tcsh"}

// recorder writes resume.json: what each pane needs typed after a restart of Rex.
type recorder struct {
	model    *model
	settings *settings
	adapters map[agent.Kind]agent.Adapter
	args     func(context.Context, int) (string, error) // a process's
	log      *slog.Logger
	state    string // the daemon's folder
	now      func() time.Time
	woken    chan struct{}

	// Only the goroutine of run touches these.
	instance string // Rex's
	looked   time.Time
	known    map[string]recorded // by block ID
	saved    []resume.Pane       // what the file has, or nil when that's unknown
	failures map[string]string   // the logged ones, by the message
}

// recorded is what the last look found in a pane.
type recorded struct {
	entry   resume.Pane // without a kind when the pane isn't recorded
	agent   agent.Identity
	pid     int
	program string
	args    string    // of the program, or empty when not read
	until   time.Time // how long a pane without what entry has keeps it, or zero
}

func newRecorder(m *model, current *settings, adapters map[agent.Kind]agent.Adapter, state string, woken chan struct{}) *recorder {
	return &recorder{
		model: m, settings: current, adapters: adapters, args: agent.Args, log: m.log,
		state: state, now: time.Now, woken: woken, failures: map[string]string{},
	}
}

func (r *recorder) run(ctx context.Context) {
	defer r.model.watchPanes(r.woken, func() bool { return true })()
	for ctx.Err() == nil {
		next := r.look(ctx)
		select {
		case <-ctx.Done():
		case <-r.woken:
		case <-time.After(next):
		}
	}
}

// look writes the record when it has changed, and tells how long to wait for the
// next look.
func (r *recorder) look(ctx context.Context) time.Duration {
	current := r.settings.cached().Resume
	if !current.Enabled {
		r.known, r.saved = nil, nil
		r.remove()
		return resumeEvery
	}
	seen := r.model.allPanes()
	if !seen.connected {
		return resumeEvery
	}
	if seen.instance != r.instance {
		old, err := resume.Rotate(r.state, seen.instance)
		r.note("the last resume record not kept", err)
		if err != nil {
			return resumeEvery
		}
		r.instance, r.known, r.saved = seen.instance, map[string]recorded{}, nil
		// Until Lua has typed them the new record has them too, as Rex can restart again.
		for _, p := range old {
			if comesBack(p) {
				r.known[p.BlockID] = recorded{entry: p, until: seen.started.Add(resumeTypes)}
			}
		}
	}
	if seen.sessions == 0 { // Rex is going away
		return resumeEvery
	}
	now := r.now()
	if wait := r.looked.Add(resumeLeast).Sub(now); wait > 0 {
		return wait
	}
	r.looked = now

	panes := r.record(ctx, seen.panes, current.Mode)
	if ctx.Err() != nil { // the sessions may not have been read
		return resumeEvery
	}
	if r.saved == nil || !slices.Equal(panes, r.saved) {
		err := resume.Write(filepath.Join(r.state, resume.File), resume.Record{Instance: r.instance, SavedAt: now.Unix(), Panes: panes})
		r.note("resume record not saved", err)
		if err == nil {
			r.saved = panes
		}
	}
	for _, was := range r.known {
		if !was.until.IsZero() && was.until.Sub(now) <= resumeKeeps {
			return resumeLeast
		}
	}
	return resumeEvery
}

func (r *recorder) note(problem string, err error) { noteOnce(r.log, r.failures, problem, err) }

func (r *recorder) remove() {
	for _, name := range []string{resume.File, resume.PrevFile} {
		err := os.Remove(filepath.Join(r.state, name))
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		r.note(name+" not removed", err)
	}
}

// record is never nil. Hub panes are left out, as the Hub opens its partners again.
func (r *recorder) record(ctx context.Context, panes []rexPane, mode config.ResumeMode) []resume.Pane {
	all, known := []resume.Pane{}, map[string]recorded{}
	for _, p := range panes {
		if agent.IsHub(p.label) || helperPane(p.label) || slices.Contains([]string{sidecarFlavor, pondFlavor, dashboardFlavor, routineFormFlavor}, p.flavor) {
			continue
		}
		found := r.find(ctx, p, r.known[p.block], mode)
		known[p.block] = found
		delete(r.known, p.block)
		if found.entry.Kind != "" {
			all = append(all, found.entry)
		}
	}
	// Rex brings its panes back one after another.
	for _, block := range slices.Sorted(maps.Keys(r.known)) {
		if was := r.known[block]; r.now().Before(was.until) {
			known[block], all = was, append(all, was.entry)
		}
	}
	r.known = known
	return all
}

func (r *recorder) find(ctx context.Context, p rexPane, was recorded, mode config.ResumeMode) recorded {
	name := strings.ToLower(strings.TrimPrefix(p.program[strings.LastIndex(p.program, "/")+1:], "-"))
	found := recorded{
		agent: p.agent, pid: p.pid, program: name,
		entry: resume.Pane{SessionID: p.session, BlockID: p.block, WindowID: p.window, Label: p.label, Cwd: p.cwd},
	}
	switch {
	case p.agent.Kind != "":
		r.findAgent(ctx, p, was, &found)
	case name == "" || slices.Contains(shells, name):
		if name != "" {
			found.entry.Kind = resume.Shell
		}
	default:
		// A shell's startup files run programs too, before anything is typed.
		if mode == config.AnyFull && r.now().Before(was.until) {
			mode = config.AllowFull
		}
		r.findProgram(ctx, was, &found, mode)
	}
	// Programs also end while Rex shuts down, and those have to come back.
	if !comesBack(found.entry) && comesBack(was.entry) {
		if was.until.IsZero() {
			was.until = r.now().Add(resumeKeeps)
		}
		if r.now().Before(was.until) {
			return was
		}
	}
	return found
}

func comesBack(p resume.Pane) bool { return p.Kind == resume.Agent || p.Kind == resume.Program }

func (r *recorder) findAgent(ctx context.Context, p rexPane, was recorded, found *recorded) {
	var session *agent.Session
	var err error
	adapter := r.adapters[p.agent.Kind]
	if adapter != nil {
		limited, cancel := context.WithTimeout(ctx, sourceLimit)
		session, err = adapter.Session(limited, agent.Pane{Identity: p.agent, Folder: p.cwd, Title: p.title})
		cancel()
	}
	plain := string(p.agent.Kind)
	if p.agent.Kind == agent.Cursor {
		plain = "cursor-agent"
	}
	found.entry.Kind = resume.Agent
	// Lua may have just typed the held command, and the session shows up later.
	typed := r.now().Before(was.until) && strings.HasPrefix(was.entry.Command, plain+" ")
	if (err != nil || session == nil) && was.entry.Kind == resume.Agent && (was.agent == p.agent || typed) {
		found.entry.Command, found.entry.Cwd = was.entry.Command, was.entry.Cwd
		return
	}
	// Without a message in it an agent can't resume its session.
	if err == nil && session != nil && session.Transcript != "" {
		found.entry.Command = resume.AgentCommand(adapter.ResumeArgv(session))
		if found.entry.Command != "" {
			found.entry.Cwd = cmp.Or(session.Folder, p.cwd)
			return
		}
	}
	found.entry.Command = resume.AgentCommand([]string{plain})
}

// findProgram asks for the arguments only of a program that comes back with them, as
// they can hold secrets.
func (r *recorder) findProgram(ctx context.Context, was recorded, found *recorded, mode config.ResumeMode) {
	command := resume.ProgramCommand(found.program, "", mode)
	if command == "" {
		return
	}
	if mode != config.AllowName {
		if was.pid == found.pid && was.program == found.program {
			found.args = was.args
		}
		if found.args == "" {
			found.args, _ = r.args(ctx, found.pid) // without them it's the name alone
		}
		command = resume.ProgramCommand(found.program, found.args, mode)
	}
	found.entry.Kind, found.entry.Command = resume.Program, command
}
