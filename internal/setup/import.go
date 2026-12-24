package setup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/tasks"
	"github.com/evgeny-golubev/raptorpack/internal/store"
)

// v1Data is what setup can copy from rex-extensions 1.x and RaptorPack 3. It
// only reads their files.
type v1Data struct {
	found     bool            // some file of 1.x is there
	foundV3   bool            // and of RaptorPack 3
	takenByV3 map[string]bool // the keys of config.toml that parts of RaptorPack 3 set
	v3Threads map[string]bool // the keys of the threads that parts of RaptorPack 3 have
	parts     []importPart
	skipped   []string
}

// from names what is there, with name for 1.x.
func (v1 *v1Data) from(name string) string {
	switch {
	case !v1.foundV3:
		return name
	case !v1.found:
		return "RaptorPack 3"
	}
	return name + " and RaptorPack 3"
}

// importPart is copied in one step. It looks again at what raptorpack has, so a
// part that was copied before changes nothing.
type importPart struct {
	what string
	copy func(*importRun) error
}

type importRun struct {
	ctx context.Context
	p   paths.Paths
	db  *store.Store
}

func (r *importRun) store() (*store.Store, error) {
	if r.db != nil {
		return r.db, nil
	}
	if err := os.MkdirAll(r.p.State, 0o700); err != nil {
		return nil, err
	}
	var err error
	r.db, err = store.Open(r.ctx, r.p.Database())
	return r.db, err
}

func v1Sidecar(home string) string {
	return filepath.Join(home, ".config", "rex", "extensions", "rex-sidecar")
}

func v1Pond(home string) string {
	return filepath.Join(home, ".config", "rex", "extensions", "rex-crab-pond")
}

func v1Resume(home string) string {
	return filepath.Join(home, ".config", "rex", "extensions", "rex-resume")
}

// v1Folder is dir, a folder of 1.x in Rex's extensions, or the same one behind
// the link that setup replaced with a real folder.
func v1Folder(p paths.Paths, dir string) string {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return dir
	}
	extensions := filepath.Dir(dir)
	r, err := loadRecord(p.Home, p.Installed())
	if err != nil || r.Replaced[extensions] == "" {
		return dir
	}
	target := r.Replaced[extensions]
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(extensions), target)
	}
	return filepath.Join(target, filepath.Base(dir))
}

func v1Flow(home string) string { return filepath.Join(home, ".config", "rex", "state", "rex-flow") }

const (
	v1TasksFile     = "tasks_state.json"
	v1RemindersFile = "reminders_state.json"
)

// offerImport shows what 1.x and RaptorPack 3 have that raptorpack hasn't, and copies it when the
// user wants it. Only o.Import copies without asking, and only a terminal asks.
func (d dialog) offerImport(env Env, o SetupOptions) error {
	if !o.Import && o.Only != nil {
		return nil
	}
	v1 := findV1(context.Background(), env.Paths, time.Now())
	if !v1.found && !v1.foundV3 {
		if o.Import {
			d.say("Neither rex-extensions 1.x nor RaptorPack 3 is here, so there is nothing to copy.\n")
		}
		return nil
	}
	if len(v1.parts) == 0 {
		if o.Import {
			d.say("Nothing of %s is left to copy.\n", v1.from("rex-extensions 1.x"))
			d.skips(v1)
		}
		return nil
	}
	if v1.found && v1.foundV3 {
		d.say("%s are here. Setup can copy from them, and only reads their files:\n", v1.from("rex-extensions 1.x"))
	} else {
		d.say("%s is here. Setup can copy from it, and only reads its files:\n", v1.from("rex-extensions 1.x"))
	}
	for _, part := range v1.parts {
		d.say("  - %s\n", part.what)
	}
	d.skips(v1)
	switch {
	case o.DryRun:
		if !o.Import {
			d.say("Without --dry-run, setup asks about it.\n")
		}
		return nil
	case !o.Import && o.Yes:
		d.say("Run `raptorpack setup --import` to copy it.\n")
		return nil
	case !o.Import:
		if ok, err := d.ask("Copy it? The daemon stops for this, and starts again."); err != nil || !ok {
			return err
		}
		// They may have written more while setup asked.
		if v1 = findV1(context.Background(), env.Paths, time.Now()); len(v1.parts) == 0 {
			return nil
		}
	}
	return d.copyV1(env.Paths, o, v1)
}

func (d dialog) skips(v1 v1Data) {
	if len(v1.skipped) > 0 {
		d.say("Left out:\n  - %s\n", strings.Join(v1.skipped, "\n  - "))
	}
}

// copyV1 is the one time that setup writes the state, so the daemon is stopped
// and its lock is held meanwhile, and it starts again when it ran.
func (d dialog) copyV1(p paths.Paths, o SetupOptions, v1 v1Data) (err error) {
	parts, from := v1.parts, v1.from("1.x")
	if o.StopDaemon != nil {
		unlock, ran, err := o.StopDaemon()
		if err != nil {
			return fmt.Errorf("nothing was copied, since the daemon doesn't stop: %w", err)
		}
		if ran && o.StartDaemon != nil {
			defer func() {
				if startErr := o.StartDaemon(); startErr != nil {
					d.say("The daemon didn't start again: %v. The commands that need it start it.\n", startErr)
				}
			}()
		}
		defer unlock() // before the start
	}

	r := &importRun{ctx: context.Background(), p: p}
	defer func() {
		if r.db != nil {
			err = errors.Join(err, r.db.Close())
		}
	}()
	for i, part := range parts {
		if err := part.copy(r); err != nil {
			if i > 0 {
				d.say("\nCopied from %s:\n  - %s\n", from, whatOf(parts[:i]))
			}
			d.say("\nNot copied:\n  - %s\nCorrect the error below, then run `raptorpack setup --import`.\n", whatOf(parts[i:]))
			return fmt.Errorf("copying from %s: %w", from, err)
		}
	}
	d.say("\nCopied from %s:\n  - %s\n", from, whatOf(parts))
	return nil
}

func whatOf(parts []importPart) string {
	var all []string
	for _, part := range parts {
		all = append(all, part.what)
	}
	return strings.Join(all, "\n  - ")
}

// findV1 lists the parts that raptorpack doesn't have yet.
func findV1(ctx context.Context, p paths.Paths, now time.Time) v1Data {
	var v1 v1Data
	v1.findV3Settings(p)
	v1.findV3Chats(ctx, p, now)
	sidecar := v1Folder(p, v1Sidecar(p.Home))
	settingsFile := filepath.Join(sidecar, "settings.json")
	settings := v1.readJSON(settingsFile)
	google := v1.readJSON(filepath.Join(sidecar, v1TasksFile))
	reminders := v1.readJSON(filepath.Join(sidecar, v1RemindersFile))
	provider, _ := v1Field[string](google, "provider")
	apple := provider == "apple"

	// 1.x shows Changes without the file too. A checkout of raptorpack can keep
	// the folder, with files git ignores, and a pull on main removes it, so only
	// init.lua tells: it must load rex-sidecar or have loaded it.
	if _, err := os.Stat(settingsFile); errors.Is(err, fs.ErrNotExist) && loadsV1Sidecar(p) {
		v1.found = true
		settings = map[string]json.RawMessage{}
	}
	if settings != nil {
		v1.findSettings(p, settings, apple)
	}
	v1.findPond(p, v1.readJSON(filepath.Join(v1Folder(p, v1Pond(p.Home)), "settings.json")))
	// The one Tasks tab of earlier versions could use Reminders, and 1.x moves its
	// state to Reminders' file when that has none.
	if apple {
		if reminders == nil {
			reminders = google
		}
		google = nil
	}
	if state, there := v1.readObject(filepath.Join(v3Config(p.Home), v1TasksFile)); there {
		v1.foundV3, google = true, state
	}
	if state, there := v1.readObject(filepath.Join(v3Config(p.Home), v1RemindersFile)); there {
		v1.foundV3, reminders = true, state
	}
	v1.findState(p, "tasks", "Google Tasks", google, tasks.GoogleStateFile)
	v1.findState(p, "reminders", "Reminders", reminders, tasks.RemindersStateFile)
	v1.findResume(p)
	v1.findChats(ctx, p, now)
	return v1
}

// loadsV1Sidecar tells whether init.lua loads rex-sidecar, or did before the switch.
func loadsV1Sidecar(p paths.Paths) bool {
	data, _ := os.ReadFile(p.RexInit())
	return familySwitch.scan(data).sidecar
}

func (v1 *v1Data) skip(format string, args ...any) {
	v1.skipped = append(v1.skipped, fmt.Sprintf(format, args...))
}

// readJSON gives the object of a file of 1.x, or nil when it's missing or broken.
func (v1 *v1Data) readJSON(path string) map[string]json.RawMessage {
	fields, there := v1.readObject(path)
	v1.found = v1.found || there
	return fields
}

// readObject gives nil for a broken file, which 1.x reads as empty too.
func (v1 *v1Data) readObject(path string) (fields map[string]json.RawMessage, there bool) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	switch {
	case err != nil:
	case !json.Valid(data):
		err = errors.New("it isn't JSON")
	case json.Unmarshal(data, &fields) != nil || fields == nil:
		err = errors.New("it isn't a JSON object")
	}
	if err != nil {
		v1.skip("%s, which can't be read: %v", path, err)
		return nil, true
	}
	return fields, true
}

// v1Field takes a field of the wrong type as missing, and null too, as 1.x reads
// it as nil. 1.x's JSON writes an empty table as [], also where an object
// belongs, and any number may end in .0.
func v1Field[T any](fields map[string]json.RawMessage, name string) (T, bool) {
	raw, ok := fields[name]
	if !ok {
		return *new(T), false
	}
	return v1Value[T](raw)
}

// v1Value is raw as a T. Go would take null for a zero value.
func v1Value[T any](raw json.RawMessage) (T, bool) {
	var v T
	if string(bytes.TrimSpace(raw)) == "null" || json.Unmarshal(raw, &v) != nil {
		return *new(T), false
	}
	return v, true
}

// v1Object is an object of values of one type. Values of another type are left
// out.
func v1Object[T any](raw json.RawMessage) map[string]T {
	out := map[string]T{}
	var values map[string]json.RawMessage
	_ = json.Unmarshal(raw, &values)
	for key, value := range values {
		if v, ok := v1Value[T](value); ok {
			out[key] = v
		}
	}
	return out
}

func (v1 *v1Data) findSettings(p paths.Paths, settings map[string]json.RawMessage, apple bool) {
	set, err := v1.settingsSet(p.Settings())
	if err != nil {
		v1.skip("auto-show and the tabs, since %v", err)
	} else {
		// On is the default of both.
		if on, ok := v1Field[bool](settings, "auto_show"); ok && !on && !set["sidecar.auto_show"] {
			v1.parts = append(v1.parts, importPart{
				what: "auto-show off, to " + p.Settings(),
				copy: func(*importRun) error { return config.SetIfUnset(p.Settings(), "sidecar.auto_show", false) },
			})
		}
		if !set["plugins"] {
			plugins, tabs := v1.plugins(settings, apple)
			what := "no tab besides Session"
			if len(tabs) > 0 {
				what = "the tabs " + strings.Join(tabs, ", ")
			}
			v1.parts = append(v1.parts, importPart{
				what: fmt.Sprintf("%s, to plugins in %s", what, p.Settings()),
				copy: func(*importRun) error { return config.SetIfUnset(p.Settings(), "plugins", plugins) },
			})
		}
	}

	tree, _ := v1Field[bool](settings, "tree")
	folds := map[string]map[string]bool{}
	for repository, raw := range v1Object[json.RawMessage](settings["folded_dirs"]) {
		folded := map[string]bool{}
		for folder, on := range v1Object[bool](raw) {
			if on {
				folded[folder] = true
			}
		}
		// The plugin drops the folds of a repository that is gone.
		if _, err := os.Stat(repository); len(folded) > 0 && !errors.Is(err, fs.ErrNotExist) {
			folds[repository] = folded
		}
	}
	changesDir := p.PluginData("changes")
	saved, err := changes.ReadSaved(changesDir)
	switch what := mergeChanges(saved, tree, folds); {
	case what == "":
	case err != nil:
		v1.skip("%s, since %v", what, err)
	default:
		v1.parts = append(v1.parts, importPart{
			what: fmt.Sprintf("%s, to %s", what, changes.SettingsFile(changesDir)),
			copy: func(*importRun) error { return copyChanges(changesDir, tree, folds) },
		})
	}

	if ask, ok := v1Field[bool](settings, "leaf_ask"); ok && !ask {
		switch never, err := leafNever(p.UI()); {
		case err != nil:
			v1.skip("never offering to install leaf, since %v", err)
		case !never:
			v1.parts = append(v1.parts, importPart{
				what: "never offering to install leaf, to " + p.UI(),
				copy: func(*importRun) error { return setLeafNever(p.UI()) },
			})
		}
	}
}

// findPond copies the pond's auto-show when it's off, since on is the default
// of both.
func (v1 *v1Data) findPond(p paths.Paths, settings map[string]json.RawMessage) {
	if on, ok := v1Field[bool](settings, "auto_show"); !ok || on {
		return
	}
	switch set, err := v1.settingsSet(p.Settings()); {
	case err != nil:
		v1.skip("the crab pond's auto-show, since %v", err)
	case !set["pond.auto_show"]:
		v1.parts = append(v1.parts, importPart{
			what: "the crab pond's auto-show off, to " + p.Settings(),
			copy: func(*importRun) error { return config.SetIfUnset(p.Settings(), "pond.auto_show", false) },
		})
	}
}

// lineResume is the line that loads rex-resume.
var lineResume = lineFamily{
	name:    "rex-resume",
	require: regexp.MustCompile(`^[ \t]*require[ \t]*\([ \t]*("extensions\.rex-resume"|'extensions\.rex-resume')[ \t]*\)[ \t]*;?[ \t]*$`),
	token:   regexp.MustCompile(`rex-resume\b`),
}

// v1Lines tells whether init.lua loads something of 1.x, or did before a switch,
// and whether that is so for rex-resume.
func v1Lines(init []byte) (some, resume bool) {
	loads := func(fam lineFamily) bool {
		found := fam.scan(init)
		return len(found.bare)+len(found.others)+found.marked > 0
	}
	some, resume = loads(familySwitch), loads(lineResume)
	for line := range strings.Lines(string(init)) {
		text, off := strings.CutPrefix(strings.TrimRight(line, "\r\n"), v3Off)
		some = some || off && familySwitch.require.MatchString(text)
		resume = resume || off && lineResume.require.MatchString(text)
	}
	return some, resume
}

// findResume copies whether rex-resume ran, and its mode. On is the default, but
// it's written too: without rex-resume's line, a later setup would turn resume off.
func (v1 *v1Data) findResume(p paths.Paths) {
	dir := v1Folder(p, v1Resume(p.Home))
	saved := v1.readJSON(filepath.Join(dir, "settings.json"))
	init, initErr := os.ReadFile(p.RexInit())
	some, on := v1Lines(init)
	info, err := os.Stat(dir)
	if !some && (err != nil || !info.IsDir()) {
		return
	}
	v1.found = true
	set, err := v1.settingsSet(p.Settings())
	if err != nil {
		v1.skip("the settings of rex-resume, since %v", err)
		return
	}
	offer := func(what, key string, value any) {
		v1.parts = append(v1.parts, importPart{
			what: what + ", to " + p.Settings(),
			copy: func(*importRun) error { return setIfUnset(p.Settings(), key, value) },
		})
	}
	switch {
	case set["resume.enabled"]:
	case on:
		offer("resume after a Rex restart on", "resume.enabled", true)
	case initErr != nil && !errors.Is(initErr, fs.ErrNotExist):
		v1.skip("whether rex-resume is on, since %v", initErr)
	default:
		offer("resume after a Rex restart off", "resume.enabled", false)
	}
	mode, ok := v1Field[string](saved, "mode")
	switch {
	case !ok || set["resume.mode"] || mode == config.ResumeModes[0]: // the default of both
	case !slices.Contains(config.ResumeModes, mode):
		v1.skip("rex-resume's mode %q, which RaptorPack doesn't know", mode)
	default:
		offer("rex-resume's mode "+mode, "resume.mode", mode)
	}
	for _, name := range []string{"programs", "native"} {
		if _, ok := v1Field[any](saved, name); ok {
			v1.skip("rex-resume's %s, which RaptorPack has no setting for", name)
		}
	}
}

// settingsSet tells which keys config.toml has, in lower case, since a value there
// wins.
func settingsSet(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	set, err := config.Keys(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return set, nil
}

// v1Tabs gives 1.x's tabs their plugins.
var v1Tabs = map[string]string{"Changes": "changes", "Tasks": "tasks", "Reminders": "reminders"}

// plugins are the shown tabs of 1.x as plugins, in their order, as the sidecar
// of 1.x arranges them: Changes shows unless it's hidden, and the task tabs only
// when they are named and not hidden.
func (v1 *v1Data) plugins(settings map[string]json.RawMessage, apple bool) (plugins, tabs []string) {
	saved, _ := v1Field[map[string]json.RawMessage](settings, "tabs")
	order := []string{"Changes"}
	if names, ok := v1Field[[]json.RawMessage](saved, "order"); ok {
		order = nil
		for _, raw := range names {
			var name string
			if json.Unmarshal(raw, &name) == nil {
				order = append(order, name)
			}
		}
	}
	hidden := v1Object[bool](saved["hidden"])
	tasks := "Tasks" // the tab that the one Tasks tab of earlier versions became
	if apple {
		tasks = "Reminders"
	}
	for i, name := range order {
		if (name == "Tasks" || name == "Google Tasks") && name != tasks {
			order[i] = tasks
			hidden[tasks] = hidden[name]
			break
		}
	}
	if !slices.Contains(order, "Changes") {
		order = append(order, "Changes")
	}
	for _, name := range order {
		plugin, known := v1Tabs[name]
		switch {
		case hidden[name] || name == "Session" || name == "Info" || slices.Contains(tabs, name):
		case !known:
			v1.skip("the tab %q, which RaptorPack has no plugin for", name)
		default:
			plugins, tabs = append(plugins, plugin), append(tabs, name)
		}
	}
	return plugins, tabs
}

// mergeChanges adds 1.x's tree and folds to s, and says what it added. The
// plugin writes `"tree": false` with every change, so only true counts as set.
// A repository that s has folds for keeps them. Settings imported once stay as
// the user changes them since.
func mergeChanges(s changes.Saved, tree bool, folds map[string]map[string]bool) string {
	if s.Imported {
		return ""
	}
	var added []string
	if tree && !s.Tree {
		added = append(added, "the tree view")
	}
	n := 0
	for repository := range folds {
		if _, ok := s.Folded[repository]; !ok {
			n++
		}
	}
	switch {
	case n == 1:
		added = append(added, "the folded folders of 1 repository")
	case n > 1:
		added = append(added, fmt.Sprintf("the folded folders of %d repositories", n))
	}
	return strings.Join(added, " and ")
}

// copyChanges marks the settings as imported, in the same write.
func copyChanges(dir string, tree bool, folds map[string]map[string]bool) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	err := changes.ChangeSaved(dir, func(s *changes.Saved) {
		if mergeChanges(*s, tree, folds) == "" {
			return
		}
		s.Tree = s.Tree || tree
		for repository, folders := range folds {
			if _, ok := s.Folded[repository]; !ok {
				if s.Folded == nil {
					s.Folded = map[string]map[string]bool{}
				}
				s.Folded[repository] = folders
			}
		}
		s.Imported = true
	})
	if err != nil {
		return files.Briefly(changes.SettingsFile(dir), err)
	}
	return nil
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err == nil {
		err = files.Replace(path, append(data, '\n'))
	}
	return err
}

// readUI gives ui.json's fields, which the daemon writes all of. A broken file
// reads as empty, as the daemon reads it, and so does one that is null. One that
// can't be read is an error, so that it isn't replaced.
func readUI(path string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return map[string]json.RawMessage{}, nil
	}
	return fields, nil
}

// leafNever counts only true as set, since the daemon writes false when nobody
// chose anything.
func leafNever(path string) (bool, error) {
	fields, err := readUI(path)
	never, _ := v1Field[bool](fields, "leaf_never")
	return never, err
}

func setLeafNever(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	fields, err := readUI(path)
	if never, _ := v1Field[bool](fields, "leaf_never"); err != nil || never {
		return err
	}
	fields["leaf_never"] = json.RawMessage("true")
	return writeJSON(path, fields)
}

// findState offers a task plugin's state file, unless the plugin has its own.
func (v1 *v1Data) findState(p paths.Paths, plugin, title string, state map[string]json.RawMessage, file string) {
	dir := p.PluginData(plugin)
	to := filepath.Join(dir, file)
	if _, err := os.Lstat(to); state == nil || err == nil {
		return
	}
	data, err := wholeNumbers(state)
	if err != nil {
		v1.skip("the state of %s: %v", title, err)
		return
	}
	v1.parts = append(v1.parts, importPart{
		what: fmt.Sprintf("the state of %s, to %s", title, to),
		copy: func(*importRun) error {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			unlock, err := tasks.StateLock(dir)
			if err != nil {
				return files.Briefly(dir, err)
			}
			defer unlock()
			if _, err := os.Lstat(to); err == nil {
				return nil
			}
			return files.Replace(to, data)
		},
	})
}

// wholeNumbers writes a number such as 4.0 as 4, since Go doesn't read 4.0 into
// an int and the plugins would drop the field.
func wholeNumbers(fields map[string]json.RawMessage) ([]byte, error) {
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		return nil, err
	}
	data, err = json.MarshalIndent(whole(v), "", "  ")
	return append(data, '\n'), err
}

func whole(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			v[key] = whole(value)
		}
	case []any:
		for i, value := range v {
			v[i] = whole(value)
		}
	case json.Number:
		if n, ok := wholeNumber(v); ok {
			return json.Number(strconv.FormatInt(n, 10))
		}
	}
	return v
}

func wholeNumber(n json.Number) (int64, bool) {
	f, err := n.Float64()
	if err != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int64(f), true
}

// v1Message is a line of a chat of 1.x. Its `to`, `kind` and `round` aren't kept.
type v1Message struct {
	ID     string  `json:"id"`
	At     float64 `json:"ts"`
	From   string  `json:"from"`
	Thread string  `json:"thread"`
	Text   string  `json:"text"`
}

type v1Member struct {
	Name  string `json:"name"`
	Agent string `json:"agent"`
	Role  string `json:"role"`
	Cwd   string `json:"cwd"`
}

var (
	v1MessageID = regexp.MustCompile(`^m([0-9]+)$`)
	// A member's name. A council's note may come from NAME-cli, which isn't one.
	v1Name = regexp.MustCompile(`^([a-z][a-z0-9_]*)-([1-9][0-9]{0,8})$`)
)

// findChats offers each workspace's chat as the threads of its tab.
func (v1 *v1Data) findChats(ctx context.Context, p paths.Paths, now time.Time) {
	flow := v1Flow(p.Home)
	entries, err := os.ReadDir(filepath.Join(flow, "chat"))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	v1.found = true
	var imported map[string]bool
	if err == nil {
		imported, err = store.Imported(ctx, p.Database())
	}
	if err != nil {
		v1.skip("the chats, since %v", err)
		return
	}
	var workspaces map[string]map[string]json.RawMessage
	if state := v1.readJSON(filepath.Join(flow, "workspaces.json")); state != nil {
		workspaces = v1Object[map[string]json.RawMessage](state["workspaces"])
	}
	for _, e := range entries {
		ws, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		path := filepath.Join(flow, "chat", e.Name())
		messages, bad, err := readChat(path)
		switch {
		case err != nil:
			v1.skip("%s, which can't be read: %v", path, err)
			continue
		case bad > 0:
			v1.skip("%d broken lines of %s", bad, path)
		}
		tab, ok := v1Tab(workspaces[ws], now)
		if !ok {
			if len(messages) > 0 {
				v1.skip("%s, since workspaces.json has no tab for it", path)
			}
			continue
		}
		addChat(&tab, ws, messages)
		var fresh int
		for _, t := range tab.Threads {
			if !imported[t.Key] && !v1.v3Threads[t.Key] {
				fresh++
			}
		}
		if fresh == 0 {
			continue
		}
		v1.parts = append(v1.parts, importPart{
			what: fmt.Sprintf("%d %s of the tab %q, to %s", fresh, plural(fresh, "chat thread"), tab.Label, p.Database()),
			copy: func(r *importRun) error {
				db, err := r.store()
				if err == nil {
					err = db.Import(r.ctx, tab)
				}
				return err
			},
		})
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// readChat gives the messages in the order of their IDs. A line that 1.x would
// skip is counted as bad. A last line without its line break is left out, as
// 1.x leaves it: it may still be written.
func readChat(path string) (messages []v1Message, bad int, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	lines := strings.Split(string(data), "\n")
	for _, line := range lines[:len(lines)-1] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m v1Message
		if json.Unmarshal([]byte(line), &m) != nil || !v1MessageID.MatchString(m.ID) {
			bad++
			continue
		}
		messages = append(messages, m)
	}
	slices.SortStableFunc(messages, func(a, b v1Message) int { return cmp.Compare(messageNumber(a.ID), messageNumber(b.ID)) })
	return messages, bad, nil
}

func messageNumber(id string) int {
	m := v1MessageID.FindStringSubmatch(id)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// v1Tab is the tab of a workspace with its agents. Their names wait for them as
// for agents after a restart of Rex, except for Hub runs, which don't come back.
func v1Tab(ws map[string]json.RawMessage, now time.Time) (store.OldTab, bool) {
	text := func(name string) string { s, _ := v1Field[string](ws, name); return s }
	position, _ := v1Field[float64](ws, "position")
	goneAt, _ := v1Field[float64](ws, "gone_at")
	closed, _ := v1Field[bool](ws, "closed")
	tab := store.OldTab{
		Instance: text("instance_id"), SessionID: text("session_id"), Session: text("session_label"),
		Window: text("window_id"), Label: text("label"), Position: int(position),
		Ended: cmp.Or(int64(goneAt), now.Unix()), Closed: closed,
	}
	if tab.Instance == "" || tab.Window == "" {
		return tab, false
	}
	add := func(m v1Member, block string) {
		match := v1Name.FindStringSubmatch(m.Name)
		if match == nil || match[1] != m.Agent {
			return
		}
		number, _ := strconv.Atoi(match[2])
		if hasMember(tab, m.Agent, number) {
			return
		}
		role, state := "plain", "away"
		if m.Role == "hub" || m.Role == "partner" {
			role, state = m.Role, "gone"
		}
		tab.Members = append(tab.Members, store.OldMember{
			Agent: m.Agent, Number: number, Role: role, State: state, Block: block, Folder: m.Cwd,
		})
	}
	members := v1Object[v1Member](ws["members"])
	for _, block := range slices.Sorted(maps.Keys(members)) {
		add(members[block], block)
	}
	left, _ := v1Field[[]json.RawMessage](ws, "left")
	for _, raw := range left {
		var m v1Member
		if json.Unmarshal(raw, &m) == nil {
			add(m, "")
		}
	}
	return tab, true
}

func hasMember(tab store.OldTab, agent string, number int) bool {
	return slices.ContainsFunc(tab.Members, func(m store.OldMember) bool { return m.Agent == agent && m.Number == number })
}

// addChat makes threads of the messages, each keyed by its workspace and first
// message. An author who isn't a member of the tab any more gets the name for
// good. One that has no such name, such as a council's NAME-cli, is an unknown
// author, with the name in front of the text.
func addChat(tab *store.OldTab, ws string, messages []v1Message) {
	at := map[string]int{}
	for _, m := range messages {
		thread := cmp.Or(m.Thread, m.ID)
		i, ok := at[thread]
		if !ok {
			i = len(tab.Threads)
			at[thread] = i
			tab.Threads = append(tab.Threads, store.OldThread{Key: ws + "/" + thread})
		}
		post := store.OldPost{Text: m.Text, At: int64(m.At)}
		if match := v1Name.FindStringSubmatch(m.From); match != nil {
			post.Agent = match[1]
			post.Number, _ = strconv.Atoi(match[2])
			if !hasMember(*tab, post.Agent, post.Number) {
				tab.Members = append(tab.Members, store.OldMember{Agent: post.Agent, Number: post.Number, Role: "plain", State: "gone"})
			}
		} else {
			post.Text = cmp.Or(m.From, "?") + ": " + m.Text
		}
		tab.Threads[i].Posts = append(tab.Threads[i].Posts, post)
	}
}
