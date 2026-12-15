package config

import (
	"log/slog"
	"os"
	"path/filepath"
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
		{"string as table", "\nlog = \"debug\"\n", []string{"line 2 ", `"log"`, "expected table"}},
		{"broken file", "[log]\nlevel = \n", []string{"line 2 "}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := load(t, tt.text)
			if err == nil {
				t.Fatal("no error")
			}
			if c != (Config{}) {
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
