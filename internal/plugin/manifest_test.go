package plugin

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

const good = `name = "notes"
version = "1.0.0"
protocol = 1
title = "Notes"
command = ["./notes", "--fast"]
needs = ["agent", "repo"]
`

// folderWith makes a plugin's folder with a program in it.
func folderWith(t *testing.T, manifest string) string {
	t.Helper()
	folder := t.TempDir()
	write(t, filepath.Join(folder, "plugin.toml"), manifest, 0o644)
	write(t, filepath.Join(folder, "notes"), "", 0o755)
	return folder
}

func write(t *testing.T, path, text string, mode fs.FileMode) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), mode)); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	testenv.Isolate(t)
	folder := folderWith(t, good)
	p, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	want := Plugin{Folder: folder, Manifest: Manifest{
		Name: "notes", Version: "1.0.0", Protocol: 1, Title: "Notes",
		Command: []string{"./notes", "--fast"}, Place: "tab", Needs: []string{"agent", "repo"},
	}}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("got %+v, want %+v", p, want)
	}
	if argv, err := p.Argv(); err != nil || !slices.Equal(argv, []string{folder + "/notes", "--fast"}) {
		t.Errorf("starts as %q, %v", argv, err)
	}
}

func TestPlaceAndTabNeed(t *testing.T) {
	testenv.Isolate(t)
	for _, place := range []string{"tab", "pane"} {
		manifest := strings.Replace(good, `needs = ["agent", "repo"]`, "place = \""+place+"\"\nneeds = [\"tab\"]", 1)
		p, err := Load(folderWith(t, manifest))
		if err != nil || p.Place != place || !slices.Equal(p.Needs, []string{"tab"}) {
			t.Errorf("%s: %+v, %v", place, p, err)
		}
	}
}

func TestFind(t *testing.T) {
	testenv.Isolate(t)
	plugins := t.TempDir()
	for folder, manifest := range map[string]string{"notes": good, "other": good, "Upper": good, "empty": ""} {
		write(t, filepath.Join(plugins, folder, "plugin.toml"), manifest, 0o644)
		write(t, filepath.Join(plugins, folder, "notes"), "", 0o755)
	}
	for name, folder := range map[string]string{"changes": "", "notes": filepath.Join(plugins, "notes")} {
		if p, err := Find("/bin/raptorpack", plugins, name); err != nil || p.Name != name || p.Folder != folder {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
	for name, want := range map[string]string{
		"other": `has the plugin "notes"`, "empty": "name is missing", "gone": "isn't installed",
		"Upper": "isn't installed", "": "isn't installed", ".": "isn't installed", "../" + filepath.Base(plugins) + "/notes": "isn't installed",
	} {
		if p, err := Find("/bin/raptorpack", plugins, name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %+v, %v", name, p, err)
		}
	}
}

func TestActions(t *testing.T) {
	testenv.Isolate(t)
	p, err := Load(folderWith(t, `name = "notes"
protocol = 1
title = "Notes"
command = ["./notes"]
needs = ["actions"]

[[actions]]
name = "list"

[[actions]]
name = "report_done"
args = ["id", "note"]
`))
	want := []Action{{Name: "list"}, {Name: "report_done", Args: []string{"id", "note"}}}
	if err != nil || !reflect.DeepEqual(p.Actions, want) {
		t.Errorf("got %+v, %v", p.Actions, err)
	}
}

func TestWrongFields(t *testing.T) {
	testenv.Isolate(t)
	const action = "[[actions]]\nname = \"list\"\n"
	for _, tt := range []struct {
		name, old, new string // what to replace in the good manifest
		want           []string
	}{
		{"broken file", `name = "notes"`, `name = `, []string{"line 1"}},
		{"unknown key", `version`, `colour`, []string{`unknown key "colour"`}},
		{"no name", `name = "notes"`, ``, []string{"name is missing"}},
		{"name as a number", `"notes"`, `5`, []string{"line 1", `"name"`}},
		{"empty name", `"notes"`, `""`, []string{"name", "a-z"}},
		{"capital in the name", `"notes"`, `"Notes"`, []string{"name", "a-z", `"Notes"`}},
		{"path as the name", `"notes"`, `"../notes"`, []string{"name", "a-z", `"../notes"`}},
		{"name like an option", `"notes"`, `"-notes"`, []string{"name", "start with", `"-notes"`}},
		{"line end in the name", `"notes"`, `"notes\n"`, []string{"name", "a-z", `"notes\n"`}},
		{"built-in name", `"notes"`, `"changes"`, []string{"name", `"changes"`, "built-in"}},
		{"escape code in the version", `"1.0.0"`, `"\u001b[2J"`, []string{"version", "control characters"}},
		{"no protocol", `protocol = 1`, ``, []string{"protocol is missing"}},
		{"newer protocol", `protocol = 1`, `protocol = 2`, []string{"protocol must be 1, not 2"}},
		{"protocol as text", `protocol = 1`, `protocol = "1"`, []string{"line 3", `"protocol"`}},
		{"no title", `title = "Notes"`, ``, []string{"title is missing"}},
		{"empty title", `"Notes"`, `" "`, []string{"title is empty"}},
		{"escape code in the title", `"Notes"`, `"\u001b[2J"`, []string{"title", "control characters"}},
		{"no command", `command = ["./notes", "--fast"]`, ``, []string{"command is missing"}},
		{"command as text", `["./notes", "--fast"]`, `"./notes"`, []string{"line 5", `"command"`}},
		{"empty command", `["./notes", "--fast"]`, `[]`, []string{"command must start with a program"}},
		{"empty program", `"./notes"`, `""`, []string{"command must start with a program"}},
		{"unknown need", `"repo"`, `"network"`, []string{"needs", `"network"`}},
		{"unknown place", `needs`, "place = \"window\"\nneeds", []string{"place must be tab or pane", `"window"`}},
		{"empty place", `needs`, "place = \"\"\nneeds", []string{"place must be tab or pane", `""`}},
		{"place as a number", `needs`, "place = 1\nneeds", []string{"line 6", `"place"`}},
		{"actions not listed", `"repo"`, `"actions"`, []string{"there is no [[actions]]"}},
		{"actions not in needs", `needs = ["agent", "repo"]`, action, []string{`needs must have "actions"`}},
		{"action without a name", `needs = ["agent", "repo"]`, "needs = [\"actions\"]\n[[actions]]", []string{"names of actions", `""`}},
		{"action twice", `needs = ["agent", "repo"]`, "needs = [\"actions\"]\n" + action + action, []string{"names of actions", `"list"`, "twice"}},
		{"wrong argument", `needs = ["agent", "repo"]`, "needs = [\"actions\"]\n" + action + `args = ["a=b"]`, []string{"args", `"list"`, `"a=b"`}},
		{"argument twice", `needs = ["agent", "repo"]`, "needs = [\"actions\"]\n" + action + `args = ["a", "a"]`, []string{"args", `"list"`, "twice"}},
		{"unknown key of an action", `needs = ["agent", "repo"]`, "needs = [\"actions\"]\n" + action + `colour = 1`, []string{`unknown key "actions.colour"`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(good, tt.old) {
				t.Fatalf("%q isn't in the manifest", tt.old)
			}
			refused(t, folderWith(t, strings.Replace(good, tt.old, tt.new, 1)), tt.want...)
		})
	}
}

func refused(t *testing.T, folder string, want ...string) {
	t.Helper()
	p, err := Load(folder)
	if err == nil {
		t.Fatal("no error")
	}
	if !reflect.DeepEqual(p, Plugin{}) {
		t.Errorf("%+v came with the error", p)
	}
	for _, want := range append(want, folder+"/plugin.toml: ") {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err, want)
		}
	}
}

func TestNoManifest(t *testing.T) {
	testenv.Isolate(t)
	if _, err := Load(t.TempDir()); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "plugin.toml") {
		t.Errorf("got %v", err)
	}
}

func TestManifestThatIsNoFile(t *testing.T) {
	testenv.Isolate(t)
	folder := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(folder, "plugin.toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := Load(folder)
		ended <- err
	}()
	if err := wait(t, "the end of Load", ended); err == nil || !strings.Contains(err.Error(), "plugin.toml: not a file") {
		t.Errorf("a pipe: %v", err)
	}
	folder = folderWith(t, good+strings.Repeat("#", maxManifest))
	if _, err := Load(folder); err == nil || !strings.Contains(err.Error(), "larger than 1 MiB") {
		t.Errorf("a large file: %v", err)
	}
}

func TestProgram(t *testing.T) {
	testenv.Isolate(t)
	onPath := filepath.Join(os.Getenv("PATH"), "python3")
	write(t, onPath, "", 0o755)

	// The folder itself may be a link, as one to the author's repository.
	real := folderWith(t, good)
	folder := filepath.Join(t.TempDir(), "notes")
	symlink(t, real, folder)
	if err := os.MkdirAll(filepath.Join(real, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(real, "data"), "", 0o644)
	symlink(t, "../notes", filepath.Join(real, "bin", "inside"))
	outside := folderWith(t, good)
	symlink(t, filepath.Join(outside, "notes"), filepath.Join(real, "link"))
	symlink(t, outside, filepath.Join(real, "folder"))

	const leaves = "must be inside the plugin's folder"
	for _, tt := range []struct{ program, want, wrong string }{
		{"python3", onPath, ""},
		{"./notes", folder + "/notes", ""},
		{"bin/../notes", folder + "/notes", ""},
		{"bin/inside", folder + "/bin/inside", ""},
		{"notes", "", `"./name"`},
		{"./gone", "", "isn't in the plugin's folder"},
		{"./data", "", "chmod +x"},
		{"./bin", "", "must be a program"},
		{"../notes", "", leaves},
		{"bin/../../notes/notes", "", leaves},
		{onPath, "", leaves},
		{"./link", "", leaves},
		{"folder/notes", "", leaves},
	} {
		t.Run(tt.program, func(t *testing.T) {
			write(t, filepath.Join(real, "plugin.toml"), strings.Replace(good, "./notes", tt.program, 1), 0o644)
			if tt.wrong != "" {
				refused(t, folder, "command: ", tt.program, tt.wrong)
				return
			}
			p, err := Load(folder)
			if err != nil {
				t.Fatal(err)
			}
			if argv, err := p.Argv(); err != nil || !slices.Equal(argv, []string{tt.want, "--fast"}) {
				t.Errorf("starts as %q, %v", argv, err)
			}
		})
	}
}

func TestProgramGoneAfterLoad(t *testing.T) {
	testenv.Isolate(t)
	folder := folderWith(t, good)
	p, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(folder, "notes")); err != nil {
		t.Fatal(err)
	}
	if argv, err := p.Argv(); err == nil {
		t.Errorf("starts as %q", argv)
	}
}

func TestBuiltIn(t *testing.T) {
	testenv.Isolate(t)
	const binary = "/My Apps/raptorpack"
	plugins := BuiltIn(binary)
	if len(plugins) != 4 || plugins[0].Name != "changes" || plugins[1].Name != "tasks" || plugins[2].Name != "reminders" || plugins[3].Name != "pond" {
		t.Fatalf("got %+v", plugins)
	}
	if argv, err := plugins[0].Argv(); err != nil || !slices.Equal(argv, []string{binary, "plugin-run", "changes"}) {
		t.Errorf("starts as %q, %v", argv, err)
	}
	if pond := plugins[3]; pond.Title != "Crabs" || !slices.Equal(pond.Needs, []string{"tab"}) {
		t.Errorf("the pond: %+v", pond)
	}
	// These lists are all that agents may pass.
	taskActions := func(addArgs ...string) []Action {
		return []Action{
			{Name: "list"},
			{Name: "add", Args: append([]string{"title", "due", "notes", "list"}, addArgs...)},
			{Name: "report_done", Args: []string{"id", "note"}},
		}
	}
	for _, p := range plugins {
		if place := map[string]string{"pond": "pane"}[p.Name]; p.Place != cmp.Or(place, "tab") {
			t.Errorf("%s has the place %q", p.Name, p.Place)
		}
		want := map[string][]Action{"changes": nil, "tasks": taskActions("parent"), "reminders": taskActions()}[p.Name]
		if !reflect.DeepEqual(p.Actions, want) {
			t.Errorf("%s has the actions %+v, want %+v", p.Name, p.Actions, want)
		}
	}
}

func TestCheckCall(t *testing.T) {
	m := Manifest{Name: "notes", Actions: []Action{{Name: "add", Args: []string{"text", "due_date"}}, {Name: "list"}}}
	for _, tt := range []struct {
		action string
		args   map[string]string
		wrong  string
	}{
		{"add", map[string]string{"text": "milk", "due_date": "today"}, ""},
		{"add", nil, ""},
		{"list", map[string]string{}, ""},
		{"remove", nil, `the plugin "notes" has no action "remove". Its actions are add, list`},
		{"add", map[string]string{"text": "milk", "zz": "", "due": ""}, `the action "add" has no argument "due". Its arguments are text, due_date`},
		{"list", map[string]string{"all": "yes"}, `the action "list" takes no arguments, so "all" is wrong`},
	} {
		err := m.CheckCall(tt.action, tt.args)
		if got := fmt.Sprint(err); tt.wrong == "" && err != nil || tt.wrong != "" && got != tt.wrong {
			t.Errorf("%s %v: %v", tt.action, tt.args, err)
		}
	}
	if err := (Manifest{Name: "changes"}).CheckCall("add", nil); fmt.Sprint(err) != `the plugin "changes" has no actions` {
		t.Errorf("without actions: %v", err)
	}
}

func wait[T any](t *testing.T, what string, from <-chan T) T {
	t.Helper()
	select {
	case got := <-from:
		return got
	case <-time.After(20 * time.Second):
		t.Fatalf("not in time: %s", what)
		panic("unreachable")
	}
}
