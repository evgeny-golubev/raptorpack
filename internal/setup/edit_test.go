package setup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestBlockAddAndRemove(t *testing.T) {
	const body = "require(\"raptorpack\").setup{\n  bin = \"/a b/raptorpack\",\n}"
	const block = "-- raptorpack:begin\n" + body + "\n-- raptorpack:end"
	crlf := strings.ReplaceAll(block, "\n", "\r\n")

	for name, test := range map[string]struct{ before, after string }{
		"empty":                   {"", block + "\n"},
		"newline at the end":      {"a\n", "a\n" + block + "\n"},
		"blank lines at the end":  {"a\n\n\n", "a\n\n\n" + block + "\n"},
		"no newline at the end":   {"a\nb", "a\nb\n" + block},
		"one line, no newline":    {"a", "a\n" + block},
		"only a newline":          {"\n", "\n" + block + "\n"},
		"CRLF":                    {"a\r\nb\r\n", "a\r\nb\r\n" + crlf + "\r\n"},
		"CRLF, no newline at end": {"a\r\nb", "a\r\nb\r\n" + crlf},
	} {
		t.Run(name, func(t *testing.T) {
			added, err := SetBlock([]byte(test.before), "--", body)
			if err != nil || string(added) != test.after {
				t.Fatalf("added %q, %v; want %q", added, err, test.after)
			}
			again, err := SetBlock(added, "--", body)
			if err != nil || string(again) != test.after {
				t.Errorf("second run %q, %v", again, err)
			}
			if got, found, err := Block(added, "--"); got != body || !found || err != nil {
				t.Errorf("block %q, %v, %v", got, found, err)
			}
			longer, err := SetBlock(added, "--", body+"\nmore()")
			if err != nil {
				t.Fatal(err)
			}
			for _, data := range [][]byte{added, longer} {
				removed, err := RemoveBlock(data, "--")
				if err != nil || string(removed) != test.before {
					t.Errorf("removed %q, %v; want %q", removed, err, test.before)
				}
			}
		})
	}
}

func TestBlockKeepsWhatIsAroundIt(t *testing.T) {
	data := []byte("one\n-- raptorpack:begin\nold\n-- raptorpack:end\n\n  two")
	replaced, err := SetBlock(data, "--", "new")
	if want := "one\n-- raptorpack:begin\nnew\n-- raptorpack:end\n\n  two"; err != nil || string(replaced) != want {
		t.Errorf("replaced %q, %v", replaced, err)
	}
	if string(data[4:23]) != "-- raptorpack:begin" {
		t.Errorf("the input changed: %q", data)
	}
	removed, err := RemoveBlock(data, "--")
	if err != nil || string(removed) != "one\n\n  two" {
		t.Errorf("removed %q, %v", removed, err)
	}
	// Text that the user added after a block at the end of an unfinished line.
	removed, err = RemoveBlock([]byte("one\n-- raptorpack:begin\nx\n-- raptorpack:end\ntwo"), "--")
	if err != nil || string(removed) != "one\ntwo" {
		t.Errorf("removed %q, %v", removed, err)
	}
}

func TestBlockMissing(t *testing.T) {
	if _, found, err := Block([]byte("a\n"), "--"); found || err != nil {
		t.Errorf("found %v, %v", found, err)
	}
	if got, err := RemoveBlock([]byte("a"), "--"); string(got) != "a" || err != nil {
		t.Errorf("removed %q, %v", got, err)
	}
}

// RaptorPack 3 commented out 2.0's block, with its markers.
func TestBlockBesideOneThatV3SwitchedOff(t *testing.T) {
	const theirs = "-- raptorpack 3: -- raptorpack:begin\r\n-- raptorpack 3: load()\r\n-- raptorpack 3: -- raptorpack:end\r\n"
	if body, found, err := Block([]byte(theirs), "--"); body != "" || found || err != nil {
		t.Errorf("block %q, %t, %v", body, found, err)
	}
	with, err := SetBlock([]byte(theirs), "--", "ours")
	if err != nil || string(with) != theirs+"-- raptorpack:begin\r\nours\r\n-- raptorpack:end\r\n" {
		t.Errorf("with ours: %q, %v", with, err)
	}
	if got, err := RemoveBlock(with, "--"); err != nil || string(got) != theirs {
		t.Errorf("without ours: %q, %v", got, err)
	}
}

func TestBlockDamaged(t *testing.T) {
	const begin, end = "-- raptorpack:begin\n", "-- raptorpack:end\n"
	for name, data := range map[string]string{
		"no end":           begin + "a\n",
		"no begin":         "a\n" + end,
		"end first":        end + begin,
		"two blocks":       begin + end + begin + end,
		"two begins":       begin + begin + end,
		"two ends":         begin + end + end,
		"indented":         "  " + begin + "  " + end,
		"another prefix":   "# raptorpack:begin\n# raptorpack:end\n",
		"text on the line": begin + "a() " + end,
		"beside v3's":      "-- raptorpack 3: " + begin + end,
		"almost v3's":      "-- raptorpack 3 " + begin,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Block([]byte(data), "--"); err == nil {
				t.Error("Block gave no error")
			}
			if got, err := SetBlock([]byte(data), "--", "x"); err == nil {
				t.Errorf("SetBlock gave %q", got)
			}
			if _, err := RemoveBlock([]byte(data), "--"); err == nil {
				t.Error("RemoveBlock gave no error")
			}
		})
	}
	for _, marker := range []string{blockBegin, blockEnd} {
		_, _, err := Block([]byte("a\nkey = 'secret' -- "+marker+"\n"), "--")
		if err == nil || !strings.Contains(err.Error(), "line 2: ") || !strings.Contains(err.Error(), marker) ||
			strings.Contains(err.Error(), "secret") {
			t.Errorf("%s beside a secret: %v", marker, err)
		}
	}
	if got, err := SetBlock(nil, "--", "x\n-- raptorpack:end"); err == nil {
		t.Errorf("a body with a marker gave %q", got)
	}
}

func TestWriteChangesAFile(t *testing.T) {
	home, path := editHome(t, ".agent/settings.json")
	editPut(t, path, "one", 0o600)

	if err := editRead(t, home, path).Write([]byte("two"), true); err != nil {
		t.Fatal(err)
	}
	editWant(t, path, "two", 0o600)
	editWant(t, path+backupSuffix, "one", 0o600)

	if err := editRead(t, home, path).Write([]byte("three"), false); err != nil {
		t.Fatal(err)
	}
	editWant(t, path, "three", 0o600)
	editWant(t, path+backupSuffix, "one", 0o600)
	editWantNames(t, path, "settings.json", "settings.json"+backupSuffix)
}

func TestWriteAndRemoveAMissingFile(t *testing.T) {
	home, path := editHome(t, "sub/rex/raptorpack.lua")
	if err := os.RemoveAll(filepath.Join(home, "sub")); err != nil {
		t.Fatal(err)
	}
	f := editRead(t, home, path)
	if f.Exists {
		t.Fatal("the file exists")
	}
	if err := f.Write([]byte("one"), false); err != nil {
		t.Fatal(err)
	}
	editWant(t, path, "one", 0o644)
	editWantNames(t, path, "raptorpack.lua")
	if err := editRead(t, home, path).Remove(); err != nil {
		t.Fatal(err)
	}
	editWantNames(t, path)
}

func TestRemoveDirsKeepsFoldersInUse(t *testing.T) {
	home, path := editHome(t, "sub/rex/raptorpack.lua")
	other := filepath.Join(home, "sub", "other")
	editPut(t, other, "theirs", 0o644)
	if err := fileRemoveDirs([]string{filepath.Dir(other), filepath.Dir(path)}); err != nil {
		t.Fatal(err)
	}
	editWantNames(t, other, "other")
}

func TestReadRefusesLinkedFolders(t *testing.T) {
	for name, test := range map[string]struct{ link, target, path string }{
		"folder":      {".config", "dotfiles", ".config/rex/init.lua"},
		"broken link": {".config", "nowhere", ".config/rex/init.lua"},
		"home itself": {"again", ".", "again/init.lua"},
	} {
		t.Run(name, func(t *testing.T) {
			home, real := editHome(t, "dotfiles/zshrc")
			editPut(t, real, "one", 0o644)
			link := filepath.Join(home, test.link)
			if err := os.Symlink(test.target, link); err != nil {
				t.Fatal(err)
			}
			_, err := ReadFile(home, filepath.Join(home, test.path))
			editWantLink(t, err, link, test.target)
		})
	}
}

func TestReadBehindAReplacedLink(t *testing.T) {
	home, real := editHome(t, "dotfiles/rex/init.lua")
	editPut(t, real, "one", 0o644)
	link := filepath.Join(home, "linked")
	if err := os.Symlink("dotfiles", link); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(link, "rex", "init.lua")
	f, err := ReadFile(home, path, link)
	if err != nil || f.Exists || f.Data != nil {
		t.Fatalf("%+v, %v", f, err)
	}
	if err := f.check(); err != nil {
		t.Error(err)
	}
	// Nothing is written while the link is there.
	editWantLink(t, f.Write([]byte("two"), false), link, "dotfiles")
	editWantLink(t, f.Remove(), link, "dotfiles")
	editWant(t, real, "one", 0o644)
	editWantNames(t, real, "init.lua")

	_, err = ReadFile(home, path, filepath.Join(home, "other"))
	editWantLink(t, err, link, "dotfiles")
	above := filepath.Join(home, "above")
	if err := os.Symlink(".", above); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(above, "linked")
	_, err = ReadFile(home, filepath.Join(inner, "rex", "init.lua"), inner)
	editWantLink(t, err, above, ".")
}

func TestLinkedFile(t *testing.T) {
	home, real := editHome(t, "dotfiles/zshrc")
	editPut(t, real, "one", 0o444)
	for name, target := range map[string]string{"file": "dotfiles/zshrc", "broken": "nowhere"} {
		path := filepath.Join(home, name)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		f := editRead(t, home, path)
		if f.Link != target || f.Exists != (name == "file") || f.Exists && string(f.Data) != "one" {
			t.Errorf("%s: %+v", name, f)
		}
		if err := f.Write([]byte("two"), false); err != nil {
			t.Fatal(err)
		}
		editWant(t, path, "two", 0o644)
	}
	editWant(t, real, "one", 0o444)
}

func TestLinksAboveHomeAreFine(t *testing.T) {
	real, path := editHome(t, ".agent/settings.json")
	editPut(t, path, "one", 0o644)
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, home); err != nil {
		t.Fatal(err)
	}
	editRead(t, home, filepath.Join(home, ".agent", "settings.json"))
	editRead(t, home, path)
}

// The temporary folders are behind /tmp and /var, which are links on macOS.
func TestLinksOutsideHome(t *testing.T) {
	home, _ := editHome(t, "x")
	for _, outside := range []string{t.TempDir(), filepath.Dir(home)} {
		real := filepath.Join(outside, "real", "sub", "hooks.json")
		editPut(t, real, "one", 0o644)
		editRead(t, home, real)

		folder := filepath.Join(outside, "folder")
		if err := os.Symlink("real", folder); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"sub/hooks.json", "missing/hooks.json", "hooks.json"} {
			_, err := ReadFile(home, filepath.Join(folder, name))
			editWantLink(t, err, folder, "real")
		}
	}
}

func TestReadRefusesAFolder(t *testing.T) {
	home, path := editHome(t, "sub/file")
	if _, err := ReadFile(home, filepath.Dir(path)); err == nil {
		t.Error("no error")
	}
}

func TestReadOnlyFile(t *testing.T) {
	home, path := editHome(t, ".agent/settings.json")
	editPut(t, path, "one", 0o444)
	f := editRead(t, home, path)
	if err := f.Write([]byte("two"), true); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Write: %v", err)
	}
	if err := f.Remove(); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Remove: %v", err)
	}
	editWant(t, path, "one", 0o444)
	editWantNames(t, path, "settings.json")

	missing := editRead(t, home, filepath.Join(filepath.Dir(path), "sub", "file"))
	if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o755) })
	if err := missing.check(); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("a file in a read-only folder: %v", err)
	}
}

func TestFileChangedMeanwhile(t *testing.T) {
	for name, test := range map[string]struct {
		before bool
		change func(path string) error
	}{
		"edited":   {true, func(path string) error { return os.WriteFile(path, []byte("theirs"), 0o644) }},
		"deleted":  {true, os.Remove},
		"new mode": {true, func(path string) error { return os.Chmod(path, 0o600) }},
		"appeared": {false, func(path string) error { return os.WriteFile(path, nil, 0o644) }},
	} {
		t.Run(name, func(t *testing.T) {
			home, path := editHome(t, ".agent/settings.json")
			if test.before {
				editPut(t, path, "one", 0o644)
			}
			f := editRead(t, home, path)
			if err := test.change(path); err != nil {
				t.Fatal(err)
			}
			if err := f.Write([]byte("two"), true); !errors.Is(err, ErrChanged) {
				t.Errorf("Write: %v", err)
			}
			if err := f.Remove(); !errors.Is(err, ErrChanged) {
				t.Errorf("Remove: %v", err)
			}
			if name == "deleted" {
				editWantNames(t, path)
				return
			}
			editWantNames(t, path, "settings.json")
			if data, _ := os.ReadFile(path); string(data) == "two" {
				t.Error("their file was overwritten")
			}
		})
	}
}

func TestLinkedMeanwhile(t *testing.T) {
	home, path := editHome(t, ".agent/settings.json")
	real := filepath.Join(home, "real")
	editPut(t, real, "one", 0o644)
	editPut(t, path, "one", 0o644)
	f := editRead(t, home, path)
	if err := errors.Join(os.Remove(path), os.Symlink(real, path)); err != nil {
		t.Fatal(err)
	}
	if err := f.Write([]byte("two"), true); !errors.Is(err, ErrChanged) {
		t.Errorf("Write: %v", err)
	}
	editWant(t, real, "one", 0o644)
}

func TestFailedWriteLeavesNothing(t *testing.T) {
	home, path := editHome(t, ".agent/settings.json")
	editPut(t, path, "one", 0o644)
	if err := os.Symlink("elsewhere", path+backupSuffix); err != nil {
		t.Fatal(err)
	}
	if err := editRead(t, home, path).Write([]byte("two"), true); err == nil {
		t.Fatal("no error")
	}
	editWant(t, path, "one", 0o644)
	editWantNames(t, path, "settings.json", "settings.json"+backupSuffix)
}

// editHome gives a path in a new home, whose folder exists.
func editHome(t *testing.T, name string) (home, path string) {
	t.Helper()
	testenv.Home(t)
	home = os.Getenv("HOME")
	path = filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	return home, path
}

func editPut(t *testing.T, path, data string, mode fs.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func editRead(t *testing.T, home, path string) File {
	t.Helper()
	f, err := ReadFile(home, path)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func editWant(t *testing.T, path, data string, mode fs.FileMode) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != data {
		t.Errorf("%s: %q, %v; want %q", path, got, err, data)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode() != mode {
		t.Errorf("%s: %v, %v; want %v", path, info, err, mode)
	}
}

// editWantNames checks everything in path's folder, so leftovers show.
func editWantNames(t *testing.T, path string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, want) {
		t.Errorf("folder holds %q, want %q", names, want)
	}
}

func editWantLink(t *testing.T, err error, path, target string) {
	t.Helper()
	var link *LinkError
	if !errors.As(err, &link) || link.Path != path || link.Target != target {
		t.Errorf("got %v, want the link %s to %s", err, path, target)
	}
}

// The Finder's file goes with its folder, but not from beside a user's file, nor
// from behind a link.
func TestRemoveDirsWithAFinderFile(t *testing.T) {
	home, _ := editHome(t, "x")
	put := func(names ...string) {
		for _, name := range names {
			editPut(t, filepath.Join(home, name), "x", 0o644)
		}
	}
	put("ours/.DS_Store", "used/.DS_Store", "used/theirs", "real/.DS_Store")
	if err := os.Symlink("real", filepath.Join(home, "linked")); err != nil {
		t.Fatal(err)
	}
	var folders []string
	for _, name := range []string{"ours", "used", "linked", "missing"} {
		folders = append(folders, filepath.Join(home, name))
	}
	if err := fileRemoveDirs(folders); err != nil {
		t.Fatal(err)
	}
	editWantNames(t, folders[0], "linked", "real", "used")
	editWantNames(t, filepath.Join(folders[1], "x"), ".DS_Store", "theirs")
	editWantNames(t, filepath.Join(home, "real", "x"), ".DS_Store")
}
