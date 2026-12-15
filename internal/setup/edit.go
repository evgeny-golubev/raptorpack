// Package setup installs raptorpack into Rex and the agents, and removes it.
package setup

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	backupSuffix = ".raptorpack-backup"
	blockBegin   = "raptorpack:begin"
	blockEnd     = "raptorpack:end"
)

// ErrChanged means that the file is no longer what ReadFile returned.
var ErrChanged = errors.New("the file changed since it was read")

// LinkError means that the file, or a folder that leads to it, is a link.
type LinkError struct {
	Path   string
	Target string
}

func (e *LinkError) Error() string {
	return fmt.Sprintf("%s is a link to %s", e.Path, e.Target)
}

// File is a file as it was when it was read.
type File struct {
	Path   string
	Data   []byte
	Exists bool

	home string
	mode fs.FileMode
}

// ReadFile reads a file that may be missing. Links are refused at path and in
// the folders between home and path; outside home, only at path.
func ReadFile(home, path string) (File, error) {
	if !filepath.IsAbs(home) || !filepath.IsAbs(path) {
		return File{}, fmt.Errorf("not a full path: %q in %q", path, home)
	}
	f := File{Path: filepath.Clean(path), home: filepath.Clean(home)}
	if err := fileCheckLinks(f.home, f.Path); err != nil {
		return File{}, err
	}
	info, err := os.Lstat(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return File{}, err
	}
	if !info.Mode().IsRegular() {
		return File{}, fmt.Errorf("%s is not a regular file", f.Path)
	}
	if f.Data, err = os.ReadFile(f.Path); err != nil {
		return File{}, err
	}
	f.Exists = true
	f.mode = info.Mode().Perm()
	return f, nil
}

// Write replaces the file's content and keeps a backup of the first one. It
// returns the folders it created, outermost first, for Remove. When it fails,
// the file is as it was.
func (f File) Write(data []byte) (created []string, err error) {
	if err := f.fileUnchanged(); err != nil {
		return nil, err
	}
	if f.Exists && bytes.Equal(f.Data, data) {
		return nil, nil
	}
	if err := f.fileWritable(); err != nil {
		return nil, err
	}

	dir := filepath.Dir(f.Path)
	created, err = fileMakeDirs(dir)
	defer func() {
		if err != nil {
			err = errors.Join(err, fileRemoveDirs(created))
			created = nil
		}
	}()
	if err != nil {
		return created, err
	}

	mode := f.mode
	if !f.Exists {
		mode = 0o644
	}
	temp, err := fileWriteTemp(f.Path, data, mode)
	if err != nil {
		return created, err
	}
	defer func() { _ = os.Remove(temp) }()

	if err := f.fileUnchanged(); err != nil {
		return created, err
	}
	if f.Exists {
		if err := f.fileBackup(); err != nil {
			return created, err
		}
		// Writing the backup took time in which another program may have saved.
		if err := f.fileUnchanged(); err != nil {
			return created, err
		}
	}
	return created, os.Rename(temp, f.Path)
}

// Remove deletes the file, and those of the created folders that are empty.
func (f File) Remove(created []string) error {
	if err := f.fileUnchanged(); err != nil {
		return err
	}
	if f.Exists {
		if err := f.fileWritable(); err != nil {
			return err
		}
		if err := os.Remove(f.Path); err != nil {
			return err
		}
	}
	return fileRemoveDirs(created)
}

func (f File) fileUnchanged() error {
	now, err := ReadFile(f.home, f.Path)
	if err != nil {
		return err
	}
	if now.Exists != f.Exists || now.mode != f.mode || !bytes.Equal(now.Data, f.Data) {
		return fmt.Errorf("%s: %w", f.Path, ErrChanged)
	}
	return nil
}

// A rename would replace a read-only file without any error.
func (f File) fileWritable() error {
	if f.Exists && f.mode&0o200 == 0 {
		return fmt.Errorf("%s is read-only: %w", f.Path, fs.ErrPermission)
	}
	return nil
}

func (f File) fileBackup() error {
	path := f.Path + backupSuffix
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is in the way of the backup", path)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	temp, err := fileWriteTemp(path, f.Data, f.mode)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp) }()
	return os.Rename(temp, path)
}

// fileCheckLinks reports the link nearest to home.
func fileCheckLinks(home, path string) error {
	// Home may be written in another way than path, such as through /var.
	homeInfo, err := os.Stat(home)
	if err != nil {
		return err
	}
	var atPath, nearest *LinkError
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		switch {
		case current == home || err == nil && os.SameFile(info, homeInfo):
			if nearest != nil {
				return nearest
			}
			return nil
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(current)
			if err != nil {
				return err
			}
			nearest = &LinkError{Path: current, Target: target}
			if current == path {
				atPath = nearest
			}
		}
		if current == filepath.Dir(current) {
			if atPath != nil {
				return atPath
			}
			return nil
		}
	}
}

// fileWriteTemp writes a file beside path, to be renamed to it.
func fileWriteTemp(path string, data []byte, mode fs.FileMode) (name string, err error) {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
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

func fileMakeDirs(dir string) (created []string, err error) {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	created, err = fileMakeDirs(filepath.Dir(dir))
	if err != nil {
		return created, err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return created, err
	}
	return append(created, dir), nil
}

func fileRemoveDirs(created []string) error {
	for i := len(created) - 1; i >= 0; i-- {
		// Not os.Remove: it would also delete a file or link put there since.
		err := syscall.Rmdir(created[i])
		// ErrExist is also what a folder that isn't empty gives.
		if err != nil && !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrNotExist) &&
			!errors.Is(err, syscall.ENOTDIR) {
			return fmt.Errorf("remove %s: %w", created[i], err)
		}
	}
	return nil
}

// Block returns the text between our markers, with \n line endings. The
// markers are comments that start with prefix, such as "--". Damaged markers
// are an error.
func Block(data []byte, prefix string) (body string, found bool, err error) {
	start, end, err := blockFind(data, prefix)
	if err != nil || start < 0 {
		return "", false, err
	}
	text := strings.ReplaceAll(string(data[start:end]), "\r\n", "\n")
	text = strings.TrimPrefix(text, prefix+" "+blockBegin+"\n")
	text = strings.TrimSuffix(text, prefix+" "+blockEnd)
	return strings.TrimSuffix(text, "\n"), true, nil
}

// SetBlock replaces our block, or adds it at the end. body has \n line
// endings and none at its end; the block gets the line endings of the file.
func SetBlock(data []byte, prefix, body string) ([]byte, error) {
	start, end, err := blockFind(data, prefix)
	if err != nil {
		return nil, err
	}
	eol := "\n"
	if i := bytes.IndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		eol = "\r\n"
	}
	block := prefix + " " + blockBegin + "\n" + body + "\n" + prefix + " " + blockEnd
	block = strings.ReplaceAll(block, "\n", eol)

	var out []byte
	switch {
	case start >= 0:
		out = append(append(append(out, data[:start]...), block...), data[end:]...)
	case len(data) == 0 || data[len(data)-1] == '\n':
		out = append(append(out, data...), block+eol...)
	default:
		// No line ending after the block tells RemoveBlock that the one before
		// it is ours too.
		out = append(append(out, data...), eol+block...)
	}

	if got, found, err := Block(out, prefix); err != nil || !found || got != body {
		return nil, errors.New("the text can't be put in a marked block")
	}
	return out, nil
}

// RemoveBlock undoes SetBlock. Without a block it returns data.
func RemoveBlock(data []byte, prefix string) ([]byte, error) {
	start, end, err := blockFind(data, prefix)
	if err != nil || start < 0 {
		return data, err
	}
	before, after := data[:start], data[end:]
	if len(after) > 0 {
		after = after[bytes.IndexByte(after, '\n')+1:]
	} else {
		before = bytes.TrimSuffix(before, []byte("\n"))
		before = bytes.TrimSuffix(before, []byte("\r"))
	}
	return append(append([]byte{}, before...), after...), nil
}

// blockFind returns where the begin marker starts and the end marker ends, or
// -1 for both. A line that only resembles a marker is an error, since a block
// added beside a damaged one would run twice.
func blockFind(data []byte, prefix string) (start, end int, err error) {
	start, end = -1, -1
	pos := 0
	number := 0
	for line := range strings.Lines(string(data)) {
		number++
		text := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		switch {
		case text == prefix+" "+blockBegin && start < 0:
			start = pos
		case text == prefix+" "+blockEnd && start >= 0 && end < 0:
			end = pos + len(text)
		case strings.Contains(text, blockBegin) || strings.Contains(text, blockEnd):
			return -1, -1, fmt.Errorf("line %d: damaged raptorpack marker %q", number, text)
		}
		pos += len(line)
	}
	if start >= 0 && end < 0 {
		return -1, -1, fmt.Errorf("a %q marker without its %q", blockBegin, blockEnd)
	}
	return start, end, nil
}
