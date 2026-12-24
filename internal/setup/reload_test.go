package setup

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/version"
)

const (
	configReload  = "server.config_reload"
	pluginRestart = "server.plugin_restart"
)

var onlyRex = SetupOptions{Yes: true, Only: []string{"rex-plugin"}}

// reloadHome is a home with init.lua and a Rex Server that runs the plugin.
type reloadHome struct {
	itemHome
	rex  *rextest.Server
	seen int
}

func newReloadHome(t *testing.T) *reloadHome {
	t.Helper()
	h := &reloadHome{itemHome: newItemHome(t), rex: doctorRex(t)}
	editPut(t, h.init, "theirs()\n", 0o644)
	h.rex.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 1})
	return h
}

// wantCalls checks the reloads and restarts since the last check.
func (h *reloadHome) wantCalls(want ...string) {
	h.t.Helper()
	var got []string
	for _, c := range h.rex.Calls(configReload, pluginRestart) {
		got = append(got, c.Method)
	}
	if !slices.Equal(got[h.seen:], want) {
		h.t.Errorf("Rex got %q, want %q", got[h.seen:], want)
	}
	h.seen = len(got)
}

// loaded writes what the plugin of that version writes when it starts.
func (h *reloadHome) loaded(v string) {
	h.t.Helper()
	editPut(h.t, filepath.Join(h.State, "plugin.loaded"), v, 0o600)
}

func (h *reloadHome) installed() {
	h.t.Helper()
	out, err := h.setup("", onlyRex)
	runWant(h.t, out, err, "Installed: Rex plugin.\n")
	h.wantCalls(configReload)
	h.loaded(version.Version)
}

func TestReloadAfterSetupAndUninstall(t *testing.T) {
	h := newReloadHome(t)
	out, err := h.setup("", SetupOptions{DryRun: true})
	runWant(t, out, err, "Nothing was changed.")
	out, err = h.setup("n\n", SetupOptions{Only: onlyRex.Only})
	runWant(t, out, err, "It stays as it is.")
	h.wantCalls()

	atCall := false
	h.rex.BeforeAnswer(configReload, func() {
		atCall = true
		h.rexState(Current)
		editWant(t, h.init, "theirs()\n"+rexBlock, 0o644)
		editWant(t, h.SnapBin(), hookBinary, 0o600)
	})
	out, err = h.setup("", onlyRex)
	runWant(t, out, err, "Installed: Rex plugin.\n", "\nRex has read its configuration again.\n")
	if !atCall || strings.Contains(out, reloadRex) {
		t.Errorf("reloaded: %v\n%s", atCall, out)
	}
	h.wantCalls(configReload)

	h.loaded(version.Version)
	out, err = h.setup("", onlyRex)
	runWant(t, out, err, "Nothing to change.")
	h.wantCalls()

	atCall = false
	h.rex.BeforeAnswer(configReload, func() {
		atCall = true
		editWant(t, h.init, "theirs()\n", 0o644)
		if _, err := os.Lstat(h.LuaPlugin()); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", h.LuaPlugin(), err)
		}
		// The plugin's last write, which the purge must still find.
		editPut(t, filepath.Join(h.State, "resume.done"), "", 0o600)
	})
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "Removed: Rex plugin.\n\nRex has read its configuration again.\n\nDeleted RaptorPack's settings and state.")
	if !atCall || strings.Contains(out, reloadRex) {
		t.Errorf("reloaded: %v\n%s", atCall, out)
	}
	h.wantCalls(configReload)
	if _, err := os.Lstat(filepath.Join(h.State, "resume.done")); !os.IsNotExist(err) {
		t.Errorf("the purge came before the reload: %v", err)
	}

	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "No item is installed.")
	h.wantCalls()
}

// When setup is stopped and Rex loads the plugin then, it has to find this binary.
func TestSnapBinBeforeThePlugin(t *testing.T) {
	h := newReloadHome(t)
	crashed := crashAt(t, 1, func() error {
		_, err := h.setup("", onlyRex)
		return err
	})
	if !crashed {
		t.Fatal("setup wrote nothing")
	}
	editWant(t, h.SnapBin(), hookBinary, 0o600)
}

func TestReloadOnlyLuaFiles(t *testing.T) {
	h := newReloadHome(t)
	h.installed()
	setVersion(t, "9.9.9")
	atCall := false
	h.rex.BeforeAnswer(configReload, func() {
		atCall = true
		h.rexState(Current)
		editWant(t, filepath.Join(h.LuaPlugin(), "version.lua"), "return \"9.9.9\"\n", 0o644)
	})
	out, err := h.setup("", onlyRex)
	runWant(t, out, err, "Installed: Rex plugin.\n", "\nRex has read its configuration again.\n")
	if !atCall {
		t.Error("Rex wasn't told")
	}
	h.wantCalls(configReload)
}

func TestReloadAnOldPlugin(t *testing.T) {
	h := newReloadHome(t)
	h.installed()
	hookStub(t, "codex", "codex-cli 0.177.4", "0")
	// A restarted plugin looks for this binary there.
	atCall := false
	h.rex.BeforeAnswer(pluginRestart, func() {
		atCall = true
		editWant(t, h.SnapBin(), hookBinary, 0o600)
	})
	for _, only := range []string{"rex-plugin", "hooks-codex"} {
		h.loaded("1.0.0")
		editPut(t, h.SnapBin(), "/old/raptorpack", 0o600)
		out, err := h.setup("", SetupOptions{Yes: true, Only: []string{only}})
		runWant(t, out, err, "\nRex has read its configuration again.\n")
		h.wantCalls(pluginRestart, configReload)
	}
	if got := string(h.rex.Calls(pluginRestart)[0].Payload); !atCall || got != `{"name":"raptorpack"}` {
		t.Errorf("restarted %s", got)
	}

	// Rex never read our block, such as after a reload that failed.
	h.rex.SetPlugins()
	out, err := h.setup("", onlyRex)
	runWant(t, out, err, "Nothing to change.", "\nRex has read its configuration again.\n")
	h.wantCalls(pluginRestart, configReload)

	out, err = h.setup("", SetupOptions{DryRun: true, Only: onlyRex.Only})
	runWant(t, out, err, "Nothing to change.")
	editPut(t, h.lua, "-- mine\n", 0o644)
	out, err = h.setup("", onlyRex)
	runWant(t, out, err, "Rex plugin was edited, so it's left alone")
	h.wantCalls()
}

// A daemon of another version is replaced after the writes and before Rex loads
// the plugin, which couldn't use it. Without the plugin it stays.
func TestSetupReplacesTheDaemon(t *testing.T) {
	h := newReloadHome(t)
	hookStub(t, "codex", "codex-cli 0.177.4", "0")
	replaced := 0
	var fail error
	setup := func(yes bool, answers string, only ...string) (string, error) {
		return h.setup(answers, SetupOptions{Yes: yes, Only: only, ReplaceDaemon: func() (bool, error) {
			replaced++
			h.rexState(Current)
			h.wantCalls()
			return true, fail
		}})
	}
	const text = "Replaced the daemon, and Hub agents keep running.\n"
	want := func(times int) {
		t.Helper()
		if replaced != times {
			t.Errorf("ReplaceDaemon ran %d times, want %d", replaced, times)
		}
		replaced = 0
	}

	out, err := setup(true, "", "hooks-codex")
	runWant(t, out, err, "Installed: Codex hooks.")
	out, err = setup(false, "n\n", "rex-plugin")
	runWant(t, out, err, "It stays as it is.")
	want(0)
	h.wantCalls()

	out, err = setup(true, "", "rex-plugin")
	runWant(t, out, err, "Installed: Rex plugin.\n\n"+text+"\nRex has read its configuration again.\n")
	want(1)
	h.wantCalls(configReload)

	h.loaded("1.0.0")
	fail = errors.New("it doesn't stop")
	_, err = setup(true, "", "rex-plugin")
	runWantErr(t, err, "the daemon: it doesn't stop")
	want(1)
	h.wantCalls(pluginRestart, configReload)
}

// The switch is done and the plugin only half there: Rex would run neither.
func TestReloadNotForHalfAPluginAfterTheSwitch(t *testing.T) {
	h := newReloadHome(t)
	h.putV1()
	flow := "require(\"extensions.rex-flow\")\n"
	editPut(t, h.init, flow, 0o644)
	before := crashPoint
	t.Cleanup(func() { crashPoint = before })
	crashPoint = func() {
		if _, err := os.Lstat(h.lua); err == nil {
			_ = os.Chmod(h.LuaPlugin(), 0o500)
		}
	}
	o := SetupOptions{Yes: true, Only: switchAndRex}
	out, err := h.setup("", o)
	crashPoint = before
	_ = os.Chmod(h.LuaPlugin(), 0o755)
	runWantErr(t, err, "permission denied")
	runWant(t, out, nil, "Installed: Switch from 1.x.", "Not done: Rex plugin.")
	editWant(t, h.init, switchMarker+flow, 0o644)
	h.wantCalls()

	out, err = h.setup("", o)
	runWant(t, out, err, "Installed: Rex plugin.")
	h.wantCalls(configReload)
}

func TestReloadNotForOtherItems(t *testing.T) {
	h := newReloadHome(t)
	hookStub(t, "codex", "codex-cli 0.177.4", "0")
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"hooks-codex"}})
	runWant(t, out, err, "Installed: Codex hooks.")
	out, err = h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Codex hooks.")
	h.wantCalls()
	if _, err := os.Lstat(h.Snap()); !os.IsNotExist(err) {
		t.Errorf("%s: %v", h.Snap(), err)
	}
}

func TestReloadNotInATrial(t *testing.T) {
	_, trial := newTrial(t)
	server := doctorRex(t)
	out, err := trial.setup("", SetupOptions{Yes: true})
	runWant(t, out, err, "Installed: ")
	out, err = trial.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: ")
	if calls := server.Calls(configReload, pluginRestart); len(calls) > 0 || strings.Contains(out, reloadRex) {
		t.Errorf("a trial made %v\n%s", calls, out)
	}
}

func TestReloadWithoutAServer(t *testing.T) {
	h := newItemHome(t)
	out, err := h.setup("", onlyRex)
	runWant(t, out, err, "Installed: Rex plugin.\n", "\nRex Server doesn't answer: ", "\n"+reloadRex+"\n")
	editWant(t, h.SnapBin(), hookBinary, 0o600)
	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWant(t, out, err, "\n"+reloadRex+"\n", "Deleted RaptorPack's settings and state.")
}

func TestReloadFails(t *testing.T) {
	h := newReloadHome(t)
	h.rex.FailReload("init.lua:1: theirs is nil")
	out, err := h.setup("", onlyRex)
	runWantErr(t, err, "Rex's configuration has errors: init.lua:1: theirs is nil. Correct that, then run `rex config reload`")
	runWant(t, out, nil, "Installed: Rex plugin.\n")
	h.rexState(Current)
	h.wantCalls(configReload)

	h.loaded("1.0.0")
	h.rex.Refuse(pluginRestart, "", "busy")
	_, err = h.setup("", onlyRex)
	runWantErr(t, err, "Rex didn't load it: ")
	h.wantCalls(pluginRestart)

	out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
	runWantErr(t, err, "theirs is nil")
	runWantErr(t, err, "the settings and the state are kept, so run `raptorpack uninstall --purge` after that")
	runWant(t, out, nil, "Removed: Rex plugin.\n")
	editWant(t, h.init, "theirs()\n", 0o644)
	editWant(t, filepath.Join(h.State, "plugin.loaded"), "1.0.0", 0o600)
	h.wantCalls(configReload)
}

// The plugin that is installed runs, although a later item failed. One that is
// only half there doesn't.
func TestReloadAfterAFailedItem(t *testing.T) {
	o := SetupOptions{Yes: true, Only: []string{"rex-plugin", "hooks-codex"}}
	for name, c := range map[string]struct {
		folder   func(h *reloadHome) string
		when     func(h *reloadHome) bool // the folder can't be written from then on
		notDone  string
		atOnce   []string
		nextTime []string
	}{
		"the plugin": {
			folder: func(h *reloadHome) string { return h.LuaPlugin() },
			when: func(h *reloadHome) bool {
				_, err := os.Lstat(h.lua)
				return err == nil
			},
			notDone: "Not done: Rex plugin, Codex hooks.", nextTime: []string{configReload},
		},
		"another": {
			folder: func(h *reloadHome) string { return filepath.Join(h.Home, ".codex") },
			when: func(h *reloadHome) bool {
				data, _ := os.ReadFile(h.init)
				return strings.Contains(string(data), blockBegin)
			},
			notDone: "Not done: Codex hooks.", atOnce: []string{configReload},
			nextTime: []string{pluginRestart, configReload}, // the fake plugin wrote no plugin.loaded
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReloadHome(t)
			hookStub(t, "codex", "codex-cli 0.177.4", "0")
			editPut(t, filepath.Join(h.Home, ".codex", "hooks.json"), "{}", 0o644)
			mode := func(to os.FileMode) {
				if err := os.Chmod(c.folder(h), to); err != nil {
					t.Error(err)
				}
			}
			before := crashPoint
			t.Cleanup(func() { crashPoint = before })
			crashPoint = func() {
				if c.when(h) {
					mode(0o500)
				}
			}
			out, err := h.setup("", o)
			crashPoint = before
			mode(0o755)
			runWantErr(t, err, "permission denied")
			runWant(t, out, nil, c.notDone)
			h.wantCalls(c.atOnce...)

			out, err = h.setup("", o)
			runWant(t, out, err, "Installed: ")
			h.wantCalls(c.nextTime...)
		})
	}
}
