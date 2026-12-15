package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// record is installed.json. All items share one, since they may share a file,
// a folder or a link.
type record struct {
	path string

	Files   map[string]fileRecord
	Links   []Link   // replaced by real files and folders
	Folders []string // created by us
}

type fileRecord struct {
	Created bool   // missing before us
	Backup  string `json:",omitempty"` // checksum of the backup that we made
	Parents []jsonParent
	Items   map[string]ours
}

// ours is what one item put in one file. While a change is being made it holds
// the old and the new, so either is recognised after a crash.
type ours struct {
	Sums    []string    `json:",omitempty"` // of the whole file
	Prefix  string      `json:",omitempty"`
	Blocks  []string    `json:",omitempty"`
	Entries []jsonEntry `json:",omitempty"`
}

func loadRecord(path string) (*record, error) {
	r := &record{path: path}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, r)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if r.Files == nil {
		r.Files = map[string]fileRecord{}
	}
	return r, nil
}

func (r *record) save() error {
	if len(r.Files)+len(r.Links)+len(r.Folders) == 0 {
		if err := os.Remove(r.path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	temp, err := fileWriteTemp(r.path, data, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp) }()
	return os.Rename(temp, r.path)
}

// expect records the links and folders that a change of path will replace and
// create.
func (r *record) expect(path string, links []Link) {
	for _, l := range links {
		r.Links = slices.DeleteFunc(r.Links, func(old Link) bool { return old.Path == l.Path })
		r.Links = append(r.Links, l)
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			return
		}
		if !slices.Contains(r.Folders, dir) {
			r.Folders = append(r.Folders, dir)
			slices.Sort(r.Folders)
		}
	}
}

// tidy removes the folders and puts back the links that no file of ours needs
// any more, and saves. A link that can't be put back yet stays recorded, and
// linksLeft says why.
func (r *record) tidy() (linksLeft, err error) {
	var kept []Link
	unused := func(path string) bool {
		inside := func(file string) bool {
			return file == path || strings.HasPrefix(file, path+string(filepath.Separator))
		}
		return !slices.ContainsFunc(slices.Collect(maps.Keys(r.Files)), inside) &&
			!slices.ContainsFunc(kept, func(l Link) bool { return inside(l.Path) })
	}

	if err = fileRemoveDirs(slices.DeleteFunc(slices.Clone(r.Folders), func(dir string) bool {
		return !unused(dir)
	})); err == nil {
		r.Folders = slices.DeleteFunc(r.Folders, unused)
	}

	links := slices.SortedFunc(slices.Values(r.Links), func(a, b Link) int {
		return strings.Compare(b.Path, a.Path) // what is inside a folder before the folder
	})
	for _, l := range links {
		if unused(l.Path) {
			err := l.putBack()
			if err == nil {
				continue
			}
			linksLeft = errors.Join(linksLeft, err)
		}
		kept = append(kept, l)
	}
	r.Links = kept
	return linksLeft, errors.Join(err, r.save())
}

// Link is a link that Apply replaces: one to a file by a file, and one to a
// folder by a real folder with a link to each thing in the old one.
type Link struct {
	Path   string
	Target string
	Folder string `json:",omitempty"` // the real folder it leads to
	Sum    string `json:",omitempty"` // checksum of the file it leads to
}

// findLinks returns the links to replace before path can be written, outermost
// first. Below a linked folder that is everything on the way.
func findLinks(home, path string) ([]Link, error) {
	steps := []string{path}
	if rel, err := filepath.Rel(home, path); err == nil && filepath.IsLocal(rel) {
		steps = nil
		current := home
		for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
			current = filepath.Join(current, name)
			steps = append(steps, current)
		}
	}
	var links []Link
	folder := ""
	for _, current := range steps {
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			return links, nil
		}
		if err != nil {
			return nil, err
		}
		l := Link{Path: current}
		switch {
		case folder != "":
			l.Target = filepath.Join(folder, filepath.Base(current))
		case info.Mode()&fs.ModeSymlink == 0:
			continue
		default:
			if l.Target, err = os.Readlink(current); err != nil {
				return nil, err
			}
		}
		if current == path {
			data, err := os.ReadFile(current)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			l.Sum = checksum(data)
		} else {
			if l.Folder, err = filepath.EvalSymlinks(current); err != nil {
				return nil, fmt.Errorf("%s is a broken link: %w", current, err)
			}
			folder = l.Folder
		}
		links = append(links, l)
	}
	return links, nil
}

// expand replaces a link to a folder.
func (l Link) expand() (err error) {
	info, err := os.Stat(l.Folder)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(l.Folder)
	if err != nil {
		return err
	}
	temp, err := os.MkdirTemp(filepath.Dir(l.Path), "."+filepath.Base(l.Path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(temp))
		}
	}()
	for _, e := range entries {
		if err := os.Symlink(filepath.Join(l.Folder, e.Name()), filepath.Join(temp, e.Name())); err != nil {
			return err
		}
	}
	if err := os.Chmod(temp, info.Mode().Perm()|0o700); err != nil {
		return err
	}
	// A folder can't be renamed over a link.
	if err := os.Remove(l.Path); err != nil {
		return err
	}
	if err := os.Rename(temp, l.Path); err != nil {
		return errors.Join(err, os.Symlink(l.Target, l.Path))
	}
	return nil
}

// putBack undoes the replacement, unless that would lose something that is
// only in the real file or folder.
func (l Link) putBack() error {
	info, err := os.Lstat(l.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = os.Symlink(l.Target, l.Path)
		if errors.Is(err, fs.ErrNotExist) { // its folder is gone too
			return nil
		}
		return err
	case err != nil:
		return err
	case info.Mode()&fs.ModeSymlink != 0:
		return nil
	case l.Folder != "":
		return l.putBackFolder()
	}

	data, err := os.ReadFile(l.Path)
	if err != nil {
		return err
	}
	if checksum(data) != l.Sum {
		target := l.Target
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(l.Path), target)
		}
		if now, err := os.ReadFile(target); err != nil || !bytes.Equal(now, data) {
			return fmt.Errorf("%s was a link to %s and now has other content; copy it there and try again",
				l.Path, l.Target)
		}
	}
	temp, err := os.MkdirTemp(filepath.Dir(l.Path), "."+filepath.Base(l.Path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	link := filepath.Join(temp, "link")
	if err := os.Symlink(l.Target, link); err != nil {
		return err
	}
	return os.Rename(link, l.Path)
}

func (l Link) putBackFolder() error {
	entries, err := os.ReadDir(l.Path)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(l.Path, e.Name())
		if target, err := os.Readlink(path); err != nil || target != filepath.Join(l.Folder, e.Name()) {
			return fmt.Errorf("%s was a link to %s, which doesn't have %s; move it there and try again",
				l.Path, l.Target, path)
		}
	}
	temp, err := os.MkdirTemp(filepath.Dir(l.Path), "."+filepath.Base(l.Path)+".*.tmp")
	if err != nil {
		return err
	}
	old := filepath.Join(temp, "old")
	if err := os.Rename(l.Path, old); err != nil {
		return errors.Join(err, os.Remove(temp))
	}
	if err := os.Symlink(l.Target, l.Path); err != nil {
		return errors.Join(err, os.Rename(old, l.Path), os.Remove(temp))
	}
	// Not RemoveAll: another program may have put a file there since the check.
	for _, e := range entries {
		if err := os.Remove(filepath.Join(old, e.Name())); err != nil {
			return err
		}
	}
	return errors.Join(os.Remove(old), os.Remove(temp))
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
