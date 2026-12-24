// Package paths knows where every file is.
package paths

import (
	"fmt"
	"os"
	"path/filepath"
)

type Paths struct {
	Home   string
	Config string
	State  string
}

// New reads $HOME and $RAPTORPACK_HOME, which moves Config and State only.
func New() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	p := Paths{
		Home:   home,
		Config: filepath.Join(home, ".config", "raptorpack"),
		State:  filepath.Join(home, ".local", "state", "raptorpack"),
	}
	if own := os.Getenv("RAPTORPACK_HOME"); own != "" {
		if !filepath.IsAbs(own) {
			return Paths{}, fmt.Errorf("RAPTORPACK_HOME must be a full path, not %q", own)
		}
		p.Config = filepath.Join(own, "config")
		p.State = filepath.Join(own, "state")
	}
	return p, nil
}

// Moved tells whether $RAPTORPACK_HOME moved our own folders, as for a trial.
func (p Paths) Moved() bool { return p.State != filepath.Join(p.Home, ".local", "state", "raptorpack") }

func (p Paths) Settings() string          { return filepath.Join(p.Config, "config.toml") }
func (p Paths) Plugins() string           { return filepath.Join(p.Config, "plugins") }
func (p Paths) Plugin(name string) string { return filepath.Join(p.Plugins(), name) }

// RexPlugin is the file of 2.0, and LuaPlugin the folder since 2.5.
func (p Paths) RexPlugin() string { return filepath.Join(p.Home, ".config", "rex", "raptorpack.lua") }
func (p Paths) LuaPlugin() string {
	return filepath.Join(p.Home, ".config", "rex", "extensions", "raptorpack")
}
func (p Paths) RexInit() string { return filepath.Join(p.Home, ".config", "rex", "init.lua") }

func (p Paths) Installed() string { return filepath.Join(p.State, "installed.json") }
func (p Paths) Socket() string    { return filepath.Join(p.State, "daemon.sock") }
func (p Paths) Lock() string      { return filepath.Join(p.State, "daemon.lock") }
func (p Paths) Log() string       { return filepath.Join(p.State, "raptorpack.log") }
func (p Paths) Database() string  { return filepath.Join(p.State, "raptorpack.db") }
func (p Paths) UI() string        { return filepath.Join(p.State, "ui.json") }

func (p Paths) Snap() string    { return filepath.Join(p.State, "snap") }
func (p Paths) SnapBin() string { return filepath.Join(p.Snap(), "bin") }

func (p Paths) Hub() string                { return filepath.Join(p.State, "hub") }
func (p Paths) HubAnswer(id string) string { return filepath.Join(p.Hub(), id+".md") }
func (p Paths) HubErr(id string) string    { return filepath.Join(p.Hub(), id+".err") }

// ClaudePlugins is the marketplace that Claude Code gets our plugins from.
func (p Paths) ClaudePlugins() string { return filepath.Join(p.State, "claude-plugins") }

func (p Paths) Transcripts(agent string) string { return filepath.Join(p.State, "transcripts", agent) }
func (p Paths) PluginData(name string) string   { return filepath.Join(p.State, "plugins", name) }

// ClaudeStatusline is in $CLAUDE_CONFIG_DIR when Claude's own folder is moved.
func (p Paths) ClaudeStatusline() string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(p.Home, ".claude")
	}
	return filepath.Join(dir, "state", "statusline")
}

func (p Paths) AgyStatusline() string {
	return filepath.Join(p.Home, ".gemini", "antigravity-cli", "state", "statusline")
}
