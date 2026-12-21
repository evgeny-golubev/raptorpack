package setup

import (
	"bytes"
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
	claudeMarketplace       = "raptorpack"
	claudeMarketplaceSource = "evgeny-golubev/raptorpack"
	claudePluginID          = "raptorpack@" + claudeMarketplace
	// The version in plugins/raptorpack/.claude-plugin/plugin.json.
	claudePluginVersion = "1.0.1"
	claudeTimeout       = 5 * time.Minute // a marketplace is cloned from GitHub
	// Up to 2.0.0-beta.3 the plugin was rex-flow, from another marketplace.
	claudeOldMarketplace = "rex-extensions"
	claudeOldPluginID    = "rex-flow@" + claudeOldMarketplace
	claudeConfigs        = "pluginConfigs" // a plugin's options, by its ID, in settings.json
)

// claudePlugin is the raptorpack plugin, which `claude plugin` installs from the
// repository's marketplace. installed.json lists it once setup installed or
// updated it, and only then uninstall removes it. Setup replaces rex-flow, its
// old name, and moves its options.
type claudePlugin struct {
	folder   string // Claude's, with plugins/ in it
	removing bool
	missing  func() string
	read     func() (claudeFiles, error)
}

// claudeFiles is what Claude Code's own files say: the user-scope version of the
// plugin, or "" when it isn't installed, and whether the marketplace is known.
// The same for rex-flow and its marketplace.
type claudeFiles struct {
	version, old                string
	marketplace, oldMarketplace bool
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
	if files, err := c.read(); err == nil && files.oldMarketplace {
		it.Note += " Once nothing from the old marketplace is installed, remove it: `claude plugin marketplace remove " + claudeOldMarketplace + "`."
	}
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
	case c.removing && files.version != "":
		return Outdated, "the raptorpack plugin " + files.version + " is installed"
	case c.removing && files.old != "":
		return Outdated, "rex-flow " + files.old + " is installed"
	case c.removing:
		return Absent, ""
	case files.old != "":
		return Outdated, "rex-flow is now raptorpack"
	case files.version == "":
		return Absent, ""
	case versionLess(files.version, claudePluginVersion):
		return Outdated, fmt.Sprintf("the raptorpack plugin %s is installed, and this version of raptorpack installs %s", files.version, claudePluginVersion)
	}
	return Current, ""
}

// claudeCommands returns the arguments of each `claude` that Apply runs.
func (it Item) claudeCommands() [][]string {
	c := it.claude
	state, _ := it.claudeState()
	files, _ := c.read()
	if state == Unavailable || state == Absent && c.removing || c.missing() != "" {
		return nil
	}
	var commands [][]string
	if files.old != "" {
		commands = append(commands, []string{"plugin", "uninstall", claudeOldPluginID})
	}
	switch {
	case c.removing && files.version != "":
		return append(commands, []string{"plugin", "uninstall", claudePluginID})
	case c.removing || files.version != "" && !versionLess(files.version, claudePluginVersion):
		return commands
	}
	// A marketplace that is there may be an old copy.
	if files.marketplace {
		commands = append(commands, []string{"plugin", "marketplace", "update", claudeMarketplace})
	} else {
		commands = append(commands, []string{"plugin", "marketplace", "add", claudeMarketplaceSource})
	}
	verb := "install"
	if files.version != "" {
		verb = "update"
	}
	return append(commands, []string{"plugin", verb, claudePluginID})
}

func (it Item) claudeShow() []string {
	var lines []string
	for _, args := range it.claudeCommands() {
		lines = append(lines, "Run claude "+strings.Join(args, " "))
	}
	lines = append(lines, it.claudeMoveShow()...)
	if reason := it.claude.missing(); len(lines) == 0 && reason != "" {
		lines = append(lines, fmt.Sprintf("Since %s, the raptorpack plugin stays in Claude Code as it is.", reason))
	}
	if len(lines) == 0 {
		lines = append(lines, "Only raptorpack's own list changes: "+it.record.path)
	}
	return lines
}

func (it Item) claudeApply() error {
	// Taken before claude runs, since its uninstall may drop rex-flow's options.
	// Settings that can't be read are left to the user, as the preview says.
	options, _ := it.claudeOptionsToMove()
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
		return errors.New("claude ran without an error, but the raptorpack plugin isn't installed")
	case versionLess(files.version, claudePluginVersion):
		return fmt.Errorf("the raptorpack plugin %s is installed, since the marketplace %s doesn't have %s yet", files.version, claudeMarketplace, claudePluginVersion)
	}
	if !slices.Contains(r.Programs, it.ID) {
		r.Programs = append(r.Programs, it.ID)
	}
	if err := r.save(); err != nil || options == nil {
		return err
	}
	return it.claudeMoveOptions(options)
}

func (it Item) claudeSettings() (File, error) {
	return ReadFile(it.home, filepath.Join(it.claude.folder, "settings.json"))
}

// claudeOptions returns the options of the plugin with that ID in Claude's
// settings, or nil.
func claudeOptions(f File, id string) (json.RawMessage, error) {
	if len(bytes.Trim(f.Data, jsonSpace)) == 0 {
		return nil, nil
	}
	root, err := jsonParse(f.Data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	path := []string{claudeConfigs, id}
	if nodes := jsonWalk(root, path); len(nodes) == len(path)+1 {
		return nodes[len(path)].text(f.Data), nil
	}
	return nil, nil
}

// claudeOptionsToMove returns rex-flow's options when raptorpack has none yet.
// rex-flow may be gone already, after a run that failed later.
func (it Item) claudeOptionsToMove() (json.RawMessage, error) {
	if it.claude.removing {
		return nil, nil
	}
	f, err := it.claudeSettings()
	if err != nil {
		return nil, err
	}
	if ours, err := claudeOptions(f, claudePluginID); err != nil || ours != nil {
		return nil, err
	}
	return claudeOptions(f, claudeOldPluginID)
}

// claudeMoveShow shows the options' move, without their values.
func (it Item) claudeMoveShow() []string {
	from, to := jsonName([]string{claudeConfigs, claudeOldPluginID}), jsonName([]string{claudeConfigs, claudePluginID})
	options, err := it.claudeOptionsToMove()
	if files, _ := it.claude.read(); err != nil && files.old != "" {
		return []string{fmt.Sprintf("Leave Claude's settings as they are, since %s. Move %s to %s there yourself.", err, from, to)}
	}
	f, readErr := it.claudeSettings()
	if err != nil || readErr != nil || options == nil {
		return nil
	}
	if f.Link != "" {
		return []string{fmt.Sprintf("Leave %s as it is, since it is a link to %s. Move %s to %s there yourself.", f.Path, f.Link, from, to)}
	}
	lines := []string{"Change " + f.Path, "- " + from, "+ " + to}
	if it.claudeBackup(f) {
		lines = append(lines, "The file as it is now is kept as "+f.Path+backupSuffix)
	}
	return lines
}

// claudeBackup tells whether a backup of Claude's settings is made: as for any
// shared file, only when setup has none yet.
func (it Item) claudeBackup(f File) bool {
	if _, recorded := it.record.Files[f.Path]; recorded || !f.Exists {
		return false
	}
	_, err := os.Lstat(f.Path + backupSuffix)
	return errors.Is(err, fs.ErrNotExist)
}

// claudeMoveOptions puts options under raptorpack's ID, and takes rex-flow's
// out, unless the settings are a link or raptorpack has options by now.
func (it Item) claudeMoveOptions(options json.RawMessage) error {
	f, err := it.claudeSettings()
	if err != nil || f.Link != "" {
		return err
	}
	if ours, err := claudeOptions(f, claudePluginID); err != nil || ours != nil {
		return err
	}
	out, _, err := jsonAdd(f.Data, jsonEntry{Path: []string{claudeConfigs, claudePluginID}, Value: options})
	if err != nil {
		return fmt.Errorf("%s: %w", f.Path, err)
	}
	old, err := claudeOptions(File{Path: f.Path, Data: out}, claudeOldPluginID)
	if err == nil && old != nil {
		out, err = jsonRemove(out, jsonEntry{Path: []string{claudeConfigs, claudeOldPluginID}, Value: old}, nil)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", f.Path, err)
	}
	return f.Write(out, it.claudeBackup(f))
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

// readFiles reads the files that `claude plugin` keeps, as plugins/raptorpack-skill-eval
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
	for id, version := range map[string]*string{claudePluginID: &files.version, claudeOldPluginID: &files.old} {
		for _, p := range installed.Plugins[id] {
			if p.Scope == "user" {
				*version = cmp.Or(p.Version, "unknown")
			}
		}
	}
	var marketplaces map[string]json.RawMessage
	if err := readJSON(filepath.Join(c.folder, "plugins", "known_marketplaces.json"), &marketplaces); err != nil {
		return files, err
	}
	_, files.marketplace = marketplaces[claudeMarketplace]
	_, files.oldMarketplace = marketplaces[claudeOldMarketplace]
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
