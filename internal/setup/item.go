package setup

import (
	"bytes"
	"cmp"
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

type State string

const (
	Absent      State = "absent"
	Current     State = "current"
	Outdated    State = "outdated"    // ours, but not what this binary would write
	Edited      State = "edited"      // not what installed.json lists: ask before Apply
	Unavailable State = "unavailable" // can't be installed or changed here
)

// Item is one thing that setup can install: one or more changes to files, or
// what a program installs.
type Item struct {
	ID    string
	Title string
	Note  string // what the user has to do after installing it
	// Needs has the IDs of the items that this one can't be installed without.
	// Uninstall takes the items out in reverse, and one stays while an item that
	// goes before it stays and either needs the other.
	Needs []string

	// Without changes, the plan takes out everything that is recorded.
	changes []change
	// folder is where the changes are or below. When it is a link, a real folder
	// takes its place first, and nothing behind the link is read or changed.
	folder string
	// unchecked is what setup couldn't find out about the item. It is shown with
	// the plan.
	unchecked string
	// unavailable returns why the item can't be installed, or "". With changes
	// it is only asked when nothing is installed, and may run programs.
	unavailable func() string
	variable    string // moves the agent's folder
	program     string // the agent's
	dev         bool   // it links to a checkout, see SetupOptions.Dev
	byHand      bool   // 1.x users made the same file themselves, and it stays theirs

	// An item that a program installs has no changes, and is off until the user
	// chooses it.
	claude *claudePlugin

	home   string
	record *record
	// adopted has what RaptorPack 3 installed of the item, by path. It counts as
	// recorded, and is only in installed.json once the item is applied.
	adopted map[string]v3Part
}

// change is what an item wants in one file, or as one link. The functions below
// make the four kinds.
type change struct {
	path  string
	rel   string // the path in the agent's folder, see agentItem
	whole []byte
	ours  ours

	// What a managed link may take the place of: a link that isn't ours, which
	// uninstall puts back, and a folder with only the item's own files.
	overLink, overFiles bool

	// loader is for the block that loads the item's other changes. It is out of
	// its file while those are made, so that Rex never loads a half-written set.
	loader bool
}

func wholeFile(path string, data []byte) change {
	return change{path: filepath.Clean(path), whole: data, ours: ours{Sums: []string{checksum(data)}}}
}

// markedBlock takes the same prefix and body as SetBlock.
func markedBlock(path, prefix, body string) change {
	return change{path: filepath.Clean(path), ours: ours{Prefix: prefix, Blocks: []string{body}}}
}

func jsonEntries(path string, entries ...jsonEntry) change {
	return change{path: filepath.Clean(path), ours: ours{Entries: entries}}
}

// managedLink is a link to target. What it leads to is never read or changed.
func managedLink(path, target string) change {
	return change{path: filepath.Clean(path), ours: ours{Link: []string{target}}}
}

// Plan is what Apply will do, in this order. Nothing else is changed.
type Plan []step

type step struct {
	change   change // empty when the item is taken out
	file     File
	folder   bool   // file is a link that a folder replaces, and the rest is empty
	after    []byte // nil for no file
	parents  []jsonParent
	diff     []string // what of ours comes and goes in a shared file
	changed  bool
	backup   bool
	restored bool // after is the backup
	edited   bool // the user changed our part of the file

	without  []byte // the file while a loader's block is out of it, or nil
	unloaded bool   // the block is out now
}

// State returns the item's state, and the reason unless it's absent or current.
func (it Item) State() (State, string) {
	if it.claude != nil {
		return it.claudeState()
	}
	return it.filesState()
}

func (it Item) filesState() (State, string) {
	if len(it.changes) == 0 && it.unavailable != nil {
		return Unavailable, it.unavailable()
	}
	if err := it.checkPlaces(); err != nil {
		return Unavailable, err.Error()
	}
	var current, missing int
	outdated, absent := "", ""
	for _, c := range it.targets() {
		f, err := it.readChange(c)
		if err != nil {
			return Unavailable, err.Error()
		}
		s, reason, err := it.judge(f, c.ours)
		if err != nil {
			return Unavailable, err.Error()
		}
		switch s {
		case Edited:
			return Edited, c.path + " " + reason
		case Outdated:
			outdated = c.path + " " + reason
			if it.fromMovedFolder(c) {
				outdated = fmt.Sprintf("it is installed in %s, but this shell points to %s", c.path, it.changes[0].path)
			}
		case Current:
			current++
		case Absent:
			if !c.empty() {
				missing++
				absent = c.path + " lacks our part"
			}
		}
	}
	switch {
	case outdated != "":
		return Outdated, outdated
	case current > 0 && missing > 0:
		return Outdated, absent
	case current > 0:
		return Current, ""
	}
	if it.unavailable != nil {
		if reason := it.unavailable(); reason != "" {
			return Unavailable, reason
		}
	}
	return Absent, ""
}

// Plan returns what Apply would change. It changes nothing. When the state is
// Edited, the caller asks before it applies the plan. The plan of what a program
// installs is empty.
func (it Item) Plan() (Plan, error) {
	if s, reason := it.State(); s == Unavailable {
		return nil, errors.New(reason)
	}
	if it.claude != nil {
		return nil, nil
	}
	var p Plan
	if len(it.changes) > 0 && it.folder != "" {
		f, linked, err := readFolderLink(it.home, it.folder)
		if err == nil && linked {
			err = f.checkFolderLink()
			p = append(p, step{file: f, folder: true, changed: true})
		}
		if err != nil {
			return nil, err
		}
	}
	for _, c := range it.targets() {
		s, err := it.planStep(c)
		if err != nil {
			return nil, err
		}
		// A user's own copy of ours stays theirs, so uninstall leaves it.
		rec, _ := it.fileRecord(c.path)
		if _, recorded := rec.Items[it.ID]; it.byHand && !recorded && !s.changed {
			continue
		}
		if s.file.managed && !c.empty() && !s.changed && !it.madeLink(s.file) {
			continue // the user made the same link
		}
		p = append(p, s)
	}
	return p, p.planLoader()
}

// planLoader plans to take the loader's block out first, when something that it
// loads changes.
func (p Plan) planLoader() (err error) {
	for i := range p {
		s := &p[i]
		if !s.change.loader || !slices.ContainsFunc(slices.Concat(p[:i], p[i+1:]), func(other step) bool { return other.changed }) {
			continue
		}
		prefix := s.change.ours.Prefix
		if _, found, err := Block(s.file.Data, prefix); err != nil || !found {
			return err
		}
		if err := s.file.writable(); err != nil {
			return err
		}
		if s.without, err = RemoveBlock(s.file.Data, prefix); err != nil {
			return err
		}
		s.changed = s.changed || s.file.Link != "" // a file takes the link's place
	}
	return nil
}

// Apply does what p shows, or returns ErrChanged when a file isn't as it was
// then. After an error, what was done is recorded, so it can be taken out.
func (it Item) Apply(p Plan) error {
	if it.claude != nil {
		return it.claudeApply()
	}
	if err := errors.Join(p.check(), it.checkPlaces()); err != nil {
		return err
	}
	r := it.record
	before, replaced := maps.Clone(r.Files), maps.Clone(r.Replaced)
	for _, s := range p {
		it.adopt(s.file.Path)
		r.begin(it.ID, s)
	}
	undone, err := it.run(p)
	for _, s := range undone {
		if s.unloaded {
			continue // half done, as after a crash
		}
		path := s.file.Path
		if s.folder || s.file.managed {
			if _, err := os.Readlink(path); err == nil { // else its target is only in the record
				delete(r.Replaced, path)
				if target, ok := replaced[path]; ok {
					r.Replaced[path] = target
				}
			}
		}
		if s.folder {
			continue
		}
		if old, recorded := before[path]; recorded {
			r.Files[path] = old
		} else {
			delete(r.Files, path)
		}
	}
	// Setup doesn't show the links that an earlier uninstall left, so it leaves
	// them. One that can't be put back is none of this item's business.
	removing := len(it.changes) == 0
	_, tidied := r.tidy(removing)
	if err = errors.Join(err, tidied); err == nil && removing {
		err = it.linksLeft(p)
	}
	return err
}

// linksLeft returns why a link that the item replaced isn't back after p took
// the item out.
func (it Item) linksLeft(p Plan) (err error) {
	r := it.record
	for _, path := range slices.Sorted(maps.Keys(r.Replaced)) {
		own := path == it.folder || slices.ContainsFunc(p, func(s step) bool { return s.file.Path == path })
		if _, managed := r.Files[path]; own && !managed && !r.usesFolder(path) {
			err = errors.Join(err, r.putBackFolderLink(path))
		}
	}
	return err
}

// run returns the steps that weren't done when one fails.
func (it Item) run(p Plan) (undone Plan, err error) {
	p = slices.Clone(p)
	// Saved first, so that a crash can't leave a change that isn't recorded.
	if err := it.record.save(); err != nil {
		return p, err
	}
	for i := range p {
		if err := p[i].unload(); err != nil {
			return p, err
		}
	}
	for i, s := range p {
		if err := s.write(); err != nil {
			return p[i:], err
		}
		if err := errors.Join(it.record.done(it.ID, s), s.file.removeLeftovers()); err != nil {
			return p[i+1:], err
		}
	}
	return nil, nil
}

// check tells whether every step can still be done.
func (p Plan) check() error {
	for _, s := range p {
		check := s.file.unchanged
		switch {
		case s.folder:
			check = s.file.checkFolderLink
		case s.changed || s.without != nil:
			check = s.file.check
		}
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

// unload takes a loader's block out, and has write put the new one in.
func (s *step) unload() error {
	if s.without == nil {
		return nil
	}
	if err := s.file.Write(s.without, s.backup); err != nil {
		return err
	}
	s.file.Data, s.file.Link = s.without, ""
	s.backup, s.unloaded = false, true
	return nil
}

func (s step) write() error {
	switch {
	case s.folder:
		return s.file.replaceFolderLink()
	case !s.changed && !s.unloaded:
		return nil
	case s.after == nil:
		return s.file.Remove()
	case s.file.managed:
		return s.file.writeLink(string(s.after))
	}
	return s.file.Write(s.after, s.backup)
}

// readFile reads a file of the item. Nothing of ours is behind the link that the
// item replaces, nor behind a replaced one that is still there, or again.
func (it Item) readFile(path string) (File, error) {
	return ReadFile(it.home, path, it.replacedLinks()...)
}

// readChange reads what is at c's path: a link itself, or a file.
func (it Item) readChange(c change) (File, error) {
	if len(c.ours.Link) > 0 || c.empty() && len(it.record.Files[c.path].Items[it.ID].Link) > 0 {
		return readLink(it.home, c.path, it.replacedLinks()...)
	}
	return it.readFile(c.path)
}

func (it Item) replacedLinks() (replaced []string) {
	installing := len(it.changes) > 0
	for path, rec := range it.record.Files {
		was := rec.Items[it.ID].Link
		if now, err := os.Readlink(path); err == nil && len(was) > 0 && (!installing || slices.Contains(was, now)) {
			replaced = append(replaced, path)
		}
	}
	if installing {
		return append(replaced, it.folder)
	}
	for folder, target := range it.record.Replaced {
		if now, err := os.Readlink(folder); err == nil && now == target {
			replaced = append(replaced, folder)
		}
	}
	return replaced
}

// madeLink tells whether f is a link as setup made it.
func (it Item) madeLink(f File) bool {
	return slices.Contains(it.record.Files[f.Path].Items[it.ID].Link, string(f.Data))
}

// checkPlaces tells whether the item's links can be where it wants them.
func (it Item) checkPlaces() error {
	for _, c := range it.changes {
		if len(c.ours.Link) == 0 {
			continue
		}
		f, err := it.readChange(c)
		if err != nil {
			return err
		}
		_, recorded := it.record.Files[c.path].Items[it.ID]
		switch {
		case f.Exists && !c.overLink && !recorded && string(f.Data) != c.ours.Link[0]:
			return fmt.Errorf("%s is a link to %s: move it away first", c.path, f.Data)
		case f.taken && (!c.overFiles || !f.mode.IsDir()):
			return fmt.Errorf("%s is there already: move it away first", c.path)
		case f.taken:
			if err := it.checkOwnFolder(c.path); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkOwnFolder tells whether setup made the folder and all that is in it.
func (it Item) checkOwnFolder(folder string) error {
	return filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		ours := false
		if d.IsDir() {
			_, replaced := it.record.Replaced[path]
			ours = replaced || slices.Contains(it.record.Folders, path)
		} else if d.Type().IsRegular() {
			ours = isLeftover(d) || len(it.record.Files[path].Items[it.ID].Sums) > 0
		}
		if !ours {
			return fmt.Errorf("%s isn't RaptorPack's: move it away first", path)
		}
		return nil
	})
}

// targets returns the item's changes, and as empty ones the recorded files that
// it no longer wants. Our own files go last, since a shared one may load them,
// but first when a link takes the place of their folder, or the other way round.
// A loader comes after what it loads.
func (it Item) targets() []change {
	var shared, inTheWay, wanted, loaders, own []change
	for _, c := range it.changes {
		if c.loader {
			loaders = append(loaders, c)
		} else {
			wanted = append(wanted, c)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(it.record.Files)) {
		was, recorded := it.record.Files[path].Items[it.ID]
		switch {
		case !recorded || slices.ContainsFunc(it.changes, func(c change) bool { return c.path == path }):
		case slices.ContainsFunc(it.changes, func(c change) bool { return inFolder(c.path, path) || inFolder(path, c.path) }):
			inTheWay = append(inTheWay, change{path: path})
		case len(was.Sums)+len(was.Link) > 0:
			own = append(own, change{path: path})
		default:
			shared = append(shared, change{path: path})
		}
	}
	return slices.Concat(shared, inTheWay, wanted, loaders, own)
}

// fromMovedFolder tells whether c, a recorded file that the item no longer
// wants, is one of its files in the agent's folder of another shell, and not a
// file that an older version used.
func (it Item) fromMovedFolder(c change) bool {
	return c.empty() && it.variable != "" && slices.ContainsFunc(it.changes, func(want change) bool {
		return want.rel != "" && strings.HasSuffix(c.path, string(filepath.Separator)+want.rel)
	})
}

// setupOnly returns the command that installs the items in the way they have now.
func setupOnly(items ...Item) string {
	command := "raptorpack setup"
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	if slices.ContainsFunc(items, func(it Item) bool { return it.dev }) {
		command += " --dev"
	}
	return command + " --only " + strings.Join(ids, ",")
}

func (it Item) recorded() bool {
	if slices.Contains(it.record.Programs, it.ID) {
		return true
	}
	for _, rec := range it.record.Files {
		if _, ok := rec.Items[it.ID]; ok {
			return true
		}
	}
	return false
}

// installed tells whether something recorded is still there, or may be.
func (it Item) installed() bool {
	s, _ := it.asRemoval().State()
	return s != Absent
}

// asRemoval returns the item with a plan that takes it out.
func (it Item) asRemoval() Item {
	it.changes, it.unavailable, it.unchecked = nil, nil, ""
	if it.claude != nil {
		c := *it.claude
		c.removing = true
		it.claude = &c
	}
	return it
}

func tied(a, b Item) bool {
	return slices.Contains(a.Needs, b.ID) || slices.Contains(b.Needs, a.ID)
}

// unmet returns the items that it needs and that are neither chosen nor
// current. One that isn't in items has nothing to do here.
func (it Item) unmet(items, chosen []Item) (unmet []Item) {
	for _, needed := range items {
		if !slices.Contains(it.Needs, needed.ID) || slices.ContainsFunc(chosen, func(c Item) bool { return c.ID == needed.ID }) {
			continue
		}
		if state, _ := needed.State(); state != Current {
			unmet = append(unmet, needed)
		}
	}
	return unmet
}

// replacesOurs tells whether f is a whole file of raptorpack's, from whatever
// version or install: its header says so.
func (c change) replacesOurs(f File) bool {
	return c.whole != nil && bytes.Equal(header(f.Data), header(c.whole))
}

// header is a file's first line, or a skill's whole front matter: a user's own
// skill in the folder of ours starts with the same "---" and name.
func header(data []byte) []byte {
	first, _, _ := bytes.Cut(data, []byte("\n"))
	if string(first) != "---" {
		return first
	}
	if end := bytes.Index(data, []byte("\n---\n")); end >= 0 {
		return data[:end]
	}
	return data
}

func (c change) empty() bool {
	return len(c.ours.Sums)+len(c.ours.Blocks)+len(c.ours.Entries)+len(c.ours.Link)+len(c.ours.Off) == 0
}

func (it Item) planStep(c change) (step, error) {
	f, err := it.readChange(c)
	if err != nil {
		return step{}, err
	}
	if f.managed {
		return it.planLink(c, f)
	}
	rec, recorded := it.fileRecord(c.path)
	was, installed := rec.Items[it.ID]
	s := step{change: c, file: f}
	if c.empty() {
		err = s.takeOut(rec, was, it.record.extensionsFolder())
	} else {
		err = s.putIn(rec, it.ID)
	}
	if err != nil {
		return step{}, fmt.Errorf("%s: %w", c.path, err)
	}
	s.changed = f.Exists != (s.after != nil) || !bytes.Equal(f.Data, s.after) || !c.empty() && it.goesAway(f.Path)
	if !s.changed {
		return s, nil
	}
	if c.empty() && f.Link != "" {
		return step{}, fmt.Errorf("take our part out of %s by hand: it is a link to %s", c.path, f.Link)
	}
	if err := f.writable(); err != nil {
		return step{}, err
	}
	state, _, err := it.judge(f, c.ours)
	if err != nil {
		return step{}, err
	}
	s.edited = installed && state == Edited
	s.backup, err = c.needsBackup(f, rec, recorded, state)
	return s, err
}

// errUserLink means that the user changed our link, so setup leaves it.
var errUserLink = errors.New("delete that link to have RaptorPack's again")

func (it Item) planLink(c change, f File) (step, error) {
	s := step{change: c, file: f}
	state, reason := it.judgeLink(f, c.ours)
	switch {
	case state == Edited && len(it.changes) > 0:
		return step{}, fmt.Errorf("%s %s: %w", f.Path, reason, errUserLink)
	case !c.empty():
		s.after = []byte(c.ours.Link[0])
	case f.Exists && !it.madeLink(f):
		s.after = f.Data
		s.diff = []string{"! It leads to " + string(f.Data) + ", which isn't RaptorPack's"}
	}
	s.changed = f.Exists != (s.after != nil) || !bytes.Equal(f.Data, s.after)
	if !s.changed {
		return s, nil
	}
	return s, f.writable()
}

// needsBackup tells whether f has something of the user's that would be lost.
func (c change) needsBackup(f File, rec fileRecord, recorded bool, state State) (bool, error) {
	if c.empty() || !f.Exists || f.Link != "" {
		return false, nil // a link's target keeps the old content
	}
	if !recorded && c.replacesOurs(f) {
		return false, nil
	}
	// After a crash, a backup that is listed may not have been made yet.
	listed := rec.Backup == checksum(f.Data) || state == Absent && rec.Backup != ""
	if recorded && state != Edited && !listed {
		return false, nil
	}
	if backup := rec.readBackup(f.Path); backup != nil && bytes.Equal(backup, f.Data) {
		return false, nil
	}
	info, err := os.Lstat(f.Path + backupSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	// In a shared file, the first backup is enough.
	if err != nil || c.whole != nil || !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s can't be backed up: move %s away first", f.Path, f.Path+backupSuffix)
	}
	return false, nil
}

// judge compares a file with what we recorded and what we want. An empty want
// only tells whether ours is there, as Outdated. A part that isn't recorded may
// be another install's, so it is never ours without asking.
func (it Item) judge(f File, want ours) (State, string, error) {
	if f.managed {
		state, reason := it.judgeLink(f, want)
		return state, reason, nil
	}
	rec, _ := it.fileRecord(f.Path)
	was, recorded := rec.Items[it.ID]
	if it.byHand && !recorded && f.Exists {
		if it.goesAway(f.Path) {
			return Absent, "", nil
		}
		if slices.Contains(want.Sums, checksum(f.Data)) {
			return Current, "", nil
		}
	}
	state, reason, err := judgeContent(f, was, want)
	if _, adopted := it.adopted[f.Path]; adopted && state == Current {
		return Outdated, "was installed by RaptorPack 3", nil
	}
	if err != nil || state == Absent || was.Unfinished == "" {
		return state, reason, err
	}
	if state == Edited && f.Link != "" && f.Link == it.record.Links[f.Path].Target {
		return Absent, "", nil // the user's own link, still or again
	}
	if state == Edited && was.Unfinished != checksum(f.Data) {
		return state, reason, nil
	}
	return Outdated, "has a change that wasn't finished", nil
}

// judgeLink is judge for a managed link. A link that was there before ours is
// Absent, and one that is just as wanted is Current, whoever made it.
func (it Item) judgeLink(f File, want ours) (State, string) {
	was, recorded := it.record.Files[f.Path].Items[it.ID]
	now := string(f.Data)
	before, replaced := it.record.Replaced[f.Path]
	switch wanted := slices.Contains(want.Link, now); {
	case !f.Exists:
		return Absent, ""
	case it.madeLink(f) && was.Unfinished != "":
		return Outdated, "has a change that wasn't finished"
	case wanted:
		return Current, ""
	case it.madeLink(f):
		return Outdated, "is a link to " + now
	case !recorded || was.Unfinished != "" && replaced && now == before:
		return Absent, ""
	}
	return Edited, "was changed and is a link to " + now
}

// goesAway tells whether the user's own Pi status file at path is a link into the
// extensions folder while that is a link too. It leads nowhere once the Rex plugin
// has put a folder there, so a file takes its place first.
func (it Item) goesAway(path string) bool {
	target, err := os.Readlink(path)
	if it.ID != idPiStatus || err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	extensions := extensionsPath(it.home)
	_, err = os.Readlink(extensions)
	return err == nil && inFolder(extensions, target)
}

const notListed = "has content that isn't in installed.json"

func judgeContent(f File, was, want ours) (State, string, error) {
	if !f.Exists {
		return Absent, "", nil
	}
	if len(was.Sums)+len(want.Sums) > 0 {
		state, reason := compareParts(was.Sums, want.Sums, checksum(f.Data))
		return state, reason, nil
	}
	if len(was.Off)+len(want.Off) > 0 {
		state, reason := familyOf(slices.Concat(was.Off, want.Off)).judgeOff(f, was, want)
		return state, reason, nil
	}
	prefix := cmp.Or(want.Prefix, was.Prefix)
	if prefix == "" {
		return judgeEntries(f, was, want.Entries)
	}
	body, found, err := Block(f.Data, prefix)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", f.Path, err)
	}
	if !found {
		return Absent, "", nil
	}
	state, reason := compareParts(was.Blocks, want.Blocks, body)
	return state, reason, nil
}

func compareParts(recorded, wanted []string, now string) (State, string) {
	switch {
	case len(recorded) == 0:
		return Edited, notListed
	case !slices.Contains(recorded, now):
		return Edited, "was changed"
	case slices.Contains(wanted, now):
		return Current, ""
	}
	return Outdated, "is from another version"
}

func judgeEntries(f File, was ours, want []jsonEntry) (State, string, error) {
	known := jsonKnown(was.Entries, want)
	var same, old, gone, missing int
	for _, e := range known {
		_, found, exact, err := jsonOnDisk(f.Data, e, known)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", f.Path, err)
		}
		recorded := jsonHas(was.Entries, e)
		switch {
		case found && !exact:
			return Edited, "has another " + jsonName(e.Path) + " entry of ours", nil
		case exact && !recorded:
			return Edited, notListed, nil
		case exact:
			same++
			if !jsonHas(want, e) {
				old++
			}
		case recorded:
			gone++
		default:
			missing++
		}
	}
	switch {
	case same == 0:
		return Absent, "", nil
	case gone > 0 && was.Unfinished == "":
		return Edited, "has only some of our entries", nil
	case old+gone+missing == 0:
		return Current, "", nil
	}
	return Outdated, "has entries from another version", nil
}

// takeOut plans the file without what is ours, or no file.
func (s *step) takeOut(rec fileRecord, was ours, extensions string) (err error) {
	f := s.file
	if f.behind != "" {
		return nil
	}
	if len(was.Sums) > 0 {
		isOurs := slices.Contains(was.Sums, checksum(f.Data))
		backup := rec.readBackup(f.Path)
		switch {
		case f.Link != "" && !isOurs:
			s.after = f.Data // the user put a link in the place of our file
		case rec.Created || rec.Backup == "":
			s.after = nil
		case backup == nil && isOurs:
			return fmt.Errorf("the file that was there before can't be put back, since %s is gone or was changed. "+
				"Put it back yourself, then uninstall again", f.Path+backupSuffix)
		case backup == nil:
			s.after = f.Data
		default:
			s.after, s.restored = backup, true
		}
		return nil
	}
	if !f.Exists {
		return nil
	}
	switch {
	case len(was.Off) > 0:
		s.after, s.diff = familyOf(was.Off).switchOn(f.Data, was.Off, extensions)
	case was.Prefix != "":
		s.diff = blockDiff("- ", f.Data, was.Prefix, was.Blocks)
		s.after, err = RemoveBlock(f.Data, was.Prefix)
	default:
		s.after, _, s.diff, err = jsonDrop(f.Data, was.Entries, nil, rec.Parents)
	}
	if len(s.after) == 0 && rec.Created {
		s.after = nil
	}
	return err
}

// putIn plans the file with what the change wants.
func (s *step) putIn(rec fileRecord, id string) (err error) {
	f, want := s.file, s.change.ours
	if s.change.whole != nil {
		s.after = s.change.whole
		return nil
	}
	if len(want.Off) > 0 {
		fam := familyOf(want.Off)
		s.after, s.diff = fam.switchOff(f.Data)
		// The file may have changed since the items were made. Empty Off would
		// make it a change that takes the item out.
		off := fam.offLines(s.after)
		if was := rec.Items[id].Off; len(was) > 0 {
			// A marked line that the user edited, or wrote, stays at uninstall.
			before := fam.offLines(f.Data)
			off = slices.DeleteFunc(off, func(line string) bool {
				return slices.Contains(before, line) && !slices.Contains(was, line)
			})
		}
		if len(off) > 0 {
			s.change.ours.Off = off
		}
		return nil
	}
	if want.Prefix != "" {
		if s.after, err = SetBlock(f.Data, want.Prefix, want.Blocks[0]); err != nil {
			return err
		}
		known := slices.Concat(rec.Items[id].Blocks, want.Blocks)
		s.diff = append(blockDiff("- ", f.Data, want.Prefix, known), blockDiff("+ ", s.after, want.Prefix, known)...)
		return nil
	}

	out, kept, diff, err := jsonDrop(f.Data, rec.Items[id].Entries, want.Entries, rec.Parents)
	if err != nil {
		return err
	}
	s.diff = diff
	s.parents = slices.Clone(rec.Parents)
	others := maps.Clone(rec.Items)
	delete(others, id)
	if len(kept) == 0 && len(others) == 0 {
		s.parents = nil
	}
	for _, e := range want.Entries {
		if jsonHas(kept, e) {
			continue
		}
		var added []jsonParent
		if out, added, err = jsonAdd(out, e); err != nil {
			return err
		}
		s.diff = append(s.diff, entryDiff("+ ", e))
		s.parents = jsonParentsMerge(s.parents, added)
	}
	s.after = out
	return nil
}

// What is shown has nothing of the user's: a line beside ours, or an edit of
// ours, may hold a token.
const editedPart = "our part, with the changes that were made to it"

func blockDiff(sign string, data []byte, prefix string, known []string) (lines []string) {
	start, end, err := blockFind(data, prefix)
	if err != nil || start < 0 {
		return nil
	}
	if body, _, _ := Block(data, prefix); !slices.Contains(known, body) {
		return []string{sign + editedPart}
	}
	for line := range strings.Lines(string(data[start:end])) {
		lines = append(lines, sign+strings.TrimRight(line, "\r\n"))
	}
	return lines
}

func entryDiff(sign string, e jsonEntry) string {
	text, _ := jsonText(e.Value) // it was encoded before
	return sign + jsonName(e.Path) + ": " + string(text)
}

// jsonDrop takes out our entries, also those that the user changed, but keeps
// the ones that are just as wanted: Codex trusts a hook by its position too.
func jsonDrop(src []byte, was, want []jsonEntry, parents []jsonParent) (out []byte, kept []jsonEntry, diff []string, err error) {
	out = src
	known := jsonKnown(was, want)
	for _, e := range known {
		now, found, exact, err := jsonOnDisk(out, e, known)
		if err != nil {
			return nil, nil, nil, err
		}
		if exact && jsonHas(want, e) {
			kept = append(kept, e)
			continue
		}
		switch {
		case exact:
			diff = append(diff, entryDiff("- ", e))
		case found:
			diff = append(diff, "- "+jsonName(e.Path)+": "+editedPart)
		default:
			now = e // for the empty parents
		}
		if out, err = jsonRemove(out, now, parents); err != nil {
			return nil, nil, nil, err
		}
	}
	return out, kept, diff, nil
}

// jsonOnDisk finds e, or what the user made of it: another value at its key, or
// an array item that still has its mark. Anything that equals an entry in known
// is that entry, not a changed e.
func jsonOnDisk(src []byte, e jsonEntry, known []jsonEntry) (now jsonEntry, found, exact bool, err error) {
	if len(bytes.Trim(src, jsonSpace)) == 0 {
		return e, false, false, nil
	}
	text, err := jsonText(e.Value)
	if err != nil {
		return e, false, false, err
	}
	root, err := jsonParse(src)
	if err != nil {
		return e, false, false, err
	}
	nodes := jsonWalk(root, e.Path)
	if len(nodes) != len(e.Path)+1 {
		return e, false, false, nil
	}
	at := nodes[len(nodes)-1]
	candidates := []*jsonNode{at}
	if e.Item {
		if jsonFind(src, at, text) >= 0 {
			return e, true, true, nil
		}
		if src[at.start] != '[' {
			return e, false, false, nil
		}
		candidates = at.members
	} else if jsonSame(at.text(src), text) {
		return e, true, true, nil
	}
	for _, n := range candidates {
		now := jsonEntry{Path: e.Path, Item: e.Item, Value: json.RawMessage(n.text(src))}
		if (!e.Item || jsonHolds(n.text(src), e.Mark)) && !jsonHas(known, now) {
			return now, true, false, nil
		}
	}
	return e, false, false, nil
}

// jsonHolds looks for mark in src's texts, however src escapes them.
func jsonHolds(src []byte, mark string) bool {
	v, err := jsonDecode(src)
	if err != nil || mark == "" {
		return false
	}
	text, err := jsonText(v)
	key := jsonKey(mark)
	return err == nil && strings.Contains(string(text), key[1:len(key)-1])
}

func jsonKnown(was, want []jsonEntry) []jsonEntry {
	known := slices.Clone(was)
	for _, e := range want {
		if !jsonHas(known, e) {
			known = append(known, e)
		}
	}
	return known
}

// jsonHas compares values as JSON, since a recorded one has other Go types.
func jsonHas(entries []jsonEntry, e jsonEntry) bool {
	text, err := jsonText(e.Value)
	return err == nil && slices.ContainsFunc(entries, func(other jsonEntry) bool {
		otherText, err := jsonText(other.Value)
		return err == nil && e.Item == other.Item && slices.Equal(e.Path, other.Path) && jsonSame(text, otherText)
	})
}
