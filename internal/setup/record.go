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

	Format int
	Files  map[string]fileRecord
	Links  map[string]link // replaced by real files, by path
	// The targets of the links that were replaced by real folders or by links of
	// ours, by path.
	Replaced map[string]string `json:",omitempty"`
	Folders  []string          // created by us
	// The items that a program installed, by ID.
	Programs []string `json:",omitempty"`
	// The source of Claude Code's raptorpack marketplace that ours replaced, as
	// `claude plugin marketplace add` takes it.
	Marketplace string `json:",omitempty"`
	// The plugin that the user had from there.
	MarketplacePlugin *claudeEarlierPlugin `json:",omitempty"`
	// While setup takes over that marketplace, or uninstall gives it back. Until one of
	// them finishes, MarketplacePlugin has what Claude Code's files may lack.
	ClaudeUnfinished bool `json:",omitempty"`
	// Meanwhile, from the first install on, which enables the plugin: that it is enabled
	// may not be the user's choice then.
	ClaudeInstalling bool `json:",omitempty"`
	// Claude Code's folder that has the plugin or our marketplace.
	ClaudeFolder string `json:",omitempty"`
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
	Link    []string    `json:",omitempty"` // targets of a link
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

// recordFormat is the Format since 2.5. A record of 2.0 has none.
const recordFormat = 1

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
	if r.Replaced == nil {
		r.Replaced = map[string]string{}
	}
	if r.Format == 0 {
		r.dropOld()
	}
	r.dropItems(func(id string, _ ours) bool { return id == "switch-from-3" }) // an item up to 2.6.0
	r.Format = recordFormat
	return r, nil
}

// dropOld drops what 2.0 recorded and 2.5 has no use for: the lines that it
// commented out, which stay so, and its plugin-* items, which are settings now.
func (r *record) dropOld() {
	r.dropItems(func(id string, was ours) bool { return len(was.Off) > 0 || strings.HasPrefix(id, "plugin-") })
}

func (r *record) dropItems(old func(id string, was ours) bool) {
	for path, rec := range r.Files {
		maps.DeleteFunc(rec.Items, old)
		if len(rec.Items) == 0 {
			delete(r.Files, path)
		}
	}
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
	if len(r.Files)+len(r.Links)+len(r.Replaced)+len(r.Folders)+len(r.Programs)+len(r.ClaudeFolder) == 0 {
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
	if s.folder {
		r.Replaced[f.Path] = f.Link
		return
	}
	if s.changed && !s.change.empty() {
		if f.Link != "" {
			r.Links[f.Path] = link{f.Link, checksum(f.Data)}
		}
		if f.managed && f.Exists && !slices.Contains(r.Files[f.Path].Items[id].Link, string(f.Data)) {
			r.Replaced[f.Path] = string(f.Data)
		}
		for dir := filepath.Dir(f.Path); ; dir = filepath.Dir(dir) {
			if _, err := os.Lstat(dir); f.behind == "" && !errors.Is(err, fs.ErrNotExist) {
				break
			}
			// A replaced one goes when its link is put back.
			if _, replaced := r.Replaced[dir]; !replaced && !slices.Contains(r.Folders, dir) {
				r.Folders = append(r.Folders, dir)
			}
			if dir == f.behind {
				break
			}
		}
		slices.Sort(r.Folders)
	}

	rec, recorded := r.Files[f.Path]
	if f.behind != "" {
		rec, recorded = fileRecord{}, false // the file it is about is gone
	}
	rec.Items = maps.Clone(rec.Items)
	if !recorded {
		rec.Created = !f.Exists || f.managed || s.change.replacesOurs(f)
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
			Link:       slices.Concat(was.Link, want.Link),
			Off:        slices.Concat(was.Off, newlyOff(f.Data, was.Off, want.Off)),
			Unfinished: checksum(unfinished),
		}
	}
	rec.Items[id] = was
	r.Files[f.Path] = rec
}

func (r *record) done(id string, s step) error {
	if s.folder {
		return nil
	}
	path := s.file.Path
	rec := r.Files[path]
	if !s.change.empty() {
		now := s.change.ours
		now.Off = newlyOff(s.file.Data, rec.Items[id].Off, now.Off)
		rec.Items[id] = now
		rec.Parents = s.parents
		r.Files[path] = rec
		return nil
	}
	delete(rec.Items, id)
	if len(rec.Items) > 0 {
		return nil
	}
	delete(r.Files, path)
	if r.dropsBackup(rec, s) {
		return fileRemove(path + backupSuffix)
	}
	return nil
}

// dropsBackup tells whether the backup of a file goes with our part of it: when
// it was put back, or when the folder has to be empty for a link to come back.
func (r *record) dropsBackup(rec fileRecord, s step) bool {
	data := rec.readBackup(s.file.Path)
	if data == nil || !s.change.empty() {
		return false
	}
	if s.after == nil {
		return r.inReplaced(s.file.Path)
	}
	return bytes.Equal(data, s.after)
}

// backupsLeft lists the backups beside those of the files that are no longer ours.
func (r *record) backupsLeft(files []string) (backups []string) {
	for _, path := range files {
		if _, ours := r.Files[path]; ours {
			continue
		}
		if info, err := os.Lstat(path + backupSuffix); err == nil && info.Mode().IsRegular() {
			backups = append(backups, path+backupSuffix)
		}
	}
	return backups
}

// tidy removes the folders that no file of ours needs any more, and saves. With
// links it also puts those links back. One that can't be put back yet stays
// recorded, and linksLeft says why.
func (r *record) tidy(links bool) (linksLeft, err error) {
	var used, unused []string
	for _, dir := range r.Folders {
		link, linked := errors.AsType[*LinkError](fileCheckLinks(r.home, dir))
		switch {
		case r.usesFolder(dir):
			used = append(used, dir)
		case linked && link.Path != dir:
			// What is behind the link isn't the folder that we made.
		default:
			unused = append(unused, dir)
		}
	}
	if err = fileRemoveDirs(unused); err == nil {
		for _, dir := range unused {
			// One with the user's files keeps a link from coming back, so it goes later.
			if info, err := os.Lstat(dir); err == nil && info.IsDir() && r.inReplaced(dir) {
				used = append(used, dir)
			}
		}
		slices.Sort(used)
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
	left, foldersErr := r.tidyReplaced(links)
	return errors.Join(linksLeft, left), errors.Join(err, foldersErr, r.save())
}

// tidyReplaced is tidy for the links in Replaced.
func (r *record) tidyReplaced(links bool) (linksLeft, err error) {
	for _, path := range slices.Sorted(maps.Keys(r.Replaced)) {
		if _, statErr := os.Lstat(path + folderSuffix); statErr == nil { // from a crash
			err = errors.Join(err, fileRemoveDirs([]string{path + folderSuffix}))
		}
		if _, managed := r.Files[path]; managed || r.usesFolder(path) {
			continue
		}
		if links {
			if left := r.putBackFolderLink(path); left != nil {
				linksLeft = errors.Join(linksLeft, left)
				continue
			}
		} else if target, _ := os.Readlink(path); target != r.Replaced[path] {
			continue
		}
		delete(r.Replaced, path)
		r.Folders = slices.DeleteFunc(r.Folders, func(dir string) bool { return inFolder(path, dir) })
	}
	return linksLeft, err
}

// putBackFolderLink undoes replaceFolderLink. Nothing but folders of ours may be
// in the folder.
func (r *record) putBackFolderLink(path string) error {
	_, linked, err := readFolderLink(r.home, path)
	if err != nil {
		return fmt.Errorf("the link %s can't be put back: %w", path, err)
	}
	if linked {
		return nil // never replaced, or the user's own since
	}
	if err := r.linkBlocked(path, func(string) bool { return false }); err != nil {
		return err
	}
	if err := removeFolder(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	crashPoint()
	if err := os.Symlink(r.Replaced[path], path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil // the folder that it was in is gone too
}

// blockedLinks returns why links that folders replaced can't come back after the
// removals, by path. An item that stays in such a folder is no reason: review
// tells about it.
func (r *record) blockedLinks(removals []Item) map[string]error {
	stays := map[string]bool{} // a file of the user's in the place of ours
	for _, it := range removals {
		p, _ := it.Plan() // review reports the error
		for _, s := range p {
			stays[s.file.Path] = s.after != nil
		}
	}
	blocked := map[string]error{}
	for path := range r.Replaced {
		if _, managed := r.Files[path]; managed {
			continue
		}
		err := r.linkBlocked(path, func(file string) bool {
			_, ours := r.Files[file]
			return ours && !stays[file]
		})
		if err != nil {
			blocked[path] = err
		}
	}
	return blocked
}

// linkAway tells whether the link of the extensions folder still has to come back.
func (r *record) linkAway() bool {
	path := extensionsPath(r.home)
	_, replaced := r.Replaced[path]
	_, err := os.Readlink(path)
	return replaced && err != nil
}

// linkBlocked returns why the replaced link at path can't come back once the
// files that goes is true for are removed, or nil.
func (r *record) linkBlocked(path string, goes func(path string) bool) error {
	if _, err := os.Readlink(path); err == nil {
		return nil
	}
	names, err := r.inTheWay(path, goes)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the link %s to %s can't be put back: %w", path, r.Replaced[path], err)
	}
	if len(names) == 0 {
		return nil
	}
	for i, name := range names {
		names[i] = strings.TrimPrefix(name, path+string(filepath.Separator))
	}
	return fmt.Errorf("%s was a link to %s and now is a folder with %s in it; move that away and uninstall again",
		path, r.Replaced[path], strings.Join(names, ", "))
}

// inTheWay lists what is in the folder but isn't ours, or stays.
func (r *record) inTheWay(folder string, goes func(path string) bool) (names []string, err error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		path := filepath.Join(folder, e.Name())
		file, backup := strings.CutSuffix(path, backupSuffix)
		switch {
		case isLeftover(e) || goes(path):
		case backup && goes(file) && e.Type().IsRegular() && r.Files[file].readBackup(file) != nil:
		case e.IsDir() && slices.Contains(r.Folders, path):
			inside, err := r.inTheWay(path, goes)
			if err != nil {
				return nil, err
			}
			names = append(names, inside...)
		default:
			names = append(names, path)
		}
	}
	return names, nil
}

func (r *record) inReplaced(path string) bool {
	for folder := range r.Replaced {
		if inFolder(folder, path) {
			return true
		}
	}
	return false
}

func inFolder(folder, path string) bool {
	return strings.HasPrefix(path, folder+string(filepath.Separator))
}

func (r *record) usesFolder(dir string) bool {
	for path := range r.Files {
		if inFolder(dir, path) {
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
		now, err := os.ReadFile(linkTarget(path, l.Target))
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
