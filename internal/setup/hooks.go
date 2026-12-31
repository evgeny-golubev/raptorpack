package setup

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// hookGroup is an item in an event's array of Claude and Codex. Without a
// matcher it runs for every tool and every kind of start.
type hookGroup struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []hookHandler `json:"hooks"`
}

// hookHandler is an item in an event's array of agy, which has no groups there.
type hookHandler struct {
	Type        string `json:"type"`
	Command     string `json:"command"`
	Timeout     int    `json:"timeout,omitempty"` // seconds
	AsyncRewake bool   `json:"asyncRewake,omitempty"`
}

// The first version that knows asyncRewake.
var claudeOldest = []int{2, 1, 69}

var versionNumber = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)`)

func claudeHooks(env Env) Item {
	wait := hookHandler{
		Type: "command", Command: hookCommand(env, "claude wait"),
		Timeout: 24 * 60 * 60, AsyncRewake: true,
	}
	postTool := hookHandler{Type: "command", Command: hookCommand(env, "claude post-tool")}
	question := hookHandler{Type: "command", Command: hookCommand(env, "claude question"), Timeout: wait.Timeout}
	return agentItem(env, Item{
		ID: idClaudeHooks, Title: "Claude Code hooks", program: "claude",
		unavailable: func() string { return claudeUnavailable(env) },
	}, "CLAUDE_CONFIG_DIR", ".claude", jsonEntries("settings.json",
		groupEntry(env, "SessionStart", "", wait),
		groupEntry(env, "Stop", "", wait),
		groupEntry(env, "PostToolUse", "", postTool),
		groupEntry(env, "PermissionRequest", "AskUserQuestion", question),
	))
}

func codexHooks(env Env) Item {
	entry := func(event, ours string) jsonEntry {
		return groupEntry(env, event, "", hookHandler{Type: "command", Command: hookCommand(env, "codex "+ours)})
	}
	return agentItem(env, Item{
		ID: idCodexHooks, Title: "Codex hooks", program: "codex",
		Note:        "Trust the hooks in Codex: type `/hooks`. Codex skips them until then, and again after each change to them.",
		unavailable: func() string { return notInstalled(env, "codex") },
	}, "CODEX_HOME", ".codex", jsonEntries("hooks.json",
		entry("SessionStart", "session-start"),
		entry("PreToolUse", "pre-tool"),
		entry("PostToolUse", "post-tool"),
		entry("Stop", "stop"),
	))
}

func agyHooks(env Env) Item {
	entry := func(event, ours string) jsonEntry {
		command := hookCommand(env, "agy "+ours)
		return jsonEntry{Path: []string{"raptorpack", event}, Item: true,
			Value: hookHandler{Type: "command", Command: command}, Mark: hookMark(env, command)}
	}
	return Item{
		ID: idAgyHooks, Title: "Antigravity hooks", program: "agy",
		Note: "Restart each Antigravity that runs.",
		changes: []change{jsonEntries(filepath.Join(env.Paths.Home, ".gemini", "config", "hooks.json"),
			entry("PreInvocation", "pre-invocation"),
			entry("Stop", "stop"),
		)},
		unavailable: func() string { return notInstalled(env, "agy") },
	}
}

func grokHooks(env Env) Item {
	entry := func(event, ours string) jsonEntry {
		return groupEntry(env, event, "", hookHandler{Type: "command", Command: hookCommand(env, "grok "+ours)})
	}
	return agentItem(env, Item{
		ID: idGrokHooks, Title: "Grok hooks", program: "grok",
		Note:        "Restart each Grok that runs. In a folder that it hasn't asked about yet, it asks whether you trust it, and runs no hooks until you do.",
		unavailable: func() string { return notInstalled(env, "grok") },
	}, "GROK_HOME", ".grok", jsonEntries(filepath.Join("hooks", "raptorpack.json"),
		entry("PostToolUse", "post-tool"),
		entry("Stop", "stop"),
	))
}

// agentItem adds c, whose path is in the agent's folder. The variable moves that.
func agentItem(env Env, it Item, variable, folder string, c change) Item {
	it.variable = variable
	dir := filepath.Join(env.Paths.Home, folder)
	if moved := env.Getenv(variable); moved != "" {
		if !filepath.IsAbs(moved) {
			it.unavailable = func() string { return fmt.Sprintf("$%s must be a full path, not %q", variable, moved) }
			return it
		}
		dir = moved
	}
	c.rel, c.path = c.path, filepath.Join(dir, c.path)
	it.changes = []change{c}
	return it
}

func groupEntry(env Env, event, matcher string, h hookHandler) jsonEntry {
	return jsonEntry{Path: []string{"hooks", event}, Item: true,
		Value: hookGroup{Matcher: matcher, Hooks: []hookHandler{h}}, Mark: hookMark(env, h.Command)}
}

// hookMark is the command without the binary's folder, so that the hook of an
// install from another folder is found too.
func hookMark(env Env, command string) string {
	return strings.TrimPrefix(command, "'"+strings.ReplaceAll(filepath.Dir(env.bin()), "'", `'\''`))
}

// hookCommand quotes the path for `sh -c`, which Claude and agy use, and for
// the user's own shell, which Codex uses.
func hookCommand(env Env, args string) string {
	return shellQuote(env.bin()) + " hook " + args
}

func claudeUnavailable(env Env) string {
	out, err := env.Version("claude")
	if errors.Is(err, exec.ErrNotFound) {
		return "claude isn't installed"
	}
	if err != nil {
		return err.Error()
	}
	match := versionNumber.FindStringSubmatch(out)
	if match == nil {
		return fmt.Sprintf("can't read the version in %q, which `claude --version` printed", out)
	}
	var version []int
	for _, digits := range match[1:] {
		n, err := strconv.Atoi(digits)
		if err != nil {
			return "claude --version: " + err.Error()
		}
		version = append(version, n)
	}
	if slices.Compare(version, claudeOldest) < 0 {
		return fmt.Sprintf("Claude Code %s is too old: its hooks need %d.%d.%d", match[0], claudeOldest[0], claudeOldest[1], claudeOldest[2])
	}
	return ""
}

// notInstalled ignores other errors, since the version doesn't matter.
func notInstalled(env Env, program string) string {
	if _, err := env.Version(program); errors.Is(err, exec.ErrNotFound) {
		return program + " isn't installed"
	}
	return ""
}
