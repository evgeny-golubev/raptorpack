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
// call. FAKE_VERSION is the version that it installs, FAKE_FAIL the subcommand
// that fails, and with FAKE_PRUNE an uninstall drops the plugin's options too.
const claudeStub = `#!/bin/sh
[ "$*" = --version ] && { echo '2.1.347 (Claude Code)'; exit 0; }
printf '%s\n' "$*" >>"$HOME/claude.log"
[ "$1 $2" = "plugin ${FAKE_FAIL:-}" ] && { echo "Plugin not found in marketplace" >&2; exit 1; }
dir=$HOME/.claude/plugins
/bin/mkdir -p "$dir" # PATH has only the stubs
drop() { [ -f "$2" ] && /usr/bin/sed "/\"$1\"/d" "$2" >"$2.new" && /bin/mv "$2.new" "$2"; }
case "$2 $3" in
"marketplace add")
	entry='"raptorpack": {"source": {"source": "github", "repo": "x/y"}}'
	if [ -s "$dir/known_marketplaces.json" ]; then
		/usr/bin/sed "s|^{|{$entry, |" "$dir/known_marketplaces.json" >"$dir/new" && /bin/mv "$dir/new" "$dir/known_marketplaces.json"
	else
		echo "{$entry}" >"$dir/known_marketplaces.json"
	fi ;;
"install raptorpack@raptorpack" | "update raptorpack@raptorpack")
	printf '{"version": 2, "plugins": {\n"raptorpack@raptorpack": [{"scope": "user", "version": "%s"}]\n}}\n' "${FAKE_VERSION:-1.0.1}" >"$dir/installed_plugins.json" ;;
"uninstall "*)
	drop "$3" "$dir/installed_plugins.json"
	[ -z "${FAKE_PRUNE:-}" ] || drop "$3" "$HOME/.claude/settings.json" ;;
esac
`

func newClaudePluginHome(t *testing.T) itemHome {
	t.Helper()
	h := newItemHome(t)
	editPut(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub, 0o700)
	return h
}

// claudeInstalled writes Claude Code's files as if the raptorpack plugin of that
// version came from the marketplace, and a plugin of the user's from another.
func claudeInstalled(t *testing.T, folder, version string) {
	t.Helper()
	claudeInstalledAs(t, folder, claudePluginID, version)
}

func claudeInstalledAs(t *testing.T, folder, id, version string) {
	t.Helper()
	_, marketplace, _ := strings.Cut(id, "@")
	editPut(t, filepath.Join(folder, "plugins/known_marketplaces.json"), `{"`+marketplace+`": {}, "theirs": {}}`, 0o600)
	editPut(t, filepath.Join(folder, "plugins/installed_plugins.json"), `{"version": 2, "plugins": {
  "`+id+`": [{"scope": "user", "version": "`+version+`"}, {"scope": "project", "version": "0.0.1"}],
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
	runWant(t, out, err, "== Claude Code plugin\nRun claude plugin marketplace add evgeny-golubev/raptorpack\n"+
		"Run claude plugin install raptorpack@raptorpack\n", "Installed: Claude Code plugin.", "/reload-plugins")
	h.wantClaudeLog("plugin marketplace add evgeny-golubev/raptorpack", "plugin install raptorpack@raptorpack")
	h.hookState("claude-plugin", hookBinary, Current, "")

	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Run claude plugin uninstall raptorpack@raptorpack\n", "Removed: Claude Code plugin.", "Deleted raptorpack's settings and state.")
	h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
	h.hookState("claude-plugin", hookBinary, Absent, "")
	// The marketplace stays, as other plugins come from it.
	editWant(t, filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json"),
		`{"raptorpack": {"source": {"source": "github", "repo": "x/y"}}}`+"\n", 0o644)
}

// rex-flow's settings, as Claude Code keeps them.
const claudeOldSettings = `{
  "model": "opus",
  "pluginConfigs": {
    "rex-flow@rex-extensions": {"options": {"reviewer": "codex"}}
  }
}
`

const claudeNewSettings = `{
  "model": "opus",
  "pluginConfigs": {
    "raptorpack@raptorpack": {
      "options": {
        "reviewer": "codex"
      }
    }
  }
}
`

// rex-flow is the plugin's old name: setup replaces it and moves its options.
func TestClaudePluginRenamed(t *testing.T) {
	for name, prune := range map[string]string{"options kept by uninstall": "", "options dropped by uninstall": "1"} {
		t.Run(name, func(t *testing.T) {
			h := newClaudePluginHome(t)
			t.Setenv("FAKE_PRUNE", prune)
			folder := filepath.Join(h.Home, ".claude")
			claudeInstalledAs(t, folder, claudeOldPluginID, "1.0.1")
			editPut(t, h.json, claudeOldSettings, 0o600)
			h.hookState("claude-plugin", hookBinary, Outdated, "rex-flow is now raptorpack")
			doctorRex(t)
			h.problems(h.doctor(), [2]string{"Claude Code plugin: outdated, rex-flow is now raptorpack", "Run `raptorpack setup --only claude-plugin`."})
			// The user installed it, so it stays when raptorpack is uninstalled.
			out, err := h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "No item is installed.")
			h.wantClaudeLog()

			out, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
			runWant(t, out, err, "== Claude Code plugin\nRun claude plugin uninstall rex-flow@rex-extensions\n"+
				"Run claude plugin marketplace add evgeny-golubev/raptorpack\nRun claude plugin install raptorpack@raptorpack\n"+
				"Change "+h.json+"\n- pluginConfigs.rex-flow@rex-extensions\n+ pluginConfigs.raptorpack@raptorpack\n"+
				"The file as it is now is kept as "+h.json+backupSuffix+"\n",
				"Installed: Claude Code plugin.", "`claude plugin marketplace remove rex-extensions`")
			h.wantClaudeLog("plugin uninstall rex-flow@rex-extensions", "plugin marketplace add evgeny-golubev/raptorpack", "plugin install raptorpack@raptorpack")
			if prune != "" {
				// The backup is of the file as claude left it.
				hookWantJSON(t, h.json, claudeNewSettings)
			} else {
				editWant(t, h.json, claudeNewSettings, 0o600)
				editWant(t, h.json+backupSuffix, claudeOldSettings, 0o600)
			}
			h.hookState("claude-plugin", hookBinary, Current, "")
			// The old marketplace stays, as other plugins may come from it.
			if data, err := os.ReadFile(filepath.Join(folder, "plugins/known_marketplaces.json")); err != nil || !strings.Contains(string(data), `"rex-extensions"`) {
				t.Errorf("known_marketplaces.json: %s, %v", data, err)
			}

			// Setup leaves the options to claude.
			out, err = h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "Run claude plugin uninstall raptorpack@raptorpack\n", "Removed: Claude Code plugin.")
			h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
			if prune == "" {
				editWant(t, h.json, claudeNewSettings, 0o600)
			}
		})
	}
}

// Options of the raptorpack plugin win over rex-flow's, and a linked settings
// file is the user's to change.
func TestClaudePluginRenamedKeepsSettings(t *testing.T) {
	for name, settings := range map[string]string{
		"options of both": strings.Replace(claudeOldSettings, "}}\n", "}},\n    \"raptorpack@raptorpack\": {}\n", 1),
		"linked file":     claudeOldSettings,
	} {
		t.Run(name, func(t *testing.T) {
			h := newClaudePluginHome(t)
			claudeInstalledAs(t, filepath.Join(h.Home, ".claude"), claudeOldPluginID, "1.0.1")
			path := h.json
			if name == "linked file" {
				path = filepath.Join(h.Home, "dotfiles", "settings.json")
				h.link(path, h.json)
			}
			editPut(t, path, settings, 0o600)
			out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
			runWant(t, out, err, "Run claude plugin install raptorpack@raptorpack\n", "Installed: Claude Code plugin.")
			if name == "linked file" {
				runWant(t, out, err, "Leave "+h.json+" as it is, since it is a link to "+path+
					". Move pluginConfigs.rex-flow@rex-extensions to pluginConfigs.raptorpack@raptorpack there yourself.")
			} else if strings.Contains(out, "Change ") {
				t.Errorf("it changes the settings:\n%s", out)
			}
			editWant(t, path, settings, 0o600)
			if _, err := os.Lstat(h.json + backupSuffix); !os.IsNotExist(err) {
				t.Errorf("a backup was made: %v", err)
			}
		})
	}
}

// A run that fails after rex-flow's uninstall moves the options the next time.
func TestClaudePluginRenamedAfterAFailure(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeInstalledAs(t, filepath.Join(h.Home, ".claude"), claudeOldPluginID, "1.0.1")
	editPut(t, h.json, claudeOldSettings, 0o600)
	t.Setenv("FAKE_FAIL", "install")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin install raptorpack@raptorpack: exit status 1")
	h.wantClaudeLog("plugin uninstall rex-flow@rex-extensions", "plugin marketplace add evgeny-golubev/raptorpack", "plugin install raptorpack@raptorpack")
	editWant(t, h.json, claudeOldSettings, 0o600)
	h.hookState("claude-plugin", hookBinary, Absent, "")

	t.Setenv("FAKE_FAIL", "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Run claude plugin install raptorpack@raptorpack\nChange "+h.json+"\n", "Installed: Claude Code plugin.")
	editWant(t, h.json, claudeNewSettings, 0o600)
}

// Behind a linked folder nothing is changed, so the options are the user's to move.
func TestClaudePluginRenamedLinkedFolder(t *testing.T) {
	h := newClaudePluginHome(t)
	target := filepath.Join(h.Home, "dotfiles", "claude")
	editPut(t, filepath.Join(target, "settings.json"), claudeOldSettings, 0o600)
	h.link(target, filepath.Join(h.Home, ".claude"))
	claudeInstalledAs(t, filepath.Join(h.Home, ".claude"), claudeOldPluginID, "1.0.1")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Run claude plugin install raptorpack@raptorpack\nLeave Claude's settings as they are, since ",
		"nothing is changed behind a linked folder. Move pluginConfigs.rex-flow@rex-extensions to pluginConfigs.raptorpack@raptorpack there yourself.",
		"Installed: Claude Code plugin.")
	editWant(t, filepath.Join(target, "settings.json"), claudeOldSettings, 0o600)
}

// Setup of 2.0.0-beta.3 installed and listed rex-flow.
func TestClaudePluginRenamedListed(t *testing.T) {
	h := newClaudePluginHome(t)
	folder := filepath.Join(h.Home, ".claude")
	h.hookApply("claude-plugin", hookBinary)
	h.wantClaudeLog("plugin marketplace add evgeny-golubev/raptorpack", "plugin install raptorpack@raptorpack")
	claudeInstalledAs(t, folder, claudeOldPluginID, "1.0.1")
	h.hookState("claude-plugin", hookBinary, Outdated, "rex-flow is now raptorpack")
	out, err := h.setup("", SetupOptions{DryRun: true})
	runWant(t, out, err, "== Claude Code plugin\nRun claude plugin uninstall rex-flow@rex-extensions\nRun claude plugin marketplace add evgeny-golubev/raptorpack\n")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Run claude plugin uninstall rex-flow@rex-extensions\n", "Removed: Claude Code plugin.")
	h.wantClaudeLog("plugin uninstall rex-flow@rex-extensions")
	h.hookState("claude-plugin", hookBinary, Absent, "")
}

// The hooks and the status line go into the same settings in the same run.
func TestClaudePluginRenamedWithHooks(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeInstalledAs(t, filepath.Join(h.Home, ".claude"), claudeOldPluginID, "1.0.1")
	editPut(t, h.json, claudeOldSettings, 0o600)
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"hooks-claude", "statusline-claude", "claude-plugin"}})
	runWant(t, out, err, "Installed: Claude Code hooks, Claude status line, Claude Code plugin.")
	data, err := os.ReadFile(h.json)
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Hooks         map[string]any
		StatusLine    any
		PluginConfigs map[string]any
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Hooks) != 3 || settings.StatusLine == nil || len(settings.PluginConfigs) != 1 || settings.PluginConfigs[claudePluginID] == nil {
		t.Errorf("settings.json:\n%s", data)
	}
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
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "1.0.1")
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
	h.hookState("claude-plugin", hookBinary, Outdated, "the raptorpack plugin 0.2.1 is installed, and this version of raptorpack installs 1.0.1")
	doctorRex(t)
	h.problems(h.doctor(), [2]string{"Claude Code plugin: outdated, the raptorpack plugin 0.2.1 is installed", "Run `raptorpack setup --only claude-plugin`."})
	// 1.x's stays when raptorpack is uninstalled.
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "No item is installed.")
	h.wantClaudeLog()

	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\nRun claude plugin marketplace update raptorpack\n"+
		"Run claude plugin update raptorpack@raptorpack\n", "Installed: Claude Code plugin.")
	h.wantClaudeLog("plugin marketplace update raptorpack", "plugin update raptorpack@raptorpack")
	h.hookState("claude-plugin", hookBinary, Current, "")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
	h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
}

// The marketplace may be a copy from before this version.
func TestClaudePluginOldMarketplace(t *testing.T) {
	h := newClaudePluginHome(t)
	editPut(t, filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json"), `{"raptorpack": {}}`, 0o600)
	t.Setenv("FAKE_VERSION", "0.2.1")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "Claude Code plugin: the raptorpack plugin 0.2.1 is installed, since the marketplace raptorpack doesn't have 1.0.1 yet")
	if want := "Run claude plugin marketplace update raptorpack\nRun claude plugin install raptorpack@raptorpack\n"; !strings.Contains(out, want) {
		t.Errorf("%q is missing in:\n%s", want, out)
	}
	h.wantClaudeLog("plugin marketplace update raptorpack", "plugin install raptorpack@raptorpack")
	h.hookState("claude-plugin", hookBinary, Outdated, "the raptorpack plugin 0.2.1 is installed")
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
	runWant(t, out, err, "Since claude isn't installed, the raptorpack plugin stays in Claude Code as it is.", "Deleted raptorpack's settings and state.")
	h.hookState("claude-plugin", hookBinary, Unavailable, "claude isn't installed")
}

func TestClaudePluginFailedCommand(t *testing.T) {
	h := newClaudePluginHome(t)
	t.Setenv("FAKE_FAIL", "install")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "Claude Code plugin: claude plugin install raptorpack@raptorpack: exit status 1: Plugin not found in marketplace")
	if !strings.Contains(out, "Not done: Claude Code plugin.") {
		t.Errorf("it printed:\n%s", out)
	}
	h.wantClaudeLog("plugin marketplace add evgeny-golubev/raptorpack", "plugin install raptorpack@raptorpack")
	h.hookState("claude-plugin", hookBinary, Absent, "")
	if _, err := os.Stat(h.Installed()); !os.IsNotExist(err) {
		t.Errorf("installed.json lists it: %v", err)
	}

	// An update that fails leaves the version that is there.
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "0.2.1")
	t.Setenv("FAKE_FAIL", "update")
	_, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin update raptorpack@raptorpack: exit status 1")
	h.hookState("claude-plugin", hookBinary, Outdated, "the raptorpack plugin 0.2.1 is installed")

	// So does an uninstall that fails, and raptorpack keeps the list.
	t.Setenv("FAKE_FAIL", "")
	h.hookApply("claude-plugin", hookBinary)
	t.Setenv("FAKE_FAIL", "uninstall")
	_, err = h.uninstall("", UninstallOptions{Yes: true})
	runWantErr(t, err, "Claude Code plugin: claude plugin uninstall raptorpack@raptorpack: exit status 1")
	h.hookState("claude-plugin", hookBinary, Current, "")
	t.Setenv("FAKE_FAIL", "")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
}

func TestClaudePluginFiles(t *testing.T) {
	h := newClaudePluginHome(t)
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	claudeInstalled(t, moved, "1.0.1")
	h.hookState("claude-plugin", hookBinary, Current, "")

	t.Setenv("CLAUDE_CONFIG_DIR", "some/folder")
	h.hookState("claude-plugin", hookBinary, Unavailable, `$CLAUDE_CONFIG_DIR must be a full path, not "some/folder"`)

	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	path := filepath.Join(moved, "plugins/installed_plugins.json")
	editPut(t, path, "{", 0o600)
	h.hookState("claude-plugin", hookBinary, Unavailable, path)
}

func TestClaudePluginVersion(t *testing.T) {
	data, err := os.ReadFile("../../plugins/raptorpack/.claude-plugin/plugin.json")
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
