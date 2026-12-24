package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/tasks"
)

const nothingLeftV3 = "Nothing of RaptorPack 3 is left to copy.\n"

func (h v1Home) v3(name string) string { return filepath.Join(v3Config(h.Home), name) }

func (h v1Home) importAll() string {
	h.t.Helper()
	out, err := h.run("", SetupOptions{Yes: true, Import: true}, false)
	if err != nil {
		h.t.Fatalf("%v\n%s", err, out)
	}
	return out
}

func (h v1Home) wantConfig(change func(*config.Config)) {
	h.t.Helper()
	want := config.Defaults()
	change(&want)
	if got, err := config.Load(h.Settings()); err != nil || !reflect.DeepEqual(got, want) {
		h.t.Errorf("config.toml has %+v, %v; want %+v", got, err, want)
	}
}

func wantNone(t *testing.T, out string, unwanted ...string) {
	t.Helper()
	for _, part := range unwanted {
		if strings.Contains(out, part) {
			t.Errorf("%q in:\n%s", part, out)
		}
	}
}

// The files of a real home that had 2.0 and then RaptorPack 3.
func TestImportV3(t *testing.T) {
	h := newV1Home(t)
	file := h.v3("settings.lua")
	const lua = "return {\n\ttabs = {\n\t\t\"changes\",\n\t},\n\twidth = 30,\n}\n"
	const toml = "plugins = [\"changes\", \"pond\"]\n\n[pond]\nauto_show = false\n"
	h.put(file, lua)
	h.put(h.Settings(), toml)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}

	out, err := h.run("", SetupOptions{DryRun: true}, false)
	runWant(t, out, err, "RaptorPack 3 is here. Setup can copy from it, and only reads its files:\n  - the sidecar's width 30, to "+h.Settings()+"\nLeft out:\n",
		"  - the tabs Changes of "+file+", since "+h.Settings()+" has the tabs Changes, pond\n")
	wantNone(t, out, "1.x", "crab pond's")
	editWant(t, h.Settings(), toml, 0o644)

	out = h.importAll()
	runWant(t, out, nil, "\nCopied from RaptorPack 3:\n  - the sidecar's width 30, to "+h.Settings()+"\n<unlock>")
	h.wantConfig(func(c *config.Config) {
		c.Plugins, c.Sidecar.Width, c.Pond.AutoShow = config.Plugins{"changes", "pond"}, 30, false
	})
	if set, err := settingsSet(h.Settings()); err != nil || !set["sidecar.width"] {
		t.Errorf("the width isn't in config.toml, or %v", err)
	}

	copied := h.read(h.Settings())
	runWant(t, h.importAll(), nil, nothingLeftV3, "the tabs Changes of ")
	out, err = h.run("", SetupOptions{Yes: true}, false)
	runWant(t, out, err)
	wantNone(t, out, "RaptorPack 3")
	if got := h.read(h.Settings()); got != copied {
		t.Errorf("a second run changed config.toml to %q", got)
	}
	editWant(t, file, lua, 0o644)
	if info, err := os.Stat(file); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the time of settings.lua changed: %v, %v", info, err)
	}
}

func TestImportV3AllSettings(t *testing.T) {
	h := newV1Home(t)
	h.put(h.v3("settings.lua"), `return { auto_show = false, width = 55, tabs = { "tasks", "mine", "changes", "tasks" }, dashboard_open = "tab" }`)
	runWant(t, h.importAll(), nil, "  - auto-show off, to ", "  - the sidecar's width 55, to ", "  - the tabs Tasks, Changes, to plugins in ",
		"  - the Dashboard in a tab, to ", "  - the crab pond's auto-show off, to ", "  - the tab \"mine\", which RaptorPack has no plugin for\n")
	h.wantConfig(func(c *config.Config) {
		c.Sidecar = config.Sidecar{Width: 55}
		c.Plugins, c.Dashboard.Open, c.Pond.AutoShow = config.Plugins{"tasks", "changes"}, config.Tab, false
	})
	runWant(t, h.importAll(), nil, nothingLeftV3)
}

func TestImportV3Pond(t *testing.T) {
	for _, test := range []struct {
		name, lua, setup, toml string
		want, set              bool
	}{
		{name: "unset", lua: "return {}", set: true},
		{name: "only setup.json", setup: "{}", set: true},
		{name: "on", lua: "return { pond_auto_show = true }", want: true, set: true},
		{name: "not valid, so v3 had it off", lua: "return { pond_auto_show = 1 }", set: true},
		{name: "in config.toml", lua: "return { pond_auto_show = false }", toml: "[pond]\nauto_show = true\n", want: true, set: true},
		{name: "no v3", want: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newV1Home(t)
			for path, text := range map[string]string{
				h.v3("settings.lua"): test.lua, filepath.Join(v3State(h.Home), "setup.json"): test.setup, h.Settings(): test.toml,
			} {
				if text != "" {
					h.put(path, text)
				}
			}
			h.importAll()
			h.wantPondAutoShow(test.want)
			if set, err := settingsSet(h.Settings()); err != nil || set[pondAutoShow] != test.set {
				t.Errorf("pond.auto_show is set: %v, %v; want %v", set[pondAutoShow], err, test.set)
			}
			if test.toml != "" {
				editWant(t, h.Settings(), test.toml, 0o644)
			}
		})
	}
}

func TestImportV3LeftOut(t *testing.T) {
	h := newV1Home(t)
	file := h.v3("settings.lua")
	ran := filepath.Join(h.Home, "ran")
	h.put(file, `return { side = "left", colour = "red", auto_show = os.execute("touch `+ran+`"), dashboard_open = "window", width = 45 }`)
	runWant(t, h.importAll(), nil, "  - side of "+file+", which RaptorPack has no setting for\n",
		"  - colour of "+file+", which RaptorPack has no setting for\n",
		"  - auto_show of "+file+", which isn't a plain value\n",
		"  - dashboard_open of "+file+", which has a value that RaptorPack doesn't take\n",
		"Copied from RaptorPack 3:\n  - the sidecar's width 45, to ")
	h.wantConfig(func(c *config.Config) { c.Sidecar.Width, c.Pond.AutoShow = 45, false })
	if _, err := os.Lstat(ran); err == nil {
		t.Error("setup ran settings.lua")
	}

	h = newV1Home(t)
	file = h.v3("settings.lua")
	h.put(file, "return {\n\twidth = 45,\n")
	h.put(h.v3(v1TasksFile), v1Tasks)
	runWant(t, h.importAll(), nil, "  - "+file+", which can't be read: line 3 isn't plain settings",
		"Copied from RaptorPack 3:\n  - the crab pond's auto-show off, to ", "  - the state of Google Tasks, to ")
	h.wantConfig(func(c *config.Config) { c.Pond.AutoShow = false })

	h = newV1Home(t)
	h.put(h.v3("settings.lua"), "return { width = 45 }")
	h.put(h.Settings(), "plugins = [\n")
	runWant(t, h.importAll(), nil, nothingLeftV3, "  - the settings of RaptorPack 3, since "+h.Settings()+": ")
	editWant(t, h.Settings(), "plugins = [\n", 0o644)
}

// RaptorPack 3 is newer than 1.x, so what it has wins, and 1.x gives the rest.
func TestImportV3And1x(t *testing.T) {
	h := newV1Home(t)
	h.putAll()
	h.put(filepath.Join(h.extensions(), "rex-crab-pond", "settings.json"), `{"auto_show": false}`)
	h.put(h.v3("settings.lua"), `return { tabs = {}, pond_auto_show = true }`)
	h.put(h.v3(v1TasksFile), `{"changed_at": 7.0}`)
	before := h.v1Snapshot()

	out := h.importAll()
	runWant(t, out, nil, "rex-extensions 1.x and RaptorPack 3 are here. Setup can copy from them, and only reads their files:\n",
		"Copied from 1.x and RaptorPack 3:\n", "  - no tab besides Session, to plugins in ", "  - auto-show off, to ", "  - the state of Reminders, to ")
	wantNone(t, out, "the tabs", "crab pond's auto-show off")
	h.wantConfig(func(c *config.Config) { c.Sidecar.AutoShow, c.Plugins = false, config.Plugins{} })
	h.wantJSON(filepath.Join(h.PluginData("tasks"), tasks.GoogleStateFile), map[string]any{"changed_at": 7})
	h.wantJSON(filepath.Join(h.PluginData("reminders"), tasks.RemindersStateFile),
		map[string]any{"review": map[string]any{"last": "2026-12-16", "streak": 1}, "hidden_lists": map[string]any{"L1": true}})
	if h.v1Snapshot() != before {
		t.Error("the import changed a file of 1.x")
	}
	editWant(t, h.v3(v1TasksFile), `{"changed_at": 7.0}`, 0o644)
	runWant(t, h.importAll(), nil, "Nothing of rex-extensions 1.x and RaptorPack 3 is left to copy.\n")
}

func TestImportV3TaskStates(t *testing.T) {
	h := newV1Home(t)
	own := filepath.Join(h.PluginData("tasks"), tasks.GoogleStateFile)
	h.put(own, `{"changed_at": 5}`)
	h.put(h.v3(v1TasksFile), v1Tasks)
	h.put(h.v3(v1RemindersFile), v1Reminders)
	out := h.importAll()
	runWant(t, out, nil, "Copied from RaptorPack 3:\n  - the state of Reminders, to ")
	wantNone(t, out, "Google Tasks")
	editWant(t, own, `{"changed_at": 5}`, 0o644)
	runWant(t, h.importAll(), nil, nothingLeftV3)
}

func TestReadLuaSettings(t *testing.T) {
	for text, want := range map[string][]luaField{
		"return {}": nil,
		"-- mine\nreturn { --[[ a } ]] a = 1.5; [\"b\"] = 'x', c = { 'p', \"q\"; }, d = -2e1, } ; -- end": {
			{"a", 1.5}, {"b", "x"}, {"c", []string{"p", "q"}}, {"d", -20.0},
		},
		"return { a = 1, b = false, a = true }":                       {{"b", false}, {"a", true}},
		`return { a = f(1, { b = 2 }, "},", [[}]]), c = 3 }`:          {{"a", nil}, {"c", 3.0}},
		"return { a = 1 + 1, b = { x = 1, y = 2 }, c = nil, d = {} }": {{"a", nil}, {"b", nil}, {"c", nil}, {"d", []string{}}},
		`return { "lone", [1] = 2, f(), a == 1 }`:                     {{`"lone"`, nil}, {"[1] = 2", nil}, {"f()", nil}, {"a == 1", nil}},
	} {
		if got, err := readLuaSettings(text); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s gives %#v, %v; want %#v", text, got, err, want)
		}
	}
	for _, text := range []string{
		"", "{}", "return", "return 5", "return {", "return { a = }", "return { a = 1", "return { a = 'x }", "return { a = [[x }",
		"return { a = (1 }", "return { , }", "return {} x = 1", "local w = 1 return { a = w }", "return { --[[ a = 1 }",
		"return { a = function() local b, width = 1, 2 end }",
	} {
		if got, err := readLuaSettings(text); err == nil {
			t.Errorf("%q gives %#v, want an error", text, got)
		}
	}
}
