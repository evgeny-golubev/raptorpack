package setup

import (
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
	linkedLines = "require(\"extensions.rex-flow\")\nrequire(\"extensions.rex-hub\")\n"
	linkedOff   = switchMarker + "require(\"extensions.rex-flow\")\n" + switchMarker + "require(\"extensions.rex-hub\")\n"
	// 2.0 switched all off, and then the user took its block out and two lines in again.
	linkedInit = `-- Rex configuration

-- raptorpack:off require("extensions.rex-resume")
-- raptorpack:off require("extensions.rex-crab-pond")

-- Added by ` + "`annorex rex install`" + `. Remove these lines to remove Annorex.
require("annorex").setup{}
rex.bind("cmd+shift+alt+ctrl+a", "annorex_last")
` + linkedLines
	plugin20        = "-- RaptorPack 2.0's Rex plugin\n"
	linkedInstalled = `{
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
            "-- raptorpack:off require(\"extensions.rex-flow\")",
            "-- raptorpack:off require(\"extensions.rex-hub\")"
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
)

// linkedHome is the home folder of a user who loads 1.x from a checkout outside it, by
// a link in the place of the extensions folder, and had 2.0 meanwhile.
type linkedHome struct {
	itemHome
	clone string // the checkout
}

func newLinkedHome(t *testing.T) linkedHome {
	t.Helper()
	h := newItemHome(t)
	l := linkedHome{h, filepath.Join(filepath.Dir(h.Home), "rex-extensions")}
	for _, name := range []string{"resume", "sidecar", "flow", "hub", "crab-pond"} {
		editPut(t, filepath.Join(l.clone, "rex-"+name, "init.lua"), "-- 1.x\n", 0o644)
	}
	h.link(l.clone, h.extensions())
	editPut(t, h.init, linkedInit, 0o644)
	editPut(t, filepath.Join(filepath.Dir(h.init), "annorex.lua"), "return { setup = function() end }\n", 0o644)
	editPut(t, h.RexPlugin(), plugin20, 0o644)
	fill := strings.NewReplacer("HOME", h.Home, "SUM", checksum([]byte(plugin20)))
	editPut(t, h.Installed(), fill.Replace(linkedInstalled), 0o600)
	return l
}

var onlySwitchAndRex = SetupOptions{Yes: true, Only: switchAndRex}

// checkoutSnapshot is snapshot for the checkout.
func (h linkedHome) checkoutSnapshot() string {
	h.t.Helper()
	checkout := h.itemHome
	checkout.Home, checkout.State = h.clone, filepath.Join(h.clone, ".local", "state", "raptorpack")
	return checkout.snapshot()
}

// The lines that were on go off and come on again. The others stay off, though the
// checkout has their modules.
func TestLinkedHomeSwitch(t *testing.T) {
	h := newLinkedHome(t)
	checkout := h.checkoutSnapshot()
	h.switchState(Absent, "")

	out, err := h.setupFrom(rexBinary, "", onlySwitchAndRex)
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	editWant(t, h.init, strings.Replace(linkedInit, linkedLines, linkedOff, 1)+rexBlock, 0o644)
	h.switchState(Current, "")
	h.rexState(Current)
	out, err = h.setupFrom(rexBinary, "", onlySwitchAndRex)
	runWant(t, out, err, "Nothing to change.")

	h.edit(h.init, linkedOff, linkedLines)
	h.switchState(Outdated, "active again")
	out, err = h.setupFrom(rexBinary, "", onlySwitchAndRex)
	runWant(t, out, err, "Installed: Switch from 1.x.")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.",
		"stay off", "\n  "+switchMarker+"require(\"extensions.rex-resume\")\n", "\n  "+pondOff)
	editWant(t, h.init, linkedInit, 0o644)
	h.switchState(Absent, "")
	if h.checkoutSnapshot() != checkout {
		t.Error("the checkout changed")
	}
	h.wantLink(h.extensions(), h.clone)
}

// A file kept the link away in an earlier uninstall, and is there again after the
// questions of this one. The lines that load what is behind the link stay off.
func TestLinkedHomeSwitchStaysWhileTheLinkIsAway(t *testing.T) {
	h := newLinkedHome(t)
	out, err := h.setupFrom(rexBinary, "", onlySwitchAndRex)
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
	runWantErr(t, err, "Switch from 1.x: what it switched off is behind a link that isn't back")
	runWantErr(t, err, h.extensions()+" was a link to "+h.clone+blocked)
	runWant(t, b.String(), nil, "Not removed: Switch from 1.x.")
	h.switchState(Current, "")

	removeMine()
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Switch from 1.x.")
	editWant(t, h.init, linkedInit, 0o644)
	h.wantLink(h.extensions(), h.clone)
}

func TestLinkedHomeSwitchWithoutTheCheckout(t *testing.T) {
	h := newLinkedHome(t)
	out, err := h.setupFrom(rexBinary, "", onlySwitchAndRex)
	runWant(t, out, err)
	if err := os.RemoveAll(h.clone); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "! It leaves lines 9, 10 ", "Removed: Rex plugin, Switch from 1.x.", reloadRex)
	editWant(t, h.init, strings.Replace(linkedInit, linkedLines, linkedOff, 1), 0o644)
}

// The lines of 1.x stay off while the Rex plugin stays.
func TestLinkedHomeSwitchStaysWithTheRexPlugin(t *testing.T) {
	h := newLinkedHome(t)
	out, err := h.setupFrom(rexBinary, "", onlySwitchAndRex)
	runWant(t, out, err)
	h.edit(h.init, "config\")\n-- raptorpack:end", "config\") -- mine\n-- raptorpack:end")
	_, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, "still installed: Rex plugin, Switch from 1.x.")
	h.switchState(Current, "")
}

// setupLoadable is setup, uninstallLoadable uninstall, where Rex can load its configuration
// before each write.
func (h linkedHome) setupLoadable(o SetupOptions) (out string, err error) {
	h.t.Helper()
	err = loadable(h.t, h.Home, func() (err error) {
		out, err = h.setupFrom(rexBinary, "", o)
		return err
	})
	return out, err
}

func (h linkedHome) uninstallLoadable(answers string) (out string, err error) {
	h.t.Helper()
	err = loadable(h.t, h.Home, func() (err error) {
		out, err = h.uninstall(answers, UninstallOptions{Yes: answers == ""})
		return err
	})
	return out, err
}

// afterwards is the snapshot that uninstall has to lead to: all as it is now,
// but for what 2.0 had installed.
func (h linkedHome) afterwards() string {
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
func (h linkedHome) wantBack(home, checkout string) {
	h.t.Helper()
	h.wantSnapshot(home)
	h.wantCheckout(checkout)
	h.wantLink(h.extensions(), h.clone)
	if _, err := os.Lstat(h.Installed()); !os.IsNotExist(err) {
		h.t.Errorf("%s: %v", h.Installed(), err)
	}
}

func (h linkedHome) wantCheckout(want string) {
	h.t.Helper()
	if h.checkoutSnapshot() != want {
		h.t.Error("the checkout changed")
	}
}

func TestLinkedHomeLoadable(t *testing.T) {
	h := newLinkedHome(t)
	before, back, checkout := h.snapshot(), h.afterwards(), h.checkoutSnapshot()
	out, err := h.setupLoadable(SetupOptions{DryRun: true})
	runWant(t, out, err, "Replace the link "+h.extensions()+" -> "+h.clone+" with a folder\n", "Nothing was changed.")
	h.wantSnapshot(before)
	out, err = h.setupLoadable(SetupOptions{Yes: true})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin")
	h.wantCheckout(checkout)
	out, err = h.uninstallLoadable("")
	runWant(t, out, err, "Put back the link "+h.extensions()+" -> "+h.clone+" in place of the folder")
	h.wantBack(back, checkout)
}

// The link to a checkout is made in the new folder, not behind the old link.
func TestLinkedHomeDev(t *testing.T) {
	h := newLinkedHome(t)
	binary, lua := h.devCheckout()
	dev := linkedHome{h.itemHome, filepath.Dir(filepath.Dir(binary))}
	back, clone, checkout := h.afterwards(), h.checkoutSnapshot(), dev.checkoutSnapshot()
	for _, isDev := range []bool{true, false, true} {
		var out string
		err := loadable(t, h.Home, func() (err error) {
			out, err = h.setupFrom(binary, "", SetupOptions{Yes: true, Only: switchAndRex, Dev: isDev})
			return err
		})
		runWant(t, out, err, "Installed: ")
		h.rexState(Current)
		if isDev {
			h.wantLink(h.LuaPlugin(), lua)
		}
		editWantNames(t, h.LuaPlugin(), "raptorpack")
		h.wantCheckout(clone)
		dev.wantCheckout(checkout)
	}
	out, err := h.uninstallLoadable("")
	runWant(t, out, err, "Put back the link "+h.extensions()+" -> "+h.clone)
	h.wantBack(back, clone)
	dev.wantCheckout(checkout)
}

// Uninstall decides before it writes whether the link can come back. While it
// can't, the switch turns no line on.
func TestLinkedHomeSomethingInTheFolder(t *testing.T) {
	for name, again := range map[string]string{"mine.lua": "", "mine/init.lua": "", "raptorpack/mine.lua": "setup"} {
		t.Run(name, func(t *testing.T) {
			h := newLinkedHome(t)
			back, checkout := h.afterwards(), h.checkoutSnapshot()
			out, err := h.setupLoadable(SetupOptions{Yes: true})
			runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin")
			mine := filepath.Join(h.extensions(), name)
			editPut(t, mine, "mine", 0o644)
			editPut(t, filepath.Join(h.extensions(), finderFile), "x", 0o644)

			named := name
			if name == "mine/init.lua" {
				named = "mine"
			}
			inTheWay := h.extensions() + " was a link to " + h.clone + " and now is a folder with " + named + " in it; move that away"
			out, err = h.uninstallLoadable("")
			runWantErr(t, err, inTheWay)
			runWantErr(t, err, "still installed: Switch from 1.x.")
			runWant(t, out, nil, "Switch from 1.x stays, ", "can't come back yet: "+inTheWay, "Removed: Rex plugin")
			editWant(t, h.init, strings.Replace(linkedInit, linkedLines, linkedOff, 1), 0o644)
			editWant(t, mine, "mine", 0o644)
			h.rexState(Absent)

			// The second one has nothing to do, and still says why.
			left := h.snapshot()
			out, err = h.uninstallLoadable("")
			runWantErr(t, err, inTheWay)
			runWantErr(t, err, "still installed: Switch from 1.x.")
			if strings.Contains(out, "<stop>") || strings.Contains(out, "Put back the link") {
				t.Error(out)
			}
			h.wantSnapshot(left)

			if again != "" {
				out, err = h.setupLoadable(SetupOptions{Yes: true, Only: switchAndRex})
				runWant(t, out, err, "Installed: Rex plugin.")
				h.rexState(Current)
			}
			if err := os.RemoveAll(filepath.Join(h.extensions(), named)); err != nil {
				t.Fatal(err)
			}
			out, err = h.uninstallLoadable("")
			runWant(t, out, err, "Put back the link "+h.extensions(), "Switch from 1.x.")
			h.wantBack(back, checkout)
			h.wantCheckout(checkout)
		})
	}
}

// What the Finder, a killed setup and setup itself leave in the folder goes with it.
func TestLinkedHomeOurOwnLeftovers(t *testing.T) {
	for _, name := range []string{finderFile, "raptorpack/" + finderFile, "raptorpack/.config.lua.123.tmp", "backup"} {
		t.Run(name, func(t *testing.T) {
			h := newLinkedHome(t)
			back, checkout := h.afterwards(), h.checkoutSnapshot()
			out, err := h.setupLoadable(SetupOptions{Yes: true})
			runWant(t, out, err)
			if name != "backup" {
				editPut(t, filepath.Join(h.extensions(), name), "x", 0o644)
			} else {
				editPut(t, h.lua, "mine", 0o644)
				out, err = h.setupFrom(rexBinary, "y\n", SetupOptions{Only: []string{"rex-plugin"}})
				runWant(t, out, err, "The file as it is now is kept as "+h.lua+backupSuffix)
				editWant(t, h.lua+backupSuffix, "mine", 0o644)
			}
			out, err = h.uninstallLoadable("")
			runWant(t, out, err, "Put back the link "+h.extensions())
			if name == "backup" {
				runWant(t, out, nil, "Delete "+h.lua+backupSuffix+"\n")
			}
			h.wantBack(back, checkout)
		})
	}
}

// A backup that the user changed is theirs.
func TestLinkedHomeChangedBackup(t *testing.T) {
	h := newLinkedHome(t)
	run := func(answers string) {
		t.Helper()
		out, err := h.setupFrom(rexBinary, answers, SetupOptions{Yes: answers == "", Only: switchAndRex})
		runWant(t, out, err)
	}
	run("")
	editPut(t, h.lua, "mine", 0o644)
	run("y\n")
	editPut(t, h.lua+backupSuffix, "newer", 0o644)
	_, err := h.uninstallLoadable("")
	runWantErr(t, err, "is a folder with raptorpack/init.lua"+backupSuffix+" in it")
	runWantErr(t, err, "still installed: Switch from 1.x.")
	editWant(t, h.lua+backupSuffix, "newer", 0o644)
}

// The user may have deleted the checkout. The link comes back as it was, and
// what isn't there stays off.
func TestLinkedHomeTargetGone(t *testing.T) {
	h := newLinkedHome(t)
	out, err := h.setupLoadable(SetupOptions{Yes: true})
	runWant(t, out, err)
	if err := os.RemoveAll(h.clone); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstallLoadable("")
	runWant(t, out, err, "commented out, since "+h.clone+" doesn't have what it loads")
	editWant(t, h.init, strings.Replace(linkedInit, linkedLines, linkedOff, 1), 0o644)
	h.wantLink(h.extensions(), h.clone)
}

// The user made the link lead to somewhere else since: its folder counts.
func TestLinkedHomeLinkedElsewhere(t *testing.T) {
	h := newLinkedHome(t)
	out, err := h.setupLoadable(SetupOptions{Yes: true, Only: switchAndRex})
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
	h.switchState(Current, "")
	editWantNames(t, filepath.Join(other, "raptorpack", "x"), "mine.lua")
}

// Something comes into the folder after uninstall decided: the switch stays.
func TestLinkedHomeFileAfterTheDecision(t *testing.T) {
	h := newLinkedHome(t)
	out, err := h.setupLoadable(SetupOptions{Yes: true, Only: switchAndRex})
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
	runWant(t, text.String(), nil, "Removed: Rex plugin.", "Not removed: Switch from 1.x.")
	h.switchState(Current, "")
}

// After a crash at any write, uninstall finishes, and so does setup.
func TestLinkedHomeCrash(t *testing.T) {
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
					h := newLinkedHome(t)
					back, checkout := h.afterwards(), h.checkoutSnapshot()
					setup := func() error {
						_, err := h.setupLoadable(SetupOptions{Yes: true})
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
							_, err := h.uninstallLoadable("")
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
						_, err := h.uninstallLoadable("")
						runWantErr(t, err, "is a folder with mine.lua in it")
						if err := os.Remove(mine); err != nil {
							t.Fatal(err)
						}
					}
					if out, err := h.uninstallLoadable(""); err != nil {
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

// Refresh doesn't replace the link while a line of 1.x is on.
func TestLinkedHomeRefresh(t *testing.T) {
	h := newLinkedHome(t)
	before := h.snapshot()
	out, _, err := h.refresh("", true, false)
	runWant(t, out, err, "Rex plugin is left alone, since it needs Switch from 1.x (not installed). Run `raptorpack setup --only ")
	h.wantSnapshot(before)
}

// others has what is in the home folder outside RaptorPack's own folders, by path.
func (h linkedHome) others() map[string]string {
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

// putUnknownFiles adds files in our folders that setup doesn't know.
func (h linkedHome) putUnknownFiles() (files []string) {
	files = []string{
		filepath.Join(h.Config, "settings.lua"), filepath.Join(h.Config, "tasks_state.json"),
		filepath.Join(h.State, "chat", "posts.jsonl"), filepath.Join(h.State, "setup.json"),
		filepath.Join(h.Hub(), "pi-9.err"), filepath.Join(h.Hub(), "pi-9.exit"), filepath.Join(h.Hub(), "pi-9.md"),
		filepath.Join(h.Hub(), "runs.jsonl"),
	}
	for _, path := range files {
		editPut(h.t, path, "mine\n", 0o600)
	}
	return files
}

func readAll(t *testing.T, files []string) string {
	t.Helper()
	var all strings.Builder
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		all.WriteString(path + "\n" + string(data) + "\n")
	}
	return all.String()
}

// The user's whole layout, with every item, some of them from another binary before:
// uninstall gives everything back but 2.0's own files.
func TestLinkedHomeWholeInstall(t *testing.T) {
	h := newLinkedHome(t)
	doctorRex(t)
	for program, version := range map[string]string{
		"claude": "2.1.347", "codex": "codex-cli 0.177.4", "agy": "1.5.22", "pi": "0.62.0", "grok": "2026.12.01",
	} {
		hookStub(t, program, version, "0")
	}
	agents := []string{
		"hooks-claude", "hooks-codex", "hooks-agy", "hooks-pi", "hooks-grok", "statusline-agy", "skills-codex", "skills-agy", "skills-grok",
	}
	const older = "/opt/homebrew/bin/raptorpack"
	for _, id := range agents {
		for _, c := range h.hookItem(id, older).changes {
			if c.whole == nil {
				editPut(t, c.path, "{\"mine\": {\"a\": 1}}\n", 0o644) // as the stub writes them
			}
		}
	}
	claude := filepath.Join(h.Home, ".claude")
	claudeFilesPut(t, claude, `"other": {}`)
	for _, name := range []string{"known_marketplaces.json", "installed_plugins.json"} {
		if err := os.Chmod(filepath.Join(claude, "plugins", name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	binary := h.linkBinary()
	h.loginPath(filepath.Dir(h.binLink()))
	theirs, checkout := h.others(), h.checkoutSnapshot()
	for _, id := range agents {
		h.hookApply(id, older)
	}
	testenv.Stub(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub)

	out, err := h.setupFrom(binary, "", SetupOptions{Yes: true, Import: true})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin, Claude Code hooks, ", "Command link", "Rex has read its configuration again.")
	out, err = h.setupFrom(binary, "", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Installed: Claude Code plugin.")
	for _, id := range append([]string{"switch-from-1x", "rex-plugin", "bin-link", "claude-plugin"}, agents...) {
		h.hookState(id, binary, Current, "")
	}
	h.hubRuns("pi-1")

	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Deleted RaptorPack's settings and state.")
	h.wantThere(false, h.Config, h.State)
	h.wantCheckout(checkout)

	delete(theirs, h.RexPlugin()) // 2.0's
	now := h.others()
	delete(now, filepath.Join(h.Home, "claude.log")) // the stub's
	for _, path := range slices.Sorted(maps.Keys(theirs)) {
		if now[path] != theirs[path] {
			t.Errorf("%s was %q and is %q", path, theirs[path], now[path])
		}
	}
	for _, path := range slices.Sorted(maps.Keys(now)) {
		// Setup keeps a shared file as it was, also after uninstall.
		if _, was := theirs[strings.TrimSuffix(path, backupSuffix)]; !was {
			t.Errorf("%s is new", path)
		}
	}
}

// Purge deletes the files of our runs, and names those that it doesn't know.
func TestLinkedHomePurge(t *testing.T) {
	h := newLinkedHome(t)
	unknown := h.putUnknownFiles()
	theirs := readAll(t, unknown)
	out, err := h.setupFrom(rexBinary, "", onlySwitchAndRex)
	runWant(t, out, err)
	h.hubRuns("pi-1", "pi-2")
	h.edit(h.lua, "The plugin's entry", "My entry")

	// An edited file stays, and the state with it.
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Rex plugin, Switch from 1.x. The settings and the state are kept too")
	runWant(t, out, nil, h.lua+" was changed")
	h.wantThere(true, h.lua, h.Installed(), h.Database(), h.HubAnswer("pi-1"))

	out, err = h.uninstall("y\ny\ny\n", UninstallOptions{Purge: true})
	names := strings.Replace(strings.Join(unknown, "\n  "), filepath.Join("chat", "posts.jsonl"), "chat", 1)
	runWant(t, out, err, "Deleted RaptorPack's settings and state.", "RaptorPack doesn't know them:\n  "+names+"\n")
	if got := readAll(t, unknown); got != theirs {
		t.Errorf("the files changed:\n%s", got)
	}
	editWantNames(t, h.HubAnswer("pi-9"), "pi-9.err", "pi-9.exit", "pi-9.md", "runs.jsonl")
	editWantNames(t, h.Installed(), "chat", "hub", "setup.json")
}

// Without the list, uninstall can't know what is ours.
func TestLinkedHomeUninstallWithoutTheList(t *testing.T) {
	h := newLinkedHome(t)
	out, err := h.setupFrom(rexBinary, "", onlySwitchAndRex)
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
func TestLinkedHomePiStatusLink(t *testing.T) {
	for name, text := range map[string]string{"same": string(assets.PiStatus), "older": piStatusOlder} {
		t.Run(name, func(t *testing.T) { testLinkedHomePiStatusLink(t, text) })
	}
}

func testLinkedHomePiStatusLink(t *testing.T, text string) {
	h := newLinkedHome(t)
	hookStub(t, "pi", "0.62.0", "0")
	editPut(t, filepath.Join(h.clone, "agents", "pi-rex-status.ts"), text, 0o644)
	path := filepath.Join(h.Home, ".pi", "agent", "extensions", "rex-status.ts")
	target, err := filepath.Rel(filepath.Dir(path), filepath.Join(h.extensions(), "agents", "pi-rex-status.ts"))
	if err != nil {
		t.Fatal(err)
	}
	h.link(target, path)
	back, checkout := h.afterwards(), h.checkoutSnapshot()
	h.hookState("pi-status", rexBinary, Absent, "")

	out, err := h.setupLoadable(SetupOptions{Yes: true})
	runWant(t, out, err, "Replace the link "+path+" to "+target+" by a file\n", "Installed: Switch from 1.x, Pi status, Rex plugin")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		t.Errorf("%s is no file: %v", path, err)
	}
	h.hookState("pi-status", rexBinary, Current, "")
	out, err = h.setupLoadable(SetupOptions{Yes: true})
	runWant(t, out, err, "Nothing to change.")

	out, err = h.uninstallLoadable("")
	runWant(t, out, err, "Put back the link "+path+" to "+target)
	h.wantLink(path, target)
	h.wantBack(back, checkout)
}

// linkPiStatus links Pi's status file into the checkout, as the user did.
func (h linkedHome) linkPiStatus() (path, target string) {
	editPut(h.t, filepath.Join(h.clone, "agents", "pi-rex-status.ts"), string(assets.PiStatus), 0o644)
	path = filepath.Join(h.Home, ".pi", "agent", "extensions", "rex-status.ts")
	target = filepath.Join(h.extensions(), "agents", "pi-rex-status.ts")
	h.link(target, path)
	return path, target
}

// Without the Pi status, its link would lead nowhere. That counts without Pi too.
func TestLinkedHomePiStatusIsNeeded(t *testing.T) {
	for _, hasPi := range []bool{false, true} {
		h := newLinkedHome(t)
		if hasPi {
			hookStub(t, "pi", "0.62.0", "0")
		}
		path, target := h.linkPiStatus()
		back, checkout := h.afterwards(), h.checkoutSnapshot()

		before := h.snapshot()
		_, err := h.setupLoadable(onlySwitchAndRex)
		runWantErr(t, err, "it needs Pi status (not installed). Run `raptorpack setup --only switch-from-1x,rex-plugin,pi-status`")
		h.wantSnapshot(before)

		out, err := h.setupLoadable(SetupOptions{Yes: true, Only: append([]string{"pi-status"}, switchAndRex...)})
		runWant(t, out, err, "Installed: Switch from 1.x, Pi status, Rex plugin.")
		editWant(t, path, string(assets.PiStatus), 0o644)
		out, err = h.uninstallLoadable("")
		runWant(t, out, err, "Put back the link "+path+" to "+target)
		h.wantBack(back, checkout)

		// The default choice has it.
		out, err = h.setupLoadable(SetupOptions{Yes: true})
		runWant(t, out, err, "Installed: Switch from 1.x, Pi status, Rex plugin")
		editWant(t, path, string(assets.PiStatus), 0o644)
	}
}
