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

// stopV1Pond matches the crab watcher that the 1.x pond starts on each config
// load, and the sh loop around it.
const stopV1Pond = `pkill -f '/rex --autostart=false do --all .*/\.config/rex/extensions/rex-crab-pond/watcher\.lua$'`

const pondNote = "After `rex config reload`, the crab watcher of 1.x keeps running until Rex Server restarts. " +
	"To stop it now, run `" + stopV1Pond + "`. Crab panes of 1.x that are open stay until you close them."

// pondPlugin also comments out the line of init.lua that loads the 1.x pond, as
// a recorded change, so that uninstall puts it back.
func pondPlugin(env Env) Item {
	it := Item{ID: idPondPlugin, Title: "Pond plugin", plugin: "pond", settings: env.Paths.Settings()}
	path := env.Paths.RexInit()
	// State and Plan read the file again, and report the error.
	init, _ := ReadFile(env.Paths.Home, path)
	found := familyPond.scan(init.Data)
	if len(found.bare)+len(found.others)+found.marked == 0 {
		return it
	}
	it.changes, it.unavailable = familyPond.offChange(path, init.Data, found)
	if it.changes != nil {
		it.Note = pondNote
	}
	return it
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
