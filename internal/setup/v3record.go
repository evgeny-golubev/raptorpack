package setup

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// v3Record is setup.json, where RaptorPack 3 lists what it installed: by item,
// then by path.
type v3Record struct {
	Items map[string]map[string]json.RawMessage `json:"items"`
}

// v3Listed is what it lists for one path. Its status lines are only `true`.
type v3Listed struct {
	Sum      string   `json:"sum"`     // of a skill or Pi's status file
	Sums     []string `json:"sums"`    // of an extension
	Entries  []string `json:"entries"` // of hooks
	Made     []string `json:"made"`    // the JSON paths of the parents that it made
	Commands []struct {
		New string `json:"new"`
	} `json:"commands"` // that it wrote into 2.0's Codex hooks
}

// v3Part is what RaptorPack 3 installed in one file and is still as it left it.
type v3Part struct {
	sums    []string
	entries []jsonEntry
	parents []jsonParent
}

// v3Sum is RaptorPack 3's checksum.
func v3Sum(data []byte) string {
	a, b := uint64(5381), uint64(0)
	for _, c := range data {
		a = (a*33 + uint64(c)) % (1 << 32)
		b = (b*131 + uint64(c)) % 4294967291
	}
	return fmt.Sprintf("%08x%08x", a, b)
}

// adoptV3 gives the items what RaptorPack 3 installed of them.
func (d dialog) adoptV3(env Env, items []Item) error {
	outside, err := adoptV3(env, items)
	if err != nil {
		return fmt.Errorf("nothing was changed, since %w. Move that file away, then run setup again", err)
	}
	for _, path := range outside {
		d.say("%s is in RaptorPack 3's list but not in your home folder, so setup doesn't take it over.\n", path)
	}
	return nil
}

// adoptV3 only changes the items in memory. It returns the listed files that
// aren't in the home folder, which stay RaptorPack 3's.
func adoptV3(env Env, items []Item) (outside []string, err error) {
	if env.Paths.Moved() {
		return nil, nil
	}
	home := env.Paths.Home
	v3, err := readV3List(home)
	if err != nil {
		return nil, err
	}
	for _, files := range v3.Items {
		maps.DeleteFunc(files, func(path string, _ json.RawMessage) bool {
			out := filepath.IsAbs(path) && !inFolder(filepath.Clean(home), filepath.Clean(path))
			if out {
				outside = append(outside, path)
			}
			return out
		})
	}
	slices.Sort(outside)

	for i := range items {
		it := &items[i]
		id := it.ID
		if id == idCodexHooks {
			id = "switch-from-2" // the item that changed 2.0's
		}
		for _, c := range it.changes {
			listed, ok := v3.Items[id][c.path]
			if !ok {
				continue
			}
			f, err := it.readChange(c)
			if err != nil || !f.Exists || f.Link != "" {
				continue // the state tells about the error, and RaptorPack 3 made no links here
			}
			part, ok := v3PartOf(home, c, f.Data, listed, it.record.Files[c.path].Items[it.ID])
			if !ok {
				continue
			}
			if it.adopted == nil {
				it.adopted = map[string]v3Part{}
			}
			it.adopted[c.path] = part
		}
	}
	return slices.Compact(outside), nil
}

func v3List(home string) string { return filepath.Join(v3State(home), "setup.json") }

// readV3List returns an empty list when there is none.
func readV3List(home string) (v3 v3Record, err error) {
	f, err := ReadFile(home, v3List(home))
	if err != nil || !f.Exists {
		return v3, err
	}
	if err := json.Unmarshal(f.Data, &v3); err != nil {
		return v3, fmt.Errorf("RaptorPack 3's list %s is broken: %w", f.Path, err)
	}
	return v3, nil
}

// v3PartOf returns what is RaptorPack 3's in data, and false when that was
// changed, or is recorded as ours already.
func v3PartOf(home string, c change, data []byte, raw json.RawMessage, was ours) (part v3Part, ok bool) {
	var listed v3Listed
	_ = json.Unmarshal(raw, &listed) // Lua writes an empty list as {}, and a status line is `true`
	if c.whole != nil {
		sum := checksum(data)
		if !slices.Contains(append(listed.Sums, listed.Sum), v3Sum(data)) || slices.Contains(was.Sums, sum) {
			return part, false
		}
		return v3Part{sums: append(slices.Clone(was.Sums), sum)}, true
	}
	if len(c.ours.Entries) == 0 {
		return part, false
	}

	command := func(command string) hookHandler { return hookHandler{Type: "command", Command: command} }
	var written []any
	for _, changed := range listed.Commands {
		written = append(written, hookGroup{Hooks: []hookHandler{command(changed.New)}})
	}
	isV3 := func(value []byte, e jsonEntry) bool {
		if e.Item && slices.Contains(listed.Entries, v3Sum(v3Canon(value))) {
			return true
		}
		candidates := written
		if !e.Item && string(raw) == "true" {
			_, args, _ := strings.Cut(e.Mark, "' ")
			candidates = []any{command(shellQuote(filepath.Join(home, ".local", "bin", "raptorpack")) + " " + args)}
		}
		return slices.ContainsFunc(candidates, func(v any) bool {
			text, err := jsonText(v)
			return err == nil && jsonSame(value, text)
		})
	}
	root, err := jsonParse(data)
	if err != nil {
		return part, false
	}
	isNew := false
	for _, e := range c.ours.Entries {
		nodes := jsonWalk(root, e.Path)
		if len(nodes) != len(e.Path)+1 {
			return part, false
		}
		at := nodes[len(nodes)-1]
		values := []*jsonNode{at}
		if e.Item {
			values = at.members
		}
		i := slices.IndexFunc(values, func(n *jsonNode) bool { return isV3(n.text(data), e) })
		if i < 0 {
			return part, false // the user removed or changed it
		}
		e.Value = json.RawMessage(slices.Clone(values[i].text(data)))
		isNew = isNew || !jsonHas(was.Entries, e)
		part.entries = append(part.entries, e)
	}
	// RaptorPack 3 wrote over the entries of 2.0 that aren't there any more.
	for _, e := range was.Entries {
		if _, _, exact, err := jsonOnDisk(data, e, nil); err == nil && exact && !jsonHas(part.entries, e) {
			part.entries = append(part.entries, e)
		}
	}
	for _, text := range listed.Made {
		var path []string
		if json.Unmarshal([]byte(text), &path) == nil && len(path) > 0 {
			part.parents = append(part.parents, jsonParent{Path: path, Created: true})
		}
	}
	return part, isNew
}

// v3Canon is the value as RaptorPack 3 took its checksum: sorted keys, no spaces.
func v3Canon(value []byte) []byte {
	v, err := jsonDecode(value)
	if err != nil {
		return nil
	}
	text, _ := jsonText(v)
	return text
}

// fileRecord returns what installed.json has about a file, with what the item
// adopts there. A shared file that only RaptorPack 3 changed isn't recorded, so
// that it gets a backup.
func (it Item) fileRecord(path string) (rec fileRecord, recorded bool) {
	rec, recorded = it.record.Files[path]
	part, adopted := it.adopted[path]
	if !adopted {
		return rec, recorded
	}
	items := map[string]ours{}
	maps.Copy(items, rec.Items)
	was := items[it.ID]
	was.Sums, was.Entries = part.sums, part.entries
	items[it.ID] = was
	rec.Items, rec.Parents = items, jsonParentsMerge(rec.Parents, part.parents)
	if len(part.sums) > 0 {
		rec.Created = rec.Created || !recorded
		recorded = true
	}
	return rec, recorded
}

// adopt puts what the item adopts at path into the record.
func (it Item) adopt(path string) {
	if _, adopted := it.adopted[path]; !adopted {
		return
	}
	r := it.record
	r.Files[path], _ = it.fileRecord(path)
	// RaptorPack 3 made a folder for each skill, and removes it too.
	if folder := filepath.Dir(path); strings.HasPrefix(it.ID, "skills-") && !slices.Contains(r.Folders, folder) {
		r.Folders = append(r.Folders, folder)
		slices.Sort(r.Folders)
	}
}
