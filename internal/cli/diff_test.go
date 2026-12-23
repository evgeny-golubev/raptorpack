package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func diffCmd(args ...string) (code int, stdout, stderr string) {
	var out, failed strings.Builder
	code = Main(append([]string{"diff"}, args...), strings.NewReader(""), &out, &failed)
	return code, out.String(), failed.String()
}

func TestDiffUsage(t *testing.T) {
	testenv.Isolate(t)
	for _, args := range [][]string{
		nil,
		{"--sidecar", "s", "--scope", "turn"},
		{"--sidecar", "s", "a.go"},
		{"--scope", "turn", "a.go"},
		{"--sidecar", "s", "--scope", "turn", "a.go", "b.go"},
		{"--sidecar", "s", "--scope", "turn", ""},
		{"--view", "f", "--sidecar", "s", "--scope", "turn", "a.go"},
		{"--view", "f", "more"},
		{"--nope"},
	} {
		if code, _, stderr := diffCmd(args...); code != 2 || !strings.Contains(stderr, "Usage: raptorpack diff") {
			t.Errorf("%q: %d, %q", args, code, stderr)
		}
	}
}

func TestDiff(t *testing.T) {
	testenv.Isolate(t)
	if code, _, stderr := diffCmd("--sidecar", "s", "--scope", "turn", "a.go"); code != 1 || stderr != "raptorpack diff: the RaptorPack daemon isn't running\n" {
		t.Errorf("without a daemon: %d, %q", code, stderr)
	}

	calls := make(chan wire.Message, 2)
	fakeDaemon(t, func(m wire.Message) wire.Message {
		calls <- m
		var p wire.SidecarDiff
		if json.Unmarshal(m.Params, &p) == nil && p.Path == "gone.go" {
			return wire.Message{Error: &wire.Error{Code: wire.CodeFailed, Message: "gone.go isn't in Last Turn"}}
		}
		return wire.Message{Result: []byte(`{}`)}
	})

	if code, stdout, stderr := diffCmd("--sidecar", "s", "--scope", "turn", "dir/a.go"); code != 0 || stdout != "" || stderr != "" {
		t.Errorf("diff: %d, %q, %q", code, stdout, stderr)
	}
	m := <-calls
	var p wire.SidecarDiff
	if err := json.Unmarshal(m.Params, &p); err != nil || m.Method != wire.MethodSidecarDiff || p != (wire.SidecarDiff{Sidecar: "s", Scope: "turn", Path: "dir/a.go"}) {
		t.Errorf("sent %s %s (%v)", m.Method, m.Params, err)
	}

	if code, _, stderr := diffCmd("--sidecar", "s", "--scope", "turn", "--", "-x.go"); code != 0 || stderr != "" {
		t.Errorf("a path after --: %d, %q", code, stderr)
	}
	if m := <-calls; json.Unmarshal(m.Params, &p) != nil || p.Path != "-x.go" {
		t.Errorf("sent %s", m.Params)
	}

	if code, _, stderr := diffCmd("--sidecar", "s", "--scope", "turn", "gone.go"); code != 1 || stderr != "raptorpack diff: gone.go isn't in Last Turn\n" {
		t.Errorf("a refusal: %d, %q", code, stderr)
	}
}

func TestDiffOtherVersion(t *testing.T) {
	testenv.Isolate(t)
	oldVersion := version
	t.Cleanup(func() { version = oldVersion })
	fakeDaemon(t, func(m wire.Message) wire.Message {
		t.Errorf("called %s", m.Method)
		return wire.Message{Result: []byte(`{}`)}
	})
	version = "9.9.9"
	if code, _, stderr := diffCmd("--sidecar", "s", "--scope", "turn", "a.go"); code != 1 || !strings.Contains(stderr, "the daemon is") || !strings.Contains(stderr, "daemon --replace") {
		t.Errorf("a daemon of another version: %d, %q", code, stderr)
	}
}

// stubPager makes pager copy its stdin into the returned file.
func stubPager(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "paged")
	old := pager
	t.Cleanup(func() { pager = old })
	pager = []string{"/bin/sh", "-c", "/bin/cat > " + out}
	return out
}

// patchFolder makes <state>/diff, where the daemon writes the patch files.
func patchFolder(t *testing.T) string {
	t.Helper()
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(p.State, "diff")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	return folder
}

func TestDiffView(t *testing.T) {
	testenv.Isolate(t)
	for _, tc := range []struct{ name, text, want string }{
		{"a hunk", "@@ -1 +1 @@\n-old\n+new\n", "@@ -1 +1 @@\n-old\n+new\n"},
		{"an empty diff", "", "No differences.\n"},
	} {
		out := stubPager(t)
		patch := filepath.Join(patchFolder(t), "x.patch")
		if err := os.WriteFile(patch, []byte(tc.text), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, _, stderr := diffCmd("--view", patch); code != 0 || stderr != "" {
			t.Errorf("%s: %d, %q", tc.name, code, stderr)
		}
		if _, err := os.Stat(patch); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the patch file stays (%v)", tc.name, err)
		}
		if got, err := os.ReadFile(out); err != nil || string(got) != tc.want {
			t.Errorf("%s: paged %q (%v), want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestDiffViewMissingFile(t *testing.T) {
	testenv.Isolate(t)
	out := stubPager(t)
	if code, _, stderr := diffCmd("--view", filepath.Join(patchFolder(t), "gone.patch")); code != 1 || !strings.HasPrefix(stderr, "raptorpack diff: ") {
		t.Errorf("a missing file: %d, %q", code, stderr)
	}
	other := filepath.Join(t.TempDir(), "x.patch")
	notPatch := filepath.Join(patchFolder(t), "notes.txt")
	for _, file := range []string{other, notPatch, filepath.Join(patchFolder(t), "..", "x.patch")} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if code, _, stderr := diffCmd("--view", file); code != 2 || !strings.Contains(stderr, "takes a .patch file") {
			t.Errorf("%s: %d, %q", file, code, stderr)
		}
		if _, err := os.Stat(file); err != nil {
			t.Errorf("%s was removed: %v", file, err)
		}
	}
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the pager ran (%v)", err)
	}
}
