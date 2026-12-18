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
