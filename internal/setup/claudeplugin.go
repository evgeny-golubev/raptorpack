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
	"reflect"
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
	// In settings.json, by a plugin's ID: its options, and false when it is disabled.
	claudeConfigs = "pluginConfigs"
	claudeEnabled = "enabledPlugins"
)

// claudeKnown are the marketplace's plugins, with the names that they had in 1.x.
// RaptorPack 3's marketplace has those too, and is also called raptorpack.
var claudeKnown = []claudeName{
	{claudePluginID, "rex-flow"},
	{"raptorpack-task-list@" + claudeMarketplace, "rex-sidecar-task-list"},
	{"raptorpack-skill-eval@" + claudeMarketplace, "rex-skill-eval"},
}

type claudeName struct{ id, was string }

// old returns the plugin's IDs from before it was renamed.
func (n claudeName) old() []string {
	return []string{n.was + "@" + claudeMarketplace, n.was + "@" + claudeOldMarketplace}
}

// from returns the IDs that the plugin has in the marketplaces that setup is
// about to remove, the one that counts most first.
func (n claudeName) from(files claudeFiles) (ids []string) {
	if files.theirs != "" {
		ids = append(ids, n.id, n.old()[0])
	}
	if files.old {
		ids = append(ids, n.old()[1])
	}
	return ids
}

// claudePluginFiles is replaced in tests.
var claudePluginFiles = raptorpack.PluginFiles

// claudePlugin is the raptorpack plugin, which `claude plugin` installs from the
// marketplace in the binary, once setup wrote that to a folder. installed.json
// lists it from when setup starts to install it or has updated it, and only then
// uninstall removes it. Setup replaces the old marketplace and one of our name from
// another known source, and carries over their plugins with their options.
type claudePlugin struct {
	folder   string // Claude's, with plugins/ in it
	recorded string // the record's ClaudeFolder
	market   string // the marketplace's, which setup writes
	saved    string // the claudeCarry of a run until it ends, in raptorpack's state
	removing bool
	missing  func() string
	read     func() (claudeFiles, error)
}

// claudeCarry is what setup carries over from the marketplaces that it removes, by
// the IDs that the plugins get: the options to write, the plugins to install and
// those to disable. A run saves it before claude runs, so that one that fails after
// a marketplace is gone loses nothing, and deletes it at the end.
type claudeCarry struct {
	Options  map[string]json.RawMessage `json:",omitempty"`
	Install  []string                   `json:",omitempty"`
	Disabled []string                   `json:",omitempty"`
}

// claudeFiles is what Claude Code's own files say: the user-scope version of
// each plugin by its ID, whether the marketplace is known from our folder, and
// the plugins from it beside the user's raptorpack. theirs is the source of another
// marketplace of that name, as `claude plugin marketplace add` takes it. With
// problem there is such a marketplace, and with oldProblem the old one, that setup
// leaves, so the user has to replace it by hand.
type claudeFiles struct {
	installed   map[string]string
	marketplace bool
	others      []string
	theirs      string
	problem     string
	old         bool
	oldProblem  string
}

// another tells whether Claude Code has a marketplace of our name that isn't ours.
func (f claudeFiles) another() bool { return f.theirs != "" || f.problem != "" }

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
	folder := claudeDefaultFolder(env.Paths.Home)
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

func claudeDefaultFolder(home string) string { return filepath.Join(home, ".claude") }

// elsewhere tells whether setup installed the plugin in another folder than this
// shell's.
func (c *claudePlugin) elsewhere() bool {
	if c.recorded == "" || c.recorded == c.folder {
		return false
	}
	recorded, err := os.Stat(c.recorded)
	return err != nil || !sameFile(c.folder, recorded)
}

// claudeElsewhereText names that folder, and what to set.
func (it Item) claudeElsewhereText() string {
	c := it.claude
	set := "set CLAUDE_CONFIG_DIR=" + c.recorded
	if c.recorded == claudeDefaultFolder(it.home) {
		set = "unset CLAUDE_CONFIG_DIR"
	}
	return fmt.Sprintf("RaptorPack's plugins are in %s, but Claude Code's folder in this shell is %s. To change them, %s", c.recorded, c.folder, set)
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
	if c.elsewhere() && (it.recorded() || c.hasFolder()) {
		return Unavailable, it.claudeElsewhereText()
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
	case c.removing && it.record.Marketplace != "" && files.another():
		// Setup stopped before it removed that one, or uninstall or the user put it back.
		return Absent, ""
	case c.removing && version != "":
		return Outdated, "the RaptorPack plugin " + version + " is installed"
	case c.removing && old != "": // as 2.0.0-beta.3 installed and listed it
		return Outdated, "rex-flow " + old + " is installed"
	case c.removing && files.marketplace && len(files.others) == 0:
		return Outdated, "the marketplace " + claudeMarketplace + " is there"
	case c.removing && len(files.others) == 0 && it.claudeEarlier() != "":
		return Outdated, "the earlier marketplace " + claudeMarketplace + " isn't back"
	case c.removing:
		return Absent, ""
	case files.problem != "":
		return Unavailable, files.problem
	case files.oldProblem != "":
		return Unavailable, files.oldProblem
	}
	if err := it.claudeStuck(files); err != nil {
		return Unavailable, err.Error()
	}
	switch {
	case files.old && old != "":
		return Outdated, "rex-flow is now raptorpack"
	case files.old:
		return Outdated, "the marketplace " + claudeOldMarketplace + " is now " + claudeMarketplace
	case files.theirs != "":
		return Outdated, fmt.Sprintf("the marketplace %s comes from %s, not from this RaptorPack", claudeMarketplace, files.theirs)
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

// claudeStuck returns why the options of the plugins that claude is about to
// uninstall, or that an earlier run saved, couldn't be put back.
func (it Item) claudeStuck(files claudeFiles) error {
	var saved claudeCarry
	if err := readJSON(it.claude.saved, &saved); err != nil {
		return err
	}
	if files.theirs == "" && len(saved.Options) == 0 {
		return nil
	}
	carry, f, err := it.claudeCarry()
	if err == nil && f.Link != "" && len(carry.Options) > 0 {
		err = fmt.Errorf("%s is a link to %s", f.Path, f.Link)
	}
	switch {
	case err == nil:
		return nil
	case files.theirs != "":
		return errors.New(claudeByHand(claudeMarketplace, fmt.Errorf("its plugins' options couldn't be put back: %w", err)))
	}
	return fmt.Errorf("the plugins' options that an earlier run saved in %s can't be put back: %w", it.claude.saved, err)
}

// claudeEarlier returns the source of the marketplace that ours replaced, unless
// that is a folder without it by now.
func (it Item) claudeEarlier() string {
	source := it.record.Marketplace
	if filepath.IsAbs(source) && claudeCheckFolder(source) != nil {
		return ""
	}
	return source
}

// claudeIsV3 tells whether the listed plugin is RaptorPack 3's by now, though 2.0
// listed it.
func (it Item) claudeIsV3() bool { return it.recorded() && it.claudeFromV3() }

// claudeFromV3 tells whether RaptorPack 3 installed the plugin, and setup never put its
// own marketplace in the place of the other one. It counts as RaptorPack 3's too when
// that one's list can't be read.
func (it Item) claudeFromV3() bool {
	if it.claude == nil || it.record.Marketplace != "" || it.record.ClaudeFolder != "" {
		return false
	}
	files, err := it.claude.read()
	if err != nil || files.marketplace || !files.another() && files.installed[claudePluginID] == "" {
		return false
	}
	v3, err := readV3List(it.home)
	_, listed := v3.Items[it.ID]["claude plugin "+claudePluginID]
	return listed || err != nil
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
		if source := it.claudeEarlier(); source != "" && len(files.others) == 0 {
			commands = append(commands, []string{"plugin", "marketplace", "add", source})
		}
		return commands
	}
	if files.theirs != "" {
		version = "" // removing it uninstalls its plugins
	}
	var installs [][]string
	switch {
	case version == "":
		installs = append(installs, []string{"plugin", "install", claudePluginID})
	case versionLess(version, claudePluginVersion):
		installs = append(installs, []string{"plugin", "update", claudePluginID})
	}
	carry, f, _ := it.claudeCarry()
	if files.old {
		// Removing it uninstalls its plugins, which come back under their new names.
		commands = append(commands, []string{"plugin", "marketplace", "remove", claudeOldMarketplace})
	}
	if files.theirs != "" {
		commands = append(commands, []string{"plugin", "marketplace", "remove", claudeMarketplace})
	}
	for _, id := range carry.Install {
		if files.installed[id] == "" || files.theirs != "" {
			installs = append(installs, []string{"plugin", "install", id})
		}
	}
	var disables [][]string
	for _, id := range carry.Disabled {
		// Installing a plugin enables it.
		if enabled, _ := claudeSetting(f, claudeEnabled, id); files.theirs != "" || string(enabled) != "false" {
			disables = append(disables, []string{"plugin", "disable", id})
		}
	}
	switch {
	case files.marketplace && (len(installs) > 0 || !c.folderCurrent()):
		commands = append(commands, []string{"plugin", "marketplace", "update", claudeMarketplace})
	case len(installs) > 0:
		commands = append(commands, []string{"plugin", "marketplace", "add", c.market})
	}
	return slices.Concat(commands, installs, disables)
}

// readsFolder tells whether claude reads our folder with args, so that it has to
// be written first.
func (c *claudePlugin) readsFolder(args []string) bool {
	return args[1] == "marketplace" && (args[2] == "update" || args[2] == "add" && args[3] == c.market)
}

func (it Item) claudeShow() []string {
	c := it.claude
	files, _ := c.read()
	reason := c.missing()
	var lines []string
	if !c.removing && files.old && reason == "" {
		lines = append(lines, claudeRenamedNote(files))
	}
	if !c.removing && files.theirs != "" && reason == "" {
		lines = append(lines, claudeReplacedNote(files))
	}
	for _, args := range it.claudeCommands() {
		if c.readsFolder(args) {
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
	if source := it.record.Marketplace; c.removing && source != "" && !files.another() {
		switch {
		case it.claudeEarlier() == "":
			lines = append(lines, fmt.Sprintf("Before setup, the marketplace %s came from %s. It isn't there any more, so it doesn't come back.", claudeMarketplace, source))
		case reason != "" || len(files.others) > 0:
			lines = append(lines, fmt.Sprintf("Before setup, the marketplace %s came from %s. To have that one back, remove RaptorPack's and run `claude plugin marketplace add %s`.",
				claudeMarketplace, source, source))
		}
	}
	if c.removing && c.hasSaved() {
		lines = append(lines, fmt.Sprintf("A run that failed left plugins or their options to put back. They stay saved in %s, and `%s` puts them back.", c.saved, setupOnly(it)))
	}
	if len(lines) == 0 {
		lines = append(lines, "Only RaptorPack's own list changes: "+it.record.path)
	}
	return lines
}

func claudeRenamedNote(files claudeFiles) string {
	note := fmt.Sprintf("The marketplace %s is now %s.", claudeOldMarketplace, claudeMarketplace)
	var back []string
	for _, n := range claudeKnown {
		if files.installed[n.old()[1]] != "" {
			back = append(back, n.was+" as "+pluginName(n.id))
		}
	}
	if len(back) > 0 {
		note += " Removing it uninstalls its plugins, and they come back under their new names: " + strings.Join(back, ", ") + "."
	}
	return note
}

func claudeReplacedNote(files claudeFiles) string {
	note := fmt.Sprintf("The marketplace %s comes from %s. RaptorPack's own takes its place, and uninstall puts it back.", claudeMarketplace, files.theirs)
	var back []string
	for _, n := range claudeKnown {
		if files.installed[n.id] != "" {
			back = append(back, pluginName(n.id))
		} else if files.installed[n.old()[0]] != "" {
			back = append(back, n.was+" as "+pluginName(n.id))
		}
	}
	if len(back) > 0 {
		note += " Removing it uninstalls its plugins, and they come back with their options: " + strings.Join(back, ", ") + "."
	}
	return note
}

func pluginName(id string) string {
	name, _, _ := strings.Cut(id, "@")
	return name
}

func (it Item) claudeApply() error {
	c := it.claude
	if c.removing {
		var notBack error
		for _, args := range it.claudeCommands() {
			err := claudeRun(args)
			if err != nil && args[2] == "add" {
				// The rest is done, and trying again may never help.
				notBack = fmt.Errorf("the earlier marketplace isn't back: %w. Run `claude %s` yourself", err, strings.Join(args, " "))
			} else if err != nil {
				return err
			}
		}
		files, err := c.readFiles()
		if err != nil {
			return err
		}
		if !files.marketplace {
			if err := c.removeFolder(); err != nil {
				return err
			}
			it.record.ClaudeFolder = ""
		}
		r := it.record
		r.Programs = slices.DeleteFunc(r.Programs, func(id string) bool { return id == it.ID })
		r.Marketplace = ""
		return errors.Join(r.save(), notBack)
	}
	// Taken before claude runs, since removing a marketplace drops its plugins and
	// their options. Settings that can't be changed are left to the
	// user, as the preview says.
	before, _ := c.read()
	if before.theirs != "" {
		// A plugin that came since then would be lost.
		if now, err := c.readFiles(); err != nil || !reflect.DeepEqual(now, before) {
			return errors.Join(fmt.Errorf("%s: %w", filepath.Join(c.folder, "plugins"), ErrChanged), err)
		}
	}
	carry, f, err := it.claudeCarry()
	writable := err == nil && f.Link == ""
	if !writable {
		carry.Options = nil
	}
	if before.old || before.theirs != "" || len(carry.Options)+len(carry.Install)+len(carry.Disabled) > 0 {
		if err := c.save(carry); err != nil {
			return err
		}
	}
	if before.theirs != "" {
		it.record.Marketplace = before.theirs
		if err := it.claudeList(); err != nil {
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
		if c.readsFolder(args) {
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
	r.ClaudeFolder = it.claude.folder
	if !slices.Contains(r.Programs, it.ID) {
		r.Programs = append(r.Programs, it.ID)
	}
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

// claudeSetting returns what Claude's settings have under key for the plugin with
// that ID, or nil.
func claudeSetting(f File, key, id string) (json.RawMessage, error) {
	if len(bytes.Trim(f.Data, jsonSpace)) == 0 {
		return nil, nil
	}
	root, err := jsonParse(f.Data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	path := []string{key, id}
	if nodes := jsonWalk(root, path); len(nodes) == len(path)+1 {
		return nodes[len(path)].text(f.Data), nil
	}
	return nil, nil
}

// claudeCarry returns what an earlier run saved, and what the plugins of the
// marketplaces that setup is about to remove add. What Claude's files say now wins,
// but a removal that failed halfway may have dropped it there. An ID that stays and
// has options gets none.
func (it Item) claudeCarry() (claudeCarry, File, error) {
	var carry claudeCarry
	if err := readJSON(it.claude.saved, &carry); err != nil {
		return claudeCarry{}, File{}, err
	}
	files, _ := it.claude.read()
	for _, n := range claudeKnown[1:] {
		installed := slices.ContainsFunc(n.from(files), func(id string) bool { return files.installed[id] != "" })
		if installed && !slices.Contains(carry.Install, n.id) {
			carry.Install = append(carry.Install, n.id)
		}
	}
	f, err := it.claudeSettings()
	if err != nil {
		return carry, f, err
	}
	options := map[string]json.RawMessage{}
	for _, n := range claudeKnown {
		ours, err := claudeSetting(f, claudeConfigs, n.id)
		if err != nil {
			return carry, f, err
		}
		if ours != nil && files.theirs == "" {
			continue
		}
		for _, id := range n.from(files) {
			if theirs, _ := claudeSetting(f, claudeConfigs, id); theirs != nil {
				options[n.id] = theirs
				break
			}
		}
		if options[n.id] == nil && carry.Options[n.id] != nil {
			options[n.id] = carry.Options[n.id]
		}
	}
	carry.Options = options
	for _, n := range claudeKnown {
		for _, id := range n.from(files) {
			if files.installed[id] == "" {
				continue
			}
			if enabled, _ := claudeSetting(f, claudeEnabled, id); enabled != nil {
				carry.Disabled = slices.DeleteFunc(carry.Disabled, func(id string) bool { return id == n.id })
				if string(enabled) == "false" {
					carry.Disabled = append(carry.Disabled, n.id)
				}
			}
			break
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
	for _, n := range claudeKnown {
		if moves[n.id] == nil {
			continue
		}
		for _, id := range n.old() {
			if old, _ := claudeSetting(f, claudeConfigs, id); old != nil {
				lines = append(lines, "- "+jsonName([]string{claudeConfigs, id}))
			}
		}
		lines = append(lines, "+ "+jsonName([]string{claudeConfigs, n.id}))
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
	if err == nil && f.Link != "" {
		err = fmt.Errorf("%s is a link to %s", f.Path, f.Link)
	}
	if err == nil {
		err = f.removeLeftovers()
	}
	if err != nil {
		return err
	}
	out := f.Data
	for _, n := range claudeKnown {
		if moves[n.id] == nil {
			continue
		}
		ours, err := claudeSetting(File{Path: f.Path, Data: out}, claudeConfigs, n.id)
		if err != nil {
			return err
		}
		if ours == nil {
			if out, _, err = jsonAdd(out, jsonEntry{Path: []string{claudeConfigs, n.id}, Value: moves[n.id]}); err != nil {
				return fmt.Errorf("%s: %w", f.Path, err)
			}
		}
		for _, id := range n.old() {
			old, _ := claudeSetting(File{Path: f.Path, Data: out}, claudeConfigs, id)
			if old == nil {
				continue
			}
			if out, err = jsonRemove(out, jsonEntry{Path: []string{claudeConfigs, id}, Value: old}, nil); err != nil {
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
	// installs those that it knows again, for the user.
	elsewhere := map[string][]string{}
	var fromOurs, unknown []string
	for id, entries := range installed.Plugins {
		_, marketplace, _ := strings.Cut(id, "@")
		for _, p := range entries {
			name := id
			if p.Scope == "user" {
				files.installed[id] = cmp.Or(p.Version, "unknown")
			} else {
				name = fmt.Sprintf("%s in %s (%s scope)", id, cmp.Or(p.ProjectPath, "a project"), p.Scope)
				elsewhere[marketplace] = append(elsewhere[marketplace], name)
			}
			if marketplace == claudeMarketplace && name != claudePluginID {
				fromOurs = append(fromOurs, name)
			}
			if marketplace == claudeMarketplace && !slices.ContainsFunc(claudeKnown, func(n claudeName) bool { return id == n.id || id == n.old()[0] }) {
				unknown = append(unknown, id)
			}
		}
	}
	slices.Sort(fromOurs)
	slices.Sort(unknown)
	var marketplaces map[string]struct{ Source map[string]json.RawMessage }
	path := filepath.Join(c.folder, "plugins", "known_marketplaces.json")
	if err := readJSON(path, &marketplaces); err != nil {
		return files, err
	}
	if ours, known := marketplaces[claudeMarketplace]; known {
		if files.marketplace = c.isOurs(ours.Source); files.marketplace {
			files.others = fromOurs
		} else {
			source, err := claudeSource(ours.Source)
			if err == nil && len(unknown) > 0 {
				err = fmt.Errorf("setup can't install %s again", strings.Join(unknown, ", "))
			}
			if err = claudeElsewhere(elsewhere[claudeMarketplace], err); err != nil {
				files.problem = claudeByHand(claudeMarketplace, err)
			} else {
				files.theirs = source
			}
		}
	}
	old, known := marketplaces[claudeOldMarketplace]
	if !known {
		return files, nil
	}
	_, err := claudeSource(old.Source)
	if err = claudeElsewhere(elsewhere[claudeOldMarketplace], err); err != nil {
		files.oldProblem = claudeByHand(claudeOldMarketplace, err)
		return files, nil
	}
	files.old = true
	return files, nil
}

// claudeElsewhere returns err, or first what these plugins of a marketplace, which
// aren't the user's own, are to its removal.
func claudeElsewhere(plugins []string, err error) error {
	if len(plugins) == 0 {
		return err
	}
	slices.Sort(plugins)
	return fmt.Errorf("removing it would also uninstall %s", strings.Join(plugins, ", "))
}

// claudeByHand tells how to replace a marketplace that setup leaves.
func claudeByHand(marketplace string, why error) string {
	return fmt.Sprintf("setup leaves the marketplace %s as it is, since %s. Replace it yourself: "+
		"`claude plugin marketplace remove %s` uninstalls its plugins in every scope and deletes their options. "+
		"Then run setup again, and install the other plugins you had under their new names, %s, in the same scopes",
		marketplace, why, marketplace, claudeNewNames())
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
	for _, n := range claudeKnown {
		names = append(names, n.id)
	}
	return strings.Join(names, ", ")
}

// claudeSource returns the source of a marketplace as `claude plugin marketplace add`
// takes it, when that marketplace is ours to replace: this repository under its old
// or plain name, without a ref, or a folder whose marketplace.json has our name.
func claudeSource(raw map[string]json.RawMessage) (string, error) {
	fields := map[string]string{}
	for key, value := range raw {
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			return "", fmt.Errorf("its source's %q isn't a text", key)
		}
		fields[key] = text
	}
	kind, repo, path := fields["source"], fields["repo"], fields["path"]
	switch {
	case kind == "github" && len(fields) == 2 &&
		(strings.EqualFold(repo, "evgeny-golubev/rex-extensions") || strings.EqualFold(repo, "evgeny-golubev/raptorpack")):
		return repo, nil
	case kind == "directory" && len(fields) == 2 && filepath.IsAbs(path):
		return path, claudeCheckFolder(path)
	}
	text, _ := json.Marshal(fields)
	return "", fmt.Errorf("it comes from %s, which setup doesn't know as RaptorPack's", text)
}

// claudeCheckFolder returns nil when the folder has a marketplace with our name.
func claudeCheckFolder(path string) error {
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
