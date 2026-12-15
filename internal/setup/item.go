package setup

import (
	"bytes"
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
	Edited      State = "edited"      // not what we wrote: ask before Apply or Remove
	Unavailable State = "unavailable" // can't be installed here
)

// ErrEdited means that Remove would delete what the user changed.
var ErrEdited = errors.New("edited since it was installed")

// Item is one thing that setup can install: one or more changes to files.
type Item struct {
	ID    string
	Title string
	Note  string // what the user has to do after installing it

	changes []change
	// unavailable returns why the item can't be installed, or "". It is only
	// asked when nothing is installed, and may run programs.
	unavailable func() string

	home   string
	record *record
}

// change is what an item wants in one file. The functions below make the three
// kinds.
type change struct {
	path  string
	whole []byte
	ours  ours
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

// Plan is what Apply will do. Nothing else is changed.
type Plan struct {
	Links []Link
	Files []FileChange
	steps []step
}

type FileChange struct {
	Path   string
	Before []byte // nil when the file is missing
	After  []byte // nil when it is deleted
}

type step struct {
	file    File
	links   []Link
	after   []byte
	changed bool
	backup  bool  // false when the old content is ours, or was saved before
	ours    *ours // nil when the item is taken out of the file
	parents []jsonParent
}

// State returns the item's state, and the reason unless it's absent or current.
func (it Item) State() (State, string) {
	var current, missing int
	outdated, absent := "", ""
	for _, c := range it.targets() {
		was, recorded := it.record.Files[c.path].Items[it.ID]
		f, _, err := look(it.home, c.path)
		if err == nil {
			var s State
			var reason string
			s, reason, err = judge(f, was, c.ours)
			reason = c.path + " " + reason
			switch s {
			case Edited:
				return Edited, reason
			case Outdated:
				outdated = reason
			case Current:
				current++
			case Absent:
				if !c.empty() {
					missing++
					absent = c.path + " lacks our part"
				}
			}
		}
		if err != nil {
			if recorded {
				return Edited, err.Error()
			}
			return Unavailable, err.Error()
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
// Edited, the caller asks before it applies the plan.
func (it Item) Plan() (Plan, error) {
	if s, reason := it.State(); s == Unavailable {
		return Plan{}, fmt.Errorf("%s is unavailable: %s", it.ID, reason)
	}
	return it.plan(it.targets())
}

// Apply does what p shows. It returns ErrChanged when a file or link isn't as
// it was then. After an error, what was done is recorded and Remove undoes it.
func (it Item) Apply(p Plan) error {
	// A link that an earlier Remove couldn't put back is none of its business.
	_, err := it.apply(p)
	return err
}

func (it Item) apply(p Plan) (linksLeft, err error) {
	for _, s := range p.steps {
		if _, _, err := s.check(it.home); err != nil {
			return nil, err
		}
	}
	for _, s := range p.steps {
		if err := it.run(s); err != nil {
			linksLeft, tidied := it.record.tidy()
			return linksLeft, errors.Join(err, tidied)
		}
	}
	return it.record.tidy()
}

// Remove takes out what the record lists. When the user edited any of that, it
// changes nothing and returns ErrEdited, unless edited is true. It also tries
// again to put back links that an earlier Remove of any item couldn't.
func (it Item) Remove(edited bool) error {
	var targets []change
	for _, c := range it.targets() {
		was, recorded := it.record.Files[c.path].Items[it.ID]
		if !recorded {
			continue
		}
		f, _, err := look(it.home, c.path)
		if err != nil {
			return err
		}
		s, reason, err := judge(f, was, ours{})
		if err != nil {
			return err
		}
		if s == Edited && !edited {
			return fmt.Errorf("%s %s: %w", c.path, reason, ErrEdited)
		}
		targets = append(targets, change{path: c.path})
	}
	slices.Reverse(targets)
	p, err := it.plan(targets)
	if err != nil {
		return err
	}
	linksLeft, err := it.apply(p)
	return errors.Join(err, linksLeft)
}

// targets returns the recorded files that the item no longer wants, as empty
// changes, and then the item's changes.
func (it Item) targets() []change {
	var targets []change
	for _, path := range slices.Sorted(maps.Keys(it.record.Files)) {
		_, recorded := it.record.Files[path].Items[it.ID]
		if recorded && !slices.ContainsFunc(it.changes, func(c change) bool { return c.path == path }) {
			targets = append(targets, change{path: path})
		}
	}
	return append(targets, it.changes...)
}

func (c change) empty() bool {
	return len(c.ours.Sums)+len(c.ours.Blocks)+len(c.ours.Entries) == 0
}

func (it Item) plan(targets []change) (Plan, error) {
	var p Plan
	for _, c := range targets {
		s, err := it.step(c)
		if err != nil {
			return Plan{}, err
		}
		p.steps = append(p.steps, s)
		if !s.changed {
			continue
		}
		p.Files = append(p.Files, FileChange{Path: c.path, Before: s.file.Data, After: s.after})
		for _, l := range s.links {
			if !slices.Contains(p.Links, l) {
				p.Links = append(p.Links, l)
			}
		}
	}
	return p, nil
}

func (it Item) step(c change) (step, error) {
	f, links, err := look(it.home, c.path)
	if err != nil {
		return step{}, err
	}
	rec, recorded := it.record.Files[c.path]
	was := rec.Items[it.ID]
	s := step{file: f, links: links}

	if c.empty() {
		if s.after, err = takeOut(f, rec, was, len(links) > 0); err != nil {
			return step{}, fmt.Errorf("%s: %w", c.path, err)
		}
	} else {
		state, _, err := judge(f, was, c.ours)
		if err != nil {
			return step{}, err
		}
		s.ours = &c.ours
		s.backup = state == Edited || !recorded
		if s.after, s.parents, err = putIn(f, rec, it.ID, c); err != nil {
			return step{}, fmt.Errorf("%s: %w", c.path, err)
		}
		if state == Edited && c.whole != nil && len(links) == 0 {
			if _, err := os.Lstat(c.path + backupSuffix); !errors.Is(err, fs.ErrNotExist) {
				return step{}, fmt.Errorf("%s isn't ours and can't be backed up: move %s away first",
					c.path, c.path+backupSuffix)
			}
		}
	}

	s.changed = f.Exists != (s.after != nil) || !bytes.Equal(f.Data, s.after)
	if s.changed && c.empty() && len(links) > 0 {
		return step{}, fmt.Errorf("take our part out of %s by hand: %w",
			c.path, &LinkError{Path: links[0].Path, Target: links[0].Target})
	}
	return s, nil
}

// check looks at the file again. Links may be gone, replaced by an earlier step.
func (s step) check(home string) (File, []Link, error) {
	f, links, err := look(home, s.file.Path)
	if err != nil {
		return File{}, nil, err
	}
	same := f.Exists == s.file.Exists && f.mode == s.file.mode && bytes.Equal(f.Data, s.file.Data)
	for _, l := range links {
		same = same && slices.Contains(s.links, l)
	}
	if !same {
		return File{}, nil, fmt.Errorf("%s: %w", s.file.Path, ErrChanged)
	}
	return f, links, nil
}

func (it Item) run(s step) (err error) {
	f, links, err := s.check(it.home)
	if err != nil {
		return err
	}
	r := it.record
	old, recorded := r.Files[f.Path]
	written := false
	defer func() {
		if err == nil || written {
			return
		}
		if recorded {
			r.Files[f.Path] = old
		} else {
			delete(r.Files, f.Path)
		}
	}()

	next := old
	next.Items = maps.Clone(old.Items)
	if !recorded {
		next.Created = !f.Exists
		next.Items = map[string]ours{}
	}
	backup := false
	if s.changed {
		r.expect(f.Path, links)
		linked := len(links) > 0 && links[len(links)-1].Path == f.Path
		_, err := os.Lstat(f.Path + backupSuffix)
		backup = f.Exists && !linked && errors.Is(err, fs.ErrNotExist)
		if backup && s.backup {
			next.Backup = checksum(f.Data)
		}
	}
	if s.ours != nil {
		// Saved first, so that a crash can't leave a change that isn't recorded.
		was := old.Items[it.ID]
		next.Parents = s.parents
		next.Items[it.ID] = ours{
			Sums:    slices.Concat(was.Sums, s.ours.Sums),
			Prefix:  s.ours.Prefix,
			Blocks:  slices.Concat(was.Blocks, s.ours.Blocks),
			Entries: jsonKnown(was.Entries, s.ours.Entries),
		}
		r.Files[f.Path] = next
		if err := r.save(); err != nil {
			return err
		}
	}

	if s.changed {
		err := s.write(f, links)
		if backup && (err != nil || !s.backup) {
			if gone := os.Remove(f.Path + backupSuffix); !errors.Is(gone, fs.ErrNotExist) {
				err = errors.Join(err, gone)
			}
		}
		if err != nil {
			return err
		}
	}
	written = true

	if s.ours != nil {
		next.Items = maps.Clone(next.Items)
		next.Items[it.ID] = *s.ours
		r.Files[f.Path] = next
		return r.save()
	}
	delete(next.Items, it.ID)
	r.Files[f.Path] = next
	if len(next.Items) == 0 {
		delete(r.Files, f.Path)
		if data := next.readBackup(f.Path); data != nil && s.after != nil && bytes.Equal(data, s.after) {
			if err := os.Remove(f.Path + backupSuffix); err != nil {
				return err
			}
		}
	}
	return r.save()
}

func (s step) write(f File, links []Link) error {
	for _, l := range links {
		if l.Folder != "" {
			if err := l.expand(); err != nil {
				return err
			}
			continue
		}
		mode := f.mode
		if !f.Exists {
			mode = 0o644
		}
		// No backup: the link's target still has the old content.
		temp, err := fileWriteTemp(f.Path, s.after, mode)
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(temp) }()
		return os.Rename(temp, f.Path)
	}
	if s.after == nil {
		return f.Remove(nil)
	}
	_, err := f.Write(s.after)
	return err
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

// look reads a file through links, which ReadFile refuses.
func look(home, path string) (File, []Link, error) {
	home = filepath.Clean(home)
	links, err := findLinks(home, path)
	if err != nil {
		return File{}, nil, err
	}
	if len(links) == 0 {
		f, err := ReadFile(home, path)
		return f, nil, err
	}
	f := File{Path: path, home: home}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, links, nil
	}
	if err != nil {
		return File{}, nil, err
	}
	if !info.Mode().IsRegular() {
		return File{}, nil, fmt.Errorf("%s is not a regular file", path)
	}
	if f.Data, err = os.ReadFile(path); err != nil {
		return File{}, nil, err
	}
	f.Exists = true
	// A target may be read-only, but its copy has to be changed again later.
	f.mode = info.Mode().Perm() | 0o200
	return f, links, nil
}

// judge compares a file with what we recorded and what we want. An empty want
// only tells whether ours is there, as Outdated.
func judge(f File, was, want ours) (State, string, error) {
	if !f.Exists {
		return Absent, "", nil
	}
	now := checksum(f.Data)
	recorded, wanted := was.Sums, want.Sums
	if len(recorded)+len(wanted) == 0 {
		prefix := want.Prefix
		if prefix == "" {
			prefix = was.Prefix
		}
		if prefix == "" {
			return judgeEntries(f, was.Entries, want.Entries)
		}
		body, found, err := Block(f.Data, prefix)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", f.Path, err)
		}
		if !found {
			return Absent, "", nil
		}
		now, recorded, wanted = body, was.Blocks, want.Blocks
	}
	switch isOurs, isWanted := slices.Contains(recorded, now), slices.Contains(wanted, now); {
	case isOurs && isWanted:
		return Current, "", nil
	case isOurs:
		return Outdated, "is from another version", nil
	case isWanted:
		return Outdated, "isn't in installed.json", nil
	case len(recorded) == 0:
		return Edited, "has content that isn't in installed.json", nil
	}
	return Edited, "was changed", nil
}

func judgeEntries(f File, was, want []jsonEntry) (State, string, error) {
	known := jsonKnown(was, want)
	var same, gone, old int
	current := len(want) > 0
	for _, e := range known {
		_, found, exact, err := jsonOnDisk(f.Data, e, known)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", f.Path, err)
		}
		recorded, wanted := jsonHas(was, e), jsonHas(want, e)
		switch {
		case found && !exact:
			return Edited, "has another " + jsonName(e.Path) + " entry of ours", nil
		case exact:
			same++
			current = current && recorded
			if !wanted {
				old++
			}
		default:
			current = current && !wanted
			if recorded {
				gone++
			}
		}
	}
	switch {
	case same == 0:
		return Absent, "", nil
	case current && old == 0:
		return Current, "", nil
	case gone > 0:
		return Edited, "has only some of our entries", nil
	case len(was) == 0:
		return Outdated, "has entries that aren't in installed.json", nil
	}
	return Outdated, "has entries from another version", nil
}

// takeOut returns the file without what is ours, or nil for no file.
func takeOut(f File, rec fileRecord, was ours, linked bool) ([]byte, error) {
	if len(was.Sums) > 0 {
		if linked && !slices.Contains(was.Sums, checksum(f.Data)) {
			return f.Data, nil // the user put a link in the place of our file
		}
		if rec.Created {
			return nil, nil
		}
		return rec.readBackup(f.Path), nil
	}
	if !f.Exists {
		return nil, nil
	}
	out, err := f.Data, error(nil)
	if was.Prefix != "" {
		out, err = RemoveBlock(out, was.Prefix)
	} else {
		out, _, err = jsonDrop(out, was.Entries, nil, rec.Parents)
	}
	if err != nil || len(out) == 0 && rec.Created {
		return nil, err
	}
	return out, nil
}

// putIn returns the file with what c wants, and the JSON parents to record.
func putIn(f File, rec fileRecord, id string, c change) ([]byte, []jsonParent, error) {
	if c.whole != nil {
		return c.whole, nil, nil
	}
	if c.ours.Prefix != "" {
		out, err := SetBlock(f.Data, c.ours.Prefix, c.ours.Blocks[0])
		return out, nil, err
	}

	out, kept, err := jsonDrop(f.Data, rec.Items[id].Entries, c.ours.Entries, rec.Parents)
	if err != nil {
		return nil, nil, err
	}
	parents := slices.Clone(rec.Parents)
	others := maps.Clone(rec.Items)
	delete(others, id)
	if len(kept) == 0 && len(others) == 0 {
		parents = nil
	}
	for _, e := range c.ours.Entries {
		if jsonHas(kept, e) {
			continue
		}
		var added []jsonParent
		if out, added, err = jsonAdd(out, e); err != nil {
			return nil, nil, err
		}
		for _, p := range added {
			parents = slices.DeleteFunc(parents, func(old jsonParent) bool { return slices.Equal(old.Path, p.Path) })
			parents = append(parents, p)
		}
	}
	return out, parents, nil
}

// jsonDrop takes out our entries, also those that the user changed, but keeps
// the ones that are just as wanted: Codex trusts a hook by its position.
func jsonDrop(src []byte, was, want []jsonEntry, parents []jsonParent) (out []byte, kept []jsonEntry, err error) {
	out = src
	known := jsonKnown(was, want)
	for _, e := range known {
		now, found, exact, err := jsonOnDisk(out, e, known)
		if err != nil {
			return nil, nil, err
		}
		if exact && jsonHas(want, e) {
			kept = append(kept, e)
			continue
		}
		if !found {
			now = e // for the empty parents
		}
		if out, _, err = jsonRemove(out, now, parents); err != nil {
			return nil, nil, err
		}
	}
	return out, kept, nil
}

// jsonOnDisk finds e, or what the user made of it: another value at its key, or
// an array item that still has its longest text, which is a hook's command.
// Anything that equals an entry in known is that entry, not a changed e.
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

	mark := ""
	for _, s := range jsonStrings(text) {
		if len(s) > len(mark) {
			mark = s
		}
	}
	for _, n := range candidates {
		now := jsonEntry{Path: e.Path, Item: e.Item, Value: json.RawMessage(n.text(src))}
		resembles := !e.Item || mark != "" && slices.ContainsFunc(jsonStrings(n.text(src)), func(s string) bool {
			return strings.Contains(s, mark)
		})
		if resembles && !jsonHas(known, now) {
			return now, true, false, nil
		}
	}
	return e, false, false, nil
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

func jsonStrings(src []byte) []string {
	v, err := jsonDecode(src)
	if err != nil {
		return nil
	}
	var found []string
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			found = append(found, v)
		case []any:
			for _, item := range v {
				walk(item)
			}
		case map[string]any:
			for _, item := range v {
				walk(item)
			}
		}
	}
	walk(v)
	return found
}
