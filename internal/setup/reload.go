package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/version"
)

// rexPluginName is the name that the Lua plugin registers with Rex.
const rexPluginName = "raptorpack"

// pluginLoaded is the file in the state folder in which the plugin saves its
// version when it starts.
const pluginLoaded = "plugin.loaded"

const reloadRex = "Run `rex config reload`."

// reloadTimeout is long, since Rex runs all of the user's init.lua.
const reloadTimeout = 30 * time.Second

// rexReload makes Rex run what a setup, update or uninstall wrote.
type rexReload struct {
	env  Env
	init []byte // init.lua before the writes
}

func newRexReload(env Env) *rexReload {
	r := &rexReload{env: env}
	r.init = r.readInit()
	return r
}

func (r *rexReload) readInit() []byte {
	data, _ := os.ReadFile(r.env.Paths.RexInit()) // a missing one is empty, and the items report the rest
	return data
}

// reload comes after all the writes of the jobs. It reads init.lua again when
// that changed, and else restarts the plugin when only its files changed or
// when Rex still runs another version of it.
func (d dialog) reload(jobs []job) error {
	r := d.rex
	if r == nil {
		return nil
	}
	config := !bytes.Equal(r.init, r.readInit())
	plugin := slices.ContainsFunc(jobs, func(j job) bool {
		return j.item.ID == idRexPlugin && slices.ContainsFunc(j.plan, func(s step) bool { return s.changed })
	})
	if d.removing {
		config = config || plugin // a plugin without files can't restart
	} else if !config && !plugin {
		var err error
		if plugin, err = r.pluginIsOld(); err != nil {
			return err
		}
	}
	if !config && !plugin {
		return nil
	}
	if r.env.Paths.Moved() {
		d.say("\n%s\n", reloadRex)
		return nil
	}
	if !d.removing {
		if err := r.writeSnapBin(); err != nil {
			return err
		}
	}

	c, err := r.dial()
	if err != nil {
		d.say("\nRex Server doesn't answer: %v\n%s\n", err, reloadRex)
		return nil
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), reloadTimeout)
	defer cancel()
	if !config {
		err = c.PluginRestart(ctx, rexPluginName)
		refusal, ok := errors.AsType[*rex.Error](err)
		config = ok && refusal.Code == rex.CodePluginNotFound // Rex hasn't read our block yet
	}
	if config {
		err = c.ConfigReload(ctx)
	}
	if err != nil {
		return fmt.Errorf("everything is written, but Rex didn't load it: %w. Correct that, then run `rex config reload`", err)
	}
	if config {
		d.say("\nRex has read its configuration again.\n")
	} else {
		d.say("\nRex has restarted RaptorPack's plugin.\n")
	}
	return nil
}

// pluginIsOld tells whether the installed plugin's last start was in another
// version, or whether it never started.
func (r *rexReload) pluginIsOld() (bool, error) {
	items, err := withRecord(r.env.Paths, []Item{rexPlugin(r.env)})
	if err != nil {
		return false, err
	}
	if state, _ := items[0].State(); state != Current {
		return false, nil
	}
	loaded, _ := os.ReadFile(filepath.Join(r.env.Paths.State, pluginLoaded))
	return string(loaded) != version.Version, nil
}

// writeSnapBin tells the plugin where the binary is, before a daemon does.
func (r *rexReload) writeSnapBin() error {
	if err := os.MkdirAll(r.env.Paths.Snap(), 0o700); err != nil {
		return err
	}
	return files.Replace(r.env.Paths.SnapBin(), []byte(r.env.bin()))
}

func (r *rexReload) dial() (*rex.Client, error) {
	socket, err := rex.Endpoint(r.env.Getenv, r.env.Paths.Home)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), doctorTimeout)
	defer cancel()
	return rex.Dial(ctx, socket)
}
