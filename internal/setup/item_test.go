package setup

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

const itemJSON = "{\n  \"a\": 1,\n  \"hooks\": {\n    \"Stop\": [\n      {\"command\": \"theirs\"}\n    ]\n  }\n}\n"

func itemHook(event string, timeout int) jsonEntry {
	return jsonEntry{Path: []string{"hooks", event}, Item: true,
		Value: map[string]any{"command": "'/r p' hook " + event, "timeout": timeout}}
}

type itemHome struct {
	t *testing.T
	paths.Paths
	lua, init, json string
}

func newItemHome(t *testing.T) itemHome {
	t.Helper()
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	return itemHome{t: t, Paths: p, lua: p.RexPlugin(), init: p.RexInit(), json: filepath.Join(p.Home, ".claude", "settings.json")}
}

// item reads installed.json again each time, as a new process would.
func (h itemHome) item(changes ...change) Item {
	h.t.Helper()
	items, err := withRecord(h.Paths, []Item{{ID: "test", changes: changes}})
	if err != nil {
		h.t.Fatal(err)
	}
	return items[0]
}

func (h itemHome) all(version string) []change {
	return []change{
		wholeFile(h.lua, []byte("lua "+version)),
		markedBlock(h.init, "--", "load "+version),
		jsonEntries(h.json, itemHook("Stop", 10*len(version)), itemHook("Start", 1)),
	}
}

func (h itemHome) apply(changes ...change) {
	h.t.Helper()
	it := h.item(changes...)
	p, err := it.Plan()
	if err != nil {
		h.t.Fatal(err)
	}
	if err := it.Apply(p); err != nil {
		h.t.Fatal(err)
	}
	h.state(Current, "", changes...)
}

func (h itemHome) state(want State, reason string, changes ...change) {
	h.t.Helper()
	if got, why := h.item(changes...).State(); got != want || !strings.Contains(why, reason) {
		h.t.Errorf("state %s (%s), want %s (%s)", got, why, want, reason)
	}
}

func (h itemHome) remove(edited bool) {
	h.t.Helper()
	if err := h.item().Remove(edited); err != nil {
		h.t.Fatal(err)
	}
}

func (h itemHome) edit(path, old, new string) {
	h.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), old) {
		h.t.Fatalf("no %q in %q, %v", old, data, err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, new, 1)), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// snapshot describes everything in the home folder and the record.
func (h itemHome) snapshot() string {
	h.t.Helper()
	var b strings.Builder
	for _, root := range []string{h.Home, h.State} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			text := ""
			if d.Type() == fs.ModeSymlink {
				text, err = os.Readlink(path)
			} else if !d.IsDir() {
				var data []byte
				data, err = os.ReadFile(path)
				text = string(data)
			}
			b.WriteString(path + " " + info.Mode().String() + " " + text + "\n")
			return err
		})
		if err != nil {
			h.t.Fatal(err)
		}
	}
	return b.String()
}

func (h itemHome) wantSnapshot(want string) {
	h.t.Helper()
	// The state folder stays, so only compare what is in it.
	got := strings.Replace(h.snapshot(), h.State+" drwx------ \n", "", 1)
	if want = strings.Replace(want, h.State+" drwx------ \n", "", 1); got != want {
		h.t.Errorf("now:\n%s\nwant:\n%s", got, want)
	}
}

func (h itemHome) link(target, path string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		h.t.Fatal(err)
	}
}

func TestItemInstallUpdateRemove(t *testing.T) {
	for name, setup := range map[string]func(h itemHome){
		"empty home": func(itemHome) {},
		"files in use": func(h itemHome) {
			editPut(t, h.init, "theirs()", 0o600)
			editPut(t, h.json, itemJSON, 0o640)
		},
		"an older backup": func(h itemHome) {
			editPut(t, h.init, "theirs()\n", 0o644)
			editPut(t, h.init+backupSuffix, "older", 0o644)
		},
		"empty files": func(h itemHome) {
			editPut(t, h.init, "", 0o644)
			editPut(t, h.json, "{}", 0o644)
		},
		"linked files": func(h itemHome) {
			editPut(t, filepath.Join(h.Home, "dot", "init.lua"), "theirs()\n", 0o444)
			editPut(t, filepath.Join(h.Home, "dot", "settings.json"), itemJSON, 0o644)
			h.link("../../dot/init.lua", h.init)
			h.link(filepath.Join(h.Home, "dot", "settings.json"), h.json)
			h.link("missing", h.lua)
		},
		"linked folders": func(h itemHome) {
			editPut(t, filepath.Join(h.Home, "dot", "rex", "init.lua"), "theirs()\n", 0o644)
			editPut(t, filepath.Join(h.Home, "dot", "rex", "sub", "other.lua"), "other", 0o644)
			editPut(t, filepath.Join(h.Home, "dot", "claude", "other.json"), "{}", 0o644)
			h.link("../dot/rex", filepath.Dir(h.init))
			h.link("dot/claude", filepath.Dir(h.json))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			h.t = t
			setup(h)
			before := h.snapshot()
			h.state(Absent, "", h.all("1")...)

			h.apply(h.all("1")...)
			installed := h.snapshot()
			h.apply(h.all("1")...)
			h.wantSnapshot(installed)
			p, err := h.item(h.all("1")...).Plan()
			if err != nil || len(p.Files)+len(p.Links) > 0 {
				t.Errorf("a second plan has %v, %v", p, err)
			}
			info, err := os.Stat(h.Installed())
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("record: %v, %v", info, err)
			}

			h.state(Outdated, "another version", h.all("22")...)
			h.apply(h.all("22")...)
			h.remove(false)
			h.state(Absent, "", h.all("22")...)
			h.wantSnapshot(before)
			h.remove(false)
			h.wantSnapshot(before)
		})
	}
}

func TestItemLinkedFolderKeepsItsContent(t *testing.T) {
	h := newItemHome(t)
	editPut(t, filepath.Join(h.Home, "dot", "init.lua"), "a\n", 0o644)
	editPut(t, filepath.Join(h.Home, "dot", "sub", "other.lua"), "other", 0o644)
	dir := filepath.Dir(h.init)
	h.link("../dot", dir)
	it := h.item(h.all("1")[:2]...)
	p, err := it.Plan()
	if err != nil || len(p.Links) != 2 || p.Links[0].Path != dir || p.Links[0].Target != "../dot" || p.Links[1].Path != h.init {
		t.Fatalf("links %+v, %v", p.Links, err)
	}
	if len(p.Files) != 2 || p.Files[0].Before != nil || string(p.Files[0].After) != "lua 1" || string(p.Files[1].Before) != "a\n" {
		t.Errorf("files %q", p.Files)
	}
	h.apply(h.all("1")[:2]...)
	editWant(t, filepath.Join(h.Home, "dot", "init.lua"), "a\n", 0o644)
	if data, err := os.ReadFile(filepath.Join(dir, "sub", "other.lua")); err != nil || string(data) != "other" {
		t.Errorf("other.lua: %q, %v", data, err)
	}

	added := filepath.Join(dir, "new.lua")
	editPut(t, added, "new", 0o644)
	if err := h.item().Remove(false); err == nil || !strings.Contains(err.Error(), added) {
		t.Errorf("remove: %v", err)
	}
	h.state(Absent, "", h.all("1")[:2]...)
	// Another item isn't bothered by the link that is left.
	h.apply(h.all("1")[2])
	if err := os.Rename(added, filepath.Join(h.Home, "dot", "new.lua")); err != nil {
		t.Fatal(err)
	}
	h.remove(false)
	if target, err := os.Readlink(dir); err != nil || target != "../dot" {
		t.Errorf("link %q, %v", target, err)
	}
}

func TestItemLinkedFileKeepsEdits(t *testing.T) {
	h := newItemHome(t)
	target := filepath.Join(h.Home, "dot.json")
	editPut(t, target, itemJSON, 0o644)
	h.link(target, h.json)
	h.apply(h.all("1")...)
	h.edit(h.json, `"a": 1`, `"a": 2`)
	if err := h.item().Remove(false); err == nil || !strings.Contains(err.Error(), target) {
		t.Errorf("remove: %v", err)
	}
	edited := strings.Replace(itemJSON, `"a": 1`, `"a": 2`, 1)
	editWant(t, h.json, edited, 0o644)
	editWant(t, target, itemJSON, 0o644)
	editPut(t, target, edited, 0o644)
	h.remove(false)
	if got, err := os.Readlink(h.json); err != nil || got != target {
		t.Errorf("link %q, %v", got, err)
	}
}

func TestItemUnrelatedEditsStayCurrent(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, "a\n", 0o644)
	editPut(t, h.json, itemJSON, 0o644)
	h.apply(h.all("1")...)
	h.edit(h.init, "a\n", "b\nc\n")
	h.edit(h.json, `"a": 1`, `"a": 2, "b": [3]`)
	h.state(Current, "", h.all("1")...)
	h.remove(false)
	editWant(t, h.init, "b\nc\n", 0o644)
	editWant(t, h.json, strings.Replace(itemJSON, `"a": 1`, `"a": 2, "b": [3]`, 1), 0o644)
	// The first content is only in the backup now.
	editWant(t, h.init+backupSuffix, "a\n", 0o644)
}

func TestItemEdited(t *testing.T) {
	for name, test := range map[string]struct {
		edit   func(h itemHome)
		reason string
	}{
		"file":         {func(h itemHome) { h.edit(h.lua, "lua", "my lua") }, "was changed"},
		"block":        {func(h itemHome) { h.edit(h.init, "load 1", "load 1, mine") }, "was changed"},
		"entry":        {func(h itemHome) { h.edit(h.json, `"timeout": 10`, `"timeout": 99`) }, "another hooks.Stop"},
		"entry's text": {func(h itemHome) { h.edit(h.json, "hook Stop", "hook Stop --x") }, "some of our entries"},
		"longer text":  {func(h itemHome) { h.edit(h.json, "hook Start\"", "hook Start --x\"") }, "another hooks.Start"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			h.t = t
			before := h.snapshot()
			h.apply(h.all("1")...)
			test.edit(h)
			if name == "entry's text" {
				h.edit(h.json, "'/r p' hook Stop --x", "echo")
			}
			h.state(Edited, test.reason, h.all("1")...)

			edited := h.snapshot()
			if err := h.item().Remove(false); !errors.Is(err, ErrEdited) {
				t.Errorf("remove: %v", err)
			}
			h.wantSnapshot(edited)
			h.apply(h.all("1")...)
			test.edit(h)
			h.remove(true)
			h.state(Absent, "", h.all("1")...)
			if got := h.snapshot(); name == "block" && !strings.HasPrefix(got, before) {
				t.Errorf("left:\n%s", got)
			}
		})
	}
}

func TestItemSomeoneElsesFile(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.lua, "theirs", 0o644)
	before := h.snapshot()
	h.state(Edited, "isn't in installed.json", h.all("1")...)
	h.apply(h.all("1")...)
	h.remove(false)
	h.wantSnapshot(before)

	editPut(t, h.lua+backupSuffix, "older", 0o644)
	if _, err := h.item(h.all("1")...).Plan(); err == nil || !strings.Contains(err.Error(), "move") {
		t.Errorf("plan over a backup: %v", err)
	}
}

func TestItemLostRecord(t *testing.T) {
	h := newItemHome(t)
	h.apply(h.all("1")...)
	if err := os.Remove(h.Installed()); err != nil {
		t.Fatal(err)
	}
	h.state(Outdated, "in installed.json", h.all("1")...)
	p, err := h.item(h.all("1")...).Plan()
	if err != nil || len(p.Files) > 0 {
		t.Errorf("plan %v, %v", p.Files, err)
	}
	h.apply(h.all("1")...)
	h.remove(false)
	h.state(Absent, "", h.all("1")...)

	editPut(t, h.Installed(), "{", 0o600)
	if _, err := withRecord(h.Paths, nil); err == nil {
		t.Error("a broken record is no error")
	}
}

func TestItemMovedFile(t *testing.T) {
	h := newItemHome(t)
	before := h.snapshot()
	h.apply(h.all("1")...)
	moved := jsonEntries(filepath.Join(h.Home, "other", "settings.json"), itemHook("Stop", 1))
	h.state(Outdated, "", h.all("1")[0], moved)
	h.apply(h.all("1")[0], moved)
	for _, path := range []string{h.init, h.json} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is left: %v", path, err)
		}
	}
	h.remove(false)
	h.wantSnapshot(before)
}

func TestItemUnavailable(t *testing.T) {
	h := newItemHome(t)
	it := h.item(h.all("1")...)
	it.unavailable = func() string { return "too old" }
	if s, reason := it.State(); s != Unavailable || reason != "too old" {
		t.Errorf("state %s, %s", s, reason)
	}
	if _, err := it.Plan(); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Errorf("plan: %v", err)
	}
	editPut(t, h.json, "{ // comment\n}", 0o644)
	h.state(Unavailable, "plain JSON", h.all("1")...)
}

func TestItemChangedAfterPlan(t *testing.T) {
	for name, change := range map[string]func(h itemHome){
		"content": func(h itemHome) { editPut(t, h.json, "{}", 0o644) },
		"link": func(h itemHome) {
			if err := os.Remove(h.init); err != nil {
				t.Fatal(err)
			}
			h.link("other.lua", h.init)
		},
		"link's target": func(h itemHome) { editPut(t, filepath.Join(filepath.Dir(h.init), "real.lua"), "b", 0o644) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			h.t = t
			editPut(t, filepath.Join(filepath.Dir(h.init), "real.lua"), "a", 0o644)
			editPut(t, filepath.Join(filepath.Dir(h.init), "other.lua"), "a", 0o644)
			h.link("real.lua", h.init)
			it := h.item(h.all("1")...)
			p, err := it.Plan()
			if err != nil {
				t.Fatal(err)
			}
			change(h)
			before := h.snapshot()
			if err := it.Apply(p); !errors.Is(err, ErrChanged) {
				t.Errorf("apply: %v", err)
			}
			h.wantSnapshot(before)
		})
	}
}

func TestItemFailureMidway(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, "a", 0o644)
	dot := filepath.Join(h.Home, "dot")
	editPut(t, filepath.Join(dot, "keep"), "", 0o644)
	// The link is replaced before the file can't be written in locked.
	locked := filepath.Join(h.Home, "linked", "locked")
	h.link("dot", filepath.Dir(locked))
	before := h.snapshot()
	changes := append(h.all("1"), wholeFile(filepath.Join(locked, strings.Repeat("x", 250)), []byte("x")))

	it := h.item(changes...)
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if err := it.Apply(p); err == nil {
		t.Fatal("the long name worked")
	}
	if target, err := os.Readlink(filepath.Dir(locked)); err != nil || target != "dot" {
		t.Errorf("link %q, %v", target, err)
	}
	h.state(Current, "", h.all("1")...)
	h.state(Outdated, "lacks our part", changes...)
	h.remove(false)
	h.wantSnapshot(before)
}

// A crash leaves the record that was saved before the write.
func TestItemCrashBeforeWrite(t *testing.T) {
	h := newItemHome(t)
	editPut(t, filepath.Join(h.Home, "dot.lua"), "a", 0o644)
	h.link(filepath.Join(h.Home, "dot.lua"), h.init)
	before := h.snapshot()
	changes := h.all("1")
	it := h.item(changes...)
	for _, c := range changes {
		_, links, err := look(h.Home, c.path)
		if err != nil {
			t.Fatal(err)
		}
		it.record.expect(c.path, links)
		it.record.Files[c.path] = fileRecord{Created: c.path != h.init, Items: map[string]ours{"test": c.ours}}
	}
	if err := it.record.save(); err != nil {
		t.Fatal(err)
	}
	h.state(Absent, "", changes...)
	h.remove(false)
	h.wantSnapshot(before)
}

func TestItemsShareAFile(t *testing.T) {
	h := newItemHome(t)
	before := h.snapshot()
	items := func() []Item {
		items, err := withRecord(h.Paths, []Item{
			{ID: "a", changes: []change{jsonEntries(h.json, itemHook("Stop", 1))}},
			{ID: "b", changes: []change{jsonEntries(h.json, jsonEntry{Path: []string{"line"}, Value: "b"})}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	for _, it := range items() {
		p, err := it.Plan()
		if err != nil {
			t.Fatal(err)
		}
		if err := it.Apply(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := items()[0].Remove(false); err != nil {
		t.Fatal(err)
	}
	if s, reason := items()[1].State(); s != Current {
		t.Errorf("state %s, %s", s, reason)
	}
	editWant(t, h.json, "{\n  \"line\": \"b\"\n}\n", 0o644)
	if err := items()[1].Remove(false); err != nil {
		t.Fatal(err)
	}
	h.wantSnapshot(before)
}

func TestEnv(t *testing.T) {
	h := newItemHome(t)
	env := NewEnv(h.Paths, "/r p")
	if _, err := Items(env); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Version("agent"); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("missing program: %v", err)
	}
	stub := "#!/bin/sh\n[ \"$1\" = --version ] && echo 'agent 1.2'\n"
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "agent"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := env.Version("agent"); err != nil || got != "agent 1.2" {
		t.Errorf("version %q, %v", got, err)
	}
}
