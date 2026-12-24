package setup

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

const itemJSON = "{\n  \"a\": 1,\n  \"hooks\": {\n    \"Stop\": [\n      {\"command\": \"theirs\"}\n    ]\n  }\n}\n"

func itemHook(event string, timeout int) jsonEntry {
	command := "'/r p' hook " + event
	return jsonEntry{Path: []string{"hooks", event}, Item: true,
		Value: map[string]any{"command": command, "timeout": timeout}, Mark: command}
}

type itemHome struct {
	t *testing.T
	paths.Paths
	lua, init, json string
}

func newItemHome(t *testing.T) itemHome {
	t.Helper()
	testenv.Home(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	return itemHome{t: t, Paths: p, lua: filepath.Join(p.LuaPlugin(), "init.lua"), init: p.RexInit(), json: filepath.Join(p.Home, ".claude", "settings.json")}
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

// takeOut does what uninstall does with an item.
func (h itemHome) takeOut(it Item) {
	h.t.Helper()
	it.changes, it.unavailable = nil, nil
	p, err := it.Plan()
	if err == nil {
		err = it.Apply(p)
	}
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h itemHome) remove() {
	h.t.Helper()
	h.takeOut(h.item())
}

// changes tells whether p changes a file.
func (p Plan) changes() bool {
	return slices.ContainsFunc(p, func(s step) bool { return s.changed })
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

// snapshot describes everything in the home folder and the record, but not our
// settings, nor the snapshots, nor the state folder itself and those above it,
// which stay.
func (h itemHome) snapshot() string {
	h.t.Helper()
	var b strings.Builder
	roots := []string{h.Home}
	if h.Moved() {
		roots = append(roots, h.State)
	}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if path == h.Config || path == h.Snap() {
				return fs.SkipDir
			}
			if strings.HasPrefix(h.State+"/", path+"/") {
				return nil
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
	if got := h.snapshot(); got != want {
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
			if err != nil || p.changes() {
				t.Errorf("a second plan has %v, %v", p, err)
			}
			info, err := os.Stat(h.Installed())
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("record: %v, %v", info, err)
			}

			h.state(Outdated, "another version", h.all("22")...)
			h.apply(h.all("22")...)
			h.remove()
			h.state(Absent, "", h.all("22")...)
			h.wantSnapshot(before)
			h.remove()
			h.wantSnapshot(before)
		})
	}
}

func TestItemLinkedFolder(t *testing.T) {
	h := newItemHome(t)
	editPut(t, filepath.Join(h.Home, "dot", "init.lua"), "a\n", 0o644)
	dir := filepath.Dir(h.init)
	h.link("../dot", dir)
	h.state(Unavailable, dir+" is a link to ../dot", h.all("1")...)

	// Also when the link comes after the installation.
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	h.apply(h.all("1")...)
	if err := os.Rename(dir, dir+"2"); err != nil {
		t.Fatal(err)
	}
	h.link("rex2", dir)
	before := h.snapshot()
	h.state(Unavailable, dir+" is a link to rex2", h.all("1")...)
	for _, it := range []Item{h.item(), h.item(h.all("1")...)} {
		if _, err := it.Plan(); err == nil || !strings.Contains(err.Error(), "behind a linked folder") {
			t.Errorf("plan: %v", err)
		}
	}
	h.wantSnapshot(before)
}

func TestItemLinkedFileKeepsEdits(t *testing.T) {
	h := newItemHome(t)
	target := filepath.Join(h.Home, "dot.json")
	editPut(t, target, itemJSON, 0o644)
	h.link(target, h.json)
	h.apply(h.all("1")...)
	h.edit(h.json, `"a": 1`, `"a": 2`)
	h.remove()
	if left, err := h.item().record.tidy(true); err != nil || left == nil || !strings.Contains(left.Error(), target) {
		t.Errorf("link left: %v, %v", left, err)
	}
	edited := strings.Replace(itemJSON, `"a": 1`, `"a": 2`, 1)
	editWant(t, h.json, edited, 0o644)
	editWant(t, target, itemJSON, 0o644)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	h.remove()
	editWant(t, h.json, edited, 0o644)
	editPut(t, target, edited, 0o644)
	h.remove()
	if got, err := os.Readlink(h.json); err != nil || got != target {
		t.Errorf("link %q, %v", got, err)
	}
}

func TestItemLinkIsPutBackWithCare(t *testing.T) {
	h := newItemHome(t)
	target := filepath.Join(h.Home, "dot.json")
	editPut(t, target, itemJSON, 0o644)
	h.link(target, h.json)
	h.apply(h.all("1")...)
	h.edit(h.json, `"a": 1`, `"a": 2`)
	h.remove()
	h.edit(h.json, `"a": 2`, `"a": 1`)

	stays := func(reason string) {
		t.Helper()
		left, err := h.item().record.tidy(true)
		if err != nil {
			t.Fatal(err)
		}
		runWantErr(t, left, reason)
		editWant(t, h.json, itemJSON, 0o644)
	}

	// Setup doesn't show the link, so it leaves it.
	other := wholeFile(filepath.Join(h.Home, "other"), []byte("x"))
	h.apply(other)
	editWant(t, h.json, itemJSON, 0o644)

	dir := filepath.Dir(h.json)
	if err := os.Rename(dir, dir+"2"); err != nil {
		t.Fatal(err)
	}
	h.link(dir+"2", dir)
	stays(dir + " is a link to " + dir + "2")
	if err := errors.Join(os.Remove(dir), os.Rename(dir+"2", dir)); err != nil {
		t.Fatal(err)
	}

	editPut(t, h.json+linkSuffix, "theirs", 0o644)
	stays(h.json + linkSuffix)
	editWant(t, h.json+linkSuffix, "theirs", 0o644)
	if err := os.Remove(h.json + linkSuffix); err != nil {
		t.Fatal(err)
	}
	h.remove()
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
	h.remove()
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
			h.state(Edited, "")
			h.wantSnapshot(edited)
			h.apply(h.all("1")...)
			test.edit(h)
			h.remove()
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
	h.remove()
	h.wantSnapshot(before)

	editPut(t, h.lua+backupSuffix, "older", 0o644)
	if _, err := h.item(h.all("1")...).Plan(); err == nil || !strings.Contains(err.Error(), "move") {
		t.Errorf("plan over a backup: %v", err)
	}
}

// The backup has the user's first file, so there is no place for a second one.
func TestItemEditedOverABackup(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.lua, "theirs", 0o644)
	h.apply(h.all("1")...)
	h.edit(h.lua, "lua", "my lua")
	if _, err := h.item(h.all("1")...).Plan(); err == nil || !strings.Contains(err.Error(), "can't be backed up") {
		t.Errorf("plan: %v", err)
	}
}

func TestItemLostRecord(t *testing.T) {
	h := newItemHome(t)
	h.apply(h.all("1")...)
	if err := os.Remove(h.Installed()); err != nil {
		t.Fatal(err)
	}
	h.state(Edited, "in installed.json", h.all("1")...)
	p, err := h.item(h.all("1")...).Plan()
	if err != nil || p.changes() {
		t.Errorf("plan %v, %v", p, err)
	}
	h.apply(h.all("1")...)
	h.remove()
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
	h.remove()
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
	before := h.snapshot()
	changes := append(h.all("1"), wholeFile(filepath.Join(h.Home, "new", strings.Repeat("x", 250)), []byte("x")))

	it := h.item(changes...)
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if err := it.Apply(p); err == nil {
		t.Fatal("the long name worked")
	}
	h.state(Current, "", h.all("1")...)
	h.state(Outdated, "lacks our part", changes...)
	h.remove()
	h.wantSnapshot(before)
}

func TestItemReadOnly(t *testing.T) {
	h := newItemHome(t)
	h.apply(h.all("1")...)
	if err := os.Chmod(h.init, 0o444); err != nil {
		t.Fatal(err)
	}
	before := h.snapshot()
	for _, it := range []Item{h.item(), h.item(h.all("2!")...)} {
		if _, err := it.Plan(); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("plan: %v", err)
		}
	}
	h.wantSnapshot(before)
}

// A Lua file can't go before the block that loads it.
func TestItemRemovesWholeFilesLast(t *testing.T) {
	h := newItemHome(t)
	first := filepath.Join(filepath.Dir(h.init), "a.lua")
	h.apply(wholeFile(first, []byte("a")), markedBlock(h.init, "--", "load"))
	p, err := h.item().Plan()
	if err != nil || len(p) != 2 || p[0].file.Path != h.init || p[1].file.Path != first {
		t.Errorf("plan %v, %v", p, err)
	}
}

// loading is an item whose block loads the other files.
func (h itemHome) loading(body string, others ...change) Item {
	h.t.Helper()
	it := h.item(append([]change{loaderBlock(h.init, body)}, others...)...)
	it.Title = "Test"
	return it
}

func TestItemLoader(t *testing.T) {
	h := newItemHome(t)
	lua := func(text string) change { return wholeFile(h.lua, []byte(text)) }
	run := func(it Item) string {
		t.Helper()
		var out strings.Builder
		err := install([]Item{it}, SetupOptions{Yes: true}, strings.NewReader(""), &out)
		runWant(t, out.String(), err)
		return out.String()
	}
	editPut(t, h.init, "first()\n", 0o600)
	run(h.loading("load", lua("1")))
	h.edit(h.init, "end\n", "end\nlast()\n")
	const installed = "first()\n-- raptorpack:begin\nload\n-- raptorpack:end\nlast()\n"
	editWant(t, h.init, installed, 0o600)

	// The block doesn't change, so init.lua isn't shown.
	old := crashPoint
	defer func() { crashPoint = old }()
	var during []string
	crashPoint = func() {
		if data, err := os.ReadFile(h.lua); err != nil || string(data) != "1" {
			return
		}
		data, err := os.ReadFile(h.init)
		if err != nil {
			t.Fatal(err)
		}
		during = append(during, string(data))
	}
	out := run(h.loading("load", lua("2")))
	crashPoint = old
	if strings.Contains(out, h.init) {
		t.Errorf("it shows %s:\n%s", h.init, out)
	}
	if len(during) == 0 || during[len(during)-1] != "first()\nlast()\n" {
		t.Errorf("init.lua was %q", during)
	}
	editWant(t, h.init, installed, 0o600)

	out = run(h.loading("load 2", lua("3")))
	if strings.Count(out, h.init) != 1 {
		t.Errorf("it doesn't show %s once:\n%s", h.init, out)
	}
	runWant(t, out, nil, "Change "+h.init+"\n- -- raptorpack:begin\n- load\n", "+ load 2\n")
	editWant(t, h.init, strings.Replace(installed, "load", "load 2", 1), 0o600)

	// When only the block changes, it is replaced in one step.
	p, err := h.loading("load 3", lua("3")).Plan()
	if err != nil || slices.ContainsFunc(p, func(s step) bool { return s.without != nil }) {
		t.Errorf("plan %v, %v", p, err)
	}
	h.remove()
	editWant(t, h.init, "first()\nlast()\n", 0o600)
}

func TestItemLoaderChangedAfterPlan(t *testing.T) {
	h := newItemHome(t)
	h.apply(loaderBlock(h.init, "load"), wholeFile(h.lua, []byte("1")))
	it := h.loading("load", wholeFile(h.lua, []byte("2")))
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	h.edit(h.init, "end\n", "end\nmine()\n")
	before := h.snapshot()
	if err := it.Apply(p); !errors.Is(err, ErrChanged) {
		t.Errorf("apply: %v", err)
	}
	h.wantSnapshot(before)
}

func TestItemLoaderReadOnly(t *testing.T) {
	h := newItemHome(t)
	h.apply(loaderBlock(h.init, "load"), wholeFile(h.lua, []byte("1")))
	if err := os.Chmod(h.init, 0o444); err != nil {
		t.Fatal(err)
	}
	if _, err := h.loading("load", wholeFile(h.lua, []byte("2"))).Plan(); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("plan: %v", err)
	}
}

// After a failure the block stays out, and an edit of it is in the backup.
func TestItemLoaderFailure(t *testing.T) {
	for _, edited := range []bool{false, true} {
		h := newItemHome(t)
		editPut(t, h.init, "theirs()\n", 0o644)
		h.apply(loaderBlock(h.init, "load"), wholeFile(h.lua, []byte("1")))
		if edited {
			h.edit(h.init, "load", "load, mine")
			if err := os.Remove(h.init + backupSuffix); err != nil { // else that one is enough
				t.Fatal(err)
			}
		}
		installed, err := os.ReadFile(h.init)
		if err != nil {
			t.Fatal(err)
		}
		lua := wholeFile(h.lua, []byte("2"))
		it := h.loading("load 2", lua, wholeFile(filepath.Join(h.Home, strings.Repeat("x", 250)), []byte("x")))
		p, err := it.Plan()
		if err != nil {
			t.Fatal(err)
		}
		if err := it.Apply(p); err == nil {
			t.Fatal("the long name worked")
		}
		editWant(t, h.init, "theirs()\n", 0o644)
		if edited {
			editWant(t, h.init+backupSuffix, string(installed), 0o644)
		}
		h.state(Outdated, "lacks our part", loaderBlock(h.init, "load 2"), lua)
		h.apply(loaderBlock(h.init, "load 2"), lua)
		h.remove()
		editWant(t, h.init, "theirs()\n", 0o644)
	}
}

// The user made init.lua a link since. Its target isn't written, so a file
// takes the link's place, and setup says so.
func TestItemLoaderInALinkedFile(t *testing.T) {
	h := newItemHome(t)
	h.apply(loaderBlock(h.init, "load"), wholeFile(h.lua, []byte("1")))
	target := filepath.Join(h.Home, "dot.lua")
	if err := os.Rename(h.init, target); err != nil {
		t.Fatal(err)
	}
	h.link(target, h.init)
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	err = install([]Item{h.loading("load", wholeFile(h.lua, []byte("2")))}, SetupOptions{Yes: true}, strings.NewReader(""), &out)
	runWant(t, out.String(), err, "Replace the link "+h.init+" to "+target+" by a file\n")
	editWant(t, target, string(data), 0o644)
	editWant(t, h.init, string(data), 0o644)
	if _, err := os.Readlink(h.init); err == nil {
		t.Error("the link is still there")
	}
	if got := h.item().record.Links[h.init].Target; got != target {
		t.Errorf("Links has %q", got)
	}
}

// An item before it may have changed the loader's file.
func TestItemLoaderAfterAnotherItem(t *testing.T) {
	h := newItemHome(t)
	h.apply(loaderBlock(h.init, "load"), wholeFile(h.lua, []byte("1")))
	const line = `require("extensions.rex-sidecar")`
	h.edit(h.init, "end\n", "end\n"+line+"\n")
	items, err := withRecord(h.Paths, []Item{
		{ID: "switch", Title: "Switch", changes: []change{{path: h.init, ours: ours{Off: []string{switchMarker + line}}}}},
		h.loading("load", wholeFile(h.lua, []byte("2"))),
	})
	if err != nil {
		t.Fatal(err)
	}
	var during string
	old := crashPoint
	defer func() { crashPoint = old }()
	crashPoint = func() {
		if data, err := os.ReadFile(h.lua); err == nil && string(data) == "1" {
			init, _ := os.ReadFile(h.init)
			during = string(init)
		}
	}
	var out strings.Builder
	err = install(items, SetupOptions{Yes: true}, strings.NewReader(""), &out)
	runWant(t, out.String(), err)
	if during != switchMarker+line+"\n" {
		t.Errorf("init.lua was %q", during)
	}
	editWant(t, h.init, "-- raptorpack:begin\nload\n-- raptorpack:end\n"+switchMarker+line+"\n", 0o644)
}

// Without its record, a change must not be made.
func TestItemRecordIsSavedFirst(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, "a", 0o644)
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		t.Fatal(err)
	}
	before := h.snapshot()
	it := h.item(h.all("1")...)
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(h.State, 0o500); err != nil {
		t.Fatal(err)
	}
	err = it.Apply(p)
	if err := os.Chmod(h.State, 0o700); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("apply: %v", err)
	}
	h.wantSnapshot(before)
}

func TestItemLostBackup(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.lua, "theirs", 0o644)
	h.apply(h.all("1")...)
	if err := os.Remove(h.lua + backupSuffix); err != nil {
		t.Fatal(err)
	}
	if _, err := h.item().Plan(); err == nil || !strings.Contains(err.Error(), "can't be put back") {
		t.Errorf("plan: %v", err)
	}
	editPut(t, h.lua, "theirs", 0o644)
	h.remove()
	editWant(t, h.lua, "theirs", 0o644)
	h.state(Absent, "", h.all("1")[1:]...)
}

func TestTakeLock(t *testing.T) {
	h := newItemHome(t)
	first, err := takeLock(h.Paths)
	if err != nil {
		t.Fatal(err)
	}
	before := h.snapshot()
	_, err = h.setup("", SetupOptions{Yes: true})
	runWantErr(t, err, "another setup, update or uninstall is running")
	_, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, "another setup, update or uninstall is running")
	h.wantSnapshot(before)
	if _, err := h.setup("", SetupOptions{DryRun: true}); err != nil {
		t.Error(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.setup("", SetupOptions{Yes: true}); err != nil {
		t.Error(err)
	}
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
	h.takeOut(items()[0])
	if s, reason := items()[1].State(); s != Current {
		t.Errorf("state %s, %s", s, reason)
	}
	editWant(t, h.json, "{\n  \"line\": \"b\"\n}\n", 0o644)
	h.takeOut(items()[1])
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

func (h itemHome) extensions() string { return filepath.Join(filepath.Dir(h.init), "extensions") }

// checkout makes the extensions folder a link to a checkout, which has a file and
// an empty folder with the names of ours.
func (h itemHome) checkout() string {
	h.t.Helper()
	checkout := filepath.Join(h.Home, "checkout")
	editPut(h.t, filepath.Join(checkout, "raptorpack", "config.lua"), "their config", 0o644)
	if err := os.Mkdir(filepath.Join(checkout, "raptorpack", "empty"), 0o755); err != nil {
		h.t.Fatal(err)
	}
	h.link("../../checkout", h.extensions())
	return checkout
}

// extension is an item with files in the extensions folder.
func (h itemHome) extension() Item {
	h.t.Helper()
	it := h.item(
		wholeFile(filepath.Join(h.extensions(), "raptorpack", "config.lua"), []byte("our config")),
		wholeFile(filepath.Join(h.extensions(), "raptorpack", "empty", "x.lua"), []byte("x")),
		markedBlock(h.init, "--", "load"),
	)
	it.Title, it.folder = "Extension", h.extensions()
	return it
}

func (h itemHome) installExtension() (string, error) {
	h.t.Helper()
	var out strings.Builder
	err := install([]Item{h.extension()}, SetupOptions{Yes: true}, strings.NewReader(""), &out)
	return out.String(), err
}

func (h itemHome) uninstallExtension() (string, error) {
	h.t.Helper()
	var out strings.Builder
	stop := func() error { return nil }
	err := uninstall([]Item{h.extension()}, h.Paths, UninstallOptions{Yes: true}, stop, strings.NewReader(""), &out)
	return out.String(), err
}

func (h itemHome) wantLink(path, target string) {
	h.t.Helper()
	if got, err := os.Readlink(path); err != nil || got != target {
		h.t.Errorf("%s leads to %q, %v; want %q", path, got, err, target)
	}
}

func TestFolderLink(t *testing.T) {
	for name, prepare := range map[string]func(h itemHome){
		"relative": func(h itemHome) { h.checkout() },
		"absolute, with a backup link beside it": func(h itemHome) {
			checkout := h.checkout()
			if err := os.Remove(h.extensions()); err != nil {
				h.t.Fatal(err)
			}
			h.link(checkout, h.extensions())
			h.link("../../older", h.extensions()+backupSuffix)
		},
		"dangling": func(h itemHome) { h.link("../../nowhere", h.extensions()) },
		"read-only checkout": func(h itemHome) {
			folder := filepath.Join(h.checkout(), "raptorpack")
			if err := os.Chmod(folder, 0o555); err != nil {
				h.t.Fatal(err)
			}
			h.t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			editPut(t, h.init, "theirs()\n", 0o644)
			prepare(h)
			target, err := os.Readlink(h.extensions())
			if err != nil {
				t.Fatal(err)
			}
			before := h.snapshot()
			if s, reason := h.extension().State(); s != Absent {
				t.Errorf("state %s, %s", s, reason)
			}
			if _, err := h.extension().Plan(); err != nil {
				t.Fatal(err)
			}
			h.wantSnapshot(before)

			out, err := h.installExtension()
			runWant(t, out, err, "Replace the link "+h.extensions()+" -> "+target+" with a folder\nCreate ")
			editWant(t, filepath.Join(h.extensions(), "raptorpack", "config.lua"), "our config", 0o644)
			if info, err := os.Lstat(h.extensions()); err != nil || !info.IsDir() {
				t.Errorf("the link is still there: %v, %v", info, err)
			}
			installed := h.snapshot()
			out, err = h.installExtension()
			runWant(t, out, err, "Nothing to change.")
			h.wantSnapshot(installed)

			out, err = h.uninstallExtension()
			runWant(t, out, err, "Put back the link "+h.extensions()+" -> "+target)
			h.wantSnapshot(before)
		})
	}
}

func TestFolderLinkChangedMeanwhile(t *testing.T) {
	h := newItemHome(t)
	h.checkout()
	it := h.extension()
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(h.extensions()); err != nil {
		t.Fatal(err)
	}
	h.link("../../other", h.extensions())
	before := h.snapshot()
	if err := it.Apply(p); !errors.Is(err, ErrChanged) {
		t.Errorf("got %v", err)
	}
	h.wantSnapshot(before)
}

// The last check is just before the link is removed.
func TestFolderLinkChangedAtTheLastMoment(t *testing.T) {
	h := newItemHome(t)
	h.checkout()
	it := h.extension()
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	old := crashPoint
	defer func() { crashPoint = old }()
	n := 0
	crashPoint = func() {
		if n++; n == 2 { // the record is saved, and the new folder is about to be made
			if err := os.Remove(h.extensions()); err != nil {
				t.Fatal(err)
			}
			h.link("../../other", h.extensions())
		}
	}
	if err := it.Apply(p); !errors.Is(err, ErrChanged) {
		t.Errorf("got %v", err)
	}
	h.wantLink(h.extensions(), "../../other")
	if _, err := os.Lstat(h.Installed()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the record is left: %v", err)
	}
	editWantNames(t, h.extensions(), "extensions")
}

func TestFolderLinkSomethingInTheWay(t *testing.T) {
	h := newItemHome(t)
	h.checkout()
	editPut(t, filepath.Join(h.extensions()+folderSuffix, "theirs"), "x", 0o644)
	before := h.snapshot()
	_, err := h.installExtension()
	runWantErr(t, err, h.extensions()+folderSuffix+" is in the way")
	h.wantSnapshot(before)
}

func TestFolderLinkBehindAnotherLink(t *testing.T) {
	h := newItemHome(t)
	h.checkout()
	rex := filepath.Dir(h.extensions())
	if err := os.Rename(rex, rex+"2"); err != nil {
		t.Fatal(err)
	}
	h.link("rex2", rex)
	before := h.snapshot()
	if s, reason := h.extension().State(); s != Unavailable || !strings.Contains(reason, rex+" is a link to rex2") {
		t.Errorf("state %s, %s", s, reason)
	}
	h.wantSnapshot(before)
}

// The user put the link back by hand, or to somewhere else.
func TestFolderLinkMadeAgain(t *testing.T) {
	for _, target := range []string{"../../checkout", "../../checkout/."} {
		h := newItemHome(t)
		h.checkout()
		if out, err := h.installExtension(); err != nil {
			t.Fatal(out, err)
		}
		if err := os.RemoveAll(h.extensions()); err != nil {
			t.Fatal(err)
		}
		h.link(target, h.extensions())
		linked := h.snapshot()
		out, err := h.uninstallExtension()
		if target == "../../checkout" {
			runWant(t, out, err)
		} else {
			runWantErr(t, err, "still installed")
			h.wantSnapshot(linked)
			out, err = h.installExtension()
			runWant(t, out, err, "Replace the link "+h.extensions()+" -> "+target)
			out, err = h.uninstallExtension()
			runWant(t, out, err)
		}
		h.wantLink(h.extensions(), target)
		editWant(t, h.extensions()+"/raptorpack/config.lua", "their config", 0o644)
		if _, err := os.Stat(h.extensions() + "/raptorpack/empty"); err != nil {
			t.Error(err)
		}
		if _, err := os.Lstat(h.Installed()); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the record is left: %v", err)
		}
	}
}

// A failure after the link was replaced can't lose where it led to.
func TestFolderLinkFailureAfterIt(t *testing.T) {
	h := newItemHome(t)
	h.checkout()
	before := h.snapshot()
	it := h.extension()
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	old := crashPoint
	defer func() { crashPoint = old }()
	theirs := filepath.Join(h.extensions(), "raptorpack")
	n := 0
	crashPoint = func() {
		if n++; n == 5 { // the first file is about to get its name
			if err := errors.Join(os.RemoveAll(theirs), os.WriteFile(theirs, nil, 0o600)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := it.Apply(p); err == nil {
		t.Fatal("no error")
	}
	crashPoint = old
	if got := h.item().record.Replaced[h.extensions()]; got != "../../checkout" {
		t.Errorf("Replaced has %q", got)
	}
	if err := os.Remove(theirs); err != nil {
		t.Fatal(err)
	}
	out, err := h.uninstallExtension()
	runWant(t, out, err)
	h.wantSnapshot(before)
}

func TestRecordOfAnOlderVersion(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.Installed(), `{"Files":{"/x":{"Created":true,"Items":{"a":{"Sums":["1"]}}}},"Links":{"/y":{"Target":"z","Sum":"2"}},"Folders":["/f"]}`, 0o600)
	r := h.item().record
	if r.Files["/x"].Items["a"].Sums[0] != "1" || r.Links["/y"].Target != "z" || len(r.Folders) != 1 || r.Replaced == nil {
		t.Errorf("record %+v", r)
	}
	if err := r.save(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(h.Installed()); err != nil || strings.Contains(string(data), "Replaced") {
		t.Errorf("record %s, %v", data, err)
	}
}
