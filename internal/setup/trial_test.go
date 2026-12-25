package setup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// newTrial returns a normal install and a trial that share the home folder,
// with Claude, Codex and Pi.
func newTrial(t *testing.T) (normal, trial itemHome) {
	t.Helper()
	h := newItemHome(t)
	t.Setenv("RAPTORPACK_HOME", filepath.Dir(h.Home))
	for _, moved := range []bool{true, false} {
		if !moved {
			t.Setenv("RAPTORPACK_HOME", "")
		}
		p, err := paths.New()
		if err != nil || p.Moved() != moved {
			t.Fatalf("%+v, %v", p, err)
		}
		h = itemHome{t: t, Paths: p, lua: filepath.Join(p.LuaPlugin(), "init.lua"), init: p.RexInit(), json: filepath.Join(p.Home, ".claude", "settings.json")}
		if moved {
			trial = h
		}
	}
	doctorRex(t)
	for program, version := range map[string]string{"claude": "2.1.347", "codex": "codex-cli 0.177.4", "pi": "0.62.0"} {
		hookStub(t, program, version, "0")
	}
	editPut(t, h.json, runSettings, 0o640)
	return h, trial
}

func (h itemHome) setupFrom(binary, answers string, o SetupOptions) (string, error) {
	h.t.Helper()
	var out strings.Builder
	err := Setup(NewEnv(h.Paths, binary), o, strings.NewReader(answers), &out)
	return out.String(), err
}

// installed has the files of the agents and Rex, without any list.
func (h itemHome) installed() string {
	h.t.Helper()
	var all []string
	for _, path := range []string{h.lua, h.RexPlugin(), h.init, h.json, filepath.Join(h.Home, ".codex", "hooks.json"), filepath.Join(h.Home, ".pi/agent/extensions/raptorpack.ts")} {
		data, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			h.t.Fatal(err)
		}
		all = append(all, path+"\n"+string(data))
	}
	return strings.Join(all, "\n")
}

func TestTwoInstalls(t *testing.T) {
	yes := SetupOptions{Yes: true, Only: []string{"hooks-claude", "hooks-codex", "hooks-pi"}}
	for name, binary := range map[string]string{"same binary": hookBinary, "another binary": "/trial/raptorpack"} {
		t.Run(name, func(t *testing.T) {
			normal, trial := newTrial(t)
			before := normal.installed()
			want := func(h itemHome, files string) {
				t.Helper()
				if got := h.installed(); got != files {
					t.Errorf("now:\n%s\nwant:\n%s", got, files)
				}
			}
			out, err := trial.setupFrom(binary, "", yes)
			runWant(t, out, err, "Installed: Claude Code hooks, Codex hooks, Pi extension.")
			theirs := trial.installed()

			out, err = normal.setup("", yes)
			runWant(t, out, err, "Pi extension was edited, so it's left alone: ", "Codex hooks was edited", "Claude Code hooks was edited", otherInstall, nothingElse)
			want(normal, theirs)
			_, err = normal.uninstall("", UninstallOptions{Yes: true})
			runWantErr(t, err, "still installed: Claude Code hooks, Codex hooks, Pi extension")
			want(normal, theirs)
			normal.problemsHave(otherInstall)

			// The user takes it over all the same.
			out, err = normal.setup("y\ny\ny\n", SetupOptions{Only: yes.Only})
			runWant(t, out, err, "Installed: Claude Code hooks, Codex hooks, Pi extension.")
			ours := normal.installed()
			out, err = trial.uninstall("", UninstallOptions{Yes: true})
			if binary == hookBinary {
				runWant(t, out, err)
				normal.problemsHave("it was installed, but nothing of it is there")
			} else {
				runWantErr(t, err, "still installed: Claude Code hooks, Codex hooks, Pi extension")
				runWant(t, out, nil, otherInstall)
				want(normal, ours)
			}
			for _, h := range []itemHome{normal, trial} {
				out, err = h.uninstall("", UninstallOptions{Yes: true})
				runWant(t, out, err)
			}
			if left := normal.installed(); strings.Contains(left, "hook claude") || strings.Contains(left, "hook codex") || strings.Contains(left, "Installed by") {
				t.Errorf("left:\n%s", left)
			}

			// The other one first, as the text says.
			editPut(t, normal.json, runSettings, 0o640)
			if err := os.RemoveAll(filepath.Join(normal.Home, ".codex")); err != nil {
				t.Fatal(err)
			}
			for _, h := range []itemHome{trial, normal} {
				out, err = h.setupFrom(binary, "", yes)
				runWant(t, out, err, "Installed: Claude Code hooks, Codex hooks, Pi extension.")
				out, err = h.uninstall("", UninstallOptions{Yes: true})
				runWant(t, out, err)
				want(h, before)
			}
		})
	}
}

func (h itemHome) problemsHave(text string) {
	h.t.Helper()
	found := 0
	for _, p := range Doctor(h.t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion).Problems {
		if strings.Contains(p.What+p.Fix, text) {
			found++
		}
	}
	if found != 3 {
		h.t.Errorf("%d problems say %q", found, text)
	}
}

func TestTrialBesideThePlugins(t *testing.T) {
	normal, trial := newTrial(t)
	testenv.Stub(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub)
	hooks := SetupOptions{Yes: true, Only: []string{"hooks-claude"}}
	plugins := SetupOptions{Yes: true, Only: []string{"rex-plugin", "claude-plugin"}}
	stopped := "The daemon isn't running, so the hooks deliver nothing"
	if out, err := normal.setup("", hooks); err != nil {
		t.Fatal(out, err)
	}
	normal.problems(normal.doctor(), [2]string{stopped, "`raptorpack setup --only rex-plugin`"})
	for _, o := range []SetupOptions{{Yes: true}, plugins} {
		if out, err := normal.setup("", o); err != nil {
			t.Fatal(out, err)
		}
	}
	normal.wantClaudeLog(claudeAdd()...)
	claudeFolder := filepath.Join(normal.Home, ".claude/plugins")
	files := func() string {
		t.Helper()
		all := normal.installed()
		for _, path := range []string{filepath.Join(claudeFolder, "known_marketplaces.json"), filepath.Join(claudeFolder, "installed_plugins.json"), normal.Installed()} {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			all += string(data)
		}
		return all
	}
	before := files()

	for _, id := range plugins.Only {
		_, err := trial.setup("", SetupOptions{Yes: true, Only: []string{id}})
		runWantErr(t, err, "can't be installed: "+notInTrial())
	}
	out, err := trial.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Rex plugin: can't be installed: "+notInTrial(), "Claude Code plugin: can't be installed: "+notInTrial(),
		"Claude Code hooks was edited, so it's left alone")
	trial.wantClaudeLog()
	if files() != before {
		t.Error("the trial's setup changed the normal install's files")
	}

	r := trial.doctor()
	for _, id := range plugins.Only {
		if it := r.item(id); it.State != Unavailable || it.Reason != notInTrial() {
			t.Errorf("item %+v", it)
		}
	}
	for _, p := range r.Problems {
		if strings.Contains(p.What+p.Fix, "plugin") {
			t.Errorf("problem %+v", p)
		}
	}

	if out, err := normal.uninstall("", UninstallOptions{Yes: true}); err != nil {
		t.Fatal(out, err)
	}
	if out, err := normal.setup("", plugins); err != nil {
		t.Fatal(out, err)
	}
	if out, err := trial.setup("", hooks); err != nil {
		t.Fatal(out, err)
	}
	normal.wantClaudeLog(append(slices.Clone(claudeTakenOut), claudeAdd()...)...)
	trial.problems(trial.doctor(), [2]string{stopped, "Run `raptorpack daemon` in a pane."})
	out, err = trial.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Removed: Claude Code hooks.", "Deleted RaptorPack's settings and state.")
	if strings.Contains(out, "Rex plugin") || strings.Contains(out, "Claude Code plugin") {
		t.Errorf("names the normal install's plugins:\n%s", out)
	}
	trial.wantClaudeLog()
	normal.rexState(Current)
	normal.hookState("claude-plugin", hookBinary, Current, "")
}

// A trial's purge leaves the normal install's folders, and RaptorPack 3's names
// mean nothing in its own.
func TestTrialPurge(t *testing.T) {
	normal, trial := newTrial(t)
	normal.hubRuns("pi-1")
	trial.hubRuns("pi-1")
	editPut(t, normal.Settings(), "", 0o600)
	theirs := filepath.Join(trial.State, "setup.json")
	editPut(t, theirs, "", 0o600)
	before := normal.snapshot()
	out, err := trial.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Deleted RaptorPack's settings and state.", "RaptorPack doesn't know them:\n  "+theirs+"\n")
	editWantNames(t, theirs, "setup.json")
	normal.wantThere(true, normal.Settings(), normal.Database(), normal.HubAnswer("pi-1"))
	normal.wantSnapshot(before)
}

// Up to 2.0 a trial could install both plugins, Claude Code's from GitHub.
func TestOldTrialWithThePlugins(t *testing.T) {
	_, trial := newTrial(t)
	testenv.Stub(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub)
	before := trial.installed()
	trial.install20()
	claudeFilesPut(t, filepath.Join(trial.Home, ".claude"), `"raptorpack": {"source": `+claudeOurs+`}`, claudeUserScope(claudePluginID))
	record := trial.item().record
	record.Programs = append(record.Programs, "claude-plugin")
	if err := record.save(); err != nil {
		t.Fatal(err)
	}
	theirs := trial.installed()

	found := 0
	for _, p := range trial.doctor().Problems {
		if strings.Contains(p.What, notInTrial()) && strings.HasPrefix(p.Fix, "Run `raptorpack uninstall`") {
			found++
		}
		if strings.Contains(p.Fix, "setup --only") {
			t.Errorf("problem %+v", p)
		}
	}
	if found != 2 {
		t.Errorf("%d problems name the plugins, want 2", found)
	}

	out, err := trial.setup("", SetupOptions{Yes: true, Only: []string{"hooks-pi"}})
	runWant(t, out, err, "Installed: Pi extension.")
	_, err = trial.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}})
	runWantErr(t, err, "can't be changed and stays as it is: "+notInTrial())
	out, err = trial.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Rex plugin", "Claude Code plugin", "Pi extension", "Removed: ")
	trial.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
	if theirs == before || trial.installed() != before {
		t.Errorf("left:\n%s", trial.installed())
	}
}

// The lines of init.lua are the normal install's to switch.
func TestNoSwitchInATrial(t *testing.T) {
	normal, trial := newTrial(t)
	theirs := "require(\"extensions.rex-flow\")\n" + pondLine
	normal.putV1()
	editPut(t, normal.init, theirs, 0o644)
	_, err := trial.setup("", SetupOptions{Yes: true, Only: []string{"switch-from-1x"}})
	runWantErr(t, err, "Switch from 1.x can't be installed: "+notInTrial())
	out, err := trial.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Switch from 1.x: can't be installed: "+notInTrial(), "Installed: ")
	trial.switchState(Unavailable, notInTrial())
	editWant(t, normal.init, theirs, 0o644)

	out, err = normal.setup("", SetupOptions{Yes: true, Only: switchAndRex})
	runWant(t, out, err, "Installed: Switch from 1.x, Rex plugin.")
	off := switchMarker + "require(\"extensions.rex-flow\")\n" + pondOff + rexBlock
	editWant(t, normal.init, off, 0o644)
	trial.switchState(Unavailable, notInTrial())
	out, err = trial.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: ")
	editWant(t, normal.init, off, 0o644)

	// Up to 2.0 a trial could switch the lines off, and its uninstall puts them back.
	if err := os.Rename(normal.Installed(), trial.Installed()); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(trial.doctor().Problems, func(p Problem) bool {
		return p.What == "Switch from 1.x: "+notInTrial() && strings.HasPrefix(p.Fix, "Run `raptorpack uninstall`")
	}) {
		t.Errorf("no problem names the switch: %+v", trial.doctor().Problems)
	}
	out, err = trial.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from 1.x.")
	editWant(t, normal.init, theirs, 0o644)
}

// A trial that 2.0 listed the plugin in leaves the normal install's, also when Claude
// Code knows its folder by another name.
func TestOldTrialLeavesTheNormalPlugin(t *testing.T) {
	normal, trial := newTrial(t)
	testenv.Stub(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub)
	out, err := normal.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Installed: Claude Code plugin.")
	normal.wantClaudeLog(claudeAdd()...)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(normal.ClaudePlugins(), link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{normal.ClaudePlugins(), normal.ClaudePlugins() + "/", link} {
		claudeFilesPut(t, filepath.Join(normal.Home, ".claude"), `"raptorpack": {"source": {"source": "directory", "path": "`+path+`"}}`, `"raptorpack@raptorpack": [{"scope": "user", "version": "`+claudePluginVersion+`"}]`)
		editPut(t, trial.Installed(), `{"Files": {}, "Links": {}, "Folders": null, "Programs": ["claude-plugin"]}`, 0o600)
		out, err := trial.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "Claude Code plugin stays, since it comes from the folder "+path+", which isn't this RaptorPack's.")
		wantNone(t, out, "Removed:", "Run claude")
		trial.wantClaudeLog()
		trial.wantThere(false, trial.Installed())
		normal.hookState("claude-plugin", hookBinary, Current, "")
	}
}
