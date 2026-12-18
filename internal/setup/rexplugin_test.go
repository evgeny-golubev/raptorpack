package setup

import (
	"os"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/assets"
)

const (
	rexBinary   = "/opt/my tools/raptorpack"
	rexBlock    = "-- raptorpack:begin\nrequire(\"raptorpack\").setup{ bin = \"/opt/my tools/raptorpack\", v1_actions = true }\n-- raptorpack:end\n"
	rexBlockOld = "-- raptorpack:begin\nrequire(\"raptorpack\").setup{ bin = \"/opt/my tools/raptorpack\" }\n-- raptorpack:end\n"
)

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
		"1.x in use":        {"require(\"extensions.rex-flow\")\n", "require(\"extensions.rex-flow\")\n" + rexBlockOld},
		"return in an `if`": {"if x then return end\n", "if x then return end\n" + rexBlock},
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			if c.before != "" {
				editPut(t, h.init, c.before, 0o644)
			}
			before := h.snapshot()
			h.rexState(Absent)
			h.rexApply()
			h.rexState(Current)
			editWant(t, h.init, c.after, 0o644)
			editWant(t, h.lua, string(assets.RexPlugin), 0o644)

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

func TestRexPluginFollowsV1Lines(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, "require(\"extensions.rex-sidecar\")\n", 0o644)
	h.rexApply()
	h.edit(h.init, "require(\"ext", "-- require(\"ext")
	h.rexState(Outdated)
	h.rexApply()
	h.rexState(Current)
	editWant(t, h.init, "-- require(\"extensions.rex-sidecar\")\n"+rexBlock, 0o644)
	h.edit(h.init, "-- require(\"ext", "require(\"ext")
	h.rexState(Outdated)
}

func TestRexPluginWithoutTheSwitch(t *testing.T) {
	h := newItemHome(t)
	editPut(t, h.init, "require(\"extensions.rex-hub\")\n", 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}})
	runWant(t, out, err, "Installed: Rex plugin.")
	editWant(t, h.init, "require(\"extensions.rex-hub\")\n"+rexBlockOld, 0o644)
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
	runWant(t, out, err, "Rex plugin: can't be changed and stays as it is: "+h.init+" ends with", "Nothing to change.")
	h.wantSnapshot(before)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin.")
	editWant(t, h.init, "return {}\n", 0o644)
	if _, err := os.Lstat(h.lua); !os.IsNotExist(err) {
		t.Errorf("raptorpack.lua: %v", err)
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
	runWant(t, out, err, "Rex plugin: can't be changed and stays as it is: ", "long bracket", "Nothing to change.")
	h.wantSnapshot(before)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin.")
	editWant(t, h.init, theirs, 0o644)
}

func TestLuaScan(t *testing.T) {
	for code, want := range map[string]struct{ usesV1, returns bool }{
		``:                                  {},
		`require("extensions.rex-sidecar")`: {usesV1: true},
		`local ok = pcall(require, 'extensions.rex-hub')`:                           {usesV1: true},
		`require [[extensions.rex-flow]]`:                                           {usesV1: true},
		`dofile(home .. "/.config/rex/extensions/rex-flow/x.lua")`:                  {usesV1: true},
		`print("--") require("extensions.rex-flow")`:                                {usesV1: true},
		`--[[ old ]] require("extensions.rex-flow")`:                                {usesV1: true},
		"---[[\nrequire(\"extensions.rex-flow\")\n--]]":                             {usesV1: true},
		`-- require("extensions.rex-flow")`:                                         {},
		`keys() -- require("extensions.rex-flow")`:                                  {},
		"--[[\nrequire(\"extensions.rex-flow\")\nreturn\n--]]":                      {},
		"--[==[\nreturn ]]\n]==]":                                                   {},
		"require(\"extensions.rex-resume\")\nrequire(\"extensions.rex-crab-pond\")": {},

		`return`:                           {returns: true},
		`local M = {} return M`:            {returns: true},
		"  return {\n\ta = 1,\n}\n-- end":  {returns: true},
		"return function()\n\treturn\nend": {returns: true},
		"function f()\nreturn 1\nend":      {},
		"for _ in x do if y then return elseif z then return else return end end": {},
		"while x do return end\nrepeat if y then return end until z":              {},
		"while x do f() end\nrepeat f() until z\nreturn":                          {returns: true},
		"print('it\\'s a return', \"\\\"return\")\nreturned = 1":                  {},
	} {
		if usesV1, returns := luaScan([]byte(code)); usesV1 != want.usesV1 || returns != want.returns {
			t.Errorf("%q: 1.x %t, return %t", code, usesV1, returns)
		}
	}
}

func TestLuaString(t *testing.T) {
	for in, want := range map[string]string{
		`/opt/é b/$(x)'`: `"/opt/é b/$(x)'"`,
		`a"]]\n`:         `"a\"]]\\n"`,
		"a\r\n1\x7f":     `"a\013\0101\127"`,
	} {
		if got := luaString(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}
