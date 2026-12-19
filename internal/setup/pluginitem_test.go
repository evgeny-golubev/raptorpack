package setup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/config"
)

var onlyChanges = []string{"plugin-changes"}

func TestPluginItem(t *testing.T) {
	h, _ := newRunHome(t)
	before := h.snapshot()
	noSettings := func() {
		t.Helper()
		if _, err := os.Lstat(h.Config); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v", h.Config, err)
		}
	}
	shown := "\n== Changes plugin\nCreate " + h.Settings() + "\n+ plugins: \"changes\"\n"

	out, err := h.setup("", SetupOptions{DryRun: true, Only: onlyChanges})
	runWant(t, out, err, shown, "Nothing was changed.")
	out, err = h.setup("n\n", SetupOptions{Only: onlyChanges})
	runWant(t, out, err, shown, "Make these changes?")
	noSettings()

	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyChanges})
	runWant(t, out, err, shown, "\nInstalled: Changes plugin.\n")
	editWant(t, h.Settings(), "plugins = [\"changes\"]\n", 0o644)
	h.wantSnapshot(before) // also no installed.json
	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyChanges})
	runWant(t, out, err, "Nothing to change.")
	out, err = h.setup("2 3\n\nn\n", SetupOptions{})
	runWant(t, out, err, " 15 [x] Changes plugin     installed\n")
	editWant(t, h.Settings(), "plugins = [\"changes\"]\n", 0o644)
}

func TestPluginItemIsOffByDefault(t *testing.T) {
	h, _ := newRunHome(t)
	for _, o := range []SetupOptions{{DryRun: true}, {Yes: true}} {
		out, err := h.setup("", o)
		runWant(t, out, err, "== Rex plugin\n")
		for _, title := range []string{"Changes plugin", "Tasks plugin", "Reminders plugin"} {
			if strings.Contains(out, title) {
				t.Errorf("%+v takes the %s:\n%s", o, title, out)
			}
		}
	}
	out, err := h.setup("\n", SetupOptions{})
	runWant(t, out, err, " 15 [ ] Changes plugin     not installed\n", "Nothing to change.")
	h.hookState("plugin-changes", hookBinary, Absent, "")

	out, err = h.setup("15\n\ny\n", SetupOptions{})
	runWant(t, out, err, "\nInstalled: Changes plugin.\n")
	h.hookState("plugin-changes", hookBinary, Current, "")
}

func TestTaskPluginItems(t *testing.T) {
	h, _ := newRunHome(t)
	both := []string{"plugin-tasks", "plugin-reminders"}
	tasksNote := "- Sign in to Google Tasks with `raptorpack plugin-run tasks login`."
	remindersNote := "- Open the Reminders tab in a sidecar, and allow access to Reminders when macOS asks.\n"

	out, err := h.setup("", SetupOptions{DryRun: true, Only: both})
	runWant(t, out, err, "\n== Tasks plugin\nCreate "+h.Settings()+"\n+ plugins: \"tasks\"\n",
		"\n== Reminders plugin\nCreate "+h.Settings()+"\n+ plugins: \"reminders\"\n", "Nothing was changed.")
	out, err = h.setup("\nn\n", SetupOptions{})
	runWant(t, out, err, " 16 [ ] Tasks plugin       not installed\n", " 17 [ ] Reminders plugin   not installed\n")
	h.hookState("plugin-tasks", hookBinary, Absent, "")
	h.hookState("plugin-reminders", hookBinary, Absent, "")

	out, err = h.setup("17\n\ny\n", SetupOptions{})
	runWant(t, out, err, ", Reminders plugin.\n\nNext steps:\n", remindersNote)
	if strings.Contains(out, tasksNote) {
		t.Errorf("the Tasks plugin's note without it:\n%s", out)
	}
	h.hookState("plugin-reminders", hookBinary, Current, "")
	h.hookState("plugin-tasks", hookBinary, Absent, "")

	out, err = h.setup("", SetupOptions{Yes: true, Only: both})
	runWant(t, out, err, "\nInstalled: Tasks plugin.\n\nNext steps:\n"+tasksNote, "Without a Google client from 1.x, store yours first with `raptorpack plugin-run tasks import-client <file>`.")
	editWant(t, h.Settings(), "plugins = [\"reminders\", \"tasks\"]\n", 0o644)
	h.hookState("plugin-tasks", hookBinary, Current, "")
	out, err = h.setup("\n", SetupOptions{})
	runWant(t, out, err, " 16 [x] Tasks plugin       installed\n", " 17 [x] Reminders plugin   installed\n", " 15 [ ] Changes plugin")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Tasks plugin: it stays on in "+h.Settings(), "Reminders plugin: it stays on in "+h.Settings())
	editWant(t, h.Settings(), "plugins = [\"reminders\", \"tasks\"]\n", 0o644)
}

// The user turns it off and on elsewhere.
func TestPluginItemFollowsTheSettings(t *testing.T) {
	h, _ := newRunHome(t)
	doctorRex(t)
	set := func(plugins ...string) {
		t.Helper()
		if err := config.Set(h.Settings(), "plugins", plugins); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.setup("", SetupOptions{Yes: true, Only: onlyChanges}); err != nil {
		t.Fatal(err)
	}
	r := h.doctor()
	h.problems(r)
	if it := r.item("plugin-changes"); it.State != Current {
		t.Errorf("on: %+v", it)
	}

	set("notes")
	r = h.doctor()
	h.problems(r)
	if it := r.item("plugin-changes"); it.State != Absent || it.Reason != "" {
		t.Errorf("off: %+v", it)
	}
	if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Fatal(err)
	}
	editWant(t, h.Settings(), "plugins = [\"notes\"]\n", 0o644)
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Codex skills, Codex hooks, Claude Code hooks, Rex plugin.\n")
	if strings.Contains(out, "Changes") {
		t.Error(out)
	}

	set("changes", "notes")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Changes plugin: it stays on in "+h.Settings()+", since only --purge deletes the settings.\n", "No item is installed.")
	editWant(t, h.Settings(), "plugins = [\"changes\", \"notes\"]\n", 0o644)
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Deleted raptorpack's settings and state.")
	if strings.Contains(out, "stays on") {
		t.Error(out)
	}
	if _, err := os.Lstat(h.Settings()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v", h.Settings(), err)
	}
}

func TestPluginItemKeepsOtherPlugins(t *testing.T) {
	h := newItemHome(t)
	target := filepath.Join(h.Home, "dot", "config.toml")
	editPut(t, target, "# mine\nplugins = [\n  # first\n  \"notes\",\n  \"a-b\",\n]\n\n[log]\nlevel = \"debug\"\n", 0o600)
	h.link(target, h.Settings())
	out, err := h.setup("y\n", SetupOptions{Only: onlyChanges})
	runWant(t, out, err, "\nChange "+h.Settings()+"\n+ plugins: \"changes\"\n", "Installed: Changes plugin.")
	editWant(t, target, "# mine\nplugins = [\n  # first\n  \"notes\",\n  \"a-b\",\n  \"changes\",\n]\n\n[log]\nlevel = \"debug\"\n", 0o600)
	if _, err := os.Readlink(h.Settings()); err != nil {
		t.Error(err)
	}
}

func TestPluginItemBrokenSettings(t *testing.T) {
	h, _ := newRunHome(t)
	doctorRex(t)
	const broken = "plugins = [\"changes\"\n"
	editPut(t, h.Settings(), broken, 0o644)

	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyChanges})
	runWantErr(t, err, "Changes plugin can't be installed: "+h.Settings()+": ")
	if it := h.doctor().item("plugin-changes"); it.State != Unavailable || !strings.Contains(it.Reason, h.Settings()) {
		t.Errorf("doctor: %+v", it)
	}
	out, err := h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Changes plugin: can't be installed: "+h.Settings()+": ", "Installed: Rex plugin, Claude Code hooks, Codex hooks, Codex skills.")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Codex skills, Codex hooks, Claude Code hooks, Rex plugin.")
	editWant(t, h.Settings(), broken, 0o644)
}

func TestPluginItemReadOnlySettings(t *testing.T) {
	h, _ := newRunHome(t)
	before := h.snapshot()
	editPut(t, h.Settings(), "plugins = []\n", 0o400)
	_, err := h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin", "plugin-changes"}})
	runWantErr(t, err, "nothing was changed. Changes plugin: ")
	runWantErr(t, err, "config.toml can't be changed: permission denied")
	editWant(t, h.Settings(), "plugins = []\n", 0o400)
	h.wantSnapshot(before)
}

// The user breaks the settings while the last question is open.
func TestPluginItemBrokenMeanwhile(t *testing.T) {
	h, _ := newRunHome(t)
	in := runChange{strings.NewReader("y\n"), func() { editPut(t, h.Settings(), "broken", 0o644) }}
	err := Setup(NewEnv(h.Paths, hookBinary), SetupOptions{Only: onlyChanges}, in, &strings.Builder{})
	runWantErr(t, err, "Changes plugin: "+h.Settings()+": ")
	editWant(t, h.Settings(), "broken", 0o644)
}

var onlyPond = []string{"plugin-pond"}

const (
	pondLine = "require(\"extensions.rex-crab-pond\")\n"
	pondOff  = "-- raptorpack:off " + pondLine
)

// Without the 1.x pond in init.lua, it is a plugin like Changes.
func TestPondItemWithout1x(t *testing.T) {
	h, _ := newRunHome(t)
	before := h.snapshot()
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyPond})
	runWant(t, out, err, "\n== Pond plugin\nCreate "+h.Settings()+"\n+ plugins: \"pond\"\n\nInstalled: Pond plugin.\n")
	if strings.Contains(out, "Next steps") {
		t.Errorf("a next step without 1.x:\n%s", out)
	}
	editWant(t, h.Settings(), "plugins = [\"pond\"]\n", 0o644)
	h.wantSnapshot(before) // also no installed.json
	h.hookState("plugin-pond", hookBinary, Current, "")
	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyPond})
	runWant(t, out, err, "Nothing to change.")
}

func TestPondItem(t *testing.T) {
	h := newItemHome(t)
	theirs := "local x = 1\r\n" + strings.ReplaceAll(pondLine, "\n", "\r\n") + "keys()"
	editPut(t, h.init, theirs, 0o600)
	before := h.snapshot()
	h.hookState("plugin-pond", hookBinary, Absent, "")

	// Off by default.
	out, err := h.setup("", SetupOptions{DryRun: true})
	runWant(t, out, err, "== Rex plugin\n")
	if strings.Contains(out, "Pond plugin") {
		t.Errorf("takes the pond:\n%s", out)
	}
	out, err = h.setup("", SetupOptions{DryRun: true, Only: onlyPond})
	runWant(t, out, err, "\n== Pond plugin\nCreate "+h.Settings()+"\n+ plugins: \"pond\"\nChange "+h.init+
		"\n- require(\"extensions.rex-crab-pond\")\n+ -- raptorpack:off require(\"extensions.rex-crab-pond\")\n", "Nothing was changed.")
	h.wantSnapshot(before)

	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyPond})
	runWant(t, out, err, "\nInstalled: Pond plugin.\n\nNext steps:\n- "+pondNote+"\n")
	editWant(t, h.init, "local x = 1\r\n-- raptorpack:off require(\"extensions.rex-crab-pond\")\r\nkeys()", 0o600)
	editWant(t, h.Settings(), "plugins = [\"pond\"]\n", 0o644)
	h.hookState("plugin-pond", hookBinary, Current, "")
	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyPond})
	runWant(t, out, err, "Nothing to change.")
	out, err = h.setup("\nn\n", SetupOptions{})
	runWant(t, out, err, " 18 [x] Pond plugin        installed\n", "Make these changes?")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Pond plugin: it stays on in "+h.Settings(), "Removed: Pond plugin.\n")
	h.wantSnapshot(before)
	editWant(t, h.Settings(), "plugins = [\"pond\"]\n", 0o644)
	// The setting is on, and the 1.x line is back, so setup takes it again.
	h.hookState("plugin-pond", hookBinary, Outdated, h.init+" still loads 1.x")
}

// `raptorpack plugin enable pond` turns it on beside the 1.x pond.
func TestPondItemTurnedOnElsewhere(t *testing.T) {
	h, _ := newRunHome(t)
	editPut(t, h.init, pondLine, 0o644)
	if _, err := config.SetPlugin(h.Settings(), "pond", true); err != nil {
		t.Fatal(err)
	}
	h.hookState("plugin-pond", hookBinary, Outdated, h.init+" still loads 1.x")
	out, err := h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "\n== Pond plugin\nChange "+h.init+"\n- require(", "Pond plugin.\n")
	if strings.Contains(out, "+ plugins: \"pond\"") {
		t.Errorf("turns on what is on:\n%s", out)
	}
	h.hookState("plugin-pond", hookBinary, Current, "")

	// Off again in the settings, while the 1.x line stays commented out.
	if _, err := config.SetPlugin(h.Settings(), "pond", false); err != nil {
		t.Fatal(err)
	}
	h.hookState("plugin-pond", hookBinary, Absent, "")
	out, err = h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Nothing to change.")
	if strings.Contains(out, "Pond plugin") {
		t.Errorf("takes the pond that is off:\n%s", out)
	}
	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyPond})
	runWant(t, out, err, "\n== Pond plugin\nChange "+h.Settings()+"\n+ plugins: \"pond\"\n", "Installed: Pond plugin.")
	if strings.Contains(out, "Only raptorpack's own list changes") {
		t.Errorf("only the list:\n%s", out)
	}
	h.hookState("plugin-pond", hookBinary, Current, "")
}

// Setup never touched the 1.x line, so uninstall leaves it and still ends.
func TestPondItemTurnedOnElsewhereUninstall(t *testing.T) {
	h, _ := newRunHome(t)
	editPut(t, h.init, pondLine, 0o644)
	if _, err := config.SetPlugin(h.Settings(), "pond", true); err != nil {
		t.Fatal(err)
	}
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Pond plugin: it stays on in "+h.Settings(), "No item is installed.")
	if strings.Contains(out, "doesn't list it") {
		t.Errorf("an unlisted pond:\n%s", out)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Deleted raptorpack's settings and state.")
	if _, err := os.Lstat(h.Settings()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v", h.Settings(), err)
	}
	editWant(t, h.init, pondLine, 0o644)

	// A line that another install switched off stays, and so do the settings.
	h, _ = newRunHome(t)
	editPut(t, h.init, pondOff, 0o644)
	_, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Pond plugin.")
	editWant(t, h.init, pondOff, 0o644)
}

func TestPondItemLineActiveAgain(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, pondLine, 0o644)
	before := h.snapshot()
	if _, err := h.setup("", SetupOptions{Yes: true, Only: onlyPond}); err != nil {
		t.Fatal(err)
	}
	h.edit(h.init, pondOff, pondLine)
	h.hookState("plugin-pond", hookBinary, Outdated, h.init+" still loads 1.x")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyPond})
	runWant(t, out, err, "Installed: Pond plugin.")
	editWant(t, h.init, pondOff, 0o644)
	_, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, "", err)
	h.wantSnapshot(before)
}

func TestPondItemOtherForms(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, "require \"extensions.rex-crab-pond\"\n", 0o644)
	h.hookState("plugin-pond", hookBinary, Unavailable, "loads 1.x in another way on line 1,")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyPond})
	runWantErr(t, err, "Pond plugin can't be installed: "+h.init+" loads 1.x in another way on line 1")
	if _, err := os.Lstat(h.Settings()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v", h.Settings(), err)
	}
}
