package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"

	"github.com/evgeny-golubev/raptorpack/assets"
)

var openCode1 = regexp.MustCompile(`(^|[ v])[01]\.\d+\.\d+`)

func piPlugin(env Env) Item {
	return pluginItem(env, Item{
		ID: "hooks-pi", Title: "Pi extension",
		Note:        "Type `/reload` in each Pi that runs, or restart it.",
		unavailable: func() string { return notInstalled(env, "pi") },
	}, "PI_CODING_AGENT_DIR", ".pi/agent", "extensions/raptorpack.ts", assets.PiPlugin)
}

func openCodePlugin(env Env) Item {
	return pluginItem(env, Item{
		ID: "hooks-opencode", Title: "OpenCode plugin",
		Note:        "Restart each OpenCode that runs.",
		unavailable: func() string { return openCodeUnavailable(env) },
	}, "XDG_CONFIG_HOME", ".config", "opencode/plugins/raptorpack.ts", assets.OpenCodePlugin)
}

// pluginItem installs the plugin in the agent's folder, which the variable moves.
func pluginItem(env Env, it Item, variable, folder, file string, plugin []byte) Item {
	dir := filepath.Join(env.Paths.Home, folder)
	if moved := env.Getenv(variable); moved != "" {
		if !filepath.IsAbs(moved) {
			it.unavailable = func() string { return fmt.Sprintf("$%s must be a full path, not %q", variable, moved) }
			return it
		}
		dir = moved
	}
	binary, err := json.Marshal(env.Binary)
	if err != nil {
		it.unavailable = err.Error
		return it
	}
	it.changes = []change{wholeFile(filepath.Join(dir, file),
		bytes.Replace(plugin, []byte(`"RAPTORPACK_BINARY"`), binary, 1))}
	return it
}

// openCodeUnavailable refuses OpenCode 2: it has another plugin API, and runs
// plugins in one server for all panes, where $REX_BLOCK isn't the agent's.
func openCodeUnavailable(env Env) string {
	out, err := env.Version("opencode")
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "opencode isn't installed"
	case err != nil:
		return err.Error()
	case !openCode1.MatchString(out):
		return fmt.Sprintf("the plugin needs OpenCode 1, and `opencode --version` printed %q", out)
	}
	return ""
}
