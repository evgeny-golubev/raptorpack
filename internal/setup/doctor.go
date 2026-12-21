package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const doctorTimeout = 5 * time.Second // for the daemon, and for Rex

// Report is what Doctor found. Something is broken when it has Problems.
type Report struct {
	Version  string         `json:"version"`
	Daemon   DaemonReport   `json:"daemon"`
	Rex      wire.RexStatus `json:"rex"`
	Items    []ItemReport   `json:"items"`
	Agents   []AgentReport  `json:"agents"`
	Problems []Problem      `json:"problems"`
	Hints    []string       `json:"hints"`
}

type DaemonReport struct {
	Running bool   `json:"running"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"` // why it doesn't answer
}

type ItemReport struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	State  State  `json:"state"`
	Reason string `json:"reason,omitempty"`
}

type AgentReport struct {
	Agent     agent.Kind `json:"agent"`
	Installed bool       `json:"installed"`
	Version   string     `json:"version,omitempty"`
	Error     string     `json:"error,omitempty"` // why the version is unknown
}

type Problem struct {
	What string `json:"what"`
	Fix  string `json:"fix"`
}

var doctorAgents = []struct {
	kind    agent.Kind
	program string
}{
	{agent.Claude, "claude"},
	{agent.Codex, "codex"},
	{agent.Agy, "agy"},
	{agent.Pi, "pi"},
	{agent.OpenCode, "opencode"},
	{agent.Cursor, "cursor-agent"},
}

// Doctor checks the installation of this version. It changes nothing and
// starts nothing but the agents' `--version`.
func Doctor(ctx context.Context, env Env, version string) Report {
	r := Report{Version: version, Items: []ItemReport{}, Agents: []AgentReport{}, Problems: []Problem{}, Hints: []string{}}
	env.Version = versionOnce(env.Version)
	r.checkAgents(env.Version)
	if _, err := config.Load(env.Paths.Settings()); err != nil {
		r.problem("The settings can't be read: "+err.Error(), "Correct the file.")
	}
	installed, pluginInstalled := r.checkItems(env)
	status := r.checkDaemon(ctx, env.Paths, installed, pluginInstalled)
	r.checkRex(ctx, env, status, pluginInstalled)
	if r.Rex.Connected && r.Rex.NoInput {
		r.problem(rex.CantType(r.Rex.Version)+": Hub messages, partners, council and waking idle agents by a typed line don't work",
			"Update Rex Server to 1.0.2 or later; until Rex Server 1.0.2 is released, the Rex preview build.")
	}
	return r
}

func (r *Report) problem(what, fix string) {
	r.Problems = append(r.Problems, Problem{What: what, Fix: fix})
}

func (r *Report) checkAgents(version func(string) (string, error)) {
	r.Agents = make([]AgentReport, len(doctorAgents))
	var running sync.WaitGroup
	for i, a := range doctorAgents {
		running.Go(func() {
			out, err := version(a.program)
			firstLine, _, _ := strings.Cut(out, "\n")
			report := AgentReport{Agent: a.kind, Version: firstLine, Installed: !errors.Is(err, exec.ErrNotFound)}
			if report.Installed && err != nil {
				report.Error = err.Error()
			}
			r.Agents[i] = report
		})
	}
	running.Wait()
}

func (r *Report) checkItems(env Env) (installed, pluginInstalled bool) {
	items, err := Items(env)
	if err != nil {
		file := env.Paths.Installed()
		r.problem("The list of what is installed can't be read: "+err.Error(),
			fmt.Sprintf("Run `mv %s %s`, then run the same `raptorpack setup` command as before, without `--yes`, and answer `y`.", shellQuote(file), shellQuote(file+".broken")))
		return false, false
	}
	for _, it := range items {
		report, there := r.checkItem(env, it)
		r.Items = append(r.Items, report)
		installed = installed || there && strings.HasPrefix(it.ID, "hooks-")
		pluginInstalled = pluginInstalled || there && it.ID == idRexPlugin
	}
	if variable, file := rexConfig(env); pluginInstalled && file != "" {
		r.problem(fmt.Sprintf("With $%s set, Rex reads %s and doesn't load the Rex plugin in %s",
			variable, file, filepath.Dir(env.Paths.RexInit())),
			fmt.Sprintf("Remove $%s from your shell's startup files, run `launchctl unsetenv %s`, then restart Rex.", variable, variable))
	}
	return installed, pluginInstalled
}

// checkItem also tells whether the item is installed.
func (r *Report) checkItem(env Env, it Item) (report ItemReport, installed bool) {
	problem := func(what, fix string) {
		if it.ID == idRexPlugin && env.Paths.Moved() {
			fix = "Run `raptorpack uninstall`. The Rex plugin doesn't belong in a trial, since Rex doesn't have its RAPTORPACK_HOME."
		}
		r.problem(it.Title+": "+what, fix)
	}
	state, reason := it.State()
	if state == Edited && it.isNormalRexPlugin(env.Paths) {
		state, reason = Absent, ""
	} else if state == Absent && it.recorded() && it.plugin == "" {
		problem("it was installed, but nothing of it is there", it.repair())
	}
	report = ItemReport{ID: it.ID, Title: it.Title, State: state, Reason: reason}
	if state == Absent || state == Unavailable && !it.installed() {
		return report, false
	}

	if state == Unavailable {
		report.State = Outdated // it is installed, and setup can't change it
		problem(reason, fmt.Sprintf("Correct that, then run `raptorpack setup --only %s`.", it.ID))
	} else if unusable := it.unusable(env); unusable != "" {
		report.Reason = unusable
		problem(unusable, it.unusableFix())
	} else if state != Current {
		fix := it.repair()
		if state == Edited {
			fix += " " + otherInstall
		}
		problem(fmt.Sprintf("%s, %s", state, reason), fix)
	}
	if it.ID == idCodexHooks {
		r.Hints = append(r.Hints, it.Note+" Doctor can't see whether you did.",
			"Start Codex with `codex --no-daemon`. Plain `codex` runs its hooks outside its pane, so a request only reaches it "+
				"as a typed line, and not while its pane has the focus.")
	}
	return report, true
}

// unusable tells why an installed item doesn't work here, such as a plugin for
// an older agent. An agent that is gone or gives no version isn't a reason.
func (it Item) unusable(env Env) string {
	if it.unavailable == nil {
		return ""
	}
	if it.program != "" {
		if _, err := env.Version(it.program); err != nil {
			return ""
		}
	}
	return it.unavailable()
}

func (it Item) unusableFix() string {
	switch it.ID {
	case idClaudeHooks:
		return "Run `claude update`."
	case idOpenCodePlugin:
		return fmt.Sprintf("Run `rm %s`. This OpenCode can't use the plugin.", shellQuote(it.changes[0].path))
	}
	return fmt.Sprintf("Correct that, then run `raptorpack setup --only %s`.", it.ID)
}

func (it Item) repair() string {
	if slices.ContainsFunc(it.targets(), it.fromMovedFolder) {
		return fmt.Sprintf("Set $%s in this shell as it was during setup. Or, to move it, run `raptorpack setup --only %s`.", it.variable, it.ID)
	}
	fix := fmt.Sprintf("Run `raptorpack setup --only %s`.", it.ID)
	if _, err := it.Plan(); err != nil {
		fix = fmt.Sprintf("Correct this, then run `raptorpack setup --only %s`: %s.", it.ID, err)
	}
	return strings.TrimSpace(fix + " " + it.Note)
}

const leaveSandbox = "Run the same command again outside the sandbox."

// checkDaemon returns nil when the daemon gave no status.
func (r *Report) checkDaemon(ctx context.Context, p paths.Paths, installed, pluginInstalled bool) *wire.Status {
	ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	// Without a version, or a daemon of another one would be refused.
	c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Role: "doctor"})
	if errors.Is(err, wire.ErrNotRunning) {
		if pluginInstalled {
			r.problem("The daemon isn't running",
				"Run `rex config reload`, which starts it. If it still doesn't run, "+p.Log()+" says why.")
		} else if installed {
			fix := "Run `raptorpack daemon` in a pane."
			if !p.Moved() {
				fix = "Run `raptorpack setup --only rex-plugin`, so that Rex starts it, or run `raptorpack daemon` in a pane."
			}
			r.problem("The daemon isn't running, so the hooks deliver nothing", fix)
		}
		return nil
	}
	var status wire.Status
	if err == nil {
		defer c.Close()
		r.Daemon = DaemonReport{Running: true, Version: c.DaemonVersion()}
		err = c.Call(ctx, wire.MethodStatus, nil, &status)
		if r.Daemon.Version != r.Version {
			r.problem(fmt.Sprintf("The daemon is raptorpack %s, and this is %s", r.Daemon.Version, r.Version),
				restart(pluginInstalled))
			if err != nil {
				return nil
			}
		}
	}
	if err != nil {
		r.Daemon.Error = err.Error()
		fix := restart(pluginInstalled) + " If it can't be stopped, quit raptorpack in Activity Monitor first."
		if errors.Is(err, wire.ErrSandboxed) {
			fix = leaveSandbox
		}
		r.problem("The daemon doesn't answer: "+err.Error(), fix)
		return nil
	}
	return &status
}

func restart(pluginInstalled bool) string {
	if pluginInstalled {
		return "Run `raptorpack daemon stop`, then `rex config reload`, which starts it again."
	}
	return "Run `raptorpack daemon stop`."
}

// checkRex asks the daemon's connection, and makes its own when there is none.
func (r *Report) checkRex(ctx context.Context, env Env, status *wire.Status, pluginInstalled bool) {
	if status != nil && status.Rex.Connected {
		r.Rex = status.Rex
		return
	}
	socket, err := rex.Endpoint(env.Getenv, env.Paths.Home)
	if err != nil {
		r.Rex.Error = err.Error()
		r.problem("Rex's address is wrong: "+err.Error(), "Run `unset REX_SERVER`, then `raptorpack doctor` again.")
		return
	}
	if r.Rex, err = askRex(ctx, socket); err != nil {
		r.Rex.Error = err.Error()
		switch {
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED):
			r.problem("Rex can't be reached: "+err.Error(), "Open Rex, or run `rex server start`.")
		case errors.Is(err, fs.ErrPermission):
			r.problem("The sandbox that this command runs in doesn't let raptorpack reach Rex: "+err.Error(), leaveSandbox)
		default:
			r.problem("Rex refuses the connection: "+err.Error(),
				"Restart Rex. If that doesn't help, update Rex and raptorpack.")
		}
		return
	}
	if status != nil {
		what := "The daemon isn't connected to Rex"
		if status.Rex.Error != "" {
			what += ": " + status.Rex.Error
		}
		r.problem(what, "It tries again within 30 seconds, so run `raptorpack doctor` again then. If that changes nothing, restart the daemon. "+
			restart(pluginInstalled))
	}
}

// askRex only makes calls that read, and attaches to no session.
func askRex(ctx context.Context, socket string) (wire.RexStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	c, err := rex.Dial(ctx, socket)
	if err != nil {
		return wire.RexStatus{}, err
	}
	defer c.Close()
	state := c.State()
	var v rex.ServerVersion
	_, err = c.Call(ctx, "server.version", nil, &v)
	if refusal, ok := errors.AsType[*rex.Error](err); ok && refusal.Code == rex.CodeMethodNotFound {
		err = nil
	}
	if err != nil {
		return wire.RexStatus{}, err
	}
	return wire.RexStatus{Connected: true, Version: v.RexVersion, Revision: state.Revision, NoInput: state.NoInput}, nil
}

// rexConfig returns the variable that makes Rex read another file than the one
// with our block, and that file.
func rexConfig(env Env) (variable, file string) {
	if variable, file = "REX_CONFIG", env.Getenv("REX_CONFIG"); file == "" {
		folder := env.Getenv("XDG_CONFIG_HOME")
		if folder == "" {
			return "", ""
		}
		variable, file = "XDG_CONFIG_HOME", filepath.Join(folder, "rex", "init.lua")
	}
	if filepath.Clean(file) == env.Paths.RexInit() {
		return "", ""
	}
	theirs, err := os.Stat(file)
	ours, ourErr := os.Stat(env.Paths.RexInit())
	if err == nil && ourErr == nil && os.SameFile(theirs, ours) {
		return "", ""
	}
	return variable, file
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
