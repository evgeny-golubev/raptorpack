package paths

import (
	"os"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func checkPaths(t *testing.T, config, state string, moved bool) {
	t.Helper()
	p, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if p.Moved() != moved {
		t.Errorf("moved: %t", !moved)
	}
	home := os.Getenv("HOME")
	for _, tt := range []struct{ name, got, want string }{
		{"Settings", p.Settings(), config + "/config.toml"},
		{"Plugin", p.Plugin("tasks"), config + "/plugins/tasks"},
		{"RexPlugin", p.RexPlugin(), home + "/.config/rex/raptorpack.lua"},
		{"LuaPlugin", p.LuaPlugin(), home + "/.config/rex/extensions/raptorpack"},
		{"RexInit", p.RexInit(), home + "/.config/rex/init.lua"},
		{"Installed", p.Installed(), state + "/installed.json"},
		{"Socket", p.Socket(), state + "/daemon.sock"},
		{"Lock", p.Lock(), state + "/daemon.lock"},
		{"Log", p.Log(), state + "/raptorpack.log"},
		{"Database", p.Database(), state + "/raptorpack.db"},
		{"UI", p.UI(), state + "/ui.json"},
		{"Snap", p.Snap(), state + "/snap"},
		{"SnapBin", p.SnapBin(), state + "/snap/bin"},
		{"HubAnswer", p.HubAnswer("7"), state + "/hub/7.md"},
		{"HubErr", p.HubErr("7"), state + "/hub/7.err"},
		{"ClaudePlugins", p.ClaudePlugins(), state + "/claude-plugins"},
		{"Transcripts", p.Transcripts("cursor"), state + "/transcripts/cursor"},
		{"PluginData", p.PluginData("tasks"), state + "/plugins/tasks"},
		{"ClaudeStatusline", p.ClaudeStatusline(), home + "/.claude/state/statusline"},
		{"AgyStatusline", p.AgyStatusline(), home + "/.gemini/antigravity-cli/state/statusline"},
	} {
		if tt.got != tt.want {
			t.Errorf("%s is %s, want %s", tt.name, tt.got, tt.want)
		}
	}
}

func TestDefault(t *testing.T) {
	testenv.Isolate(t)
	t.Setenv("RAPTORPACK_HOME", "")
	home := os.Getenv("HOME")
	checkPaths(t, home+"/.config/raptorpack", home+"/.local/state/raptorpack", false)
}

func TestRaptorpackHome(t *testing.T) {
	testenv.Isolate(t)
	own := os.Getenv("RAPTORPACK_HOME")
	checkPaths(t, own+"/config", own+"/state", true)
}

func TestRelativeRaptorpackHome(t *testing.T) {
	testenv.Isolate(t)
	t.Setenv("RAPTORPACK_HOME", "trial")
	if _, err := New(); err == nil {
		t.Error("a relative RAPTORPACK_HOME was accepted")
	}
}

func TestClaudeStatuslineInAMovedFolder(t *testing.T) {
	testenv.Isolate(t)
	p, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for config, want := range map[string]string{
		"/moved":      "/moved/state/statusline",
		"some/folder": p.Home + "/.claude/state/statusline",
	} {
		t.Setenv("CLAUDE_CONFIG_DIR", config)
		if got := p.ClaudeStatusline(); got != want {
			t.Errorf("with %q it is %s, want %s", config, got, want)
		}
	}
}
