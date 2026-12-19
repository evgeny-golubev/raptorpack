// Package plugin reads, starts and talks to the sidecar's plugins.
package plugin

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	protocolVersion = 1
	maxManifest     = 1 << 20 // bytes
)

// Manifest is a plugin.toml.
type Manifest struct {
	Name     string   `toml:"name"`
	Version  string   `toml:"version"` // may be empty
	Protocol int      `toml:"protocol"`
	Title    string   `toml:"title"`
	Command  []string `toml:"command"` // as written, see Plugin.Argv
	Place    string   `toml:"place"`   // "tab" (the default) or "pane"
	Needs    []string `toml:"needs"`   // "agent", "repo", "actions" and "tab"
	Actions  []Action `toml:"actions"`
}

type Action struct {
	Name string   `toml:"name"`
	Args []string `toml:"args"` // names only, the values are strings
}

type Plugin struct {
	Manifest
	Folder string // empty for a built-in plugin
}

// BuiltIn lists the plugins in our own binary, which is a full path.
func BuiltIn(binary string) []Plugin {
	builtIn := func(name, title string, needs []string, actions []Action) Plugin {
		return Plugin{Manifest: Manifest{
			Name: name, Protocol: protocolVersion, Title: title,
			Command: []string{binary, "plugin-run", name}, Place: "tab", Needs: needs, Actions: actions,
		}}
	}
	taskActions := func(addArgs ...string) []Action {
		return []Action{
			{Name: "list"},
			{Name: "add", Args: append([]string{"title", "due", "notes", "list"}, addArgs...)},
			{Name: "report_done", Args: []string{"id", "note"}},
		}
	}
	pond := builtIn("pond", "Crabs", []string{"tab"}, nil)
	pond.Place = "pane"
	return []Plugin{
		builtIn("changes", "Changes", []string{"agent", "repo"}, nil),
		builtIn("tasks", "Tasks", []string{"actions"}, taskActions("parent")), // only Google Tasks has steps
		builtIn("reminders", "Reminders", []string{"actions"}, taskActions()),
		pond,
	}
}

// Find gives the plugin with this name: a built-in one, or the one in
// its folder in plugins.
func Find(binary, plugins, name string) (Plugin, error) {
	for _, p := range BuiltIn(binary) {
		if p.Name == name {
			return p, nil
		}
	}
	if !config.PluginName.MatchString(name) { // before it becomes a path
		return Plugin{}, fmt.Errorf("the plugin %q isn't installed: a name may only have a-z, 0-9 and -", name)
	}
	folder := filepath.Join(plugins, name)
	if _, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
		return Plugin{}, fmt.Errorf("the plugin %q isn't installed", name)
	}
	p, err := Load(folder)
	if err == nil && p.Name != name {
		err = fmt.Errorf("%s has the plugin %q, so the folder needs that name", folder, p.Name)
	}
	return p, err
}

// Load reads and checks the plugin in folder, a full path. The folder may have
// another name than the plugin, as a copy that isn't installed yet does.
func Load(folder string) (Plugin, error) {
	path := filepath.Join(folder, "plugin.toml")
	data, err := readManifest(path)
	if err != nil {
		return Plugin{}, err
	}
	m, err := parse(data)
	p := Plugin{Manifest: m, Folder: folder}
	if err == nil {
		_, err = p.Argv()
	}
	if err != nil {
		return Plugin{}, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

func readManifest(path string) (string, error) {
	f, _, err := transcript.OpenFile(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if err == nil && len(data) > maxManifest {
		err = fmt.Errorf("%s is larger than 1 MiB", path)
	}
	return string(data), err
}

// Argv is the command with the full path of its program, as it is right now.
func (p Plugin) Argv() ([]string, error) {
	if p.Folder == "" {
		return p.Command, nil
	}
	find := findOnPath
	if strings.Contains(p.Command[0], "/") {
		find = p.findInFolder
	}
	program, err := find(p.Command[0])
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	return append([]string{program}, p.Command[1:]...), nil
}

func findOnPath(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf(`%q isn't a program on PATH. One in the plugin's folder is written "./name"`, name)
	}
	return path, nil
}

func (p Plugin) findInFolder(name string) (string, error) {
	outside := fmt.Errorf("%q must be inside the plugin's folder, or the name of a program on PATH", name)
	if !filepath.IsLocal(name) {
		return "", outside
	}
	path := filepath.Join(p.Folder, name)
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%q isn't in the plugin's folder", name)
	}
	if err != nil {
		return "", err
	}
	folder, err := filepath.EvalSymlinks(p.Folder)
	if err != nil {
		return "", err
	}
	if inside, err := filepath.Rel(folder, target); err != nil || !filepath.IsLocal(inside) {
		return "", outside
	}
	if _, err := exec.LookPath(path); err != nil {
		return "", fmt.Errorf("%q must be a program. Use chmod +x if it is one", name)
	}
	return path, nil
}

func parse(data string) (Manifest, error) {
	m := Manifest{Place: "tab"}
	md, err := toml.Decode(data, &m)
	if err != nil {
		return Manifest{}, err
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		return Manifest{}, fmt.Errorf("unknown key %q", unknown[0])
	}
	for _, key := range []string{"name", "protocol", "title", "command"} {
		if !md.IsDefined(key) {
			return Manifest{}, fmt.Errorf("%s is missing", key)
		}
	}
	return m, m.check()
}

var actionName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func (m Manifest) check() error {
	if !config.PluginName.MatchString(m.Name) {
		return fmt.Errorf("name may only have a-z, 0-9 and -, and start with a letter or digit, so %q is wrong", m.Name)
	}
	if slices.ContainsFunc(BuiltIn(""), func(p Plugin) bool { return p.Name == m.Name }) {
		return fmt.Errorf("name %q belongs to a built-in plugin, choose another", m.Name)
	}
	if m.Protocol != protocolVersion {
		return fmt.Errorf("protocol must be %d, not %d", protocolVersion, m.Protocol)
	}
	if strings.TrimSpace(m.Title) == "" {
		return errors.New("title is empty")
	}
	if strings.ContainsFunc(m.Title, unicode.IsControl) {
		return fmt.Errorf("title must not have control characters, as in %q", m.Title)
	}
	if strings.ContainsFunc(m.Version, unicode.IsControl) {
		return fmt.Errorf("version must not have control characters, as in %q", m.Version)
	}
	if len(m.Command) == 0 || m.Command[0] == "" {
		return errors.New("command must start with a program")
	}
	if m.Place != "tab" && m.Place != "pane" {
		return fmt.Errorf("place must be tab or pane, not %q", m.Place)
	}
	for _, need := range m.Needs {
		if !slices.Contains([]string{"agent", "repo", "actions", "tab"}, need) {
			return fmt.Errorf("needs may only have agent, repo, actions and tab, not %q", need)
		}
	}
	return m.checkActions()
}

func (m Manifest) checkActions() error {
	needed := slices.Contains(m.Needs, "actions")
	if needed && len(m.Actions) == 0 {
		return errors.New(`needs has "actions", but there is no [[actions]]`)
	}
	if !needed && len(m.Actions) > 0 {
		return errors.New(`needs must have "actions", since there are [[actions]]`)
	}
	names := make([]string, len(m.Actions))
	for i, a := range m.Actions {
		names[i] = a.Name
		if err := checkNames(fmt.Sprintf("args of action %q", a.Name), a.Args); err != nil {
			return err
		}
	}
	return checkNames("names of actions", names)
}

// CheckCall tells why the plugin has no such action, or the action no such
// argument. An argument may always be left out.
func (m Manifest) CheckCall(action string, args map[string]string) error {
	i := slices.IndexFunc(m.Actions, func(a Action) bool { return a.Name == action })
	if i < 0 {
		if len(m.Actions) == 0 {
			return fmt.Errorf("the plugin %q has no actions", m.Name)
		}
		names := make([]string, len(m.Actions))
		for i, a := range m.Actions {
			names[i] = a.Name
		}
		return fmt.Errorf("the plugin %q has no action %q. Its actions are %s", m.Name, action, strings.Join(names, ", "))
	}
	known := m.Actions[i].Args
	for _, name := range slices.Sorted(maps.Keys(args)) {
		switch {
		case slices.Contains(known, name):
		case len(known) == 0:
			return fmt.Errorf("the action %q takes no arguments, so %q is wrong", action, name)
		default:
			return fmt.Errorf("the action %q has no argument %q. Its arguments are %s", action, name, strings.Join(known, ", "))
		}
	}
	return nil
}

func checkNames(what string, names []string) error {
	for i, name := range names {
		if !actionName.MatchString(name) {
			return fmt.Errorf("%s may only have a-z, 0-9, _ and -, and start with a letter or digit, so %q is wrong", what, name)
		}
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("%s must differ, and %q is there twice", what, name)
		}
	}
	return nil
}
