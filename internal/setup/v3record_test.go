package setup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

const v3TakenOver = "RaptorPack 3 installed a part of these, and this version takes it over: "

var hooksOnly = SetupOptions{Yes: true, Only: []string{"hooks-claude"}}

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

func (h v3Home) setupJSON() string { return filepath.Join(h.State, "setup.json") }

// lists tells whether installed.json has the item.
func (h v3Home) lists(id string) bool {
	h.t.Helper()
	r, err := loadRecord(h.Home, h.Installed())
	if err != nil {
		h.t.Fatal(err)
	}
	return r.lists(id)
}

func TestV3Sum(t *testing.T) {
	for text, want := range map[string]string{
		"": "0000150500000000", "abc": "0b885c8b001998f2", "é\n": "0b8a063b00336660",
	} {
		if got := v3Sum([]byte(text)); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
	entry := v3Canon([]byte(`{ "type": "command", "command": "'/home/u/.local/bin/raptorpack' hook agy stop" }`))
	if got := v3Sum(entry); got != "52d9df854f0c4d8a" {
		t.Errorf("%s: %s", entry, got)
	}
}

func TestV3PartsAreUpdated(t *testing.T) {
	for name, over20 := range map[string]bool{"alone": false, "over 2.0": true} {
		t.Run(name, func(t *testing.T) {
			h := newV3Home(t)
			files := h.addAgents(over20)
			listed := readAll(t, []string{h.setupJSON()})

			out, err := h.setupFrom(rexBinary, "", SetupOptions{Yes: true})
			runWant(t, out, err, v3TakenOver+"Claude Code hooks, Codex hooks, Antigravity hooks, Pi extension, agy status line, Codex skills, agy skills, Cursor skills.",
				"run `bin/raptorpack setup --yes` in its folder.\n")
			if strings.Contains(out, "edited") {
				t.Error(out)
			}
			now := readAll(t, files)
			if strings.Contains(now, "/.local/bin/") || strings.Contains(now, "/opt/homebrew") || strings.Contains(now, "RaptorPack 3\n") {
				t.Errorf("a part of an older version is left:\n%s", now)
			}
			for part, want := range map[string]int{
				"hook claude wait": 2, "hook claude post-tool": 1, "hook codex ": 4, "hook agy ": 2, "statusline agy": 1, `"theirs"`: 1, `"mine"`: 3,
			} {
				if got := strings.Count(now, part); got != want {
					t.Errorf("%s: %d times, want %d in:\n%s", part, got, want, now)
				}
			}
			for _, id := range v3Agents {
				h.hookState(id, rexBinary, Current, "")
			}
			out, err = h.setupFrom(rexBinary, "", SetupOptions{Yes: true})
			runWant(t, out, err, "Nothing to change.")

			out, err = h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "Removed: ")
			for _, path := range files {
				data, err := os.ReadFile(path)
				if strings.HasSuffix(path, ".json") {
					// Without 2.0's list, nobody knows who made the arrays in Codex's file.
					empty := strings.Contains(string(data), "[]") && (over20 || !strings.Contains(path, ".codex"))
					if err != nil || strings.Contains(string(data), "raptorpack") || empty {
						t.Errorf("%s: %s, %v", path, data, err)
					}
				} else if !os.IsNotExist(err) {
					t.Errorf("%s is left: %v", path, err)
				}
				if _, err := os.Lstat(filepath.Dir(path)); strings.HasSuffix(path, "SKILL.md") && !over20 && !os.IsNotExist(err) {
					t.Errorf("the folder of %s is left: %v", path, err)
				}
			}
			if got := readAll(t, []string{h.setupJSON()}); got != listed {
				t.Errorf("setup.json changed:\n%s", got)
			}
		})
	}
}

// What a run doesn't apply stays RaptorPack 3's, and a later run takes it over.
func TestV3PartsOfOtherItemsStay(t *testing.T) {
	h := newV3Home(t)
	files := h.addAgents(false)
	before := readAll(t, files)
	stay := func(when string, files []string, ids ...string) {
		t.Helper()
		if got := readAll(t, files); !strings.HasSuffix(before, got) {
			t.Errorf("after %s:\n%s\nwant:\n%s", when, got, before)
		}
		for _, id := range ids {
			if h.lists(id) {
				t.Errorf("%s: %s is listed", when, id)
			}
		}
	}
	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err, "Installed: Switch from RaptorPack 3, Rex plugin.")
	if strings.Contains(out, v3TakenOver) {
		t.Error(out)
	}
	stay("setup", files, v3Agents...)

	// Uninstall names them, since they still are there.
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Rex plugin, Switch from RaptorPack 3.")
	stay("uninstall", files, v3Agents...)

	out, err = h.setupFrom(rexBinary, "", hooksOnly)
	runWant(t, out, err, v3TakenOver+"Claude Code hooks.", "Installed: Claude Code hooks.")
	h.hookState("hooks-claude", rexBinary, Current, "")
	stay("the hooks", files[1:], v3Agents[1:]...)
}

func TestV3PartsAfterANo(t *testing.T) {
	h := newV3Home(t)
	h.addAgents(true)
	before, listed := h.snapshot(), readAll(t, []string{h.Installed(), h.setupJSON()})
	for _, o := range []SetupOptions{{Only: hooksOnly.Only}, {DryRun: true}} {
		out, err := h.setupFrom(rexBinary, "n\n", o)
		runWant(t, out, err, v3TakenOver)
		h.wantSnapshot(before)
		if got := readAll(t, []string{h.Installed(), h.setupJSON()}); got != listed {
			t.Errorf("the lists changed:\n%s", got)
		}
	}
}

func TestV3PartsAfterACrash(t *testing.T) {
	o := SetupOptions{Yes: true, Only: []string{"hooks-claude", "hooks-agy"}}
	between := false
	for n, more := 1, true; more; n++ {
		h := newV3Home(t)
		files := h.addAgents(false)
		agy := []string{files[slices.Index(v3Agents, "hooks-agy")]}
		before := readAll(t, agy)
		more = crashAt(t, n, func() error {
			_, err := h.setupFrom(rexBinary, "", o)
			return err
		})
		if h.lists("hooks-claude") && !h.lists("hooks-agy") {
			between = true
			if got := readAll(t, agy); got != before {
				t.Errorf("write %d: hooks-agy changed without being listed:\n%s", n, got)
			}
		}
		out, err := h.setupFrom(rexBinary, "", o)
		runWant(t, out, err)
		for _, id := range o.Only {
			h.hookState(id, rexBinary, Current, "")
		}
		if now := readAll(t, []string{h.json, agy[0]}); strings.Contains(now, "/.local/bin/") {
			t.Errorf("write %d: a hook of RaptorPack 3 is left:\n%s", n, now)
		}
	}
	if !between {
		t.Error("no crash between the items")
	}
}

// Only setup takes parts over, and not for a trial.
func TestV3PartsWithoutSetup(t *testing.T) {
	h := newV3Home(t)
	h.addAgents(false)
	if err := os.Remove(h.Installed()); err != nil {
		t.Fatal(err)
	}
	before, listed := h.snapshot(), readAll(t, []string{h.setupJSON()})
	unchanged := func() {
		t.Helper()
		h.wantSnapshot(before)
		if got := readAll(t, []string{h.setupJSON()}); got != listed {
			t.Errorf("setup.json changed:\n%s", got)
		}
		if _, err := os.Lstat(h.Installed()); !os.IsNotExist(err) {
			t.Errorf("installed.json: %v", err)
		}
	}
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "RaptorPack 3 installed a part of these, which stays: Claude Code hooks")
	unchanged()
	doctorRex(t)
	if got := h.doctor().item("hooks-claude").State; got != Edited {
		t.Errorf("doctor: hooks-claude is %s", got)
	}
	unchanged()
	out, _, err = h.refresh("", true, false)
	runWant(t, out, err, "The installed items need no change.")
	unchanged()

	t.Setenv("RAPTORPACK_HOME", filepath.Dir(h.Home))
	trial := h.itemHome
	if trial.Paths, err = paths.New(); err != nil {
		t.Fatal(err)
	}
	out, err = trial.setupFrom(rexBinary, "", hooksOnly)
	runWant(t, out, err, "Claude Code hooks was edited, so it's left alone", nothingElse)
	unchanged()
}

// What the user changed or removed since is theirs.
func TestV3PartsEdited(t *testing.T) {
	for name, c := range map[string]struct {
		id, file, old, new string
	}{
		"skill":       {"skills-codex", ".codex/skills/raptorpack-hub/SKILL.md", "RaptorPack 3", "mine"},
		"extension":   {"hooks-pi", ".pi/agent/extensions/raptorpack.ts", "RaptorPack 3", "mine"},
		"hook":        {"hooks-agy", ".gemini/config/hooks.json", `hook agy stop"`, `hook agy stop", "timeout": 5`},
		"codex hook":  {"hooks-codex", ".codex/hooks.json", `hook codex stop"`, `hook codex stop", "timeout": 5`},
		"gone":        {"hooks-claude", ".claude/settings.json", "' hook claude post-tool", "' other"},
		"status line": {"statusline-agy", ".gemini/antigravity-cli/settings.json", `statusline agy"`, `statusline agy", "padding": 1`},
	} {
		t.Run(name, func(t *testing.T) {
			h := newV3Home(t)
			h.addAgents(false)
			h.edit(filepath.Join(h.Home, c.file), c.old, c.new)
			before := h.snapshot()
			out, err := h.setupFrom(rexBinary, "", SetupOptions{Yes: true, Only: []string{c.id}})
			runWant(t, out, err, "was edited, so it's left alone", nothingElse)
			h.wantSnapshot(before)
		})
	}
}

// A part that is as wanted already is listed too, so that uninstall finds it.
func TestV3PartsWithTheSameContent(t *testing.T) {
	h := newV3Home(t)
	files := h.addAgents(false)
	chat := files[slices.IndexFunc(files, func(path string) bool {
		return strings.HasSuffix(path, ".gemini/config/skills/raptorpack-chat/SKILL.md")
	})]
	old, now := readAll(t, []string{chat}), string(pluginSkill("raptorpack-chat"))
	_, text, _ := strings.Cut(old, "\n")
	editPut(t, chat, now, 0o644)
	h.edit(h.setupJSON(), `"`+v3Sum([]byte(strings.TrimSuffix(text, "\n")))+`"`, `"`+v3Sum([]byte(now))+`"`)

	o := SetupOptions{Yes: true, Only: []string{"skills-agy"}}
	out, err := h.setupFrom(rexBinary, "", o)
	runWant(t, out, err, "Installed: agy skills.")
	out, err = h.setupFrom(rexBinary, "", o)
	runWant(t, out, err, "Nothing to change.")
	_, _ = h.uninstall("", UninstallOptions{Yes: true}) // the other parts stay
	if _, err := os.Lstat(chat); !os.IsNotExist(err) {
		t.Errorf("%s is left: %v", chat, err)
	}
}

func TestV3BrokenList(t *testing.T) {
	for _, text := range []string{"", "{\"items\": {", "[]", "{\"items\": 1}"} {
		h := newV3Home(t)
		h.addAgents(true)
		editPut(t, h.setupJSON(), text, 0o600)
		before := h.snapshot()
		for _, o := range []SetupOptions{{Yes: true}, {DryRun: true}, {Yes: true, Import: true}} {
			_, err := h.setupFrom(rexBinary, "", o)
			runWantErr(t, err, h.setupJSON()+" is broken")
			h.wantSnapshot(before)
			editWant(t, h.setupJSON(), text, 0o600)
		}
	}
}

func TestV3PartsOutsideHome(t *testing.T) {
	h := newV3Home(t)
	outside := filepath.Join(filepath.Dir(h.Home), "codex")
	t.Setenv("CODEX_HOME", outside)
	files := h.addAgents(false)
	before := readAll(t, files)
	o := SetupOptions{Yes: true, Only: []string{"hooks-codex", "skills-codex"}}
	out, err := h.setupFrom(rexBinary, "", o)
	runWant(t, out, err, outside+"/hooks.json is in RaptorPack 3's list but not in your home folder, so ",
		outside+"/skills/raptorpack-hub/SKILL.md is in", "Codex hooks was edited", "Codex skills was edited")
	if got := readAll(t, files); got != before {
		t.Errorf("changed:\n%s", got)
	}
}
