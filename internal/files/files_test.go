package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"testing"
	"time"
)

func TestReplace(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "a.json")
	for _, text := range []string{"one", "two"} {
		if err := Replace(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != text {
			t.Errorf("got %q, %v, want %q", got, err, text)
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}

	// A folder in the way makes the rename fail.
	if err := os.MkdirAll(filepath.Join(folder, "b.json", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Replace(filepath.Join(folder, "b.json"), nil); err == nil {
		t.Error("a folder was replaced")
	}
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 2 {
		t.Errorf("left behind: %v, %v", entries, err)
	}
	if err := Replace(filepath.Join(folder, "gone", "a.json"), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("without a folder: %v", err)
	}
}

func TestWriteTemp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	temp, err := WriteTemp(path, []byte("one"), 0o640)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(temp) != filepath.Dir(path) || !regexp.MustCompile(`^\.a\.json\.[0-9]+\.tmp$`).MatchString(filepath.Base(temp)) {
		t.Errorf("name %s", temp)
	}
	if info, err := os.Stat(temp); err != nil || info.Mode().Perm() != 0o640 || info.Size() != 3 {
		t.Errorf("%v, %v", info, err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file itself: %v", err)
	}
}

func TestFollowLinks(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link, nothing := filepath.Join(t.TempDir(), "link"), filepath.Join(folder, "nothing")
	if err := errors.Join(os.Symlink(folder, link), os.Symlink("nowhere", nothing)); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{link: folder, filepath.Join(link, "gone", "a"): filepath.Join(folder, "gone", "a")} {
		if got, err := FollowLinks(path); err != nil || got != want {
			t.Errorf("%s: got %s, %v, want %s", path, got, err, want)
		}
	}
	if got, err := FollowLinks(filepath.Join(link, "nothing", "a")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("behind a link to nothing: %s, %v", got, err)
	}
}

func TestBriefly(t *testing.T) {
	path := "/Users/me/secret/1.jsonl"
	for want, err := range map[string]error{
		"1.jsonl: permission denied": &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission},
		"1.jsonl: unknown format":    errors.New("unknown format"),
	} {
		if got := Briefly(path, err).Error(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestLock(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "lock")
	for _, try := range []struct {
		what string
		lock func() (func(), error)
	}{
		{"a file", func() (func(), error) { return Lock(path, 50*time.Millisecond) }},
		{"a folder", func() (func(), error) { return LockFolder(folder, 50*time.Millisecond) }},
	} {
		unlock, err := try.lock()
		if err != nil {
			t.Fatalf("%s: %v", try.what, err)
		}
		start := time.Now()
		if _, err := try.lock(); !errors.Is(err, syscall.EWOULDBLOCK) {
			t.Errorf("%s: locked twice, or %v", try.what, err)
		}
		if waited := time.Since(start); waited < 50*time.Millisecond {
			t.Errorf("%s: waited only %v", try.what, waited)
		}
		unlock()
		unlock, err = try.lock()
		if err != nil {
			t.Fatalf("%s after the unlock: %v", try.what, err)
		}
		unlock()
	}
	if _, err := LockFolder(filepath.Join(folder, "missing"), 0); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("locked a missing folder, or %v", err)
	}
}
