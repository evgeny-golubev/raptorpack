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

	"github.com/evgeny-golubev/raptorpack"
	"github.com/evgeny-golubev/raptorpack/internal/files"
)

const (
	claudeMarketplace = "raptorpack"
	claudePluginID    = "raptorpack@" + claudeMarketplace
	// The version in plugins/raptorpack/.claude-plugin/plugin.json.
	claudePluginVersion = "1.2.0"
	claudeTimeout       = 5 * time.Minute
	// Up to 2.0.0-beta.3 the marketplace was rex-extensions, with rex-flow in it.
	claudeOldMarketplace = "rex-extensions"
	claudeOldPluginID    = "rex-flow@" + claudeOldMarketplace
	claudeConfigs        = "pluginConfigs" // a plugin's options, by its ID, in settings.json
)

// claudeRenamed are the plugins of the old marketplace, by their old and new IDs.
var claudeRenamed = []struct{ old, new string }{
	{claudeOldPluginID, claudePluginID},
	{"rex-sidecar-task-list@" + claudeOldMarketplace, "raptorpack-task-list@" + claudeMarketplace},
	{"rex-skill-eval@" + claudeOldMarketplace, "raptorpack-skill-eval@" + claudeMarketplace},
}

// claudePluginFiles is replaced in tests.
var claudePluginFiles = raptorpack.PluginFiles

// claudePlugin is the raptorpack plugin, which `claude plugin` installs from the
// marketplace in the binary, once setup wrote that to a folder. installed.json
// lists it from when setup starts to install it or has updated it, and only then
// uninstall removes it. Setup replaces the old marketplace, with its plugins and their options.
type claudePlugin struct {
	folder   string // Claude's, with plugins/ in it
	market   string // the marketplace's, which setup writes
	saved    string // the claudeCarry of a run until it ends, in raptorpack's state
	removing bool
	missing  func() string
	read     func() (claudeFiles, error)
}

// claudeCarry is what setup carries over from the old marketplace: the options
// to write under each new ID, and the new IDs to install. A run saves it before
// claude runs, so that one that fails after the old marketplace is gone loses
// nothing, and deletes it at the end.
type claudeCarry struct {
	Options map[string]json.RawMessage `json:",omitempty"`
	Install []string                   `json:",omitempty"`
}

// claudeFiles is what Claude Code's own files say: the user-scope version of
// each plugin by its ID, whether the marketplace is known from our folder, and
// the plugins from it beside the user's raptorpack. With problem a marketplace
// of that name comes from elsewhere. With oldProblem the old marketplace is
// known, but setup leaves it, and the user has to replace it by hand.
type claudeFiles struct {
	installed   map[string]string
	marketplace bool
	others      []string
	problem     string
	old         bool
	oldProblem  string
}

func claudePluginItem(env Env) Item {
	it := Item{
		ID: idClaudePlugin, Title: "Claude Code plugin",
		Note: "Restart each Claude Code that runs, or run `/reload-plugins` in it.",
		// 1.x users installed it themselves, and it stays theirs.
		byHand: true,
	}
	if env.Paths.Moved() {
		it.unavailable = notInTrial
	}
	folder := filepath.Join(env.Paths.Home, ".claude")
	if moved := env.Getenv("CLAUDE_CONFIG_DIR"); moved != "" {
		folder = moved
	}
	c := &claudePlugin{
		folder:  folder,
		market:  env.Paths.ClaudePlugins(),
		saved:   filepath.Join(env.Paths.State, "claude-plugin-options.json"),
		missing: sync.OnceValue(func() string { return notInstalled(env, "claude") }),
	}
	c.read = sync.OnceValues(c.readFiles)
	it.claude = c
	return it
}

// claudeState is the state of the plugin, or as a removal, of what uninstall
// would take out.
func (it Item) claudeState() (State, string) {
	c := it.claude
	if it.unavailable != nil {
		return Unavailable, it.unavailable()
	}
	if c.removing && !it.recorded() {
		return Absent, ""
	}
	if reason := c.missing(); reason != "" && c.removing {
		return Outdated, reason // only the list loses it
	} else if reason != "" {
		return Unavailable, reason
	}
	files, err := c.read()
	version, old := files.installed[claudePluginID], files.installed[claudeOldPluginID]
	switch {
	case err != nil:
		return Unavailable, err.Error()
	case c.removing && version != "":
		return Outdated, "the RaptorPack plugin " + version + " is installed"
	case c.removing && old != "": // as 2.0.0-beta.3 installed and listed it
		return Outdated, "rex-flow " + old + " is installed"
	case c.removing && files.marketplace && len(files.others) == 0:
		return Outdated, "the marketplace " + claudeMarketplace + " is there"
	case c.removing:
		return Absent, ""
	case files.problem != "":
		return Unavailable, files.problem
	case files.oldProblem != "":
		return Unavailable, files.oldProblem
	case files.old && old != "":
		return Outdated, "rex-flow is now raptorpack"
	case files.old:
		return Outdated, "the marketplace " + claudeOldMarketplace + " is now " + claudeMarketplace
	case c.hasSaved():
		return Outdated, "a run that failed left the old marketplace's plugins to carry over"
	case version == "":
		return Absent, ""
	case versionLess(version, claudePluginVersion):
		return Outdated, fmt.Sprintf("the RaptorPack plugin %s is installed, and this version of RaptorPack installs %s", version, claudePluginVersion)
	case files.marketplace && !c.folderCurrent():
		return Outdated, c.market + " isn't as this version of RaptorPack writes it"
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
	version := files.installed[claudePluginID]
	var commands [][]string
	if c.removing {
		if files.installed[claudeOldPluginID] != "" {
			commands = append(commands, []string{"plugin", "uninstall", claudeOldPluginID})
		}
		if version != "" {
			commands = append(commands, []string{"plugin", "uninstall", claudePluginID})
		}
		if files.marketplace && len(files.others) == 0 {
			commands = append(commands, []string{"plugin", "marketplace", "remove", claudeMarketplace})
		}
		return commands
	}
	var installs [][]string
	switch {
	case version == "":
		installs = append(installs, []string{"plugin", "install", claudePluginID})
	case versionLess(version, claudePluginVersion):
		installs = append(installs, []string{"plugin", "update", claudePluginID})
	}
	carry, _, _ := it.claudeCarry()
	if files.old {
		// Removing it uninstalls its plugins, which come back under their new names.
		commands = append(commands, []string{"plugin", "marketplace", "remove", claudeOldMarketplace})
	}
	for _, id := range carry.Install {
		if files.installed[id] == "" {
			installs = append(installs, []string{"plugin", "install", id})
		}
	}
	switch {
	case files.marketplace && (len(installs) > 0 || !c.folderCurrent()):
		commands = append(commands, []string{"plugin", "marketplace", "update", claudeMarketplace})
	case len(installs) > 0:
		commands = append(commands, []string{"plugin", "marketplace", "add", c.market})
	}
	return append(commands, installs...)
}

// claudeReadsFolder tells whether claude reads our folder with args, so that it
// has to be written first.
func claudeReadsFolder(args []string) bool {
	return args[1] == "marketplace" && args[2] != "remove"
}

func (it Item) claudeShow() []string {
	c := it.claude
	files, _ := c.read()
	reason := c.missing()
	var lines []string
	if !c.removing && files.old && reason == "" {
		lines = append(lines, claudeRenamedNote(files))
	}
	for _, args := range it.claudeCommands() {
		if claudeReadsFolder(args) {
			lines = append(lines, "Write the plugins to "+c.market)
		}
		lines = append(lines, "Run claude "+strings.Join(args, " "))
	}
	lines = append(lines, it.claudeMoveShow()...)
	if len(lines) == 0 && reason != "" {
		lines = append(lines, fmt.Sprintf("Since %s, the RaptorPack plugin stays in Claude Code as it is.", reason))
	}
	switch {
	case !c.removing:
	case files.marketplace && reason != "":
		lines = append(lines, "Its marketplace stays too: "+c.market)
	case files.marketplace && len(files.others) > 0:
		lines = append(lines, fmt.Sprintf("The marketplace %s and its folder %s stay, since these plugins come from it: %s. "+
			"Once they are uninstalled, run `claude plugin marketplace remove %s` and delete the folder.",
			claudeMarketplace, c.market, strings.Join(files.others, ", "), claudeMarketplace))
	case c.hasFolder():
		lines = append(lines, "Delete "+c.market+" with all that is in it")
	}
	if len(lines) == 0 {
		lines = append(lines, "Only RaptorPack's own list changes: "+it.record.path)
	}
	return lines
}

func claudeRenamedNote(files claudeFiles) string {
	note := fmt.Sprintf("The marketplace %s is now %s.", claudeOldMarketplace, claudeMarketplace)
	var back []string
	for _, r := range claudeRenamed {
		if files.installed[r.old] != "" {
			old, _, _ := strings.Cut(r.old, "@")
			name, _, _ := strings.Cut(r.new, "@")
			back = append(back, old+" as "+name)
		}
	}
	if len(back) > 0 {
		note += " Removing it uninstalls its plugins, and they come back under their new names: " + strings.Join(back, ", ") + "."
	}
	return note
}

func (it Item) claudeApply() error {
	c := it.claude
	if c.removing {
		if err := claudeRunAll(it.claudeCommands()); err != nil {
			return err
		}
		files, err := c.readFiles()
		if err != nil {
			return err
		}
		if !files.marketplace {
			if err := c.removeFolder(); err != nil {
				return err
			}
		}
		r := it.record
		r.Programs = slices.DeleteFunc(r.Programs, func(id string) bool { return id == it.ID })
		return r.save()
	}
	// Taken before claude runs, since removing the old marketplace drops its
	// plugins and their options. Settings that can't be changed are left to the
	// user, as the preview says.
	before, _ := c.read()
	carry, f, err := it.claudeCarry()
	writable := err == nil && f.Link == ""
	if !writable {
		carry.Options = nil
	}
	if before.old || len(carry.Options)+len(carry.Install) > 0 {
		if err := c.save(carry); err != nil {
			return err
		}
	}
	// The backup holds the options too.
	if len(carry.Options) > 0 && it.claudeBackup(f) {
		if err := f.backUp(); err != nil {
			return err
		}
	}
	for _, args := range it.claudeCommands() {
		if claudeReadsFolder(args) {
			// Listed before claude installs it, so that uninstall finds what a
			// crash leaves. One that the user installed is listed once it's updated.
			if before.installed[claudePluginID] == "" {
				if err := it.claudeList(); err != nil {
					return err
				}
			}
			if err := c.writeFolder(); err != nil {
				return err
			}
		}
		if err := claudeRun(args); err != nil {
			return err
		}
	}
	files, err := c.readFiles()
	if err != nil {
		return err
	}
	if version := files.installed[claudePluginID]; versionLess(version, claudePluginVersion) {
		return fmt.Errorf("claude ran without an error, but the RaptorPack plugin %s isn't installed, only %q", claudePluginVersion, version)
	}
	if err := it.claudeList(); err != nil {
		return err
	}
	if len(carry.Options) > 0 {
		if err := it.claudeWriteOptions(carry.Options); err != nil {
			return err
		}
	}
	if err := fileRemove(c.saved); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// claudeList adds the item to installed.json.
func (it Item) claudeList() error {
	r := it.record
	if slices.Contains(r.Programs, it.ID) {
		return nil
	}
	r.Programs = append(r.Programs, it.ID)
	return r.save()
}

// What a crash of writeFolder can leave beside the marketplace's folder.
func (c *claudePlugin) unfinished() (next, last string) {
	return c.market + ".new", c.market + ".old"
}

// writeFolder replaces the marketplace's folder by a whole new one. After a
// crash the next run does it again.
func (c *claudePlugin) writeFolder() error {
	next, last := c.unfinished()
	crashPoint()
	if err := os.RemoveAll(next); err != nil {
		return err
	}
	for path, data := range claudePluginFiles() {
		path = filepath.Join(next, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if bytes.HasPrefix(data, []byte("#!")) {
			mode = 0o755
		}
		if err := os.WriteFile(path, data, mode); err != nil {
			return err
		}
	}
	crashPoint()
	if err := os.RemoveAll(last); err != nil {
		return err
	}
	if err := fileRename(c.market, last); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := fileRename(next, c.market); err != nil {
		return err
	}
	crashPoint()
	return os.RemoveAll(last)
}

// folderCurrent tells whether the marketplace's folder has the files of this
// binary, and no run stopped while it wrote them.
func (c *claudePlugin) folderCurrent() bool {
	next, last := c.unfinished()
	for _, path := range []string{next, last} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	for path, want := range claudePluginFiles() {
		if data, err := os.ReadFile(filepath.Join(c.market, path)); err != nil || !bytes.Equal(data, want) {
			return false
		}
	}
	return true
}

func (c *claudePlugin) hasFolder() bool {
	next, last := c.unfinished()
	return slices.ContainsFunc([]string{c.market, next, last}, func(path string) bool {
		_, err := os.Lstat(path)
		return err == nil
	})
}

func (c *claudePlugin) removeFolder() error {
	next, last := c.unfinished()
	for _, path := range []string{next, last, c.market} {
		crashPoint()
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

func claudeRunAll(commands [][]string) error {
	for _, args := range commands {
		if err := claudeRun(args); err != nil {
			return err
		}
	}
	return nil
}

func (c *claudePlugin) hasSaved() bool {
	_, err := os.Stat(c.saved)
	return err == nil
}

func (c *claudePlugin) save(carry claudeCarry) error {
	data, err := json.Marshal(carry)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.saved), 0o700); err != nil {
		return err
	}
	return files.Replace(c.saved, data)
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

// claudeCarry returns what an earlier run saved, and while the old marketplace
// is there, what its plugins in Claude's files add. An ID with options of its
// own gets none. When Claude's settings can't be read, Options is empty.
func (it Item) claudeCarry() (claudeCarry, File, error) {
	var carry claudeCarry
	if err := readJSON(it.claude.saved, &carry); err != nil {
		return claudeCarry{}, File{}, err
	}
	files, _ := it.claude.read()
	for _, r := range claudeRenamed[1:] {
		if files.old && files.installed[r.old] != "" && !slices.Contains(carry.Install, r.new) {
			carry.Install = append(carry.Install, r.new)
		}
	}
	saved := carry.Options
	carry.Options = map[string]json.RawMessage{}
	f, err := it.claudeSettings()
	if err != nil {
		return carry, f, err
	}
	for _, r := range claudeRenamed {
		options, err := claudeOptions(f, r.old)
		if err != nil {
			return carry, f, err
		}
		ours, err := claudeOptions(f, r.new)
		switch {
		case err != nil:
			return carry, f, err
		case ours != nil:
		case saved[r.new] != nil:
			carry.Options[r.new] = saved[r.new]
		case files.old && options != nil:
			carry.Options[r.new] = options
		}
	}
	return carry, f, nil
}

// claudeMoveShow shows the options' move, without their values.
func (it Item) claudeMoveShow() []string {
	if it.claude.removing {
		return nil
	}
	carry, f, err := it.claudeCarry()
	moves := carry.Options
	files, _ := it.claude.read()
	if err == nil && f.Link != "" {
		err = fmt.Errorf("%s is a link to %s", f.Path, f.Link)
	}
	switch {
	case err != nil && (files.old || it.claude.hasSaved()):
		return []string{fmt.Sprintf("Claude's settings stay as they are, since %s. Set the plugins' options again in `/config` once they are installed.", err)}
	case err != nil || len(moves) == 0:
		return nil
	}
	lines := []string{"Change " + f.Path}
	for _, r := range claudeRenamed {
		if moves[r.new] == nil {
			continue
		}
		if old, _ := claudeOptions(f, r.old); old != nil {
			lines = append(lines, "- "+jsonName([]string{claudeConfigs, r.old}))
		}
		lines = append(lines, "+ "+jsonName([]string{claudeConfigs, r.new}))
	}
	if it.claudeBackup(f) {
		lines = append(lines, "The file as it is now, before claude runs, is kept as "+f.Path+backupSuffix)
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

// claudeWriteOptions puts the options under the new IDs that have none by now,
// and takes out those of the old IDs that claude left.
func (it Item) claudeWriteOptions(moves map[string]json.RawMessage) error {
	f, err := it.claudeSettings()
	if err != nil || f.Link != "" {
		return err
	}
	out := f.Data
	for _, r := range claudeRenamed {
		file := File{Path: f.Path, Data: out}
		ours, err := claudeOptions(file, r.new)
		if err != nil {
			return err
		}
		if moves[r.new] != nil && ours == nil {
			if out, _, err = jsonAdd(out, jsonEntry{Path: []string{claudeConfigs, r.new}, Value: moves[r.new]}); err != nil {
				return fmt.Errorf("%s: %w", f.Path, err)
			}
		}
		if old, _ := claudeOptions(File{Path: f.Path, Data: out}, r.old); moves[r.new] != nil && old != nil {
			if out, err = jsonRemove(out, jsonEntry{Path: []string{claudeConfigs, r.old}, Value: old}, nil); err != nil {
				return fmt.Errorf("%s: %w", f.Path, err)
			}
		}
	}
	if bytes.Equal(out, f.Data) {
		return nil
	}
	return f.Write(out, false) // the backup was made before claude ran
}

func claudeRun(args []string) error {
	crashPoint()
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
		Plugins map[string][]struct{ Scope, Version, ProjectPath string }
	}
	if err := readJSON(filepath.Join(c.folder, "plugins", "installed_plugins.json"), &installed); err != nil {
		return files, err
	}
	files.installed = map[string]string{}
	// Removing a marketplace uninstalls its plugins in every scope, and setup only
	// installs those of the old one again for the user.
	var elsewhere, fromOurs []string
	for id, entries := range installed.Plugins {
		_, marketplace, _ := strings.Cut(id, "@")
		for _, p := range entries {
			name := id
			if p.Scope == "user" {
				files.installed[id] = cmp.Or(p.Version, "unknown")
			} else {
				name = fmt.Sprintf("%s in %s (%s scope)", id, cmp.Or(p.ProjectPath, "a project"), p.Scope)
			}
			switch {
			case marketplace == claudeOldMarketplace && p.Scope != "user":
				elsewhere = append(elsewhere, name)
			case marketplace == claudeMarketplace && name != claudePluginID:
				fromOurs = append(fromOurs, name)
			}
		}
	}
	slices.Sort(elsewhere)
	slices.Sort(fromOurs)
	var marketplaces map[string]struct{ Source map[string]json.RawMessage }
	path := filepath.Join(c.folder, "plugins", "known_marketplaces.json")
	if err := readJSON(path, &marketplaces); err != nil {
		return files, err
	}
	if ours, known := marketplaces[claudeMarketplace]; known {
		if files.marketplace = c.isOurs(ours.Source); files.marketplace {
			files.others = fromOurs
		} else {
			source, _ := json.Marshal(ours.Source)
			files.problem = fmt.Sprintf("Claude Code has a marketplace %s from another source, %s", claudeMarketplace, source)
		}
	}
	old, known := marketplaces[claudeOldMarketplace]
	if !known {
		return files, nil
	}
	err := claudeOldSource(old.Source)
	if len(elsewhere) > 0 {
		err = fmt.Errorf("removing it would also uninstall %s", strings.Join(elsewhere, ", "))
	}
	if err != nil {
		files.oldProblem = fmt.Sprintf("setup leaves the marketplace %s as it is, since %s. Replace it yourself: "+
			"`claude plugin marketplace remove %s` uninstalls its plugins in every scope and deletes their options. "+
			"Then run setup again, and install the other plugins you had under their new names, %s, in the same scopes",
			claudeOldMarketplace, err, claudeOldMarketplace, claudeNewNames())
		return files, nil
	}
	files.old = true
	return files, nil
}

// isOurs tells whether a marketplace with that source comes from our folder,
// which claude may know by another name, such as /tmp/x and /private/tmp/x.
func (c *claudePlugin) isOurs(source map[string]json.RawMessage) bool {
	var kind, path string
	if json.Unmarshal(source["source"], &kind) != nil || json.Unmarshal(source["path"], &path) != nil || kind != "directory" {
		return false
	}
	if filepath.Clean(path) == c.market {
		return true
	}
	theirs, err := os.Stat(path)
	if err != nil {
		return false
	}
	ours, err := os.Stat(c.market)
	return err == nil && os.SameFile(theirs, ours)
}

func claudeNewNames() string {
	var names []string
	for _, r := range claudeRenamed {
		names = append(names, r.new)
	}
	return strings.Join(names, ", ")
}

// claudeOldSource returns nil when the old marketplace is ours to replace: it is
// this repository under its old or plain name, without a ref, or a folder whose
// marketplace.json has our name.
func claudeOldSource(raw map[string]json.RawMessage) error {
	fields := map[string]string{}
	for key, value := range raw {
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			return fmt.Errorf("its source's %q isn't a text", key)
		}
		fields[key] = text
	}
	kind, repo, path := fields["source"], fields["repo"], fields["path"]
	switch {
	case kind == "github" && len(fields) == 2 &&
		(strings.EqualFold(repo, "evgeny-golubev/rex-extensions") || strings.EqualFold(repo, "evgeny-golubev/raptorpack")):
		return nil
	case kind == "directory" && len(fields) == 2 && filepath.IsAbs(path):
		var manifest struct{ Name string }
		file := filepath.Join(path, ".claude-plugin", "marketplace.json")
		if err := readJSON(file, &manifest); err != nil {
			return err
		}
		if manifest.Name != claudeMarketplace {
			return fmt.Errorf("%s doesn't name the marketplace %s", file, claudeMarketplace)
		}
		return nil
	}
	text, _ := json.Marshal(fields)
	return fmt.Errorf("it comes from %s, which setup doesn't know as RaptorPack's", text)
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
