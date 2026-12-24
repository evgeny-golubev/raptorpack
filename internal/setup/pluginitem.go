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
		Note: "The Tasks plugin comes back in a later update of RaptorPack 2.5. Until then this only turns it on in the settings.",
	}
}

func remindersPlugin(env Env) Item {
	return Item{
		ID: idRemindersPlugin, Title: "Reminders plugin", plugin: "reminders", settings: env.Paths.Settings(),
		Note: "The Reminders plugin comes back in a later update of RaptorPack 2.5. Until then this only turns it on in the settings.",
	}
}

// withFiles tells whether a plugin item changes files too, or did.
func (it Item) withFiles() bool {
	return len(it.changes) > 0 || it.unavailable != nil || it.recorded()
}

// pluginState reads the settings each time, since the user may also turn the
// plugin on or off there.
func (it Item) pluginState() (State, string) {
	on, err := it.pluginOn()
	switch {
	case err != nil:
		return Unavailable, err.Error()
	case !it.withFiles() && on:
		return Current, ""
	case !it.withFiles():
		return Absent, ""
	}
	state, reason := it.filesState()
	switch {
	case state == Unavailable || state == Edited:
		return state, reason
	case !on:
		return Absent, "" // as the user turned it off, also when the 1.x line stays off
	case state == Current || state == Absent && len(it.changes) == 0:
		return Current, ""
	case state == Absent:
		return Outdated, it.changes[0].path + " still loads 1.x"
	}
	return state, reason
}

func (it Item) pluginOn() (bool, error) {
	c, err := config.Load(it.settings)
	if err != nil {
		return false, err
	}
	return slices.Contains(c.Plugins, it.plugin), nil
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
