package pond

import (
	"maps"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// programAccents has brand colours for an outfit's accent, such as the
// builder's hard hat. The body keeps its kind's colour.
var programAccents = map[string]string{
	"go":    "#00ADD8",                     // Go gopher blue
	"cargo": "#F74C00", "rustc": "#F74C00", // Ferris orange
	"python": "#3776AB", "python3": "#3776AB", "pip": "#3776AB",
	"node": "#5FA04E",
	"npm":  "#CB3837", "npx": "#CB3837",
	"pnpm": "#F69220",
	"yarn": "#2C8EBF",
	"bun":  "#FBF0DF", "bunx": "#FBF0DF",
	"tsc":  "#3178C6",
	"ruby": "#CC342D", "rake": "#CC342D", "bundle": "#CC342D",
	"swift":  "#F05138",
	"dotnet": "#512BD4",
}

var outfitOfKind = map[string]string{
	"agent":   "robot",
	"editor":  "coder",
	"git":     "git",
	"build":   "builder",
	"server":  "server",
	"remote":  "diver",
	"shell":   "sleeper",
	"monitor": "lookout",
	"other":   "plain",
}

var kindOfProgram = func() map[string]string {
	kinds := map[string][]string{
		"editor": {"nvim", "vim", "vi", "hx", "helix", "emacs", "nano", "micro", "kak", "code", "zed"},
		"git":    {"git", "gh", "lazygit", "tig", "gitui", "jj"},
		"build": {
			"go", "cargo", "rustc", "make", "cmake", "ninja", "npm", "npx", "pnpm", "yarn", "bun", "bunx",
			"node", "deno", "tsc", "jest", "vitest", "python", "python3", "pytest", "pip", "uv", "ruby",
			"rake", "bundle", "swift", "xcodebuild", "gradle", "mvn", "java", "dotnet", "mix", "elixir",
		},
		"server": {
			"docker", "kubectl", "k9s", "helm", "psql", "postgres", "mysql", "mongod", "mongosh",
			"redis-server", "redis-cli", "nginx", "caddy", "sqlite3", "terraform",
		},
		"remote": {"ssh", "mosh", "scp", "rsync", "sftp", "tailscale", "et"},
		"shell":  {"zsh", "bash", "fish", "sh", "dash", "nu", "login"},
		"agent":  {"codex", "agy", "pi", "gemini", "aider", "opencode", "cursor-agent", "amp", "goose", "crush", "qwen"},
	}
	byName := map[string]string{}
	for kind, names := range kinds {
		for _, n := range names {
			byName[n] = kind
		}
	}
	return byName
}()

// programKind is the kind of crab for a program, and its plain name. ps shows
// an exiting process's name in parentheses, and a login shell's starts with -.
func programKind(argv0 string) (kind, name string) {
	name = strings.TrimRight(argv0, "/")
	name = name[strings.LastIndex(name, "/")+1:]
	if strings.HasPrefix(name, "(") && strings.HasSuffix(name, ")") && len(name) >= 2 {
		name = name[1 : len(name)-1]
	}
	name = strings.TrimPrefix(name, "-")
	if kind, ok := kindOfProgram[strings.ToLower(name)]; ok {
		return kind, name
	}
	return "other", name
}

// kindCrab is the crab of a program's kind, with the brand accent of its name.
// The kind can differ from the name's: a pane listening on a port is a server.
func kindCrab(kind, name string) crab {
	return crab{outfit: outfitOfKind[kind], state: busy, colour: colours[kind], accent: programAccents[name]}
}

// agentCrab is an agent session's crab in its theme, without its state.
func agentCrab(kind agent.Kind, model, effort string) crab {
	theme := ui.ThemeOf(kind)
	return crab{outfit: agentOutfit(kind, model, effort), colour: string(theme.Accent), gradient: theme.Ink.Gradient}
}

// subagentCrab is a running subagent's crab, in its agent's subagent colour.
func subagentCrab(kind agent.Kind, agentType, task string) crab {
	return crab{outfit: subagentOutfit(agentType, task), state: busy, colour: string(ui.ThemeOf(kind).Agent)}
}

// agentOutfit is an agent session's outfit. Only Claude Code dresses by its
// model: a Claude model in another agent doesn't.
func agentOutfit(kind agent.Kind, model, effort string) string {
	if kind != agent.Claude {
		return codexOutfit(effort)
	}
	return claudeOutfit(model, effort)
}

func claudeOutfit(model, effort string) string {
	model, effort = strings.ToLower(model), strings.ToLower(effort)
	switch {
	case strings.Contains(model, "fable"):
		return "wizard"
	case strings.Contains(model, "opus"):
		switch effort {
		case "max":
			return "scientist"
		case "xhigh":
			return "painter"
		case "high":
			return "royal"
		case "low":
			return "ninja"
		}
		return "cowboy"
	case strings.Contains(model, "sonnet"):
		return "musician"
	case strings.Contains(model, "haiku"):
		return "gardener"
	}
	return "plain"
}

// codexOutfit is a Codex-like session's outfit, from its reasoning effort.
func codexOutfit(effort string) string {
	switch strings.ToLower(effort) {
	case "xhigh", "high":
		return "scientist"
	case "low", "minimal":
		return "ninja"
	}
	return "robot"
}

// outfitWords pick a subagent's outfit; a word in its type or task that starts
// with one counts ("reviewing" for "review"), and the longest one wins
// ("docker" is a server, not a doc). One of three letters or fewer counts only
// whole, or with -s, -es or -ing.
var outfitWords = map[string][]string{
	"explorer":  {"explor", "search", "find", "locat", "investigat", "research", "scan", "survey", "look"},
	"planner":   {"plan", "architect", "outline", "spec", "strateg", "roadmap", "propos"},
	"lookout":   {"review", "audit", "verif", "check", "inspect", "monitor", "watch", "validat", "critiqu"},
	"builder":   {"build", "test", "compil", "fix", "implement", "install", "setup", "ci"},
	"coder":     {"code", "coding", "edit", "refactor", "renam", "port", "rewrit", "patch"},
	"git":       {"git", "commit", "branch", "merg", "rebas", "diff", "pr", "pull"},
	"server":    {"server", "docker", "database", "db", "api", "deploy", "infra", "sql", "backend"},
	"diver":     {"debug", "trac", "dig", "deep", "root", "profil", "crash", "bug", "ssh"},
	"robot":     {"agent", "automat", "workflow", "script", "bot", "orchestrat"},
	"scientist": {"analy", "experiment", "benchmark", "measur", "data", "metric", "stat"},
	"painter":   {"design", "ui", "css", "style", "layout", "visual", "icon", "theme", "color", "sprite"},
	"musician":  {"doc", "readme", "writ", "summar", "explain", "translat", "note", "compos"},
	"gardener":  {"clean", "prun", "tidy", "remov", "delet", "upgrad", "depend", "migrat"},
	"ninja":     {"quick", "fast", "small", "simpl", "minor", "tiny"},
	"royal":     {"lead", "coordinat", "manag", "decid", "approv"},
	"cowboy":    {"wrangl", "hunt", "chase", "round"},
	"wizard":    {"generat", "transform", "magic", "convert", "prompt"},
}

// subagentOutfits can be picked at random, in a fixed order.
var subagentOutfits = slices.Sorted(maps.Keys(outfitWords))

// subagentOutfit is from the first word of its type, then its task, that names
// one; otherwise one picked by the text, so that it keeps it every redraw.
func subagentOutfit(agentType, task string) string {
	text := asciiLower(agentType + " " + task)
	for _, word := range asciiWords(text) {
		best, length := "", 0
		for _, outfit := range subagentOutfits {
			for _, stem := range outfitWords[outfit] {
				var hit bool
				if len(stem) > 3 {
					hit = strings.HasPrefix(word, stem)
				} else {
					hit = word == stem || word == stem+"s" || word == stem+"es" || word == stem+"ing"
				}
				if hit && len(stem) > length {
					best, length = outfit, len(stem)
				}
			}
		}
		if best != "" {
			return best
		}
	}
	var hash int64
	for i := range len(text) {
		hash = (hash*31 + int64(text[i])) % 2147483647
	}
	return subagentOutfits[hash%int64(len(subagentOutfits))]
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// asciiWords are the runs of ASCII letters in lowercase s.
func asciiWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r < 'a' || r > 'z' })
}
