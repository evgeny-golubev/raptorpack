package setup

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"regexp"

	"github.com/evgeny-golubev/raptorpack/assets"
)

var openCode1 = regexp.MustCompile(`(^|[ v])[01]\.\d+\.\d+`)

func piPlugin(env Env) Item {
	return agentItem(env, Item{
		ID: idPiPlugin, Title: "Pi extension", program: "pi",
		Note:        "Type `/reload` in each Pi that runs, or restart it.",
		unavailable: func() string { return notInstalled(env, "pi") },
	}, "PI_CODING_AGENT_DIR", ".pi/agent", plugin(env, "extensions/raptorpack.ts", assets.PiPlugin))
}

func openCodePlugin(env Env) Item {
	return agentItem(env, Item{
		ID: idOpenCodePlugin, Title: "OpenCode plugin", program: "opencode",
		Note:        "Restart each OpenCode that runs.",
		unavailable: func() string { return openCodeUnavailable(env) },
	}, "XDG_CONFIG_HOME", ".config", plugin(env, "opencode/plugins/raptorpack.ts", assets.OpenCodePlugin))
}

func plugin(env Env, path string, code []byte) change {
	return wholeFile(path, bytes.Replace(code, []byte(`"RAPTORPACK_BINARY"`), []byte(jsonKey(env.Binary)), 1))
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
