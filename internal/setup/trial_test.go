package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

// newTrial returns a normal install and a trial that share the home folder,
// with Claude, Codex and Pi.
func newTrial(t *testing.T) (normal, trial itemHome) {
	t.Helper()
	h := newItemHome(t)
	own := os.Getenv("RAPTORPACK_HOME")
	t.Setenv("HOME", filepath.Join(own, "home")) // short enough for a socket
	if err := os.MkdirAll(filepath.Join(own, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, moved := range []bool{true, false} {
		if !moved {
			t.Setenv("RAPTORPACK_HOME", "")
		}
		p, err := paths.New()
		if err != nil || p.Moved() != moved {
			t.Fatalf("%+v, %v", p, err)
		}
		h = itemHome{t: t, Paths: p, lua: p.RexPlugin(), init: p.RexInit(), json: filepath.Join(p.Home, ".claude", "settings.json")}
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
	for _, path := range []string{h.lua, h.init, h.json, filepath.Join(h.Home, ".codex", "hooks.json"), filepath.Join(h.Home, ".pi/agent/extensions/raptorpack.ts")} {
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
			runWant(t, out, err, "Pi extension was edited, so it's left alone: ", "Codex hooks was edited", "Claude Code hooks was edited", otherInstall, "Nothing to change.")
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

func TestTrialBesideTheRexPlugin(t *testing.T) {
	normal, trial := newTrial(t)
	hooks := SetupOptions{Yes: true, Only: []string{"hooks-claude"}}
	if out, err := trial.setup("", hooks); err != nil {
		t.Fatal(out, err)
	}
	stopped := "The daemon isn't running, so the hooks deliver nothing"
	trial.problems(trial.doctor(), [2]string{stopped, "Run `raptorpack daemon` in a pane."})

	if out, err := normal.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}}); err != nil {
		t.Fatal(out, err)
	}
	r := trial.doctor()
	trial.problems(r, [2]string{stopped, "Run `raptorpack daemon` in a pane."})
	if it := r.item("rex-plugin"); it.State != Absent {
		t.Errorf("item %+v", it)
	}

	rex := func() string {
		lua, err := os.ReadFile(normal.lua)
		if err != nil {
			t.Fatal(err)
		}
		init, err := os.ReadFile(normal.init)
		if err != nil {
			t.Fatal(err)
		}
		return string(lua) + string(init)
	}
	before := rex()
	out, err := trial.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "still installed: Rex plugin")
	runWant(t, out, nil, "Removed: Claude Code hooks.", "it can stay", "you can delete "+trial.Config+" and "+trial.State+" by hand")
	if strings.Contains(out, "rex-plugin") {
		t.Errorf("suggests the Rex plugin in a trial:\n%s", out)
	}
	if rex() != before {
		t.Error("the normal install's Rex plugin changed")
	}

	if out, err := normal.uninstall("", UninstallOptions{Yes: true}); err != nil {
		t.Fatal(out, err)
	}
	if out, err := normal.setup("", hooks); err != nil {
		t.Fatal(out, err)
	}
	normal.problems(normal.doctor(), [2]string{stopped, "`raptorpack setup --only rex-plugin`"})

	// A trial that has the Rex plugin all the same isn't told to install it again.
	if out, err := trial.setup("", SetupOptions{Yes: true, Only: []string{"rex-plugin"}}); err != nil {
		t.Fatal(out, err)
	}
	trial.edit(trial.lua, "local M = {}", "local M = { mine = 1 }")
	for _, p := range trial.doctor().Problems {
		if strings.Contains(p.Fix, "--only rex-plugin") || strings.HasPrefix(p.What, "Rex plugin") && !strings.Contains(p.Fix, "Run `raptorpack uninstall`") {
			t.Errorf("problem %+v", p)
		}
	}
}
