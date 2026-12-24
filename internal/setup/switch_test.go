package setup

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var switchAndRex = []string{"switch-from-1x", "rex-plugin"}

const (
	pondLine = "require(\"extensions.rex-crab-pond\")\n"
	pondOff  = switchMarker + pondLine
)

// newV1Clone has 1.x in a real extensions folder.
func newV1Clone(t *testing.T) itemHome {
	t.Helper()
	h := newItemHome(t)
	h.putV1()
	return h
}

func (h itemHome) putV1() {
	h.t.Helper()
	for _, name := range []string{"resume", "sidecar", "flow", "hub", "crab-pond"} {
		editPut(h.t, filepath.Join(h.extensions(), "rex-"+name, "init.lua"), "-- 1.x\n", 0o644)
	}
}

// switchItem finds the item anew each time, as a new process would.
func (h itemHome) switchItem() (Item, bool) {
	h.t.Helper()
	items, err := Items(NewEnv(h.Paths, rexBinary))
	if err != nil {
		h.t.Fatal(err)
	}
	i := slices.IndexFunc(items, func(it Item) bool { return it.ID == "switch-from-1x" })
	if i < 0 {
		return Item{}, false
	}
	return items[i], true
}

func (h itemHome) switchState(want State, reason string) {
	h.t.Helper()
	it, ok := h.switchItem()
	if !ok {
		h.t.Fatal("no switch-from-1x item")
	}
	if got, why := it.State(); got != want || !strings.Contains(why, reason) {
		h.t.Errorf("state %s (%s), want %s (%s)", got, why, want, reason)
	}
}

func TestSwitchFrom1x(t *testing.T) {
	const (
		sidecar = "require(\"extensions.rex-sidecar\")\n"
		flow    = "require(\"extensions.rex-flow\")\n"
		hub     = "require(\"extensions.rex-hub\")\n"
		resume  = "require(\"extensions.rex-resume\")\n"
		off     = "-- raptorpack:off "
	)
	for name, c := range map[string]struct{ before, after string }{
		"sidecar":       {sidecar, off + sidecar},
		"flow":          {flow, off + flow},
		"hub":           {hub, off + hub},
		"resume":        {resume, off + resume},
		"pond":          {pondLine, pondOff},
		"all five":      {pondLine + resume + sidecar + "keys()\n" + flow + hub, pondOff + off + resume + off + sidecar + "keys()\n" + off + flow + off + hub},
		"single quotes": {"require('extensions.rex-flow')\n", off + "require('extensions.rex-flow')\n"},
		"spaces":        {"if x then\n\trequire ( \"extensions.rex-hub\" ) ;\nend\n", "if x then\n" + off + "\trequire ( \"extensions.rex-hub\" ) ;\nend\n"},
		"already commented": {"-- require(\"extensions.rex-sidecar\")\n" + flow,
			"-- require(\"extensions.rex-sidecar\")\n" + off + flow},
	} {
		t.Run(name, func(t *testing.T) {
			h := newV1Clone(t)
			editPut(t, h.init, c.before, 0o644)
			before := h.snapshot()
			h.switchState(Absent, "")

			out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
			runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.", stopV1Watchers, "restart to talk")
			editWant(t, h.init, c.after+rexBlock, 0o644)
			h.switchState(Current, "")
			h.rexState(Current)
			out, err = h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
			runWant(t, out, err, "Nothing to change.")

			out, err = h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.", reloadRex)
			h.wantSnapshot(before)
		})
	}
}

// A beta's switch left the line of rex-resume active, which fails once a pull
// removed rex-resume.
func TestSwitchAfterABeta(t *testing.T) {
	const (
		resume  = "require(\"extensions.rex-resume\")\n"
		sidecar = "require(\"extensions.rex-sidecar\")\n"
		off     = "-- raptorpack:off "
	)
	h := newV1Clone(t)
	editPut(t, h.init, sidecar, 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	h.edit(h.init, off, resume+off)
	h.switchState(Outdated, "has a 1.x line that is active again")
	h.rexState(Current)

	out, err = h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x.\n", "the lines of rex-resume and rex-crab-pond too")
	editWant(t, h.init, off+resume+off+sidecar+rexBlock, 0o644)
	h.rexState(Current)

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, resume+sidecar, 0o644)
}

// The pond's line comes and goes with the others, and its setting is the user's.
func TestSwitchLeavesThePondSetting(t *testing.T) {
	for name, settings := range map[string]string{
		"none": "", "on": "[pond]\nauto_show = true\n", "off": "[pond]\nauto_show = false\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newV1Clone(t)
			editPut(t, h.init, pondLine, 0o644)
			want := func() {
				t.Helper()
				if settings != "" {
					editWant(t, h.Settings(), settings, 0o644)
				} else if _, err := os.Lstat(h.Settings()); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s: %v", h.Settings(), err)
				}
			}
			if settings != "" {
				editPut(t, h.Settings(), settings, 0o644)
			}
			out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
			runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
			editWant(t, h.init, pondOff+rexBlock, 0o644)
			want()
			out, err = h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
			editWant(t, h.init, pondLine, 0o644)
			want()
		})
	}
}

func TestSwitchKeepsTheBytes(t *testing.T) {
	h := newV1Clone(t)
	theirs := "local x = 1\r\n  require(\"extensions.rex-flow\")\r\nkeys()"
	editPut(t, h.init, theirs, 0o600)
	before := h.snapshot()
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"switch-from-1x"}})
	runWant(t, out, err, "Installed: Switch from 1.x.")
	editWant(t, h.init, "local x = 1\r\n-- raptorpack:off   require(\"extensions.rex-flow\")\r\nkeys()", 0o600)

	// The Rex plugin follows on its own.
	h.rexState(Absent)
	h.rexApply()
	editWant(t, h.init, "local x = 1\r\n-- raptorpack:off   require(\"extensions.rex-flow\")\r\nkeys()\r\n"+
		strings.ReplaceAll(strings.TrimSuffix(rexBlock, "\n"), "\n", "\r\n"), 0o600)

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	h.wantSnapshot(before)
}

func TestSwitchShowsItsChange(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
	before := h.snapshot()
	out, err := h.setup("", SetupOptions{DryRun: true, Only: switchAndRex})
	runWant(t, out, err, "== Switch from 1.x\nChange "+h.init+"\n- require(\"extensions.rex-flow\")\n+ -- raptorpack:off require(\"extensions.rex-flow\")\n",
		"v1_actions = true", "Nothing was changed.")
	h.wantSnapshot(before)
}

func TestSwitchLeavesOtherForms(t *testing.T) {
	local := "local flow = require(\"extensions.rex-flow\")\n"
	t.Run("only those", func(t *testing.T) {
		h := newV1Clone(t)
		editPut(t, h.init, local+"pcall(require, 'extensions.rex-hub')\n", 0o644)
		before := h.snapshot()
		h.switchState(Unavailable, "on lines 1, 2, which setup leaves alone")
		_, err := h.setup("", SetupOptions{Yes: true, Only: []string{"switch-from-1x"}})
		runWantErr(t, err, "Switch from 1.x can't be installed: "+h.init+" loads 1.x in another way on lines 1, 2")

		out, err := h.setup("", SetupOptions{Yes: true})
		runWant(t, out, err, "Switch from 1.x: can't be installed: ", "Installed: Rex plugin.")
		editWant(t, h.init, local+"pcall(require, 'extensions.rex-hub')\n"+rexBlockOld, 0o644)
		_, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, "", err)
		h.wantSnapshot(before)
	})
	t.Run("over two lines", func(t *testing.T) {
		h := newV1Clone(t)
		editPut(t, h.init, "local flow =\n  require(\"extensions.rex-flow\")\n", 0o644)
		h.switchState(Unavailable, "loads 1.x in another way on line 2,")
	})
	t.Run("beside a plain line", func(t *testing.T) {
		h := newV1Clone(t)
		editPut(t, h.init, local+"require(\"extensions.rex-sidecar\")\n", 0o644)
		before := h.snapshot()
		out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
		runWant(t, out, err, "! It also loads 1.x in another way on line 1, which setup leaves alone.")
		// 1.x is still active, so the Rex plugin doesn't define its actions.
		editWant(t, h.init, local+"-- raptorpack:off require(\"extensions.rex-sidecar\")\n"+rexBlockOld, 0o644)
		h.switchState(Current, "")
		h.rexState(Current)
		_, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, "", err)
		h.wantSnapshot(before)
	})
}

func TestSwitchNothingToDo(t *testing.T) {
	for name, init := range map[string]string{
		"no init.lua":     "",
		"only commented":  "-- require(\"extensions.rex-flow\")\n--[[\nrequire(\"extensions.rex-hub\")\n]]\n",
		"our block's bin": "-- raptorpack:begin\nrequire(\"raptorpack\").setup{ bin = \"/Users/me/rex-flow/raptorpack\" }\n-- raptorpack:end\n",
	} {
		t.Run(name, func(t *testing.T) {
			h := newV1Clone(t)
			if init != "" {
				editPut(t, h.init, init, 0o644)
			}
			if _, ok := h.switchItem(); ok {
				t.Error("a switch-from-1x item")
			}
		})
	}
}

func TestSwitchFollowsTheLines(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\nrequire(\"extensions.rex-sidecar\")\n", 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")

	// The user loads 1.x again, and with a new line too.
	h.edit(h.init, "-- raptorpack:off require(\"extensions.rex-flow", "require(\"extensions.rex-flow")
	h.edit(h.init, "-- raptorpack:begin", "require('extensions.rex-hub')\n-- raptorpack:begin")
	h.switchState(Outdated, "has a 1.x line that is active again")
	h.rexState(Outdated)
	// The Rex plugin is as it will be after the switch.
	out, err = h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x.\n")
	editWant(t, h.init, "-- raptorpack:off require(\"extensions.rex-flow\")\n-- raptorpack:off require(\"extensions.rex-sidecar\")\n"+
		"-- raptorpack:off require('extensions.rex-hub')\n"+rexBlock, 0o644)
	h.rexState(Current)

	// Once the user undid all of it, nothing of it is there, and the Rex plugin
	// leaves the 1.x actions to 1.x again.
	h.edit(h.init, "-- raptorpack:off require('extensions.rex-hub')\n", "")
	h.edit(h.init, "-- raptorpack:off require(\"extensions.rex-sidecar\")\n", "")
	h.edit(h.init, "-- raptorpack:off ", "mine()\n")
	h.switchState(Absent, "")
	h.rexState(Outdated)
	out, _, err = h.refresh("", true, false)
	runWant(t, out, err, "Installed: Rex plugin.")
	editWant(t, h.init, "mine()\nrequire(\"extensions.rex-flow\")\n"+rexBlockOld, 0o644)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, "mine()\nrequire(\"extensions.rex-flow\")\n", 0o644)
}

func TestSwitchUninstallLeavesEditedLines(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\nrequire(\"extensions.rex-sidecar\")\n", 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	h.edit(h.init, "-- raptorpack:off require(\"extensions.rex-flow\")", "-- raptorpack:off flow is gone")
	h.switchState(Current, "")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, "-- raptorpack:off flow is gone\nrequire(\"extensions.rex-sidecar\")\n", 0o644)
	h.switchState(Absent, "")
}

// Uninstall leaves a marked line that would no longer be a statement of its
// own where it is now, and says so.
func TestSwitchUninstallLeavesALineThatWouldBreakTheCode(t *testing.T) {
	const (
		flow    = "require(\"extensions.rex-flow\")\n"
		sidecar = "require(\"extensions.rex-sidecar\")\n"
		off     = "-- raptorpack:off "
		note    = "! It leaves line 3 commented out, since the code around changed and putting 1.x back there would break it."
	)
	h := newV1Clone(t)
	editPut(t, h.init, flow+sidecar, 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	h.edit(h.init, off+sidecar, "local x =\n"+off+sidecar+"  42\n")
	h.switchState(Current, "")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Change "+h.init+"\n- "+off+"require(\"extensions.rex-flow\")\n+ require(\"extensions.rex-flow\")\n"+note,
		"Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, flow+"local x =\n"+off+sidecar+"  42\n", 0o644)
	h.switchState(Absent, "")

	t.Run("only that line", func(t *testing.T) {
		h := newV1Clone(t)
		editPut(t, h.init, flow, 0o644)
		out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
		runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
		h.edit(h.init, off+flow, "local x =\n"+off+flow+"  42\n")

		out, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "Leave "+h.init+" as it is\n! It leaves line 2 commented out, ",
			"Removed: Rex plugin, Switch from 1.x.")
		editWant(t, h.init, "local x =\n"+off+flow+"  42\n", 0o644)
	})
}

// The 1.x lines stay commented out while the Rex plugin stays.
func TestSwitchStaysWithTheRexPlugin(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	h.edit(h.init, "v1_actions = true", "v1_actions = true, mine = 1")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, "still installed: Rex plugin, Switch from 1.x.")
	runWant(t, out, nil, "Switch from 1.x stays too, since the Rex plugin stays.")
	h.switchState(Current, "")

	h.edit(h.init, ", mine = 1", "")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
}

// Uninstall puts back only the lines that the switch commented out.
func TestSwitchUninstallLeavesALineEditedToAnother(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\nrequire(\"extensions.rex-sidecar\")\n", 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	h.edit(h.init, "rex-flow", "rex-hub")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, "-- raptorpack:off require(\"extensions.rex-hub\")\nrequire(\"extensions.rex-sidecar\")\n", 0o644)
	h.switchState(Absent, "")
}

// Setup again lists the line that it comments out, and not a marked one that
// the user edited.
func TestSwitchAgainLeavesALineEditedToAnother(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	h.edit(h.init, "rex-flow\")\n", "rex-hub\")\nrequire(\"extensions.rex-sidecar\")\n")
	out, err = h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, "-- raptorpack:off require(\"extensions.rex-hub\")\nrequire(\"extensions.rex-sidecar\")\n", 0o644)
}

// A line that the user adds while setup asks is commented out and listed, so
// uninstall puts it back too.
func TestSwitchListsALineAddedMeanwhile(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
	before := "require(\"extensions.rex-flow\")\nrequire(\"extensions.rex-sidecar\")\n"
	items, err := Items(NewEnv(h.Paths, rexBinary))
	if err != nil {
		t.Fatal(err)
	}
	editPut(t, h.init, before, 0o644)
	err = install(items, SetupOptions{Yes: true, Only: []string{"switch-from-1x"}}, strings.NewReader(""), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	editWant(t, h.init, "-- raptorpack:off require(\"extensions.rex-flow\")\n-- raptorpack:off require(\"extensions.rex-sidecar\")\n", 0o644)

	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Switch from 1.x.")
	editWant(t, h.init, before, 0o644)
}

func TestSwitchLinesDeletedByHand(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	h.edit(h.init, "-- raptorpack:off require(\"extensions.rex-flow\")\n", "")
	h.switchState(Unavailable, "loads nothing of 1.x")

	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.", "Deleted RaptorPack's settings and state.")
	editWant(t, h.init, "", 0o644)
	if _, ok := h.switchItem(); ok {
		t.Error("a switch-from-1x item")
	}
}

// A line that was off before, such as by 2.0, needs no question and stays off at
// uninstall.
func TestSwitchLeavesLinesThatWereOff(t *testing.T) {
	const (
		flow    = switchMarker + "require(\"extensions.rex-flow\")\n"
		sidecar = "require(\"extensions.rex-sidecar\")\n"
	)
	h := newV1Clone(t)
	editPut(t, h.init, flow+sidecar, 0o644)
	h.switchState(Absent, "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	editWant(t, h.init, flow+switchMarker+sidecar+rexBlock, 0o644)
	h.switchState(Current, "")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, flow+sidecar, 0o644)

	for _, theirs := range []string{flow, flow + "local s = require(\"extensions.rex-sidecar\")\n"} {
		editPut(t, h.init, theirs, 0o644)
		h.switchState(Current, "")
		out, err = h.setup("", SetupOptions{Yes: true, Only: []string{"switch-from-1x"}})
		runWant(t, out, err, "Nothing to change.")
		editWant(t, h.init, theirs, 0o644)
	}
}

// The Rex plugin that is current while 1.x is on again defines the 1.x actions
// once a refresh switches 1.x off again.
func TestSwitchAgainInRefresh(t *testing.T) {
	h := newV1Clone(t)
	flow, sidecar := "require(\"extensions.rex-flow\")\n", "require(\"extensions.rex-sidecar\")\n"
	editPut(t, h.init, flow+sidecar, 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	h.edit(h.init, "-- raptorpack:off "+sidecar, sidecar)
	out, err = h.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}})
	runWant(t, out, err, "Installed: Rex plugin.")
	editWant(t, h.init, "-- raptorpack:off "+flow+sidecar+rexBlockOld, 0o644)
	h.switchState(Outdated, "active again")

	out, _, err = h.refresh("", true, false)
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	editWant(t, h.init, "-- raptorpack:off "+flow+"-- raptorpack:off "+sidecar+rexBlock, 0o644)
}

// A 1.x line that the user adds while setup asks is in the switch's plan, and
// the Rex plugin leaves the 1.x actions to 1.x then.
func TestSwitchLineAddedMeanwhile(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
	items, err := Items(NewEnv(h.Paths, rexBinary))
	if err != nil {
		t.Fatal(err)
	}
	items = slices.DeleteFunc(items, func(it Item) bool { return !slices.Contains(switchAndRex, it.ID) })
	editPut(t, h.init, "require(\"extensions.rex-flow\")\nlocal hub = require(\"extensions.rex-hub\")\n", 0o644)
	jobs, _, err := dialog{out: io.Discard, yes: true}.review(items)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("%d jobs, %v", len(jobs), err)
	}
	for _, s := range jobs[1].plan {
		if s.file.Path == h.init && strings.Contains(string(s.after), "v1_actions") {
			t.Errorf("the Rex plugin defines the 1.x actions beside 1.x:\n%s", s.after)
		}
	}
}

// Uninstall puts back only a line that Rex can load, and names the others.
func TestSwitchUninstallLeavesALineWithoutItsModule(t *testing.T) {
	const (
		flow = "require(\"extensions.rex-flow\")\n"
		hub  = "require(\"extensions.rex-hub\")\n"
		note = " commented out, since "
	)
	h := newV1Clone(t)
	editPut(t, h.init, flow+hub, 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	if err := os.RemoveAll(filepath.Join(h.extensions(), "rex-hub")); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "! It leaves line 2"+note+h.extensions()+" doesn't have", "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, h.init, flow+switchMarker+hub, 0o644)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "were off before, and stay off. To turn one on, delete `-- raptorpack:off` in front of it:\n  "+switchMarker+hub)
	editWant(t, h.init, flow+switchMarker+hub, 0o644)
}

func TestExtensionsFolder(t *testing.T) {
	h := newV1Clone(t)
	r := h.item().record
	if got := r.extensionsFolder(); got != h.extensions() {
		t.Errorf("without a link: %s", got)
	}
	for target, want := range map[string]string{"/v3": "/v3", "../../v3": filepath.Join(h.Home, "v3")} {
		r.Replaced[h.extensions()] = target
		if got := r.extensionsFolder(); got != want {
			t.Errorf("%q: %s, want %s", target, got, want)
		}
	}
	const line = "require(\"extensions.rex-flow\")"
	single := t.TempDir()
	editPut(t, filepath.Join(single, "rex-flow.lua"), "", 0o644)
	for folder, want := range map[string]bool{h.extensions(): true, single: true, t.TempDir(): false} {
		if got := hasModule(folder, line); got != want {
			t.Errorf("%s has it: %t, want %t", folder, got, want)
		}
	}
}

func TestSwitchUnavailable(t *testing.T) {
	h := newV1Clone(t)
	editPut(t, h.init, "--[===[ x ]===]\nrequire(\"extensions.rex-flow\")\n", 0o644)
	h.switchState(Unavailable, "long bracket")
	editPut(t, h.init, "-- raptorpack:begin\nrequire(\"extensions.rex-flow\")\n", 0o644)
	h.switchState(Unavailable, h.init+": a \"raptorpack:begin\" marker without its")
}

func TestScanV1(t *testing.T) {
	for code, want := range map[string]foundLines{
		"require(\"extensions.rex-flow\")\nkeys()\nrequire 'extensions.rex-hub'\n":                                    {bare: []int{0}, others: []int{3}},
		"require('extensions.rex-resume')\nlocal r = require(\"extensions.rex-resume\")\n":                            {bare: []int{0}, others: []int{2}},
		"require \"extensions.rex-crab-pond\"\n" + pondLine + pondOff:                                                 {bare: []int{1}, others: []int{1}, marked: 1},
		"x = [[\nrequire(\"extensions.rex-flow\")\n]]\n":                                                              {others: []int{1}},
		"--[[\nrequire(\"extensions.rex-flow\")\n]]\n":                                                                {},
		"-- raptorpack:off require(\"extensions.rex-flow\")\n":                                                        {marked: 1},
		"require(\"extensions.rex-flow\") require(\"extensions.rex-hub\")\n":                                          {others: []int{1}},
		"require(\"extensions.rex-flow.core\")\n":                                                                     {others: []int{1}},
		"require(\"extensions.rex-flow')\n":                                                                           {},
		"-- raptorpack:off require(\"extensions.rex-flow\") -- old\n":                                                 {},
		"-- raptorpack:begin\nrequire(\"raptorpack\").setup{ bin = \"/x/rex-flow/raptorpack\" }\n-- raptorpack:end\n": {},
		"local flow =\nrequire(\"extensions.rex-flow\")\n":                                                            {others: []int{2}},
		"local flow = -- why\nrequire(\"extensions.rex-flow\")\n":                                                     {others: []int{2}},
		"pcall(\nrequire(\"extensions.rex-flow\")\n)\n":                                                               {others: []int{2}},
		"return\nrequire(\"extensions.rex-flow\")\n":                                                                  {others: []int{2}},
		"x = a and\nrequire(\"extensions.rex-flow\")\n":                                                               {others: []int{2}},
		"require(\"extensions.rex-flow\")\n.setup()\n":                                                                {others: []int{1}},
		"require(\"extensions.rex-flow\")\n(f)()\n":                                                                   {others: []int{1}},
		"require(\"extensions.rex-flow\")\n--[[ x ]] or y\n":                                                          {others: []int{1}},
		"x = 1 -- =\nrequire(\"extensions.rex-flow\")\n--[[ ( ]] keys()\n":                                            {bare: []int{1}},
		"f(\"a\")\r\nrequire(\"extensions.rex-flow\");\r\nend":                                                        {bare: []int{1}},
	} {
		got := familySwitch.scan([]byte(code))
		if !slices.Equal(got.bare, want.bare) || !slices.Equal(got.others, want.others) || got.marked != want.marked {
			t.Errorf("%q: %+v, want %+v", code, got, want)
		}
	}
}

// stopV1Watchers stops only the three watchers that 1.x starts, and the sh loops
// around them.
func TestStopV1Watchers(t *testing.T) {
	pattern, ok := strings.CutPrefix(stopV1Watchers, "pkill -f '")
	pattern, ok2 := strings.CutSuffix(pattern, "'")
	if !ok || !ok2 || strings.Contains(pattern, "'") {
		t.Fatalf("stopV1Watchers isn't pkill -f '<pattern>': %s", stopV1Watchers)
	}
	// pkill reads an extended regexp, which RE2 reads the same way here.
	re := regexp.MustCompile(pattern)

	// As ps shows them, from rex.exec.start in the init.lua of v1.10.0.
	const rex = "/Users/me/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"
	commands := func(extension, log string) []string {
		process := rex + " --autostart=false do --all /Users/me/.config/rex/extensions/" + extension + "/watcher.lua"
		loop := `/bin/sh -c mkdir -p ~/.config/rex/state; for i in 1 2 3 4 5 6 7 8 9 10; do "$@" && break; sleep 1; done 2>>~/.config/rex/state/` +
			log + ".log sh " + process
		return []string{process, loop}
	}
	for _, c := range []struct {
		extension, log string
		stopped        bool
	}{
		{"rex-sidecar", "rex-sidecar", true},
		{"rex-flow", "rex-flow", true},
		{"rex-resume", "sessions", false},
		{"rex-crab-pond", "rex-crab-pond", true},
	} {
		for _, command := range commands(c.extension, c.log) {
			if re.MatchString(command) != c.stopped {
				t.Errorf("stopped %v, want %v: %s", !c.stopped, c.stopped, command)
			}
		}
	}
	if daemon := "/opt/homebrew/bin/raptorpack daemon"; re.MatchString(daemon) {
		t.Errorf("stopped: %s", daemon)
	}
}
