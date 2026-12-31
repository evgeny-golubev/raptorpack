package setup

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

const hookBinary = "/opt/my tools/raptorpack"

// hookCase is an agent whose file already has another tool's hooks.
type hookCase struct {
	id, program, version string
	variable, file       string
	before, after        string
}

var hookCases = []hookCase{
	{
		id: "hooks-claude", program: "claude", version: "2.1.347 (Claude Code)",
		variable: "CLAUDE_CONFIG_DIR", file: ".claude/settings.json",
		before: `{
  "model": "opus",
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "theirs"}]}
    ]
  }
}
`,
		after: `{"model": "opus", "hooks": {
  "Stop": [
    {"hooks": [{"type": "command", "command": "theirs"}]},
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook claude wait", "timeout": 86400, "asyncRewake": true}]}
  ],
  "SessionStart": [
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook claude wait", "timeout": 86400, "asyncRewake": true}]}
  ],
  "PostToolUse": [
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook claude post-tool"}]}
  ],
  "PermissionRequest": [
    {"matcher": "AskUserQuestion", "hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook claude question", "timeout": 86400}]}
  ]
}}`,
	},
	{
		id: "hooks-codex", program: "codex", version: "codex-cli 0.177.4",
		variable: "CODEX_HOME", file: ".codex/hooks.json",
		before: `{
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "theirs", "timeout": 5}]}
    ]
  }
}
`,
		after: `{"hooks": {
  "SessionStart": [
    {"hooks": [{"type": "command", "command": "theirs", "timeout": 5}]},
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook codex session-start"}]}
  ],
  "PreToolUse": [
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook codex pre-tool"}]}
  ],
  "PostToolUse": [
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook codex post-tool"}]}
  ],
  "Stop": [
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook codex stop"}]}
  ]
}}`,
	},
	{
		id: "hooks-agy", program: "agy", version: "1.5.22",
		file: ".gemini/config/hooks.json",
		before: `{
  "theirs": {
    "Stop": [{"type": "command", "command": "theirs"}]
  }
}
`,
		after: `{
  "theirs": {"Stop": [{"type": "command", "command": "theirs"}]},
  "raptorpack": {
    "PreInvocation": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook agy pre-invocation"}],
    "Stop": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook agy stop"}]
  }
}`,
	},
	{
		id: "hooks-grok", program: "grok", version: "2.0.25",
		variable: "GROK_HOME", file: ".grok/hooks/raptorpack.json",
		before: `{
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "theirs"}]}
    ]
  }
}
`,
		after: `{"hooks": {
  "Stop": [
    {"hooks": [{"type": "command", "command": "theirs"}]},
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook grok stop"}]}
  ],
  "PostToolUse": [
    {"hooks": [{"type": "command", "command": "'/opt/my tools/raptorpack' hook grok post-tool"}]}
  ]
}}`,
	},
}

// hookItem finds the item anew each time, as a new process would.
func (h itemHome) hookItem(id, binary string) Item {
	h.t.Helper()
	items, err := Items(NewEnv(h.Paths, binary))
	if err != nil {
		h.t.Fatal(err)
	}
	for _, it := range items {
		if it.ID == id {
			return it
		}
	}
	h.t.Fatalf("no %s item", id)
	return Item{}
}

func (h itemHome) hookState(id, binary string, want State, reason string) {
	h.t.Helper()
	if got, why := h.hookItem(id, binary).State(); got != want || !strings.Contains(why, reason) {
		h.t.Errorf("%s: state %s (%s), want %s (%s)", id, got, why, want, reason)
	}
}

func (h itemHome) hookApply(id, binary string) {
	h.t.Helper()
	it := h.hookItem(id, binary)
	p, err := it.Plan()
	if err != nil {
		h.t.Fatal(err)
	}
	if err := it.Apply(p); err != nil {
		h.t.Fatal(err)
	}
	h.hookState(id, binary, Current, "")
}

func (h itemHome) hookRemove(id string) {
	h.t.Helper()
	it := h.hookItem(id, hookBinary)
	h.takeOut(it)
}

// hookStub puts a program in PATH that prints output and ends with code.
func hookStub(t *testing.T, program, output, code string) {
	t.Helper()
	stub := "#!/bin/sh\n[ \"$*\" = --version ] || exit 9\necho '" + output + "'\nexit " + code + "\n"
	testenv.Stub(t, filepath.Join(os.Getenv("PATH"), program), stub)
}

func hookWantJSON(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !jsonSame(got, []byte(want)) {
		t.Errorf("%s:\n%s\nwant:\n%s", path, got, want)
	}
}

func TestHooksInstallAndRemove(t *testing.T) {
	for _, c := range hookCases {
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			hookStub(t, c.program, c.version, "0")
			path := filepath.Join(h.Home, c.file)
			editPut(t, path, c.before, 0o600)
			before := h.snapshot()

			h.hookState(c.id, hookBinary, Absent, "")
			h.hookApply(c.id, hookBinary)
			hookWantJSON(t, path, c.after)

			installed := h.snapshot()
			if p, err := h.hookItem(c.id, hookBinary).Plan(); err != nil || p.changes() {
				t.Errorf("a second plan has %v, %v", p, err)
			}
			h.hookApply(c.id, hookBinary)
			h.wantSnapshot(installed)

			h.hookRemove(c.id)
			h.wantSnapshot(before)
		})
	}
}

func TestHooksWithoutAFile(t *testing.T) {
	for _, c := range hookCases {
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			hookStub(t, c.program, c.version, "0")
			h.hookApply(c.id, hookBinary)
			h.hookRemove(c.id)
			if _, err := os.Lstat(filepath.Join(h.Home, c.file)); !os.IsNotExist(err) {
				t.Errorf("%s is still there: %v", c.file, err)
			}
		})
	}
}

func TestClaudeHooksUpgradeFrom28(t *testing.T) {
	h := newItemHome(t)
	c := hookCases[0]
	hookStub(t, c.program, c.version, "0")
	editPut(t, h.json, c.before, 0o600)
	before := h.snapshot()

	old := h.hookItem(c.id, hookBinary)
	ours := &old.changes[0].ours
	ours.Entries = slices.DeleteFunc(ours.Entries, func(e jsonEntry) bool { return e.Path[1] == "PermissionRequest" })
	p, err := old.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Apply(p); err != nil {
		t.Fatal(err)
	}

	h.hookState(c.id, hookBinary, Outdated, "")
	h.hookApply(c.id, hookBinary)
	hookWantJSON(t, h.json, c.after)
	h.hookRemove(c.id)
	h.wantSnapshot(before)
}

func TestClaudeHooksBesideTheUsersPermissionRequest(t *testing.T) {
	const theirs = `{"matcher": "AskUserQuestion", "hooks": [{"type": "command", "command": "theirs"}]}`
	const alone = `{
  "hooks": {
    "PermissionRequest": [
      ` + theirs + `
    ]
  }
}
`
	h := newItemHome(t)
	hookStub(t, "claude", "2.1.347 (Claude Code)", "0")
	editPut(t, h.json, alone, 0o600)
	h.hookApply("hooks-claude", hookBinary)
	h.hookRemove("hooks-claude")
	editWant(t, h.json, alone, 0o600)

	// Added later, to the list that setup made.
	editPut(t, h.json, "{}\n", 0o600)
	h.hookApply("hooks-claude", hookBinary)
	h.edit(h.json, `"PermissionRequest": [`, `"PermissionRequest": [`+theirs+`,`)
	h.hookState("hooks-claude", hookBinary, Current, "")
	h.hookRemove("hooks-claude")
	hookWantJSON(t, h.json, alone)
}

func TestHooksFollowTheBinary(t *testing.T) {
	for _, c := range hookCases {
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			hookStub(t, c.program, c.version, "0")
			path := filepath.Join(h.Home, c.file)
			editPut(t, path, c.before, 0o600)
			h.hookApply(c.id, "/old/raptorpack")
			h.hookState(c.id, hookBinary, Outdated, "")
			h.hookApply(c.id, hookBinary)
			hookWantJSON(t, path, c.after)
		})
	}
}

func TestHooksInAMovedFolder(t *testing.T) {
	for _, c := range hookCases {
		if c.variable == "" {
			continue
		}
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			hookStub(t, c.program, c.version, "0")
			moved, usual := t.TempDir(), filepath.Join(h.Home, c.file)
			editPut(t, usual, c.before, 0o600)
			t.Setenv(c.variable, moved)
			h.hookApply(c.id, hookBinary)
			_, rel, _ := strings.Cut(c.file, "/")
			if _, err := os.Lstat(filepath.Join(moved, rel)); err != nil {
				t.Error(err)
			}
			editWant(t, usual, c.before, 0o600)
			h.hookRemove(c.id)

			t.Setenv(c.variable, "some/folder")
			h.hookState(c.id, hookBinary, Unavailable, "$"+c.variable+" must be a full path")
		})
	}
}

func TestHooksUnavailable(t *testing.T) {
	h := newItemHome(t)
	for _, c := range hookCases {
		h.hookState(c.id, hookBinary, Unavailable, c.program+" isn't installed")
	}
	for output, want := range map[string]string{
		"2.1.68 (Claude Code)":                   "2.1.68 is too old",
		"2.0.100 (Claude Code)":                  "2.0.100 is too old",
		"1.9.99 (Claude Code)":                   "1.9.99 is too old",
		"2.1 (Claude Code)":                      "can't read the version",
		"":                                       "can't read the version",
		"2.1.99999999999999999999 (Claude Code)": "out of range",
	} {
		hookStub(t, "claude", output, "0")
		h.hookState("hooks-claude", hookBinary, Unavailable, want)
	}
	for _, output := range []string{"2.1.69 (Claude Code)", "2.1.347 (Claude Code)", "2.10.0", "10.0.0"} {
		hookStub(t, "claude", output, "0")
		h.hookState("hooks-claude", hookBinary, Absent, "")
	}

	// Only Claude's version matters.
	for _, program := range []string{"claude", "codex", "agy"} {
		hookStub(t, program, "2.1.347", "1")
	}
	h.hookState("hooks-claude", hookBinary, Unavailable, "claude --version")
	h.hookState("hooks-codex", hookBinary, Absent, "")
	h.hookState("hooks-agy", hookBinary, Absent, "")
}

// `raptorpack hook` says nothing about an event that it doesn't know, so these
// are the ones in internal/hook.
func TestHooksRunKnownEvents(t *testing.T) {
	h := newItemHome(t)
	folder := filepath.Join(t.TempDir(), `it's "my" $HOME \ & tools`)
	binary := filepath.Join(folder, "raptorpack")
	editPut(t, binary, "#!/bin/sh\necho \"$# $*\"\n", 0o700)

	shells := []string{"/bin/sh"}
	for _, shell := range []string{"/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(shell); err == nil {
			shells = append(shells, shell)
		}
	}
	for id, want := range map[string]map[string]string{
		"hooks-claude": {
			"SessionStart":      "3 hook claude wait",
			"Stop":              "3 hook claude wait",
			"PostToolUse":       "3 hook claude post-tool",
			"PermissionRequest": "3 hook claude question",
		},
		"hooks-codex": {
			"SessionStart": "3 hook codex session-start",
			"PreToolUse":   "3 hook codex pre-tool",
			"PostToolUse":  "3 hook codex post-tool",
			"Stop":         "3 hook codex stop",
		},
		"hooks-agy": {
			"PreInvocation": "3 hook agy pre-invocation",
			"Stop":          "3 hook agy stop",
		},
	} {
		for _, shell := range shells {
			got := map[string]string{}
			for _, e := range h.hookItem(id, binary).changes[0].ours.Entries {
				got[e.Path[1]] = hookRun(t, shell, e)
			}
			if !maps.Equal(got, want) {
				t.Errorf("%s in %s runs %v, want %v", id, shell, got, want)
			}
		}
	}
}

// hookRun runs the entry's command as the agents do.
func hookRun(t *testing.T, shell string, e jsonEntry) string {
	t.Helper()
	text, err := jsonText(e.Value)
	if err != nil {
		t.Fatal(err)
	}
	var value struct {
		Command string
		Hooks   []struct{ Command string }
	}
	if err := json.Unmarshal(text, &value); err != nil {
		t.Fatal(err)
	}
	if len(value.Hooks) == 1 {
		value.Command = value.Hooks[0].Command
	}
	cmd := exec.Command(shell, "-c", value.Command)
	cmd.Env = []string{"HOME=" + os.Getenv("HOME")} // without $ZDOTDIR and $BASH_ENV
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("%s: %v, %s", value.Command, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCodexHooksNote(t *testing.T) {
	h := newItemHome(t)
	note := h.hookItem("hooks-codex", hookBinary).Note
	if !strings.Contains(note, "`/hooks`") || !strings.Contains(note, "after each change") {
		t.Errorf("note: %q", note)
	}
}

// Claude Code reads changed hooks while it runs, as the README says.
func TestHooksNameTheAgentsToRestart(t *testing.T) {
	h := newItemHome(t)
	for id, want := range map[string]string{
		"hooks-claude": "", "hooks-agy": "Restart each Antigravity that runs.",
		"hooks-pi": "Type `/reload` in each Pi that runs, or restart it.", "hooks-opencode": "Restart each OpenCode that runs.",
	} {
		if note := h.hookItem(id, hookBinary).Note; note != want {
			t.Errorf("%s: note %q, want %q", id, note, want)
		}
	}
}
