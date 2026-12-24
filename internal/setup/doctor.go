package setup

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/version"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const doctorTimeout = 5 * time.Second // for the daemon, and for Rex

// snapshotLimit is the age at which a heartbeat counts as stopped. The daemon
// writes one each second.
const snapshotLimit = 5 * time.Second

// Report is what Doctor found. Something is broken when it has Problems.
type Report struct {
	Version   string           `json:"version"`
	Daemon    DaemonReport     `json:"daemon"`
	Rex       wire.RexStatus   `json:"rex"`
	Lua       LuaReport        `json:"lua"`
	Links     []LinkReport     `json:"links"`
	Snapshots []SnapshotReport `json:"snapshots"`
	Items     []ItemReport     `json:"items"`
	Agents    []AgentReport    `json:"agents"`
	Problems  []Problem        `json:"problems"`
	Hints     []string         `json:"hints"`
}

// LuaReport is about the Rex plugin's Lua files.
type LuaReport struct {
	Installed string `json:"installed"` // the version of the files, or "" without them
	Loaded    string `json:"loaded"`    // the version that Rex started last, or ""
	Dev       bool   `json:"dev"`       // the files are a checkout's
}

// LinkReport is a link in one of the places where setup makes or replaces one.
type LinkReport struct {
	Path    string `json:"path"`
	Target  string `json:"target"`
	Missing bool   `json:"missing"` // nothing is at the target
}

// SnapshotReport is a file that the daemon writes for the Lua blocks.
type SnapshotReport struct {
	Name      string `json:"name"`
	Heartbeat int64  `json:"heartbeat"` // in milliseconds since 1970
	Stale     bool   `json:"stale"`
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
// starts nothing but the agents' `--version` and the login shell, for its PATH.
func Doctor(ctx context.Context, env Env, version string) Report {
	r := Report{Version: version, Links: []LinkReport{}, Snapshots: []SnapshotReport{}, Items: []ItemReport{}, Agents: []AgentReport{}, Problems: []Problem{}, Hints: []string{}}
	env.Version = versionOnce(env.Version)
	// The items are judged as for a new enough Rex Server, and checkRex tells
	// when it isn't one.
	env.RexRevision = func() (int, error) { return rexRevisionNeeded, nil }
	r.checkAgents(env.Version)
	if _, err := config.Load(env.Paths.Settings()); err != nil {
		r.problem("The settings can't be read: "+err.Error(), "Correct the file.")
	}
	found := r.checkItems(env)
	r.readLinks(env)
	r.readLua(env)
	r.checkLoginPath(env, found)
	status := r.checkDaemon(ctx, env.Paths, found)
	r.checkSnapshots(env.Paths, status != nil && r.Daemon.Version == version, found.plugin)
	plugins := r.checkRex(ctx, env, status, found.plugin)
	switch {
	case !r.Rex.Connected:
	case r.Rex.Revision > 0 && r.Rex.Revision < rexRevisionNeeded || r.Rex.NoInput:
		this := r.Rex.Version
		if this == "" {
			this = "an older one"
		}
		r.problem("RaptorPack needs Rex Server 1.1 or newer; this is "+this, "Update Rex, then restart its server.")
	case found.plugin && !env.Paths.Moved():
		r.checkPlugin(plugins, found)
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

// installs is what checkItems found.
type installs struct {
	any, hooks, plugin bool
	elsewhere          bool // Rex reads another init.lua than ours
	items              []Item
}

func (in installs) item(id string) (Item, bool) {
	i := slices.IndexFunc(in.items, func(it Item) bool { return it.ID == id })
	if i < 0 {
		return Item{}, false
	}
	return in.items[i], true
}

func (r *Report) checkItems(env Env) (in installs) {
	items, err := Items(env)
	if err != nil {
		r.problem("The list of what is installed can't be read: "+err.Error(),
			fmt.Sprintf("Run `%s`, then %srun the same `raptorpack setup` command as before, without `--yes`, and answer `y`.", moveListAway(env), putLinkBack(env)))
		return in
	}
	in.items = items
	adopting := slices.Clone(items)
	_, unread := adoptV3(env, adopting)
	if unread != nil {
		list := v3List(env.Paths.Home)
		r.problem("Setup can't run: "+unread.Error(), fmt.Sprintf("Run `%s`.", moveAway(list)))
	}
	var fromV3 []Item
	for i, it := range items {
		if it.claudeFromV3() {
			state, reason := it.State()
			r.Items = append(r.Items, ItemReport{ID: it.ID, Title: it.Title, State: state, Reason: reason})
			if unread == nil {
				fromV3 = append(fromV3, it)
			}
			continue
		}
		if state, reason := it.State(); state == Edited && len(adopting[i].adopted) > 0 {
			if state, _ := adopting[i].State(); state != Edited {
				r.Items = append(r.Items, ItemReport{ID: it.ID, Title: it.Title, State: Edited, Reason: reason})
				fromV3 = append(fromV3, it)
				continue
			}
		}
		report, there := r.checkItem(env, it, items)
		r.Items = append(r.Items, report)
		in.any = in.any || there
		in.hooks = in.hooks || there && strings.HasPrefix(it.ID, "hooks-")
		in.plugin = in.plugin || there && it.ID == idRexPlugin
	}
	if len(fromV3) > 0 {
		var names []string
		for _, it := range fromV3 {
			names = append(names, it.Title)
		}
		r.Hints = append(r.Hints, fmt.Sprintf("RaptorPack 3 installed these: %s. To have this version take them over, run `%s`.",
			strings.Join(names, ", "), setupOnly(fromV3...)))
	}
	if variable, file := rexConfig(env); in.plugin && file != "" {
		in.elsewhere = true
		r.problem(fmt.Sprintf("With $%s set, Rex reads %s and doesn't load the Rex plugin in %s",
			variable, file, filepath.Dir(env.Paths.RexInit())),
			fmt.Sprintf("Remove $%s from your shell's startup files, run `launchctl unsetenv %s`, then restart Rex.", variable, variable))
	}
	return in
}

func moveAway(path string) string {
	return fmt.Sprintf("mv %s %s", shellQuote(path), shellQuote(path+".broken"))
}

// moveListAway also moves the Rex plugin's folder, since setup refuses one that
// installed.json doesn't list.
func moveListAway(env Env) string {
	command, folder := moveAway(env.Paths.Installed()), env.Paths.LuaPlugin()
	_, linked, err := readFolderLink(env.Paths.Home, filepath.Dir(folder))
	if _, missing := os.Lstat(folder); env.Paths.Moved() || linked || err != nil || missing != nil {
		return command
	}
	return command + " && " + moveAway(folder)
}

// putLinkBack is what to do first when setup had replaced the link of the extensions
// folder: only the broken list has its target, and a new one won't.
func putLinkBack(env Env) string {
	list, _ := os.ReadFile(env.Paths.Installed())
	path := extensionsPath(env.Paths.Home)
	if _, err := os.Readlink(path); err == nil || !bytes.Contains(list, []byte(strconv.Quote(path)+": \"")) {
		return ""
	}
	return fmt.Sprintf("put back the link %s, whose target is under `Replaced` in %s.broken, and ", path, env.Paths.Installed())
}

// checkItem also tells whether the item is installed.
func (r *Report) checkItem(env Env, it Item, items []Item) (report ItemReport, installed bool) {
	problem := func(what, fix string) {
		if (it.ID == idSwitch || it.ID == idRexPlugin || it.ID == idClaudePlugin) && env.Paths.Moved() {
			fix = "Run `raptorpack uninstall`, which takes it out."
		}
		r.problem(it.Title+": "+what, fix)
	}
	repair := func() string { return it.repair(it.unmet(items, nil)...) }
	state, reason := it.State()
	if state != Unavailable && it.ID == idRexPlugin {
		if missing := pluginMissing(env, it); missing != "" {
			if _, err := os.Stat(env.devFolder()); err != nil {
				it.dev = false // files instead of the link to a checkout that is gone
			}
			problem(missing, repair())
			return ItemReport{ID: it.ID, Title: it.Title, State: Outdated, Reason: missing}, true
		}
	}
	if state == Absent && it.recorded() {
		problem("it was installed, but nothing of it is there", repair())
	}
	report = ItemReport{ID: it.ID, Title: it.Title, State: state, Reason: reason}
	if state == Absent || state == Unavailable && !it.installed() && (it.ID != idRexPlugin || !loadsPlugin(env)) {
		return report, false
	}

	if state == Unavailable {
		report.State = Outdated // it is installed, and setup can't change it
		problem(reason, fmt.Sprintf("Correct that, then run `%s`.", setupOnly(it)))
	} else if unusable := it.unusable(env); unusable != "" {
		report.Reason = unusable
		problem(unusable, it.unusableFix())
	} else if state != Current {
		fix := repair()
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

// pluginMissing tells why Rex can't find the installed plugin's files, when a
// link is the cause.
func pluginMissing(env Env, it Item) string {
	folder := env.Paths.LuaPlugin()
	if link, linked, err := readFolderLink(env.Paths.Home, it.folder); err == nil && linked {
		for path, rec := range it.record.Files {
			if _, ours := rec.Items[it.ID]; ours && inFolder(it.folder, path) {
				return fmt.Sprintf("%s is a link to %s again, so Rex loads what is there", link.Path, link.Link)
			}
		}
		return ""
	}
	if dev := env.devFolder(); dev != "" {
		target, err := os.Readlink(folder)
		if _, missing := os.Stat(filepath.Join(folder, "config.lua")); err == nil && target == dev && missing != nil {
			return fmt.Sprintf("%s is a link to %s, and the plugin isn't there any more", folder, dev)
		}
	}
	return ""
}

// loadsPlugin tells whether init.lua has our block, also when installed.json
// is gone.
func loadsPlugin(env Env) bool {
	if env.Paths.Moved() {
		return false // it is the normal install's
	}
	init, err := ReadFile(env.Paths.Home, env.Paths.RexInit())
	if err != nil {
		return false
	}
	_, found, err := Block(init.Data, "--")
	return err == nil && found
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
	return fmt.Sprintf("Correct that, then run `%s`.", setupOnly(it))
}

// repair names the items that it needs too, since setup refuses it without them.
func (it Item) repair(needed ...Item) string {
	command := setupOnly(append([]Item{it}, needed...)...)
	if slices.ContainsFunc(it.targets(), it.fromMovedFolder) {
		return fmt.Sprintf("Set $%s in this shell as it was during setup. Or, to move it, run `%s`.", it.variable, command)
	}
	fix := fmt.Sprintf("Run `%s`.", command)
	if _, err := it.Plan(); err != nil {
		fix = fmt.Sprintf("Correct this, then run `%s`: %s.", command, err)
	}
	return strings.TrimSpace(fix + " " + it.Note)
}

// readLinks lists the links in the places where setup makes or replaces one.
func (r *Report) readLinks(env Env) {
	if env.Paths.Moved() {
		return // they are the normal install's
	}
	for _, path := range []string{extensionsPath(env.Paths.Home), env.Paths.LuaPlugin(), env.binLinkPath()} {
		target, err := os.Readlink(path)
		if err != nil {
			continue
		}
		_, err = os.Stat(path)
		r.Links = append(r.Links, LinkReport{Path: path, Target: target, Missing: errors.Is(err, fs.ErrNotExist)})
	}
}

func (r *Report) readLua(env Env) {
	if env.Paths.Moved() {
		return
	}
	loaded, _ := os.ReadFile(filepath.Join(env.Paths.State, pluginLoaded))
	r.Lua.Loaded = string(loaded)
	r.Lua.Dev = env.devFolder() != ""
	if _, err := os.Readlink(extensionsPath(env.Paths.Home)); err == nil {
		return // what is behind the link isn't this plugin
	}
	// It has one line, such as `return "2.5.0"`.
	data, _ := os.ReadFile(filepath.Join(env.Paths.LuaPlugin(), "version.lua"))
	text, _ := strings.CutPrefix(strings.TrimSpace(string(data)), "return ")
	r.Lua.Installed, _ = strconv.Unquote(text)
}

// checkLoginPath tells when `raptorpack` in a new shell isn't this binary, which
// the skills count on.
func (r *Report) checkLoginPath(env Env, in installs) {
	if !in.any || env.Paths.Moved() {
		return
	}
	binary, err := os.Stat(env.Binary)
	login, known := env.LoginPath()
	if err != nil || !known {
		return
	}
	program := findProgram(login, "raptorpack")
	if sameFile(program, binary) {
		return
	}
	what := "A login shell doesn't find `raptorpack`"
	if program != "" {
		what = fmt.Sprintf("In a login shell, `raptorpack` is %s and not this one, %s", program, env.Binary)
	}

	fix := ""
	if it, ok := in.item(idBinLink); ok {
		switch state, reason := it.State(); {
		case state == Absent && !it.recorded():
			fix = fmt.Sprintf("Run `%s`.", setupOnly(it))
		case state == Unavailable && !it.installed():
			what += ", and setup can't make a link: " + reason
			fix = fmt.Sprintf("Correct that, then run `%s`.", setupOnly(it))
		case state != Current:
			return // checkItem names it
		}
	}
	folder, folders := filepath.Dir(env.binLinkPath()), filepath.SplitList(login)
	at := slices.Index(folders, folder)
	if at < 0 || program != "" && slices.Index(folders, filepath.Dir(program)) < at {
		fix += fmt.Sprintf(" In the shell's startup file, put %s first in PATH.", folder)
	}
	r.problem(what, strings.TrimSpace(fix))
}

// checkSnapshots tells of old ones only while the daemon runs, which writes them.
func (r *Report) checkSnapshots(p paths.Paths, running, pluginInstalled bool) {
	entries, _ := os.ReadDir(p.Snap())
	var stale []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".seq")
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.Snap(), entry.Name()))
		if err != nil {
			continue // its window was closed meanwhile
		}
		s := SnapshotReport{Name: name}
		_, heartbeat, _ := strings.Cut(strings.TrimSpace(string(data)), " ")
		s.Heartbeat, _ = strconv.ParseInt(heartbeat, 10, 64)
		if s.Stale = time.Since(time.UnixMilli(s.Heartbeat)) > snapshotLimit; s.Stale {
			stale = append(stale, name)
		}
		r.Snapshots = append(r.Snapshots, s)
	}
	if running && len(stale) > 0 {
		r.problem("The daemon runs but doesn't update what the sidecars, ponds and Dashboards show: "+strings.Join(stale, ", "),
			restart(pluginInstalled))
	}
}

// checkPlugin looks at the plugin as Rex runs it. When its files aren't right,
// setup corrects that and has Rex load them, so checkItem's problem is enough.
func (r *Report) checkPlugin(plugins []rex.Plugin, in installs) {
	it, _ := in.item(idRexPlugin)
	state := r.item(idRexPlugin).State
	if state != Current && state != Edited {
		return
	}
	i := slices.IndexFunc(plugins, func(p rex.Plugin) bool { return p.Name == rexPluginName })
	if i < 0 {
		if state == Current && !in.elsewhere {
			r.problem("Rex doesn't run the Rex plugin", "Run `rex config reload`, which loads it or says why it can't.")
		}
		return
	}
	p := plugins[i]
	if p.Availability != (rex.PluginAvailability{}) {
		// Without an error it is still starting.
		if why := cmp.Or(p.LastError.PluginMessage, p.LastError.Message); why != "" {
			r.problem("The Rex plugin doesn't run: "+why, "Correct that, then run `rex config reload`.")
		}
		return
	}
	if state != Current || r.Lua.Loaded == version.Version {
		return
	}
	what := "Rex hasn't started the Rex plugin of this version"
	if r.Lua.Loaded != "" {
		what = fmt.Sprintf("Rex runs the Rex plugin of RaptorPack %s, and this is %s", r.Lua.Loaded, version.Version)
	}
	r.problem(what, fmt.Sprintf("Run `%s`, which restarts it.", setupOnly(it)))
}

func (r Report) item(id string) ItemReport {
	for _, it := range r.Items {
		if it.ID == id {
			return it
		}
	}
	return ItemReport{}
}

const leaveSandbox = "Run the same command again outside the sandbox."

// checkDaemon returns nil when the daemon gave no status.
func (r *Report) checkDaemon(ctx context.Context, p paths.Paths, in installs) *wire.Status {
	ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	// Without a version, or a daemon of another one would be refused.
	c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Role: "doctor"})
	if errors.Is(err, wire.ErrNotRunning) {
		if in.plugin {
			r.problem("The daemon isn't running",
				"Run `raptorpack daemon --ensure`, which starts it. If it still doesn't run, "+p.Log()+" says why.")
		} else if in.hooks {
			fix := "Run `raptorpack daemon` in a pane."
			if !p.Moved() {
				it, _ := in.item(idRexPlugin)
				command := setupOnly(append([]Item{it}, it.unmet(in.items, nil)...)...)
				fix = "Run `" + command + "`, so that Rex starts it, or run `raptorpack daemon` in a pane."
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
			what := fmt.Sprintf("The daemon is RaptorPack %s, and this is %s", r.Daemon.Version, r.Version)
			if err != nil {
				r.Daemon.Error = err.Error()
				what += ", which it doesn't understand: " + err.Error()
			}
			r.problem(what, restart(in.plugin))
			if err != nil {
				return nil
			}
		}
	}
	if err != nil {
		r.Daemon.Error = err.Error()
		fix := restart(in.plugin) + " If it can't be stopped, quit raptorpack in Activity Monitor first."
		if errors.Is(err, wire.ErrSandboxed) {
			fix = leaveSandbox
		}
		what := "The daemon doesn't answer: "
		if _, refused := errors.AsType[*wire.Error](err); refused {
			what = "The daemon refuses to tell its status: "
		}
		r.problem(what+err.Error(), fix)
		return nil
	}
	return &status
}

func restart(pluginInstalled bool) string {
	if pluginInstalled {
		return "Run `raptorpack daemon stop && raptorpack daemon --ensure`, which starts it again."
	}
	return "Run `raptorpack daemon stop`."
}

// checkRex makes its own connection, and returns the plugins that Rex lists.
func (r *Report) checkRex(ctx context.Context, env Env, status *wire.Status, pluginInstalled bool) []rex.Plugin {
	socket, err := rex.Endpoint(env.Getenv, env.Paths.Home)
	if err != nil {
		r.Rex.Error = err.Error()
		r.problem("Rex's address is wrong: "+err.Error(), "Run `unset REX_SERVER`, then `raptorpack doctor` again.")
		return nil
	}
	var plugins []rex.Plugin
	if r.Rex, plugins, err = askRex(ctx, socket); err != nil {
		r.Rex.Error = err.Error()
		switch {
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED):
			r.problem("Rex can't be reached: "+err.Error(), "Open Rex, or run `rex server start`.")
		case errors.Is(err, fs.ErrPermission):
			r.problem("The sandbox that this command runs in doesn't let RaptorPack reach Rex: "+err.Error(), leaveSandbox)
		default:
			r.problem("Rex refuses the connection: "+err.Error(),
				"Restart Rex. If that doesn't help, update Rex and RaptorPack.")
		}
		return nil
	}
	if status != nil && !status.Rex.Connected {
		what := "The daemon isn't connected to Rex"
		if status.Rex.Error != "" {
			what += ": " + status.Rex.Error
		}
		r.problem(what, "It tries again within 30 seconds, so run `raptorpack doctor` again then. If that changes nothing, restart the daemon. "+
			restart(pluginInstalled))
	}
	return plugins
}

// askRex only makes calls that read, and attaches to no session.
func askRex(ctx context.Context, socket string) (wire.RexStatus, []rex.Plugin, error) {
	ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	c, err := rex.Dial(ctx, socket)
	if err != nil {
		return wire.RexStatus{}, nil, err
	}
	defer c.Close()
	state := c.State()
	var v rex.ServerVersion
	_, err = c.Call(ctx, "server.version", nil, &v)
	if refusal, ok := errors.AsType[*rex.Error](err); ok && refusal.Code == rex.CodeMethodNotFound {
		err = nil
	}
	if err != nil {
		return wire.RexStatus{}, nil, err
	}
	var s rex.ServerStatus
	if _, err := c.Call(ctx, "server.status", nil, &s); err != nil {
		return wire.RexStatus{}, nil, err
	}
	return wire.RexStatus{
		Connected: true, Version: v.RexVersion, Revision: state.Revision, InstanceID: s.InstanceID, NoInput: state.NoInput,
	}, s.Plugins, nil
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
