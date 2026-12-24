package cli

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestSetupAndUninstall(t *testing.T) {
	testenv.Home(t)
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = null.Close() })
	run := func(code int, stdout, stderr string, args ...string) {
		t.Helper()
		var out, errs strings.Builder
		if got := Main(args, null, &out, &errs); got != code {
			t.Errorf("%q: exit code %d, want %d", args, got, code)
		}
		check(t, "stdout", out.String(), stdout)
		check(t, "stderr", errs.String(), stderr)
	}
	plugin := filepath.Join(os.Getenv("HOME"), ".config", "rex", "extensions", "raptorpack", "init.lua")
	exists := func(want bool) {
		t.Helper()
		if _, err := os.Stat(plugin); (err == nil) != want {
			t.Errorf("%s: %v", plugin, err)
		}
	}

	run(2, "", "use --yes to go on without questions, or --dry-run", "setup")
	run(2, "", "use --yes", "uninstall", "--purge")
	run(2, "", "Usage: raptorpack setup", "setup", "--yes", "more")
	run(2, "", `unknown item "", the items are rex-plugin`, "setup", "--yes", "--only", "")
	run(2, "", "raptorpack setup: --dev needs the RaptorPack that `make build` puts in a checkout", "setup", "--yes", "--dev")
	exists(false)
	run(0, " files in "+filepath.Dir(plugin)+"\n", "", "setup", "--dry-run", "--only", "rex-plugin")
	exists(false)
	run(0, "Neither rex-extensions 1.x nor RaptorPack 3 is here, so there is nothing to copy.\n", "", "setup", "--dry-run", "--import")
	exists(false)
	// What the new binary is started with. Neither looks for a release.
	run(0, "The installed items need no change.\n", "", "update", "--refresh", "--yes")
	run(2, "", "raptorpack update: it can't ask here: run it in a terminal, or use --yes to go on without questions\n", "update")
	run(2, "", "Usage: raptorpack update", "update", "--yes", "more")
	run(2, "", "Usage: raptorpack update", "update", "--check", "--refresh")
	run(0, "Installed: Rex plugin, Command link.", "", "setup", "--yes")
	exists(true)
	run(0, "Removed: Command link, Rex plugin.", "", "uninstall", "--yes")
	exists(false)

	run(2, "", "run `raptorpack settings set plugins.changes on`", "setup", "--yes", "--only", "plugin-changes")
	run(2, "", "run `raptorpack settings set pond.auto_show on`", "setup", "--yes", "--only", "plugin-pond")

	run(0, "No item is installed.", "", "uninstall", "--yes", "--purge")
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{p.Config, p.State} {
		if _, err := os.Lstat(folder); !os.IsNotExist(err) {
			t.Errorf("%s is left after --purge: %v", folder, err)
		}
	}
}

func TestSetupWhenRexDoesntLoadIt(t *testing.T) {
	testenv.Home(t)
	server := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+server.Socket)
	server.FailReload("module nope not found")
	var out, errs strings.Builder
	if code := Main([]string{"setup", "--yes", "--only", "rex-plugin"}, strings.NewReader(""), &out, &errs); code != 1 {
		t.Errorf("exit code %d", code)
	}
	check(t, "stdout", out.String(), "Installed: Rex plugin.")
	check(t, "stderr", errs.String(), "module nope not found")
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".config", "rex", "extensions", "raptorpack", "init.lua")); err != nil {
		t.Error(err)
	}
}

// A command of an agent that still runs can't start a daemon under the purge.
func TestUninstallHoldsTheDaemonsLock(t *testing.T) {
	testenv.Home(t)
	server := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+server.Socket)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	free := func() bool {
		t.Helper()
		lock, err := os.OpenFile(p.Lock(), os.O_RDWR, 0)
		if err != nil {
			t.Error(err)
			return false
		}
		defer func() { _ = lock.Close() }()
		return syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	}
	run := func(code int, args ...string) {
		t.Helper()
		var out, errs strings.Builder
		if got := Main(args, strings.NewReader(""), &out, &errs); got != code {
			t.Errorf("%q: exit code %d, want %d\n%s%s", args, got, code, &out, &errs)
		}
	}
	reloads := 0
	held := func() {
		reloads++
		if free() {
			t.Error("a daemon could start while uninstall runs")
		}
	}

	run(0, "setup", "--yes", "--only", "rex-plugin")
	server.BeforeAnswer("server.config_reload", held)
	run(0, "uninstall", "--yes")
	if !free() {
		t.Error("the lock is still held")
	}
	run(0, "setup", "--yes", "--only", "rex-plugin")
	server.BeforeAnswer("server.config_reload", held)
	run(0, "uninstall", "--yes", "--purge")
	if _, err := os.Lstat(p.State); !os.IsNotExist(err) || reloads != 2 {
		t.Errorf("%d reloads, %s: %v", reloads, p.State, err)
	}
}
