// Package files replaces files whole, so that a reader never sees half of one, and
// follows links.
package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// WriteTemp writes a file beside path, for the caller to rename to it.
func WriteTemp(path string, data []byte, mode fs.FileMode) (name string, err error) {
	temp, err := createTemp(path)
	if err != nil {
		return "", err
	}
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Chmod(mode)
	}
	if err == nil && !testing.Testing() { // a full disk flush makes the tests twice as slow
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err != nil {
		_ = os.Remove(temp.Name())
		return "", err
	}
	return temp.Name(), nil
}

// Replace puts data at path, in a file that only the user can read. Unlike
// WriteTemp it doesn't sync, as an agent waits while its status line is saved.
func Replace(path string, data []byte) error {
	temp, err := createTemp(path)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, err = temp.Write(data)
	if err = errors.Join(err, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// createTemp gives names that uninstall --purge and the cleanup of old copies know.
func createTemp(path string) (*os.File, error) {
	return os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
}

// Briefly names only the file of a full path, for an error that a narrow pane
// shows.
func Briefly(path string, err error) error {
	if failed, ok := errors.AsType[*fs.PathError](err); ok {
		err = failed.Err
	}
	return fmt.Errorf("%s: %w", filepath.Base(path), err)
}

// Lock locks the file at path, which it makes when it's missing, and waits up to
// limit while another process holds it.
func Lock(path string, limit time.Duration) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	return lock(f, limit)
}

// LockFolder locks a folder that exists, so that it needs no lock file.
func LockFolder(folder string, limit time.Duration) (unlock func(), err error) {
	f, err := os.Open(folder)
	if err != nil {
		return nil, err
	}
	return lock(f, limit)
}

func lock(f *os.File, limit time.Duration) (unlock func(), err error) {
	for end := time.Now().Add(limit); ; time.Sleep(5 * time.Millisecond) {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || time.Now().After(end) {
			_ = f.Close()
			return nil, err
		}
	}
}

// FollowLinks also takes a path that doesn't exist, such as a deleted file's, and
// follows the links up to its nearest folder that does.
func FollowLinks(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return real, err
	}
	if _, found := os.Lstat(path); found == nil {
		return "", err // a link to nothing, which can be anywhere
	}
	parent, err := FollowLinks(filepath.Dir(path))
	return filepath.Join(parent, filepath.Base(path)), err
}
