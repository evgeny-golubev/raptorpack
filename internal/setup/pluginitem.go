package setup

import (
	"path/filepath"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/config"
)

func changesPlugin(env Env) Item {
	return Item{ID: idChangesPlugin, Title: "Changes plugin", plugin: "changes", settings: env.Paths.Settings()}
}

func tasksPlugin(env Env) Item {
	return Item{
		ID: idTasksPlugin, Title: "Tasks plugin", plugin: "tasks", settings: env.Paths.Settings(),
		Note: "Sign in to Google Tasks with `raptorpack plugin-run tasks login`. Without a Google client from 1.x, store yours first with `raptorpack plugin-run tasks import-client <file>`.",
	}
}

func remindersPlugin(env Env) Item {
	return Item{
		ID: idRemindersPlugin, Title: "Reminders plugin", plugin: "reminders", settings: env.Paths.Settings(),
		Note: "Open the Reminders tab in a sidecar, and allow access to Reminders when macOS asks.",
	}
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
	_, err := config.SetPlugin(it.settings, it.plugin, true)
	return err
}

// settingsWritable follows links, as config.Set does.
func (it Item) settingsWritable() error {
	f := File{Path: it.settings}
	if target, err := filepath.EvalSymlinks(it.settings); err == nil {
		f.Path, f.Exists = target, true
	}
	return f.writable()
}
