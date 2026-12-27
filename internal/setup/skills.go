package setup

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/evgeny-golubev/raptorpack"
)

// The skills of the raptorpack plugin, by their folder's name. Claude Code gets
// them from the plugin itself.
var skillFiles = []struct {
	name string
	data []byte
}{
	{"raptorpack-chat", pluginSkill("raptorpack-chat")},
	{"raptorpack-hub", pluginSkill("raptorpack-hub")},
}

func pluginSkill(name string) []byte {
	return raptorpack.PluginFiles()["plugins/raptorpack/skills/"+name+"/SKILL.md"]
}

func codexSkills(env Env) Item {
	return skills(env, Item{
		ID: idCodexSkills, Title: "Codex skills", program: "codex",
		Note:        "Restart each Codex that runs.",
		unavailable: func() string { return notInstalled(env, "codex") },
	}, "CODEX_HOME", ".codex", "skills")
}

func agySkills(env Env) Item {
	return skills(env, Item{
		ID: idAgySkills, Title: "agy skills", program: "agy",
		Note:        "Restart each Antigravity that runs.",
		unavailable: func() string { return notInstalled(env, "agy") },
	}, "", filepath.Join(".gemini", "config"), "skills")
}

func piSkills(env Env) Item {
	return skills(env, Item{
		ID: idPiSkills, Title: "Pi skills", program: "pi",
		Note:        "Type `/reload` in each Pi that runs, or restart it.",
		unavailable: func() string { return notInstalled(env, "pi") },
	}, "PI_CODING_AGENT_DIR", filepath.Join(".pi", "agent"), "skills")
}

// openCodeSkills takes OpenCode 2 too: skills are only text, and need no plugin API.
func openCodeSkills(env Env) Item {
	return skills(env, Item{
		ID: idOpenCodeSkills, Title: "OpenCode skills", program: "opencode",
		Note:        "Restart each OpenCode that runs.",
		unavailable: func() string { return notInstalled(env, "opencode") },
	}, "XDG_CONFIG_HOME", ".config", filepath.Join("opencode", "skills"))
}

// grokSkills aren't needed beside the Claude Code plugin, as Grok loads those too.
func grokSkills(env Env) Item {
	return skills(env, Item{
		ID: idGrokSkills, Title: "Grok skills", program: "grok",
		Note: "Restart each Grok that runs.",
		unavailable: func() string {
			if claudePluginOn(env) {
				return "Grok has them from the Claude Code plugin"
			}
			return notInstalled(env, "grok")
		},
	}, "GROK_HOME", ".grok", "skills")
}

func claudePluginOn(env Env) bool {
	dir := cmp.Or(env.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(env.Paths.Home, ".claude"))
	data, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	var settings struct {
		Plugins map[string]any `json:"enabledPlugins"`
	}
	_ = json.Unmarshal(data, &settings)
	return settings.Plugins[claudePluginID] == true
}

// cursorSkills takes out what 2.7 installed for Cursor's program: Grok reads that
// folder too, and would have each skill twice.
func cursorSkills(env Env) []Item {
	if r, err := loadRecord(env.Paths.Home, env.Paths.Installed()); err != nil || !r.lists(idCursorSkills) {
		return nil
	}
	return []Item{{ID: idCursorSkills, Title: "Cursor skills (to remove)"}}
}

// skills puts each skill into skillsFolder, which is in the agent's folder. 1.x told
// its users to link a skill's folder into its checkout, and nothing is written
// behind a linked folder, so such a link makes the item unavailable. A linked
// SKILL.md is replaced and put back like any linked file.
func skills(env Env, it Item, variable, folder, skillsFolder string) Item {
	// 1.x users who copied the same file keep it.
	it.byHand = true
	for _, s := range skillFiles {
		next := agentItem(env, it, variable, folder, wholeFile(filepath.Join(skillsFolder, s.name, "SKILL.md"), s.data))
		if len(next.changes) == 0 {
			return next // a variable that isn't a full path
		}
		next.changes = append(it.changes, next.changes...)
		it = next
	}
	for _, c := range it.changes {
		dir := filepath.Dir(c.path)
		info, err := os.Lstat(dir)
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		target, _ := os.Readlink(dir)
		it.changes = nil
		it.unavailable = func() string {
			return fmt.Sprintf("%s is a link to %s, as 1.x installed it, and nothing is written behind a linked folder. "+
				"The agent reads the skill from there. To have setup install it instead, delete the link, then run setup again", dir, target)
		}
		break
	}
	return it
}
