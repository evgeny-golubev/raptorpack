package setup

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

const statuslineKey = "statusLine"

func claudeStatusline(env Env) Item {
	return statusline(env, Item{
		ID: idClaudeStatusline, Title: "Claude status line", program: "claude",
		unavailable: func() string { return notInstalled(env, "claude") },
	}, "claude", "CLAUDE_CONFIG_DIR", ".claude")
}

func agyStatusline(env Env) Item {
	return statusline(env, Item{
		ID: idAgyStatusline, Title: "agy status line", program: "agy",
		Note:        "Restart each Antigravity that runs.",
		unavailable: func() string { return notInstalled(env, "agy") },
	}, "agy", "", filepath.Join(".gemini", "antigravity-cli"))
}

func statusline(env Env, it Item, agent, variable, folder string) Item {
	command := shellQuote(env.Binary) + " statusline " + agent
	mark := hookMark(env, command)
	entry := jsonEntry{Path: []string{statuslineKey}, Value: hookHandler{Type: "command", Command: command}, Mark: mark}
	it = agentItem(env, it, variable, folder, jsonEntries("settings.json", entry))
	if len(it.changes) == 0 {
		return it
	}
	path := it.changes[0].path
	// State and Plan read the file again, and report the error.
	if f, _ := ReadFile(env.Paths.Home, path); statuslineIsTheirs(f.Data, mark) {
		it.changes = nil
		missing := it.unavailable
		it.unavailable = func() string {
			if reason := missing(); reason != "" {
				return reason
			}
			return fmt.Sprintf("%s has a status line of your own. Unless its script saves its input for the sidecar already, "+
				`add this line to it, after the input was read into $input: printf '%%s' "$input" | %s >/dev/null`, path, command)
		}
	}
	return it
}

// statuslineIsTheirs also says so of a command that only calls ours among others,
// as the user may put the line that we tell them to add into the settings.
func statuslineIsTheirs(settings []byte, mark string) bool {
	root, err := jsonParse(settings)
	if err != nil {
		return false
	}
	i := root.index(statuslineKey)
	if i < 0 {
		return false
	}
	var now struct{ Command string }
	_ = json.Unmarshal(root.members[i].text(settings), &now) // theirs when it has no command
	folder, isOurs := strings.CutSuffix(now.Command, mark)
	folder, quoted := strings.CutPrefix(folder, "'")
	return !isOurs || !quoted || strings.Contains(strings.ReplaceAll(folder, `'\''`, ""), "'")
}

// statuslinesForget takes a status line of ours that the user replaced by
// another one out of the record, or uninstall would remove theirs.
func statuslinesForget(home string, r *record) {
	for path, rec := range r.Files {
		for _, id := range []string{idClaudeStatusline, idAgyStatusline} {
			was := rec.Items[id].Entries
			if len(was) == 0 {
				continue
			}
			if f, _ := ReadFile(home, path); !statuslineIsTheirs(f.Data, was[0].Mark) {
				continue
			}
			delete(rec.Items, id)
			if len(rec.Items) == 0 {
				delete(r.Files, path)
			}
		}
	}
}
