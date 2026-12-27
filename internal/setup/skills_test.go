package setup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var skillCases = []struct{ id, program, variable, usual string }{
	{"skills-codex", "codex", "CODEX_HOME", ".codex"},
	{"skills-agy", "agy", "", ".gemini/config"},
	{"skills-pi", "pi", "PI_CODING_AGENT_DIR", ".pi/agent"},
	{"skills-opencode", "opencode", "XDG_CONFIG_HOME", ".config/opencode"},
	{"skills-grok", "grok", "GROK_HOME", ".grok"},
}

// skillWant checks that the agent's folder holds the plugin's own skills.
func skillWant(t *testing.T, folder string) {
	t.Helper()
	for _, name := range []string{"raptorpack-chat", "raptorpack-hub"} {
		plugin, err := os.ReadFile(filepath.Join("../../plugins/raptorpack/skills", name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		editWant(t, filepath.Join(folder, "skills", name, "SKILL.md"), string(plugin), 0o644)
	}
}

func newSkillHome(t *testing.T) (h itemHome, chat string) {
	t.Helper()
	h = newItemHome(t)
	hookStub(t, "agy", "1.5.22", "0")
	return h, filepath.Join(h.Home, ".gemini/config/skills/raptorpack-chat")
}

func TestSkillsInstallAndRemove(t *testing.T) {
	for _, c := range skillCases {
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			h.hookState(c.id, hookBinary, Unavailable, c.program+" isn't installed")
			hookStub(t, c.program, "1.0.0", "0")
			editPut(t, filepath.Join(h.Home, c.usual, "skills/theirs/SKILL.md"), "theirs", 0o644)
			before := h.snapshot()
			h.hookState(c.id, hookBinary, Absent, "")
			h.hookApply(c.id, hookBinary)
			skillWant(t, filepath.Join(h.Home, c.usual))
			h.hookState(c.id, "/other/raptorpack", Current, "")
			h.hookRemove(c.id)
			h.wantSnapshot(before)
		})
	}
}

func TestSkillsInAMovedFolder(t *testing.T) {
	for _, c := range skillCases {
		if c.variable == "" {
			continue
		}
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			hookStub(t, c.program, "1.0.0", "0")
			before := h.snapshot()
			moved := t.TempDir()
			t.Setenv(c.variable, moved)
			h.hookApply(c.id, hookBinary)
			folder := moved
			if c.id == "skills-opencode" {
				folder = filepath.Join(moved, "opencode")
			}
			skillWant(t, folder)
			t.Setenv(c.variable, "")
			h.hookState(c.id, hookBinary, Outdated, "but this shell points to")
			t.Setenv(c.variable, moved)
			h.hookRemove(c.id)
			h.wantSnapshot(before)
			editWantNames(t, filepath.Join(moved, "x"))

			t.Setenv(c.variable, "some/folder")
			h.hookState(c.id, hookBinary, Unavailable, "$"+c.variable+" must be a full path")
		})
	}
}

// 1.x told its users to link a skill's folder into its checkout.
func TestSkillsLinkedFolder(t *testing.T) {
	h, chat := newSkillHome(t)
	checkout := filepath.Join(h.Home, "extensions/plugins/raptorpack/skills/raptorpack-chat")
	editPut(t, filepath.Join(checkout, "SKILL.md"), "1.x", 0o644)
	h.link(checkout, chat)
	before := h.snapshot()
	h.hookState("skills-agy", hookBinary, Unavailable, chat+" is a link to "+checkout+", as 1.x installed it")
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"skills-agy"}})
	runWantErr(t, err, "delete the link, then run setup again")
	h.wantSnapshot(before)
	if out != "" {
		t.Errorf("it printed:\n%s", out)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "No item is installed.")
	h.wantSnapshot(before)

	if err := os.Remove(chat); err != nil {
		t.Fatal(err)
	}
	h.hookApply("skills-agy", hookBinary)
	skillWant(t, filepath.Join(h.Home, ".gemini/config"))
	editWant(t, filepath.Join(checkout, "SKILL.md"), "1.x", 0o644)
}

func TestSkillsLinkedFile(t *testing.T) {
	h, chat := newSkillHome(t)
	target := filepath.Join(h.Home, "mine.md")
	editPut(t, target, "mine", 0o444)
	h.link(target, filepath.Join(chat, "SKILL.md"))
	before := h.snapshot()
	h.hookState("skills-agy", hookBinary, Edited, notListed)
	only := []string{"skills-agy"}
	out, err := h.setup("", SetupOptions{Yes: true, Only: only})
	runWant(t, out, err, "left alone")
	h.wantSnapshot(before)

	out, err = h.setup("y\n", SetupOptions{Only: only})
	runWant(t, out, err, "Replace the link "+filepath.Join(chat, "SKILL.md")+" to "+target+" by a file", "Installed: agy skills.")
	skillWant(t, filepath.Join(h.Home, ".gemini/config"))
	editWant(t, target, "mine", 0o444)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: agy skills.")
	h.wantSnapshot(before)
}

// A link to a checkout of this version is the user's, and stays.
func TestSkillsLinkedToTheSame(t *testing.T) {
	h, chat := newSkillHome(t)
	for _, name := range []string{"raptorpack-chat", "raptorpack-hub"} {
		plugin, err := filepath.Abs(filepath.Join("../../plugins/raptorpack/skills", name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		h.link(plugin, filepath.Join(filepath.Dir(chat), name, "SKILL.md"))
	}
	before := h.snapshot()
	h.hookState("skills-agy", hookBinary, Current, "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"skills-agy"}})
	runWant(t, out, err, "Nothing to change.")
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "No item is installed.")
	h.wantSnapshot(before)
}

func TestSkillsEdited(t *testing.T) {
	h, chat := newSkillHome(t)
	h.hookApply("skills-agy", hookBinary)
	path := filepath.Join(chat, "SKILL.md")
	h.edit(path, "name: raptorpack-chat", "name: raptorpack-chat-mine")
	edited, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h.hookState("skills-agy", hookBinary, Edited, path+" was changed")
	only := []string{"skills-agy"}
	out, err := h.setup("", SetupOptions{Yes: true, Only: only})
	runWant(t, out, err, "agy skills was edited, so it's left alone")
	_, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, "still installed: agy skills")
	editWant(t, path, string(edited), 0o644)

	out, err = h.setup("y\n", SetupOptions{Only: only})
	runWant(t, out, err, "Installed: agy skills.")
	skillWant(t, filepath.Join(h.Home, ".gemini/config"))
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: agy skills.")
	// The edit stays in the backup, beside which an agent finds no skill.
	editWantNames(t, path, "SKILL.md"+backupSuffix)
	editWant(t, path+backupSuffix, string(edited), 0o644)
	editWantNames(t, chat, "raptorpack-chat")
}

// A user's own skill in the folder of ours starts as ours does, and is kept. One
// with our front matter is ours, from another version, and goes without a backup.
func TestSkillsOfTheSameName(t *testing.T) {
	front, _, _ := strings.Cut(string(skillFiles[0].data), "\n---\n")
	for text, ours := range map[string]bool{
		"---\nname: raptorpack-chat\ndescription: Mine.\n---\n\nMy own notes\n": false,
		front + "\n---\n\nAn older body\n":                                      true,
	} {
		h, chat := newSkillHome(t)
		path := filepath.Join(chat, "SKILL.md")
		editPut(t, path, text, 0o644)
		before := h.snapshot()
		out, err := h.setup("y\n", SetupOptions{Only: []string{"skills-agy"}})
		runWant(t, out, err, "Installed: agy skills.")
		skillWant(t, filepath.Join(h.Home, ".gemini/config"))
		if ours {
			editWantNames(t, path, "SKILL.md")
		} else {
			editWant(t, path+backupSuffix, text, 0o644)
		}
		out, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "Removed: agy skills.")
		if ours {
			editWantNames(t, path)
		} else {
			h.wantSnapshot(before)
		}
	}
}

// A 1.x user's copy of one skill stays theirs when setup adds the other.
func TestSkillsOneByHand(t *testing.T) {
	h, chat := newSkillHome(t)
	path := filepath.Join(chat, "SKILL.md")
	editPut(t, path, string(skillFiles[0].data), 0o644)
	before := h.snapshot()
	h.hookState("skills-agy", hookBinary, Outdated, "lacks our part")
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"skills-agy"}})
	runWant(t, out, err, "Installed: agy skills.")
	skillWant(t, filepath.Join(h.Home, ".gemini/config"))
	h.hookState("skills-agy", hookBinary, Current, "")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: agy skills.")
	h.wantSnapshot(before)
}

// Pi's whole skills folder may be a link, as to ~/.agents/skills.
func TestSkillsInALinkedSkillsFolder(t *testing.T) {
	h := newItemHome(t)
	hookStub(t, "pi", "0.62.0", "0")
	shared := filepath.Join(h.Home, ".agents/skills")
	editPut(t, filepath.Join(shared, "theirs/SKILL.md"), "theirs", 0o644)
	h.link(shared, filepath.Join(h.Home, ".pi/agent/skills"))
	before := h.snapshot()
	h.hookState("skills-pi", hookBinary, Unavailable, "nothing is changed behind a linked folder")
	_, err := h.setup("", SetupOptions{Yes: true, Only: []string{"skills-pi"}})
	runWantErr(t, err, "is a link to "+shared)
	h.wantSnapshot(before)
}

// The front matter is YAML, where a plain value with ": " or " #" in it breaks the
// skill, and some agents then skip it.
func TestSkillsFrontMatter(t *testing.T) {
	for _, s := range skillFiles {
		lines := strings.SplitN(string(s.data), "\n", 5)
		description, ok := strings.CutPrefix(lines[2], "description: ")
		if lines[0] != "---" || lines[1] != "name: "+s.name || !ok || lines[3] != "---" {
			t.Errorf("%s: the front matter isn't the name and the description:\n%s", s.name, strings.Join(lines[:4], "\n"))
		}
		if strings.Contains(description, ": ") || strings.Contains(description, " #") {
			t.Errorf("%s: the description needs quotes: %s", s.name, description)
		}
	}
}

// skillsOld makes setup put the skills in the folders of 2.0.0-beta.3 until the
// test ends or the returned function is called.
func skillsOld(t *testing.T) (done func()) {
	t.Helper()
	now := skillFiles
	done = func() { skillFiles = now }
	t.Cleanup(done)
	skillFiles = slices.Clone(now)
	for i, old := range []string{"rex-chat", "rex-hub"} {
		skillFiles[i].name = old
	}
	return done
}

// Setup up to 2.0.0-beta.3 put the skills in the folders rex-chat and rex-hub.
// It removes those copies, but a user's own folder of the same name stays.
func TestSkillsOldNames(t *testing.T) {
	h := newItemHome(t)
	hookStub(t, "codex", "1.0.0", "0")
	skills := filepath.Join(h.Home, ".codex/skills")
	editPut(t, filepath.Join(skills, "theirs/SKILL.md"), "theirs", 0o644)
	before := h.snapshot()
	only := []string{"skills-codex"}
	oldChat, oldHub := filepath.Join(skills, "rex-chat/SKILL.md"), filepath.Join(skills, "rex-hub/SKILL.md")

	done := skillsOld(t)
	h.hookApply("skills-codex", hookBinary)
	done()
	h.hookState("skills-codex", hookBinary, Outdated, " is from another version")
	doctorRex(t)
	h.problems(h.doctor(), [2]string{"Codex skills: outdated, ", "Run `raptorpack setup --only skills-codex`."})
	out, err := h.setup("", SetupOptions{Yes: true, Only: only})
	runWant(t, out, err, "Create "+filepath.Join(skills, "raptorpack-chat/SKILL.md"), "Delete "+oldChat+"\n", "Delete "+oldHub+"\n", "Installed: Codex skills.")
	skillWant(t, filepath.Join(h.Home, ".codex"))
	editWantNames(t, filepath.Join(skills, "x"), "raptorpack-chat", "raptorpack-hub", "theirs")
	h.hookRemove("skills-codex")
	h.wantSnapshot(before)

	// Uninstall removes them too.
	done = skillsOld(t)
	h.hookApply("skills-codex", hookBinary)
	done()
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Delete "+oldChat+"\n", "Delete "+oldHub+"\n", "Removed: Codex skills.")
	h.wantSnapshot(before)

	mine := "---\nname: rex-hub\ndescription: Mine.\n---\n"
	editPut(t, oldHub, mine, 0o644)
	h.hookApply("skills-codex", hookBinary)
	h.hookRemove("skills-codex")
	editWant(t, oldHub, mine, 0o644)
}

func TestGrokSkillsBesideTheClaudePlugin(t *testing.T) {
	h := newItemHome(t)
	hookStub(t, "grok", "2.0.25", "0")
	settings := filepath.Join(h.Home, ".claude/settings.json")
	editPut(t, settings, `{"enabledPlugins":{"raptorpack@raptorpack":true}}`, 0o644)
	h.hookState("skills-grok", hookBinary, Unavailable, "from the Claude Code plugin")
	editPut(t, settings, `{"enabledPlugins":{"raptorpack@raptorpack":false}}`, 0o644)
	h.hookState("skills-grok", hookBinary, Absent, "")
}

func TestCursorSkillsGoAway(t *testing.T) {
	h := newItemHome(t)
	cursor := filepath.Join(h.Home, ".cursor/skills")
	editPut(t, filepath.Join(cursor, "theirs/SKILL.md"), "theirs", 0o644)
	before := h.snapshot()
	env := NewEnv(h.Paths, hookBinary)
	old := skills(env, Item{ID: idCursorSkills, Title: "Cursor skills"}, "", ".cursor", "skills")
	items, err := withRecord(env.Paths, []Item{old})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := items[0].Plan()
	if err != nil {
		t.Fatal(err)
	}
	if err := items[0].Apply(plan); err != nil {
		t.Fatal(err)
	}
	skillWant(t, filepath.Dir(cursor))

	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{idCursorSkills}})
	runWant(t, out, err, "== Cursor skills (to remove)\n", "Delete ")
	h.wantSnapshot(before)
	if items, err := Items(env); err != nil || slices.ContainsFunc(items, func(it Item) bool { return it.ID == idCursorSkills }) {
		t.Errorf("the item is still there: %v", err)
	}
}
