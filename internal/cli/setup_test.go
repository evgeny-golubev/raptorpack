package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestSetupAndUninstall(t *testing.T) {
	testenv.Isolate(t)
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
	plugin := filepath.Join(os.Getenv("HOME"), ".config", "rex", "raptorpack.lua")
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
	run(0, "Create "+plugin, "", "setup", "--dry-run", "--only", "rex-plugin")
	exists(false)
	run(0, "rex-extensions 1.x isn't here, so there is nothing to copy.\n", "", "setup", "--dry-run", "--import")
	exists(false)
	// What the new binary is started with. Neither looks for a release.
	run(0, "The installed items need no change.\n", "", "update", "--refresh", "--yes")
	run(2, "", "raptorpack update: it can't ask here: run it in a terminal, or use --yes to go on without questions\n", "update")
	run(2, "", "Usage: raptorpack update", "update", "--yes", "more")
	run(2, "", "Usage: raptorpack update", "update", "--check", "--refresh")
	run(0, "Installed: Rex plugin.", "", "setup", "--yes")
	exists(true)
	run(0, "Removed: Rex plugin.", "", "uninstall", "--yes")
	exists(false)

	changes := func(want string) {
		t.Helper()
		pluginRun(t, 0, "\nchanges    "+want+" ", "", "list")
	}
	run(0, "Installed: Changes plugin.", "", "setup", "--yes", "--only", "plugin-changes")
	changes("on")
	run(0, "Nothing to change.", "", "setup", "--yes", "--only", "plugin-changes")
	pluginRun(t, 0, "changes is off.", "", "disable", "changes")
	run(0, "Installed: Rex plugin.", "", "setup", "--yes")
	changes("off")
	pluginRun(t, 0, "changes is on.", "", "enable", "changes")
	run(0, "Changes plugin: it stays on in ", "", "uninstall", "--yes")
	changes("on")

	run(0, "No item is installed.", "", "uninstall", "--yes", "--purge")
	left, err := os.ReadDir(os.Getenv("RAPTORPACK_HOME"))
	if err != nil || len(left) > 0 {
		t.Errorf("left after --purge: %v, %v", left, err)
	}
}
