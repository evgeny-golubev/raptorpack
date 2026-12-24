package setup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// linkHome is a home folder with an item that is a link to a checkout, or the
// same files as the checkout has.
type linkHome struct {
	itemHome
	path, target string
	out          string
}

func newLinkHome(t *testing.T) *linkHome {
	t.Helper()
	h := &linkHome{itemHome: newItemHome(t)}
	h.path, h.target = filepath.Join(h.extensions(), "raptorpack"), filepath.Join(h.Home, "dev", "lua")
	for path, data := range h.files() {
		editPut(t, filepath.Join(h.target, path), data, 0o644)
	}
	editPut(t, filepath.Join(h.target, "theirs"), "theirs", 0o644)
	return h
}

func (h *linkHome) files() map[string]string {
	return map[string]string{"config.lua": "config", "sub/x.lua": "x"}
}

func (h *linkHome) asLink() change {
	c := managedLink(h.path, h.target)
	c.overLink, c.overFiles = true, true
	return c
}

func (h *linkHome) asFiles() []change {
	return []change{
		wholeFile(filepath.Join(h.path, "config.lua"), []byte(h.files()["config.lua"])),
		wholeFile(filepath.Join(h.path, "sub", "x.lua"), []byte(h.files()["sub/x.lua"])),
	}
}

func (h *linkHome) items(changes ...change) []Item {
	h.t.Helper()
	it := h.item(changes...)
	it.Title, it.folder = "Test", h.extensions()
	return []Item{it}
}

func (h *linkHome) setup(changes ...change) error {
	h.t.Helper()
	var out strings.Builder
	err := install(h.items(changes...), SetupOptions{Yes: true}, strings.NewReader(""), &out)
	h.out = out.String()
	return err
}

func (h *linkHome) uninstall(answers string) error {
	h.t.Helper()
	var err error
	h.out, err = h.runUninstall(h.items(h.asLink()), answers, answers == "")
	return err
}

func (h *linkHome) want(err error, parts ...string) {
	h.t.Helper()
	runWant(h.t, h.out, err, parts...)
}

func (h *linkHome) relink(target string) {
	h.t.Helper()
	if err := os.RemoveAll(h.path); err != nil {
		h.t.Fatal(err)
	}
	h.link(target, h.path)
}

func (h *linkHome) wantNoRecord() {
	h.t.Helper()
	if data, err := os.ReadFile(h.Installed()); !errors.Is(err, fs.ErrNotExist) {
		h.t.Errorf("the record is left: %s, %v", data, err)
	}
}

func TestLink(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(h *linkHome)
		files   bool // the item's files are there first
		show    string
		back    string
	}{
		"empty place": {show: "Create the link PATH -> TARGET\n"},
		"older link": {
			prepare: func(h *linkHome) { h.link("../../older", h.path) },
			show:    "Replace the link PATH -> ../../older by a link to TARGET\n",
			back:    "Put back the link PATH -> ../../older\n",
		},
		"own files": {files: true, show: "Replace the folder PATH by a link to TARGET\n"},
		"own files in a linked folder": {
			prepare: func(h *linkHome) { h.checkout() },
			files:   true,
			show:    "Replace the folder PATH by a link to TARGET\n",
		},
		"linked folder": {
			prepare: func(h *linkHome) { h.checkout() },
			show:    "with a folder\nCreate the link PATH -> TARGET\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newLinkHome(t)
			if c.prepare != nil {
				c.prepare(h)
			}
			before := h.snapshot()
			text := strings.NewReplacer("PATH", h.path, "TARGET", h.target)
			if c.files {
				h.want(h.setup(h.asFiles()...))
			}
			h.want(h.setup(h.asLink()), text.Replace(c.show))
			h.wantLink(h.path, h.target)
			linked := h.snapshot()
			h.want(h.setup(h.asLink()), "Nothing to change.")
			h.wantSnapshot(linked)

			h.want(h.setup(h.asFiles()...), text.Replace("Delete the link PATH -> TARGET\nCreate "))
			if info, err := os.Lstat(h.path); err != nil || !info.IsDir() {
				t.Errorf("no folder: %v, %v", info, err)
			}
			editWant(t, filepath.Join(h.path, "config.lua"), "config", 0o644)
			h.state(Current, "", h.asFiles()...)

			h.want(h.setup(h.asLink()), text.Replace("Replace the folder PATH by a link to TARGET\n"))
			h.wantSnapshot(linked)
			h.want(h.uninstall(""), text.Replace("Delete the link PATH -> TARGET\n"), text.Replace(c.back))
			h.wantSnapshot(before)
			h.wantNoRecord()

			h.want(h.setup(h.asLink()))
			h.want(h.setup(h.asFiles()...))
			h.want(h.uninstall(""))
			h.wantSnapshot(before)
			h.wantNoRecord()
		})
	}
}

func TestLinkMoves(t *testing.T) {
	h := newLinkHome(t)
	h.link("../../older", h.path)
	before := h.snapshot()
	h.want(h.setup(h.asLink()))
	h.target += "2"
	h.state(Outdated, "is a link to ", h.asLink())
	h.want(h.setup(h.asLink()))
	h.wantLink(h.path, h.target)
	h.want(h.uninstall(""))
	h.wantSnapshot(before)
}

func TestLinkUnavailable(t *testing.T) {
	put := func(name string) func(h *linkHome) {
		return func(h *linkHome) { editPut(h.t, filepath.Join(h.path, name), "mine", 0o644) }
	}
	files := func(more func(h *linkHome)) func(h *linkHome) {
		return func(h *linkHome) {
			h.want(h.setup(h.asFiles()...))
			more(h)
		}
	}
	for name, c := range map[string]struct {
		prepare   func(h *linkHome)
		reason    string
		overLink  bool
		overFiles bool
	}{
		"file":           {put(""), "raptorpack is there already", true, true},
		"foreign folder": {put("x"), "raptorpack isn't RaptorPack's", true, true},
		"empty folder": {func(h *linkHome) {
			if err := os.MkdirAll(h.path, 0o755); err != nil {
				h.t.Fatal(err)
			}
		}, "raptorpack isn't RaptorPack's", true, true},
		"a file beside ours": {files(put("sub/mine")), "sub/mine isn't RaptorPack's", true, true},
		"a link beside ours": {files(func(h *linkHome) { h.link("config.lua", filepath.Join(h.path, "mine")) }), "/mine isn't RaptorPack's", true, true},
		"files not allowed":  {files(func(*linkHome) {}), "raptorpack is there already", true, false},
		"link not allowed":   {func(h *linkHome) { h.link("older", h.path) }, "raptorpack is a link to older", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newLinkHome(t)
			c.prepare(h)
			before := h.snapshot()
			link := managedLink(h.path, h.target)
			link.overLink, link.overFiles = c.overLink, c.overFiles
			h.state(Unavailable, c.reason, link)
			if _, err := h.item(link).Plan(); err == nil {
				t.Error("it has a plan")
			}
			h.want(h.setup(link))
			h.wantSnapshot(before)
		})
	}
}

// A file that comes into our folder after the plan keeps all of it.
func TestLinkFolderChangedMeanwhile(t *testing.T) {
	h := newLinkHome(t)
	h.want(h.setup(h.asFiles()...))
	it := h.items(h.asLink())[0]
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	editPut(t, filepath.Join(h.path, "mine"), "mine", 0o644)
	before := h.snapshot()
	runWantErr(t, it.Apply(p), "mine isn't RaptorPack's")
	h.wantSnapshot(before)
}

func TestLinkUserChanged(t *testing.T) {
	for _, older := range []bool{false, true} {
		h := newLinkHome(t)
		if older {
			h.link("../../older", h.path)
		}
		h.want(h.setup(h.asLink()))
		h.relink("../../mine")
		changed := h.snapshot()
		for _, changes := range [][]change{{h.asLink()}, h.asFiles()} {
			h.state(Edited, h.path+" was changed and is a link to ../../mine", changes...)
			h.want(h.setup(changes...), "is left alone", "delete that link", nothingElse)
			var out strings.Builder
			err := install(h.items(changes...), SetupOptions{Only: []string{"test"}}, strings.NewReader("y\ny\n"), &out)
			runWant(t, out.String(), err, "is left alone")
			h.wantSnapshot(changed)
		}
		runWantErr(t, h.uninstall(""), "still installed: Test")
		h.wantSnapshot(changed)

		// With a yes, only the list forgets it.
		h.want(h.uninstall("y\n"), "Leave "+h.path+" as it is\n! It leads to ../../mine")
		h.wantLink(h.path, "../../mine")
		h.wantNoRecord()
	}
}

// The last check is just before the link is removed.
func TestLinkChangedAtTheLastMoment(t *testing.T) {
	for _, removes := range []bool{false, true} {
		h := newLinkHome(t)
		h.link("../../older", h.path)
		it := h.items(h.asLink())[0]
		last := 2 // the record is saved, and the link is about to be removed
		if removes {
			h.want(h.setup(h.asLink()))
			it = h.items(h.asLink())[0].asRemoval()
		}
		p, err := it.Plan()
		if err != nil {
			t.Fatal(err)
		}
		old := crashPoint
		n := 0
		crashPoint = func() {
			if n++; n == last {
				h.relink("../../mine")
			}
		}
		err = it.Apply(p)
		crashPoint = old
		if !errors.Is(err, ErrChanged) {
			t.Errorf("got %v", err)
		}
		h.wantLink(h.path, "../../mine")
		if !removes {
			h.wantNoRecord()
		}
	}
}

func TestLinkUserRemoved(t *testing.T) {
	h := newLinkHome(t)
	h.link("../../older", h.path)
	before := h.snapshot()
	h.want(h.setup(h.asLink()))
	if err := os.Remove(h.path); err != nil {
		t.Fatal(err)
	}
	h.state(Absent, "", h.asLink())
	h.want(h.setup(h.asLink()), "Create the link ")
	h.wantLink(h.path, h.target)
	h.want(h.uninstall(""))
	h.wantSnapshot(before)
}

// The user's own link to the same place is as good as ours, and stays theirs.
func TestLinkUserMadeTheSame(t *testing.T) {
	h := newLinkHome(t)
	h.link(h.target, h.path)
	before := h.snapshot()
	block := markedBlock(h.init, "--", "load")
	h.state(Current, "", h.asLink())
	h.want(h.setup(h.asLink(), block))
	h.state(Current, "", h.asLink(), block)
	h.want(h.uninstall(""))
	h.wantSnapshot(before)
}

// The checkout has the same files as ours, and one can't even read it.
func TestLinkTargetIsNotRead(t *testing.T) {
	h := newLinkHome(t)
	inside := func() string {
		_, after, _ := strings.Cut(h.snapshot(), "\n"+h.target+" ")
		return after
	}
	before := h.snapshot()
	checkout := inside()
	locked := func(do func() error, parts ...string) {
		t.Helper()
		if err := os.Chmod(h.target, 0); err != nil {
			t.Fatal(err)
		}
		err := do()
		if err := os.Chmod(h.target, 0o755); err != nil {
			t.Fatal(err)
		}
		h.want(err, parts...)
		if now := inside(); now != checkout {
			t.Errorf("the checkout changed:\n%s", now)
		}
	}
	t.Cleanup(func() { _ = os.Chmod(h.target, 0o755) })
	locked(func() error { return h.setup(h.asLink()) })
	locked(func() error { return h.setup(h.asFiles()...) })
	locked(func() error { return h.setup(h.asLink()) })
	locked(func() error { return h.setup(h.asLink()) }, "Nothing to change.")
	locked(func() error { return h.uninstall("") })
	h.wantSnapshot(before)
}

func TestLinkOverFilesWithAFinderFile(t *testing.T) {
	h := newLinkHome(t)
	before := h.snapshot()
	h.want(h.setup(h.asFiles()...))
	editPut(t, filepath.Join(h.path, finderFile), "x", 0o644)
	h.want(h.setup(h.asLink()))
	h.wantLink(h.path, h.target)
	h.want(h.uninstall(""))
	h.wantSnapshot(before)
}

func TestManagedLinkToItself(t *testing.T) {
	h := newItemHome(t)
	path := filepath.Join(h.Home, "bin", "ours")
	other := filepath.Join(h.Home, "other")
	h.link(path, other)
	link := managedLink(path, other)
	link.overLink = true
	if s, reason := h.item(link).State(); s != Unavailable || !strings.Contains(reason, "leads back to "+path) {
		t.Errorf("state %v, %q", s, reason)
	}
}
