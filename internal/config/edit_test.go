package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestEditText(t *testing.T) {
	for _, tt := range []struct {
		name, data, key string
		value           any
		want            string
	}{
		{"empty file", "", "sidecar.auto_show", false, "[sidecar]\nauto_show = false\n"},
		{"top key", "# x\n[log]\n", "width", 30, "width = 30\n# x\n[log]\n"},
		{"new table", "# mine\n[log]\nlevel = \"info\" # x\n", "sidecar.width", 30,
			"# mine\n[log]\nlevel = \"info\" # x\n\n[sidecar]\nwidth = 30\n"},
		{"new table, no last line ending", "[log]", "a.b", 1, "[log]\n\n[a]\nb = 1\n"},
		{"new table beside its subtable", "[A.sub]\nx = 1\n", "a.b", 1, "A.b = 1\n[A.sub]\nx = 1\n"},
		{"new key", "[a] # one\n# two\nx = 1\n\n[b]\nx = 1\n", "a.y", true, "[a] # one\ny = true\n# two\nx = 1\n\n[b]\nx = 1\n"},
		{"new key in the last table", "[b]\n[a]", "a.y", 1, "[b]\n[a]\ny = 1"},
		{"new key, other case", "[ LOG ]\n", "log.level", "info", "[ LOG ]\nlevel = \"info\"\n"},
		{"new key, dotted table", "a.x = 1\n", "a.y", 2, "a.y = 2\na.x = 1\n"},
		{"new subtable, dotted table", "a.x = 1\n", "a.b.y", 2, "a.x = 1\n\n[a.b]\ny = 2\n"},
		{"new key, Windows", "# x\r\n[a]\r\nx = 1\r\n", "a.y", 2, "# x\r\n[a]\r\ny = 2\r\nx = 1\r\n"},
		{"new table, Windows", "[a]\r\n", "b.y", 2, "[a]\r\n\r\n[b]\r\ny = 2\r\n"},
		{"comments", "# level = \"a\"\n[log] # b\n\t# c\n  level  =  \"#d\"  # \"e\"\n# f", "log.level", "warn",
			"# level = \"a\"\n[log] # b\n\t# c\n  level  =  \"warn\"  # \"e\"\n# f"},
		{"right table", "[a]\nx = 1\n[b]\nx = 1\n", "b.x", 2, "[a]\nx = 1\n[b]\nx = 2\n"},
		{"other case", "[Log]\nLevel = 'info'\r\n", "log.level", "warn", "[Log]\nLevel = \"warn\"\r\n"},
		{"dotted key", "Log.Level = \"info\"\n", "log.level", "warn", "Log.Level = \"warn\"\n"},
		{"quoted key", "[\"log\"]\n\"level\" = \"info\"\n", "log.level", "warn", "[\"log\"]\n\"level\" = \"warn\"\n"},
		{"text in a string", "x = '''\n[a]\ny = 1\n'''\n[a]\ny = 1\n", "a.y", 2, "x = '''\n[a]\ny = 1\n'''\n[a]\ny = 2\n"},
		{"new key and text in a string", "x = '''\n[a]\n'''\n[a]\n", "a.y", 2, "x = '''\n[a]\n'''\n[a]\ny = 2\n"},
		{"same value", "log = { level = \"info\" }", "log.level", "info", "log = { level = \"info\" }"},
		{"special characters", "[a]\nx = \"\\\"\"\n", "a.x", "\"\\\n$1#", "[a]\nx = \"\\\"\\\\\\n$1#\"\n"},
		{"new list", "# x\n[log]\n", "plugins", []string{"a", "b"}, "plugins = [\"a\", \"b\"]\n# x\n[log]\n"},
		{"list on one line", "# x\nplugins = [ 'a', \"b\", ]  # [\"y\"]\nz = 1\n", "plugins", []string{"b"},
			"# x\nplugins = [\"b\"]  # [\"y\"]\nz = 1\n"},
		{"list emptied", "plugins = [\"a\"]\n", "plugins", []string(nil), "plugins = []\n"},
		{"empty list", "plugins = []\n[log]\n", "plugins", []string{"a"}, "plugins = [\"a\"]\n[log]\n"},
		{"list over lines", "# x\nplugins = [\n\t\"a\",\n\t\"b\"\n] # y\n\n[log]\n", "plugins", []string{"b", "c"},
			"# x\nplugins = [\n  \"b\",\n  \"c\",\n] # y\n\n[log]\n"},
		{"comments in a list", "plugins = [ # ]\n  \"a\", # it's \"b\"\n  # \"c\",\n]\n", "plugins", []string{"a", "d"},
			"plugins = [\n  # ]\n  # it's \"b\"\n  # \"c\",\n  \"a\",\n  \"d\",\n]\n"},
		{"list over lines, Windows", "plugins = [\r\n  \"a\", # x\r\n]\r\n", "plugins", []string{},
			"plugins = [\r\n  # x\r\n]\r\n"},
		{"right list", "x = [\"a\"]\nplugins = [\"a\"]\n[b]\nplugins = [\"a\"]\n", "plugins", []string{"#]", "\""},
			"x = [\"a\"]\nplugins = [\"#]\", \"\\\"\"]\n[b]\nplugins = [\"a\"]\n"},
		{"same list", "plugins = [\n\"a\" ]", "plugins", []string{"a"}, "plugins = [\n\"a\" ]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := editText(tt.data, tt.key, tt.value)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEditTextRefuses(t *testing.T) {
	for _, tt := range []struct{ name, data, want string }{
		{"broken file", "[log]\nlevel = \n", "line 2"},
		{"key twice", "[log]\nlevel = \"info\"\nLevel = \"info\"\n", "twice"},
		{"table twice", "[log]\n[Log]\n", "twice"},
		{"not a table", "log = 1\n", "not a table"},
		{"list of tables", "[[log]]\nlevel = \"info\"\n", "not a table"},
		{"key is a table", "[log.level]\n", "by hand"},
		{"change in an inline table", "log = { level = \"info\" }\n", "by hand"},
		{"add to an inline table", "log = { x = 1 }\n", "by hand"},
		{"string over lines", "[log]\nlevel = \"\"\"\ninfo\"\"\"\n", "by hand"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := editText(tt.data, "log.level", "warn")
			if err == nil {
				t.Fatalf("no error, got %q", got)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%q lacks %q", err, tt.want)
			}
		})
	}
}

func editRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSetMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.toml")
	if err := Set(path, "log.level", "debug"); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Log.Level.Level != slog.LevelDebug {
		t.Errorf("log.level is %v, want debug", c.Log.Level)
	}
}

func TestSetIfUnset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := SetIfUnset(path, "sidecar.auto_show", false); err != nil {
		t.Fatal(err)
	}
	if err := SetIfUnset(path, "sidecar.auto_show", true); err != nil {
		t.Fatal(err)
	}
	if got, want := editRead(t, path), "[sidecar]\nauto_show = false\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := os.WriteFile(path, []byte("[Sidecar]\nAuto_Show = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetIfUnset(path, "sidecar.auto_show", true); err != nil {
		t.Fatal(err)
	}
	if err := SetIfUnset(path, "plugins", []string{"changes"}); err != nil {
		t.Fatal(err)
	}
	if got, want := editRead(t, path), "plugins = [\"changes\"]\n[Sidecar]\nAuto_Show = false\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := os.WriteFile(path, []byte("plugins = [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetIfUnset(path, "plugins", []string{"changes"}); err == nil {
		t.Error("changed a broken file")
	}
}

func TestSetNewTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("# mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "log.level", "debug"); err != nil {
		t.Fatal(err)
	}
	if got, want := editRead(t, path), "# mine\n\n[log]\nlevel = \"debug\"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("files were left behind: %v", entries)
	}
}

func TestSetKeepsLinkAndMode(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target.toml"), filepath.Join(dir, "config.toml")
	if err := os.WriteFile(target, []byte("[log]\nlevel = \"info\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.toml", link); err != nil {
		t.Fatal(err)
	}
	if err := Set(link, "log.level", "warn"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != "target.toml" {
		t.Errorf("the link is %q, %v", got, err)
	}
	if got, want := editRead(t, target), "[log]\nlevel = \"warn\"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the mode is %v", info.Mode())
	}
}

func TestSetRefuses(t *testing.T) {
	for _, tt := range []struct {
		name, data, value string
		mode              os.FileMode
	}{
		{"broken file", "[log]\nlevel = \n", "warn", 0o600},
		{"unknown key in the file", "colour = 1\n", "warn", 0o600},
		{"wrong value", "[log]\nlevel = \"info\"\n", "loud", 0o600},
		{"read-only file", "[log]\nlevel = \"info\"\n", "warn", 0o400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tt.data), tt.mode); err != nil {
				t.Fatal(err)
			}
			err := Set(path, "log.level", tt.value)
			if err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("the error is %v", err)
			}
			if got := editRead(t, path); got != tt.data {
				t.Errorf("the file became %q", got)
			}
			entries, err := os.ReadDir(filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Errorf("files were left behind: %v", entries)
			}
		})
	}
}

func TestSetPlugins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, names := range [][]string{{"a", "b"}, {"b"}, {}} {
		if err := Set(path, "plugins", names); err != nil {
			t.Fatal(err)
		}
		if c, err := Load(path); err != nil || !slices.Equal(c.Plugins, names) {
			t.Errorf("%v became %v, %v", names, c.Plugins, err)
		}
	}
	if err := Set(path, "plugins", []string{"../b"}); err == nil {
		t.Error("a path was saved as a name")
	}
}

func TestPluginChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	step := func(want string, change func() (bool, error), wantChanged bool) {
		t.Helper()
		changed, err := change()
		c, loadErr := Load(path)
		if got := strings.Join(c.Plugins, " "); got != want || changed != wantChanged || err != nil || loadErr != nil {
			t.Errorf("%q, changed %t, %v, %v, want %q", got, changed, err, loadErr, want)
		}
	}
	set := func(name string, on bool) func() (bool, error) {
		return func() (bool, error) { return SetPlugin(path, name, on) }
	}
	move := func(name string, by int) func() (bool, error) {
		return func() (bool, error) { return false, MovePlugin(path, name, by) }
	}
	step("", set("a", false), false)
	if _, err := os.Stat(path); err == nil {
		t.Error("a file for no change")
	}
	step("a", set("a", true), true)
	step("a b", set("b", true), true)
	step("a b", set("a", true), false)
	step("b a", move("b", -1), false)
	step("b a", move("b", -1), false)
	step("b a", move("a", 1), false)
	step("b a", move("off", 1), false)
	step("a", set("b", false), true)

	if changed, err := SetPlugin(path, "../b", true); err == nil || changed {
		t.Errorf("a path was saved as a name: %v", err)
	}
	if err := os.WriteFile(path, []byte("plugins = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := SetPlugin(path, "a", true); err == nil || changed || !strings.Contains(err.Error(), path) {
		t.Errorf("in a broken file: %v", err)
	}
}

func TestChangesAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.toml")
	const each = 10
	var writers sync.WaitGroup
	for _, side := range []string{"a", "b", "c"} {
		writers.Go(func() {
			for i := range each {
				if _, err := SetPlugin(path, fmt.Sprint(side, i), true); err != nil {
					t.Error(err)
				}
				if err := Set(path, "sidecar.width", 10+i); err != nil {
					t.Error(err)
				}
			}
		})
	}
	writers.Wait()
	if c, err := Load(path); err != nil || len(c.Plugins) != 3*each {
		t.Errorf("%d of %d plugins are on, %v", len(c.Plugins), 3*each, err)
	}
}

func TestSetRefusesLinkToNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink("missing.toml", path); err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "log.level", "warn"); err == nil {
		t.Error("no error")
	}
	if _, err := os.Readlink(path); err != nil {
		t.Error(err)
	}
}

// Another program changes the file after it was read and before it's replaced.
func TestSetKeepsAnotherProgramsChange(t *testing.T) {
	const before, theirs = "[log]\nlevel = \"info\"\n", "[log]\nlevel = \"debug\" # mine\n"
	put := func(t *testing.T, path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name   string
		exists bool
		change func(t *testing.T, path string)
		want   string
	}{
		{"saved in place", true, func(t *testing.T, path string) { put(t, path, theirs) }, theirs},
		{"replaced", true, func(t *testing.T, path string) {
			put(t, path+"~", theirs)
			if err := os.Rename(path+"~", path); err != nil {
				t.Fatal(err)
			}
		}, theirs},
		{"created", false, func(t *testing.T, path string) { put(t, path, theirs) }, theirs},
		{"linked to another file", true, func(t *testing.T, path string) {
			put(t, path+".other", before)
			if err := errors.Join(os.Remove(path), os.Symlink(path+".other", path)); err != nil {
				t.Fatal(err)
			}
		}, before},
		{"deleted", true, func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if tt.exists {
				put(t, path, before)
			}
			f, err := editOpen(path)
			if err != nil {
				t.Fatal(err)
			}
			tt.change(t, path)
			if err := f.write(path, "[sidecar]\nwidth = 40\n"); !errors.Is(err, errChanged) {
				t.Errorf("the error is %v", err)
			}
			data, err := os.ReadFile(path)
			if string(data) != tt.want || err != nil && tt.want != "" {
				t.Errorf("the file is %q, %v", data, err)
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*.tmp")); len(left) != 0 {
				t.Errorf("files were left behind: %v", left)
			}
		})
	}
}
