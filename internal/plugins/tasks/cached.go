package tasks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
)

const (
	viewFile     = "view.json"     // the last view printed, for `list --cached`
	refreshLock  = "refresh.lock"  // held by a refresh while it runs
	refreshDirty = "refresh.dirty" // a refresh was due while one ran

	// CacheAge is when a saved view, or the last refresh, is old enough for
	// `list --cached` to start another.
	CacheAge = 50 * time.Second
)

func stateFolder(reminders bool, dataDir func(name string) string) string {
	if reminders {
		return dataDir("reminders")
	}
	return dataDir("tasks")
}

// saveView keeps the view for `list --cached`.
func saveView(folder string, data []byte) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	return files.Replace(filepath.Join(folder, viewFile), data)
}

// Cached is `list --cached`: it prints the view that the last list, add, done
// or login saved, or a loading view, and never waits on the provider. When
// that view is CacheAge old, or with force, it calls Refresh. It doesn't, without
// force, when the last refresh started less than CacheAge ago, as one that
// fails saves nothing. A dirty mark calls it whatever the age. Only a forced
// one marks a running refresh dirty: a list that takes over CacheAge would
// otherwise be marked every poll and list again for ever.
func Cached(reminders, force bool, out io.Writer, dataDir func(name string) string, refresh func(lock *os.File) error) error {
	folder := stateFolder(reminders, dataDir)
	path := filepath.Join(folder, viewFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = json.Marshal(loadingView(reminders))
	}
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "%s\n", bytes.TrimRight(data, "\n")); err != nil {
		return err
	}
	_, dirty := os.Stat(filepath.Join(folder, refreshDirty))
	if !force && dirty != nil && (!older(path) || !older(filepath.Join(folder, refreshLock))) {
		return nil
	}
	return startRefresh(reminders, force, dataDir, refresh)
}

// Refresh calls refresh with the refresh lock held, for a refresh that keeps
// it till it ends. While a refresh runs, it marks the view dirty instead, for
// that refresh to run again: it may have read the tasks before a change.
func Refresh(reminders bool, dataDir func(name string) string, refresh func(lock *os.File) error) error {
	return startRefresh(reminders, true, dataDir, refresh)
}

func startRefresh(reminders, mark bool, dataDir func(name string) string, refresh func(lock *os.File) error) error {
	folder := stateFolder(reminders, dataDir)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	lockPath := filepath.Join(folder, refreshLock)
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		if !mark {
			return nil
		}
		return os.WriteFile(filepath.Join(folder, refreshDirty), nil, 0o600)
	} else if err != nil {
		return err
	}
	now := time.Now()
	if err := os.Chtimes(lockPath, now, now); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(folder, refreshDirty)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return refresh(lock)
}

// loadingView is shown while no view of today is saved.
func loadingView(reminders bool) View {
	v := buildView(reminders, nil, savedState{}, day(time.Now()), nil)
	v.Loading = true
	return v
}

// viewChanged is true when the saved view is no longer the one before gave:
// a refresh that ends after an add, done or login saved theirs keeps its
// older view to itself. files.Replace gives each save a new file.
func viewChanged(folder string, before os.FileInfo) bool {
	after, _ := os.Stat(filepath.Join(folder, viewFile))
	if before == nil || after == nil {
		return (before == nil) != (after == nil)
	}
	return !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime())
}

// older is true when the file is CacheAge old or more, or missing.
func older(path string) bool {
	info, err := os.Stat(path)
	return err != nil || time.Since(info.ModTime()) >= CacheAge
}
