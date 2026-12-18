package setup

import (
	"cmp"
	"context"
	"encoding/json"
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
	"time"
)

const (
	claudeMarketplace       = "rex-extensions"
	claudeMarketplaceSource = "evgeny-golubev/rex-extensions"
	claudePluginID          = "rex-flow@" + claudeMarketplace
	// The version in plugins/rex-flow/.claude-plugin/plugin.json.
	claudePluginVersion = "1.0.0"
	claudeTimeout       = 5 * time.Minute // a marketplace is cloned from GitHub
)

// claudePlugin is the rex-flow plugin, which `claude plugin` installs from the
// repository's marketplace. installed.json lists it once setup installed or
// updated it, and only then uninstall removes it.
type claudePlugin struct {
	folder   string // Claude's, with plugins/ in it
	removing bool
	missing  func() string
	read     func() (claudeFiles, error)
}

// claudeFiles is what Claude Code's own files say: the user-scope version of the
// plugin, or "" when it isn't installed, and whether the marketplace is known.
type claudeFiles struct {
	version     string
	marketplace bool
}

func claudePluginItem(env Env) Item {
	it := Item{
		ID: idClaudePlugin, Title: "Claude Code plugin",
		Note: "Restart each Claude Code that runs, or run `/reload-plugins` in it.",
		// 1.x users installed it themselves, and it stays theirs.
		byHand: true,
	}
	folder := filepath.Join(env.Paths.Home, ".claude")
	if moved := env.Getenv("CLAUDE_CONFIG_DIR"); moved != "" {
		folder = moved
	}
	c := &claudePlugin{folder: folder, missing: sync.OnceValue(func() string { return notInstalled(env, "claude") })}
	c.read = sync.OnceValues(c.readFiles)
	it.claude = c
	return it
}

// claudeState is the state of the plugin, or as a removal, of what uninstall
// would take out.
func (it Item) claudeState() (State, string) {
	c := it.claude
	if c.removing && !it.recorded() {
		return Absent, ""
	}
	if reason := c.missing(); reason != "" && c.removing {
		return Outdated, reason // only the list loses it
	} else if reason != "" {
		return Unavailable, reason
	}
	files, err := c.read()
	switch {
	case err != nil:
		return Unavailable, err.Error()
	case files.version == "":
		return Absent, ""
	case c.removing:
		return Outdated, "rex-flow " + files.version + " is installed"
	case versionLess(files.version, claudePluginVersion):
		return Outdated, fmt.Sprintf("rex-flow %s is installed, and this version of raptorpack installs %s", files.version, claudePluginVersion)
	}
	return Current, ""
}

// claudeCommands returns the arguments of each `claude` that Apply runs.
func (it Item) claudeCommands() [][]string {
	c := it.claude
	state, _ := it.claudeState()
	files, _ := c.read()
	switch {
	case c.removing && state == Outdated && c.missing() == "":
		return [][]string{{"plugin", "uninstall", claudePluginID}}
	case c.removing || state == Current || state == Unavailable:
		return nil
	}
	// A marketplace that is there may be an old copy.
	commands := [][]string{{"plugin", "marketplace", "update", claudeMarketplace}}
	if !files.marketplace {
		commands = [][]string{{"plugin", "marketplace", "add", claudeMarketplaceSource}}
	}
	verb := "install"
	if state == Outdated {
		verb = "update"
	}
	return append(commands, []string{"plugin", verb, claudePluginID})
}

func (it Item) claudeShow() []string {
	var lines []string
	for _, args := range it.claudeCommands() {
		lines = append(lines, "Run claude "+strings.Join(args, " "))
	}
	if reason := it.claude.missing(); len(lines) == 0 && reason != "" {
		lines = append(lines, fmt.Sprintf("Since %s, rex-flow stays in Claude Code as it is.", reason))
	}
	if len(lines) == 0 {
		lines = append(lines, "Only raptorpack's own list changes: "+it.record.path)
	}
	return lines
}

func (it Item) claudeApply() error {
	for _, args := range it.claudeCommands() {
		if err := claudeRun(args); err != nil {
			return err
		}
	}
	r := it.record
	if it.claude.removing {
		r.Programs = slices.DeleteFunc(r.Programs, func(id string) bool { return id == it.ID })
		return r.save()
	}
	// The marketplace may not have this version yet. Such a plugin isn't listed,
	// so uninstall leaves it.
	files, err := it.claude.readFiles()
	switch {
	case err != nil:
		return err
	case files.version == "":
		return errors.New("claude ran without an error, but rex-flow isn't installed")
	case versionLess(files.version, claudePluginVersion):
		return fmt.Errorf("rex-flow %s is installed, since the marketplace %s doesn't have %s yet", files.version, claudeMarketplace, claudePluginVersion)
	}
	if !slices.Contains(r.Programs, it.ID) {
		r.Programs = append(r.Programs, it.ID)
	}
	return r.save()
}

func claudeRun(args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), claudeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.WaitDelay = time.Second // a child of claude may hold its output open
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	command := "claude " + strings.Join(args, " ")
	if last := lastLine(string(out)); last != "" {
		return fmt.Errorf("%s: %w: %s", command, err, last)
	}
	return fmt.Errorf("%s: %w", command, err)
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// readFiles reads the files that `claude plugin` keeps, as plugins/rex-skill-eval
// does. That starts no claude, so doctor can tell the state too.
func (c *claudePlugin) readFiles() (claudeFiles, error) {
	if !filepath.IsAbs(c.folder) {
		return claudeFiles{}, fmt.Errorf("$CLAUDE_CONFIG_DIR must be a full path, not %q", c.folder)
	}
	var files claudeFiles
	var installed struct {
		Plugins map[string][]struct{ Scope, Version string }
	}
	if err := readJSON(filepath.Join(c.folder, "plugins", "installed_plugins.json"), &installed); err != nil {
		return files, err
	}
	for _, p := range installed.Plugins[claudePluginID] {
		if p.Scope == "user" {
			files.version = cmp.Or(p.Version, "unknown")
		}
	}
	var marketplaces map[string]json.RawMessage
	if err := readJSON(filepath.Join(c.folder, "plugins", "known_marketplaces.json"), &marketplaces); err != nil {
		return files, err
	}
	_, files.marketplace = marketplaces[claudeMarketplace]
	return files, nil
}

// readJSON leaves v empty when the file isn't there.
func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(data, v)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// versionLess compares dotted numbers. A version that isn't one is older.
func versionLess(a, b string) bool {
	numbers := func(v string) []int {
		var out []int
		for part := range strings.SplitSeq(v, ".") {
			n, err := strconv.Atoi(part)
			if err != nil {
				return nil
			}
			out = append(out, n)
		}
		return out
	}
	return slices.Compare(numbers(a), numbers(b)) < 0
}
