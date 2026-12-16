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
	linkSuffix   = ".raptorpack-link" // of a link that is about to replace its file
	blockBegin   = "raptorpack:begin"
	blockEnd     = "raptorpack:end"
)

// ErrChanged means that the file is no longer what ReadFile returned.
var ErrChanged = errors.New("the file changed since it was read")

// LinkError means that the path, or a folder that leads to it, is a link.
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
	Link   string // the target when the file is a link, with the target's Data

	home string
	mode fs.FileMode
}

// ReadFile reads a file that may be missing. A linked folder on the way to it
// is refused.
func ReadFile(home, path string) (File, error) {
	if !filepath.IsAbs(home) || !filepath.IsAbs(path) {
		return File{}, fmt.Errorf("not a full path: %q in %q", path, home)
	}
	f := File{Path: filepath.Clean(path), home: filepath.Clean(home)}
	if err := fileCheckLinks(f.home, f.Path); err != nil {
		link, ok := errors.AsType[*LinkError](err)
		if !ok {
			return File{}, err
		}
		if link.Path != f.Path {
			return File{}, fmt.Errorf("%w, and nothing is changed behind a linked folder", err)
		}
		f.Link = link.Target
	}
	info, err := os.Stat(f.Path)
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
	if f.Link != "" {
		f.mode |= 0o200 // a target may be read-only, but its copy is changed again later
	}
	return f, nil
}

// Write replaces the file, or the link, by a file with data. When it fails, the
// file is as it was.
func (f File) Write(data []byte, backup bool) (err error) {
	if err := f.check(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o755); err != nil {
		return err
	}
	mode := f.mode
	if !f.Exists {
		mode = 0o644
		// The user's own file was here before ours, and may have been private.
		if info, err := os.Stat(f.Path + backupSuffix); err == nil {
			mode = info.Mode().Perm()
		}
	}
	temp, err := fileWriteTemp(f.Path, data, mode)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp) }()

	if backup {
		if err := f.backUp(); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, os.Remove(f.Path+backupSuffix))
			}
		}()
	}
	// Writing took time in which another program may have saved.
	if err := f.unchanged(); err != nil {
		return err
	}
	return fileRename(temp, f.Path)
}

func (f File) Remove() error {
	if err := f.check(); err != nil || !f.Exists {
		return err
	}
	return fileRemove(f.Path)
}

func (f File) check() error {
	if err := f.unchanged(); err != nil {
		return err
	}
	return f.writable()
}

func (f File) unchanged() error {
	now, err := ReadFile(f.home, f.Path)
	if err != nil {
		return err
	}
	if now.Exists != f.Exists || now.Link != f.Link || now.mode != f.mode || !bytes.Equal(now.Data, f.Data) {
		return fmt.Errorf("%s: %w", f.Path, ErrChanged)
	}
	return nil
}

// writable also asks for the file, since a rename would replace a
// read-only one without any error.
func (f File) writable() error {
	const write, search = 2, 1
	if f.Exists && f.Link == "" {
		if err := syscall.Access(f.Path, write); err != nil {
			return fmt.Errorf("%s can't be changed: %w", f.Path, err)
		}
	}
	for dir := filepath.Dir(f.Path); ; dir = filepath.Dir(dir) {
		err := syscall.Access(dir, write|search)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("nothing can be written in %s: %w", dir, err)
		}
		return nil
	}
}

func (f File) backUp() error {
	path := f.Path + backupSuffix
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s is in the way of a backup", path)
	}
	temp, err := fileWriteTemp(path, f.Data, f.mode)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp) }()
	return fileRename(temp, path)
}

// fileCheckLinks reports the first link on the way from home to path. Outside
// home that is the first one that isn't root's, as /tmp and /var are on macOS.
func fileCheckLinks(home, path string) error {
	// Home may be written in another way than path, such as through /var.
	homeInfo, err := os.Stat(home)
	if err != nil {
		return err
	}
	var first, firstOutside error
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		switch {
		case current == home || err == nil && os.SameFile(info, homeInfo):
			return first
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(current)
			if err != nil {
				return err
			}
			first = &LinkError{Path: current, Target: target}
			if owner, ok := info.Sys().(*syscall.Stat_t); !ok || owner.Uid != 0 || current == path {
				firstOutside = first
			}
		}
		if current == filepath.Dir(current) {
			return firstOutside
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

// crashPoint is called before each change on the disk. Tests stop there.
var crashPoint = func() {}

func fileRename(from, to string) error {
	crashPoint()
	return os.Rename(from, to)
}

func fileRemove(path string) error {
	crashPoint()
	return os.Remove(path)
}

func fileRemoveDirs(created []string) error {
	for i := len(created) - 1; i >= 0; i-- {
		crashPoint()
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
	eol := lineEnding(data)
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

// lineEnding returns the ending of the first line.
func lineEnding(data []byte) string {
	if i := bytes.IndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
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
			marker := blockBegin
			if !strings.Contains(text, marker) {
				marker = blockEnd
			}
			// Not the line itself, since it may hold a token.
			return -1, -1, fmt.Errorf("line %d: damaged %q marker", number, marker)
		}
		pos += len(line)
	}
	if start >= 0 && end < 0 {
		return -1, -1, fmt.Errorf("a %q marker without its %q", blockBegin, blockEnd)
	}
	return start, end, nil
}
