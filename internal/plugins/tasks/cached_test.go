package tasks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// cachedTrial runs Cached on one state folder, and counts the refreshes it
// asks for.
type cachedTrial struct {
	t         *testing.T
	dataDir   func(string) string
	refreshes int
}

func newCachedTrial(t *testing.T) *cachedTrial {
	data := t.TempDir()
	return &cachedTrial{t: t, dataDir: func(name string) string { return filepath.Join(data, name) }}
}

func (c *cachedTrial) run(reminders, force bool) View {
	c.t.Helper()
	var out strings.Builder
	err := Cached(reminders, force, &out, c.dataDir, func(lock *os.File) error {
		other, err := os.Open(lock.Name())
		if err != nil {
			return err
		}
		defer func() { _ = other.Close() }()
		if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			c.t.Error("the refresh lock isn't held")
		}
		c.refreshes++
		return nil
	})
	if err != nil {
		c.t.Fatal(err)
	}
	var v View
	if err := json.Unmarshal([]byte(out.String()), &v); err != nil {
		c.t.Fatalf("stdout %q: %v", out.String(), err)
	}
	return v
}

// age makes a file in the folder older by d.
func (c *cachedTrial) age(name string, reminders bool, d time.Duration) {
	c.t.Helper()
	at := time.Now().Add(-d)
	if err := os.Chtimes(filepath.Join(stateFolder(reminders, c.dataDir), name), at, at); err != nil {
		c.t.Fatal(err)
	}
}

func TestCachedLoadsThenShowsTheSavedView(t *testing.T) {
	useFake(t, cliFake())
	c := newCachedTrial(t)
	v := c.run(false, false)
	if !v.Loading || v.Problem != "" || v.Provider != "google" || len(v.TodayItems) != 0 || c.refreshes != 1 {
		t.Fatalf("first: %+v, %d refreshes", v, c.refreshes)
	}
	if v := c.run(false, false); !v.Loading || c.refreshes != 1 {
		t.Errorf("a refresh started just now: %+v, %d refreshes", v, c.refreshes)
	}

	var out, errOut strings.Builder
	if code := Run([]string{"list"}, &out, &errOut, c.dataDir); code != 0 {
		t.Fatalf("list: exit %d, %s", code, errOut.String())
	}
	path := filepath.Join(c.dataDir("tasks"), viewFile)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("view file: %v, %v", info, err)
	}
	c.age(refreshLock, false, time.Hour)
	v = c.run(false, false)
	if v.Loading || strings.Join(ids(v.TodayItems), ",") != "t1,t2" || c.refreshes != 1 {
		t.Errorf("a fresh view: %+v, %d refreshes", v, c.refreshes)
	}

	c.age(viewFile, false, CacheAge)
	c.run(false, false)
	if c.refreshes != 2 {
		t.Errorf("an old view: %d refreshes", c.refreshes)
	}
	c.age(viewFile, false, CacheAge)
	c.run(false, false)
	if c.refreshes != 2 {
		t.Errorf("an old view, a refresh just now: %d refreshes", c.refreshes)
	}
	c.run(false, true)
	if c.refreshes != 3 {
		t.Errorf("forced: %d refreshes", c.refreshes)
	}
}

func TestCachedWhileARefreshRuns(t *testing.T) {
	c := newCachedTrial(t)
	folder := c.dataDir("reminders")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(folder, refreshLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if v := c.run(true, true); v.Provider != "reminders" || !v.Loading || c.refreshes != 0 {
		t.Errorf("held: %+v, %d refreshes", v, c.refreshes)
	}
	if _, err := os.Stat(filepath.Join(folder, refreshDirty)); err != nil {
		t.Errorf("held: no dirty mark: %v", err)
	}
	_ = lock.Close()
	if c.run(true, false); c.refreshes != 1 {
		t.Errorf("let go, dirty: %d refreshes", c.refreshes)
	}
	if _, err := os.Stat(filepath.Join(folder, refreshDirty)); err == nil {
		t.Error("let go: the dirty mark stays")
	}
	if c.run(true, false); c.refreshes != 1 {
		t.Errorf("let go, clean: %d refreshes", c.refreshes)
	}
}

func TestRunSavesTheViews(t *testing.T) {
	useFake(t, cliFake())
	c := newCachedTrial(t)
	var out, errOut strings.Builder
	for _, args := range [][]string{{"list"}, {"--reminders", "list"}} {
		if code := Run(args, &out, &errOut, c.dataDir); code != 0 {
			t.Fatalf("%v: exit %d, %s", args, code, errOut.String())
		}
	}
	out.Reset()
	if code := Run([]string{"add", "Buy milk"}, &out, &errOut, c.dataDir); code != 0 {
		t.Fatalf("add: exit %d, %s", code, errOut.String())
	}
	saved, err := os.ReadFile(filepath.Join(c.dataDir("tasks"), viewFile))
	if err != nil || string(saved)+"\n" != out.String() {
		t.Errorf("saved %q, printed %q (%v)", saved, out.String(), err)
	}

	out.Reset()
	if code := Run([]string{"--reminders", "done", "--list", "L", "t1"}, &out, &errOut, c.dataDir); code != 0 {
		t.Fatalf("done: exit %d, %s", code, errOut.String())
	}
	if v := c.run(true, false); v.Provider != "reminders" || v.Loading {
		t.Errorf("after done: %+v", v)
	}
}
