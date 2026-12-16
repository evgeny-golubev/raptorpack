package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

var pluginCases = []struct{ id, program, version, variable, usual, file string }{
	{"hooks-pi", "pi", "0.62.0", "PI_CODING_AGENT_DIR", ".pi/agent", "extensions/raptorpack.ts"},
	{"hooks-opencode", "opencode", "1.19.6", "XDG_CONFIG_HOME", ".config", "opencode/plugins/raptorpack.ts"},
}

var pluginBinary = regexp.MustCompile(`(?m)^const binary = (".*");$`)

func pluginWantBinary(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	found := pluginBinary.FindAllSubmatch(data, -1)
	if len(found) != 1 {
		t.Fatalf("%s has %d lines with the binary", path, len(found))
	}
	var got string
	if err := json.Unmarshal(found[0][1], &got); err != nil || got != want {
		t.Errorf("%s runs %q, %v, want %q", path, got, err, want)
	}
}

func TestPluginsInstallUpdateRemove(t *testing.T) {
	const binary = "/opt/it's \"my\" $HOME \\ </script>   ${x} `y`\n/raptorpack"
	for _, c := range pluginCases {
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			h.hookState(c.id, binary, Unavailable, c.program+" isn't installed")
			hookStub(t, c.program, c.version, "0")
			before := h.snapshot()
			h.hookState(c.id, binary, Absent, "")

			path := filepath.Join(h.Home, c.usual, c.file)
			h.hookApply(c.id, binary)
			pluginWantBinary(t, path, binary)
			h.hookState(c.id, hookBinary, Outdated, "")
			h.hookApply(c.id, hookBinary)
			pluginWantBinary(t, path, hookBinary)

			h.hookRemove(c.id)
			h.wantSnapshot(before)
		})
	}
}

func TestPluginsInAMovedFolder(t *testing.T) {
	for _, c := range pluginCases {
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			hookStub(t, c.program, c.version, "0")
			moved := t.TempDir()
			t.Setenv(c.variable, moved)
			h.hookApply(c.id, hookBinary)
			pluginWantBinary(t, filepath.Join(moved, c.file), hookBinary)
			h.hookRemove(c.id)

			t.Setenv(c.variable, "some/folder")
			h.hookState(c.id, hookBinary, Unavailable, "$"+c.variable+" must be a full path")
		})
	}
}

func TestPluginsInAFolderWithTwoNames(t *testing.T) {
	for _, c := range pluginCases {
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			hookStub(t, c.program, c.version, "0")
			short := t.TempDir()
			full, err := filepath.EvalSymlinks(short)
			if err != nil {
				t.Fatal(err)
			}
			if full == short {
				t.Skip("the temporary folder has only one name here")
			}
			t.Setenv(c.variable, short)
			h.hookApply(c.id, hookBinary)
			installed := h.snapshot()

			t.Setenv(c.variable, full)
			h.hookState(c.id, hookBinary, Current, "")
			h.hookApply(c.id, hookBinary)
			h.wantSnapshot(installed)
			pluginWantBinary(t, filepath.Join(full, c.file), hookBinary)
			h.hookRemove(c.id)
			editWantNames(t, filepath.Join(full, "any"))
		})
	}
}

func TestOpenCodeVersions(t *testing.T) {
	h := newItemHome(t)
	for version, want := range map[string]State{
		"1.19.6": Absent, "opencode v1.2.3": Absent, "0.15.31": Absent,
		"2.5.1": Unavailable, "opencode 2.1.0": Unavailable, "11.0.0": Unavailable, "": Unavailable,
	} {
		hookStub(t, "opencode", version, "0")
		h.hookState("hooks-opencode", hookBinary, want, "")
	}
	hookStub(t, "opencode", "1.19.6", "1")
	h.hookState("hooks-opencode", hookBinary, Unavailable, "opencode --version")
}
