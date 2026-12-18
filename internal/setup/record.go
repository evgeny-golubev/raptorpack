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
	"syscall"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

// record is installed.json. All items share one, since they may share a file
// or a folder.
type record struct {
	home, path string

	Files   map[string]fileRecord
	Links   map[string]link // replaced by real files, by path
	Folders []string        // created by us
	// The items that a program installed, by ID.
	Programs []string `json:",omitempty"`
}

type fileRecord struct {
	Created bool   // missing before us, or another raptorpack's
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
	Off     []string    `json:",omitempty"` // lines that we commented out, see switch.go
	// Only while a change is being made: checksum of the file without it. If the
	// user edited our part, it is of the file with the change, so that after a
	// crash the edit isn't taken for ours.
	Unfinished string `json:",omitempty"`
}

type link struct {
	Target string
	Sum    string // checksum of what it led to
}

// takeLock keeps two runs from changing the same files. It is on the home folder,
// which runs with another RAPTORPACK_HOME share, and leaves no file behind.
func takeLock(p paths.Paths) (*os.File, error) {
	if err := fileCheckLinks(p.Home, p.State); err != nil {
		return nil, fmt.Errorf("nothing was changed, since the state folder can't be behind a link: %w", err)
	}
	dir, err := os.Open(p.Home)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		return dir, nil
	}
	_ = dir.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, errors.New("another setup, update or uninstall is running, so nothing was changed")
	}
	return nil, fmt.Errorf("lock %s: %w", p.Home, err)
}

func loadRecord(home, path string) (*record, error) {
	r := &record{home: home, path: path}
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
	if r.Links == nil {
		r.Links = map[string]link{}
	}
	return r, nil
}

// knownPath returns the path under which the item's file is recorded, when that
// is the same file by another name, such as /tmp/x and /private/tmp/x.
func (r *record) knownPath(id, path string) string {
	dir, err := os.Stat(filepath.Dir(path))
	if _, recorded := r.Files[path]; recorded || err != nil {
		return path
	}
	for known, rec := range r.Files {
		if _, ours := rec.Items[id]; !ours || filepath.Base(known) != filepath.Base(path) {
			continue
		}
		if knownDir, err := os.Stat(filepath.Dir(known)); err == nil && os.SameFile(dir, knownDir) {
			return known
		}
	}
	return path
}

func (r *record) save() error {
	if len(r.Files)+len(r.Links)+len(r.Folders)+len(r.Programs) == 0 {
		if err := fileRemove(r.path); !errors.Is(err, fs.ErrNotExist) {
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
	temp, err := files.WriteTemp(r.path, data, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp) }()
	return fileRename(temp, r.path)
}

// begin records what s is about to do, beside what is there now.
func (r *record) begin(id string, s step) {
	f := s.file
	if s.changed && !s.change.empty() {
		if f.Link != "" {
			r.Links[f.Path] = link{f.Link, checksum(f.Data)}
		}
		for dir := filepath.Dir(f.Path); ; dir = filepath.Dir(dir) {
			if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
				break
			}
			if !slices.Contains(r.Folders, dir) {
				r.Folders = append(r.Folders, dir)
			}
		}
		slices.Sort(r.Folders)
	}

	rec, recorded := r.Files[f.Path]
	rec.Items = maps.Clone(rec.Items)
	if !recorded {
		rec.Created = !f.Exists || s.change.replacesOurs(f)
		rec.Items = map[string]ours{}
	}
	if s.backup {
		rec.Backup = checksum(f.Data)
	}
	was := rec.Items[id]
	if s.change.empty() {
		was.Unfinished = checksum(s.after)
	} else {
		want := s.change.ours
		rec.Parents = jsonParentsMerge(rec.Parents, s.parents)
		unfinished := f.Data
		if s.edited {
			unfinished = s.after
		}
		was = ours{
			Sums:       slices.Concat(was.Sums, want.Sums),
			Prefix:     want.Prefix,
			Blocks:     slices.Concat(was.Blocks, want.Blocks),
			Entries:    jsonKnown(was.Entries, want.Entries),
			Off:        slices.Concat(was.Off, want.Off),
			Unfinished: checksum(unfinished),
		}
	}
	rec.Items[id] = was
	r.Files[f.Path] = rec
}

func (r *record) done(id string, s step) error {
	path := s.file.Path
	rec := r.Files[path]
	if !s.change.empty() {
		rec.Items[id] = s.change.ours
		rec.Parents = s.parents
		r.Files[path] = rec
		return nil
	}
	delete(rec.Items, id)
	if len(rec.Items) > 0 {
		return nil
	}
	delete(r.Files, path)
	if data := rec.readBackup(path); data != nil && s.after != nil && bytes.Equal(data, s.after) {
		return fileRemove(path + backupSuffix)
	}
	return nil
}

// tidy removes the folders that no file of ours needs any more, and saves. With
// links it also puts those links back. One that can't be put back yet stays
// recorded, and linksLeft says why.
func (r *record) tidy(links bool) (linksLeft, err error) {
	var used, unused []string
	for _, dir := range r.Folders {
		if r.usesFolder(dir) {
			used = append(used, dir)
		} else {
			unused = append(unused, dir)
		}
	}
	if err = fileRemoveDirs(unused); err == nil {
		r.Folders = used
	}

	for _, path := range slices.Sorted(maps.Keys(r.Links)) {
		if _, used := r.Files[path]; used {
			continue
		}
		if !links {
			// One that was never replaced, since the change failed.
			if target, _ := os.Readlink(path); target == r.Links[path].Target {
				delete(r.Links, path)
			}
			continue
		}
		if err := r.Links[path].putBack(r.home, path); err != nil {
			linksLeft = errors.Join(linksLeft, err)
		} else {
			delete(r.Links, path)
		}
	}
	return linksLeft, errors.Join(err, r.save())
}

func (r *record) usesFolder(dir string) bool {
	for path := range r.Files {
		if strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (r *record) lists(id string) bool {
	for _, rec := range r.Files {
		if _, ok := rec.Items[id]; ok {
			return true
		}
	}
	return false
}

// putBack replaces the file by the link that was there, unless that would lose
// something that is only in the file. The path is never missing meanwhile:
// setup would take that for a user without settings.
func (l link) putBack(home, path string) error {
	f, err := ReadFile(home, path)
	if err != nil {
		return fmt.Errorf("the link %s can't be put back: %w", path, err)
	}
	if f.Link != "" {
		return nil
	}
	if f.Exists {
		target := l.Target
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		now, err := os.ReadFile(target)
		if err != nil || checksum(f.Data) != l.Sum && !bytes.Equal(now, f.Data) {
			return fmt.Errorf("%s was a link to %s and now has other content; copy it there and uninstall again",
				path, l.Target)
		}
	}
	temp := path + linkSuffix
	if _, err := os.Readlink(temp); err == nil {
		_ = os.Remove(temp) // from a crash
	}
	if err := os.Symlink(l.Target, temp); errors.Is(err, fs.ErrNotExist) {
		return nil // its folder is gone too
	} else if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp) }()
	return fileRename(temp, path)
}

// readBackup returns the backup that we made, or nil when it's gone or changed.
func (rec fileRecord) readBackup(path string) []byte {
	if rec.Backup == "" {
		return nil
	}
	data, err := os.ReadFile(path + backupSuffix)
	if err != nil || checksum(data) != rec.Backup {
		return nil
	}
	return data
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
