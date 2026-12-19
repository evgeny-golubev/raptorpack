package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"golang.org/x/sys/unix"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/pond"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/tasks"
	"github.com/evgeny-golubev/raptorpack/internal/setup"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const shownFiles = 40 // of a plugin, before the question

// callLimit is for a plugin call, also to start the daemon. Tests shorten it.
var callLimit = wire.ActionLimit + 5*time.Second

// builtInPrograms are the programs of plugin.BuiltIn, by their name. They get
// the arguments after the name.
var builtInPrograms = map[string]func(args []string, in io.Reader, out io.Writer) error{
	"changes": func(args []string, in io.Reader, out io.Writer) error {
		if len(args) > 0 {
			return errors.New("changes takes no arguments")
		}
		return changes.Run(in, out)
	},
	"tasks":     tasks.RunTasks,
	"reminders": tasks.RunReminders,
	"pond": func(args []string, in io.Reader, out io.Writer) error {
		if len(args) > 0 {
			return errors.New("pond takes no arguments")
		}
		return pond.Run(in, out)
	},
}

// v1Pond is a line of init.lua that loads the 1.x crab pond, not commented out.
var v1Pond = regexp.MustCompile(`(?m)^[ \t]*require[ \t]*\(?[ \t]*["']extensions\.rex-crab-pond["']`)

func runPluginRun(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printf(stderr, "Usage: raptorpack plugin-run <name> [arguments…]\n")
		return 2
	}
	run, ok := builtInPrograms[args[0]]
	if !ok {
		printf(stderr, "raptorpack plugin-run: this raptorpack has no program for the plugin %q\n", args[0])
		return 1
	}
	if err := run(args[1:], stdin, stdout); err != nil {
		printf(stderr, "raptorpack plugin-run: %s\n", ui.Clean(err.Error()))
		return 1
	}
	return 0
}

func runPlugin(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("plugin", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(stderr, "Usage: raptorpack plugin list [--json]\n"+
			"       raptorpack plugin enable|disable|remove <name>\n"+
			"       raptorpack plugin install [--yes] <git URL or folder>\n"+
			"       raptorpack plugin call <name> <action> [key=value…]\n")
	}
	action := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	if action == "call" && (len(args) != 1 || !strings.HasPrefix(args[0], "-")) { // a value may start with -
		return runPluginCall(args, stdout, stderr, flags.Usage)
	}
	var asJSON, yes bool
	wanted := 1
	switch action {
	case "list":
		flags.BoolVar(&asJSON, "json", false, "")
		wanted = 0
	case "install":
		flags.BoolVar(&yes, "yes", false, "")
	}
	// The flag package stops at the first argument, so a flag may also follow it.
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(slices.Clone(args[1:]), args[0])
	}
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() != wanted {
		flags.Usage()
		return 2
	}

	store, err := newPluginStore()
	if err == nil {
		switch name := flags.Arg(0); action {
		case "list":
			err = store.list(asJSON, stdout)
		case "enable":
			err = store.enable(name, stdout)
		case "disable":
			err = store.disable(name, stdout)
		case "remove":
			err = store.remove(name, stdout)
		case "install":
			terminal := isTerminal(stdin)
			if !yes && !terminal {
				printf(stderr, "raptorpack plugin: it can't ask here: run it in a terminal, or use --yes to install without a question\n")
				return 2
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			err = store.install(ctx, installOptions{source: name, yes: yes, terminal: terminal}, stdin, stdout)
		default:
			flags.Usage()
			return 2
		}
	}
	return exitCode("plugin", err, stderr)
}

func runPluginCall(args []string, stdout, stderr io.Writer, usage func()) int {
	if len(args) < 2 {
		usage()
		return 2
	}
	call := wire.PluginCall{Plugin: args[0], Action: args[1], Args: map[string]string{}}
	for _, arg := range args[2:] {
		key, value, ok := strings.Cut(arg, "=")
		if _, twice := call.Args[key]; !ok || key == "" || twice {
			printf(stderr, "raptorpack plugin: %q must be key=value, with each key once\n", ui.Clean(arg))
			return 2
		}
		call.Args[key] = value
	}
	ctx, cancel := context.WithTimeout(context.Background(), callLimit)
	defer cancel()
	c, err := talkDial(ctx, true)
	unanswered := false
	if err == nil {
		var result json.RawMessage
		err = c.Call(ctx, wire.MethodPluginCall, call, &result)
		c.Close()
		if err == nil {
			printf(stdout, "%s\n", result)
			return 0
		}
		unanswered = ctx.Err() != nil
	}
	err = readable(err)
	if unanswered || daemonAway(err) && !errors.Is(err, wire.ErrNotRunning) {
		err = fmt.Errorf("%w. %s", err, plugin.MayBeDone)
	}
	return exitCode("plugin", err, stderr)
}

// pluginStore is where plugins are: in our own binary and in the config folder.
type pluginStore struct {
	paths.Paths
	binary string
}

func newPluginStore() (pluginStore, error) {
	p, err := paths.New()
	if err != nil {
		return pluginStore{}, err
	}
	binary, err := os.Executable()
	if err != nil {
		return pluginStore{}, err
	}
	// A plugin's program is found as the daemon finds it.
	return pluginStore{p, binary}, addPath()
}

func (s pluginStore) find(name string) (plugin.Plugin, error) {
	return plugin.Find(s.binary, s.Plugins(), name)
}

// installed are the names in the plugins' folder.
func (s pluginStore) installed() ([]string, error) {
	entries, err := os.ReadDir(s.Plugins())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		// A copy that isn't installed yet starts with a dot.
		if !e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

func (s pluginStore) enabled() ([]string, error) {
	c, err := config.Load(s.Settings())
	return c.Plugins, err
}

type pluginInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
	Enabled bool   `json:"enabled"`
	BuiltIn bool   `json:"built_in"`
	Folder  string `json:"folder,omitempty"`
	Error   string `json:"error,omitempty"`
}

// infos has the enabled plugins first, in the order of their tabs.
func (s pluginStore) infos() ([]pluginInfo, error) {
	enabled, err := s.enabled()
	if err != nil {
		return nil, err
	}
	others, err := s.installed()
	if err != nil {
		return nil, err
	}
	for _, p := range plugin.BuiltIn(s.binary) {
		others = append(others, p.Name)
	}
	slices.Sort(others)

	infos := []pluginInfo{}
	for _, name := range append(slices.Clone(enabled), others...) {
		if slices.ContainsFunc(infos, func(i pluginInfo) bool { return i.Name == name }) {
			continue
		}
		p, err := s.find(name)
		info := pluginInfo{
			Name: name, Title: p.Title, Version: p.Version, Folder: p.Folder,
			Enabled: slices.Contains(enabled, name), BuiltIn: err == nil && p.Folder == "",
		}
		if err != nil {
			info.Error = err.Error()
		}
		infos = append(infos, info)
	}
	return infos, nil
}

func (s pluginStore) list(asJSON bool, out io.Writer) error {
	infos, err := s.infos()
	if err != nil {
		return err
	}
	if asJSON {
		text, err := json.MarshalIndent(map[string]any{"plugins": infos}, "", "  ")
		printf(out, "%s\n", text)
		return err
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	printf(table, "NAME\tSTATE\tVERSION\tTITLE\tPROBLEM\n")
	for _, i := range infos {
		state := "off"
		if i.Enabled {
			state = "on"
		}
		if i.BuiltIn {
			i.Version = "built in"
		}
		cells := []string{i.Name, state, i.Version, i.Title, i.Error}
		for c := range cells {
			if cells[c] = ui.Clean(cells[c]); cells[c] == "" {
				cells[c] = "-"
			}
		}
		printf(table, "%s\n", strings.Join(cells, "\t"))
	}
	return table.Flush()
}

func (s pluginStore) enable(name string, out io.Writer) error {
	if _, err := s.find(name); err != nil {
		return err
	}
	if _, err := config.SetPlugin(s.Settings(), name, true); err != nil {
		return err
	}
	printf(out, "%s is on.\n", name)
	if name == "pond" {
		if init, _ := os.ReadFile(s.RexInit()); v1Pond.Match(init) {
			printf(out, "The 1.x crab pond still loads in init.lua; run `raptorpack setup` to switch it off.\n")
		}
	}
	return nil
}

func (s pluginStore) disable(name string, out io.Writer) error {
	wasOn, err := config.SetPlugin(s.Settings(), name, false)
	if err == nil && !wasOn {
		_, err = s.find(name) // a wrong name isn't off
	}
	if err != nil {
		return err
	}
	printf(out, "%s is off.\n", name)
	return nil
}

func (s pluginStore) remove(name string, out io.Writer) error {
	if p, err := s.find(name); err == nil && p.Folder == "" {
		return fmt.Errorf("%s is a part of raptorpack. Turn it off with `raptorpack plugin disable %s`", name, name)
	}
	// Also one that can't be loaded. Only a name from the folder may become a path.
	names, err := s.installed()
	if err != nil {
		return err
	}
	if !slices.Contains(names, name) {
		return fmt.Errorf("the plugin %q isn't installed", name)
	}
	if _, err := config.SetPlugin(s.Settings(), name, false); err != nil {
		return err
	}
	if err := os.RemoveAll(s.Plugin(name)); err != nil {
		return err
	}
	printf(out, "Removed %s.\n", ui.Clean(name))
	if data := s.PluginData(name); isFolder(data) {
		printf(out, "Its data stays in %s. Delete that folder when you don't need it any more.\n", ui.Clean(data))
	}
	return nil
}

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

type installOptions struct {
	source   string
	yes      bool
	terminal bool // git may ask for a password
}

// install shows, checks and installs the same copy, so a source that changes
// meanwhile doesn't matter.
func (s pluginStore) install(ctx context.Context, o installOptions, in io.Reader, out io.Writer) error {
	if err := os.MkdirAll(s.Plugins(), 0o755); err != nil {
		return err
	}
	copied, err := os.MkdirTemp(s.Plugins(), setup.PluginCopy)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(copied) }()
	if isFolder(o.source) {
		err = copyPlugin(ctx, o.source, copied)
	} else {
		err = clonePlugin(ctx, o, copied)
	}
	if err != nil {
		return err
	}
	p, files, err := checkCopy(copied)
	if err != nil {
		// The user doesn't know the copy.
		return errors.New(strings.ReplaceAll(err.Error(), copied+"/", ""))
	}

	target := s.Plugin(p.Name)
	_, err = os.Lstat(target)
	update := err == nil
	showPlugin(out, p, files)
	if update {
		printf(out, "\nIt replaces %s, with all that is in that folder.\n", ui.Clean(target))
	}
	printf(out, "\nA plugin is a program that runs as you. It can read and change all that you can, and nothing limits it.\n")
	if !o.yes {
		if ok, err := askInstall(ctx, in, out); err != nil || !ok {
			return err
		}
	}

	if update {
		err = unix.RenamexNp(copied, target, unix.RENAME_SWAP) // os.Rename replaces no folder
	} else {
		err = os.Rename(copied, target)
	}
	if err != nil {
		return fmt.Errorf("nothing was installed: %w", err)
	}
	if update {
		printf(out, "Updated %s. Close each sidecar that runs it and open it again, as the old version has lost its files.\n", p.Name)
	} else {
		printf(out, "Installed %s.\n", p.Name)
	}
	if enabled, err := s.enabled(); err != nil || !slices.Contains(enabled, p.Name) {
		printf(out, "Turn it on with `raptorpack plugin enable %s`.\n", p.Name)
	}
	return nil
}

func copyPlugin(ctx context.Context, source, to string) error {
	if _, err := os.Stat(filepath.Join(source, "plugin.toml")); err != nil {
		return fmt.Errorf("%s isn't a plugin: %w", source, err)
	}
	plugins := filepath.Dir(to)
	for _, pair := range [][2]string{{source, plugins}, {plugins, source}} {
		if inside, err := isInside(pair[0], pair[1]); err != nil {
			return err
		} else if inside {
			return fmt.Errorf("%s can't be installed from where the installed plugins are. `raptorpack plugin enable` turns on one that is there", source)
		}
	}
	return os.CopyFS(to, sourceFS{os.DirFS(source).(fs.ReadLinkFS), ctx})
}

// isInside tells whether path is folder or something in it.
func isInside(folder, path string) (bool, error) {
	want, err := os.Stat(folder)
	if err != nil {
		return false, err
	}
	if path, err = filepath.Abs(path); err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	for err == nil {
		var info fs.FileInfo
		if info, err = os.Stat(path); err == nil && os.SameFile(info, want) {
			return true, nil
		}
		if path == filepath.Dir(path) {
			break
		}
		path = filepath.Dir(path)
	}
	return false, err
}

// sourceFS leaves out .git, and ends when ctx does.
type sourceFS struct {
	fs.ReadLinkFS
	ctx context.Context
}

func (f sourceFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if err := f.ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(f.ReadLinkFS, name)
	return slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return e.Name() == ".git" }), err
}

// clonePlugin runs no git command inside the clone: a repository can hold
// another one, whose settings start programs.
func clonePlugin(ctx context.Context, o installOptions, to string) error {
	// As git tells a URL from a path.
	if host, _, ok := strings.Cut(o.source, ":"); !ok || strings.Contains(host, "/") {
		return fmt.Errorf("%q is neither a folder nor a git URL", o.source)
	}
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath="+os.DevNull, "-c", "protocol.ext.allow=never", "clone",
		"--quiet", "--depth=1", "--no-recurse-submodules", "--template=", "--", o.source, to)
	cmd.WaitDelay = time.Second
	if !o.terminal {
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		// Its ssh would still ask in the pane that an agent runs this in.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
	if text, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git clone failed: %w\n%s", err, text)
	}
	return os.RemoveAll(filepath.Join(to, ".git"))
}

// checkCopy also returns the plugin's files.
func checkCopy(folder string) (p plugin.Plugin, files []string, err error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return p, nil, err
	}
	defer func() { _ = root.Close() }()
	err = fs.WalkDir(root.FS(), ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if e.Type() == fs.ModeSymlink {
			// A Root follows no link that leaves it, or that is a full path.
			if _, err := root.Stat(path); err != nil {
				return fmt.Errorf("the link %s leads out of the plugin's folder, or to nothing", path)
			}
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return p, nil, err
	}
	p, err = plugin.Load(folder)
	return p, files, err
}

func showPlugin(out io.Writer, p plugin.Plugin, files []string) {
	command := make([]string, len(p.Command))
	for i, word := range p.Command {
		command[i] = fmt.Sprintf("%q", word)
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	printf(table, "Name:\t%s\nTitle:\t%s\n", p.Name, ui.Clean(p.Title))
	if p.Version != "" {
		printf(table, "Version:\t%s\n", ui.Clean(p.Version))
	}
	printf(table, "Command:\t%s\n", strings.Join(command, " "))
	if len(p.Needs) > 0 {
		printf(table, "Needs:\t%s\n", strings.Join(p.Needs, ", "))
	}
	printf(table, "Files:\t%d\n", len(files))
	_ = table.Flush()
	for _, path := range files[:min(len(files), shownFiles)] {
		printf(out, "  %s\n", ui.Clean(path))
	}
	if more := len(files) - shownFiles; more > 0 {
		printf(out, "  and %d more\n", more)
	}
}

func askInstall(ctx context.Context, in io.Reader, out io.Writer) (bool, error) {
	printf(out, "Install it? [y/N] ")
	type answer struct {
		line string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(in).ReadString('\n')
		answers <- answer{strings.ToLower(strings.TrimSpace(line)), err}
	}()
	select {
	case <-ctx.Done():
	case a := <-answers:
		if a.err == nil {
			if a.line == "y" || a.line == "yes" {
				return true, nil
			}
			printf(out, "Nothing was installed.\n")
			return false, nil
		}
	}
	return false, errors.New("no answer, so nothing was installed")
}
