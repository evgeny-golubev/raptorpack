package setup

import (
	"path/filepath"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/config"
)

func changesPlugin(env Env) Item {
	return Item{ID: idChangesPlugin, Title: "Changes plugin", plugin: "changes", settings: env.Paths.Settings()}
}

// pluginState reads the settings each time, since the user may also turn the
// plugin on or off there.
func (it Item) pluginState() (State, string) {
	c, err := config.Load(it.settings)
	switch {
	case err != nil:
		return Unavailable, err.Error()
	case slices.Contains(c.Plugins, it.plugin):
		return Current, ""
	}
	return Absent, ""
}

func (it Item) pluginTurnOn() error {
	c, err := config.Load(it.settings)
	if err != nil || slices.Contains(c.Plugins, it.plugin) {
		return err
	}
	return config.Set(it.settings, "plugins", append([]string(c.Plugins), it.plugin))
}

// settingsWritable follows links, as config.Set does.
func (it Item) settingsWritable() error {
	f := File{Path: it.settings}
	if target, err := filepath.EvalSymlinks(it.settings); err == nil {
		f.Path, f.Exists = target, true
	}
	return f.writable()
}
