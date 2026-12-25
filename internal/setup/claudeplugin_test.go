package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

var onlyClaudePlugin = []string{"claude-plugin"}

// claudeStub acts as `claude plugin` does on Claude Code's files, and logs each
// call. FAKE_VERSION is the version that it installs instead of the one in the
// marketplace's folder, and FAKE_FAIL the subcommand that fails, such as install
// or "marketplace add". FAKE_NOTHING is one that does nothing and still exits 0. A marketplace has the name in its marketplace.json, or
// from GitHub raptorpack. `marketplace add` of a source that is known adds
// nothing, and of another one with a known name fails; `marketplace remove`
// uninstalls its plugins and drops what the settings have about them. GitHub's has
// every plugin, as 1.1.0. When the
// settings have enabledPlugins, install and disable write there. It edits the files
// by line, as the tests write them.
const claudeStub = `#!/bin/sh
[ "$*" = --version ] && { echo '2.1.347 (Claude Code)'; exit 0; }
printf '%s\n' "$*" >>"$HOME/claude.log"
fail() { echo "$1" >&2; exit 1; }
{ [ "$1 $2" = "plugin ${FAKE_FAIL:-}" ] || [ "$2 $3" = "${FAKE_FAIL:-}" ]; } && fail "Plugin not found in marketplace"
{ [ "$1 $2" = "plugin ${FAKE_NOTHING:-}" ] || [ "$2 $3" = "${FAKE_NOTHING:-}" ]; } && exit 0
home=${CLAUDE_CONFIG_DIR:-$HOME/.claude}
dir=$home/plugins
known=$dir/known_marketplaces.json installed=$dir/installed_plugins.json
/bin/mkdir -p "$dir" # PATH has only the stubs
settings=$home/settings.json
# Also the lines up to the closing brace, and a comma that is the last one now.
drop() { [ ! -f "$2" ] || { /usr/bin/awk -v t="$1" '
	open > 0 || index($0, t) { open += gsub(/[{]/, "{") - gsub(/[}]/, "}"); next }
	{ if (held && $0 ~ /^ *[]}]/) sub(/,$/, "", last); if (held) print last; last = $0; held = 1 }
	END { if (held) print last }' "$2" >"$2.new" && /bin/mv "$2.new" "$2"; }; }
enable() {
	/usr/bin/grep -q '"enabledPlugins": {' "$settings" 2>/dev/null || return 0
	drop "\"$1\": true" "$settings"
	drop "\"$1\": false" "$settings"
	/usr/bin/awk -v l="    \"$1\": $2," '{ print } /"enabledPlugins": {/ { print l }' "$settings" >"$settings.new" && /bin/mv "$settings.new" "$settings"
}
from() { /usr/bin/sed -n "s/.*\"$1\": {\"source\": {\"source\": \"directory\", \"path\": \"\([^\"]*\)\".*/\1/p" "$known"; }
value() { /usr/bin/sed -n "s/.*\"$1\": *\"\([^\"]*\)\".*/\1/p" "$2" | /usr/bin/head -n 1; }
put() { /usr/bin/awk -v l="$1" '{ print } NR == 1 { print l }' "$2" >"$2.new" && /bin/mv "$2.new" "$2"; }
case "$2 $3" in
"marketplace add")
	kind=github key=repo
	case $4 in /*) kind=directory key=path ;; esac
	/usr/bin/grep -qF "\"$key\": \"$4\"" "$known" 2>/dev/null && { echo "Marketplace already on disk"; exit 0; }
	name=raptorpack
	[ $kind = github ] || name=$(value name "$4/.claude-plugin/marketplace.json")
	[ -n "$name" ] || fail "Marketplace file not found"
	/usr/bin/grep -qF "\"$name\":" "$known" 2>/dev/null && fail "Marketplace $name is already added from another source"
	[ -s "$known" ] || printf '{\n"stub": {}\n}\n' >"$known"
	put "\"$name\": {\"source\": {\"source\": \"$kind\", \"$key\": \"$4\"}}," "$known" ;;
"marketplace update")
	[ -f "$(from "$4")/.claude-plugin/marketplace.json" ] || fail "Marketplace file not found" ;;
"marketplace remove")
	drop "\"$4\"" "$known"
	drop "@$4\"" "$installed"
	drop "@$4\"" "$settings" ;;
"install "* | "update "*)
	if /usr/bin/grep -q "\"${3#*@}\": {\"source\": {\"source\": \"github\"" "$known"; then
		version=1.1.0
	else
		manifest=$(from "${3#*@}")/plugins/${3%@*}/.claude-plugin/plugin.json
		[ -f "$manifest" ] || fail "Plugin not found in marketplace"
		version=${FAKE_VERSION:-$(value version "$manifest")}
	fi
	[ -s "$installed" ] || printf '{"version": 2, "plugins": {\n"stub@stub": []\n}}\n' >"$installed"
	drop "\"$3\"" "$installed"
	put "\"$3\": [{\"scope\": \"user\", \"version\": \"$version\"}]," "$installed"
	[ "$2" = update ] || enable "$3" true ;;
"disable "*)
	/usr/bin/grep -qF "\"$3\": true" "$settings" || fail "Plugin is already disabled"
	enable "$3" false ;;
"uninstall "*) drop "\"$3\"" "$installed" ;;
esac
`

func newClaudePluginHome(t *testing.T) itemHome {
	t.Helper()
	h := newItemHome(t)
	testenv.Stub(t, filepath.Join(os.Getenv("PATH"), "claude"), claudeStub)
	return h
}

// claudeMarket is where setup writes the marketplace.
func claudeMarket() string {
	return filepath.Join(os.Getenv("HOME"), ".local/state/raptorpack/claude-plugins")
}

func claudeMarketKnown() string {
	return `"raptorpack": {"source": {"source": "directory", "path": "` + claudeMarket() + `"}}`
}

// claudeInstalled writes Claude Code's files as if setup installed the RaptorPack
// plugin of that version, but didn't list it, and a plugin of the user's from
// another marketplace.
func claudeInstalled(t *testing.T, folder, version string) {
	t.Helper()
	if err := (&claudePlugin{market: claudeMarket()}).writeFolder(); err != nil {
		t.Fatal(err)
	}
	if version != claudePluginVersion {
		editPut(t, filepath.Join(claudeMarket(), "plugins/raptorpack/.claude-plugin/plugin.json"), `{"version": "`+version+`"}`, 0o644)
	}
	claudeFilesPut(t, folder, claudeMarketKnown(), `"raptorpack@raptorpack": [{"scope": "user", "version": "`+version+`"}]`)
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
		plugins = append(plugins, `"`+id+`": [{"scope": "user", "version": "1.1.0"}]`)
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

// claudeAdded is what setup shows and claudeAdd what claude runs, to install the
// plugin and these others.
func claudeAdded(others ...string) string {
	text := "Write the plugins to " + claudeMarket() + "\n"
	for _, line := range claudeAdd(others...) {
		text += "Run claude " + line + "\n"
	}
	return text
}

func claudeAdd(others ...string) []string {
	lines := []string{"plugin marketplace add " + claudeMarket(), "plugin install raptorpack@raptorpack"}
	for _, name := range others {
		lines = append(lines, "plugin install "+name+"@raptorpack")
	}
	return lines
}

var claudeTakenOut = []string{"plugin uninstall raptorpack@raptorpack", "plugin marketplace remove raptorpack"}

// wantClaudeFolder checks that the marketplace's folder is whole, or gone.
func (h itemHome) wantClaudeFolder(there bool) {
	h.t.Helper()
	c := claudePlugin{market: h.ClaudePlugins()}
	if there && !c.folderCurrent() || !there && c.hasFolder() {
		entries, _ := os.ReadDir(h.State)
		h.t.Errorf("the marketplace's folder should be there: %t, but the state folder has %v", there, entries)
	}
}

func TestClaudePluginMissing(t *testing.T) {
	h := newClaudePluginHome(t)
	h.hookState("claude-plugin", hookBinary, Absent, "")
	out, err := h.setup("", SetupOptions{DryRun: true})
	if runWant(t, out, err, "== Claude Code hooks"); strings.Contains(out, "Claude Code plugin") {
		t.Errorf("it is off until the user chooses it:\n%s", out)
	}

	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\n"+claudeAdded(), "Installed: Claude Code plugin.", "/reload-plugins")
	h.wantClaudeLog(claudeAdd()...)
	h.hookState("claude-plugin", hookBinary, Current, "")
	h.wantClaudeFolder(true)
	for name, want := range map[string]os.FileMode{"raptorpack/scripts/review-with.sh": 0o755, "raptorpack-skill-eval/hooks/match.sh": 0o755, "raptorpack/README.md": 0o644} {
		if info, err := os.Stat(filepath.Join(h.ClaudePlugins(), "plugins", name)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want mode %v", name, info, err, want)
		}
	}

	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Run claude plugin uninstall raptorpack@raptorpack\nRun claude plugin marketplace remove raptorpack\n"+
		"Delete "+h.ClaudePlugins()+" with all that is in it\n", "Removed: Claude Code plugin.", "Deleted RaptorPack's settings and state.")
	h.wantClaudeLog(claudeTakenOut...)
	h.hookState("claude-plugin", hookBinary, Absent, "")
	h.wantClaudeFolder(false)
	editWant(t, filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json"), "{\n\"stub\": {}\n}\n", 0o644)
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
		"Run claude plugin marketplace remove rex-extensions\n"
)

// The old marketplace holds this repository under the RaptorPack plugins' old
// names. Setup adds its own under the new name, and carries over the plugins and
// their options.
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
	runWant(t, out, err, "== Claude Code plugin\n"+claudeRenamedRun+claudeAdded("raptorpack-skill-eval")+"Change "+h.json+"\n"+
		"- pluginConfigs.rex-flow@rex-extensions\n+ pluginConfigs.raptorpack@raptorpack\n"+
		"- pluginConfigs.rex-skill-eval@rex-extensions\n+ pluginConfigs.raptorpack-skill-eval@raptorpack\n"+
		"The file as it is now, before claude runs, is kept as "+h.json+backupSuffix+"\n",
		"Installed: Claude Code plugin.")
	h.wantClaudeLog(append([]string{"plugin marketplace remove rex-extensions"}, claudeAdd("raptorpack-skill-eval")...)...)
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

	// Only the RaptorPack plugin is listed. The other one and the options stay.
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Run claude plugin uninstall raptorpack@raptorpack\nThe marketplace raptorpack and its folder "+h.ClaudePlugins()+
		" stay, since these plugins come from it: raptorpack-skill-eval@raptorpack.", "Removed: Claude Code plugin.")
	h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
	h.wantClaudeFolder(true)
	editWant(t, h.json, claudeNewSettings, 0o644)
}

// Setup replaces the old marketplace when it is this repository, under its plain
// or old name, or a folder with the raptorpack marketplace.
func TestClaudePluginRenamedSource(t *testing.T) {
	folder := t.TempDir()
	editPut(t, filepath.Join(folder, ".claude-plugin/marketplace.json"), `{"name": "raptorpack", "plugins": []}`, 0o644)
	for _, source := range []string{
		`{"source": "github", "repo": "evgeny-golubev/rex-extensions"}`,
		`{"source": "github", "repo": "Evgeny-Golubev/Raptorpack"}`,
		`{"source": "directory", "path": "` + folder + `"}`,
	} {
		h := newClaudePluginHome(t)
		claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), source)
		h.hookState("claude-plugin", hookBinary, Outdated, "the marketplace rex-extensions is now raptorpack")
		out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
		runWant(t, out, err, "== Claude Code plugin\nThe marketplace rex-extensions is now raptorpack.\n"+
			"Run claude plugin marketplace remove rex-extensions\n"+claudeAdded()+"\n", "Installed: Claude Code plugin.")
	}
}

// With any other source, or with plugins of it in a project, the item stops, and
// nothing changes.
func TestClaudePluginRenamedOtherSource(t *testing.T) {
	old := t.TempDir()
	editPut(t, filepath.Join(old, ".claude-plugin/marketplace.json"), `{"name": "rex-extensions", "plugins": []}`, 0o644)
	for source, why := range map[string]string{
		`{"source": "github", "repo": "evgeny-golubev/raptorpack", "ref": "v1"}`:       "it comes from ",
		`{"source": "github", "repo": "someone/fork"}`:                                 `"repo":"someone/fork"`,
		`{"source": "git", "url": "https://github.com/evgeny-golubev/raptorpack.git"}`: "which setup doesn't know as RaptorPack's",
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
	h.wantClaudeLog(append([]string{"plugin marketplace remove rex-extensions"}, claudeAdd()...)...)
	hookWantJSON(t, h.json, `{"model": "opus", "pluginConfigs": {}}`)
	h.hookState("claude-plugin", hookBinary, Outdated, "a run that failed left")

	t.Setenv("FAKE_FAIL", "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\nWrite the plugins to "+h.ClaudePlugins()+"\nRun claude plugin marketplace update raptorpack\n"+
		"Run claude plugin install raptorpack@raptorpack\nRun claude plugin install raptorpack-skill-eval@raptorpack\n"+
		"Change "+h.json+"\n+ pluginConfigs.raptorpack@raptorpack\n+ pluginConfigs.raptorpack-skill-eval@raptorpack\n\n",
		"Installed: Claude Code plugin.")
	hookWantJSON(t, h.json, claudeNewSettings)
	editWant(t, h.json+backupSuffix, claudeOldSettings, 0o600)
	h.hookState("claude-plugin", hookBinary, Current, "")
}

// A run that fails to add the marketplace is finished by the next, also with
// nothing else to carry over.
func TestClaudePluginRenamedFailedAdd(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), claudeOurs, claudeOldPluginID)
	t.Setenv("FAKE_FAIL", "marketplace add")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin marketplace add "+h.ClaudePlugins()+": exit status 1")
	h.wantClaudeLog("plugin marketplace remove rex-extensions", claudeAdd()[0])
	h.hookState("claude-plugin", hookBinary, Outdated, "a run that failed left")

	t.Setenv("FAKE_FAIL", "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\n"+claudeAdded(),
		"Installed: Claude Code plugin.")
	h.wantClaudeLog(claudeAdd()...)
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
	h.wantClaudeLog(claudeAdd()...)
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

	// claude changes the settings before the hooks are taken out of them.
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin, Claude status line, Claude Code hooks.")
	if n := strings.Count(out, "\n  "+h.json+backupSuffix+"\n"); n != 1 {
		t.Errorf("the backup is named %d times:\n%s", n, out)
	}
	if data, err := os.ReadFile(h.json); err != nil || strings.Contains(string(data), "hook claude") {
		t.Errorf("settings.json: %v\n%s", err, data)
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
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), claudePluginVersion)
	before := h.snapshot()
	h.hookState("claude-plugin", hookBinary, Current, "")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Nothing to change.")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "No item is installed.")
	h.wantClaudeLog()
	h.wantSnapshot(before)

	// A newer one stays, but the folder is this binary's.
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "9.0.0")
	h.hookState("claude-plugin", hookBinary, Outdated, h.ClaudePlugins()+" isn't as this version of RaptorPack writes it")
	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Installed: Claude Code plugin.")
	h.wantClaudeLog("plugin marketplace update raptorpack")
	h.hookState("claude-plugin", hookBinary, Current, "")
}

func TestClaudePluginOlderVersion(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "0.2.1")
	h.hookState("claude-plugin", hookBinary, Outdated, "the RaptorPack plugin 0.2.1 is installed, and this version of RaptorPack installs 1.2.0")
	doctorRex(t)
	h.problems(h.doctor(), [2]string{"Claude Code plugin: outdated, the RaptorPack plugin 0.2.1 is installed", "Run `raptorpack setup --only claude-plugin`."})
	// 1.x's stays when raptorpack is uninstalled.
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "No item is installed.")
	h.wantClaudeLog()

	out, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "== Claude Code plugin\nWrite the plugins to "+h.ClaudePlugins()+"\nRun claude plugin marketplace update raptorpack\n"+
		"Run claude plugin update raptorpack@raptorpack\n", "Installed: Claude Code plugin.")
	h.wantClaudeLog("plugin marketplace update raptorpack", "plugin update raptorpack@raptorpack")
	h.hookState("claude-plugin", hookBinary, Current, "")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
	h.wantClaudeLog(claudeTakenOut...)
	h.wantClaudeFolder(false)
}

// claudeTheirSettings is what Claude Code keeps about the plugins of another
// raptorpack marketplace, one of them disabled, and about a plugin of the user's.
const claudeTheirSettings = `{
  "model": "opus",
  "enabledPlugins": {
    "raptorpack@raptorpack": true,
    "raptorpack-task-list@raptorpack": false,
    "raptorpack-skill-eval@raptorpack": true,
    "theirs@theirs": true
  },
  "pluginConfigs": {
    "raptorpack@raptorpack": {"options": {"reviewer": "codex"}},
    "raptorpack-skill-eval@raptorpack": {"options": {"threshold": 3}},
    "theirs@theirs": {"options": {"x": 1}}
  }
}
`

// The names that RaptorPack 3's marketplace has for two of the plugins.
var claudeV3Names = strings.NewReplacer("raptorpack-task-list@", "rex-sidecar-task-list@", "raptorpack-skill-eval@", "rex-skill-eval@")

func claudeUserScope(id string) string {
	return `"` + id + `": [{"scope": "user", "version": "1.1.0"}]`
}

// claudeTheirs writes Claude Code's files with a raptorpack marketplace from that
// source, and all its plugins.
func (h itemHome) claudeTheirs(source string, names *strings.Replacer) {
	h.t.Helper()
	var plugins []string
	for _, n := range claudeKnown {
		plugins = append(plugins, claudeUserScope(names.Replace(n.id)))
	}
	claudeFilesPut(h.t, filepath.Join(h.Home, ".claude"), `"raptorpack": {"source": `+source+`}`, plugins...)
	editPut(h.t, h.json, names.Replace(claudeTheirSettings), 0o600)
}

func (h itemHome) wantClaudeKnown(want string) {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json"))
	if err != nil || !strings.Contains(string(data), want) {
		h.t.Errorf("known_marketplaces.json: %s, %v, want %s", data, err, want)
	}
}

// wantClaudeCarried checks that all plugins came over, with what the settings had.
func (h itemHome) wantClaudeCarried() {
	h.t.Helper()
	hookWantJSON(h.t, h.json, claudeTheirSettings)
	h.wantClaudeKnown(claudeMarketKnown())
	data, err := os.ReadFile(filepath.Join(h.Home, ".claude/plugins/installed_plugins.json"))
	for _, n := range claudeKnown {
		if err != nil || !strings.Contains(string(data), `"`+n.id+`"`) || strings.Contains(string(data), n.was) {
			h.t.Errorf("installed_plugins.json: %s, %v, want %s", data, err, n.id)
		}
	}
	if _, err := os.Stat(filepath.Join(h.State, "claude-plugin-options.json")); !os.IsNotExist(err) {
		h.t.Errorf("the saved options are still there: %v", err)
	}
}

// claudeFolder is a folder with a raptorpack marketplace, as a checkout is.
func claudeFolder(t *testing.T) string {
	folder := t.TempDir()
	editPut(t, filepath.Join(folder, ".claude-plugin/marketplace.json"), `{"name": "raptorpack", "plugins": []}`, 0o644)
	editPut(t, filepath.Join(folder, "plugins/raptorpack/.claude-plugin/plugin.json"), `{"version": "1.1.0"}`, 0o644)
	return folder
}

// Setup takes the place of a raptorpack marketplace from this repository or a
// checkout, and its plugins stay as they were.
func TestClaudePluginOtherMarketplace(t *testing.T) {
	folder := claudeFolder(t)
	for name, c := range map[string]struct {
		source, add, back string
		names             *strings.Replacer
		moved             string
	}{
		"GitHub": {claudeOurs, "evgeny-golubev/raptorpack", "raptorpack, raptorpack-task-list, raptorpack-skill-eval", strings.NewReplacer(),
			"+ pluginConfigs.raptorpack-skill-eval@raptorpack\n"},
		"RaptorPack 3": {`{"source": "directory", "path": "` + folder + `"}`, folder,
			"raptorpack, rex-sidecar-task-list as raptorpack-task-list, rex-skill-eval as raptorpack-skill-eval", claudeV3Names,
			"- pluginConfigs.rex-skill-eval@raptorpack\n+ pluginConfigs.raptorpack-skill-eval@raptorpack\n"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newClaudePluginHome(t)
			h.claudeTheirs(c.source, c.names)
			h.hookState("claude-plugin", hookBinary, Outdated, "the marketplace raptorpack comes from "+c.add+", not from this RaptorPack")
			out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
			runWant(t, out, err, "== Claude Code plugin\nThe marketplace raptorpack comes from "+c.add+". RaptorPack's own takes its place, and uninstall "+
				"puts it back once no other plugin comes from RaptorPack's. Removing it uninstalls its plugins, and they come back with their options: "+c.back+".\n"+
				"Run claude plugin marketplace remove raptorpack\n"+claudeAdded("raptorpack-task-list", "raptorpack-skill-eval")+
				"Run claude plugin disable raptorpack-task-list@raptorpack\nChange "+h.json+"\n+ pluginConfigs.raptorpack@raptorpack\n"+c.moved,
				"Installed: Claude Code plugin.")
			h.wantClaudeLog(append(append([]string{"plugin marketplace remove raptorpack"}, claudeAdd("raptorpack-task-list", "raptorpack-skill-eval")...),
				"plugin disable raptorpack-task-list@raptorpack")...)
			h.wantClaudeCarried()
			editWant(t, h.json+backupSuffix, c.names.Replace(claudeTheirSettings), 0o600)
			h.hookState("claude-plugin", hookBinary, Current, "")

			// The other plugins need ours.
			out, err = h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "stay, since these plugins come from it: raptorpack-skill-eval@raptorpack, raptorpack-task-list@raptorpack.",
				"Before setup, the marketplace raptorpack came from "+c.add+". To have that one back, remove RaptorPack's and run `claude plugin marketplace add "+c.add+
					"`, then `claude plugin install raptorpack@raptorpack`, and set its options again in `/config`.\n",
				"Removed: Claude Code plugin.")
			h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
			h.wantClaudeKnown(claudeMarketKnown())
			h.wantClaudeFolder(true)
		})
	}
}

// The way back in docs/raptorpack/developing.md: with the other plugins uninstalled
// first, uninstall makes room for the marketplace that they came from.
func TestClaudePluginWayBack(t *testing.T) {
	folder := claudeFolder(t)
	editPut(t, filepath.Join(folder, "plugins/rex-skill-eval/.claude-plugin/plugin.json"), `{"version": "1.1.0"}`, 0o644)
	for name, c := range map[string]struct {
		source  string
		names   *strings.Replacer
		from20  bool
		known   string
		want    []string
		install [][]string
	}{
		"RaptorPack 3": {
			source: `{"source": "directory", "path": "` + folder + `"}`, names: claudeV3Names,
			known:   `"raptorpack": {"source": {"source": "directory", "path": "` + folder + `"}}`,
			want:    []string{"plugin marketplace add " + folder, "plugin install raptorpack@raptorpack"},
			install: [][]string{{"plugin", "install", "rex-skill-eval@raptorpack"}},
		},
		"2.0": {
			source: claudeOurs, names: strings.NewReplacer(), from20: true, known: `"theirs": {}`,
			install: [][]string{
				{"plugin", "marketplace", "add", "https://github.com/evgeny-golubev/raptorpack.git#v2.0.0"},
				{"plugin", "install", "raptorpack-skill-eval@raptorpack"},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newClaudePluginHome(t)
			claude := func(args ...string) {
				t.Helper()
				if out, err := exec.Command("claude", args...).CombinedOutput(); err != nil {
					t.Fatalf("claude %s: %v\n%s", strings.Join(args, " "), err, out)
				}
			}
			h.claudeTheirs(c.source, c.names)
			if c.from20 {
				editPut(t, h.Installed(), `{"Files": {}, "Links": {}, "Folders": null, "Programs": ["claude-plugin"]}`, 0o600)
			}
			h.hookApply("claude-plugin", hookBinary)
			claude("plugin", "uninstall", "raptorpack-skill-eval@raptorpack")
			claude("plugin", "uninstall", "raptorpack-task-list@raptorpack")
			_ = os.Remove(filepath.Join(h.Home, "claude.log"))

			out, err := h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "Removed: Claude Code plugin.")
			h.wantClaudeLog(append(slices.Clone(claudeTakenOut), c.want...)...)
			h.wantClaudeKnown(c.known)
			h.wantClaudeFolder(false)
			if !c.from20 {
				hookWantJSON(t, h.json, `{
  "model": "opus",
  "enabledPlugins": {"raptorpack@raptorpack": true, "theirs@theirs": true},
  "pluginConfigs": {"raptorpack@raptorpack": {"options": {"reviewer": "codex"}}, "theirs@theirs": {"options": {"x": 1}}}
}`)
			}
			for _, args := range c.install {
				claude(args...)
			}
		})
	}
}

// claudeTheirOne is what Claude Code keeps when only the RaptorPack plugin came from
// another marketplace: its options, and that it is disabled.
const claudeTheirOne = `{
  "model": "opus",
  "enabledPlugins": {
    "raptorpack@raptorpack": false,
    "theirs@theirs": true
  },
  "pluginConfigs": {
    "raptorpack@raptorpack": {"options": {"reviewer": "codex"}},
    "theirs@theirs": {"options": {"x": 1}}
  }
}
`

// claudeWithEarlier has the plugin from that source.
func claudeWithEarlier(t *testing.T, source string) itemHome {
	t.Helper()
	h := newClaudePluginHome(t)
	claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"raptorpack": {"source": `+source+`}`, claudeUserScope(claudePluginID))
	editPut(t, h.json, claudeTheirOne, 0o600)
	return h
}

// claudeOverEarlier installs our plugin over it.
func claudeOverEarlier(t *testing.T, source string) itemHome {
	t.Helper()
	h := claudeWithEarlier(t, source)
	h.hookApply("claude-plugin", hookBinary)
	_ = os.Remove(filepath.Join(h.Home, "claude.log"))
	return h
}

// wantClaudeEarlier checks that the plugin from that source is as it was, but for
// its reviewer.
func (h itemHome) wantClaudeEarlier(source, reviewer string) {
	h.t.Helper()
	h.wantClaudeKnown(`"raptorpack": {"source": ` + source + `}`)
	data, err := os.ReadFile(filepath.Join(h.Home, ".claude/plugins/installed_plugins.json"))
	if err != nil || !strings.Contains(string(data), claudeUserScope(claudePluginID)) {
		h.t.Errorf("installed_plugins.json: %s, %v", data, err)
	}
	hookWantJSON(h.t, h.json, strings.Replace(claudeTheirOne, "codex", reviewer, 1))
	h.wantClaudeFolder(false)
	h.wantThere(false, h.Installed())
}

// Uninstall gives back the earlier marketplace and the plugin from it when no other
// plugin is left, wherever an uninstall before was killed.
func TestClaudePluginEarlierMarketplace(t *testing.T) {
	folder := claudeFolder(t)
	for source, add := range map[string]string{claudeOurs: "evgeny-golubev/raptorpack", `{"source": "directory", "path": "` + folder + `"}`: folder} {
		for n, crashed := 1, true; crashed; n++ {
			h := claudeOverEarlier(t, source)
			h.edit(h.json, "codex", "agy") // since setup
			var out string
			crashed = crashAt(t, n, func() (err error) {
				out, err = h.uninstall("", UninstallOptions{Yes: true})
				return err
			})
			if !crashed {
				back := []string{"plugin marketplace add " + add, "plugin install raptorpack@raptorpack", "plugin disable raptorpack@raptorpack"}
				runWant(t, out, nil, "Run claude "+strings.Join(back, "\nRun claude ")+"\nChange "+h.json+"\n+ pluginConfigs.raptorpack@raptorpack\n",
					"These backups stay", "\n  "+h.json+backupSuffix+"\n")
				h.wantClaudeLog(append(slices.Clone(claudeTakenOut), back...)...)
			}
			if out, err := h.uninstall("", UninstallOptions{Yes: true}); err != nil {
				t.Fatalf("after a crash at %d: %v\n%s", n, err, out)
			}
			if h.wantClaudeEarlier(source, "agy"); t.Failed() {
				t.Fatalf("after a crash at %d", n)
			}
		}
	}
}

// What claude can't do now is reported, and the next uninstall goes on.
func TestClaudePluginEarlierFailure(t *testing.T) {
	for _, fail := range []string{"marketplace add", "install", "disable"} {
		h := claudeOverEarlier(t, claudeOurs)
		t.Setenv("FAKE_FAIL", fail)
		out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
		runWantErr(t, err, "Claude Code plugin: what you had before setup isn't back: claude plugin "+fail)
		runWantErr(t, err, "The next uninstall goes on with it. If that never works, delete "+h.Installed()+" once nothing else is installed")
		runWant(t, out, nil, "Not removed: Claude Code plugin.")
		wantNone(t, out, "Deleted RaptorPack's settings and state.")
		t.Setenv("FAKE_FAIL", "")
		out, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "Removed: Claude Code plugin.")
		h.wantClaudeEarlier(claudeOurs, "codex")
	}
}

// A claude that does nothing and still exits 0 is found out, and the next uninstall
// goes on.
func TestClaudePluginEarlierNotBack(t *testing.T) {
	for nothing, c := range map[string]struct {
		plugins []string
		why     string
	}{
		"marketplace add": {nil, "the marketplace raptorpack from evgeny-golubev/raptorpack isn't there"},
		"install":         {[]string{claudeUserScope(claudePluginID)}, "raptorpack@raptorpack isn't installed"},
	} {
		h := newClaudePluginHome(t)
		claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"raptorpack": {"source": `+claudeOurs+`}`, c.plugins...)
		h.hookApply("claude-plugin", hookBinary)
		t.Setenv("FAKE_NOTHING", nothing)
		out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
		runWantErr(t, err, "Claude Code plugin: what you had before setup isn't back: claude ran without an error, but "+c.why)
		runWant(t, out, nil, "Not removed: Claude Code plugin.")
		h.wantThere(true, h.Installed())
		t.Setenv("FAKE_NOTHING", "")
		out, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "Removed: Claude Code plugin.")
		h.wantClaudeKnown(`"raptorpack": {"source": ` + claudeOurs + `}`)
		data, err := os.ReadFile(filepath.Join(h.Home, ".claude/plugins/installed_plugins.json"))
		if err != nil || strings.Contains(string(data), claudePluginID) != (len(c.plugins) > 0) {
			t.Errorf("installed_plugins.json: %s, %v", data, err)
		}
		h.wantThere(false, h.Installed())
	}
}

// Wherever setup's takeover or uninstall is killed, or a call of claude fails, the
// user ends with what was there before, whichever of the two runs next.
func TestClaudePluginEarlierAfterAnyStop(t *testing.T) {
	uninstall := func(h itemHome) error {
		_, err := h.uninstall("", UninstallOptions{Yes: true})
		return err
	}
	setup := func(h itemHome) error {
		_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
		return err
	}
	for name, c := range map[string]struct {
		prepare func(t *testing.T) itemHome
		run     func(h itemHome) error
		calls   []string
	}{
		"setup": {func(t *testing.T) itemHome { return claudeWithEarlier(t, claudeOurs) }, setup,
			[]string{"marketplace remove", "marketplace add", "install", "disable"}},
		"uninstall": {func(t *testing.T) itemHome { return claudeOverEarlier(t, claudeOurs) }, uninstall,
			[]string{"uninstall", "marketplace remove", "marketplace add", "install", "disable"}},
	} {
		for _, setupNext := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, then setup %t", name, setupNext), func(t *testing.T) {
				finish := func(h itemHome, stop string) {
					t.Helper()
					if setupNext {
						if err := setup(h); err != nil {
							t.Fatalf("setup after %s: %v", stop, err)
						}
						h.hookState("claude-plugin", hookBinary, Current, "")
						hookWantJSON(t, h.json, claudeTheirOne)
					}
					if err := uninstall(h); err != nil {
						t.Fatalf("uninstall after %s: %v", stop, err)
					}
					if h.wantClaudeEarlier(claudeOurs, "codex"); t.Failed() {
						t.Fatalf("after %s", stop)
					}
				}
				for _, call := range c.calls {
					h := c.prepare(t)
					t.Setenv("FAKE_FAIL", call)
					runWantErr(t, c.run(h), "claude plugin "+call)
					t.Setenv("FAKE_FAIL", "")
					finish(h, "a failed "+call)
				}
				for n, crashed := 1, true; crashed; n++ {
					h := c.prepare(t)
					crashed = crashAt(t, n, func() error { return c.run(h) })
					finish(h, fmt.Sprintf("a crash at %d", n))
				}
			})
		}
	}
}

// What 2.0's setup installed is no plugin of the user's, also when setup is killed
// and runs again. One that the user puts there after that is.
func TestClaudePluginEarlierFrom20(t *testing.T) {
	setup := func(h itemHome) error {
		_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
		return err
	}
	for n, crashed := 1, true; crashed; n++ {
		h := claudeWithEarlier(t, claudeOurs)
		editPut(t, h.Installed(), `{"Files": {}, "Links": {}, "Folders": null, "Programs": ["claude-plugin"]}`, 0o600)
		out, err := h.setup("", SetupOptions{DryRun: true, Only: onlyClaudePlugin})
		runWant(t, out, err, "RaptorPack's own takes its place. Removing it")
		crashed = crashAt(t, n, func() error { return setup(h) })
		if err := setup(h); err != nil {
			t.Fatalf("after a crash at %d: %v", n, err)
		}
		hookWantJSON(t, h.json, claudeTheirOne)
		_ = os.Remove(filepath.Join(h.Home, "claude.log"))
		if !crashed {
			editPut(t, filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json"), "{\n\"raptorpack\": {\"source\": "+claudeOurs+"},\n\"theirs\": {}\n}\n", 0o600)
			if err := setup(h); err != nil {
				t.Fatal(err)
			}
			out, err = h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "Removed: Claude Code plugin.")
			h.wantClaudeEarlier(claudeOurs, "codex")
			return
		}
		out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
		runWant(t, out, err, "Removed: Claude Code plugin.", "Deleted RaptorPack's settings and state.")
		wantNone(t, out, "Before setup", "marketplace add")
		if h.wantClaudeLog(claudeTakenOut...); t.Failed() {
			t.Fatalf("after a crash at %d", n)
		}
	}
}

// A checkout that the user added is the user's, though 2.0 listed the plugin.
func TestClaudePluginEarlierFolderAfter20(t *testing.T) {
	source := `{"source": "directory", "path": "` + claudeFolder(t) + `"}`
	h := claudeWithEarlier(t, source)
	editPut(t, h.Installed(), `{"Files": {}, "Links": {}, "Folders": null, "Programs": ["claude-plugin"]}`, 0o600)
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "RaptorPack's own takes its place, and uninstall puts it back once no other plugin comes from RaptorPack's.", "Installed: Claude Code plugin.")
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Removed: Claude Code plugin.", "Deleted RaptorPack's settings and state.")
	h.wantClaudeEarlier(source, "codex")
}

// It stays when uninstall runs before a setup took it over, also after one that was
// killed before it saved the list. After one that saved it, uninstall puts it back.
func TestClaudePluginFolderFrom20Stays(t *testing.T) {
	folder := claudeFolder(t)
	source := `{"source": "directory", "path": "` + folder + `"}`
	const list = `{"Files": {}, "Links": {}, "Folders": null, "Programs": ["claude-plugin"]}`
	untouched := 0
	for n, crashed := 0, true; crashed; n++ {
		h := claudeWithEarlier(t, source)
		editPut(t, h.Installed(), list, 0o600)
		if n > 0 {
			crashed = crashAt(t, n, func() error {
				_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
				return err
			})
		}
		data, err := os.ReadFile(h.Installed())
		if err != nil {
			t.Fatal(err)
		}
		out, err := h.uninstall("", UninstallOptions{Yes: true})
		if string(data) == list {
			untouched++
			runWant(t, out, err, "Claude Code plugin stays, since it comes from the folder "+folder+", which isn't this RaptorPack's. `claude plugin uninstall raptorpack@raptorpack` removes it.")
			wantNone(t, out, "Removed:", "Run claude")
			h.wantClaudeLog()
		} else {
			runWant(t, out, err)
			wantNone(t, out, "comes from the folder")
		}
		if h.wantClaudeEarlier(source, "codex"); t.Failed() {
			t.Fatalf("after a crash at %d", n)
		}
	}
	if untouched < 2 {
		t.Error("no crash came before the list was saved")
	}
}

// Uninstall says nothing of a folder's plugin that setup never listed, or that is gone
// from Claude Code.
func TestClaudePluginFolderNotNamed(t *testing.T) {
	market := `"raptorpack": {"source": {"source": "directory", "path": "` + claudeFolder(t) + `"}}`
	for name, c := range map[string]struct {
		programs string
		plugins  []string
	}{
		"not listed":    {`"codex-daemon"`, []string{claudeUserScope(claudePluginID)}},
		"not installed": {`"claude-plugin"`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			h := newClaudePluginHome(t)
			claudeFilesPut(t, filepath.Join(h.Home, ".claude"), market, c.plugins...)
			editPut(t, h.Installed(), `{"Files": {}, "Links": {}, "Folders": null, "Programs": [`+c.programs+`]}`, 0o600)
			out, err := h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err)
			wantNone(t, out, "comes from the folder")
			h.wantClaudeLog()
		})
	}
}

// What 2.0 installed from GitHub goes, also without a setup before.
func TestClaudePluginGitHubFrom20Goes(t *testing.T) {
	h := claudeWithEarlier(t, claudeOurs)
	editPut(t, h.Installed(), `{"Files": {}, "Links": {}, "Folders": null, "Programs": ["claude-plugin"]}`, 0o600)
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
	h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
	h.wantThere(false, h.Installed())
}

// The same while another plugin keeps the earlier marketplace away.
func TestClaudePluginSetupAfterAStopBesideAnother(t *testing.T) {
	for n, crashed := 1, true; crashed; n++ {
		h := claudeOverEarlier(t, claudeOurs)
		h.edit(filepath.Join(h.Home, ".claude/plugins/installed_plugins.json"), `"theirs@theirs"`, claudeUserScope("raptorpack-task-list@raptorpack")+`,
"theirs@theirs"`)
		crashed = crashAt(t, n, func() error {
			_, err := h.uninstall("", UninstallOptions{Yes: true})
			return err
		})
		if record := h.item().record; !crashed || record.MarketplacePlugin == nil {
			return // the plugin is out, and nothing is left to go on with
		}
		if _, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin}); err != nil {
			t.Fatal(err)
		}
		if hookWantJSON(t, h.json, claudeTheirOne); t.Failed() {
			t.Fatalf("after a crash at %d", n)
		}
	}
}

// What the user changes between a stopped run and the next one stays, also the disabled
// state while claude hasn't installed the plugin again.
func TestClaudePluginChangedBetweenRuns(t *testing.T) {
	uninstall := func(h itemHome) error {
		_, err := h.uninstall("", UninstallOptions{Yes: true})
		return err
	}
	setup := func(h itemHome) error {
		_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
		return err
	}
	const options = `    "raptorpack@raptorpack": {"options": {"reviewer": "codex"}},` + "\n"
	enabled := strings.Replace(claudeTheirOne, `raptorpack": false`, `raptorpack": true`, 1)
	for name, c := range map[string]struct{ before, after string }{
		"enabled, other options": {claudeTheirOne, strings.Replace(enabled, "codex", "pi", 1)},
		"disabled, new options":  {strings.Replace(enabled, options, "", 1), claudeTheirOne},
	} {
		for _, stopsUninstall := range []bool{false, true} {
			for _, setupNext := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, uninstall %t, then setup %t", name, stopsUninstall, setupNext), func(t *testing.T) {
					run, first := setup, "marketplace remove"
					if stopsUninstall {
						run, first = uninstall, "uninstall"
					}
					prepare := func() itemHome {
						h := claudeWithEarlier(t, claudeOurs)
						editPut(t, h.json, c.before, 0o600)
						if stopsUninstall {
							if err := setup(h); err != nil {
								t.Fatal(err)
							}
						}
						_ = os.Remove(filepath.Join(h.Home, "claude.log"))
						return h
					}
					finish := func(h itemHome, stop string) {
						t.Helper()
						editPut(t, h.json, c.after, 0o600)
						if setupNext {
							// It may stop once more, after the marketplace is gone.
							t.Setenv("FAKE_FAIL", "marketplace add")
							_ = setup(h)
							t.Setenv("FAKE_FAIL", "")
							if err := setup(h); err != nil {
								t.Fatalf("setup after %s: %v", stop, err)
							}
							hookWantJSON(t, h.json, c.after)
						}
						if err := uninstall(h); err != nil {
							t.Fatalf("uninstall after %s: %v", stop, err)
						}
						h.wantClaudeKnown(`"raptorpack": {"source": ` + claudeOurs + `}`)
						if hookWantJSON(t, h.json, c.after); t.Failed() {
							t.Fatalf("after %s", stop)
						}
					}
					h := prepare()
					t.Setenv("FAKE_FAIL", first)
					runWantErr(t, run(h), "claude plugin "+first)
					t.Setenv("FAKE_FAIL", "")
					finish(h, "a failed "+first)
					for n := 1; ; n++ {
						h := prepare()
						crashAt(t, n, func() error { return run(h) })
						if h.claudeLog() != "" {
							return
						}
						finish(h, fmt.Sprintf("a crash at %d", n))
					}
				})
			}
		}
	}
}

// The same with the plugin's name from 1.x.
func TestClaudePluginOldNameChangedBetweenRuns(t *testing.T) {
	names := strings.NewReplacer(claudePluginID, claudeKnown[0].oldHere())
	h := newClaudePluginHome(t)
	claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"raptorpack": {"source": `+claudeOurs+`}`, names.Replace(claudeUserScope(claudePluginID)))
	editPut(t, h.json, names.Replace(claudeTheirOne), 0o600)
	t.Setenv("FAKE_FAIL", "marketplace remove")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin marketplace remove")
	t.Setenv("FAKE_FAIL", "")
	h.edit(h.json, "codex", "pi")
	h.hookApply("claude-plugin", hookBinary)
	hookWantJSON(t, h.json, strings.Replace(claudeTheirOne, "codex", "pi", 1))
}

// A plugin that comes from the earlier marketplace only after a stopped setup comes
// back too.
func TestClaudePluginAddedBetweenRuns(t *testing.T) {
	h := newClaudePluginHome(t)
	folder := filepath.Join(h.Home, ".claude")
	claudeFilesPut(t, folder, `"raptorpack": {"source": `+claudeOurs+`}`)
	t.Setenv("FAKE_FAIL", "marketplace remove")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin marketplace remove")
	t.Setenv("FAKE_FAIL", "")
	claudeFilesPut(t, folder, `"raptorpack": {"source": `+claudeOurs+`}`, claudeUserScope(claudePluginID))
	editPut(t, h.json, claudeTheirOne, 0o600)
	h.hookApply("claude-plugin", hookBinary)
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
	h.wantClaudeEarlier(claudeOurs, "codex")
}

// Once a run has finished, uninstall gives back what the user has changed since.
func TestClaudePluginEarlierChangedAfterAStop(t *testing.T) {
	h := claudeOverEarlier(t, claudeOurs)
	crashAt(t, 3, func() error {
		_, err := h.uninstall("", UninstallOptions{Yes: true})
		return err
	})
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Installed: Claude Code plugin.")
	h.edit(h.json, "codex", "agy")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
	h.wantClaudeEarlier(claudeOurs, "agy")
}

// A marketplace without the RaptorPack plugin comes back alone.
func TestClaudePluginEarlierWithoutThePlugin(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"raptorpack": {"source": `+claudeOurs+`}`)
	h.hookApply("claude-plugin", hookBinary)
	_ = os.Remove(filepath.Join(h.Home, "claude.log"))
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
	h.wantClaudeLog(append(slices.Clone(claudeTakenOut), "plugin marketplace add evgeny-golubev/raptorpack")...)
	h.wantThere(false, h.Installed())
}

// What can't come back is named, with the commands.
func TestClaudePluginEarlierByHand(t *testing.T) {
	const commands = "`, then `claude plugin install raptorpack@raptorpack`, then `claude plugin disable raptorpack@raptorpack`, and set its options again in `/config`."
	gone := claudeFolder(t)
	h := claudeOverEarlier(t, `{"source": "directory", "path": "`+gone+`"}`)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Before setup, the marketplace raptorpack came from "+gone+". It isn't there any more, so it doesn't come back. "+
		"Neither does your plugin from it. Once the folder is there again, run `claude plugin marketplace add "+gone+commands+"\n",
		"Removed: Claude Code plugin.", "Deleted RaptorPack's settings and state.")
	h.wantClaudeLog(claudeTakenOut...)

	h = claudeOverEarlier(t, claudeOurs)
	if err := os.Remove(filepath.Join(os.Getenv("PATH"), "claude")); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "remove RaptorPack's and run `claude plugin marketplace add evgeny-golubev/raptorpack"+commands+"\n")

	// Settings that are a link by now.
	h = claudeOverEarlier(t, claudeOurs)
	target := filepath.Join(h.Home, "dotfiles/settings.json")
	if err := errors.Join(os.Mkdir(filepath.Dir(target), 0o755), os.Rename(h.json, target)); err != nil {
		t.Fatal(err)
	}
	h.link(target, h.json)
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Claude's settings stay as they are, since "+h.json+" is a link to "+target+". Set the plugin's options again in `/config` once it is installed.\n",
		"Removed: Claude Code plugin.")
	h.wantClaudeKnown(`"raptorpack": {"source": ` + claudeOurs + `}`)
}

// Setup leaves a marketplace that it doesn't know, or that has plugins which it
// can't put back.
func TestClaudePluginOtherMarketplaceStays(t *testing.T) {
	known := []string{claudeUserScope(claudePluginID)}
	for why, c := range map[string]struct {
		source  string
		plugins []string
	}{
		"/src/raptorpack/.claude-plugin/marketplace.json doesn't name the marketplace raptorpack": {`{"source": "directory", "path": "/src/raptorpack"}`, known},
		`its source's "path" isn't a text`:                                                  {`{"source": "directory", "path": 1}`, known},
		`it comes from {"repo":"someone/fork","source":"github"}, which setup doesn't know`: {`{"source": "github", "repo": "someone/fork"}`, known},
		"removing it would also uninstall raptorpack-task-list@raptorpack in /src/app (project scope)": {claudeOurs,
			append(known, `"raptorpack-task-list@raptorpack": [{"scope": "project", "version": "1.1.0", "projectPath": "/src/app"}]`)},
		"removing it would also uninstall raptorpack@raptorpack in /src/web (local scope)": {claudeOurs,
			[]string{`"raptorpack@raptorpack": [{"scope": "user", "version": "1.1.0"}, {"scope": "local", "version": "1.1.0", "projectPath": "/src/web"}]`}},
		"setup can't install other@raptorpack again": {claudeOurs, append(known, claudeUserScope("other@raptorpack"))},
	} {
		h := newClaudePluginHome(t)
		claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"raptorpack": {"source": `+c.source+`}`, c.plugins...)
		editPut(t, h.json, claudeTheirSettings, 0o600)
		// 2.0 listed the plugin that it installed from there.
		record := h.item().record
		record.Programs = append(record.Programs, idClaudePlugin)
		if err := record.save(); err != nil {
			t.Fatal(err)
		}
		h.claudeTheirsLeft(why)
		out, err := h.uninstall("", UninstallOptions{Yes: true})
		if strings.Contains(c.source, `"path": "/src/raptorpack"`) {
			runWant(t, out, err, "Claude Code plugin stays, since it comes from the folder /src/raptorpack, ")
			h.wantClaudeLog()
			continue
		}
		runWant(t, out, err, "== Claude Code plugin\nRun claude plugin uninstall raptorpack@raptorpack\n<stop>", "Removed: Claude Code plugin.")
		h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
	}

	// Options that couldn't be written again.
	h := newClaudePluginHome(t)
	h.claudeTheirs(claudeOurs, strings.NewReplacer())
	target := filepath.Join(h.Home, "dotfiles/settings.json")
	editPut(t, target, claudeTheirSettings, 0o600)
	if err := os.Remove(h.json); err != nil {
		t.Fatal(err)
	}
	h.link(target, h.json)
	h.claudeTheirsLeft("its plugins' options couldn't be put back: " + h.json + " is a link to " + target)
	if err := os.Remove(h.json); err != nil {
		t.Fatal(err)
	}
	editPut(t, h.json, "{", 0o600)
	h.claudeTheirsLeft("its plugins' options couldn't be put back: " + h.json)
}

func (h itemHome) claudeTheirsLeft(why string) {
	h.t.Helper()
	before := h.snapshot()
	h.hookState("claude-plugin", hookBinary, Unavailable, "setup leaves the marketplace raptorpack as it is, since "+why)
	h.hookState("claude-plugin", hookBinary, Unavailable, "Replace it yourself: `claude plugin marketplace remove raptorpack`")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(h.t, err, "setup leaves the marketplace raptorpack as it is, since "+why)
	h.wantClaudeLog()
	h.wantSnapshot(before)
}

// A plugin that comes while setup asks isn't lost.
func TestClaudePluginOtherMarketplaceChanged(t *testing.T) {
	h := newClaudePluginHome(t)
	h.claudeTheirs(claudeOurs, strings.NewReplacer())
	it := h.hookItem("claude-plugin", hookBinary)
	p, err := it.Plan()
	if err != nil {
		t.Fatal(err)
	}
	h.edit(filepath.Join(h.Home, ".claude/plugins/installed_plugins.json"), `"theirs@theirs"`, claudeUserScope("other@raptorpack")+`, "theirs@theirs"`)
	before := h.snapshot()
	if err := it.Apply(p); !errors.Is(err, ErrChanged) {
		t.Errorf("Apply: %v", err)
	}
	h.wantClaudeLog()
	h.wantSnapshot(before)
}

// After any call that fails, what was saved is enough for the next run.
func TestClaudePluginOtherMarketplaceAfterAFailure(t *testing.T) {
	for _, fail := range []string{"marketplace remove", "marketplace add", "install", "disable"} {
		t.Run(fail, func(t *testing.T) {
			h := newClaudePluginHome(t)
			h.claudeTheirs(claudeOurs, claudeV3Names)
			t.Setenv("FAKE_FAIL", fail)
			_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
			runWantErr(t, err, "claude plugin "+fail)

			// Options that can't be put back now stay saved.
			t.Setenv("FAKE_FAIL", "")
			data, err := os.ReadFile(h.json)
			if err != nil {
				t.Fatal(err)
			}
			editPut(t, h.json, "{", 0o600)
			h.hookState("claude-plugin", hookBinary, Unavailable, h.json)
			editPut(t, h.json, string(data), 0o600)

			out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
			runWant(t, out, err, "Installed: Claude Code plugin.")
			h.wantClaudeCarried()
		})
	}
}

// The same wherever setup is killed, also when uninstall comes before the next
// setup, and when the old marketplace is there too.
func TestClaudePluginOtherMarketplaceCrash(t *testing.T) {
	for name, prepare := range map[string]func(h itemHome){
		"one": func(h itemHome) { h.claudeTheirs(claudeOurs, strings.NewReplacer()) },
		"both": func(h itemHome) {
			claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"raptorpack": {"source": `+claudeOurs+"},\n  \"rex-extensions\": {\"source\": "+claudeOurs+"}",
				claudeUserScope(claudePluginID), claudeUserScope("rex-sidecar-task-list@rex-extensions"), claudeUserScope(claudeOldSkillEval))
			names := strings.NewReplacer("raptorpack-task-list@raptorpack", "rex-sidecar-task-list@rex-extensions", "raptorpack-skill-eval@raptorpack", claudeOldSkillEval)
			editPut(t, h.json, names.Replace(claudeTheirSettings), 0o600)
		},
	} {
		for _, uninstalls := range []bool{false, true} {
			if name == "both" && uninstalls {
				continue // the same, and slow
			}
			t.Run(fmt.Sprintf("%s, uninstall %t", name, uninstalls), func(t *testing.T) {
				for n, crashed := 1, true; crashed; n++ {
					h := newClaudePluginHome(t)
					prepare(h)
					setup := func() error {
						_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
						return err
					}
					crashed = crashAt(t, n, setup)
					if uninstalls {
						untouched := h.claudeLog() == ""
						if out, err := h.uninstall("", UninstallOptions{Yes: true}); err != nil {
							t.Fatalf("after a crash at %d: %v\n%s", n, err, out)
						}
						h.wantClaudeKnown(`"raptorpack": {`)
						if untouched {
							h.wantClaudeLog() // the plugin is still the user's own
						}
					}
					if err := setup(); err != nil {
						t.Fatalf("after a crash at %d: %v", n, err)
					}
					h.hookState("claude-plugin", hookBinary, Current, "")
					h.wantClaudeCarried()
					if t.Failed() {
						t.Fatalf("after a crash at %d", n)
					}
				}
			})
		}
	}
}

// Claude may keep the real path of the folder.
func TestClaudePluginFolderWithTwoNames(t *testing.T) {
	h := newClaudePluginHome(t)
	h.hookApply("claude-plugin", hookBinary)
	real, err := filepath.EvalSymlinks(h.ClaudePlugins())
	if err != nil {
		t.Fatal(err)
	}
	if real == h.ClaudePlugins() {
		t.Skip("the home folder has only one name here")
	}
	h.edit(filepath.Join(h.Home, ".claude/plugins/known_marketplaces.json"), h.ClaudePlugins(), real)
	h.hookState("claude-plugin", hookBinary, Current, "")
}

func TestClaudePluginInstallsAnotherVersion(t *testing.T) {
	h := newClaudePluginHome(t)
	t.Setenv("FAKE_VERSION", "0.2.1")
	_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, `claude ran without an error, but the RaptorPack plugin 1.2.0 isn't installed, only "0.2.1"`)
	h.hookState("claude-plugin", hookBinary, Outdated, "the RaptorPack plugin 0.2.1 is installed")
}

// The marketplace stays while another plugin comes from it, also one that is in
// a project only.
func TestClaudePluginUninstallKeepsMarketplace(t *testing.T) {
	for entry, name := range map[string]string{
		`"raptorpack-task-list@raptorpack": [{"scope": "user", "version": "1.1.0"}]`:                               "raptorpack-task-list@raptorpack",
		`"raptorpack-task-list@raptorpack": [{"scope": "project", "version": "1.1.0", "projectPath": "/src/app"}]`: "raptorpack-task-list@raptorpack in /src/app (project scope)",
	} {
		h := newClaudePluginHome(t)
		installed := filepath.Join(h.Home, ".claude/plugins/installed_plugins.json")
		claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"other": {}`, entry)
		h.hookState("claude-plugin", hookBinary, Absent, "")
		h.hookApply("claude-plugin", hookBinary)
		h.wantClaudeLog(claudeAdd()...)
		out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
		runWant(t, out, err, "The marketplace raptorpack and its folder "+h.ClaudePlugins()+" stay, since these plugins come from it: "+name+". ",
			"Removed: Claude Code plugin.", "Deleted RaptorPack's settings and state.")
		h.wantClaudeLog("plugin uninstall raptorpack@raptorpack")
		h.wantClaudeFolder(true)
		h.hookState("claude-plugin", hookBinary, Absent, "")
		if data, err := os.ReadFile(installed); err != nil || !strings.Contains(string(data), entry) {
			t.Errorf("installed_plugins.json: %s, %v", data, err)
		}

		// The next setup uses the same marketplace.
		h.hookApply("claude-plugin", hookBinary)
		h.wantClaudeLog("plugin marketplace update raptorpack", "plugin install raptorpack@raptorpack")
	}
}

// Wherever setup stops, the next run finishes, or uninstall takes out what is
// there.
func TestClaudePluginCrash(t *testing.T) {
	for name, prepare := range map[string]func(h itemHome){
		"new": func(itemHome) {},
		"update": func(h itemHome) {
			claudeInstalled(t, filepath.Join(h.Home, ".claude"), "1.1.0")
			record := h.item().record
			record.Programs = append(record.Programs, idClaudePlugin)
			if err := record.save(); err != nil {
				t.Fatal(err)
			}
		},
		"folder only": func(h itemHome) {
			h.hookApply("claude-plugin", hookBinary)
			editPut(t, filepath.Join(h.ClaudePlugins(), "plugins/raptorpack/README.md"), "older", 0o644)
		},
		"rex-extensions": func(h itemHome) {
			claudeOldInstalled(t, filepath.Join(h.Home, ".claude"), claudeOurs, claudeOldPluginID, claudeOldSkillEval)
			editPut(t, h.json, claudeOldSettings, 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			for n := 1; ; n++ {
				h := newClaudePluginHome(t)
				prepare(h)
				setup := func() error {
					_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
					return err
				}
				crashed := crashAt(t, n, setup)
				if err := setup(); err != nil {
					t.Fatalf("after a crash at %d: %v", n, err)
				}
				h.hookState("claude-plugin", hookBinary, Current, "")
				h.wantClaudeFolder(true)
				if name == "rex-extensions" {
					hookWantJSON(t, h.json, claudeNewSettings)
				}
				if t.Failed() {
					t.Fatalf("after a crash at %d", n)
				}
				if !crashed {
					return
				}
				if name == "new" {
					uninstallAfterCrash(t, n)
				}
			}
		})
	}
}

func uninstallAfterCrash(t *testing.T, n int) {
	t.Helper()
	h := newClaudePluginHome(t)
	crashAt(t, n, func() error {
		_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
		return err
	})
	if out, err := h.uninstall("", UninstallOptions{Yes: true}); err != nil {
		t.Fatalf("after a crash at %d: %v\n%s", n, err, out)
	}
	h.wantClaudeFolder(false)
	for _, name := range []string{"known_marketplaces.json", "installed_plugins.json"} {
		if data, _ := os.ReadFile(filepath.Join(h.Home, ".claude/plugins", name)); strings.Contains(string(data), "raptorpack") {
			t.Errorf("after a crash at %d, %s:\n%s", n, name, data)
		}
	}
}

// So does the next uninstall.
func TestClaudePluginUninstallCrash(t *testing.T) {
	for n := 1; ; n++ {
		h := newClaudePluginHome(t)
		h.hookApply("claude-plugin", hookBinary)
		uninstall := func() error {
			_, err := h.uninstall("", UninstallOptions{Yes: true})
			return err
		}
		crashed := crashAt(t, n, uninstall)
		if err := uninstall(); err != nil {
			t.Fatalf("after a crash at %d: %v", n, err)
		}
		h.wantClaudeFolder(false)
		h.hookState("claude-plugin", hookBinary, Absent, "")
		if _, err := os.Stat(h.Installed()); !os.IsNotExist(err) {
			t.Errorf("after a crash at %d, installed.json: %v", n, err)
		}
		if !crashed {
			return
		}
	}
}

// Without claude, uninstall can only forget the plugin.
func TestClaudePluginUninstallWithoutClaude(t *testing.T) {
	h := newClaudePluginHome(t)
	h.hookApply("claude-plugin", hookBinary)
	if err := os.Remove(filepath.Join(os.Getenv("PATH"), "claude")); err != nil {
		t.Fatal(err)
	}
	out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Since claude isn't installed, the RaptorPack plugin stays in Claude Code as it is.\nIts marketplace stays too: "+h.ClaudePlugins()+"\n", "Deleted RaptorPack's settings and state.")
	h.hookState("claude-plugin", hookBinary, Unavailable, "claude isn't installed")
	h.wantClaudeFolder(true)
}

func TestClaudePluginFailedCommand(t *testing.T) {
	h := newClaudePluginHome(t)
	t.Setenv("FAKE_FAIL", "install")
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "Claude Code plugin: claude plugin install raptorpack@raptorpack: exit status 1: Plugin not found in marketplace")
	if !strings.Contains(out, "Not done: Claude Code plugin.") {
		t.Errorf("it printed:\n%s", out)
	}
	h.wantClaudeLog(claudeAdd()...)
	h.hookState("claude-plugin", hookBinary, Absent, "")
	// Uninstall takes the marketplace out.
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "== Claude Code plugin\nRun claude plugin marketplace remove raptorpack\n", "Removed: Claude Code plugin.")
	h.wantClaudeFolder(false)

	// An update that fails leaves the version that is there.
	claudeInstalled(t, filepath.Join(h.Home, ".claude"), "0.2.1")
	t.Setenv("FAKE_FAIL", "update")
	_, err = h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWantErr(t, err, "claude plugin update raptorpack@raptorpack: exit status 1")
	h.hookState("claude-plugin", hookBinary, Outdated, "the RaptorPack plugin 0.2.1 is installed")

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

// Setup and uninstall in a shell with another Claude folder change nothing there, and
// keep what the first one needs.
func TestClaudePluginInAnotherFolder(t *testing.T) {
	const earlier = `"raptorpack": {"source": ` + claudeOurs + `}`
	for _, moved := range []bool{false, true} { // whether setup's shell sets the folder
		h := newClaudePluginHome(t)
		folders := map[bool]string{false: "", true: filepath.Join(h.Home, "work")}
		names := map[bool]string{false: filepath.Join(h.Home, ".claude"), true: folders[true]}
		fix := map[bool]string{false: "unset CLAUDE_CONFIG_DIR", true: "set CLAUDE_CONFIG_DIR=" + folders[true]}[moved]
		claudeFilesPut(t, names[moved], earlier, claudeUserScope(claudePluginID))
		claudeFilesPut(t, names[!moved], `"raptorpack": {"source": {"source": "github", "repo": "evgeny-golubev/rex-extensions"}}`, claudeUserScope(claudePluginID))
		t.Setenv("CLAUDE_CONFIG_DIR", folders[moved])
		h.hookApply("claude-plugin", hookBinary)
		_ = os.Remove(filepath.Join(h.Home, "claude.log"))
		before := h.snapshot()

		t.Setenv("CLAUDE_CONFIG_DIR", folders[!moved])
		why := "RaptorPack's plugins are in " + names[moved] + ", but Claude Code's folder in this shell is " + names[!moved] + ". To change them, " + fix
		h.hookState("claude-plugin", hookBinary, Unavailable, why)
		_, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
		runWantErr(t, err, "Claude Code plugin can't be changed and stays as it is: "+why)
		out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
		runWant(t, out, nil, "Claude Code plugin can't be removed: "+why)
		runWantErr(t, err, "still installed: Claude Code plugin")
		h.wantClaudeLog()
		h.wantClaudeFolder(true)
		h.wantSnapshot(before)

		t.Setenv("CLAUDE_CONFIG_DIR", folders[moved])
		out, err = h.uninstall("", UninstallOptions{Yes: true})
		runWant(t, out, err, "Removed: Claude Code plugin.")
		h.wantClaudeFolder(false)
		h.wantThere(false, h.Installed())
		known, err := os.ReadFile(filepath.Join(names[moved], "plugins/known_marketplaces.json"))
		if err != nil || !strings.Contains(string(known), earlier) {
			t.Errorf("known_marketplaces.json: %s, %v", known, err)
		}
	}
}

// Another plugin still needs the marketplace that uninstall left.
func TestClaudePluginMarketplaceOfAnotherFolder(t *testing.T) {
	h := newClaudePluginHome(t)
	claudeFilesPut(t, filepath.Join(h.Home, ".claude"), `"other": {}`, claudeUserScope("raptorpack-task-list@raptorpack"))
	h.hookApply("claude-plugin", hookBinary)
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Claude Code plugin.")
	h.wantClaudeFolder(true)

	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(h.Home, "work"))
	h.hookState("claude-plugin", hookBinary, Unavailable, "unset CLAUDE_CONFIG_DIR")
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "since Claude Code may still get plugins from it.", "\n  "+h.Installed()+"\n")
	// So does the next one, from what is still in the list.
	h.hookState("claude-plugin", hookBinary, Unavailable, "unset CLAUDE_CONFIG_DIR")
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "since Claude Code may still get plugins from it.")
	h.wantClaudeFolder(true)

	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := claudeRun([]string{"plugin", "marketplace", "remove", "raptorpack"}); err != nil {
		t.Fatal(err)
	}
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Deleted RaptorPack's settings and state.")
	h.wantThere(false, h.State)
}

func TestClaudePluginFiles(t *testing.T) {
	h := newClaudePluginHome(t)
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	claudeInstalled(t, moved, claudePluginVersion)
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

func TestClaudePluginOptionsLeftover(t *testing.T) {
	h := newClaudePluginHome(t)
	h.claudeTheirs(claudeOurs, strings.NewReplacer())
	leftover := filepath.Join(filepath.Dir(h.json), ".settings.json.123.tmp")
	editPut(t, leftover, claudeTheirSettings, 0o600)
	out, err := h.setup("", SetupOptions{Yes: true, Only: onlyClaudePlugin})
	runWant(t, out, err, "Installed: Claude Code plugin.")
	h.wantThere(false, leftover)
	h.wantClaudeCarried()
}
