// Package files replaces files whole, so that a reader never sees half of one.
package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	if err == nil {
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
