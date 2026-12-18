package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var onlyClaudePlugin = []string{"claude-plugin"}

// claudeStub acts as `claude plugin` does on Claude Code's files, and logs each
// call. FAKE_VERSION is the version that it installs, and FAKE_FAIL the
// subcommand that fails.
const claudeStub = `#!/bin/sh
[ "$*" = --version ] && { echo '2.1.347 (Claude Code)'; exit 0; }
printf '%s\n' "$*" >>"$HOME/claude.log"
[ "$1 $2" = "plugin ${FAKE_FAIL:-}" ] && { echo "Plugin not found in marketplace" >&2; exit 1; }
dir=$HOME/.claude/plugins
/bin/mkdir -p "$dir" # PATH has only the stubs
case "$2 $3" in
"marketplace add") echo '{"rex-extensions": {"source": {"source": "github", "repo": "x/y"}}}' >"$dir/known_marketplaces.json" ;;
"install rex-flow@rex-extensions" | "update rex-flow@rex-extensions")
	printf '{"version": 2, "plugins": {"rex-flow@rex-extensions": [{"scope": "user", "version": "%s"}]}}\n' "${FAKE_VERSION:-1.0.0}" >"$dir/installed_plugins.json" ;;
"uninstall rex-flow@rex-extensions") echo '{"version": 2, "plugins": {}}' >"$dir/installed_plugins.json" ;;
esac
`

func newClaudePluginHome(t *testing.T) itemHome {
	t.Helper()
	h := newItemHome(t)
	editPut(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub, 0o700)
	return h
}

// claudeInstalled writes Claude Code's files as if rex-flow of that version
// came from the marketplace, and a plugin of the user's from another.
func claudeInstalled(t *testing.T, folder, version string) {
	t.Helper()
	editPut(t, filepath.Join(folder, "plugins/known_marketplaces.json"), `{"rex-extensions": {}, "theirs": {}}`, 0o600)
	editPut(t, filepath.Join(folder, "plugins/installed_plugins.json"), `{"version": 2, "plugins": {
  "rex-flow@rex-extensions": [{"scope": "user", "version": "`+version+`"}, {"scope": "project", "version": "0.0.1"}],
  "theirs@theirs": [{"scope": "user", "version": "3.0.0"}]
}}`, 0o600)
}

func (h itemHome) claudeLog() string {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.Home, "claude.log"))
	if err != nil && !os.IsNotExist(err) {
		h.t.Fatal(err)
	}
	return string(data)
}

func (h itemHome) wantClaudeLog(want ...string) {
	h.t.Helper()
	got := h.claudeLog()
	if wanted := strings.Join(want, "\n"); strings.TrimSpace(got) != wanted {
		h.t.Errorf("claude ran:\n%s\nwant:\n%s", got, wanted)
	}
	_ = os.Remove(filepath.Join(h.Home, "claude.log"))
}

func TestClaudePluginMissing(t *testing.T) {
	h := newClaudePluginHome(t)
	h.hookState("claude-plugin", hookBinary, Absent, "")
	out, err := h.setup("", SetupOptions{DryRun: true})
	if runWant(t, out, err, "== Claude Code hooks"); strings.Contains(out, "Claude Code plugin") {
		t.Errorf("it is off until the user chooses it:\n%s", out)
	}

	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\nRun claude plugin marketplace add evgeny-golubev/rex-extensions\n"+
		"Run claude plugin install rex-flow@rex-extensions\n", "Installed: Claude Code plugin.", "/reload-plugins")
	h.wantClaudeLog("plugin marketplace add evgeny-golubev/rex-extensions", "plugin install rex-flow@rex-extensions")
	h.hookState("claude-plugin", hookBinary, Current, "")

	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Run claude plugin uninstall rex-flow@rex-extensions\n", "Removed: Claude Code plugin.", "Deleted raptorpack's settings and state.")
	h.wantClaudeLog("plugin uninstall rex-flow@rex-extensions")
	h.hookState("claude-plugin", hookBinary, Absent, "")
	// The marketplace stays, as other plugins come from it.
	editWant(t, filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json"),
		`{"rex-extensions": {"source": {"source": "github", "repo": "x/y"}}}`+"\n", 0o644)
}

func TestClaudePluginWithoutClaude(t *testing.T) {
	h := newItemHome(t)
	h.hookState("claude-plugin", hookBinary, Unavailable, "claude isn't installed")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "Claude Code plugin can't be installed: claude isn't installed")
}

// One that the user installed stays when raptorpack is uninstalled.
func TestClaudePluginInstalled(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "1.0.0")
	before := h.snapshot()
	h.hookState("claude-plugin", hookBinary, Current, "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Nothing to change.")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "No item is installed.")
	h.wantClaudeLog()
	h.wantSnapshot(before)

	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "1.2.0")
	h.hookState("claude-plugin", hookBinary, Current, "")
}

func TestClaudePluginOlderVersion(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "0.2.1")
	h.hookState("claude-plugin", hookBinary, Outdated, "rex-flow 0.2.1 is installed, and this version of raptorpack installs 1.0.0")
	doctorRex(t)
	h.problems(h.doctor(), [2]string{"Claude Code plugin: outdated, rex-flow 0.2.1 is installed", "Run `raptorpack setup --only claude-plugin`."})
	// 1.x's stays when raptorpack is uninstalled.
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "No item is installed.")
	h.wantClaudeLog()

	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\nRun claude plugin marketplace update rex-extensions\n"+
		"Run claude plugin update rex-flow@rex-extensions\n", "Installed: Claude Code plugin.")
	h.wantClaudeLog("plugin marketplace update rex-extensions", "plugin update rex-flow@rex-extensions")
	h.hookState("claude-plugin", hookBinary, Current, "")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
	h.wantClaudeLog("plugin uninstall rex-flow@rex-extensions")
}

// The marketplace may be a copy from before this version.
func TestClaudePluginOldMarketplace(t *testing.T) {
	h := newClaudePluginHome(t)
	editPut(t, filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json"), `{"rex-extensions": {}}`, 0o600)
	t.Setenv("FAKE_VERSION", "0.2.1")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "Claude Code plugin: rex-flow 0.2.1 is installed, since the marketplace rex-extensions doesn't have 1.0.0 yet")
	if want := "Run claude plugin marketplace update rex-extensions\nRun claude plugin install rex-flow@rex-extensions\n"; !strings.Contains(out, want) {
		t.Errorf("%q is missing in:\n%s", want, out)
	}
	h.wantClaudeLog("plugin marketplace update rex-extensions", "plugin install rex-flow@rex-extensions")
	h.hookState("claude-plugin", hookBinary, Outdated, "rex-flow 0.2.1 is installed")
	// It isn't listed, so it stays.
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "No item is installed.")
	h.wantClaudeLog()
}

// Without claude, uninstall can only forget the plugin.
func TestClaudePluginUninstallWithoutClaude(t *testing.T) {
	h := newClaudePluginHome(t)
	h.hookApply("claude-plugin", hookBinary)
	if err := os.Remove(filepath.Join(os.Getenv("PATH"), "claude")); err != nil {
		t.Fatal(err)
	}
	out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Since claude isn't installed, rex-flow stays in Claude Code as it is.", "Deleted raptorpack's settings and state.")
	h.hookState("claude-plugin", hookBinary, Unavailable, "claude isn't installed")
}

func TestClaudePluginFailedCommand(t *testing.T) {
	h := newClaudePluginHome(t)
	t.Setenv("FAKE_FAIL", "install")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "Claude Code plugin: claude plugin install rex-flow@rex-extensions: exit status 1: Plugin not found in marketplace")
	if !strings.Contains(out, "Not done: Claude Code plugin.") {
		t.Errorf("it printed:\n%s", out)
	}
	h.wantClaudeLog("plugin marketplace add evgeny-golubev/rex-extensions", "plugin install rex-flow@rex-extensions")
	h.hookState("claude-plugin", hookBinary, Absent, "")
	if _, err := os.Stat(h.Installed()); !os.IsNotExist(err) {
		t.Errorf("installed.json lists it: %v", err)
	}

	// An update that fails leaves the version that is there.
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "0.2.1")
	t.Setenv("FAKE_FAIL", "update")
	_, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin update rex-flow@rex-extensions: exit status 1")
	h.hookState("claude-plugin", hookBinary, Outdated, "rex-flow 0.2.1 is installed")

	// So does an uninstall that fails, and raptorpack keeps the list.
	t.Setenv("FAKE_FAIL", "")
	h.hookApply("claude-plugin", hookBinary)
	t.Setenv("FAKE_FAIL", "uninstall")
	_, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, "Claude Code plugin: claude plugin uninstall rex-flow@rex-extensions: exit status 1")
	h.hookState("claude-plugin", hookBinary, Current, "")
	t.Setenv("FAKE_FAIL", "")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
}

func TestClaudePluginFiles(t *testing.T) {
	h := newClaudePluginHome(t)
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	claudeInstalled(t, moved, "1.0.0")
	h.hookState("claude-plugin", hookBinary, Current, "")

	t.Setenv("CLAUDE_CONFIG_DIR", "some/folder")
	h.hookState("claude-plugin", hookBinary, Unavailable, `$CLAUDE_CONFIG_DIR must be a full path, not "some/folder"`)

	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	path := filepath.Join(moved, "plugins/installed_plugins.json")
	editPut(t, path, "{", 0o600)
	h.hookState("claude-plugin", hookBinary, Unavailable, path)
}

func TestClaudePluginVersion(t *testing.T) {
	data, err := os.ReadFile("../../plugins/rex-flow/.claude-plugin/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct{ Version string }
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != claudePluginVersion {
		t.Errorf("plugin.json has version %s, and setup installs %s", manifest.Version, claudePluginVersion)
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.2.1", "1.0.0", true},
		{"1.0.0", "1.0.0", false},
		{"1.10.0", "1.9.0", false},
		{"1.0", "1.0.0", true},
		{"unknown", "1.0.0", true},
	} {
		if got := versionLess(c.a, c.b); got != c.want {
			t.Errorf("versionLess(%q, %q) = %t", c.a, c.b, got)
		}
	}
}
