package changes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func diff(t *testing.T, d Data, scopeID, path string) string {
	t.Helper()
	out, err := Diff(t.Context(), d, scopeID, path)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantHunk(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
}

func TestDiffUncommitted(t *testing.T) {
	folder := repository(t)
	write(t, folder, "a.go", "1\n2\n")
	write(t, folder, "-x.go", "1\n")
	commit(t, folder)
	write(t, folder, "a.go", "1\n3\n")
	write(t, folder, "-x.go", "2\n")
	write(t, folder, "new.txt", "fresh\n")

	d := read(t, Context{Repo: folder})
	wantHunk(t, diff(t, d, "uncommitted", "a.go"), "+++ b/a.go", "-2\n", "+3\n")
	wantHunk(t, diff(t, d, "uncommitted", "-x.go"), "+++ b/-x.go", "-1\n", "+2\n")
	wantHunk(t, diff(t, d, "uncommitted", "new.txt"), "new file mode", "+++ b/new.txt", "+fresh\n")

	if err := os.Remove(filepath.Join(folder, "new.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := Diff(t.Context(), d, "uncommitted", "new.txt"); err == nil || !strings.Contains(err.Error(), "Could not access") {
		t.Errorf("a gone file: %v", err)
	}
}

func TestDiffRename(t *testing.T) {
	folder := repository(t)
	write(t, folder, "old.go", "1\n2\n3\n4\n5\n")
	commit(t, folder)
	do(t, folder, "mv", "old.go", "new.go")
	write(t, folder, "new.go", "1\n2\n3\n4\n6\n")

	d := read(t, Context{Repo: folder})
	wantHunk(t, diff(t, d, "uncommitted", "new.go"), "rename from old.go", "rename to new.go", "-5\n", "+6\n")
}

func TestDiffWithoutCommits(t *testing.T) {
	folder := repository(t)
	write(t, folder, "a.go", "1\n")
	do(t, folder, "add", "a.go")
	write(t, folder, "a.go", "1\n2\n")

	d := read(t, Context{Repo: folder})
	wantHunk(t, diff(t, d, "uncommitted", "a.go"), "+++ b/a.go", "+1\n+2\n")
}

func TestDiffBranch(t *testing.T) {
	folder := repository(t)
	write(t, folder, "a.go", "1\n")
	commit(t, folder)
	do(t, folder, "checkout", "-q", "-b", "feature")
	write(t, folder, "b.go", "1\n2\n")
	commit(t, folder)
	write(t, folder, "a.go", "9\n")

	d := read(t, Context{Repo: folder})
	wantHunk(t, diff(t, d, "branch", "b.go"), "new file mode", "+1\n+2\n")
	wantHunk(t, diff(t, d, "branch", "a.go"), "-1\n", "+9\n")
}

func TestDiffTurn(t *testing.T) {
	testenv.Isolate(t)
	stub(t, "git", "echo 'git ran' >&2; exit 1")
	d := Data{Root: t.TempDir(), Scopes: []Scope{{ID: "turn", Name: "Last Turn", Files: []File{
		{Path: "a.go", Mark: "M", Mode: patchMode, Patch: "@@ -1 +1 @@\n-1\n+2\n"},
	}}}}
	if got := diff(t, d, "turn", "a.go"); got != "@@ -1 +1 @@\n-1\n+2\n" {
		t.Errorf("%q", got)
	}
}

func TestDiffCutTurnAsksGit(t *testing.T) {
	folder := repository(t)
	write(t, folder, "a.go", "1\n")
	commit(t, folder)
	write(t, folder, "a.go", "2\n")

	d := read(t, Context{Agent: "claude", Repo: folder, Turn: []TurnFile{
		{Path: folder + "/a.go", Status: "M", Added: 1, Removed: 1, Cut: true},
	}})
	wantHunk(t, diff(t, d, "turn", "a.go"), "-1\n", "+2\n")
}

func TestDiffUnknown(t *testing.T) {
	d := Data{Scopes: []Scope{{ID: "turn", Name: "Last Turn"}}}
	for _, c := range []struct{ scope, path, want string }{
		{"pr", "a.go", `no scope "pr"`},
		{"turn", "a.go", `no file "a.go" in Last Turn`},
	} {
		if _, err := Diff(t.Context(), d, c.scope, c.path); err == nil || err.Error() != c.want {
			t.Errorf("%s %s: %v", c.scope, c.path, err)
		}
	}
}
