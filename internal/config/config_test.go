package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func load(t *testing.T, text string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestMissingFile(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Log.Level.Level != slog.LevelInfo {
		t.Errorf("log.level is %v, want info", c.Log.Level)
	}
	if c.Sidecar != (Sidecar{AutoShow: true, Width: 30}) {
		t.Errorf("sidecar is %+v", c.Sidecar)
	}
	if c.Dashboard.Open != Float {
		t.Errorf("dashboard.open is %q", c.Dashboard.Open)
	}
	if !c.Pond.AutoShow {
		t.Error("pond.auto_show is off")
	}
	if c.Autopilot != (Autopilot{Seconds: 10}) {
		t.Errorf("autopilot is %+v", c.Autopilot)
	}
}

func TestKeys(t *testing.T) {
	keys, err := Keys("Plugins = []\n[Sidecar]\nAuto_Show = false\n")
	if want := map[string]bool{"plugins": true, "sidecar": true, "sidecar.auto_show": true}; err != nil || !reflect.DeepEqual(keys, want) {
		t.Errorf("got %v, %v; want %v", keys, err, want)
	}
	if _, err := Keys("[sidecar]\nwide = true\n"); err == nil {
		t.Error("took an unknown key")
	}
}

func TestSidecar(t *testing.T) {
	for text, want := range map[string]Sidecar{
		"[sidecar]\n":                               {true, 30},
		"[sidecar]\nauto_show = false\n":            {false, 30},
		"sidecar.width = 45\n":                      {true, 45},
		"sidecar = { auto_show = true, width = 10}": {true, 10},
	} {
		if c, err := load(t, text); err != nil || c.Sidecar != want {
			t.Errorf("%q gives %+v, %v", text, c.Sidecar, err)
		}
	}
}

func TestPond(t *testing.T) {
	for text, want := range map[string]Pond{
		"":                               {true},
		"[pond]\n":                       {true},
		"[pond]\nauto_show = false\n":    {false},
		"pond.auto_show = true\n":        {true},
		"pond = { auto_show = false }\n": {false},
		"[sidecar]\nauto_show = false\n": {true},
		"plugins = [\"pond\"]\n[pond]\n": {true},
	} {
		if c, err := load(t, text); err != nil || c.Pond != want {
			t.Errorf("%q gives %+v, %v", text, c.Pond, err)
		}
	}
}

func TestAutopilot(t *testing.T) {
	for text, want := range map[string]Autopilot{
		"[autopilot]\n":               {false, 10},
		"[autopilot]\nall = true\n":   {true, 10},
		"autopilot.seconds = 3\n":     {false, 3},
		"autopilot = {seconds = 600}": {false, 600},
	} {
		if c, err := load(t, text); err != nil || c.Autopilot != want {
			t.Errorf("%q gives %+v, %v", text, c.Autopilot, err)
		}
	}
}

// Pond's settings are a table of their own, since plugins is a list at the top.
func TestSetPondKeepsPlugins(t *testing.T) {
	for _, c := range []struct{ name, before, after string }{
		{
			"without a pond table",
			"plugins = [\n  # first\n  \"changes\",\n  \"pond\",\n]\n",
			"plugins = [\n  # first\n  \"changes\",\n  \"pond\",\n]\n\n[pond]\nauto_show = false\n",
		},
		{
			"next to the sidecar's",
			"plugins = [\"pond\"]\n\n[sidecar]\nauto_show = true\n\n[pond]\nauto_show = true # strip\n",
			"plugins = [\"pond\"]\n\n[sidecar]\nauto_show = true\n\n[pond]\nauto_show = false # strip\n",
		},
		{
			"in an empty pond table",
			"plugins = []\n[pond]\n[sidecar]\nwidth = 40\n",
			"plugins = []\n[pond]\nauto_show = false\n[sidecar]\nwidth = 40\n",
		},
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(c.before), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Set(path, "pond.auto_show", false); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if data, _ := os.ReadFile(path); string(data) != c.after {
			t.Errorf("%s: %q, want %q", c.name, data, c.after)
		}
		if got, err := Load(path); err != nil || got.Pond.AutoShow || !got.Sidecar.AutoShow {
			t.Errorf("%s: %+v, %v", c.name, got, err)
		}
	}
}

func TestSetPluginKeepsPond(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Set(path, "pond.auto_show", false); err != nil {
		t.Fatal(err)
	}
	if _, err := SetPlugin(path, "pond", true); err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "pond.auto_show", true); err != nil {
		t.Fatal(err)
	}
	const want = "plugins = [\"pond\"]\n[pond]\nauto_show = true\n"
	if data, _ := os.ReadFile(path); string(data) != want {
		t.Errorf("%q, want %q", data, want)
	}
	if c, err := Load(path); err != nil || !c.Pond.AutoShow || !slices.Equal(c.Plugins, []string{"pond"}) {
		t.Errorf("%+v, %v", c, err)
	}
}

func TestPlugins(t *testing.T) {
	for text, want := range map[string][]string{
		"":                                   nil,
		"plugins = []\n":                     {},
		"plugins = [\"b-2\", \"changes\"]\n": {"b-2", "changes"},
	} {
		if c, err := load(t, text); err != nil || !slices.Equal(c.Plugins, want) {
			t.Errorf("%q gives %v, %v", text, c.Plugins, err)
		}
	}
}

func TestDashboardOpen(t *testing.T) {
	for text, want := range map[string]Open{
		"":                              Float,
		"[dashboard]\n":                 Float,
		"[dashboard]\nopen = \"tab\"\n": Tab,
		"dashboard.open = \"float\"\n":  Float,
	} {
		if c, err := load(t, text); err != nil || c.Dashboard.Open != want {
			t.Errorf("%q gives %q, %v", text, c.Dashboard.Open, err)
		}
	}
}

func TestSetRefusesABadDashboardOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Set(path, "dashboard.open", "side"); err == nil {
		t.Error("no error")
	}
	if err := Set(path, "dashboard.open", "tab"); err != nil {
		t.Error(err)
	}
	if c, err := Load(path); err != nil || c.Dashboard.Open != Tab {
		t.Errorf("open %q, %v", c.Dashboard.Open, err)
	}
}

func TestSetRefusesABadWidth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Set(path, "sidecar.width", 95); err == nil {
		t.Error("no error")
	}
	if err := Set(path, "sidecar.width", 40); err != nil {
		t.Error(err)
	}
	if c, err := Load(path); err != nil || c.Sidecar.Width != 40 {
		t.Errorf("width %d, %v", c.Sidecar.Width, err)
	}
}

func TestUnreadableFile(t *testing.T) {
	if _, err := Load(t.TempDir()); err == nil {
		t.Error("a folder was accepted as the settings file")
	}
}

func TestLogLevel(t *testing.T) {
	for text, want := range map[string]slog.Level{
		"":                             slog.LevelInfo,
		"[log]\n":                      slog.LevelInfo,
		"[log]\nlevel = \"debug\"\n":   slog.LevelDebug,
		"log.level = \"info\"\n":       slog.LevelInfo,
		"log = { level = \"warn\" }":   slog.LevelWarn,
		"[log]\nlevel = \"error\" # x": slog.LevelError,
	} {
		c, err := load(t, text)
		if err != nil {
			t.Errorf("%q: %v", text, err)
		} else if c.Log.Level.Level != want {
			t.Errorf("%q gives %v, want %v", text, c.Log.Level, want)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"unknown key", "# x\n[log]\nlevel = \"debug\"\ncolour = 1\n", []string{"line 4 ", `"log.colour"`, "unknown key"}},
		{"unknown dotted key", "\n\nlog.colour = 1\n", []string{"line 3 ", `"log.colour"`, "unknown key"}},
		{"unknown inline key", "\nlog = { colour = 1 }\n", []string{"line 2 ", `"log.colour"`, "unknown key"}},
		{"unknown top key", "\ncolour = [\n1,\n2,\n]\n", []string{"line 2 ", `"colour"`, "unknown key"}},
		{"unknown table", "\n\n[colours]\nred = 1\n", []string{"line 3 ", `"colours"`, "unknown key"}},
		{"unknown nested table", "\n\n[a.b]\nred = 1\n", []string{"line 3 ", `"a.b"`, "unknown key"}},
		{"unknown list of tables", "\n[[colours]]\nred = 1\n[[colours]]\nred = 2\n", []string{`"colours"`, "unknown key"}},
		{"number as level", "\n[log]\nlevel = 5\n", []string{"line 3 ", `"log.level"`, "debug, info, warn or error"}},
		{"list as level", "\n[log]\nlevel = [\"debug\"]\n", []string{"line 3 ", `"log.level"`, "incompatible types"}},
		{"unknown level", "\n[log]\nlevel = \"loud\"\n", []string{"line 3 ", `"log.level"`, `"loud"`}},
		{"too wide", "\n[sidecar]\nwidth = 91\n", []string{"line 3 ", `"sidecar.width"`, "from 10 to 90", "91"}},
		{"part of a percent", "\n[sidecar]\nwidth = 30.5\n", []string{"line 3 ", `"sidecar.width"`, "whole number"}},
		{"word as a switch", "\n[sidecar]\nauto_show = \"no\"\n", []string{"line 3 ", `"sidecar.auto_show"`, "incompatible types"}},
		{"word as the pond's switch", "\n[pond]\nauto_show = \"no\"\n", []string{"line 3 ", `"pond.auto_show"`, "incompatible types"}},
		{"unknown pond key", "\n[pond]\nfish = 1\n", []string{"line 3 ", `"pond.fish"`, "unknown key"}},
		{"unknown place", "\n[dashboard]\nopen = \"side\"\n", []string{"line 3 ", `"dashboard.open"`, "float or tab", `"side"`}},
		{"number as a place", "\ndashboard.open = 1\n", []string{"line 2 ", `"dashboard.open"`, "float or tab"}},
		{"too short a wait", "\n[autopilot]\nseconds = 2\n", []string{"line 3 ", `"autopilot.seconds"`, "from 3 to 600", "2"}},
		{"too long a wait", "\n[autopilot]\nseconds = 601\n", []string{"line 3 ", `"autopilot.seconds"`, "from 3 to 600", "601"}},
		{"word as Autopilot's switch", "\n[autopilot]\nall = \"yes\"\n", []string{"line 3 ", `"autopilot.all"`, "incompatible types"}},
		{"string as plugins", "\nplugins = \"a\"\n", []string{"line 2 ", `"plugins"`, "a list of names"}},
		{"number as a plugin", "\nplugins = [1]\n", []string{"line 2 ", `"plugins"`, "not 1"}},
		{"path as a plugin", "\nplugins = [\"a\", \"../b\"]\n", []string{"line 2 ", `"plugins"`, `not "../b"`}},
		{"plugin without a name", "\nplugins = [\"\"]\n", []string{"line 2 ", `"plugins"`, `not ""`}},
		{"plugin twice", "\nplugins = [\"a\", \"a\"]\n", []string{"line 2 ", `"plugins"`, `"a" twice`}},
		{"string as table", "\nlog = \"debug\"\n", []string{"line 2 ", `"log"`, "expected table"}},
		{"broken file", "[log]\nlevel = \n", []string{"line 2 "}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := load(t, tt.text)
			if err == nil {
				t.Fatal("no error")
			}
			if !reflect.DeepEqual(c, Defaults()) {
				t.Errorf("settings %v came with the error", c)
			}
			for _, want := range append(tt.want, "config.toml: ") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q lacks %q", err, want)
				}
			}
		})
	}
}
