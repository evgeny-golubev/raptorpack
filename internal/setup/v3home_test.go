package setup

import (
	"cmp"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/assets"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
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

// v3Agents are the items for the agents that the user has from RaptorPack 3.
var v3Agents = []string{
	"hooks-claude", "hooks-codex", "hooks-agy", "hooks-pi", "statusline-agy", "skills-codex", "skills-agy", "skills-cursor",
}

// addAgents installs RaptorPack 3's parts for the agents beside the user's own,
// also over those of 2.0. It returns the files.
func (h v3Home) addAgents(over20 bool) (files []string) {
	h.t.Helper()
	for program, version := range map[string]string{
		"claude": "2.1.347", "codex": "codex-cli 0.177.4", "agy": "1.5.22", "pi": "0.62.0", "cursor-agent": "2026.12.01",
	} {
		hookStub(h.t, program, version, "0")
	}
	type parts = map[string]map[string]any
	setupJSON := filepath.Join(h.State, "setup.json")
	var setup, installed map[string]any
	for path, v := range map[string]*map[string]any{setupJSON: &setup, h.Installed(): &installed} {
		data, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(data, v)
		}
		if err != nil {
			h.t.Fatal(err)
		}
	}
	listed := parts{}
	// RaptorPack 3 names the link in ~/.local/bin, which 2.5 would follow.
	const binary20 = "/opt/homebrew/bin/raptorpack"
	binary := filepath.Join(h.Home, ".local", "bin", "raptorpack")
	settings := map[string]string{
		h.json: strings.Replace(runSettings, ",\n  \"statusLine\": {\"type\": \"command\", \"command\": \"mine\"}", "", 1),
	}
	for _, id := range v3Agents {
		old := h.hookItem(id, binary20)
		listed[id] = map[string]any{}
		for _, c := range old.changes {
			files = append(files, c.path)
			rec := fileRecord{Created: c.whole != nil, Items: map[string]ours{id: {Sums: []string{checksum([]byte("2.0"))}}}}
			var part any
			if c.whole != nil {
				text := string(header(c.whole)) + "\n---\nRaptorPack 3\n"
				editPut(h.t, c.path, text, 0o644)
				part = map[string]any{"sum": v3Sum([]byte(text))}
				if id == "hooks-pi" {
					part = map[string]any{"sums": []string{v3Sum([]byte(text))}}
				}
			} else {
				rec.Items[id] = c.ours
				data := []byte(cmp.Or(settings[c.path], "{\"mine\": {\"a\": 1}}\n"))
				var sums, commands []any
				made := []string{}
				for _, e := range c.ours.Entries {
					text, _ := jsonText(e.Value)
					text = []byte(strings.Replace(string(text), binary20, binary, 1))
					if group, ok := e.Value.(hookGroup); ok {
						command := strings.Replace(group.Hooks[0].Command, binary20, binary, 1)
						commands = append(commands, map[string]string{"new": command})
					}
					e.Value = json.RawMessage(text)
					out, parents, err := jsonAdd(data, e)
					if err != nil {
						h.t.Fatal(err)
					}
					data, rec.Parents = out, jsonParentsMerge(rec.Parents, parents)
					sums = append(sums, v3Sum(v3Canon(text)))
					for _, p := range parents {
						if p.Created {
							path, _ := jsonText(p.Path)
							made = append(made, string(path))
						}
					}
				}
				editPut(h.t, c.path, string(data), 0o600)
				part = map[string]any{"entries": sums, "made": made}
				if len(made) == 0 {
					part = map[string]any{"entries": sums, "made": map[string]any{}}
				}
				switch id {
				case "hooks-codex":
					part = map[string]any{"commands": commands}
				case "statusline-agy":
					part = true
				}
			}
			listed[id][c.path] = part
			if over20 && id != "statusline-agy" {
				installed["Files"].(map[string]any)[c.path] = rec
			}
		}
	}
	items := setup["items"].(map[string]any)
	maps.Copy(items["switch-from-2"].(map[string]any), listed["hooks-codex"])
	delete(listed, "hooks-codex")
	for id, part := range listed {
		items[id] = part
	}
	for path, v := range map[string]any{setupJSON: setup, h.Installed(): installed} {
		data, err := json.Marshal(v)
		if err != nil {
			h.t.Fatal(err)
		}
		editPut(h.t, path, string(data), 0o600)
	}
	return files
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

// Only the line of RaptorPack 3 goes off and comes on again. The 1.x lines stay
// off, though the checkout has their modules.
func TestV3HomeSwitch(t *testing.T) {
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

// A file kept the link away in an earlier uninstall, and is there again after the
// questions of this one. The lines that load what is behind the link stay off.
func TestV3SwitchStaysWhileTheLinkIsAway(t *testing.T) {
	h := newV3Home(t)
	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err)
	mine := filepath.Join(h.extensions(), "mine.lua")
	putMine := func() error { return os.WriteFile(mine, nil, 0o600) }
	removeMine := func() {
		t.Helper()
		if err := os.Remove(mine); err != nil {
			t.Fatal(err)
		}
	}
	if err := putMine(); err != nil {
		t.Fatal(err)
	}
	const blocked = " and now is a folder with mine.lua in it"
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, blocked)
	runWant(t, out, nil, "Removed: Rex plugin.")

	removeMine()
	var b strings.Builder
	err = loadable(t, h.Home, func() error {
		return Uninstall(NewEnv(h.Paths, rexBinary), UninstallOptions{Yes: true}, stopping(putMine), strings.NewReader(""), &b)
	})
	runWantErr(t, err, "Switch from RaptorPack 3: what it switched off is behind a link that isn't back")
	runWantErr(t, err, h.extensions()+" was a link to "+h.v3+blocked)
	runWant(t, b.String(), nil, "Not removed: Switch from RaptorPack 3.")
	h.v3State(Current, "")

	removeMine()
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Switch from RaptorPack 3.")
	editWant(t, h.init, v3HomeInit, 0o644)
	h.wantLink(h.extensions(), h.v3)
}

func TestV3SwitchWithoutTheCheckout(t *testing.T) {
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

// setupV3 is setup, uninstallV3 uninstall, where Rex can load its configuration
// before each write.
func (h v3Home) setupV3(o SetupOptions) (out string, err error) {
	h.t.Helper()
	err = loadable(h.t, h.Home, func() (err error) {
		out, err = h.setupFrom(rexBinary, "", o)
		return err
	})
	return out, err
}

func (h v3Home) uninstallV3(answers string) (out string, err error) {
	h.t.Helper()
	err = loadable(h.t, h.Home, func() (err error) {
		out, err = h.uninstall(answers, UninstallOptions{Yes: answers == ""})
		return err
	})
	return out, err
}

// afterwards is the snapshot that uninstall has to lead to: all as it is now,
// but for what 2.0 had installed.
func (h v3Home) afterwards() string {
	h.t.Helper()
	want := h.snapshot()
	for path, mode := range map[string]string{h.RexPlugin(): "-rw-r--r--", h.Installed(): "-rw-------"} {
		data, err := os.ReadFile(path)
		file := path + " " + mode + " " + string(data) + "\n"
		if err != nil || !strings.Contains(want, file) {
			h.t.Fatalf("no %s: %v", path, err)
		}
		want = strings.Replace(want, file, "", 1)
	}
	return want
}

// wantBack takes what afterwards and checkoutSnapshot returned before setup.
func (h v3Home) wantBack(home, checkout string) {
	h.t.Helper()
	h.wantSnapshot(home)
	h.wantCheckout(checkout)
	h.wantLink(h.extensions(), h.v3)
	if _, err := os.Lstat(h.Installed()); !os.IsNotExist(err) {
		h.t.Errorf("%s: %v", h.Installed(), err)
	}
}

func (h v3Home) wantCheckout(want string) {
	h.t.Helper()
	if h.checkoutSnapshot() != want {
		h.t.Error("the checkout changed")
	}
}

const (
	v3HomeOff  = "\n" + switchMarker + v3HomeLine
	hubV1      = "require(\"extensions.rex-hub\")\n"
	v3Init1x   = v3HomeInit + hubV1 // a 1.x line that only 2.5 switches off
	stillThere = "still installed: Switch from 1.x, Switch from RaptorPack 3."
)

func TestV3HomeLoadable(t *testing.T) {
	h := newV3Home(t)
	before, back, checkout := h.snapshot(), h.afterwards(), h.checkoutSnapshot()
	out, err := h.setupV3(SetupOptions{DryRun: true})
	runWant(t, out, err, "Replace the link "+h.extensions()+" -> "+h.v3+" with a folder\n", "Nothing was changed.")
	h.wantSnapshot(before)
	out, err = h.setupV3(SetupOptions{Yes: true})
	runWant(t, out, err, "Installed: Switch from RaptorPack 3, Rex plugin")
	h.wantCheckout(checkout)
	out, err = h.uninstallV3("")
	runWant(t, out, err, "Put back the link "+h.extensions()+" -> "+h.v3+" in place of the folder")
	h.wantBack(back, checkout)
}

// The link to a checkout is made in the new folder, not behind the old link.
func TestV3HomeDev(t *testing.T) {
	h := newV3Home(t)
	binary, lua := h.devCheckout()
	dev := v3Home{h.itemHome, filepath.Dir(filepath.Dir(binary))}
	back, v3, checkout := h.afterwards(), h.checkoutSnapshot(), dev.checkoutSnapshot()
	for _, isDev := range []bool{true, false, true} {
		var out string
		err := loadable(t, h.Home, func() (err error) {
			out, err = h.setupFrom(binary, "", SetupOptions{Yes: true, Only: switchV3AndRex.Only, Dev: isDev})
			return err
		})
		runWant(t, out, err, "Installed: ")
		h.rexState(Current)
		if isDev {
			h.wantLink(h.LuaPlugin(), lua)
		}
		editWantNames(t, h.LuaPlugin(), "raptorpack")
		h.wantCheckout(v3)
		dev.wantCheckout(checkout)
	}
	out, err := h.uninstallV3("")
	runWant(t, out, err, "Put back the link "+h.extensions()+" -> "+h.v3)
	h.wantBack(back, v3)
	dev.wantCheckout(checkout)
}

// Uninstall decides before it writes whether the link can come back. While it
// can't, no switch turns a line on.
func TestV3HomeSomethingInTheFolder(t *testing.T) {
	for name, again := range map[string]string{"mine.lua": "", "mine/init.lua": "", "raptorpack/mine.lua": "setup"} {
		t.Run(name, func(t *testing.T) {
			h := newV3Home(t)
			editPut(t, h.init, v3Init1x, 0o644)
			back, checkout := h.afterwards(), h.checkoutSnapshot()
			out, err := h.setupV3(SetupOptions{Yes: true})
			runWant(t, out, err, "Installed: Switch from 1.x, Switch from RaptorPack 3, Rex plugin")
			mine := filepath.Join(h.extensions(), name)
			editPut(t, mine, "mine", 0o644)
			editPut(t, filepath.Join(h.extensions(), finderFile), "x", 0o644)

			named := name
			if name == "mine/init.lua" {
				named = "mine"
			}
			inTheWay := h.extensions() + " was a link to " + h.v3 + " and now is a folder with " + named + " in it; move that away"
			out, err = h.uninstallV3("")
			runWantErr(t, err, inTheWay)
			runWantErr(t, err, stillThere)
			runWant(t, out, nil, "Switch from 1.x stays, ", "Switch from RaptorPack 3 stays, ", "can't come back yet: "+inTheWay, "Removed: Rex plugin")
			off := strings.Replace(v3HomeInit, "\n"+v3HomeLine, v3HomeOff, 1) + switchMarker + hubV1
			editWant(t, h.init, off, 0o644)
			editWant(t, mine, "mine", 0o644)
			h.rexState(Absent)

			// The second one has nothing to do, and still says why.
			left := h.snapshot()
			out, err = h.uninstallV3("")
			runWantErr(t, err, inTheWay)
			runWantErr(t, err, stillThere)
			if strings.Contains(out, "<stop>") || strings.Contains(out, "Put back the link") {
				t.Error(out)
			}
			h.wantSnapshot(left)

			if again != "" {
				out, err = h.setupV3(SetupOptions{Yes: true, Only: switchV3AndRex.Only})
				runWant(t, out, err, "Installed: Rex plugin.")
				h.rexState(Current)
			}
			if err := os.RemoveAll(filepath.Join(h.extensions(), named)); err != nil {
				t.Fatal(err)
			}
			out, err = h.uninstallV3("")
			runWant(t, out, err, "Put back the link "+h.extensions(), "Switch from RaptorPack 3, Switch from 1.x.")
			h.wantBack(back, checkout)
			h.wantCheckout(checkout)
		})
	}
}

// What the Finder, a killed setup and setup itself leave in the folder goes with it.
func TestV3HomeOurOwnLeftovers(t *testing.T) {
	for _, name := range []string{finderFile, "raptorpack/" + finderFile, "raptorpack/.config.lua.123.tmp", "backup"} {
		t.Run(name, func(t *testing.T) {
			h := newV3Home(t)
			back, checkout := h.afterwards(), h.checkoutSnapshot()
			out, err := h.setupV3(SetupOptions{Yes: true})
			runWant(t, out, err)
			if name != "backup" {
				editPut(t, filepath.Join(h.extensions(), name), "x", 0o644)
			} else {
				editPut(t, h.lua, "mine", 0o644)
				out, err = h.setupFrom(rexBinary, "y\n", SetupOptions{Only: []string{"rex-plugin"}})
				runWant(t, out, err, "The file as it is now is kept as "+h.lua+backupSuffix)
				editWant(t, h.lua+backupSuffix, "mine", 0o644)
			}
			out, err = h.uninstallV3("")
			runWant(t, out, err, "Put back the link "+h.extensions())
			if name == "backup" {
				runWant(t, out, nil, "Delete "+h.lua+backupSuffix+"\n")
			}
			h.wantBack(back, checkout)
		})
	}
}

// A backup that the user changed is theirs.
func TestV3HomeChangedBackup(t *testing.T) {
	h := newV3Home(t)
	runV3 := func(answers string) {
		t.Helper()
		out, err := h.setupFrom(rexBinary, answers, SetupOptions{Yes: answers == "", Only: switchV3AndRex.Only})
		runWant(t, out, err)
	}
	runV3("")
	editPut(t, h.lua, "mine", 0o644)
	runV3("y\n")
	editPut(t, h.lua+backupSuffix, "newer", 0o644)
	_, err := h.uninstallV3("")
	runWantErr(t, err, "is a folder with raptorpack/init.lua"+backupSuffix+" in it")
	runWantErr(t, err, "still installed: Switch from RaptorPack 3.")
	editWant(t, h.lua+backupSuffix, "newer", 0o644)
}

// The user may have deleted the checkout. The link comes back as it was, and
// what isn't there stays off.
func TestV3HomeTargetGone(t *testing.T) {
	h := newV3Home(t)
	editPut(t, h.init, v3Init1x, 0o644)
	out, err := h.setupV3(SetupOptions{Yes: true})
	runWant(t, out, err)
	if err := os.RemoveAll(h.v3); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstallV3("")
	runWant(t, out, err, "commented out, since "+h.v3+" doesn't have what it loads")
	editWant(t, h.init, strings.Replace(v3HomeInit, "\n"+v3HomeLine, v3HomeOff, 1)+switchMarker+hubV1, 0o644)
	h.wantLink(h.extensions(), h.v3)
}

// The user made the link lead to somewhere else since: its folder counts.
func TestV3HomeLinkedElsewhere(t *testing.T) {
	h := newV3Home(t)
	out, err := h.setupV3(SetupOptions{Yes: true, Only: switchV3AndRex.Only})
	runWant(t, out, err)
	if err := os.RemoveAll(h.extensions()); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(h.Home, "other")
	editPut(t, filepath.Join(other, "raptorpack", "mine.lua"), "mine", 0o644)
	h.link(other, h.extensions())
	if got := h.rexItem().record.extensionsFolder(); got != h.extensions() {
		t.Errorf("lines load from %s", got)
	}
	_, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, "still installed")
	h.v3State(Current, "")
	editWantNames(t, filepath.Join(other, "raptorpack", "x"), "mine.lua")
}

// Something comes into the folder after uninstall decided: the switches stay.
func TestV3HomeFileAfterTheDecision(t *testing.T) {
	h := newV3Home(t)
	out, err := h.setupV3(SetupOptions{Yes: true, Only: switchV3AndRex.Only})
	runWant(t, out, err)
	var text strings.Builder
	stop := func() error {
		editPut(t, filepath.Join(h.extensions(), "mine.lua"), "mine", 0o644)
		return nil
	}
	err = loadable(t, h.Home, func() error {
		return Uninstall(NewEnv(h.Paths, rexBinary), UninstallOptions{Yes: true}, stopping(stop), strings.NewReader(""), &text)
	})
	runWantErr(t, err, "is a folder with mine.lua in it")
	runWant(t, text.String(), nil, "Removed: Rex plugin.", "Not removed: Switch from RaptorPack 3.")
	h.v3State(Current, "")
}

// After a crash at any write, uninstall finishes, and so does setup.
func TestV3HomeCrash(t *testing.T) {
	all := luaFiles
	t.Cleanup(func() { luaFiles = all })
	luaFiles = func() map[string][]byte { // a few, since there is a run for each write
		return map[string][]byte{"config.lua": []byte("config"), "init.lua": []byte("init")}
	}
	for _, removes := range []bool{false, true} {
		for _, blocked := range []bool{false, true} {
			if blocked && !removes {
				continue
			}
			for n, more := 1, true; more; n++ {
				for _, finish := range []bool{false, true} {
					h := newV3Home(t)
					editPut(t, h.init, v3Init1x, 0o644)
					back, checkout := h.afterwards(), h.checkoutSnapshot()
					setup := func() error {
						_, err := h.setupV3(SetupOptions{Yes: true})
						return err
					}
					do := setup
					mine := filepath.Join(h.extensions(), "mine.lua")
					if removes {
						if err := setup(); err != nil {
							t.Fatal(err)
						}
						if blocked {
							editPut(t, mine, "mine", 0o644)
						}
						do = func() error {
							_, err := h.uninstallV3("")
							if blocked {
								runWantErr(t, err, "is a folder with mine.lua in it")
								return nil
							}
							return err
						}
					}
					if more = crashAt(t, n, do); !more {
						break
					}
					if finish {
						if err := setup(); err != nil {
							t.Fatalf("setup after write %d: %v", n, err)
						}
						h.rexState(Current)
					}
					if blocked {
						_, err := h.uninstallV3("")
						runWantErr(t, err, "is a folder with mine.lua in it")
						if err := os.Remove(mine); err != nil {
							t.Fatal(err)
						}
					}
					if out, err := h.uninstallV3(""); err != nil {
						t.Fatalf("uninstall after write %d: %v\n%s", n, err, out)
					}
					// 2.0's file may be there still when setup did nothing to it.
					if strings.Contains(h.snapshot(), h.RexPlugin()+" ") {
						t.Errorf("write %d: 2.0's plugin is left", n)
					}
					h.wantBack(back, checkout)
					if t.Failed() {
						t.Fatalf("removes=%t blocked=%t write %d setup=%t", removes, blocked, n, finish)
					}
				}
			}
		}
	}
}

// Refresh doesn't replace the link while an older line is on.
func TestV3HomeRefresh(t *testing.T) {
	h := newV3Home(t)
	before := h.snapshot()
	out, _, err := h.refresh("", true, false)
	runWant(t, out, err, "Rex plugin is left alone, since it needs Switch from RaptorPack 3 (not installed). Run `raptorpack setup --only ")
	h.wantSnapshot(before)
}

// others has what is in the home folder outside RaptorPack's own folders, by path.
func (h v3Home) others() map[string]string {
	h.t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(h.Home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == h.Config || path == h.State {
			return fs.SkipDir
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
		all[path] = info.Mode().String() + " " + text
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return all
}

// putV3Files adds what RaptorPack 3 keeps in the folders that 2.5 has too.
func (h v3Home) putV3Files() (files []string) {
	h.t.Helper()
	for path, text := range map[string]string{
		filepath.Join(h.Hub(), "pi-9.md"): "answer", filepath.Join(h.Hub(), "pi-9.err"): "", filepath.Join(h.Hub(), "pi-9.exit"): "done 0 1\n",
		filepath.Join(h.Hub(), "runs.jsonl"): `{"id": "pi-9"}` + "\n", filepath.Join(h.State, "chat", "posts.jsonl"): v3Posts,
		filepath.Join(h.State, "chat", "tabs.jsonl"): "", filepath.Join(h.Config, "tasks_state.json"): "{}\n",
	} {
		editPut(h.t, path, text, 0o600)
		files = append(files, path)
	}
	files = append(files, h.setupJSON(), filepath.Join(h.Config, "settings.lua"))
	slices.Sort(files)
	return files
}

// The user's whole layout, with every item: uninstall gives everything back but
// 2.0's own files and what setup took over from RaptorPack 3.
func TestV3HomeWholeInstall(t *testing.T) {
	h := newV3Home(t)
	doctorRex(t)
	agents := h.addAgents(true)
	testenv.Stub(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub)
	claude := filepath.Join(h.Home, ".claude")
	claudeFilesPut(t, claude, `"other": {}`)
	for _, name := range []string{"known_marketplaces.json", "installed_plugins.json"} {
		if err := os.Chmod(filepath.Join(claude, "plugins", name), 0o644); err != nil { // as the stub writes them
			t.Fatal(err)
		}
	}
	binary := h.linkBinary()
	h.loginPath(filepath.Dir(h.binLink()))
	v3Files := h.putV3Files()
	theirs, v3, checkout := h.others(), readAll(t, v3Files), h.checkoutSnapshot()

	out, err := h.setupFrom(binary, "", SetupOptions{Yes: true, Import: true})
	runWant(t, out, err, "Installed: Switch from RaptorPack 3, Rex plugin, Claude Code hooks, ", "Command link", "Rex has read its configuration again.")
	out, err = h.setupFrom(binary, "", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Installed: Claude Code plugin.")
	for _, id := range append([]string{"switch-from-3", "rex-plugin", "bin-link", "claude-plugin"}, v3Agents...) {
		h.hookState(id, binary, Current, "")
	}
	h.hubRuns("pi-1")

	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Deleted RaptorPack's settings and state.", "These stay, since they are RaptorPack 3's:\n")
	h.wantThere(false, h.Settings(), h.Installed(), h.Database(), h.Snap(), h.ClaudePlugins(), h.HubAnswer("pi-1"), h.HubErr("pi-1"))
	if got := readAll(t, v3Files); got != v3 {
		t.Errorf("RaptorPack 3's files changed:\n%s", got)
	}
	h.wantCheckout(checkout)

	// 2.0's plugin doesn't come back, nor what RaptorPack 3 had for the agents.
	delete(theirs, h.RexPlugin())
	now := h.others()
	delete(now, filepath.Join(h.Home, "claude.log")) // the stub's
	for _, path := range agents {
		text, there := now[path]
		if strings.Contains(text, "raptorpack") || strings.Contains(text, "RaptorPack") {
			t.Errorf("%s has a part of ours: %s", path, text)
		}
		switch {
		case filepath.Ext(path) != ".json":
			if there {
				t.Errorf("%s stays", path)
			}
			if filepath.Base(path) == "SKILL.md" {
				delete(theirs, filepath.Dir(path))
			}
		case path == h.json:
			hookWantJSON(t, path, strings.Replace(runSettings, ",\n  \"statusLine\": {\"type\": \"command\", \"command\": \"mine\"}", "", 1))
		default:
			hookWantJSON(t, path, `{"mine": {"a": 1}}`)
		}
		delete(theirs, path)
		delete(now, path)
		// Setup keeps a shared file as it was, also after uninstall.
		if _, was := theirs[path+backupSuffix]; !was {
			delete(now, path+backupSuffix)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(theirs)) {
		if now[path] != theirs[path] {
			t.Errorf("%s was %q and is %q", path, theirs[path], now[path])
		}
	}
	for _, path := range slices.Sorted(maps.Keys(now)) {
		if _, was := theirs[path]; !was {
			t.Errorf("%s is new", path)
		}
	}
}

// Purge deletes the files of our runs, and RaptorPack 3's stay.
func TestV3HomePurge(t *testing.T) {
	h := newV3Home(t)
	v3Files := h.putV3Files()
	v3 := readAll(t, v3Files)
	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err)
	h.hubRuns("pi-1", "pi-2")
	h.edit(h.lua, "The plugin's entry", "My entry")

	// An edited file stays, and the state with it.
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Rex plugin, Switch from RaptorPack 3. The settings and the state are kept too")
	runWant(t, out, nil, h.lua+" was changed")
	h.wantThere(true, h.lua, h.Installed(), h.Database(), h.HubAnswer("pi-1"))

	out, err = h.uninstall("y\ny\ny\n", UninstallOptions{Purge: true})
	runWant(t, out, err, "Deleted RaptorPack's settings and state.",
		"These stay, since they are RaptorPack 3's:\n  "+strings.Join([]string{
			filepath.Join(h.Config, "settings.lua"), filepath.Join(h.Config, "tasks_state.json"),
			filepath.Join(h.State, "chat"), h.setupJSON(), filepath.Join(h.Hub(), "runs.jsonl"),
		}, "\n  ")+"\n",
		"RaptorPack doesn't know them:\n  "+filepath.Join(h.Hub(), "pi-9.err")+"\n")
	if got := readAll(t, v3Files); got != v3 {
		t.Errorf("RaptorPack 3's files changed:\n%s", got)
	}
	editWantNames(t, h.HubAnswer("pi-9"), "pi-9.err", "pi-9.exit", "pi-9.md", "runs.jsonl")
	editWantNames(t, h.setupJSON(), "chat", "hub", "setup.json")
}

// What setup didn't take over is RaptorPack 3's, also where 2.0 had it before.
func TestV3HomeUninstallLeavesV3Parts(t *testing.T) {
	for _, over20 := range []bool{false, true} {
		h := newV3Home(t)
		files := h.addAgents(over20)
		theirs := readAll(t, files)
		out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
		runWant(t, out, err)
		out, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "RaptorPack 3 installed a part of these, which stays: Claude Code hooks, Codex hooks, ",
			"`bin/raptorpack setup --yes --undo ITEM` in RaptorPack 3's folder removes it.\n",
			"Removed: Rex plugin, Switch from RaptorPack 3.")
		wantNone(t, out, "doesn't list it", "was edited")
		if got := readAll(t, files); got != theirs {
			t.Errorf("over 2.0 %t:\n%s\nwant:\n%s", over20, got, theirs)
		}
		h.wantThere(false, h.Installed())
	}

	// One that the user changed since is still named as unknown.
	h := newV3Home(t)
	files := h.addAgents(false)
	h.edit(files[slices.Index(v3Agents, "hooks-agy")], `hook agy stop"`, `hook agy stop", "timeout": 5`)
	theirs := readAll(t, files)
	out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Antigravity hooks. The settings and the state are kept too")
	wantNone(t, out, "Deleted")
	if got := readAll(t, files); got != theirs {
		t.Errorf("now:\n%s\nwant:\n%s", got, theirs)
	}
}

// Without the list, uninstall can't know what is ours.
func TestV3HomeUninstallWithoutTheList(t *testing.T) {
	h := newV3Home(t)
	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err)
	if err := os.Remove(h.Installed()); err != nil {
		t.Fatal(err)
	}
	before := h.snapshot()
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Rex plugin")
	runWant(t, out, nil, "Rex plugin: a part of it is there, but "+h.Installed()+" doesn't list it.",
		"Otherwise move "+h.LuaPlugin()+" away, run `raptorpack setup --only rex-plugin`")
	wantNone(t, out, "<stop>", "Deleted")
	h.wantSnapshot(before)
}

// 1.x told Pi's users to link the status file into the checkout by way of the
// extensions folder, which setup replaces.
func TestV3HomePiStatusLink(t *testing.T) {
	for name, text := range map[string]string{"same": string(assets.PiStatus), "older": piStatusOlder} {
		t.Run(name, func(t *testing.T) { testV3HomePiStatusLink(t, text) })
	}
}

func testV3HomePiStatusLink(t *testing.T, text string) {
	h := newV3Home(t)
	hookStub(t, "pi", "0.62.0", "0")
	editPut(t, filepath.Join(h.v3, "agents", "pi-rex-status.ts"), text, 0o644)
	path := filepath.Join(h.Home, ".pi", "agent", "extensions", "rex-status.ts")
	target, err := filepath.Rel(filepath.Dir(path), filepath.Join(h.extensions(), "agents", "pi-rex-status.ts"))
	if err != nil {
		t.Fatal(err)
	}
	h.link(target, path)
	back, checkout := h.afterwards(), h.checkoutSnapshot()
	h.hookState("pi-status", rexBinary, Absent, "")

	out, err := h.setupV3(SetupOptions{Yes: true})
	runWant(t, out, err, "Replace the link "+path+" to "+target+" by a file\n", "Installed: Switch from RaptorPack 3, Pi status, Rex plugin")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		t.Errorf("%s is no file: %v", path, err)
	}
	h.hookState("pi-status", rexBinary, Current, "")
	out, err = h.setupV3(SetupOptions{Yes: true})
	runWant(t, out, err, "Nothing to change.")

	out, err = h.uninstallV3("")
	runWant(t, out, err, "Put back the link "+path+" to "+target)
	h.wantLink(path, target)
	h.wantBack(back, checkout)
}

// newV3ClaudeHome is newV3Home with RaptorPack 3's plugin in Claude Code, which 2.0's
// list names too.
func newV3ClaudeHome(t *testing.T) (h v3Home, market string) {
	h = newV3Home(t)
	testenv.Stub(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub)
	editPut(t, filepath.Join(h.v3, ".claude-plugin", "marketplace.json"), `{"name": "raptorpack", "plugins": []}`, 0o644)
	editPut(t, filepath.Join(h.v3, "plugins/raptorpack/.claude-plugin/plugin.json"), `{"version": "1.1.0"}`, 0o644)
	market = `"raptorpack": {"source": {"source": "directory", "path": "` + h.v3 + `"}}`
	claudeFilesPut(t, filepath.Join(h.Home, ".claude"), market, claudeUserScope(claudePluginID))
	h.edit(h.Installed(), `"Folders": null`, `"Folders": null, "Programs": ["claude-plugin"]`)
	h.edit(h.setupJSON(), `"items": {`, `"items": {"claude-plugin": {"claude plugin raptorpack@raptorpack": {"plugin": "raptorpack@raptorpack"}},`)
	return h, market
}

// RaptorPack 3 has its own plugin in Claude Code, though 2.0's list names it too.
// It is only ours once setup replaced it.
func TestV3HomeClaudePlugin(t *testing.T) {
	for _, applied := range []bool{false, true} {
		h, theirMarket := newV3ClaudeHome(t)
		back := h.afterwards()

		out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
		runWant(t, out, err, "Installed: Switch from RaptorPack 3, Rex plugin.")
		if applied {
			out, err = h.setupFrom(rexBinary, "", SetupOptions{Yes: true, Only: onlyClaudePlugin})
			runWant(t, out, err, "Installed: Claude Code plugin.")
			_ = os.Remove(filepath.Join(h.Home, "claude.log"))
		}
		out, err = h.uninstall("", UninstallOptions{Yes: true})
		if applied {
			runWant(t, out, err, "Removed: Claude Code plugin, Rex plugin, Switch from RaptorPack 3.")
			wantNone(t, out, "which stays")
			h.wantClaudeLog(append(slices.Clone(claudeTakenOut), "plugin marketplace add "+h.v3, "plugin install raptorpack@raptorpack")...)
			h.wantClaudeKnown(theirMarket)
		} else {
			runWant(t, out, err, "RaptorPack 3 installed a part of these, which stays: Claude Code plugin.", "Removed: Rex plugin, Switch from RaptorPack 3.")
			h.wantClaudeLog()
			h.wantSnapshot(back)
		}
		h.wantThere(false, h.Installed())
	}
}

// Neither update nor uninstall touches it before that, also when RaptorPack 3's list
// can't be read. Without that list update replaces it, and uninstall gives it back.
func TestV3HomeClaudePluginStays(t *testing.T) {
	for _, list := range []string{"listed", "broken", "none"} {
		h, theirMarket := newV3ClaudeHome(t)
		out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
		runWant(t, out, err, "Installed: Switch from RaptorPack 3, Rex plugin.")
		switch list {
		case "broken":
			editPut(t, h.setupJSON(), "{", 0o600)
		case "none":
			if err := os.Remove(h.setupJSON()); err != nil {
				t.Fatal(err)
			}
		}

		out, _, err = h.refresh("", true, false)
		if list == "none" {
			runWant(t, out, err, "Installed: ", "Claude Code plugin")
			h.wantClaudeKnown(claudeMarketKnown())
			out, err = h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "Removed: ", "Claude Code plugin")
			h.wantClaudeKnown(theirMarket)
			h.wantThere(false, h.Installed())
			continue
		}
		runWant(t, out, err, "Claude Code plugin is left alone, since RaptorPack 3's list has it or can't be read. To have this version's, run `raptorpack setup --only claude-plugin`.")
		h.wantClaudeLog()

		out, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "Removed: Rex plugin, Switch from RaptorPack 3.")
		if list == "broken" {
			runWant(t, out, err, "Claude Code plugin may be RaptorPack 3's, so it stays. `claude plugin uninstall raptorpack@raptorpack` removes it.")
		}
		h.wantClaudeLog()
		h.wantClaudeKnown(theirMarket)
		h.wantThere(false, h.Installed())
	}
}

// Without the Pi status, its link would lead nowhere. That counts without Pi too.
func TestV3HomePiStatusIsNeeded(t *testing.T) {
	for _, hasPi := range []bool{false, true} {
		h := newV3Home(t)
		if hasPi {
			hookStub(t, "pi", "0.62.0", "0")
		}
		editPut(t, filepath.Join(h.v3, "agents", "pi-rex-status.ts"), string(assets.PiStatus), 0o644)
		path := filepath.Join(h.Home, ".pi", "agent", "extensions", "rex-status.ts")
		target := filepath.Join(h.extensions(), "agents", "pi-rex-status.ts")
		h.link(target, path)
		back, checkout := h.afterwards(), h.checkoutSnapshot()

		before := h.snapshot()
		_, err := h.setupV3(switchV3AndRex)
		runWantErr(t, err, "it needs Pi status (not installed). Run `raptorpack setup --only switch-from-3,rex-plugin,pi-status`")
		h.wantSnapshot(before)

		out, err := h.setupV3(SetupOptions{Yes: true, Only: append([]string{"pi-status"}, switchV3AndRex.Only...)})
		runWant(t, out, err, "Installed: Switch from RaptorPack 3, Pi status, Rex plugin.")
		editWant(t, path, string(assets.PiStatus), 0o644)
		out, err = h.uninstallV3("")
		runWant(t, out, err, "Put back the link "+path+" to "+target)
		h.wantBack(back, checkout)

		// The default choice has it.
		out, err = h.setupV3(SetupOptions{Yes: true})
		runWant(t, out, err, "Installed: Switch from RaptorPack 3, Pi status, Rex plugin")
		editWant(t, path, string(assets.PiStatus), 0o644)
	}
}
