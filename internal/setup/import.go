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
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/store"
)

// v1Data is what setup can copy from rex-extensions 1.x. It only reads 1.x's files.
type v1Data struct {
	found   bool // some file of 1.x is there
	parts   []importPart
	skipped []string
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

func v1Flow(home string) string { return filepath.Join(home, ".config", "rex", "state", "rex-flow") }

const (
	v1TasksFile     = "tasks_state.json"
	v1RemindersFile = "reminders_state.json"
)

// offerImport shows what 1.x has that raptorpack hasn't, and copies it when the
// user wants it. Only o.Import copies without asking, and only a terminal asks.
func (d dialog) offerImport(env Env, o SetupOptions) error {
	if !o.Import && o.Only != nil {
		return nil
	}
	v1 := findV1(context.Background(), env.Paths, time.Now())
	if !v1.found {
		if o.Import {
			d.say("rex-extensions 1.x isn't here, so there is nothing to copy.\n")
		}
		return nil
	}
	if len(v1.parts) == 0 {
		if o.Import {
			d.say("Nothing of rex-extensions 1.x is left to copy.\n")
			d.skips(v1)
		}
		return nil
	}
	d.say("rex-extensions 1.x is here. Setup can copy from it, and only reads its files:\n")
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
	}
	return d.copyV1(env.Paths, o, v1.parts)
}

func (d dialog) skips(v1 v1Data) {
	if len(v1.skipped) > 0 {
		d.say("Left out:\n  - %s\n", strings.Join(v1.skipped, "\n  - "))
	}
}

// copyV1 is the one time that setup writes the state, so the daemon is stopped
// and its lock is held meanwhile, and it starts again when it ran.
func (d dialog) copyV1(p paths.Paths, o SetupOptions, parts []importPart) (err error) {
	ran := false
	if o.StopDaemon != nil {
		if ran, err = o.StopDaemon(); err != nil {
			return fmt.Errorf("nothing was copied, since the daemon doesn't stop: %w", err)
		}
	}
	if ran && o.StartDaemon != nil {
		defer func() {
			if startErr := o.StartDaemon(); startErr != nil {
				d.say("The daemon didn't start again: %v. The commands that need it start it.\n", startErr)
			}
		}()
	}
	unlock, err := holdDaemonLock(p)
	if err != nil {
		return fmt.Errorf("nothing was copied: %w", err)
	}
	defer unlock()

	r := &importRun{ctx: context.Background(), p: p}
	defer func() {
		if r.db != nil {
			err = errors.Join(err, r.db.Close())
		}
	}()
	for i, part := range parts {
		if err := part.copy(r); err != nil {
			if i > 0 {
				d.say("\nCopied from 1.x:\n  - %s\n", whatOf(parts[:i]))
			}
			d.say("\nNot copied:\n  - %s\nCorrect the error below, then run `raptorpack setup --import`.\n", whatOf(parts[i:]))
			return fmt.Errorf("copying from 1.x: %w", err)
		}
	}
	d.say("\nCopied from 1.x:\n  - %s\n", whatOf(parts))
	return nil
}

func whatOf(parts []importPart) string {
	var all []string
	for _, part := range parts {
		all = append(all, part.what)
	}
	return strings.Join(all, "\n  - ")
}

// holdDaemonLock keeps a daemon that a command starts meanwhile from writing the
// state too: it finds the lock taken and ends.
func holdDaemonLock(p paths.Paths) (unlock func(), err error) {
	if err := os.MkdirAll(p.State, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p.Lock(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("a daemon started again meanwhile. Try again")
		}
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// findV1 lists the parts that raptorpack doesn't have yet.
func findV1(ctx context.Context, p paths.Paths, now time.Time) v1Data {
	var v1 v1Data
	sidecar := v1Sidecar(p.Home)
	settings := v1.readJSON(filepath.Join(sidecar, "settings.json"))
	tasks := v1.readJSON(filepath.Join(sidecar, v1TasksFile))
	reminders := v1.readJSON(filepath.Join(sidecar, v1RemindersFile))
	provider, _ := v1Field[string](tasks, "provider")
	apple := provider == "apple"

	if settings != nil {
		v1.findSettings(p, settings, apple)
	}
	// The one Tasks tab of earlier versions could use Reminders, and 1.x moves its
	// state to Reminders' file when that has none.
	if apple {
		if reminders == nil {
			reminders = tasks
		}
		tasks = nil
	}
	v1.findState(p, "tasks", "Google Tasks", tasks, filepath.Join(p.PluginData("tasks"), v1TasksFile))
	v1.findState(p, "reminders", "Reminders", reminders, filepath.Join(p.PluginData("reminders"), v1RemindersFile))
	v1.findChats(ctx, p, now)
	return v1
}

func (v1 *v1Data) skip(format string, args ...any) {
	v1.skipped = append(v1.skipped, fmt.Sprintf(format, args...))
}

// readJSON gives a file's object, or nil when it's missing or broken. 1.x reads
// a broken file as empty too.
func (v1 *v1Data) readJSON(path string) map[string]json.RawMessage {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	v1.found = true
	var fields map[string]json.RawMessage
	switch {
	case err != nil:
	case !json.Valid(data):
		err = errors.New("it isn't JSON")
	case json.Unmarshal(data, &fields) != nil || fields == nil:
		err = errors.New("it isn't a JSON object")
	}
	if err != nil {
		v1.skip("%s, which can't be read: %v", path, err)
		return nil
	}
	return fields
}

// v1Field takes a field of the wrong type as missing. 1.x's JSON writes an empty
// table as [], also where an object belongs, and any number may end in .0.
func v1Field[T any](fields map[string]json.RawMessage, name string) (T, bool) {
	var v T
	raw, ok := fields[name]
	if !ok || json.Unmarshal(raw, &v) != nil {
		return *new(T), false
	}
	return v, true
}

// v1Map is a field that is an object of values of one type. Values of another
// type are left out.
func v1Map[T any](fields map[string]json.RawMessage, name string) map[string]T {
	return v1Object[T](fields[name])
}

func v1Object[T any](raw json.RawMessage) map[string]T {
	out := map[string]T{}
	var values map[string]json.RawMessage
	_ = json.Unmarshal(raw, &values)
	for key, value := range values {
		var v T
		if json.Unmarshal(value, &v) == nil {
			out[key] = v
		}
	}
	return out
}

func (v1 *v1Data) findSettings(p paths.Paths, settings map[string]json.RawMessage, apple bool) {
	set, err := settingsSet(p.Settings())
	if err != nil {
		v1.skip("auto-show and the tabs, since %v", err)
	} else {
		// On is the default of both.
		if on, ok := v1Field[bool](settings, "auto_show"); ok && !on && !set["sidecar.auto_show"] {
			v1.parts = append(v1.parts, importPart{
				what: "auto-show off, to " + p.Settings(),
				copy: func(*importRun) error { return setIfUnset(p.Settings(), "sidecar.auto_show", false) },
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
				copy: func(*importRun) error { return setIfUnset(p.Settings(), "plugins", plugins) },
			})
		}
	}

	tree, _ := v1Field[bool](settings, "tree")
	folds := map[string]map[string]bool{}
	for repository, raw := range v1Map[json.RawMessage](settings, "folded_dirs") {
		folded := map[string]bool{}
		for folder, on := range v1Object[bool](raw) {
			if on {
				folded[folder] = true
			}
		}
		if len(folded) > 0 {
			folds[repository] = folded
		}
	}
	changesDir := p.PluginData("changes")
	if what := mergeChanges(readChanges(changesDir), tree, folds); what != "" {
		v1.parts = append(v1.parts, importPart{
			what: fmt.Sprintf("%s, to %s", what, changesFile(changesDir)),
			copy: func(*importRun) error { return copyChanges(changesDir, tree, folds) },
		})
	}

	if ask, ok := v1Field[bool](settings, "leaf_ask"); ok && !ask && !leafNever(p.UI()) {
		v1.parts = append(v1.parts, importPart{
			what: "never offering to install leaf, to " + p.UI(),
			copy: func(*importRun) error { return setLeafNever(p.UI()) },
		})
	}
}

// settingsSet tells which keys config.toml has, since a value there wins.
func settingsSet(path string) (map[string]bool, error) {
	set := map[string]bool{}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return set, nil
	}
	if err == nil {
		_, err = config.Load(path)
	}
	if err != nil {
		return nil, err
	}
	md, err := toml.Decode(string(data), &map[string]any{})
	if err != nil {
		return nil, err
	}
	for _, key := range md.Keys() {
		set[key.String()] = true
	}
	return set, nil
}

func setIfUnset[T bool | []string](path, key string, value T) error {
	set, err := settingsSet(path)
	if err != nil || set[key] {
		return err
	}
	return config.Set(path, key, value)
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
	hidden := v1Map[bool](saved, "hidden")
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
			v1.skip("the tab %q, which raptorpack has no plugin for", name)
		default:
			plugins, tabs = append(plugins, plugin), append(tabs, name)
		}
	}
	return plugins, tabs
}

// changesSettings is the settings.json of the Changes plugin.
type changesSettings struct {
	Tree   bool                       `json:"tree"`
	Folded map[string]map[string]bool `json:"folded,omitempty"`
}

func changesFile(dir string) string { return filepath.Join(dir, "settings.json") }

// readChanges starts anew when the file is missing or broken, as the plugin does.
func readChanges(dir string) changesSettings {
	var s changesSettings
	data, err := os.ReadFile(changesFile(dir))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return changesSettings{}
	}
	return s
}

// mergeChanges adds 1.x's tree and folds to s, and says what it added. The
// plugin writes `"tree": false` with every change, so only true counts as set.
// A repository that s has folds for keeps them.
func mergeChanges(s changesSettings, tree bool, folds map[string]map[string]bool) string {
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

// copyChanges writes under the lock that every sidecar's plugin takes.
func copyChanges(dir string, tree bool, folds map[string]map[string]bool) error {
	unlock, err := lockFile(dir, filepath.Join(dir, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	s := readChanges(dir)
	if mergeChanges(s, tree, folds) == "" {
		return nil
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
	return writeJSON(changesFile(dir), s)
}

// lockFile locks path, which is dir or a file in it, as the plugins do, and
// waits a little for a sidecar.
func lockFile(dir, path string) (unlock func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	flags := os.O_RDONLY
	if path != dir {
		flags |= os.O_CREATE
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(time.Second); ; time.Sleep(5 * time.Millisecond) {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || time.Now().After(end) {
			_ = f.Close()
			return nil, files.Briefly(path, err)
		}
	}
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err == nil {
		err = files.Replace(path, append(data, '\n'))
	}
	return err
}

// readUI gives ui.json's fields, which the daemon writes all of. A broken file
// reads as empty, as the daemon reads it.
func readUI(path string) map[string]json.RawMessage {
	fields := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &fields) != nil {
		return map[string]json.RawMessage{}
	}
	return fields
}

// leafNever counts only true as set, since the daemon writes false when nobody
// chose anything.
func leafNever(path string) bool {
	never, _ := v1Field[bool](readUI(path), "leaf_never")
	return never
}

func setLeafNever(path string) error {
	if leafNever(path) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	fields := readUI(path)
	fields["leaf_never"] = json.RawMessage("true")
	return writeJSON(path, fields)
}

// findState offers a task plugin's state file, unless the plugin has its own.
func (v1 *v1Data) findState(p paths.Paths, plugin, title string, state map[string]json.RawMessage, to string) {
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
			dir := p.PluginData(plugin)
			unlock, err := lockFile(dir, dir) // the plugin locks its folder
			if err != nil {
				return err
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
		workspaces = v1Map[map[string]json.RawMessage](state, "workspaces")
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
			if !imported[t.Key] {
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
					_, err = db.Import(r.ctx, tab)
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
	members := v1Map[v1Member](ws, "members")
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
