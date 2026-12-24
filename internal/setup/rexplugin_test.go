package setup

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack"
	"github.com/evgeny-golubev/raptorpack/internal/version"
)

const (
	rexBinary = "/opt/my tools/raptorpack"
	rexBlock  = "-- raptorpack:begin\nrequire(\"extensions.raptorpack.config\")\n-- raptorpack:end\n"
)

// install20 leaves the Rex plugin as 2.0 installed it.
func (h itemHome) install20() {
	h.t.Helper()
	items, err := withRecord(h.Paths, []Item{{ID: "rex-plugin", changes: []change{
		wholeFile(h.RexPlugin(), []byte(v3HomePlugin20)),
		markedBlock(h.init, "--", `require("raptorpack").setup{ bin = "/opt/my tools/raptorpack", v1_actions = true }`),
	}}})
	if err != nil {
		h.t.Fatal(err)
	}
	p, err := items[0].Plan()
	if err == nil {
		err = items[0].Apply(p)
	}
	if err != nil {
		h.t.Fatal(err)
	}
	h.edit(h.Installed(), `"Format": 1,`, "")
}

// setVersion makes this a RaptorPack of another version.
func setVersion(t *testing.T, v string) {
	t.Helper()
	was := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = was })
}

// rexItem finds the item anew each time, as a new process would.
func (h itemHome) rexItem() Item {
	h.t.Helper()
	items, err := Items(NewEnv(h.Paths, rexBinary))
	if err != nil {
		h.t.Fatal(err)
	}
	for _, it := range items {
		if it.ID == "rex-plugin" {
			return it
		}
	}
	h.t.Fatal("no rex-plugin item")
	return Item{}
}

func (h itemHome) rexState(want State) {
	h.t.Helper()
	if got, reason := h.rexItem().State(); got != want {
		h.t.Errorf("state %s (%s), want %s", got, reason, want)
	}
}

func (h itemHome) rexApply() {
	h.t.Helper()
	it := h.rexItem()
	p, err := it.Plan()
	if err != nil {
		h.t.Fatal(err)
	}
	if err := it.Apply(p); err != nil {
		h.t.Fatal(err)
	}
}

func TestRexPluginInstallAndRemove(t *testing.T) {
	others := "require(\"keys\")\n-- other:begin\nrequire(\"other\").setup{}\n-- other:end\n"
	for name, c := range map[string]struct{ before, after string }{
		"no init.lua":       {"", rexBlock},
		"others' blocks":    {others, others + rexBlock},
		"no line ending":    {"theirs()", "theirs()\n" + strings.TrimSuffix(rexBlock, "\n")},
		"return in an `if`": {"if x then return end\n", "if x then return end\n" + rexBlock},
	} {
		t.Run(name, func(t *testing.T) {
			setVersion(t, "2.5.0")
			h := newItemHome(t)
			if c.before != "" {
				editPut(t, h.init, c.before, 0o644)
			}
			before := h.snapshot()
			h.rexState(Absent)
			h.rexApply()
			h.rexState(Current)
			editWant(t, h.init, c.after, 0o644)
			files := raptorpack.LuaFiles()
			files["version.lua"] = []byte("return \"2.5.0\"\n")
			for name, data := range files {
				editWant(t, filepath.Join(h.LuaPlugin(), name), string(data), 0o644)
			}
			editWantNames(t, h.lua, slices.Sorted(maps.Keys(files))...)

			installed := h.snapshot()
			if p, err := h.rexItem().Plan(); err != nil || p.changes() {
				t.Errorf("a second plan has %v, %v", p, err)
			}
			h.rexApply()
			h.wantSnapshot(installed)

			h.takeOut(h.rexItem())
			h.wantSnapshot(before)
		})
	}
}

func TestRexPluginNeedsTheSwitches(t *testing.T) {
	h := newV1Clone(t)
	flow := "require(\"extensions.rex-flow\")\n"
	for _, c := range []struct{ init, only, command string }{
		{flow, "rex-plugin", "rex-plugin,switch-from-1x"},
		{flow, "switch-from-1x", "switch-from-1x,rex-plugin"},
		{v3HomeLine, "rex-plugin", "rex-plugin,switch-from-3"},
		{v3HomeLine, "switch-from-3", "switch-from-3,rex-plugin"},
		{flow + v3HomeLine, "rex-plugin", "rex-plugin,switch-from-1x,switch-from-3"},
	} {
		editPut(t, h.init, c.init, 0o644)
		before := h.snapshot()
		_, err := h.setup("", SetupOptions{Yes: true, Only: []string{c.only}})
		runWantErr(t, err, "Run `raptorpack setup --only "+c.command+"`")
		h.wantSnapshot(before)
	}

	// A line that is off already needs no switch.
	editPut(t, h.init, switchMarker+flow, 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}})
	runWant(t, out, err, "Installed: Rex plugin.")
	editWant(t, h.init, switchMarker+flow+rexBlock, 0o644)
}

// Only our own folder is added to a real extensions folder.
func TestRexPluginInAV1Clone(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
	before := h.snapshot()
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	editWantNames(t, h.LuaPlugin(), "raptorpack", "rex-crab-pond", "rex-flow", "rex-hub", "rex-resume", "rex-sidecar")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	h.wantSnapshot(before)
}

func TestRexPluginFrom20(t *testing.T) {
	only := []string{"rex-plugin"}
	for _, edited := range []bool{false, true} {
		h := newItemHome(t)
		editPut(t, h.init, "theirs()\n", 0o644)
		before := h.snapshot()
		h.install20()
		answers := ""
		if edited {
			h.edit(h.RexPlugin(), "2.0", "my")
			h.rexState(Edited)
			installed := h.snapshot()
			out, err := h.setup("", SetupOptions{Yes: true, Only: only})
			runWant(t, out, err, "Rex plugin was edited, so it's left alone: "+h.RexPlugin()+" was changed", nothingElse)
			h.wantSnapshot(installed)
			answers = "y\n"
		} else {
			h.rexState(Outdated)
		}
		out, err := h.setup(answers, SetupOptions{Yes: !edited, Only: only})
		runWant(t, out, err, "Delete "+h.RexPlugin()+"\n", "Installed: Rex plugin.")
		h.rexState(Current)
		editWant(t, h.init, "theirs()\n"+rexBlock, 0o644)
		if _, err := os.Lstat(h.RexPlugin()); !os.IsNotExist(err) {
			t.Errorf("%s: %v", h.RexPlugin(), err)
		}
		out, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "Removed: Rex plugin.")
		h.wantSnapshot(before)
	}
}

// installOlder installs the Rex plugin of an older version, with a file that
// this one no longer has.
func (h itemHome) installOlder() (dropped string) {
	h.t.Helper()
	dropped = filepath.Join(h.LuaPlugin(), "dropped.lua")
	it := h.rexItem()
	for i, c := range it.changes {
		if c.path == h.lua {
			it.changes[i] = wholeFile(h.lua, []byte("-- older\n"))
		}
	}
	it.changes = append(it.changes, wholeFile(dropped, []byte("-- dropped\n")))
	p, err := it.Plan()
	if err == nil {
		err = it.Apply(p)
	}
	if err != nil {
		h.t.Fatal(err)
	}
	return dropped
}

func TestRexPluginUpdate(t *testing.T) {
	for _, edited := range []bool{false, true} {
		h := newItemHome(t)
		dropped := h.installOlder()
		answers := ""
		if edited {
			h.edit(h.lua, "older", "mine")
			h.rexState(Edited)
			answers = "y\n"
		} else {
			h.rexState(Outdated)
		}
		out, err := h.setup(answers, SetupOptions{Yes: !edited, Only: []string{"rex-plugin"}})
		runWant(t, out, err, "Replace "+h.lua+" (", "Delete "+dropped+"\n", "Installed: Rex plugin.")
		h.rexState(Current)
		editWant(t, h.init, rexBlock, 0o644)
		if _, err := os.Lstat(dropped); !os.IsNotExist(err) {
			t.Errorf("%s: %v", dropped, err)
		}
		if edited {
			editWant(t, h.lua+backupSuffix, "-- mine\n", 0o644)
		}
	}
}

// Rex can load its configuration before each write.
func TestRexPluginLoadable(t *testing.T) {
	const flow = "require(\"extensions.rex-flow\")\n"
	for name, prepare := range map[string]func(h itemHome){
		"new":    func(itemHome) {},
		"1.x":    func(h itemHome) { editPut(h.t, h.init, flow, 0o644) },
		"2.0":    func(h itemHome) { h.install20() },
		"update": func(h itemHome) { h.installOlder() },
	} {
		t.Run(name, func(t *testing.T) {
			h := newV1Clone(t)
			prepare(h)
			out := ""
			err := loadable(t, h.Home, func() (err error) {
				out, err = h.setup("", SetupOptions{Yes: true})
				return err
			})
			runWant(t, out, err, "Rex plugin.")
			h.rexState(Current)
			err = loadable(t, h.Home, func() (err error) {
				out, err = h.uninstall("", UninstallOptions{Yes: true})
				return err
			})
			runWant(t, out, err, "Removed: Rex plugin")
			h.rexState(Absent)
		})
	}
}

// devCheckout makes a checkout outside the home folder, and returns its binary
// and its Lua folder.
func (h itemHome) devCheckout() (binary, lua string) {
	h.t.Helper()
	parent, err := filepath.EvalSymlinks(filepath.Dir(h.Home))
	if err != nil {
		h.t.Fatal(err)
	}
	checkout := filepath.Join(parent, "checkout")
	binary, lua = filepath.Join(checkout, "bin", "raptorpack"), filepath.Join(checkout, "lua", "raptorpack")
	editPut(h.t, binary, "#!/bin/sh\nexit 1\n", 0o755)
	for name, data := range raptorpack.LuaFiles() {
		editPut(h.t, filepath.Join(lua, name), string(data), 0o644)
	}
	editPut(h.t, filepath.Join(lua, "test_mine.lua"), "-- mine\n", 0o644)
	return binary, lua
}

// The link to the checkout's Lua folder goes first, so the plugin's doesn't lead to itself.
func TestRexPluginDevOverALinkToItsFolder(t *testing.T) {
	h := newItemHome(t)
	binary, lua := h.devCheckout()
	h.link(filepath.Dir(lua), h.extensions())
	before := h.snapshot()
	out, err := h.setupFrom(binary, "", SetupOptions{Yes: true, Only: []string{"rex-plugin"}, Dev: true})
	runWant(t, out, err, "Installed: Rex plugin.")
	h.wantLink(h.LuaPlugin(), lua)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin.")
	h.wantSnapshot(before)
}

func TestRexPluginDev(t *testing.T) {
	setVersion(t, "2.5.0")
	h := newItemHome(t)
	editPut(t, h.init, "theirs()\n", 0o644)
	binary, lua := h.devCheckout()
	checkout := v3Home{h, filepath.Dir(filepath.Dir(binary))}
	before, theirs := h.snapshot(), checkout.checkoutSnapshot()
	only := []string{"rex-plugin"}
	run := func(dev bool, want ...string) {
		t.Helper()
		var out string
		err := loadable(t, h.Home, func() (err error) {
			out, err = h.setupFrom(binary, "", SetupOptions{Yes: true, Only: only, Dev: dev})
			return err
		})
		runWant(t, out, err, want...)
		h.rexState(Current)
		editWant(t, h.init, "theirs()\n"+rexBlock, 0o644)
		checkout.wantCheckout(theirs)
	}
	remove := func() {
		t.Helper()
		var out string
		err := loadable(t, h.Home, func() (err error) {
			out, err = h.uninstall("", UninstallOptions{Yes: true})
			return err
		})
		runWant(t, out, err, "Removed: Rex plugin.")
		h.wantSnapshot(before)
		checkout.wantCheckout(theirs)
	}

	run(true, "Create the link "+h.LuaPlugin()+" -> "+lua+"\n")
	h.wantLink(h.LuaPlugin(), lua)
	remove()

	run(false)
	files := h.snapshot()
	run(true, "Replace the folder "+h.LuaPlugin()+" by a link to "+lua+"\n")
	linked := h.snapshot()
	run(true, "Nothing to change.")

	// Only setup changes a link to files.
	if it := h.doctor().item("rex-plugin"); it.State != Current {
		t.Errorf("doctor: %+v", it)
	}
	out, _, err := h.refresh("", true, false)
	runWant(t, out, err, "The installed items need no change.")
	h.wantSnapshot(linked)
	editPut(t, h.init, "theirs()\n", 0o644)
	if _, reason := h.rexItem().State(); !strings.Contains(h.rexItem().repair(), "`raptorpack setup --dev --only rex-plugin`") {
		t.Errorf("%s: %s", reason, h.rexItem().repair())
	}
	out, _, err = h.refresh("", true, false)
	runWant(t, out, err, "Installed: Rex plugin.")
	h.wantSnapshot(linked)

	run(false, "Delete the link "+h.LuaPlugin()+" -> "+lua+"\n")
	h.wantSnapshot(files)
	remove()
}

// The checkout is that of the real binary, and a wrong one changes nothing.
func TestRexPluginDevCheckout(t *testing.T) {
	h := newItemHome(t)
	binary, lua := h.devCheckout()
	link := filepath.Join(h.Home, ".local", "bin", "raptorpack")
	h.link(binary, link)
	if got, err := checkoutLua(link); err != nil || got != lua {
		t.Errorf("got %q, %v", got, err)
	}

	checkout := filepath.Dir(filepath.Dir(binary))
	other := filepath.Join(checkout, "bin", "other")
	elsewhere := filepath.Join(checkout, "dist", "raptorpack")
	noLua := filepath.Join(filepath.Dir(checkout), "release", "bin", "raptorpack")
	for _, path := range []string{other, elsewhere, noLua} {
		editPut(t, path, "x", 0o755)
	}
	before := h.snapshot()
	for _, path := range []string{rexBinary, other, elsewhere, noLua} {
		out, err := h.setupFrom(path, "", SetupOptions{Yes: true, Dev: true})
		if !errors.Is(err, ErrNoCheckout) || out != "" {
			t.Errorf("%s: %v\n%s", path, err, out)
		}
	}
	h.wantSnapshot(before)
}

func TestRexPluginAfterReturn(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, "return {\n}\n", 0o644)
	h.rexState(Unavailable)
	if _, err := h.rexItem().Plan(); err == nil || !strings.Contains(err.Error(), "Remove that `return`") {
		t.Errorf("plan: %v", err)
	}

	// A return after our block does no harm.
	editPut(t, h.init, "", 0o644)
	h.rexApply()
	editPut(t, h.init, rexBlock+"return {}\n", 0o644)
	h.rexState(Current)

	// With the block gone, it can't be completed, and setup leaves the rest.
	editPut(t, h.init, "return {}\n", 0o644)
	h.rexState(Unavailable)
	before := h.snapshot()
	out, err := h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Rex plugin: can't be changed and stays as it is: "+h.init+" ends with", nothingElse)
	h.wantSnapshot(before)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin.")
	editWant(t, h.init, "return {}\n", 0o644)
	if _, err := os.Lstat(h.lua); !os.IsNotExist(err) {
		t.Errorf("%s: %v", h.lua, err)
	}
}

func TestRexPluginUnreadableInit(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, "--[===[\nwhile x do\n]===]\nreturn {}\n", 0o644)
	if _, err := h.rexItem().Plan(); err == nil || !strings.Contains(err.Error(), "long bracket") {
		t.Errorf("plan: %v", err)
	}

	// Also when our block is already there.
	editPut(t, h.init, "", 0o644)
	h.rexApply()
	theirs := "--[===[\nrequire(\"extensions.rex-flow\")\n]===]\n"
	editPut(t, h.init, theirs+rexBlock, 0o644)
	h.rexState(Unavailable)
	before := h.snapshot()
	out, err := h.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Rex plugin: can't be changed and stays as it is: ", "long bracket", nothingElse)
	h.wantSnapshot(before)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin.")
	editWant(t, h.init, theirs, 0o644)
}

func TestReturnsEarly(t *testing.T) {
	for code, want := range map[string]bool{
		``:                                  false,
		`-- require("extensions.rex-flow")`: false,
		`keys() -- require("extensions.rex-flow")`:             false,
		"--[[\nrequire(\"extensions.rex-flow\")\nreturn\n--]]": false,
		"--[==[\nreturn ]]\n]==]":                              false,

		`return`:                           true,
		`local M = {} return M`:            true,
		"  return {\n\ta = 1,\n}\n-- end":  true,
		"return function()\n\treturn\nend": true,
		"function f()\nreturn 1\nend":      false,
		"for _ in x do if y then return elseif z then return else return end end": false,
		"while x do return end\nrepeat if y then return end until z":              false,
		"while x do f() end\nrepeat f() until z\nreturn":                          true,
		"print('it\\'s a return', \"\\\"return\")\nreturned = 1":                  false,
	} {
		if got := returnsEarly([]byte(code)); got != want {
			t.Errorf("%q: %t", code, got)
		}
	}
}

// What setup can't install the Rex plugin over leaves an older one as it is.
func TestRexPluginUnavailable(t *testing.T) {
	linked := func(init string) func(h itemHome) {
		return func(h itemHome) {
			h.checkout()
			editPut(h.t, h.init, init, 0o644)
		}
	}
	// In a file that init.lua loads.
	inFile := func(name, code string) func(h itemHome) {
		return func(h itemHome) {
			linked("require(\"" + strings.TrimSuffix(name, ".lua") + "\")\n")(h)
			editPut(h.t, filepath.Join(filepath.Dir(h.init), name), code, 0o644)
		}
	}
	const theirTheme = "require(\"extensions.mytheme\")\n"
	for name, c := range map[string]struct {
		prepare func(h itemHome)
		reason  string
	}{
		"an old Rex Server": {func(h itemHome) { doctorRex(h.t).BeRex101() }, "Rex Server is older than 1.1"},
		"a folder that isn't listed": {func(h itemHome) { editPut(h.t, filepath.Join(h.LuaPlugin(), "mine.lua"), "mine", 0o644) },
			"extensions/raptorpack is there already, and "},
		"a link that isn't listed": {func(h itemHome) { h.link("elsewhere", h.LuaPlugin()) }, "doesn't list it: move it away first"},
		"return":                   {func(h itemHome) { editPut(h.t, h.init, "return {}\n", 0o644) }, "Remove that `return`"},
		"another extension": {linked("theirs()\nrequire(\"extensions.mine\")\nrequire 'extensions.mine2'\n"),
			"loads another extension on lines 2, 3, and setup would replace the link "},
		"a file of an extension": {linked("dofile(home .. \"/.config/rex/extensions/mine/x.lua\")\n"), "loads another extension on line 1, "},
		"a module with a slash":  {linked("require(\"extensions/mine\")\n"), "loads another extension on line 1, "},
		"a path made of parts":   {linked("dofile(dir .. \"/extensions/mine.lua\")\n"), "loads another extension on line 1, "},
		"another extension in another file": {inFile("lua/keys.lua", "-- keys\nrequire(\"extensions.mytheme\")\n"),
			"lua/keys.lua loads an extension on line 2, and setup would replace the link "},
		"a file of an extension in another file": {inFile("keys.lua", "dofile(home .. \"/.config/rex/extensions/mine/x.lua\")\n"),
			"keys.lua loads an extension on line 1, "},
		"1.x in another file": {inFile("keys.lua", "\nrequire(\"extensions.rex-hub\")\nlocal hub = require 'extensions.rex-hub'\n"),
			"keys.lua loads an extension on lines 2, 3, "},
		"RaptorPack 3 in another file": {inFile("keys.lua", v3HomeLine), "keys.lua loads an extension on line 1, "},
		"another extension in a linked folder": {func(h itemHome) {
			linked("local ok, keys = pcall(require, 'lua.keys')\n")(h)
			editPut(h.t, filepath.Join(h.Home, "dotfiles", "keys.lua"), theirTheme, 0o644)
			h.link("../../dotfiles", filepath.Join(filepath.Dir(h.init), "lua"))
		}, "lua/keys.lua loads an extension on line 1, "},
		"another extension behind files that load each other": {func(h itemHome) {
			inFile("a.lua", "require [[b]]\n")(h)
			editPut(h.t, filepath.Join(filepath.Dir(h.init), "b", "init.lua"), "require(\"a\")\nrequire(\"b.c\")\n", 0o644)
			editPut(h.t, filepath.Join(filepath.Dir(h.init), "b", "c.lua"), theirTheme, 0o644)
		}, "b/c.lua loads an extension on line 1, "},
	} {
		for _, from20 := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				h := newItemHome(t)
				want := "Rex plugin: can't be installed: "
				if from20 {
					h.install20()
					want = "Rex plugin: can't be changed and stays as it is: "
				}
				c.prepare(h)
				before := h.snapshot()
				out, err := h.setup("", SetupOptions{Yes: true})
				end := map[bool]string{false: "\nNothing to change.\n", true: nothingElse}[from20]
				runWant(t, out, err, want, c.reason, end)
				_, err = h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}})
				runWantErr(t, err, c.reason)
				out, _, err = h.refresh("", true, false)
				end = map[bool]string{false: "The installed items need no change.", true: nothingElse}[from20]
				runWant(t, out, err, end)
				if from20 != strings.Contains(out, c.reason) {
					t.Errorf("refresh:\n%s", out)
				}
				h.wantSnapshot(before)
			})
		}
	}
}

// The user's other files may load what is behind the link, which init.lua doesn't show.
func TestRexPluginNamesWhatElseIsBehindTheLink(t *testing.T) {
	h := newItemHome(t)
	checkout := h.checkout()
	for _, path := range []string{"mine.lua", "keys/init.lua", "rex-flow/init.lua", ".git/x.lua", "docs/x.md", "README.md"} {
		editPut(t, filepath.Join(checkout, path), "", 0o644)
	}
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}})
	runWant(t, out, err, " with a folder\nRex won't find what else is there until uninstall puts the link back: keys, mine.lua\n")
}

func TestRexPluginBesideOtherFiles(t *testing.T) {
	const theirs = "require(\"extensions.mine\")\n"
	for name, prepare := range map[string]func(h itemHome){
		"files that load none": func(h itemHome) {
			h.checkout()
			editPut(h.t, filepath.Join(h.extensions(), "mine.lua"), theirs, 0o644)
			editPut(h.t, h.init, "require(\"keys\")\n", 0o644)
			editPut(h.t, filepath.Join(filepath.Dir(h.init), "keys.lua"), "-- "+theirs+"require(\"colors\")\nrequire(\"keys\")\n", 0o644)
			editPut(h.t, filepath.Join(filepath.Dir(h.init), "keys.lua.bak"), theirs, 0o644)
		},
		"an old clone and the checkout, which init.lua doesn't load": func(h itemHome) {
			for _, folder := range []string{"extensions.old", "raptorpack3"} {
				editPut(h.t, filepath.Join(filepath.Dir(h.init), folder, "raptorpack", "config.lua"), v3HomeLine+theirs, 0o644)
			}
			h.link("raptorpack3", h.extensions())
		},
		"a folder that is no link": func(h itemHome) {
			editPut(h.t, filepath.Join(h.extensions(), "mine.lua"), "mine", 0o644)
			editPut(h.t, h.init, "require(\"keys\")\n", 0o644)
			editPut(h.t, filepath.Join(filepath.Dir(h.init), "keys.lua"), theirs, 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			prepare(h)
			out, err := h.setup("", onlyRex)
			runWant(t, out, err, "Installed: Rex plugin.")
		})
	}
}

// Setup leaves an empty folder that no record lists when it fails at the first file.
func TestRexPluginInAnEmptyFolder(t *testing.T) {
	for _, name := range []string{"", finderFile} {
		h := newItemHome(t)
		if err := os.MkdirAll(h.LuaPlugin(), 0o755); err != nil {
			t.Fatal(err)
		}
		if name != "" {
			editPut(t, filepath.Join(h.LuaPlugin(), name), "x", 0o644)
		}
		out, err := h.setup("", onlyRex)
		runWant(t, out, err, "Installed: Rex plugin.")
		h.rexState(Current)
	}
}

// What the user had edited stays after uninstall, which names it, and doesn't keep
// the next setup from installing the plugin.
func TestRexPluginBesideItsBackups(t *testing.T) {
	for _, purge := range []bool{false, true} {
		h := newItemHome(t)
		out, err := h.setup("", onlyRex)
		runWant(t, out, err, "Installed: Rex plugin.")
		editPut(t, h.lua, "mine", 0o644)
		out, err = h.setup("y\n", SetupOptions{Only: onlyRex.Only})
		runWant(t, out, err, "Installed: Rex plugin.")
		for range 2 { // the second record doesn't list the backup
			out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: purge})
			runWant(t, out, err, "Removed: Rex plugin.", "These backups stay", "\n  "+h.lua+backupSuffix+"\n")
			editWantNames(t, h.lua, filepath.Base(h.lua)+backupSuffix)
			out, err = h.setup("", onlyRex)
			runWant(t, out, err, "Installed: Rex plugin.")
			h.rexState(Current)
			editWant(t, h.lua+backupSuffix, "mine", 0o644)
		}

		if _, err = h.uninstall("", UninstallOptions{Yes: true, Purge: purge}); err != nil {
			t.Fatal(err)
		}
		editPut(t, filepath.Join(h.LuaPlugin(), "mine.lua"), "mine", 0o644)
		before := h.snapshot()
		_, err = h.setup("", onlyRex)
		runWantErr(t, err, h.LuaPlugin()+" is there already")
		h.wantSnapshot(before)
	}
}

func TestRexPluginChecksTheServer(t *testing.T) {
	const unknown = "Setup can't check that Rex Server is 1.1 or later"
	h := newItemHome(t)
	out, err := h.setup("", SetupOptions{DryRun: true, Only: []string{"rex-plugin"}})
	runWant(t, out, err, unknown)
	doctorRex(t)
	out, err = h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}})
	runWant(t, out, err, "Installed: Rex plugin.")
	if strings.Contains(out, unknown) {
		t.Error(out)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin.")
}

// Other extensions stay in a folder that is no link.
func TestRexPluginBesideOtherExtensions(t *testing.T) {
	h := newItemHome(t)
	theirs := "require(\"extensions.mine\")\n"
	editPut(t, filepath.Join(h.extensions(), "mine.lua"), "mine", 0o644)
	editPut(t, h.init, theirs, 0o644)
	h.rexApply()
	editWant(t, h.init, theirs+rexBlock, 0o644)
	wantLoadable(t, h.Home)
}

func TestOtherExtensions(t *testing.T) {
	for code, want := range map[string]int{
		"": 0, "require(\"extensions.mine\")": 1, "require [[extensions.mine]]": 1, "require('extensions.raptorpack.other')": 1,
		"-- require(\"extensions.mine\")": 0, hubV1: 0, v3HomeLine: 0, rexBlock: 0,
		rexBlock + "require(\"extensions.mine\")": 1, "print(\"my extensions. All\")": 0, "local extensions = {} extensions.x()": 0,
		"dofile(\"/x/.config/rex/extensions/a.lua\")": 1, "dofile(\"/x/vscode/extensions/a.lua\")": 0,
	} {
		if got := otherExtensions([]byte(code)); len(got) != want {
			t.Errorf("%q: %v", code, got)
		}
	}
}
