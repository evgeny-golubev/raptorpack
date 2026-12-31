package setup

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const runSettings = `{
  "env": {
    "TOKEN": "secret",
    "OTHER": "1"
  },
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "theirs"}]}
    ]
  },
  "model": "opus",
  "statusLine": {"type": "command", "command": "mine"}
}
`

// newRunHome has Claude and Codex installed, with files of their own.
func newRunHome(t *testing.T) (h itemHome, codex string) {
	t.Helper()
	h = newItemHome(t)
	hookStub(t, "claude", "2.1.347 (Claude Code)", "0")
	hookStub(t, "codex", "codex-cli 0.177.4", "0")
	codex = filepath.Join(h.Home, ".codex", "hooks.json")
	editPut(t, h.json, runSettings, 0o640)
	editPut(t, h.init, "theirs()", 0o644)
	editPut(t, codex, "{}", 0o644)
	return h, codex
}

func install(items []Item, o SetupOptions, in io.Reader, out io.Writer) error {
	return newDialog(o, in, out).install(items, o)
}

func uninstall(items []Item, p paths.Paths, o UninstallOptions, stop func() (func(), error), in io.Reader, out io.Writer) error {
	return newRemoval(o, in, out).uninstall(items, p, o, stop)
}

// stopping is an uninstall's stop that calls f, and locks nothing.
func stopping(f func() error) func() (unlock func(), err error) {
	return func() (func(), error) { return func() {}, f() }
}

func (h itemHome) setup(answers string, o SetupOptions) (string, error) {
	h.t.Helper()
	var out strings.Builder
	err := Setup(NewEnv(h.Paths, hookBinary), o, strings.NewReader(answers), &out)
	return out.String(), err
}

func (h itemHome) uninstall(answers string, o UninstallOptions) (string, error) {
	h.t.Helper()
	var out strings.Builder
	stop := func() error {
		out.WriteString("<stop>")
		return nil
	}
	err := Uninstall(NewEnv(h.Paths, hookBinary), o, stopping(stop), strings.NewReader(answers), &out)
	return out.String(), err
}

func runWant(t *testing.T, out string, err error, parts ...string) {
	t.Helper()
	if err != nil {
		t.Errorf("%v after:\n%s", err, out)
	}
	for _, part := range parts {
		if !strings.Contains(out, part) {
			t.Errorf("%q is missing in:\n%s", part, out)
		}
	}
}

func runWantErr(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("got the error %v, want %q", err, part)
	}
}

func TestRunSetupAndUninstall(t *testing.T) {
	h, _ := newRunHome(t)
	before := h.snapshot()

	out, err := h.setup("", SetupOptions{DryRun: true})
	runWant(t, out, err, "Pi extension: can't be installed: pi isn't installed", "== Rex plugin\nCreate ",
		" files in "+h.LuaPlugin()+"\nChange "+h.init+"\n+ -- raptorpack:begin\n+ require(", "\n+ -- raptorpack:end\nThe file as it is now is kept as "+h.init+backupSuffix+"\n",
		"Change "+h.json+"\n+ hooks.SessionStart: {\"hooks\":[{",
		"Nothing was changed.")
	if strings.Contains(out, "theirs") || strings.Contains(out, "The plugin's entry") {
		t.Errorf("shows the user's lines or a whole new file:\n%s", out)
	}
	h.wantSnapshot(before)

	out, err = h.setup("\nn\n", SetupOptions{})
	runWant(t, out, err, "  1 [x] Rex plugin         not installed\n", "  5 [ ] Pi extension       can't be installed: pi isn't installed\n")
	h.wantSnapshot(before)
	for _, answers := range []string{"", "\n", "\ny"} {
		_, err = h.setup(answers, SetupOptions{})
		runWantErr(t, err, "nothing was changed")
		h.wantSnapshot(before)
	}

	out, err = h.setup("\ny\n", SetupOptions{})
	runWant(t, out, err, "\nInstalled: Rex plugin, Claude Code hooks, Codex hooks, Codex skills.\n", "\nNext steps:\n- Trust the hooks in Codex", "\nRex Server doesn't answer: ", "\nRun `rex config reload`.\n")
	if strings.Contains(out, "secret") || strings.Contains(out, "theirs") {
		t.Errorf("shows more of settings.json than it needs:\n%s", out)
	}
	for _, id := range []string{"rex-plugin", "hooks-claude", "hooks-codex"} {
		h.hookState(id, hookBinary, Current, "")
	}

	installed := h.snapshot()
	out, err = h.setup("\n", SetupOptions{})
	runWant(t, out, err, "Claude Code hooks  installed\n", "Nothing to change.\n")
	out, err = h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Nothing to change.\n")
	out, err = h.uninstall("n\n", UninstallOptions{})
	runWant(t, out, err, "\nDelete ", " files in "+h.LuaPlugin()+"\n", "\n- hooks.Stop: ", "Remove all this?")
	if strings.Contains(out, "<stop>") || strings.Contains(out, "secret") {
		t.Error(out)
	}
	h.wantSnapshot(installed)

	out, err = h.uninstall("y\n", UninstallOptions{})
	runWant(t, out, err, "<stop>\nRemoved: Codex skills, Codex hooks, Claude Code hooks, Rex plugin.\n", "\nRex Server doesn't answer: ", "\nRun `rex config reload`.\n")
	h.wantSnapshot(before)
	out, err = h.uninstall("", UninstallOptions{})
	runWant(t, out, err, "No item is installed.\n<stop>")
	h.wantSnapshot(before)
}

func TestRunChoice(t *testing.T) {
	h, codex := newRunHome(t)
	out, err := h.setup("1, 20 5 2 11\n\ny\n", SetupOptions{})
	runWant(t, out, err, `There is no item "20".`, "Pi extension can't be installed: pi isn't installed.", "  2 [ ] Claude", "\nInstalled: Codex hooks.\n")
	editWant(t, h.json, runSettings, 0o640)
	editWant(t, h.init, "theirs()", 0o644)
	if err := os.Remove(filepath.Join(os.Getenv("PATH"), "codex")); err != nil {
		t.Fatal(err)
	}

	out, err = h.setup("y\n", SetupOptions{Only: []string{"hooks-claude"}})
	runWant(t, out, err, "\nInstalled: Claude Code hooks.\n")
	if strings.Contains(out, "Next steps") {
		t.Errorf("Claude needs no next step:\n%s", out)
	}
	h.hookState("hooks-codex", hookBinary, Current, "")

	before := h.snapshot()
	for _, only := range [][]string{{""}, {"rex-plugin", "nope"}} {
		_, err = h.setup("", SetupOptions{Yes: true, Only: only})
		runWantErr(t, err, "the items are rex-plugin, hooks-claude, hooks-codex, hooks-agy, hooks-pi, hooks-opencode, hooks-grok, statusline-claude, statusline-agy, pi-status, skills-codex, skills-agy, skills-pi, skills-opencode, skills-grok, claude-plugin")
		if !errors.Is(err, ErrUnknownItem) {
			t.Errorf("%q: %v", only, err)
		}
	}
	_, err = h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin", "hooks-agy"}})
	runWantErr(t, err, "Antigravity hooks can't be installed: agy isn't installed")
	h.wantSnapshot(before)
	if _, err := os.Stat(codex); err != nil {
		t.Error(err)
	}
}

func TestRunPluginItemsAreSettings(t *testing.T) {
	h, _ := newRunHome(t)
	doctorRex(t)
	before := h.snapshot()
	for id, key := range map[string]string{
		"plugin-changes": "plugins.changes", "plugin-tasks": "plugins.tasks", "plugin-reminders": "plugins.reminders", "plugin-pond": "pond.auto_show",
	} {
		if v, err := config.Parse(key, "on"); err != nil || v != true {
			t.Errorf("%s: %v, %v", key, v, err)
		}
		for _, o := range []SetupOptions{{Yes: true, Only: []string{"rex-plugin", id}}, {DryRun: true, Only: []string{id}}, {Only: []string{id}}} {
			out, err := h.setup("y\n", o)
			runWantErr(t, err, `"`+id+`", since it is a setting now: run `+"`raptorpack settings set "+key+" on`")
			if !errors.Is(err, ErrUnknownItem) || out != "" {
				t.Errorf("%s: %v\n%s", id, err, out)
			}
		}
	}
	h.wantSnapshot(before)
	if _, err := os.Lstat(h.Config); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v", h.Config, err)
	}

	const settings = "# mine\nplugins = [\"tasks\", \"changes\"]\n"
	editPut(t, h.Settings(), settings, 0o644)
	noPlugin := func(text string) {
		t.Helper()
		for _, name := range []string{"Changes plugin", "Tasks plugin", "Reminders plugin", "ond plugin", h.Settings()} {
			if strings.Contains(text, name) {
				t.Errorf("%q is in:\n%s", name, text)
			}
		}
		editWant(t, h.Settings(), settings, 0o644)
	}
	out, err := h.setup("\ny\n", SetupOptions{})
	runWant(t, out, err, " 16 [ ] Claude Code plugin ", "Installed: Rex plugin, ")
	noPlugin(out)
	for _, it := range h.doctor().Items {
		if strings.HasPrefix(it.ID, "plugin-") {
			t.Errorf("doctor lists %+v", it)
		}
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: ")
	noPlugin(out)
	h.wantSnapshot(before)
}

func TestRunShowsFolders(t *testing.T) {
	h := newItemHome(t)
	lua, sub := h.LuaPlugin(), filepath.Join(h.LuaPlugin(), "sub")
	items := func(text string, files int) []Item {
		t.Helper()
		var changes []change
		for i := range files {
			changes = append(changes, wholeFile(filepath.Join(lua, fmt.Sprintf("%d.lua", i)), []byte(text)))
		}
		for i := range 5 {
			changes = append(changes, wholeFile(filepath.Join(sub, fmt.Sprintf("%d.lua", i)), []byte("sub")))
		}
		items, err := withRecord(h.Paths, []Item{{ID: "a", Title: "A", changes: append(changes, markedBlock(h.init, "--", "x()"))}})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	// lines has a line for each of the first n files of the folder.
	lines := func(verb, folder, end string, n int) (all string) {
		for i := range n {
			all += verb + " " + filepath.Join(folder, fmt.Sprintf("%d.lua", i)) + end + "\n"
		}
		return all
	}
	before := h.snapshot()

	out, err := runInstall(items("1", 6), "", SetupOptions{Yes: true})
	runWant(t, out, err, "== A\nCreate 6 files in "+lua+"\n"+lines("Create", sub, " (1 lines)", 5)+"Create "+h.init+" (3 lines)\n+ -- raptorpack:begin\n")

	out, err = runInstall(items("2", 12), "", SetupOptions{Yes: true})
	runWant(t, out, err, "== A\n"+lines("Replace", lua, " (1 lines)", 6)+"Create 6 files in "+lua+"\n")

	// An edited file is named, and the others are counted without it.
	edited := filepath.Join(lua, "3.lua")
	editPut(t, edited, "mine", 0o644)
	out, err = h.runUninstall(items("2", 12), "y\n", false)
	runWant(t, out, err, "Delete 11 files in "+lua+"\n", "Delete "+edited+"\n", lines("Delete", sub, "", 5))
	if strings.Contains(out, "Delete "+filepath.Join(lua, "4.lua")) {
		t.Error(out)
	}
	h.wantSnapshot(before)
}

func TestRunFailureMidway(t *testing.T) {
	h := newItemHome(t)
	before := h.snapshot()
	name := strings.Repeat("x", 250) // too long for the temporary file beside it
	items := func() []Item {
		items, err := withRecord(h.Paths, []Item{
			{ID: "a", Title: "A", changes: []change{wholeFile(h.lua, []byte("a"))}},
			{ID: "b", Title: "B", changes: []change{wholeFile(filepath.Join(h.Home, name), []byte("b"))}},
			{ID: "c", Title: "C", changes: []change{jsonEntries(h.json, itemHook("Stop", 1))}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	var out strings.Builder
	err := install(items(), SetupOptions{Yes: true}, strings.NewReader(""), &out)
	runWantErr(t, err, "B: ")
	runWant(t, out.String(), nil, "Installed: A.\n", "Not done: B, C.\n", "`raptorpack setup --only b,c`")
	if _, err := os.Lstat(h.json); !os.IsNotExist(err) {
		t.Errorf("%s: %v", h.json, err)
	}
	name = "short"
	err = install(items(), SetupOptions{Yes: true, Only: []string{"b", "c"}}, strings.NewReader(""), &out)
	runWant(t, out.String(), err, "Installed: B, C.\n")
	err = uninstall(items(), h.Paths, UninstallOptions{Yes: true}, stopping(func() error { return nil }), strings.NewReader(""), &out)
	runWant(t, out.String(), err, "Removed: C, B, A.\n")
	h.wantSnapshot(before)
}

// needItems has the item "first" and one that needs it, or two that need each
// other. A name that is too long makes an item fail while it is applied.
func (h itemHome) needItems(mutual bool, first, second string) []Item {
	h.t.Helper()
	items, err := withRecord(h.Paths, []Item{
		{ID: "first", Title: "First", changes: []change{wholeFile(filepath.Join(h.Home, first), []byte("1"))}},
		{ID: "second", Title: "Second", Needs: []string{"first"}, changes: []change{wholeFile(filepath.Join(h.Home, second), []byte("2"))}},
		{ID: "other", Title: "Other", changes: []change{wholeFile(filepath.Join(h.Home, "o"), []byte("o"))}},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if mutual {
		items[0].Needs = []string{"second"}
	}
	return items
}

func runInstall(items []Item, answers string, o SetupOptions) (string, error) {
	var out strings.Builder
	err := install(items, o, strings.NewReader(answers), &out)
	return out.String(), err
}

func (h itemHome) runUninstall(items []Item, answers string, yes bool) (string, error) {
	var out strings.Builder
	stop := func() error { return nil }
	err := uninstall(items, h.Paths, UninstallOptions{Yes: yes}, stopping(stop), strings.NewReader(answers), &out)
	return out.String(), err
}

func TestRunNeedsOnly(t *testing.T) {
	h := newItemHome(t)
	before := h.snapshot()
	for id, want := range map[string]string{
		"first":  "First is left alone, since it needs Second (not installed). Run `raptorpack setup --only first,second`",
		"second": "Second is left alone, since it needs First (not installed). Run `raptorpack setup --only second,first`",
	} {
		out, err := runInstall(h.needItems(true, "1", "2"), "", SetupOptions{Yes: true, Only: []string{id}})
		runWantErr(t, err, want)
		if out != "" {
			t.Error(out)
		}
		h.wantSnapshot(before)
	}

	// All that is needed is named at once.
	items := h.needItems(true, "1", "2")
	items[1].Needs = append(items[1].Needs, "other")
	_, err := runInstall(items, "", SetupOptions{Yes: true, Only: []string{"first"}})
	runWantErr(t, err, "--only first,second,other`")

	items = h.needItems(true, "1", "2")
	items[0].changes, items[0].unavailable = nil, func() string { return "no reason" }
	_, err = runInstall(items, "", SetupOptions{Yes: true, Only: []string{"second"}})
	runWantErr(t, err, "it needs First (can't be installed: no reason).")
	if strings.Contains(err.Error(), "--only") {
		t.Error(err)
	}
	h.wantSnapshot(before)
	out, err := runInstall(items, "", SetupOptions{Yes: true})
	runWant(t, out, err, "Second is left alone, since it needs First (can't be installed: no reason).", "Installed: Other.")

	out, err = runInstall(h.needItems(true, "1", "2"), "", SetupOptions{Yes: true, Only: []string{"first", "second"}})
	runWant(t, out, err, "Installed: First, Second.")
	out, err = h.runUninstall(h.needItems(true, "1", "2"), "", true)
	runWant(t, out, err, "Removed: Other, Second, First.")
	h.wantSnapshot(before)
}

func TestRunNeedsCurrent(t *testing.T) {
	h := newItemHome(t)
	for _, id := range []string{"first", "second"} {
		out, err := runInstall(h.needItems(false, "1", "2"), "", SetupOptions{Yes: true, Only: []string{id}})
		runWant(t, out, err, "Installed: ")
	}
	// One that is current has nothing to do, whatever became of what it needs.
	if err := os.Remove(filepath.Join(h.Home, "1")); err != nil {
		t.Fatal(err)
	}
	out, err := runInstall(h.needItems(false, "1", "2"), "", SetupOptions{Yes: true, Only: []string{"second"}})
	runWant(t, out, err, "Nothing to change.")
}

func TestRunNeedsNo(t *testing.T) {
	h := newItemHome(t)
	before := h.snapshot()
	for number, want := range map[string]string{
		"1": "Second is left alone, since it needs First (not installed). Run `raptorpack setup --only second,first`",
		"2": "First is left alone, since it needs Second (not installed). Run `raptorpack setup --only first,second`",
	} {
		out, err := runInstall(h.needItems(true, "1", "2"), number+"\n\ny\n", SetupOptions{})
		runWant(t, out, err, want, "Installed: Other.")
		if out, err = h.runUninstall(h.needItems(true, "1", "2"), "", true); err != nil {
			t.Fatal(out, err)
		}
		h.wantSnapshot(before)
	}
}

// Without the Pi status the Rex plugin can't go in, and then the switch, which was
// looked at before it, would leave nothing in the place of 1.x.
func TestRunNeedsDropsWhatWasCheckedBefore(t *testing.T) {
	h := newLinkedHome(t)
	h.linkPiStatus()
	out, err := h.setup("n\n2\n\ny\n", SetupOptions{})
	runWant(t, out, err, "  1 [x] Switch from 1.x ", "  2 [ ] Pi status ",
		"Rex plugin is left alone, since it needs Pi status", "Switch from 1.x is left alone, since it needs Rex plugin")
	editWant(t, h.init, linkedInit, 0o644)
}

func TestRunNeedsEdited(t *testing.T) {
	for edited, other := range map[string]string{"First": "Second", "Second": "First"} {
		t.Run(edited, func(t *testing.T) {
			h := newItemHome(t)
			path := filepath.Join(h.Home, map[string]string{"First": "1", "Second": "2"}[edited])
			editPut(t, path, "mine", 0o644)
			before := h.snapshot()
			o := SetupOptions{Only: []string{"first", "second"}}
			want := other + " is left alone too, since it needs " + edited + "."
			out, err := runInstall(h.needItems(true, "1", "2"), "n\n", o)
			runWant(t, out, err, want, nothingElse)
			o.Yes = true
			out, err = runInstall(h.needItems(true, "1", "2"), "", o)
			runWant(t, out, err, edited+" was edited, so it's left alone", want, nothingElse)
			h.wantSnapshot(before)
		})
	}
}

func TestRunNeedsFailure(t *testing.T) {
	h := newItemHome(t)
	before := h.snapshot()
	long := strings.Repeat("x", 250) // too long for the temporary file beside it
	out, err := runInstall(h.needItems(true, long, "2"), "", SetupOptions{Yes: true})
	runWantErr(t, err, "First: ")
	runWant(t, out, nil, "Not done: First, Second, Other.", "`raptorpack setup --only first,second,other`")
	h.wantSnapshot(before)
}

func TestRunNeedsUninstall(t *testing.T) {
	setup := func(t *testing.T) itemHome {
		t.Helper()
		h := newItemHome(t)
		if out, err := runInstall(h.needItems(false, "1", "2"), "", SetupOptions{Yes: true}); err != nil {
			t.Fatal(out, err)
		}
		return h
	}
	for name, needs := range map[string][2][]string{
		"second needs first": {nil, {"first"}},
		"first needs second": {{"second"}, nil},
		"both":               {{"second"}, {"first"}},
	} {
		items := func(h itemHome) []Item {
			items := h.needItems(false, "1", "2")
			items[0].Needs, items[1].Needs = needs[0], needs[1]
			return items
		}
		t.Run(name+", second edited", func(t *testing.T) {
			h := setup(t)
			editPut(t, filepath.Join(h.Home, "2"), "mine", 0o644)
			out, err := h.runUninstall(items(h), "", true)
			runWantErr(t, err, "still installed: Second, First.")
			runWant(t, out, nil, "First stays too, since the Second stays.", "Removed: Other.")
			editWant(t, filepath.Join(h.Home, "1"), "1", 0o644)
		})
		t.Run(name+", first edited", func(t *testing.T) {
			h := setup(t)
			editPut(t, filepath.Join(h.Home, "1"), "mine", 0o644)
			out, err := h.runUninstall(items(h), "", true)
			runWantErr(t, err, "still installed: First.")
			runWant(t, out, nil, "Removed: Other, Second.")
		})
		t.Run(name+", second fails", func(t *testing.T) {
			h := setup(t)
			var out strings.Builder
			stop := func() error { return os.WriteFile(filepath.Join(h.Home, "2"), []byte("newer"), 0o600) }
			err := uninstall(items(h), h.Paths, UninstallOptions{Yes: true}, stopping(stop), strings.NewReader(""), &out)
			runWantErr(t, err, "Second: ")
			runWant(t, out.String(), nil, "Removed: Other.", "Not removed: Second, First.\n")
			editWant(t, filepath.Join(h.Home, "1"), "1", 0o644)

			editPut(t, filepath.Join(h.Home, "2"), "2", 0o644)
			text, err := h.runUninstall(items(h), "", true)
			runWant(t, text, err, "Removed: Second, First.")
		})
	}
}

// The 1.x lines stay off when the Rex plugin can't be removed.
func TestRunSwitchStaysAfterAFailure(t *testing.T) {
	h := newItemHome(t)
	const flow = "require(\"extensions.rex-flow\")\n"
	h.putV1()
	editPut(t, h.init, flow, 0o644)
	if out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex}); err != nil {
		t.Fatal(out, err)
	}
	var out strings.Builder
	stop := func() error { return os.WriteFile(h.lua, []byte("newer"), 0o600) }
	err := Uninstall(NewEnv(h.Paths, hookBinary), UninstallOptions{Yes: true}, stopping(stop), strings.NewReader(""), &out)
	runWantErr(t, err, "Rex plugin: ")
	runWant(t, out.String(), nil, "Not removed: Rex plugin, Switch from 1.x.\n")
	if init, err := os.ReadFile(h.init); err != nil || !strings.HasPrefix(string(init), switchMarker+flow) {
		t.Errorf("%s, %v", init, err)
	}
	text, err := h.uninstall("y\ny\n", UninstallOptions{})
	runWant(t, text, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, flow, 0o644)
}

func TestRunReadOnly(t *testing.T) {
	h, codex := newRunHome(t)
	before := h.snapshot()
	locked := filepath.Dir(h.json)
	chmod := func(mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(locked, mode); err != nil {
			t.Fatal(err)
		}
	}
	chmod(0o500)
	t.Cleanup(func() { chmod(0o755) })
	_, err := h.setup("", SetupOptions{Yes: true})
	runWantErr(t, err, "nothing was changed. Claude Code hooks: nothing can be written in "+locked)
	chmod(0o755)
	h.wantSnapshot(before)
	if _, err = h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}

	// One item that can't be removed doesn't keep the others.
	chmod(0o500)
	out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Claude Code hooks")
	runWant(t, out, nil, "Claude Code hooks can't be removed: nothing can be written in "+locked, "Removed: Codex skills, Codex hooks, Rex plugin.\n")
	editWant(t, codex, "{}", 0o644)
	chmod(0o755)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code hooks.\n")
	h.wantSnapshot(before)
}

func TestRunInstalledButUnavailable(t *testing.T) {
	h, _ := newRunHome(t)
	before := h.snapshot()
	if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}
	installed := h.snapshot()
	t.Setenv("CLAUDE_CONFIG_DIR", "rel")
	const reason = "Claude Code hooks: can't be changed and stays as it is: $CLAUDE_CONFIG_DIR must be a full path"
	out, err := h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, reason, nothingElse)
	_, err = h.setup("", SetupOptions{Yes: true, Only: []string{"hooks-claude"}})
	runWantErr(t, err, "$CLAUDE_CONFIG_DIR must be a full path")
	h.wantSnapshot(installed)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Codex skills, Codex hooks, Claude Code hooks, Rex plugin.")
	h.wantSnapshot(before)
}

// installed.json may list an item that only another version knows.
func TestRunPurgeKeepsAnotherVersionsItem(t *testing.T) {
	h, _ := newRunHome(t)
	editPut(t, h.Installed(), `{"Programs": ["future-item"]}`, 0o600)
	_, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "another version's items are still in "+h.Installed())
	if list, err := os.ReadFile(h.Installed()); err != nil || !strings.Contains(string(list), "future-item") {
		t.Errorf("installed.json lost it: %s, %v", list, err)
	}
}

// The lines that 2.0 commented out stay so, also after 2.5 wrote its own record.
func TestRunUninstallAfter20(t *testing.T) {
	const theirs = switchMarker + "require(\"extensions.rex-flow\")\n" + pondOff + "theirs()\n"
	const record = `{"Files": {"INIT": {"Created": false, "Parents": null, "Items": {
		"plugin-pond": {"Off": ["-- raptorpack:off require(\"extensions.rex-crab-pond\")"]},
		"switch-from-1x": {"Off": ["-- raptorpack:off require(\"extensions.rex-flow\")"]}}}},
		"Links": {}, "Folders": null}`
	for _, setup := range []bool{false, true} {
		h, _ := newRunHome(t)
		editPut(t, h.init, theirs, 0o644)
		editPut(t, h.Installed(), strings.ReplaceAll(record, "INIT", h.init), 0o600)
		h.hookState("switch-from-1x", hookBinary, Current, "")
		if setup {
			out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}})
			runWant(t, out, err, "Installed: Rex plugin.")
			if list, err := os.ReadFile(h.Installed()); err != nil || !strings.Contains(string(list), `"Format": 1,`) ||
				strings.Contains(string(list), "extensions.rex-") || strings.Contains(string(list), "plugin-pond") {
				t.Errorf("installed.json: %s, %v", list, err)
			}
		}
		out, err := h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "were off before, and stay off", "\n  "+switchMarker+"require(\"extensions.rex-flow\")\n  "+pondOff)
		editWant(t, h.init, theirs, 0o644)
		if _, err := os.Lstat(h.Installed()); setup && !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("installed.json: %v", err)
		}
	}
}

// 2.5 and 2.6 had an item for the line of RaptorPack 3. That line stays as it is.
func TestRunAfterTheSwitchFrom3(t *testing.T) {
	const theirs = `-- raptorpack:off require("extensions.rex-flow")
-- raptorpack 3: -- raptorpack:begin
-- raptorpack 3: require("raptorpack").setup{ bin = "/opt/homebrew/bin/raptorpack" }
-- raptorpack 3: -- raptorpack:end
-- >>> raptorpack 3 >>>
-- raptorpack:off require("extensions.raptorpack.config")
-- <<< raptorpack 3 <<<
`
	for _, hasPlugin := range []bool{true, false} {
		h := newItemHome(t)
		editPut(t, h.init, theirs, 0o644)
		r := h.item().record
		if hasPlugin {
			it := h.rexItem()
			p, err := it.Plan()
			if err == nil {
				err = it.Apply(p)
			}
			if err != nil {
				t.Fatal(err)
			}
			r = it.record
		}
		rec := r.Files[h.init]
		if rec.Items == nil {
			rec.Items = map[string]ours{}
		}
		rec.Items["switch-from-3"] = ours{Off: []string{"-- raptorpack:off require(\"extensions.raptorpack.config\")"}}
		r.Files[h.init] = rec
		if err := r.save(); err != nil {
			t.Fatal(err)
		}
		if hasPlugin {
			h.rexState(Current)
			doctorRex(t)
			for _, p := range h.doctor().Problems {
				if strings.Contains(p.What+p.Fix, "switch-from") || strings.Contains(p.What, h.init) || strings.Contains(p.What, h.Installed()) {
					t.Errorf("problem %+v", p)
				}
			}
			out, err := h.setupFrom(rexBinary, "", onlyRex)
			runWant(t, out, err, "Nothing to change.")
		}
		out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
		runWant(t, out, err, "Deleted RaptorPack's settings and state.")
		editWant(t, h.init, theirs, 0o644)
		h.wantThere(false, h.Installed(), h.LuaPlugin())
	}
}

func TestRunAsksOnlyNeededVersions(t *testing.T) {
	h, _ := newRunHome(t)
	var asked []string
	env := NewEnv(h.Paths, hookBinary)
	env.Version = func(program string) (string, error) {
		asked = append(asked, program)
		return "2.1.347", nil
	}
	for _, c := range []struct {
		only []string
		want string
	}{
		{[]string{"rex-plugin"}, ""},
		{[]string{"hooks-claude"}, "claude"},
		{[]string{"hooks-claude"}, ""},
	} {
		asked = nil
		if err := Setup(env, SetupOptions{Yes: true, Only: c.only}, strings.NewReader(""), &strings.Builder{}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(asked, " "); got != c.want {
			t.Errorf("%q asked %q, want %q", c.only, got, c.want)
		}
	}
}

func TestRunEdited(t *testing.T) {
	h, _ := newRunHome(t)
	if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}
	h.edit(h.lua, "The plugin's entry", "My entry")
	edited := h.snapshot()

	out, err := h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Rex plugin was edited, so it's left alone: "+h.lua+" was changed", nothingElse)
	out, err = h.setup("", SetupOptions{DryRun: true})
	runWant(t, out, err, "Replace "+h.lua+" (")
	out, err = h.setup("\nn\n", SetupOptions{})
	runWant(t, out, err, "also to what you edited?", nothingElse)
	h.wantSnapshot(edited)
	out, err = h.setup("\ny\n", SetupOptions{})
	runWant(t, out, err, "Installed: Rex plugin.")
	h.hookState("rex-plugin", hookBinary, Current, "")

	h.edit(h.lua, "The plugin's entry", "My entry")
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Rex plugin. The settings and the state are kept too")
	runWant(t, out, nil, "Removed: Codex skills, Codex hooks, Claude Code hooks.")
	h.hookState("rex-plugin", hookBinary, Edited, "")
	out, err = h.uninstall("n\n", UninstallOptions{})
	runWantErr(t, err, "still installed: Rex plugin")
	if strings.Contains(out, "<stop>") {
		t.Error("the daemon is stopped although nothing is removed")
	}
	out, err = h.uninstall("y\n", UninstallOptions{})
	runWant(t, out, err, "Removed: Rex plugin.")
	if _, err := os.Lstat(h.lua); !os.IsNotExist(err) {
		t.Errorf("%s: %v", h.lua, err)
	}
}

// An edit may hold a token, so it isn't shown.
func TestRunHidesEdits(t *testing.T) {
	h, _ := newRunHome(t)
	if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}
	h.edit(h.json, "hook claude wait\"", "hook claude wait\", \"env\": \"hidden\"")
	h.edit(h.init, "config\")", "config\") -- hidden")
	want := []string{"\n- hooks.Stop: " + editedPart + "\n", "Change " + h.init + "\n- " + editedPart + "\n"}
	out, err := h.setup("", SetupOptions{DryRun: true})
	runWant(t, out, err, want...)
	removing, err := h.uninstall("n\nn\nn\n", UninstallOptions{})
	runWant(t, removing, err, want...)
	if strings.Contains(out+removing, "hidden") {
		t.Errorf("shows the edit:\n%s%s", out, removing)
	}
}

// The user saves between the two times that review reads the file.
func TestRunEditedDuringReview(t *testing.T) {
	h := newItemHome(t)
	it := h.item(h.all("1")...)
	it.unavailable = func() string {
		editPut(t, h.lua, "mine", 0o644)
		return ""
	}
	jobs, left, err := dialog{out: io.Discard, yes: true}.review([]Item{it})
	if err != nil || len(jobs) != 0 || len(left) != 1 {
		t.Errorf("%d jobs, left %q, %v", len(jobs), titles(left), err)
	}
}

func TestRunLinks(t *testing.T) {
	h, _ := newRunHome(t)
	dot := filepath.Join(h.Home, "dot")
	if err := os.Rename(filepath.Dir(h.json), dot); err != nil {
		t.Fatal(err)
	}
	h.link("dot", filepath.Dir(h.json))
	if err := os.Rename(h.init, filepath.Join(dot, "init.lua")); err != nil {
		t.Fatal(err)
	}
	h.link("../../dot/init.lua", h.init)
	before := h.snapshot()
	out, err := h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Claude Code hooks: can't be installed: "+filepath.Dir(h.json)+" is a link to dot",
		"Replace the link "+h.init+" to ../../dot/init.lua by a file\n", "Installed: Rex plugin, Codex hooks, Codex skills.")
	editWant(t, h.json, runSettings, 0o640)

	h.edit(h.init, "theirs()", "mine()")
	out, err = h.uninstall("y\n", UninstallOptions{Purge: true})
	runWantErr(t, err, "nothing was changed")
	runWant(t, out, nil, "Put back the link "+h.init+" to ../../dot/init.lua\n")
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "copy it there and uninstall again")
	runWant(t, out, nil, "Removed: Codex skills, Codex hooks, Rex plugin.")
	editWant(t, h.init, "mine()", 0o644)
	h.edit(h.init, "mine()", "theirs()")
	out, err = h.uninstall("y\n", UninstallOptions{})
	runWant(t, out, err, "Put back the link")
	h.wantSnapshot(before)
}

func TestRunSharedFile(t *testing.T) {
	h := newItemHome(t)
	items := func() []Item {
		items, err := withRecord(h.Paths, []Item{
			{ID: "a", Title: "A", changes: []change{jsonEntries(h.json, itemHook("Stop", 1))}},
			{ID: "b", Title: "B", changes: []change{jsonEntries(h.json, itemHook("Start", 1))}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	before := h.snapshot()
	var out strings.Builder
	err := install(items(), SetupOptions{Only: []string{"a", "b"}}, strings.NewReader("y\n"), &out)
	runWant(t, out.String(), err, "Installed: A, B.")
	for _, it := range items() {
		if s, reason := it.State(); s != Current {
			t.Errorf("%s: %s, %s", it.ID, s, reason)
		}
	}
	stop := func() error { return nil }
	err = uninstall(items(), h.Paths, UninstallOptions{}, stopping(stop), strings.NewReader("y\n"), &out)
	runWant(t, out.String(), err, "Removed: B, A.")
	h.wantSnapshot(before)
}

// runChange changes a file while the last question is open.
type runChange struct {
	answer *strings.Reader
	change func()
}

func (r runChange) Read(p []byte) (int, error) {
	r.change()
	return r.answer.Read(p)
}

func TestRunChangedMeanwhile(t *testing.T) {
	h, _ := newRunHome(t)
	var out strings.Builder
	changed := strings.Replace(runSettings, "opus", "fable", 1)
	in := runChange{strings.NewReader("y\n"), func() { editPut(t, h.json, changed, 0o640) }}
	env := NewEnv(h.Paths, hookBinary)
	if err := Setup(env, SetupOptions{Only: []string{"hooks-claude"}}, in, &out); !errors.Is(err, ErrChanged) {
		t.Errorf("setup: %v", err)
	}
	editWant(t, h.json, changed, 0o640)

	// The user agreed to lose another edit than the one that is there now.
	if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}
	h.edit(h.lua, "The plugin's entry", "My entry")
	in = runChange{strings.NewReader("y\ny\n"), func() { editPut(t, h.lua, "newer", 0o644) }}
	stop := func() error {
		t.Error("the daemon is stopped although nothing is removed")
		return nil
	}
	if err := Uninstall(env, UninstallOptions{}, stopping(stop), in, &out); !errors.Is(err, ErrChanged) {
		t.Errorf("uninstall: %v", err)
	}
	editWant(t, h.lua, "newer", 0o644)
	h.hookState("hooks-codex", hookBinary, Current, "")
}

func TestRunPutsBackAMissingFile(t *testing.T) {
	h := newItemHome(t)
	config := filepath.Join(h.LuaPlugin(), "config.lua")
	editPut(t, config, "mine", 0o600)
	before := h.snapshot()
	out, err := runInstall([]Item{h.extension()}, "y\n", SetupOptions{Only: []string{"test"}})
	runWant(t, out, err, "Installed: Extension.")
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	out, err = h.runUninstall([]Item{h.extension()}, "y\n", false)
	runWant(t, out, err, "Put back "+config+" from "+config+backupSuffix+"\n")
	h.wantSnapshot(before)
}

// hubRuns makes the database with these runs, and the files of each.
func (h itemHome) hubRuns(ids ...string) {
	h.t.Helper()
	ctx := h.t.Context()
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		h.t.Fatal(err)
	}
	s, err := store.Open(ctx, h.Database())
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO tabs (id, instance_id, session_id, session_label, window_id, label, position)
			VALUES (100, 'i', 's', '', 'w', '', 0)`)
		return err
	})
	for _, id := range ids {
		if err == nil {
			err = hub.NewRuns(s, h.Hub()).Add(ctx, hub.Run{ID: id, Tab: 100, Agent: agent.Pi, Mode: hub.Oneshot, Folder: "/", Instance: "i"})
		}
		for _, name := range hub.FileNames(id) {
			editPut(h.t, filepath.Join(h.Hub(), name), "x", 0o600)
		}
	}
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h itemHome) wantThere(want bool, paths ...string) {
	h.t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) == want {
			h.t.Errorf("%s: %v", path, err)
		}
	}
}

func TestRunPurge(t *testing.T) {
	h, _ := newRunHome(t)
	fill := func() {
		t.Helper()
		if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
			t.Fatal(err)
		}
		editPut(t, h.Settings(), "", 0o600)
		editPut(t, h.Log(), "", 0o600)
	}
	gone := func(want bool, folders ...string) {
		t.Helper()
		for _, folder := range folders {
			if _, err := os.Lstat(folder); os.IsNotExist(err) != want {
				t.Errorf("%s: %v", folder, err)
			}
		}
	}
	other := filepath.Join(filepath.Dir(h.Home), "other")
	editPut(t, other, "", 0o600)

	fill()
	out, err := h.uninstall("y\n", UninstallOptions{})
	runWant(t, out, err)
	gone(false, h.Settings(), h.Log())
	out, err = h.uninstall("n\n", UninstallOptions{Purge: true})
	runWant(t, out, err, "  "+h.Config+"\n  "+h.State+"\n", "It stays as it is.")
	gone(false, h.Settings(), h.Log())

	fill()
	for _, path := range []string{
		h.Log() + ".old", h.UI(), filepath.Join(h.State, ".ui.json.1234.tmp"), filepath.Join(h.Config, ".config.toml.1234.tmp"),
		filepath.Join(h.State, ".installed.json.1234.tmp"), filepath.Join(h.State, "resume.done"),
		filepath.Join(h.State, "resume.json"), filepath.Join(h.State, "resume.prev.json"), filepath.Join(h.State, ".resume.json.1234.tmp"),
		filepath.Join(h.Transcripts("opencode"), "ses_1.jsonl"), filepath.Join(h.Transcripts("opencode"), ".ses_1.jsonl.1234.tmp"),
		filepath.Join(h.Transcripts("grok"), "ab-12.jsonl"),
		filepath.Join(h.State, "plugin.loaded"), filepath.Join(h.State, "plugin.loaded.tmp"),
		filepath.Join(h.State, ".claude-plugin-options.json.1234.tmp"), filepath.Join(h.State, "diff", "1234.patch"),
		h.SnapBin(), filepath.Join(h.Snap(), ".bin.1234.tmp"), filepath.Join(h.Snap(), "window_1.json"),
		filepath.Join(h.Snap(), "window_1.seq"), filepath.Join(h.Snap(), "window_1.json.tmp1234"), filepath.Join(h.State, finderFile),
	} {
		editPut(t, path, "", 0o600)
	}
	h.hubRuns("pi-1")
	out, err = h.uninstall("y\ny\n", UninstallOptions{Purge: true})
	runWant(t, out, err, "Deleted RaptorPack's settings and state.")
	if strings.Contains(out, "These stay") {
		t.Error(out)
	}
	gone(true, h.Config, h.State)
	gone(false, other)

	fill()
	theirs := []string{
		filepath.Join(h.Config, "app", "x.yml"), filepath.Join(h.Config, "my.config.toml.1.tmp"),
		filepath.Join(h.State, ".config.toml.1.tmp"), filepath.Join(h.State, ".ui.json.1.tmp", "x"),
		filepath.Join(h.State, "cities.csv"), h.Socket(), h.Database() + ".bak", filepath.Join(h.State, "diff", "mine.patch"),
		filepath.Join(h.Hub(), "pi-1.md"), filepath.Join(h.Snap(), "notes.txt"),
	}
	for _, path := range theirs {
		editPut(t, path, "", 0o600)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "These stay, since RaptorPack doesn't know them:\n  "+filepath.Dir(theirs[0])+"\n  "+
		strings.Join(theirs[1:3], "\n  ")+"\n  "+filepath.Dir(theirs[3])+"\n  "+strings.Join(theirs[4:], "\n  ")+"\n")
	gone(true, h.Settings(), h.Log(), h.Installed())
	gone(false, theirs...)
	if err := errors.Join(os.RemoveAll(h.Config), os.RemoveAll(h.State)); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstall("", UninstallOptions{Purge: true})
	runWant(t, out, err)

	fill()
	if err := os.Rename(h.Config, h.Home+"/elsewhere"); err != nil {
		t.Fatal(err)
	}
	h.link(h.Home+"/elsewhere", h.Config)
	before := h.snapshot()
	_, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, h.Config+" is a link")
	h.wantSnapshot(before)
}

func TestRunPurgeTranscripts(t *testing.T) {
	h, _ := newRunHome(t)
	copies, elsewhere := h.Transcripts("opencode"), t.TempDir()
	ours := []string{filepath.Join(copies, "ses_1.jsonl"), filepath.Join(copies, ".ses_1.jsonl.12.tmp")}
	linked := filepath.Join(elsewhere, "ab-12.jsonl")
	theirs := []string{
		filepath.Join(h.State, ".installed.json.tmp"), filepath.Join(h.State, ".installed.json.x.tmp"), filepath.Join(h.State, "ses_1.jsonl"),
		filepath.Join(copies, ".ses_1.jsonl.tmp"), filepath.Join(copies, ".ses_1.jsonl.x.tmp"), filepath.Join(copies, ".a b.jsonl.1.tmp"),
		filepath.Join(copies, ".installed.json.1.tmp"), filepath.Join(copies, "a.b.jsonl"), filepath.Join(copies, "-a.jsonl"),
		filepath.Join(copies, "notes.txt"), filepath.Join(copies, "installed.json"), filepath.Join(copies, "folder.jsonl", "x.jsonl"),
		filepath.Join(filepath.Dir(copies), "x.jsonl"), filepath.Join(h.Transcripts("claude"), "x.jsonl"),
	}
	for _, path := range append(append([]string{linked}, ours...), theirs...) {
		editPut(t, path, "", 0o600)
	}
	h.link(elsewhere, h.Transcripts("grok"))
	h.link(linked, filepath.Join(copies, "linked.jsonl"))

	out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Deleted RaptorPack's settings and state.", "  "+h.Transcripts("grok")+"\n", "  "+h.Transcripts("claude")+"\n")
	for _, path := range ours {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stays: %v", path, err)
		}
	}
	for _, path := range append(theirs, linked, h.Transcripts("grok"), filepath.Join(copies, "linked.jsonl")) {
		if _, err := os.Lstat(path); err != nil {
			t.Error(err)
		}
	}
}

// The runs in the database tell whose the files are.
func TestRunPurgeHubFiles(t *testing.T) {
	h, _ := newRunHome(t)
	h.hubRuns("pi-1", "claude-2")
	theirs := []string{h.HubAnswer("pi-3"), h.HubErr("pi-3"), filepath.Join(h.Hub(), "pi-1.md.bak")}
	for _, path := range theirs {
		editPut(t, path, "", 0o600)
	}
	before := h.snapshot()
	out, err := h.uninstall("n\n", UninstallOptions{Purge: true})
	runWant(t, out, err, "RaptorPack doesn't know them:\n  ")
	h.wantSnapshot(before)
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, append(theirs, "Deleted RaptorPack's settings and state.")...)
	h.wantThere(true, theirs...)
	h.wantThere(false, h.Database(), h.HubAnswer("pi-1"), h.HubErr("claude-2"))
	editWantNames(t, theirs[0], "pi-1.md.bak", "pi-3.err", "pi-3.md")

	editPut(t, h.Database(), "no database", 0o600)
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "The files of Hub runs are among them, since the list of the runs can't be read: ")
	h.wantThere(true, theirs...)
	h.wantThere(false, h.Database())
}

func TestRunPurgePlugins(t *testing.T) {
	h, _ := newRunHome(t)
	elsewhere := t.TempDir()
	linked := filepath.Join(elsewhere, "keep")
	ours := []string{h.PluginData("changes"), h.PluginData("tasks")}
	theirs := []string{
		h.Plugin("notes"), h.Plugin("own"), filepath.Join(h.Plugins(), "read.me"),
		h.PluginData("My data"), filepath.Join(h.PluginData(""), "file"), h.PluginData("notes"), h.PluginData("reminders"),
	}
	for _, path := range []string{
		linked, filepath.Join(ours[0], "deep", "x"), filepath.Join(ours[1], "x"),
		filepath.Join(theirs[0], "plugin.toml"), theirs[2], filepath.Join(theirs[3], "x"), theirs[4], filepath.Join(theirs[5], "x"),
	} {
		editPut(t, path, "", 0o600)
	}
	h.link(elsewhere, theirs[1])
	h.link(elsewhere, theirs[6])
	h.link(elsewhere, filepath.Join(ours[0], "linked"))

	stay := "or their data. This version doesn't use them:\n  " + strings.Join([]string{theirs[0], theirs[1], theirs[3], theirs[5]}, "\n  ") + "\n"
	out, err := h.uninstall("n\n", UninstallOptions{Purge: true})
	runWant(t, out, err, "Deleted with all that is in them:\n  "+strings.Join(ours, "\n  ")+"\n", stay)
	h.wantThere(true, ours...)

	out, err = h.uninstall("y\n", UninstallOptions{Purge: true})
	runWant(t, out, err, "Deleted RaptorPack's settings and state.\n", stay)
	h.wantThere(false, ours...)
	h.wantThere(true, append(theirs, linked)...)
}

// The marketplace's folder stays only while Claude Code knows it.
func TestRunPurgeClaudeFolder(t *testing.T) {
	h := newClaudePluginHome(t)
	saved := filepath.Join(h.State, "claude-plugin-options.json")
	const why = "since Claude Code may still get plugins from it."
	claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"other": {}`, `"raptorpack-task-list@raptorpack": [{"scope": "user", "version": "1.1.0"}]`)
	h.hookApply("claude-plugin", hookBinary)
	editPut(t, saved, "{}", 0o600)
	for range 2 { // the second one has no item that tells about it
		out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
		runWant(t, out, err, why, "\n  "+h.ClaudePlugins()+"\n", "`raptorpack setup --only claude-plugin` puts them back:\n  "+saved+"\n")
		wantNone(t, out, "RaptorPack doesn't know them")
		h.wantClaudeFolder(true)
		h.wantThere(true, saved)
	}

	broken := filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json")
	known, err := os.ReadFile(broken)
	if err != nil {
		t.Fatal(err)
	}
	editPut(t, broken, "{", 0o600)
	out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, why)
	h.wantClaudeFolder(true)

	editPut(t, broken, string(known), 0o600)
	if err := errors.Join(claudeRun([]string{"plugin", "marketplace", "remove", "raptorpack"}), os.Remove(saved)); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Deleted with all that is in them:\n  "+h.ClaudePlugins()+"\n", "Deleted RaptorPack's settings and state.")
	wantNone(t, out, "stay", why)
	h.wantThere(false, h.State)
}

// The plugin writes in the state folder until Rex drops it.
func TestRunPurgeAfterThePlugin(t *testing.T) {
	h := newReloadHome(t)
	h.installed()
	unloaded, ended := make(chan struct{}), make(chan struct{})
	written := make(chan struct{}, 1)
	go func() {
		defer close(ended)
		for {
			for _, name := range []string{"plugin.loaded", "resume.done"} {
				_ = os.WriteFile(filepath.Join(h.State, name), []byte("x"), 0o600)
			}
			select {
			case written <- struct{}{}:
			default:
			}
			select {
			case <-unloaded:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	<-written
	h.rex.BeforeAnswer(configReload, func() {
		close(unloaded)
		<-ended
	})
	out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Rex has read its configuration again.\n\nDeleted RaptorPack's settings and state.")
	wantNone(t, out, "stay")
	h.wantThere(false, h.State, h.Config)
}

// Without its lock file, a daemon could start while the purge deletes the rest.
func TestRunPurgeKeepsTheLockToTheEnd(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may do everything")
	}
	h := newItemHome(t)
	editPut(t, h.Lock(), "", 0o600)
	editPut(t, h.Settings(), "", 0o600)
	if err := os.Chmod(h.Config, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(h.Config, 0o700) })
	_, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "permission denied")
	h.wantThere(true, h.Lock())
}

func TestRunLinkedState(t *testing.T) {
	h, _ := newRunHome(t)
	real := t.TempDir()
	own := filepath.Join(t.TempDir(), "own")
	h.link(real, own)
	h.Config, h.State = filepath.Join(own, "config"), filepath.Join(own, "state")
	before := h.snapshot()
	_, err := h.setup("", SetupOptions{Yes: true})
	runWantErr(t, err, own+" is a link to "+real)
	_, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, own+" is a link to "+real)
	h.wantSnapshot(before)
}

func TestRunUninstallStops(t *testing.T) {
	h, _ := newRunHome(t)
	if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}
	before := h.snapshot()
	var out strings.Builder
	stop := func() error { return wire.ErrNotRunning }
	err := Uninstall(NewEnv(h.Paths, hookBinary), UninstallOptions{Yes: true, Purge: true}, stopping(stop), strings.NewReader(""), &out)
	runWantErr(t, err, "nothing was removed")
	h.wantSnapshot(before)

	if err := os.Remove(h.Installed()); err != nil {
		t.Fatal(err)
	}
	before = h.snapshot()
	got, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Rex plugin, Claude Code hooks, Codex hooks")
	runWant(t, got, nil, "Claude Code hooks: a part of it is there", "`raptorpack setup --only hooks-claude`")
	if strings.Contains(got, "No item is installed") || strings.Contains(got, "<stop>") {
		t.Error(got)
	}
	h.wantSnapshot(before)

	// As hook-checks.md says for a list that is lost.
	got, err = h.setup("", SetupOptions{Yes: true})
	runWant(t, got, err, "Claude Code hooks was edited, so it's left alone: ", otherInstall, nothingElse)
	h.wantSnapshot(before)
	runWant(t, got, nil, "Rex plugin: can't be installed: "+h.LuaPlugin()+" is there already, and "+h.Installed()+" doesn't list it: move it away first")
	if err := os.RemoveAll(h.LuaPlugin()); err != nil {
		t.Fatal(err)
	}
	got, err = h.setup("\ny\ny\ny\n", SetupOptions{})
	runWant(t, got, err, "Installed: Rex plugin, Claude Code hooks, Codex hooks.")
	if _, err := h.uninstall("", UninstallOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}
	// Nothing tells any more that the empty lists were ours.
	want := strings.Replace(runSettings, "    ]\n  },", "    ],\n    \"SessionStart\": [],\n    \"PostToolUse\": [],\n    \"PermissionRequest\": []\n  },", 1)
	editWant(t, h.json, want, 0o640)
	editWant(t, h.json+backupSuffix, runSettings, 0o640)
}

func TestRunUninstallBrokenFile(t *testing.T) {
	h, codex := newRunHome(t)
	if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}
	h.edit(h.json, "{", "")
	before, err := os.ReadFile(h.json)
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.uninstall("y\n", UninstallOptions{})
	runWantErr(t, err, "still installed: Claude Code hooks")
	runWant(t, out, nil, "Claude Code hooks can't be removed: ", "Removed: Codex skills, Codex hooks, Rex plugin.")
	editWant(t, codex, "{}", 0o644)
	editWant(t, h.json, string(before), 0o640)
}

func TestRunFolderLinkDryRun(t *testing.T) {
	h := newItemHome(t)
	h.checkout()
	before := h.snapshot()
	var out strings.Builder
	err := install([]Item{h.extension()}, SetupOptions{DryRun: true}, strings.NewReader(""), &out)
	runWant(t, out.String(), err, "Replace the link "+h.extensions()+" -> ../../checkout with a folder\n", "Nothing was changed.")
	h.wantSnapshot(before)
}

func TestRunFolderLinkStaysReplaced(t *testing.T) {
	for _, name := range []string{"mine", "raptorpack/mine"} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			h.checkout()
			before := h.snapshot()
			if out, err := h.installExtension(); err != nil {
				t.Fatal(out, err)
			}
			mine := filepath.Join(h.extensions(), name)
			editPut(t, mine, "mine", 0o644)

			var out strings.Builder
			stop := func() error { return nil }
			err := uninstall([]Item{h.extension()}, h.Paths, UninstallOptions{Yes: true, Purge: true}, stopping(stop), strings.NewReader(""), &out)
			runWantErr(t, err, "is a folder with "+name+" in it")
			runWant(t, out.String(), nil, "The link can't come back yet: "+h.extensions(), "Removed: Extension.")
			if strings.Contains(out.String(), "Put back the link") || strings.Contains(out.String(), "Settings and state") {
				t.Error(out.String())
			}
			editWant(t, mine, "mine", 0o644)
			if got := h.item().record.Replaced[h.extensions()]; got != "../../checkout" {
				t.Errorf("Replaced has %q", got)
			}

			if err := os.Rename(mine, filepath.Join(h.Home, "mine")); err != nil {
				t.Fatal(err)
			}
			text, err := h.uninstallExtension()
			runWant(t, text, err, "Put back the link")
			if err := os.Remove(filepath.Join(h.Home, "mine")); err != nil {
				t.Fatal(err)
			}
			h.wantSnapshot(before)
		})
	}
}

// A killed run leaves copies of the file that it was writing.
func TestLeftoverCopies(t *testing.T) {
	h := newItemHome(t)
	hookStub(t, "claude", "2.1.347", "0")
	o := SetupOptions{Yes: true, Only: []string{"rex-plugin", "hooks-claude"}}
	var ours, theirs []string
	for _, path := range []string{h.init, h.json} {
		folder, name := filepath.Split(path)
		ours = append(ours, folder+"."+name+".123.tmp", folder+"."+name+backupSuffix+".123.tmp")
		theirs = append(theirs, folder+"."+name+".tmp", folder+"."+name+".x.tmp", folder+name+".123.tmp", folder+".other.123.tmp",
			filepath.Join(folder, "."+name+".45.tmp", "file"))
	}
	for _, path := range theirs {
		editPut(t, path, "theirs", 0o600)
	}
	link := filepath.Join(filepath.Dir(h.init), ".init.lua.67.tmp")
	h.link(theirs[0], link)
	check := func() {
		t.Helper()
		h.wantThere(false, ours...)
		h.wantThere(true, append(theirs, link)...)
	}
	put := func() {
		for _, path := range ours {
			editPut(t, path, "a copy", 0o600)
		}
	}

	put()
	out, err := h.setup("", o)
	runWant(t, out, err, "Installed: Rex plugin, Claude Code hooks.")
	check()
	put()
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code hooks, Rex plugin.")
	check()

	// Also when the run was killed before it changed the file itself.
	out, err = h.setup("", o)
	runWant(t, out, err)
	for _, path := range []string{h.init, h.json} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	put()
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: ")
	check()
}

func TestNextStepsOnce(t *testing.T) {
	h := newItemHome(t)
	hookStub(t, "pi", "0.62.0", "0")
	hookStub(t, "agy", "1.5.22", "0")
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"hooks-pi", "pi-status", "skills-pi", "skills-agy", "statusline-agy"}})
	runWant(t, out, err, "Next steps:\n- ")
	for _, line := range []string{"Type `/reload` in each Pi that runs", "Restart each Antigravity that runs."} {
		if got := strings.Count(out, line); got != 1 {
			t.Errorf("%q is there %d times:\n%s", line, got, out)
		}
	}
}
