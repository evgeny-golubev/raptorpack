package setup

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// crashAt stops do before its nth change on the disk, as if raptorpack was
// killed there. It returns false when do makes fewer changes than that.
func crashAt(t *testing.T, n int, do func() error) (crashed bool) {
	t.Helper()
	before := crashPoint
	crashPoint = func() {
		if n--; n == 0 {
			panic(t)
		}
	}
	defer func() {
		crashPoint = before
		if r := recover(); r == any(t) {
			crashed = true
		} else if r != nil {
			panic(r)
		}
	}()
	if err := do(); err != nil {
		t.Fatal(err)
	}
	return false
}

var activeRequire = regexp.MustCompile(`(?m)^[^\n]*?\brequire\s*\(?\s*["'](raptorpack|extensions\.[^"']+)["']`)

// wantLoadable checks that what init.lua loads of raptorpack or of the extensions
// folder is there.
func wantLoadable(t *testing.T, home string) {
	t.Helper()
	rex := filepath.Join(home, ".config", "rex")
	init, err := os.ReadFile(filepath.Join(rex, "init.lua"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, found := range activeRequire.FindAllStringSubmatch(string(init), -1) {
		if strings.HasPrefix(strings.TrimSpace(found[0]), "--") {
			continue
		}
		module := filepath.Join(rex, strings.ReplaceAll(found[1], ".", "/"))
		_, err := os.Stat(module + ".lua")
		if err != nil {
			_, err = os.Stat(filepath.Join(module, "init.lua"))
		}
		if err != nil {
			t.Errorf("Rex can't load %s of:\n%s", found[1], init)
		}
	}
}

// loadable runs do, and checks before each change on the disk and at the end
// that Rex could load its configuration.
func loadable(t *testing.T, home string, do func() error) error {
	t.Helper()
	before := crashPoint
	defer func() { crashPoint = before }()
	crashPoint = func() {
		t.Helper()
		wantLoadable(t, home)
		before()
	}
	err := do()
	wantLoadable(t, home)
	return err
}

func loaderBlock(path, body string) change {
	c := markedBlock(path, "--", body)
	c.loader = true
	return c
}

// crashHome is a home folder with an item that has every kind of change.
type crashHome struct {
	itemHome
	out strings.Builder
}

// items returns the item as a version has it. An update changes, adds, drops
// and moves something.
func (h *crashHome) items(version int) []Item {
	h.t.Helper()
	items, err := withRecord(h.Paths, []Item{{ID: "test", Title: "Test", folder: h.extensions(), changes: []change{
		wholeFile(filepath.Join(h.extensions(), "raptorpack", "config.lua"), fmt.Appendf(nil, "config %d", version)),
		wholeFile(filepath.Join(h.extensions(), "raptorpack", "empty", "x.lua"), []byte("x")),
		wholeFile(h.lua, fmt.Appendf(nil, "lua %d", version)),
		loaderBlock(h.init, fmt.Sprint(`require("extensions.raptorpack.config") -- load `, version)),
		jsonEntries(h.json, itemHook("Stop", version), itemHook(fmt.Sprint("Only", version), 1)),
		wholeFile(filepath.Join(h.Home, fmt.Sprint("folder", version), "x"), []byte("x")),
	}}})
	if err != nil {
		h.t.Fatal(err)
	}
	return items
}

// install and uninstall take no answers with yes, else one y.
func (h *crashHome) install(version int, yes bool) error {
	h.t.Helper()
	return loadable(h.t, h.Home, func() error {
		return install(h.items(version), SetupOptions{Yes: yes, Only: []string{"test"}}, strings.NewReader("y\n"), &h.out)
	})
}

func (h *crashHome) uninstall(yes bool) error {
	h.t.Helper()
	stop := func() error { return nil }
	return loadable(h.t, h.Home, func() error {
		return uninstall(h.items(2), h.Paths, UninstallOptions{Yes: yes}, stopping(stop), strings.NewReader("y\n"), &h.out)
	})
}

func (h *crashHome) read(path string) string {
	h.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		h.t.Fatal(err)
	}
	return string(data)
}

type crashCase struct {
	name      string
	replaces  bool // the user has files of their own where our whole files go
	links     bool // all the user's files are links
	folder    bool // the extensions folder is a link to a checkout
	installed bool // version 1 is there
	edited    bool // and the user edited our parts
	removes   bool // uninstall crashes, not setup
}

func TestCrash(t *testing.T) {
	for _, c := range []crashCase{
		{name: "install"},
		{name: "install over files", replaces: true},
		{name: "install over links", replaces: true, links: true},
		{name: "install over a linked folder", folder: true},
		{name: "update", installed: true},
		{name: "update over a linked folder", folder: true, installed: true},
		{name: "update of edited", installed: true, edited: true},
		{name: "remove", installed: true, removes: true},
		{name: "remove over files", installed: true, replaces: true, removes: true},
		{name: "remove over links", installed: true, replaces: true, links: true, removes: true},
		{name: "remove over a linked folder", folder: true, installed: true, removes: true},
	} {
		for n, more := 1, true; more; n++ {
			more = false
			for _, finish := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%d/setup=%t", c.name, n, finish), func(t *testing.T) {
					more = c.run(t, n, finish)
				})
			}
		}
	}
}

// run crashes before the nth change, then runs uninstall, and setup before it
// when finish is set, both with --yes. It returns false without an nth change.
func (c crashCase) run(t *testing.T, n int, finish bool) bool {
	h, theirs := c.home(t)
	before := h.snapshot()
	if c.installed {
		if err := h.install(1, false); err != nil {
			t.Fatal(err)
		}
	}
	edited := map[string]string{}
	if c.edited {
		edited = h.editOurs()
		theirs = map[string]string{h.lua: edited[h.lua]}
	}
	crashed := crashAt(t, n, func() error {
		if c.removes {
			return h.uninstall(true)
		}
		return h.install(2, false)
	})
	if !crashed {
		return false
	}
	if h.isAs(before) {
		return true // it had done nothing yet, or all
	}

	// What still has the user's edit isn't changed without asking.
	maps.DeleteFunc(edited, func(path, data string) bool { return h.read(path) != data })
	if finish {
		runWant(t, h.out.String(), h.install(2, true))
		if s, reason := h.items(2)[0].State(); s != Current && len(edited) == 0 {
			t.Errorf("state %s, %s", s, reason)
		}
		if list := h.read(h.Installed()); len(edited) == 0 && (strings.Contains(list, "Unfinished") || strings.Contains(list, "folder1")) {
			t.Errorf("the list isn't clean: %s", list)
		}
	}
	h.keeps(theirs)
	err := h.uninstall(true)
	h.keeps(theirs)
	if len(edited) > 0 {
		runWantErr(t, err, "still installed")
		for path, data := range edited {
			if now := h.read(path); now != data {
				t.Errorf("%s lost the edit, now %q", path, now)
			}
		}
		err = h.uninstall(false)
	}
	runWant(t, h.out.String(), err)
	if !c.edited {
		h.wantSnapshot(before)
	} else if s, reason := h.items(2)[0].State(); s != Absent {
		t.Errorf("state %s, %s", s, reason)
	}
	return true
}

// home returns the home folder, and the files in it that are the user's.
func (c crashCase) home(t *testing.T) (h *crashHome, theirs map[string]string) {
	h = &crashHome{itemHome: newItemHome(t)}
	theirs = map[string]string{h.json: runSettings, h.init: "theirs()"}
	if c.replaces {
		theirs[h.lua] = "mine"
	}
	for path, data := range theirs {
		editPut(t, path, data, 0o644)
	}
	if c.links {
		targets := map[string]string{}
		for path, data := range theirs {
			target := filepath.Join(h.Home, "dot", filepath.Base(path))
			targets[target] = data
			editPut(t, target, data, 0o644)
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			h.link(target, path)
		}
		theirs = targets
	}
	if c.folder {
		theirs[filepath.Join(h.checkout(), "raptorpack", "config.lua")] = "their config"
	}
	return h, theirs
}

// isAs compares like wantSnapshot.
func (h *crashHome) isAs(snapshot string) bool {
	state := h.State + " drwx------ \n"
	return strings.Replace(h.snapshot(), state, "", 1) == strings.Replace(snapshot, state, "", 1)
}

// editOurs changes our parts, and returns the files with them.
func (h *crashHome) editOurs() map[string]string {
	h.t.Helper()
	edited := map[string]string{
		h.lua:  "my lua 1",
		h.init: strings.Replace(h.read(h.init), "load 1", "load 1, mine", 1),
		h.json: strings.Replace(h.read(h.json), `"timeout": 1`, `"timeout": 99`, 1),
	}
	for path, data := range edited {
		editPut(h.t, path, data, 0o644)
	}
	return edited
}

// keeps checks that the user's files are as they were, or have a backup.
func (h *crashHome) keeps(theirs map[string]string) {
	h.t.Helper()
	for path, data := range theirs {
		if backup := h.read(path + backupSuffix); h.read(path) != data && backup != data {
			h.t.Errorf("%s changed, and its backup is %q", path, backup)
		}
	}
}

// A crash between the two steps of putting back a link leaves the first one.
func TestCrashLeavesALink(t *testing.T) {
	h, _ := crashCase{links: true}.home(t)
	before := h.snapshot()
	if err := h.install(1, true); err != nil {
		t.Fatal(err)
	}
	h.link("old", h.json+linkSuffix)
	runWant(t, h.out.String(), h.uninstall(true))
	h.wantSnapshot(before)
}

// A crash between any two changes of a managed link: setup or uninstall finishes,
// and a link that the user made since stays.
func TestCrashLink(t *testing.T) {
	asLink := func(h *linkHome) error { return h.setup(h.asLink()) }
	asFiles := func(h *linkHome) error { return h.setup(h.asFiles()...) }
	moved := func(h *linkHome) error {
		h.target = filepath.Join(h.Home, "dev2")
		return asLink(h)
	}
	remove := func(h *linkHome) error { return h.uninstall("") }
	older := func(h *linkHome) error {
		h.link("../../older", h.path)
		return nil
	}
	checkout := func(h *linkHome) error {
		h.checkout()
		return nil
	}
	type do = func(h *linkHome) error
	for _, c := range []struct {
		name    string
		prepare do // what is the user's
		first   []do
		crashes do
	}{
		{"make", nil, nil, asLink},
		{"make over a link", older, nil, asLink},
		{"make in a linked folder", checkout, nil, asLink},
		{"make over files", nil, []do{asFiles}, asLink},
		{"make over files that replaced a link", older, []do{asLink, asFiles}, asLink},
		{"move", older, []do{asLink}, moved},
		{"back to files", nil, []do{asLink}, asFiles},
		{"back to files over a link", older, []do{asLink}, asFiles},
		{"remove", nil, []do{asLink}, remove},
		{"remove over a link", older, []do{asLink}, remove},
		{"remove in a linked folder", checkout, []do{asLink}, remove},
	} {
		for n, more := 1, true; more; n++ {
			for _, end := range []string{"link", "files", "uninstall", "user's link"} {
				t.Run(fmt.Sprintf("%s/%d/%s", c.name, n, end), func(t *testing.T) {
					h := newLinkHome(t)
					if c.prepare != nil {
						if err := c.prepare(h); err != nil {
							t.Fatal(err)
						}
					}
					before := h.snapshot()
					for _, do := range c.first {
						h.want(do(h))
					}
					if more = crashAt(t, n, func() error { return c.crashes(h) }); !more {
						return
					}
					switch end {
					case "link":
						h.want(asLink(h))
						h.wantLink(h.path, h.target)
						h.state(Current, "", h.asLink())
					case "files":
						// An older link that is still there isn't ours to write behind.
						if target, _ := os.Readlink(h.path); target != "../../older" {
							h.want(asFiles(h))
							h.state(Current, "", h.asFiles()...)
						}
					case "user's link":
						if _, err := os.Readlink(h.extensions()); err == nil {
							return // the place is in the user's checkout
						}
						h.relink("../../mine")
						h.want(asLink(h))
						_ = h.uninstall("")
						h.wantLink(h.path, "../../mine")
						return
					}
					h.want(h.uninstall(""))
					h.wantSnapshot(before)
					h.wantNoRecord()
				})
			}
		}
	}
}

// Rex can load its configuration before each change of the Rex plugin's item, in
// all the forms that it can have, and also while the next run finishes.
func TestCrashLoadable(t *testing.T) {
	const load = `require("extensions.raptorpack.config")`
	type set = func(h *linkHome) []change
	block := func(h *linkHome) change { return loaderBlock(h.init, load) }
	v20 := func(h *linkHome) []change {
		return []change{wholeFile(h.RexPlugin(), []byte("2.0")), loaderBlock(h.init, `require("raptorpack").setup{}`)}
	}
	// The block comes first, so that the engine has to order it.
	files := func(h *linkHome) []change { return append([]change{block(h)}, h.asFiles()...) }
	updated := func(h *linkHome) []change {
		return []change{
			block(h),
			wholeFile(filepath.Join(h.path, "config.lua"), []byte("config 2")),
			wholeFile(filepath.Join(h.path, "new.lua"), []byte("new")),
		}
	}
	link := func(h *linkHome) []change { return []change{block(h), h.asLink()} }
	moved := func(h *linkHome) []change {
		h.target = filepath.Join(h.Home, "dev2")
		editPut(h.t, filepath.Join(h.target, "config.lua"), "config", 0o644)
		return link(h)
	}
	for _, c := range []struct {
		name     string
		from, to set // no set is nothing installed
	}{
		{"install", nil, files},
		{"install a link", nil, link},
		{"from 2.0", v20, files},
		{"from 2.0 to a link", v20, link},
		{"update", files, updated},
		{"files to a link", files, link},
		{"a link to files", link, files},
		{"a link moves", link, moved},
		{"remove", files, nil},
		{"remove a link", link, nil},
	} {
		for _, checkout := range []bool{false, true} {
			for n, more := 1, true; more; n++ {
				for _, finish := range []bool{true, false} {
					t.Run(fmt.Sprintf("%s/checkout=%t/%d/setup=%t", c.name, checkout, n, finish), func(t *testing.T) {
						h := newLinkHome(t)
						// Before the first set, since 2.0 knows nothing of the folder.
						editPut(t, h.init, "theirs()\n", 0o600)
						editPut(t, filepath.Join(h.Home, "dev2", "config.lua"), "config", 0o644)
						if checkout {
							h.checkout()
						}
						before := h.snapshot()
						apply := func(s set) error {
							return loadable(t, h.Home, func() error {
								if s == nil {
									return h.uninstall("")
								}
								return h.setup(s(h)...)
							})
						}
						if c.from != nil {
							h.want(apply(c.from))
						}
						if more = crashAt(t, n, func() error { return apply(c.to) }); !more {
							return
						}
						if finish && c.to != nil {
							h.want(apply(c.to))
							h.state(Current, "", c.to(h)...)
						} else if finish {
							h.want(apply(c.from))
							h.state(Current, "", c.from(h)...)
						}
						h.want(apply(nil))
						h.wantSnapshot(before)
						h.wantNoRecord()
					})
				}
			}
		}
	}
}

// 1.x lines come on again only after the link that they need is back, also when
// an earlier uninstall had to leave the folder.
func TestCrashLoadableSwitch(t *testing.T) {
	for _, leftover := range []bool{false, true} {
		for n, more := 1, true; more; n++ {
			t.Run(fmt.Sprintf("leftover=%t/%d", leftover, n), func(t *testing.T) {
				h := newItemHome(t)
				const line = `require("extensions.rex-sidecar")`
				editPut(t, filepath.Join(h.checkout(), "rex-sidecar", "init.lua"), "1.x", 0o644)
				editPut(t, h.init, line+"\n", 0o644)
				before := h.snapshot()
				items := func() []Item {
					extension := h.extension()
					extension.changes[2] = loaderBlock(h.init, `require("extensions.raptorpack.config")`)
					items, err := withRecord(h.Paths, []Item{
						{ID: "switch", Title: "Switch", changes: []change{{path: h.init, ours: ours{Off: []string{switchMarker + line}}}}},
						extension,
					})
					if err != nil {
						t.Fatal(err)
					}
					return items
				}
				var out strings.Builder
				remove := func(items []Item) error {
					stop := func() error { return nil }
					return loadable(t, h.Home, func() error {
						return uninstall(items, h.Paths, UninstallOptions{Yes: true}, stopping(stop), strings.NewReader(""), &out)
					})
				}
				err := loadable(t, h.Home, func() error {
					return install(items(), SetupOptions{Yes: true}, strings.NewReader(""), &out)
				})
				runWant(t, out.String(), err)
				if leftover {
					mine := filepath.Join(h.extensions(), "mine")
					editPut(t, mine, "mine", 0o644)
					err := remove(items()[1:])
					runWantErr(t, err, "is a folder with mine in it")
					if strings.Count(err.Error(), "is a folder with") != 1 {
						t.Errorf("it is told twice: %v", err)
					}
					if err := os.Remove(mine); err != nil {
						t.Fatal(err)
					}
				}
				if more = crashAt(t, n, func() error { return remove(items()) }); !more {
					h.wantSnapshot(before)
					return
				}
				runWant(t, out.String(), remove(items()))
				h.wantSnapshot(before)
			})
		}
	}
}

// Our config.lua has the name of RaptorPack 3's module. When that one isn't there,
// its line stays off, also when our block is gone before our files are.
func TestCrashLoadableV3SwitchWithoutALink(t *testing.T) {
	for _, dev := range []bool{false, true} {
		for n, more := 1, true; more; n++ {
			t.Run(fmt.Sprintf("dev=%t/%d", dev, n), func(t *testing.T) {
				h := newItemHome(t)
				editPut(t, h.init, v3HomeLine, 0o644)
				if err := os.MkdirAll(h.extensions(), 0o755); err != nil {
					t.Fatal(err)
				}
				binary, _ := h.devCheckout()
				o := switchV3AndRex
				o.Dev = dev
				out, err := h.setupFrom(binary, "", o)
				runWant(t, out, err, "Installed: Switch from RaptorPack 3, Rex plugin.")

				uninstall := func() error {
					return loadable(t, h.Home, func() (err error) {
						out, err = h.uninstall("", UninstallOptions{Yes: true})
						return err
					})
				}
				if more = crashAt(t, n, uninstall); more {
					runWant(t, out, uninstall())
				} else if note := "! It leaves line 1 commented out, since " + h.extensions(); !strings.Contains(out, note) {
					t.Errorf("%q is missing in:\n%s", note, out)
				}
				editWant(t, h.init, switchMarker+v3HomeLine, 0o644)
				if _, err := os.Lstat(h.LuaPlugin()); !os.IsNotExist(err) {
					t.Errorf("the plugin is still there: %v", err)
				}
			})
		}
	}
}
