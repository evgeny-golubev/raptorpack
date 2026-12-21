package setup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/evgeny-golubev/raptorpack/assets"
)

// The first line of the 1.x file, with other code below it.
const piStatusOlder = "// Tells rex-sidecar, rex-crab-pond and rex-resume which session a running Pi\nolder\n"

func newPiStatusHome(t *testing.T) (h itemHome, path string) {
	t.Helper()
	h = newItemHome(t)
	doctorRex(t)
	hookStub(t, "pi", "0.62.0", "0")
	return h, filepath.Join(h.Home, ".pi/agent/extensions/rex-status.ts")
}

func TestPiStatusIsThe1xFile(t *testing.T) {
	theirs, err := os.ReadFile("../../agents/pi-rex-status.ts")
	if err != nil || string(theirs) != string(assets.PiStatus) {
		t.Errorf("assets/hooks/pi-rex-status.ts isn't agents/pi-rex-status.ts: %v", err)
	}
}

func TestPiStatusInstallAndRemove(t *testing.T) {
	h, path := newPiStatusHome(t)
	before := h.snapshot()
	h.hookState("pi-status", hookBinary, Absent, "")
	h.hookApply("pi-status", hookBinary)
	editWant(t, path, string(assets.PiStatus), 0o644)
	h.hookState("pi-status", "/other/raptorpack", Current, "")
	h.edit(path, "let working = false", "let working = true")
	h.hookState("pi-status", hookBinary, Edited, "was changed")
	h.hookRemove("pi-status")
	h.wantSnapshot(before)

	moved := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", moved)
	h.hookApply("pi-status", hookBinary)
	editWant(t, filepath.Join(moved, "extensions/rex-status.ts"), string(assets.PiStatus), 0o644)
	h.hookRemove("pi-status")
	h.wantSnapshot(before)
}

func TestPiStatusTheSameByHand(t *testing.T) {
	for name, put := range map[string]func(h itemHome, path string){
		"copy": func(h itemHome, path string) { editPut(h.t, path, string(assets.PiStatus), 0o644) },
		"link": func(h itemHome, path string) {
			editPut(h.t, filepath.Join(h.Home, "agents.ts"), string(assets.PiStatus), 0o644)
			h.link(filepath.Join(h.Home, "agents.ts"), path)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, path := newPiStatusHome(t)
			put(h, path)
			before := h.snapshot()
			h.hookState("pi-status", hookBinary, Current, "")
			h.problems(h.doctor())
			out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"hooks-pi"}})
			runWant(t, out, err, "Installed: Pi extension.")
			out, err = h.uninstall("", UninstallOptions{Yes: true, Purge: true})
			runWant(t, out, err, "Removed: Pi extension.", "Deleted RaptorPack's settings and state.")
			h.wantSnapshot(before)
		})
	}
}

func TestPiStatusOlder(t *testing.T) {
	for name, c := range map[string]struct {
		put  func(h itemHome, path string)
		kept bool // after uninstall
	}{
		"copy": {func(h itemHome, path string) { editPut(h.t, path, piStatusOlder, 0o644) }, false},
		"link": {func(h itemHome, path string) {
			editPut(h.t, filepath.Join(h.Home, "agents.ts"), piStatusOlder, 0o444)
			h.link(filepath.Join(h.Home, "agents.ts"), path)
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			h, path := newPiStatusHome(t)
			c.put(h, path)
			before := h.snapshot()
			h.hookState("pi-status", hookBinary, Edited, notListed)
			only := []string{"pi-status"}
			out, err := h.setup("", SetupOptions{Yes: true, Only: only})
			runWant(t, out, err, "left alone")
			h.wantSnapshot(before)

			out, err = h.setup("y\n", SetupOptions{Only: only})
			runWant(t, out, err, "Installed: Pi status.")
			h.hookState("pi-status", hookBinary, Current, "")
			editWant(t, path, string(assets.PiStatus), 0o644)
			out, err = h.uninstall("", UninstallOptions{Yes: true})
			runWant(t, out, err, "Removed: Pi status.")
			if c.kept {
				h.wantSnapshot(before)
			} else if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("%s is still there: %v", path, err)
			}
		})
	}
}
