package setup

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var onlyClaudePlugin = []string{"claude-plugin"}

// claudeStub acts as `claude plugin` does on Claude Code's files, and logs each
// call. FAKE_VERSION is the version of raptorpack that it installs, FAKE_FAIL
// the subcommand that fails, such as install or "marketplace add", and
// FAKE_NAME the name of a marketplace that it adds from GitHub. One from a
// folder is named as its marketplace.json says. As the real one, `marketplace add` of a
// source that is known adds nothing, and `marketplace remove` uninstalls its
// plugins and drops their options. It edits the files by line, as the tests
// write them.
const claudeStub = `#!/bin/sh
[ "$*" = --version ] && { echo '2.1.347 (Claude Code)'; exit 0; }
printf '%s\n' "$*" >>"$HOME/claude.log"
{ [ "$1 $2" = "plugin ${FAKE_FAIL:-}" ] || [ "$2 $3" = "${FAKE_FAIL:-}" ]; } && { echo "Plugin not found in marketplace" >&2; exit 1; }
dir=$HOME/.claude/plugins
known=$dir/known_marketplaces.json installed=$dir/installed_plugins.json
/bin/mkdir -p "$dir" # PATH has only the stubs
drop() { [ ! -f "$2" ] || { /usr/bin/awk -v t="$1" 'index($0, t) == 0' "$2" >"$2.new" && /bin/mv "$2.new" "$2"; }; }
put() { /usr/bin/awk -v l="$1" '{ print } NR == 1 { print l }' "$2" >"$2.new" && /bin/mv "$2.new" "$2"; }
case "$2 $3" in
"marketplace add")
	kind=github key=repo
	case $4 in /*) kind=directory key=path ;; esac
	/usr/bin/grep -qF "\"$key\": \"$4\"" "$known" 2>/dev/null && { echo "Marketplace already on disk"; exit 0; }
	name=${FAKE_NAME:-raptorpack}
	[ $kind = github ] || name=$(/usr/bin/sed -n 's/.*"name": *"\([^"]*\)".*/\1/p' "$4/.claude-plugin/marketplace.json" | /usr/bin/head -n 1)
	[ -s "$known" ] || printf '{\n"stub": {}\n}\n' >"$known"
	put "\"$name\": {\"source\": {\"source\": \"$kind\", \"$key\": \"$4\"}}," "$known" ;;
"marketplace remove")
	drop "\"$4\"" "$known"
	drop "@$4\"" "$installed"
	drop "@$4\"" "$HOME/.claude/settings.json" ;;
"install "* | "update "*)
	version=1.0.0
	[ "$3" = raptorpack@raptorpack ] && version=${FAKE_VERSION:-1.0.1}
	[ -s "$installed" ] || printf '{"version": 2, "plugins": {\n"stub@stub": []\n}}\n' >"$installed"
	drop "\"$3\"" "$installed"
	put "\"$3\": [{\"scope\": \"user\", \"version\": \"$version\"}]," "$installed" ;;
"uninstall "*) drop "\"$3\"" "$installed" ;;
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
	claudeFilesPut(t, folder, `"raptorpack": {}`,
		`"raptorpack@raptorpack": [{"scope": "user", "version": "`+version+`"}, {"scope": "project", "version": "0.0.1"}]`)
}

// claudeOurs is the source of the old marketplace that 1.x told users to add.
const claudeOurs = `{"source": "github", "repo": "evgeny-golubev/raptorpack"}`

// claudeOldInstalled writes them as 2.0.0-beta.3 left them: the old marketplace,
// with that source, and these plugins.
func claudeOldInstalled(t *testing.T, folder, source string, ids ...string) {
	t.Helper()
	marketplace := `"rex-extensions": {"source": ` + source + `, "installLocation": "/x"}`
	var plugins []string
	for _, id := range ids {
		plugins = append(plugins, `"`+id+`": [{"scope": "user", "version": "1.0.1"}]`)
	}
	claudeFilesPut(t, folder, marketplace, plugins...)
}

func claudeFilesPut(t *testing.T, folder, marketplace string, plugins ...string) {
	t.Helper()
	editPut(t, filepath.Join(folder, "plugins/known_marketplaces.json"), "{\n  "+marketplace+",\n  \"theirs\": {}\n}\n", 0o600)
	var lines string
	for _, p := range plugins {
		lines += "  " + p + ",\n"
	}
	editPut(t, filepath.Join(folder, "plugins/installed_plugins.json"), "{\"version\": 2, \"plugins\": {\n"+lines+
		"  \"theirs@theirs\": [{\"scope\": \"user\", \"version\": \"3.0.0\"}]\n}}\n", 0o600)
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
		"{\n\"raptorpack\": {\"source\": {\"source\": \"github\", \"repo\": \"evgeny-golubev/raptorpack\"}},\n\"stub\": {}\n}\n", 0o644)
}

// The old plugins' settings, as Claude Code keeps them.
const claudeOldSettings = `{
  "model": "opus",
  "pluginConfigs": {
    "rex-flow@rex-extensions": {"options": {"reviewer": "codex"}},
    "rex-skill-eval@rex-extensions": {"options": {"threshold": 3}}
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
    },
    "raptorpack-skill-eval@raptorpack": {
      "options": {
        "threshold": 3
      }
    }
  }
}
`

const (
	claudeOldSkillEval = "rex-skill-eval@rex-extensions"
	claudeRenamedRun   = "The marketplace rex-extensions is now raptorpack. Removing it uninstalls its plugins, and they come back " +
		"under their new names: rex-flow as raptorpack, rex-skill-eval as raptorpack-skill-eval.\n" +
		"Run claude plugin marketplace remove rex-extensions\nRun claude plugin marketplace add evgeny-golubev/raptorpack\n" +
		"Run claude plugin install raptorpack@raptorpack\nRun claude plugin install raptorpack-skill-eval@raptorpack\n"
)

// The old marketplace holds this repository under the raptorpack plugins' old
// names. Setup adds it again under the new name, and carries over the plugins
// and their options.
func TestClaudePluginRenamed(t *testing.T) {
	h := newClaudePluginHome(t)
	folder := filepath.Join(h.Home, ".claude")
	claudeOldInstalled(t, folder, claudeOurs, claudeOldPluginID, claudeOldSkillEval)
	editPut(t, h.json, claudeOldSettings, 0o600)
	h.hookState("claude-plugin", hookBinary, Outdated, "rex-flow is now raptorpack")
	doctorRex(t)
	h.problems(h.doctor(), [2]string{"Claude Code plugin: outdated, rex-flow is now raptorpack", "Run `raptorpack setup --only claude-plugin`."})
	// The user installed it, so it stays when raptorpack is uninstalled.
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "No item is installed.")
	h.wantClaudeLog()

	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\n"+claudeRenamedRun+"Change "+h.json+"\n"+
		"- pluginConfigs.rex-flow@rex-extensions\n+ pluginConfigs.raptorpack@raptorpack\n"+
		"- pluginConfigs.rex-skill-eval@rex-extensions\n+ pluginConfigs.raptorpack-skill-eval@raptorpack\n"+
		"The file as it is now, before claude runs, is kept as "+h.json+backupSuffix+"\n",
		"Installed: Claude Code plugin.")
	h.wantClaudeLog("plugin marketplace remove rex-extensions", "plugin marketplace add evgeny-golubev/raptorpack",
		"plugin install raptorpack@raptorpack", "plugin install raptorpack-skill-eval@raptorpack")
	editWant(t, h.json, claudeNewSettings, 0o644) // as claude wrote it last
	editWant(t, h.json+backupSuffix, claudeOldSettings, 0o600)
	h.hookState("claude-plugin", hookBinary, Current, "")
	installed, err := os.ReadFile(filepath.Join(folder, "plugins/installed_plugins.json"))
	if err != nil || !strings.Contains(string(installed), `"raptorpack-skill-eval@raptorpack"`) || strings.Contains(string(installed), "rex-") {
		t.Errorf("installed_plugins.json: %s, %v", installed, err)
	}
	if _, err := os.Stat(filepath.Join(h.State, "claude-plugin-options.json")); !os.IsNotExist(err) {
		t.Errorf("the saved options are still there: %v", err)
	}

	// Only the raptorpack plugin is listed, and the options stay with claude.
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Run claude plugin uninstall raptorpack@raptorpack\n", "Removed: Claude Code plugin.")
	h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
	editWant(t, h.json, claudeNewSettings, 0o644)
}

// Setup adds the old marketplace again only from a source that it knows has
// the raptorpack marketplace: this repository under its plain or old name
// becomes the plain name.
func TestClaudePluginRenamedSource(t *testing.T) {
	folder := t.TempDir()
	editPut(t, filepath.Join(folder, ".claude-plugin/marketplace.json"), `{"name": "raptorpack", "plugins": []}`, 0o644)
	for source, want := range map[string]string{
		`{"source": "github", "repo": "evgeny-golubev/rex-extensions"}`: claudeMarketplaceSource,
		`{"source": "github", "repo": "Evgeny-Golubev/Raptorpack"}`:     claudeMarketplaceSource,
		`{"source": "directory", "path": "` + folder + `"}`:             folder,
	} {
		h := newClaudePluginHome(t)
		claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), source)
		h.hookState("claude-plugin", hookBinary, Outdated, "the marketplace rex-extensions is now raptorpack")
		out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
		runWant(t, out, err, "== Claude Code plugin\nThe marketplace rex-extensions is now raptorpack.\n"+
			"Run claude plugin marketplace remove rex-extensions\nRun claude plugin marketplace add "+want+"\n"+
			"Run claude plugin install raptorpack@raptorpack\n\n", "Installed: Claude Code plugin.")
	}
}

// Any other source may give the old marketplace again, under its old name, and
// so do plugins of it in a project: the item stops, and nothing changes.
func TestClaudePluginRenamedOtherSource(t *testing.T) {
	old := t.TempDir()
	editPut(t, filepath.Join(old, ".claude-plugin/marketplace.json"), `{"name": "rex-extensions", "plugins": []}`, 0o644)
	for source, why := range map[string]string{
		`{"source": "github", "repo": "evgeny-golubev/raptorpack", "ref": "v1"}`:       "it comes from ",
		`{"source": "github", "repo": "someone/fork"}`:                                 `"repo":"someone/fork"`,
		`{"source": "git", "url": "https://github.com/evgeny-golubev/raptorpack.git"}`: "which setup can't tell has the raptorpack marketplace",
		`{"source": "url", "url": "https://example.com/marketplace.json"}`:             "it comes from ",
		`{"source": "directory", "path": "` + old + `"}`:                               "marketplace.json doesn't name the marketplace raptorpack",
		`{"source": "directory", "path": "/nowhere"}`:                                  "marketplace.json doesn't name the marketplace raptorpack",
		`{"source": "npm", "package": "x"}`:                                            `"source":"npm"`,
		`{"source": "git", "url": "https://example.com/x.git", "ref": 1}`:              `its source's "ref" isn't a text`,
	} {
		h := newClaudePluginHome(t)
		claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), source, claudeOldPluginID)
		h.claudeLeft(why)
	}

	h := newClaudePluginHome(t)
	claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"rex-extensions": {"source": `+claudeOurs+`}`,
		`"rex-flow@rex-extensions": [{"scope": "user", "version": "1.0.1"}]`,
		`"rex-skill-eval@rex-extensions": [{"scope": "project", "version": "1.0.1", "projectPath": "/src/app"}]`)
	h.claudeLeft("removing it would also uninstall rex-skill-eval@rex-extensions in /src/app (project scope)")
}

// claudeLeft checks that setup leaves the old marketplace for that reason.
func (h itemHome) claudeLeft(why string) {
	h.t.Helper()
	editPut(h.t, h.json, claudeOldSettings, 0o600)
	before := h.snapshot()
	h.hookState("claude-plugin", hookBinary, Unavailable, why)
	h.hookState("claude-plugin", hookBinary, Unavailable, "Replace it yourself: `claude plugin marketplace remove rex-extensions`")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(h.t, err, "Claude Code plugin can't be installed: setup leaves the marketplace rex-extensions as it is, since ")
	h.wantClaudeLog()
	h.wantSnapshot(before)
}

// When claude adds the marketplace under another name all the same, setup stops
// and keeps the options for the run after the user fixed it.
func TestClaudePluginRenamedWrongName(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), claudeOurs, claudeOldPluginID, claudeOldSkillEval)
	editPut(t, h.json, claudeOldSettings, 0o600)
	t.Setenv("FAKE_NAME", "rex-extensions")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude added the marketplace from evgeny-golubev/raptorpack, but not under the name raptorpack")
	h.wantClaudeLog("plugin marketplace remove rex-extensions", "plugin marketplace add evgeny-golubev/raptorpack")
	saved := filepath.Join(h.State, "claude-plugin-options.json")
	if data, err := os.ReadFile(saved); err != nil || !strings.Contains(string(data), `"threshold":3`) {
		t.Errorf("%s: %s, %v", saved, data, err)
	}
	// It came back under its old name, from this repository, so the next run
	// replaces it again, with the saved options.
	h.hookState("claude-plugin", hookBinary, Outdated, "the marketplace rex-extensions is now raptorpack")

	t.Setenv("FAKE_NAME", "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Installed: Claude Code plugin.")
	h.wantClaudeLog("plugin marketplace remove rex-extensions", "plugin marketplace add evgeny-golubev/raptorpack",
		"plugin install raptorpack@raptorpack", "plugin install raptorpack-skill-eval@raptorpack")
	hookWantJSON(t, h.json, claudeNewSettings)
	if _, err := os.Stat(saved); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v, want it deleted", saved, err)
	}
	h.hookState("claude-plugin", hookBinary, Current, "")
}

// Options of a raptorpack plugin win over the old one's.
func TestClaudePluginRenamedKeepsOptions(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), claudeOurs, claudeOldPluginID, claudeOldSkillEval)
	mine := strings.Replace(claudeOldSettings, "{\"threshold\": 3}}\n", "{\"threshold\": 3}},\n    \"raptorpack@raptorpack\": {}\n", 1)
	editPut(t, h.json, mine, 0o600)
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Change "+h.json+"\n- pluginConfigs.rex-skill-eval@rex-extensions\n+ pluginConfigs.raptorpack-skill-eval@raptorpack\nThe file",
		"Installed: Claude Code plugin.")
	hookWantJSON(t, h.json, `{"model": "opus", "pluginConfigs": {"raptorpack@raptorpack": {}, "raptorpack-skill-eval@raptorpack": {"options": {"threshold": 3}}}}`)
}

// A run that fails after the old marketplace is gone carries over its plugins
// and options the next time.
func TestClaudePluginRenamedAfterAFailure(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), claudeOurs, claudeOldPluginID, claudeOldSkillEval)
	editPut(t, h.json, claudeOldSettings, 0o600)
	t.Setenv("FAKE_FAIL", "install")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin install raptorpack@raptorpack: exit status 1")
	h.wantClaudeLog("plugin marketplace remove rex-extensions", "plugin marketplace add evgeny-golubev/raptorpack", "plugin install raptorpack@raptorpack")
	hookWantJSON(t, h.json, `{"model": "opus", "pluginConfigs": {}}`)
	h.hookState("claude-plugin", hookBinary, Outdated, "a run that failed left")

	t.Setenv("FAKE_FAIL", "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\nRun claude plugin marketplace update raptorpack\n"+
		"Run claude plugin install raptorpack@raptorpack\nRun claude plugin install raptorpack-skill-eval@raptorpack\n"+
		"Change "+h.json+"\n+ pluginConfigs.raptorpack@raptorpack\n+ pluginConfigs.raptorpack-skill-eval@raptorpack\n\n",
		"Installed: Claude Code plugin.")
	hookWantJSON(t, h.json, claudeNewSettings)
	editWant(t, h.json+backupSuffix, claudeOldSettings, 0o600)
	h.hookState("claude-plugin", hookBinary, Current, "")
}

// A run that fails to add the marketplace again adds it from the same source
// the next time, also with nothing else to carry over.
func TestClaudePluginRenamedFailedAdd(t *testing.T) {
	h := newClaudePluginHome(t)
	folder := t.TempDir()
	editPut(t, filepath.Join(folder, ".claude-plugin/marketplace.json"), `{"name": "raptorpack", "plugins": []}`, 0o644)
	claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), `{"source": "directory", "path": "`+folder+`"}`, claudeOldPluginID)
	t.Setenv("FAKE_FAIL", "marketplace add")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin marketplace add "+folder+": exit status 1")
	h.wantClaudeLog("plugin marketplace remove rex-extensions", "plugin marketplace add "+folder)
	h.hookState("claude-plugin", hookBinary, Outdated, "a run that failed left")

	t.Setenv("FAKE_FAIL", "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\nRun claude plugin marketplace add "+folder+"\nRun claude plugin install raptorpack@raptorpack\n",
		"Installed: Claude Code plugin.")
	h.wantClaudeLog("plugin marketplace add "+folder, "plugin install raptorpack@raptorpack")
	h.hookState("claude-plugin", hookBinary, Current, "")
}

// Settings that setup can't change are the user's to set again.
func TestClaudePluginRenamedSettingsStay(t *testing.T) {
	for name, why := range map[string]string{"linked file": " is a link to ", "linked folder": "nothing is changed behind a linked folder"} {
		t.Run(name, func(t *testing.T) {
			h := newClaudePluginHome(t)
			target := filepath.Join(h.Home, "dotfiles", "claude")
			editPut(t, filepath.Join(target, "settings.json"), claudeOldSettings, 0o600)
			if name == "linked file" {
				h.link(filepath.Join(target, "settings.json"), h.json)
			} else {
				h.link(target, filepath.Join(h.Home, ".claude"))
			}
			claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), claudeOurs, claudeOldPluginID)
			out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
			runWant(t, out, err, "Run claude plugin install raptorpack@raptorpack\nClaude's settings stay as they are, since ", why,
				"Set the plugins' options again in `/config` once they are installed.\n", "Installed: Claude Code plugin.")
			if _, err := os.Lstat(h.json + backupSuffix); !os.IsNotExist(err) {
				t.Errorf("a backup was made: %v", err)
			}
		})
	}
}

// Setup of 2.0.0-beta.3 installed and listed rex-flow.
func TestClaudePluginRenamedListed(t *testing.T) {
	h := newClaudePluginHome(t)
	folder := filepath.Join(h.Home, ".claude")
	h.hookApply("claude-plugin", hookBinary)
	h.wantClaudeLog("plugin marketplace add evgeny-golubev/raptorpack", "plugin install raptorpack@raptorpack")
	claudeOldInstalled(t, folder, `{"source": "github", "repo": "evgeny-golubev/rex-extensions"}`, claudeOldPluginID)
	h.hookState("claude-plugin", hookBinary, Outdated, "rex-flow is now raptorpack")
	out, err := h.setup("", SetupOptions{DryRun: true})
	runWant(t, out, err, "== Claude Code plugin\nThe marketplace rex-extensions is now raptorpack. Removing it uninstalls its plugins, "+
		"and they come back under their new names: rex-flow as raptorpack.\nRun claude plugin marketplace remove rex-extensions\n")

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Run claude plugin uninstall rex-flow@rex-extensions\n", "Removed: Claude Code plugin.")
	h.wantClaudeLog("plugin uninstall rex-flow@rex-extensions")
	h.hookState("claude-plugin", hookBinary, Outdated, "the marketplace rex-extensions is now raptorpack")
}

// The hooks and the status line go into the same settings in the same run.
func TestClaudePluginRenamedWithHooks(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), claudeOurs, claudeOldPluginID, claudeOldSkillEval)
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
	if len(settings.Hooks) != 3 || settings.StatusLine == nil || len(settings.PluginConfigs) != 2 || settings.PluginConfigs[claudePluginID] == nil {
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
