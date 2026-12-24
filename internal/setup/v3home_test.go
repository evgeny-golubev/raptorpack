package setup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	v3HomeLine = "require(\"extensions.raptorpack.config\")\n"
	// 2.0 switched 1.x off, then RaptorPack 3 switched 2.0 off.
	v3HomeInit = `-- Rex configuration

-- raptorpack:off require("extensions.rex-resume")
-- raptorpack:off require("extensions.rex-sidecar")
-- raptorpack:off require("extensions.rex-flow")
-- raptorpack:off require("extensions.rex-crab-pond")

-- Added by ` + "`annorex rex install`" + `. Remove these lines to remove Annorex.
require("annorex").setup{}
rex.bind("cmd+shift+alt+ctrl+a", "annorex_last")
-- raptorpack 3: -- raptorpack:begin
-- raptorpack 3: -- raptorpack3:off require("raptorpack").setup{ bin = "/opt/homebrew/bin/raptorpack", v1_actions = true }
-- raptorpack 3: -- raptorpack:end

-- RaptorPack 3 preview
-- raptorpack 3: require("extensions.raptorpack.config")
-- >>> raptorpack 3 >>>
` + v3HomeLine + `-- <<< raptorpack 3 <<<
`
	v3HomePlugin20  = "-- RaptorPack 2.0's Rex plugin\n"
	v3HomeInstalled = `{
  "Files": {
    "HOME/.config/rex/init.lua": {
      "Created": false,
      "Parents": null,
      "Items": {
        "plugin-pond": {"Off": ["-- raptorpack:off require(\"extensions.rex-crab-pond\")"]},
        "rex-plugin": {
          "Prefix": "--",
          "Blocks": ["require(\"raptorpack\").setup{ bin = \"/opt/homebrew/bin/raptorpack\", v1_actions = true }"]
        },
        "switch-from-1x": {
          "Off": [
            "-- raptorpack:off require(\"extensions.rex-resume\")",
            "-- raptorpack:off require(\"extensions.rex-sidecar\")",
            "-- raptorpack:off require(\"extensions.rex-flow\")"
          ]
        }
      }
    },
    "HOME/.config/rex/raptorpack.lua": {"Created": true, "Parents": null, "Items": {"rex-plugin": {"Sums": ["SUM"]}}}
  },
  "Links": {},
  "Folders": null
}
`
	v3HomeSetup = `{
 "backups": {},
 "items": {
  "bin-link": {"HOME/.local/bin/raptorpack": {"backup": true, "link": "CHECKOUT/bin/raptorpack"}},
  "extensions-link": {"HOME/.config/rex/extensions": {"backup": true, "link": "CHECKOUT"}},
  "rex-plugin": {"HOME/.config/rex/init.lua": true},
  "switch-from-2": {"HOME/.config/rex/init.lua": true}
 },
 "version": 1
}
`
	v3HomeSettings = "return {\n\ttabs = {\n\t\t\"changes\",\n\t},\n\twidth = 30,\n}\n"
)

// v3Home is the home folder of a user who went from 1.x to 2.0 and then to
// RaptorPack 3, which runs from a checkout outside it.
type v3Home struct {
	itemHome
	v3 string // the checkout
}

func newV3Home(t *testing.T) v3Home {
	t.Helper()
	h := newItemHome(t)
	outside := filepath.Dir(h.Home)
	v := v3Home{h, filepath.Join(outside, "raptorpack3")}
	fill := strings.NewReplacer("HOME", h.Home, "CHECKOUT", v.v3, "SUM", checksum([]byte(v3HomePlugin20)))

	older := filepath.Join(outside, "raptorpack3-stage2")
	for _, checkout := range []string{v.v3, older} {
		editPut(t, filepath.Join(checkout, "raptorpack", "config.lua"), "-- RaptorPack 3\n", 0o644)
		editPut(t, filepath.Join(checkout, "bin", "raptorpack"), "#!/bin/sh\nexit 1\n", 0o755)
		for _, name := range []string{"resume", "sidecar", "flow", "hub", "crab-pond"} {
			editPut(t, filepath.Join(checkout, "rex-"+name, "init.lua"), "-- 1.x\n", 0o644)
		}
	}
	bin := filepath.Join(h.Home, ".local", "bin", "raptorpack")
	h.link(v.v3, h.extensions())
	h.link(older, h.extensions()+backupSuffix)
	h.link(filepath.Join(v.v3, "bin", "raptorpack"), bin)
	h.link(filepath.Join(older, "bin", "raptorpack"), bin+backupSuffix)

	editPut(t, h.init, v3HomeInit, 0o644)
	editPut(t, filepath.Join(filepath.Dir(h.init), "annorex.lua"), "return { setup = function() end }\n", 0o644)
	editPut(t, h.RexPlugin(), v3HomePlugin20, 0o644)
	editPut(t, h.Installed(), fill.Replace(v3HomeInstalled), 0o600)
	editPut(t, filepath.Join(h.State, "setup.json"), fill.Replace(v3HomeSetup), 0o600)
	editPut(t, filepath.Join(h.Config, "settings.lua"), v3HomeSettings, 0o600)
	return v
}

// checkoutSnapshot is snapshot for the checkout.
func (h v3Home) checkoutSnapshot() string {
	h.t.Helper()
	checkout := h.itemHome
	checkout.Home, checkout.State = h.v3, filepath.Join(h.v3, ".local", "state", "raptorpack")
	return checkout.snapshot()
}

func (h itemHome) v3State(want State, reason string) {
	h.t.Helper()
	h.hookState("switch-from-3", rexBinary, want, reason)
}

var switchV3AndRex = SetupOptions{Yes: true, Only: []string{"switch-from-3", "rex-plugin"}}

const untilLinkedFolders = "the Rex plugin can't be installed over a linked extensions folder yet: Task 19"

// Setup leaves all as it is while the extensions folder is a link.
func TestV3HomeStaysAsItIs(t *testing.T) {
	h := newV3Home(t)
	before, checkout := h.snapshot(), h.checkoutSnapshot()
	out, err := h.setupFrom(rexBinary, "", SetupOptions{Yes: true})
	runWant(t, out, err, "Rex plugin: can't be changed and stays as it is: "+h.extensions()+" is a link to "+h.v3,
		"Switch from RaptorPack 3 is left alone, since it needs Rex plugin", "Nothing to change.")
	h.wantSnapshot(before)
	if h.checkoutSnapshot() != checkout {
		t.Error("the checkout changed")
	}
}

// Only the line of RaptorPack 3 goes off and comes on again. The 1.x lines stay
// off, though the checkout has their modules.
func TestV3HomeSwitch(t *testing.T) {
	t.Skip(untilLinkedFolders)
	h := newV3Home(t)
	checkout := h.checkoutSnapshot()
	h.v3State(Absent, "")
	h.switchState(Current, "")

	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err, "- "+v3HomeLine+"+ "+switchMarker+v3HomeLine, "Installed: Switch from RaptorPack 3, Rex plugin.", switchV3Note)
	editWant(t, h.init, strings.Replace(v3HomeInit, "\n"+v3HomeLine, "\n"+switchMarker+v3HomeLine, 1)+rexBlock, 0o644)
	h.v3State(Current, "")
	h.switchState(Current, "")
	h.rexState(Current)
	out, err = h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err, "Nothing to change.")

	h.edit(h.init, "\n"+switchMarker+v3HomeLine, "\n"+v3HomeLine)
	h.v3State(Absent, "")
	out, err = h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err, "Installed: Switch from RaptorPack 3.")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "- "+switchMarker+v3HomeLine+"+ "+v3HomeLine, "Removed: Rex plugin, Switch from RaptorPack 3.",
		"stay off", "\n  "+switchMarker+"require(\"extensions.rex-resume\")\n", "\n  "+pondOff)
	editWant(t, h.init, v3HomeInit, 0o644)
	h.v3State(Absent, "")
	if h.checkoutSnapshot() != checkout {
		t.Error("the checkout changed")
	}
	h.wantLink(h.extensions(), h.v3)
}

func TestV3SwitchWithoutTheCheckout(t *testing.T) {
	t.Skip(untilLinkedFolders)
	h := newV3Home(t)
	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err)
	if err := os.RemoveAll(h.v3); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "! It leaves line ", "Removed: Rex plugin, Switch from RaptorPack 3.", reloadRex)
	editWant(t, h.init, strings.Replace(v3HomeInit, "\n"+v3HomeLine, "\n"+switchMarker+v3HomeLine, 1), 0o644)
}

// The line of RaptorPack 3 stays off while the Rex plugin stays.
func TestV3SwitchStaysWithTheRexPlugin(t *testing.T) {
	t.Skip(untilLinkedFolders)
	h := newV3Home(t)
	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err)
	h.edit(h.init, "config\")\n-- raptorpack:end", "config\") -- mine\n-- raptorpack:end")
	_, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, "still installed: Rex plugin, Switch from RaptorPack 3.")
	h.v3State(Current, "")
}

func TestV3SwitchLeavesOtherForms(t *testing.T) {
	for line, reason := range map[string]string{
		"local v3 = " + v3HomeLine:                                                    "loads RaptorPack 3 in another way on line 2, which setup leaves alone",
		"require \"extensions.raptorpack.config\"\n":                                  "loads RaptorPack 3 in another way on line 2, ",
		"pcall(require, 'extensions.raptorpack.config')\n":                            "loads RaptorPack 3 in another way on line 2, ",
		"-- raptorpack:begin\n" + v3HomeLine:                                          "a \"raptorpack:begin\" marker without its",
		"-- raptorpack 3: -- raptorpack:begin\n" + v3HomeLine + "-- raptorpack:end\n": "line 4: damaged \"raptorpack:end\" marker",
	} {
		h := newItemHome(t)
		editPut(t, h.init, "theirs()\n"+line, 0o644)
		h.v3State(Unavailable, reason)
		_, err := h.setupFrom(rexBinary, "", SetupOptions{Yes: true, Only: []string{"switch-from-3"}})
		runWantErr(t, err, "Switch from RaptorPack 3 can't be installed: "+h.init)
		editWant(t, h.init, "theirs()\n"+line, 0o644)
	}
}

// The line in our own block isn't RaptorPack 3's.
func TestNoV3Switch(t *testing.T) {
	for _, init := range []string{
		"", "-- " + v3HomeLine, "-- raptorpack 3: " + v3HomeLine, "require(\"extensions.raptorpack.configs\")\n",
		"-- raptorpack:begin\n" + v3HomeLine + "-- raptorpack:end\n",
	} {
		h := newItemHome(t)
		editPut(t, h.init, init, 0o644)
		items, err := Items(NewEnv(h.Paths, rexBinary))
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(items, func(it Item) bool { return it.ID == "switch-from-3" }) {
			t.Errorf("%q: a switch-from-3 item", init)
		}
	}
}

func TestNoV3SwitchInATrial(t *testing.T) {
	normal, trial := newTrial(t)
	editPut(t, normal.init, v3HomeLine, 0o644)
	_, err := trial.setup("", SetupOptions{Yes: true, Only: []string{"switch-from-3"}})
	runWantErr(t, err, "Switch from RaptorPack 3 can't be installed: "+notInTrial())
	out, err := trial.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Switch from RaptorPack 3: can't be installed: "+notInTrial())
	if data, err := os.ReadFile(normal.init); err != nil || string(data) != v3HomeLine {
		t.Errorf("init.lua: %s, %v", data, err)
	}
}
