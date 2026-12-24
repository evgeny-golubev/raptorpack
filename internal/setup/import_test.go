package setup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/deliver"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/tasks"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
)

// The files of 1.x, as its Lua writes them: numbers may end in .0, and an empty
// table is []. REPO is a repository that is there.
const (
	v1Settings = `{"auto_show": false, "tree": true, "leaf_ask": false,
  "tabs": {"order": ["Session", "Google Tasks", "Mine", "Reminders"], "hidden": {"Reminders": true}},
  "folded_dirs": {"REPO": {"src": true, "docs": false}, "/gone": {"x": true}, "/empty": []}, "folded": {"PLAN": true}}`
	v1Tasks     = `{"provider": "google", "review": {"last": "2026-12-17", "streak": 4.0}, "moves": {"a": 2.0}, "changed_at": 1734000000.0, "snoozed": []}`
	v1Reminders = `{"review": {"last": "2026-12-16", "streak": 1}, "hidden_lists": {"L1": true}}`
	v1Spaces    = `{"workspaces": {
  "ws-00aa": {"session_id": "s1", "session_label": "work", "window_id": "w1", "label": "backend", "position": 2.0,
    "instance_id": "i1", "counters": {"claude": 3.0}, "members": {"b1": {"name": "claude-1", "agent": "claude", "cwd": "/repo"},
    "b2": {"name": "codex-1", "agent": "codex", "role": "partner", "cwd": "/repo"}},
    "left": [{"name": "claude-2", "agent": "claude", "cwd": "/other"}]},
  "ws-00bb": {"session_id": "s1", "session_label": "work", "window_id": "w2", "label": "Window 2b", "position": 1,
    "instance_id": "i0", "gone_at": 1700000000.0, "closed": true, "members": []}}}`
	v1Chat = `{"id": "m1", "ts": 1734000001.0, "from": "claude-1", "to": ["codex-1"], "thread": "m1", "kind": "task", "text": "Review the parser"}
{"id": "m2", "ts": 1734000002, "from": "codex-1", "to": ["claude-1"], "thread": "m1", "kind": "reply", "text": "Done:\nall good"}
{"id": "m3", "ts": 1734000003, "from": "claude-1", "to": "all", "kind": "discussion", "text": "Which name?", "round": 1.0}
{"id": "m4", "ts": 1734000004, "from": "agy-cli", "to": "all", "thread": "m3", "kind": "note", "text": "parse"}
{"id": "m5", "ts": 1734000005, "from": "claude-3", "to": "all", "thread": "m3", "kind": "reply", "text": "agreed"}
`
)

type v1Home struct {
	itemHome
	sidecar, flow string
}

func newV1Home(t *testing.T) v1Home {
	t.Helper()
	h := newItemHome(t)
	return v1Home{itemHome: h, sidecar: filepath.Join(h.extensions(), "rex-sidecar"), flow: v1Flow(h.Home)}
}

func (h v1Home) put(path, text string) { editPut(h.t, path, text, 0o644) }

func (h v1Home) repo() string {
	h.t.Helper()
	repo := filepath.Join(h.Home, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		h.t.Fatal(err)
	}
	return repo
}

func (h v1Home) putAll() {
	h.put(filepath.Join(h.sidecar, "settings.json"), strings.ReplaceAll(v1Settings, "REPO", h.repo()))
	h.put(filepath.Join(h.sidecar, v1TasksFile), v1Tasks)
	h.put(filepath.Join(h.sidecar, v1RemindersFile), v1Reminders)
	h.put(filepath.Join(h.flow, "workspaces.json"), v1Spaces)
	h.put(filepath.Join(h.flow, "chat", "ws-00aa.jsonl"), v1Chat)
	h.put(filepath.Join(h.flow, "chat", "ws-00aa.acks.json"), `{"claude-1": {"joined": 0, "acked": 5.0}}`)
	h.put(filepath.Join(h.flow, "chat", "ws-00bb.jsonl"), `{"id": "m1", "ts": 1, "from": "pi-1", "kind": "note", "text": "old"}`+"\n")
}

// v1Snapshot is every file of 1.x, which setup must never change.
func (h v1Home) v1Snapshot() string {
	h.t.Helper()
	var b strings.Builder
	for _, root := range []string{filepath.Dir(h.sidecar), filepath.Dir(h.flow)} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if path == h.LuaPlugin() {
				return filepath.SkipDir
			}
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			b.WriteString(path + "\n" + string(data) + "\n")
			return err
		})
		if err != nil {
			h.t.Fatal(err)
		}
	}
	return b.String()
}

// run is setup with a daemon that ran or not, which says when it stops and starts.
func (h v1Home) run(answers string, o SetupOptions, running bool) (string, error) {
	h.t.Helper()
	var out strings.Builder
	o.StopDaemon = func() (func(), bool, error) {
		out.WriteString("<stop>")
		return func() { out.WriteString("<unlock>") }, running, nil
	}
	o.StartDaemon = func() error {
		out.WriteString("<start>")
		return nil
	}
	err := Setup(NewEnv(h.Paths, hookBinary), o, strings.NewReader(answers), &out)
	return out.String(), err
}

func (h v1Home) read(path string) string {
	h.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

func (h v1Home) wantJSON(path string, want any) {
	h.t.Helper()
	var got any
	if err := json.Unmarshal([]byte(h.read(path)), &got); err != nil {
		h.t.Fatal(err)
	}
	var wanted any
	data, _ := json.Marshal(want)
	_ = json.Unmarshal(data, &wanted)
	if !reflect.DeepEqual(got, wanted) {
		h.t.Errorf("%s has %v, want %v", path, got, wanted)
	}
}

func (h v1Home) wantSettings(autoShow bool, plugins ...string) {
	h.t.Helper()
	c, err := config.Load(h.Settings())
	if err != nil || c.Sidecar.AutoShow != autoShow || !reflect.DeepEqual([]string(c.Plugins), plugins) {
		h.t.Errorf("config.toml has auto-show %v and %q, %v; want %v and %q", c.Sidecar.AutoShow, c.Plugins, err, autoShow, plugins)
	}
}

// thread prints a thread as `read --thread` does.
func (h v1Home) thread(key string) string {
	h.t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, h.Database())
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var id int64
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT id FROM threads WHERE imported = ?`, key).Scan(&id)
	})
	if err != nil {
		h.t.Fatalf("%s: %v", key, err)
	}
	t, err := threads.New(s).Read(ctx, threads.Caller{Author: threads.Unknown}, id, 0)
	if err != nil {
		h.t.Fatal(err)
	}
	return deliver.Thread(t, hookBinary)
}

func TestImportAll(t *testing.T) {
	h := newV1Home(t)
	h.putAll()
	v1 := h.v1Snapshot()
	before := h.snapshot()

	out, err := h.run("", SetupOptions{DryRun: true}, true)
	runWant(t, out, err, "rex-extensions 1.x is here. Setup can copy from it, and only reads its files:\n",
		"  - auto-show off, to "+h.Settings()+"\n",
		"  - the tabs Tasks, Changes, to plugins in "+h.Settings()+"\n",
		"  - the tree view and the folded folders of 1 repository, to "+filepath.Join(h.PluginData("changes"), "settings.json")+"\n",
		"  - never offering to install leaf, to "+h.UI()+"\n",
		"  - the state of Google Tasks, to "+filepath.Join(h.PluginData("tasks"), tasks.GoogleStateFile)+"\n",
		"  - the state of Reminders, to "+filepath.Join(h.PluginData("reminders"), tasks.RemindersStateFile)+"\n",
		`  - 2 chat threads of the tab "backend", to `+h.Database()+"\n",
		`  - 1 chat thread of the tab "Window 2b", to `,
		"Left out:\n  - the tab \"Mine\", which RaptorPack has no plugin for\n",
		"Without --dry-run, setup asks about it.\n", "Nothing was changed.")
	if strings.Contains(out, "<stop>") {
		t.Error("a dry run stopped the daemon")
	}
	h.wantSnapshot(before)

	out, err = h.run("", SetupOptions{Yes: true, Import: true}, true)
	runWant(t, out, err, "<stop>\nCopied from 1.x:\n  - auto-show off", "<unlock><start>")
	if strings.Index(out, "<start>") > strings.Index(out, "== Rex plugin") {
		t.Errorf("the daemon starts after the items:\n%s", out)
	}
	h.wantSettings(false, "tasks", "changes")
	h.wantJSON(filepath.Join(h.PluginData("changes"), "settings.json"),
		map[string]any{"tree": true, "folded": map[string]any{h.repo(): map[string]any{"src": true}}, "imported": true})
	h.wantJSON(h.UI(), map[string]any{"leaf_never": true})
	google := h.read(filepath.Join(h.PluginData("tasks"), tasks.GoogleStateFile))
	for _, part := range []string{`"streak": 4`, `"a": 2`, `"changed_at": 1734000000`, `"provider": "google"`} {
		if !strings.Contains(google, part+"\n") && !strings.Contains(google, part+",") {
			t.Errorf("%q is missing in %s", part, google)
		}
	}
	h.wantJSON(filepath.Join(h.PluginData("reminders"), tasks.RemindersStateFile),
		map[string]any{"review": map[string]any{"last": "2026-12-16", "streak": 1}, "hidden_lists": map[string]any{"L1": true}})

	first := h.thread("ws-00aa/m1")
	for _, part := range []string{"post 1: backend/claude-1 says\n  Review the parser\n", "post 2: backend/codex-1 says\n  Done:\n  all good\n"} {
		if !strings.Contains(first, part) {
			t.Errorf("%q is missing in\n%s", part, first)
		}
	}
	second := h.thread("ws-00aa/m3")
	for _, part := range []string{"backend/claude-1 says\n  Which name?\n", "an unknown agent says\n  agy-cli: parse\n", "backend/claude-3 says\n  agreed\n"} {
		if !strings.Contains(second, part) {
			t.Errorf("%q is missing in\n%s", part, second)
		}
	}
	h.wantRows("SELECT concat_ws(' ', name, role, state, block_id, folder) FROM members ORDER BY tab_id, id",
		"claude-1 plain away b1 /repo", "codex-1 partner gone b2 /repo", "claude-2 plain away  /other", "claude-3 plain gone  ", "pi-1 plain gone  ")
	h.wantRows("SELECT concat_ws(' ', instance_id, window_id, label, position, ended_at = 1700000000, closed) FROM tabs ORDER BY id",
		"i1 w1 backend 2 0 0", "i0 w2 Window 2b 1 1 1")
	if h.v1Snapshot() != v1 {
		t.Error("the import changed a file of 1.x")
	}

	// Long after, the imported threads are still there.
	ctx := context.Background()
	s, err := store.Open(ctx, h.Database())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Clean(ctx, time.Now().AddDate(1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	h.wantRows("SELECT count(*) FROM threads", "3")

	imported := h.snapshot()
	out, err = h.run("", SetupOptions{Yes: true, Import: true}, true)
	runWant(t, out, err, "Nothing of rex-extensions 1.x is left to copy.\n", "Nothing to change.")
	if strings.Contains(out, "<stop>") {
		t.Error("stopped the daemon for nothing")
	}
	h.wantSnapshot(imported)
	if h.v1Snapshot() != v1 {
		t.Error("the import changed a file of 1.x")
	}
}

func (h v1Home) wantRows(query string, want ...string) {
	h.t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, h.Database())
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var got []string
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				return err
			}
			got = append(got, row)
		}
		return rows.Err()
	})
	if err != nil || !reflect.DeepEqual(got, want) {
		h.t.Errorf("%s gives %q, %v; want %q", query, got, err, want)
	}
}

func TestImportSome(t *testing.T) {
	h := newV1Home(t)
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Neither rex-extensions 1.x nor RaptorPack 3 is here, so there is nothing to copy.\n")

	// Before 1.7, the one Tasks tab could use Apple Reminders.
	apple := `{"provider": "apple", "moves": {"x": 1.0}}`
	h.put(filepath.Join(h.sidecar, v1TasksFile), apple)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"tabs": {"order": ["Tasks", "Changes"], "hidden": {"Changes": true}}}`)
	out, err = h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "  - the tabs Reminders, to plugins", "  - the state of Reminders, to ", "<stop>\nCopied from 1.x:")
	for _, unwanted := range []string{"Google Tasks", "auto-show", "<start>", "leaf", "chat"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q in:\n%s", unwanted, out)
		}
	}
	h.wantSettings(true, "reminders")
	h.wantJSON(filepath.Join(h.PluginData("reminders"), tasks.RemindersStateFile), map[string]any{"provider": "apple", "moves": map[string]any{"x": 1}})
	if _, err := os.Stat(filepath.Join(h.PluginData("tasks"), tasks.GoogleStateFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Google Tasks got Apple's state, or %v", err)
	}
	if _, err := os.Stat(h.Database()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("made a database without chats, or %v", err)
	}
}

func TestImportBroken(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"leaf_ask": false}`)
	h.put(filepath.Join(h.sidecar, v1TasksFile), `[]`)
	h.put(filepath.Join(h.flow, "workspaces.json"), v1Spaces)
	h.put(filepath.Join(h.flow, "chat", "ws-00aa.jsonl"), "not json\n{\"id\": \"x\"}\n"+v1Chat+`{"id": "m6", "text": "half`)
	h.put(filepath.Join(h.flow, "chat", "ws-gone.jsonl"), v1Chat)

	// A file where the plugin's folder belongs makes the import fail midway.
	h.put(h.PluginData("reminders"), "")
	h.put(filepath.Join(h.sidecar, v1RemindersFile), v1Reminders)
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, true)
	runWantErr(t, err, "copying from 1.x: ")
	runWant(t, out, nil, "Left out:\n  - "+filepath.Join(h.sidecar, v1TasksFile)+", which can't be read: it isn't a JSON object\n",
		"  - 2 broken lines of "+filepath.Join(h.flow, "chat", "ws-00aa.jsonl")+"\n",
		"  - "+filepath.Join(h.flow, "chat", "ws-gone.jsonl")+", since workspaces.json has no tab for it\n",
		"\nCopied from 1.x:\n  - the tabs Changes, to plugins in "+h.Settings()+"\n  - never offering to install leaf, to "+h.UI()+"\n",
		"\nNot copied:\n  - the state of Reminders, to ", "\n  - 2 chat threads of the tab \"backend\", to ",
		"run `raptorpack setup --import`.\n", "<start>")
	if strings.Contains(out, "== Rex plugin") {
		t.Errorf("went on after the failure:\n%s", out)
	}
	h.wantSettings(true, "changes")
	if never, _ := leafNever(h.UI()); !never {
		t.Error("leaf_never wasn't copied before the failure")
	}

	if err := os.Remove(h.PluginData("reminders")); err != nil {
		t.Fatal(err)
	}
	copied := h.read(h.Settings()) + h.read(h.UI())
	out, err = h.run("", SetupOptions{Yes: true, Import: true}, true)
	runWant(t, out, err, "Copied from 1.x:\n  - the state of Reminders, to ", "\n  - 2 chat threads of the tab \"backend\", to ")
	for _, unwanted := range []string{"the tabs", "leaf"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q again in:\n%s", unwanted, out)
		}
	}
	if h.read(h.Settings())+h.read(h.UI()) != copied {
		t.Error("wrote again what was copied before the failure")
	}
	h.wantRows("SELECT count(*) FROM threads", "2")
	h.wantRows("SELECT count(*) FROM posts", "5")
}

// A broken file of 1.x or of raptorpack leaves its part out, and the rest is copied.
func TestImportLeftOut(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"auto_show": `)
	h.put(filepath.Join(h.sidecar, v1TasksFile), v1Tasks)
	h.put(filepath.Join(h.flow, "workspaces.json"), v1Spaces)
	h.put(filepath.Join(h.flow, "chat", "ws-00aa.jsonl"), v1Chat)
	h.put(h.Database(), "not a database, though it's there")
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Left out:\n  - "+filepath.Join(h.sidecar, "settings.json")+", which can't be read: it isn't JSON\n",
		"  - the chats, since ", "Copied from 1.x:\n  - the state of Google Tasks, to ")
	if strings.Contains(out, "chat thread") {
		t.Errorf("offered the chats:\n%s", out)
	}

	h.put(filepath.Join(h.sidecar, "settings.json"), `{"auto_show": false, "leaf_ask": false}`)
	h.put(h.Settings(), "plugins = [\n")
	out, err = h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Left out:\n  - auto-show and the tabs, since "+h.Settings()+": ", "Copied from 1.x:\n  - never offering to install leaf, to ")
	if strings.Contains(out, "auto-show off") {
		t.Errorf("offered auto-show:\n%s", out)
	}
	if got := h.read(h.Settings()); got != "plugins = [\n" {
		t.Errorf("config.toml has %q", got)
	}
}

// 1.x shows Changes without settings.json, also once the switch commented out
// its line.
func TestImportNoSettings(t *testing.T) {
	for name, init := range map[string]string{
		"loaded":   "require(\"extensions.rex-sidecar\")\n",
		"switched": switchMarker + "require('extensions.rex-sidecar')\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newV1Home(t)
			h.put(h.init, init)
			h.put(filepath.Join(h.sidecar, v1TasksFile), v1Tasks)
			out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
			runWant(t, out, err, "Copied from 1.x:\n  - the tabs Changes, to plugins in "+h.Settings()+"\n  - the state of Google Tasks, to ")
			h.wantSettings(true, "changes")
		})
	}
	// A pull on main removed the folder.
	t.Run("no folder", func(t *testing.T) {
		h := newV1Home(t)
		h.put(h.init, switchMarker+"require(\"extensions.rex-sidecar\")\n")
		out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
		runWant(t, out, err, "Copied from 1.x:\n  - the tabs Changes, to plugins in "+h.Settings()+"\n")
		h.wantSettings(true, "changes")
	})
}

// A checkout of raptorpack in Rex's extensions folder can keep a rex-sidecar
// folder, which isn't 1.x as long as init.lua doesn't load it.
func TestImportCheckout(t *testing.T) {
	for name, init := range map[string]string{
		"no init.lua": "",
		"comment":     "-- require(\"extensions.rex-sidecar\")\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newV1Home(t)
			if init != "" {
				h.put(h.init, init)
			}
			h.put(filepath.Join(h.sidecar, "init.lua"), "-- stub\n")
			out, err := h.run("", SetupOptions{DryRun: true}, false)
			runWant(t, out, err)
			out2, err := h.run("", SetupOptions{Yes: true}, false)
			runWant(t, out2, err)
			for _, unwanted := range []string{"rex-extensions 1.x", "setup --import", "the tabs"} {
				if strings.Contains(out+out2, unwanted) {
					t.Errorf("%q in:\n%s%s", unwanted, out, out2)
				}
			}
			out, err = h.run("", SetupOptions{Yes: true, Import: true}, false)
			runWant(t, out, err, "Neither rex-extensions 1.x nor RaptorPack 3 is here, so there is nothing to copy.\n")
			if set, err := settingsSet(h.Settings()); err != nil || set["plugins"] {
				t.Errorf("config.toml has plugins, or %v", err)
			}
		})
	}
}

// 1.x reads null as nil, so these stay on.
func TestImportNull(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"auto_show": null, "leaf_ask": null, "tabs": {"hidden": {"Changes": null}}}`)
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Copied from 1.x:\n  - the tabs Changes, to plugins in "+h.Settings()+"\n")
	for _, unwanted := range []string{"auto-show", "leaf"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q in:\n%s", unwanted, out)
		}
	}
	h.wantSettings(true, "changes")
	if never, _ := leafNever(h.UI()); never {
		t.Error("leaf_ask null became leaf_never")
	}
}

// A ui.json that can't be read leaves its part out, and isn't replaced.
func TestImportUnreadableUI(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"leaf_ask": false}`)
	const ui = `{"instance_id": "i1", "panes": {}}`
	h.put(h.UI(), ui)
	if err := os.Chmod(h.UI(), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(h.UI(), 0o644) })
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Left out:\n  - never offering to install leaf, since open "+h.UI()+": permission denied\n",
		"Copied from 1.x:\n  - the tabs Changes, to ")
	if info, err := os.Lstat(h.UI()); err != nil || info.Mode().Perm() != 0 {
		t.Fatalf("ui.json was replaced: %v, %v", info, err)
	}
	if err := os.Chmod(h.UI(), 0o644); err != nil {
		t.Fatal(err)
	}
	editWant(t, h.UI(), ui, 0o644)
}

// Changes' settings that can't be read leave their part out, and aren't replaced.
func TestImportUnreadableChanges(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"tree": true, "leaf_ask": false}`)
	path := changes.SettingsFile(h.PluginData("changes"))
	const saved = `{"tree": false, "folded": {"/x": {"src": true}}}`
	h.put(path, saved)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Left out:\n  - the tree view, since open "+path+": permission denied\n",
		"Copied from 1.x:\n  - the tabs Changes, to ", "\n  - never offering to install leaf, to ")
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0 {
		t.Fatalf("settings.json was replaced: %v, %v", info, err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	editWant(t, path, saved, 0o644)
}

// What the user changes after an import stays.
func TestImportOnce(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"tree": true, "leaf_ask": false, "folded_dirs": {"`+h.repo()+`": {"src": true}}}`)
	h.put(h.UI(), "null")
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Copied from 1.x:\n  - the tabs Changes, to plugins in ",
		"\n  - the tree view and the folded folders of 1 repository, to ", "\n  - never offering to install leaf, to ")
	h.wantJSON(h.UI(), map[string]any{"leaf_never": true})

	dir := h.PluginData("changes")
	err = changes.ChangeSaved(dir, func(s *changes.Saved) { s.Tree, s.Folded = false, nil })
	if err != nil {
		t.Fatal(err)
	}
	changed := h.read(changes.SettingsFile(dir))
	out, err = h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Nothing of rex-extensions 1.x is left to copy.\n")
	if got := h.read(changes.SettingsFile(dir)); got != changed {
		t.Errorf("the import changed %s to %s", changed, got)
	}
}

func TestImportExisting(t *testing.T) {
	h := newV1Home(t)
	h.putAll()
	h.put(h.Settings(), "plugins = [\"changes\"]\n\n[sidecar]\nauto_show = true\n")
	h.put(filepath.Join(h.PluginData("changes"), "settings.json"), `{"tree": false, "folded": {"`+h.repo()+`": {"lib": true}}}`)
	h.put(filepath.Join(h.PluginData("tasks"), tasks.GoogleStateFile), `{"changed_at": 5}`)
	h.put(h.UI(), `{"instance_id": "i1", "panes": {}, "leaf_never": false}`)

	out, err := h.run("", SetupOptions{DryRun: true, Import: true}, true)
	runWant(t, out, err, "  - the tree view, to ", "  - never offering to install leaf", "  - the state of Reminders")
	for _, unwanted := range []string{"auto-show", "the tabs", "Google Tasks", "Without --dry-run"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q in:\n%s", unwanted, out)
		}
	}
	out, err = h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Copied from 1.x:")
	h.wantSettings(true, "changes")
	h.wantJSON(filepath.Join(h.PluginData("changes"), "settings.json"),
		map[string]any{"tree": true, "folded": map[string]any{h.repo(): map[string]any{"lib": true}}, "imported": true})
	editWant(t, filepath.Join(h.PluginData("tasks"), tasks.GoogleStateFile), `{"changed_at": 5}`, 0o644)
	h.wantJSON(h.UI(), map[string]any{"instance_id": "i1", "panes": map[string]any{}, "leaf_never": true})

	// A daemon that ran beside 1.x has the tab and a name already.
	h2 := newV1Home(t)
	h2.putAll()
	ctx := context.Background()
	if err := os.MkdirAll(h2.State, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(ctx, h2.Database())
	if err != nil {
		t.Fatal(err)
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO tabs (instance_id, session_id, session_label, window_id, label, position)
			VALUES ('i1', 's1', 'work', 'w1', 'api', 1);
			INSERT INTO members (tab_id, agent, number, state, block_id) VALUES (1, 'claude', 1, 'here', 'b9')`)
		return err
	})
	if err = errors.Join(err, s.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := h2.run("", SetupOptions{Yes: true, Import: true}, false); err != nil {
		t.Fatal(err)
	}
	h2.wantRows("SELECT label FROM tabs ORDER BY id", "api", "Window 2b")
	h2.wantRows("SELECT concat_ws(' ', name, state, block_id) FROM members WHERE tab_id = 1 ORDER BY id",
		"claude-1 here b9", "codex-1 gone b2", "claude-2 away ", "claude-3 gone ")
	if got := h2.thread("ws-00aa/m1"); !strings.Contains(got, "api/claude-1 says\n  Review the parser\n") {
		t.Error(got)
	}
}

func TestImportDaemon(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"leaf_ask": false}`)
	before := h.snapshot()

	var out strings.Builder
	o := SetupOptions{Yes: true, Import: true}
	o.StopDaemon = func() (func(), bool, error) { return nil, true, errors.New("it doesn't answer") }
	o.StartDaemon = func() error {
		out.WriteString("<start>")
		return nil
	}
	err := Setup(NewEnv(h.Paths, hookBinary), o, strings.NewReader(""), &out)
	runWantErr(t, err, "nothing was copied, since the daemon doesn't stop: it doesn't answer")
	if strings.Contains(out.String(), "<start>") {
		t.Error(out.String())
	}
	h.wantSnapshot(before)

	o.StopDaemon = func() (func(), bool, error) {
		if _, err := os.Stat(h.UI()); err == nil {
			t.Error("wrote before the daemon stopped")
		}
		out.WriteString("<stop>")
		return func() { out.WriteString("<unlock>") }, true, nil
	}
	o.StartDaemon = func() error {
		if never, _ := leafNever(h.UI()); !never {
			t.Error("started the daemon before the import")
		}
		return errors.New("no binary")
	}
	out.Reset()
	err = Setup(NewEnv(h.Paths, hookBinary), o, strings.NewReader(""), &out)
	runWant(t, out.String(), err, "<stop>\nCopied from 1.x:", "<unlock>The daemon didn't start again: no binary.")
}

func TestImportQuestion(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.sidecar, "settings.json"), `{"auto_show": false}`)
	out, err := h.run("", SetupOptions{Yes: true}, true)
	runWant(t, out, err, "  - auto-show off", "Run `raptorpack setup --import` to copy it.\n")
	out, err = h.run("", SetupOptions{Only: []string{"rex-plugin"}, Yes: true}, true)
	runWant(t, out, err)
	if strings.Contains(out, "1.x") {
		t.Error(out)
	}
	_, err = h.run("", SetupOptions{Only: []string{"rex"}, Yes: true, Import: true}, true)
	if !errors.Is(err, ErrUnknownItem) {
		t.Errorf("got the error %v", err)
	}
	if _, err := os.Stat(h.Settings()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("imported without --import, or %v", err)
	}

	out, err = h.run("n\n\nn\n", SetupOptions{}, true)
	runWant(t, out, err, "Copy it? The daemon stops for this, and starts again. [y/N] It stays as it is.\n")
	if _, err := os.Stat(h.Settings()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("imported after no, or %v", err)
	}
	out, err = h.run("y\n\nn\n", SetupOptions{}, true)
	runWant(t, out, err, "<stop>\nCopied from 1.x:\n  - auto-show off", "<start>", "Nothing to change.")
	h.wantSettings(false, "changes")
}

// writeOnRead runs write before the first answer is read.
type writeOnRead struct {
	write func()
	in    *strings.Reader
}

func (r *writeOnRead) Read(p []byte) (int, error) {
	if r.write != nil {
		r.write()
		r.write = nil
	}
	return r.in.Read(p)
}

// A reply that 1.x writes while setup asks is copied too.
func TestImportReadsAgainAfterTheQuestion(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.flow, "workspaces.json"), v1Spaces)
	chat := filepath.Join(h.flow, "chat", "ws-00aa.jsonl")
	first, _, _ := strings.Cut(v1Chat, "\n")
	h.put(chat, first+"\n")
	in := &writeOnRead{write: func() { h.put(chat, first+"\n"+strings.Split(v1Chat, "\n")[1]+"\n") }, in: strings.NewReader("y\n\nn\n")}
	var out strings.Builder
	o := SetupOptions{StopDaemon: func() (func(), bool, error) { return func() {}, false, nil }}
	err := Setup(NewEnv(h.Paths, hookBinary), o, in, &out)
	runWant(t, out.String(), err, "Copied from 1.x:\n  - 1 chat thread of the tab \"backend\"")
	if got := h.thread("ws-00aa/m1"); !strings.Contains(got, "all good") {
		t.Errorf("the reply isn't there:\n%s", got)
	}
}

// The extensions of 1.x are a link to a checkout.
func TestImportLinkedExtensions(t *testing.T) {
	h := newV1Home(t)
	checkout := filepath.Join(h.Home, "src", "rex-extensions")
	h.put(filepath.Join(checkout, "rex-sidecar", "settings.json"), `{"tree": true}`)
	h.link(checkout, filepath.Dir(h.sidecar))
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Copied from 1.x:\n  - the tabs Changes, to plugins in ", "\n  - the tree view, to ")
}

// Setup replaced that link with a folder of its own.
func TestImportReplacedExtensions(t *testing.T) {
	for name, target := range map[string]string{"absolute": "HOME/src/rex-extensions", "relative": "../../src/rex-extensions"} {
		t.Run(name, func(t *testing.T) {
			h := newV1Home(t)
			checkout := filepath.Join(h.Home, "src", "rex-extensions")
			h.put(filepath.Join(checkout, "rex-sidecar", "settings.json"), `{"tree": true}`)
			h.put(filepath.Join(checkout, "rex-sidecar", v1TasksFile), v1Tasks)
			h.put(filepath.Join(checkout, "rex-crab-pond", "settings.json"), `{"auto_show": false}`)
			h.put(filepath.Join(checkout, "rex-resume", "settings.json"), `{"mode": "any_full"}`)
			h.put(filepath.Join(h.extensions(), "raptorpack", "config.lua"), "-- ours\n")
			r, err := loadRecord(h.Home, h.Installed())
			if err != nil {
				t.Fatal(err)
			}
			r.Replaced[h.extensions()] = strings.ReplaceAll(target, "HOME", h.Home)
			if err := r.save(); err != nil {
				t.Fatal(err)
			}
			out, err := h.run("", SetupOptions{DryRun: true, Import: true}, false)
			runWant(t, out, err, "  - the tabs Changes, to plugins in ", "  - the tree view, to ", "  - the state of Google Tasks, to ",
				"  - the crab pond's auto-show off, to ", "  - "+resumeOff, "  - rex-resume's mode any_full, to ")
		})
	}
}

const (
	resumeOn  = "resume after a Rex restart on, to "
	resumeOff = "resume after a Rex restart off, to "
)

func TestImportResume(t *testing.T) {
	const line = "require(\"extensions.rex-resume\")\n"
	const sidecar = "require(\"extensions.rex-sidecar\")\n"
	for _, test := range []struct {
		name, init, toml string
		folder           bool
		want, set        bool
	}{
		{name: "active", init: line, folder: true, want: true, set: true},
		{name: "loaded in another way", init: "local r = require('extensions.rex-resume')\n", folder: true, want: true, set: true},
		{name: "switched off", init: switchMarker + line, folder: true, want: true, set: true},
		{name: "switched off, no folder", init: switchMarker + sidecar + switchMarker + line, want: true, set: true},
		{name: "switched off by v3", init: v3Off + line, want: true, set: true},
		{name: "commented by the user", init: sidecar + "-- " + line, set: true},
		{name: "commented by the user, only the folder", init: "-- " + line, folder: true, set: true},
		{name: "missing, 1.x active", init: "require(\"extensions.rex-flow\")\n", set: true},
		{name: "missing, 1.x switched off", init: switchMarker + sidecar, set: true},
		{name: "missing, 1.x switched off by v3", init: v3Off + sidecar, set: true},
		{name: "missing, only the folder", init: "-- mine\n", folder: true, set: true},
		{name: "no init.lua", folder: true, set: true},
		{name: "on in config.toml", init: sidecar, toml: "[resume]\nenabled = true\n", want: true, set: true},
		{name: "no 1.x", init: "require(\"annorex\").setup{}\n", want: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newV1Home(t)
			if test.init != "" {
				h.put(h.init, test.init)
			}
			if test.folder {
				h.put(filepath.Join(h.extensions(), "rex-resume", "init.lua"), "-- stub\n")
			}
			if test.toml != "" {
				h.put(h.Settings(), test.toml)
			}
			out, err := h.run("", SetupOptions{DryRun: true, Import: true}, false)
			runWant(t, out, err)
			offers := test.set && test.toml == ""
			for text, want := range map[string]bool{resumeOn: offers && test.want, resumeOff: offers && !test.want} {
				if strings.Contains(out, text) != want {
					t.Errorf("%q is offered: %v, want %v:\n%s", text, !want, want, out)
				}
			}
			v1 := findV1(context.Background(), h.Paths, time.Now())
			for _, part := range v1.parts {
				if err := part.copy(&importRun{ctx: context.Background(), p: h.Paths}); err != nil {
					t.Fatal(err)
				}
			}
			c, err := config.Load(h.Settings())
			if err != nil || c.Resume.Enabled != test.want {
				t.Errorf("config.toml has resume %v, %v; want %v", c.Resume.Enabled, err, test.want)
			}
			if set, err := settingsSet(h.Settings()); err != nil || set["resume.enabled"] != test.set {
				t.Errorf("resume.enabled is set: %v, %v; want %v", set["resume.enabled"], err, test.set)
			}
			if v1 := findV1(context.Background(), h.Paths, time.Now()); len(v1.parts) > 0 {
				t.Errorf("a second run offers %s", whatOf(v1.parts))
			}
		})
	}
}

// The line of rex-resume is gone after the import, and resume stays on.
func TestImportResumeLineDeleted(t *testing.T) {
	const sidecar = switchMarker + "require(\"extensions.rex-sidecar\")\n"
	h := newV1Home(t)
	h.put(h.init, sidecar+switchMarker+"require(\"extensions.rex-resume\")\n")
	runWant(t, h.importAll(), nil, "  - "+resumeOn+h.Settings()+"\n")
	h.put(h.init, sidecar)
	runWant(t, h.importAll(), nil, "Nothing of rex-extensions 1.x is left to copy.\n")
	if c, err := config.Load(h.Settings()); err != nil || !c.Resume.Enabled {
		t.Errorf("config.toml has %+v, %v; want resume on", c.Resume, err)
	}
}

func TestImportResumeLeftOut(t *testing.T) {
	const programs, native = "rex-resume's programs, which", "rex-resume's native, which"
	h := newV1Home(t)
	h.put(h.init, switchMarker+"require(\"extensions.rex-resume\")\n")
	settings := filepath.Join(h.extensions(), "rex-resume", "settings.json")
	h.put(settings, `{"programs": ["nvim"], "native": "off"}`)
	out, err := h.run("", SetupOptions{DryRun: true}, false)
	runWant(t, out, err, "Left out:\n  - "+programs+" RaptorPack has no setting for\n  - "+native+" RaptorPack has no setting for\n")
	h.put(settings, `{"mode": "any_full"}`)
	out, err = h.run("", SetupOptions{DryRun: true}, false)
	runWant(t, out, err, "rex-resume's mode any_full")
	wantNone(t, out, programs, native)
}

func TestImportResumeMode(t *testing.T) {
	for _, test := range []struct{ name, saved, toml, want, says string }{
		{name: "allow_full", saved: `{"mode": "allow_full"}`, want: "allow_full"},
		{name: "allow_name", saved: `{"mode": "allow_name"}`, want: "allow_name", says: "  - rex-resume's mode allow_name, to "},
		{name: "any_full", saved: `{"mode": "any_full"}`, want: "any_full", says: "  - rex-resume's mode any_full, to "},
		{name: "none", saved: `{}`, want: "allow_full"},
		{name: "unknown", saved: `{"mode": "all"}`, want: "allow_full", says: "  - rex-resume's mode \"all\", which RaptorPack doesn't know\n"},
		{name: "in config.toml", saved: `{"mode": "any_full"}`, toml: "[resume]\nmode = \"allow_name\"\n", want: "allow_name"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newV1Home(t)
			h.put(h.init, switchMarker+"require(\"extensions.rex-resume\")\n")
			h.put(filepath.Join(h.extensions(), "rex-resume", "settings.json"), test.saved)
			if test.toml != "" {
				h.put(h.Settings(), test.toml)
			}
			before := h.v1Snapshot()
			out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
			runWant(t, out, err, test.says)
			if test.says == "" && strings.Contains(out, "rex-resume's mode") {
				t.Errorf("names the mode:\n%s", out)
			}
			if c, err := config.Load(h.Settings()); err != nil || string(c.Resume.Mode) != test.want || !c.Resume.Enabled {
				t.Errorf("config.toml has %+v, %v; want the mode %s", c.Resume, err, test.want)
			}
			if h.v1Snapshot() != before {
				t.Error("the import changed a file of 1.x")
			}
		})
	}
}

// What can't be read isn't taken for a missing line.
func TestImportResumeUnreadable(t *testing.T) {
	h := newV1Home(t)
	h.put(filepath.Join(h.extensions(), "rex-resume", "settings.json"), `{"mode": "any_full"}`)
	if err := os.MkdirAll(h.init, 0o755); err != nil {
		t.Fatal(err)
	}
	v1 := findV1(context.Background(), h.Paths, time.Now())
	if len(v1.skipped) != 1 || !strings.HasPrefix(v1.skipped[0], "whether rex-resume is on, since ") || strings.Contains(whatOf(v1.parts), resumeOff) {
		t.Errorf("offers %s, and leaves out %q", whatOf(v1.parts), v1.skipped)
	}

	h = newV1Home(t)
	h.put(h.init, "require(\"extensions.rex-flow\")\n")
	h.put(h.Settings(), "broken")
	out, err := h.run("", SetupOptions{DryRun: true, Import: true}, false)
	runWant(t, out, err, "Left out:\n  - the settings of rex-resume, since "+h.Settings()+": ")
}

// The daemon takes the imported tab back, and its agent its name.
func TestImportThenSync(t *testing.T) {
	h := newV1Home(t)
	h.putAll()
	if _, err := h.run("", SetupOptions{Yes: true, Import: true}, false); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, err := store.Open(ctx, h.Database())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	all := threads.New(s)
	seen := threads.Seen{Connected: true, Instance: "i1", Tabs: []threads.SeenTab{{
		ID: "w1", Label: "backend", SessionID: "s1", Session: "work", Position: 2,
		Panes: []threads.SeenPane{{ID: "b1", Folder: "/repo", Agent: "claude", PID: 42, Started: 7}},
	}}}
	if err := all.Sync(ctx, seen, time.Now()); err != nil {
		t.Fatal(err)
	}
	m, err := all.MemberIn(ctx, "b1")
	if err != nil || m.Name != "claude-1" || m.State != threads.Here {
		t.Fatalf("b1 has %+v, %v", m, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	h.wantRows("SELECT concat_ws(' ', window_id, coalesce(ended_at, 'open')) FROM tabs WHERE window_id = 'w1'", "w1 open")
	h.wantRows("SELECT count(*) FROM tabs", "2")

	s, err = store.Open(ctx, h.Database())
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT id FROM threads WHERE imported = 'ws-00aa/m1'`).Scan(&id)
	})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := threads.New(s).Read(ctx, threads.Caller{Author: threads.Agent, Member: m.ID, Tab: m.Tab}, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := deliver.Thread(thread, hookBinary); !strings.Contains(got, "post 1: claude-1 says\n") {
		t.Error(got)
	}
}

func (h v1Home) wantPondAutoShow(want bool) {
	h.t.Helper()
	if c, err := config.Load(h.Settings()); err != nil || c.Pond.AutoShow != want {
		h.t.Errorf("config.toml has the pond's auto-show %v, %v; want %v", c.Pond.AutoShow, err, want)
	}
}

func TestImportPond(t *testing.T) {
	const part = "the crab pond's auto-show off, to "
	pondSettings := func(h v1Home) string { return filepath.Join(h.extensions(), "rex-crab-pond", "settings.json") }

	h := newV1Home(t)
	h.put(pondSettings(h), `{"auto_show": false}`)
	before := h.v1Snapshot()
	out, err := h.run("", SetupOptions{DryRun: true, Import: true}, false)
	runWant(t, out, err, "  - "+part+h.Settings()+"\n")
	out, err = h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Copied from 1.x:\n  - "+part)
	editWant(t, h.Settings(), "[pond]\nauto_show = false\n", 0o644)
	h.wantPondAutoShow(false)
	out, err = h.run("", SetupOptions{Yes: true, Import: true}, false)
	runWant(t, out, err, "Nothing of rex-extensions 1.x is left to copy.\n")
	if got := h.v1Snapshot(); got != before {
		t.Errorf("1.x changed:\n%s", got)
	}

	for name, c := range map[string]struct{ pond, settings string }{
		"on":          {`{"auto_show": true}`, ""},
		"no key":      {`{}`, ""},
		"null":        {`{"auto_show": null}`, ""},
		"already set": {`{"auto_show": false}`, "[pond]\nauto_show = true\n"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newV1Home(t)
			h.put(pondSettings(h), c.pond)
			if c.settings != "" {
				h.put(h.Settings(), c.settings)
			}
			out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
			runWant(t, out, err, "Nothing of rex-extensions 1.x is left to copy.\n")
			h.wantPondAutoShow(true)
		})
	}

	t.Run("no file", func(t *testing.T) {
		h := newV1Home(t)
		h.put(filepath.Join(h.sidecar, "settings.json"), `{"auto_show": false}`)
		out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
		runWant(t, out, err, "Copied from 1.x:\n  - auto-show off")
		if strings.Contains(out, "crab pond") {
			t.Errorf("offered the pond:\n%s", out)
		}
		h.wantPondAutoShow(true)
	})
	t.Run("broken settings", func(t *testing.T) {
		h := newV1Home(t)
		h.put(pondSettings(h), `{"auto_show": false}`)
		h.put(h.Settings(), "broken")
		out, err := h.run("", SetupOptions{DryRun: true, Import: true}, false)
		runWant(t, out, err, "Left out:\n  - the crab pond's auto-show, since "+h.Settings()+": ")
	})
}
