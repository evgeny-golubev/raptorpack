package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var statuslineCases = []struct{ id, program, file string }{
	{"statusline-claude", "claude", ".claude/settings.json"},
	{"statusline-agy", "agy", ".gemini/antigravity-cli/settings.json"},
}

func statuslineWant(program string) string {
	return `{"model": "m", "statusLine": {"type": "command", "command": "'/opt/my tools/raptorpack' statusline ` + program + `"}}`
}

func TestStatuslineInstallUpdateRemove(t *testing.T) {
	for _, c := range statuslineCases {
		t.Run(c.id, func(t *testing.T) {
			h := newItemHome(t)
			h.hookState(c.id, hookBinary, Unavailable, c.program+" isn't installed")
			hookStub(t, c.program, "1.0.0", "0")
			path := filepath.Join(h.Home, c.file)
			editPut(t, path, "{\n  \"model\": \"m\"\n}\n", 0o600)
			before := h.snapshot()
			h.hookState(c.id, hookBinary, Absent, "")

			h.hookApply(c.id, "/old/raptorpack")
			h.hookState(c.id, hookBinary, Outdated, "")
			h.hookApply(c.id, hookBinary)
			hookWantJSON(t, path, statuslineWant(c.program))
			h.edit(path, `"type"`, `"padding": 0, "type"`)
			h.hookState(c.id, hookBinary, Edited, "another statusLine entry")
			h.edit(path, `"padding": 0, `, "")
			h.hookRemove(c.id)
			h.wantSnapshot(before)

			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			h.hookApply(c.id, hookBinary)
			h.hookRemove(c.id)
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("%s is still there: %v", path, err)
			}
		})
	}
}

// statuslineInline is the user's own status line with the line that we tell them
// to add, all in settings.json.
func statuslineInline(program string) string {
	return `{"type": "command", "command": "input=$(cat); printf '%s' \"$input\" | '/opt/my tools/raptorpack' statusline ` +
		program + ` >/dev/null; mine"}`
}

// The user's own status line stays, and what is shown works as a line of its script.
func TestStatuslineOfTheUser(t *testing.T) {
	for _, c := range statuslineCases {
		for _, theirs := range []string{
			`{"type": "command", "command": "mine"}`, `"mine"`, `null`, statuslineInline(c.program),
		} {
			t.Run(c.id+" "+theirs, func(t *testing.T) {
				h := newItemHome(t)
				doctorRex(t)
				hookStub(t, c.program, "2.1.347", "0")
				path := filepath.Join(h.Home, c.file)
				settings := `{"statusLine": ` + theirs + `}`
				editPut(t, path, settings, 0o600)

				binary := filepath.Join(t.TempDir(), "it's here", "raptorpack")
				editPut(t, binary, "#!/bin/sh\n/bin/cat > \"$0.$1.$2\"\necho shown\n", 0o700)
				_, reason := h.hookItem(c.id, binary).State()
				_, line, _ := strings.Cut(reason, "$input: ")
				out, err := exec.Command("/bin/sh", "-c", "input='a  %s \\n b'\n"+line).CombinedOutput()
				if err != nil || len(out) > 0 {
					t.Errorf("%q: %v, %s", line, err, out)
				}
				editWant(t, binary+".statusline."+c.program, `a  %s \n b`, 0o644)

				r := h.doctor()
				h.problems(r)
				want := `printf '%s' "$input" | '/opt/my tools/raptorpack' statusline ` + c.program + " >/dev/null"
				if it := r.item(c.id); it.State != Unavailable || !strings.HasSuffix(it.Reason, want) {
					t.Errorf("item %+v", it)
				}
				_, err = h.setup("", SetupOptions{Yes: true, Only: []string{c.id}})
				runWantErr(t, err, "has a status line of your own")
				out2, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
				runWant(t, out2, err, "No item is installed.")
				editWant(t, path, settings, 0o600)
			})
		}
	}
}

func TestStatuslineReplacedByTheUser(t *testing.T) {
	for _, c := range statuslineCases {
		for name, theirs := range map[string]string{
			"another": `{"type": "command", "command": "mine"}`,
			"inline":  statuslineInline(c.program),
			"a pipe into ours": `{"type": "command", "command": "'/bin/tee' /tmp/x | '/opt/my tools/raptorpack' statusline ` +
				c.program + `"}`,
		} {
			t.Run(c.id+" "+name, func(t *testing.T) {
				h := newItemHome(t)
				doctorRex(t)
				hookStub(t, c.program, "2.1.347", "0")
				h.hookApply(c.id, hookBinary)
				path := filepath.Join(h.Home, c.file)
				settings := `{"statusLine": ` + theirs + `}`
				editPut(t, path, settings, 0o644)

				h.problems(h.doctor())
				h.hookState(c.id, hookBinary, Unavailable, "has a status line of your own")
				out, err := h.uninstall("", UninstallOptions{Yes: true, Purge: true})
				runWant(t, out, err, "Deleted RaptorPack's settings and state.")
				editWant(t, path, settings, 0o644)
			})
		}
	}
}

func TestStatuslineOfAMissingAgent(t *testing.T) {
	for _, c := range statuslineCases {
		h := newItemHome(t)
		editPut(t, filepath.Join(h.Home, c.file), `{"statusLine": "mine"}`, 0o600)
		h.hookState(c.id, hookBinary, Unavailable, c.program+" isn't installed")
	}
}

// Both of Claude's items are in one file, and each can go without the other.
func TestStatuslineBesideTheHooks(t *testing.T) {
	h := newItemHome(t)
	hookStub(t, "claude", "2.1.347", "0")
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved)
	path := filepath.Join(moved, "settings.json")
	const settings = "{\n  \"model\": \"m\"\n}\n"
	editPut(t, path, settings, 0o600)

	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"hooks-claude", "statusline-claude"}})
	runWant(t, out, err, "Installed: Claude Code hooks, Claude status line.")
	h.hookRemove("hooks-claude")
	h.hookState("statusline-claude", hookBinary, Current, "")
	hookWantJSON(t, path, statuslineWant("claude"))

	h.hookApply("hooks-claude", hookBinary)
	h.edit(path, "'/opt/my tools/raptorpack' statusline claude", "mine")
	h.hookState("hooks-claude", hookBinary, Current, "")
	h.hookRemove("hooks-claude")
	hookWantJSON(t, path, `{"model": "m", "statusLine": {"type": "command", "command": "mine"}}`)

	t.Setenv("CLAUDE_CONFIG_DIR", "some/folder")
	h.hookState("statusline-claude", hookBinary, Unavailable, "$CLAUDE_CONFIG_DIR must be a full path")
}
