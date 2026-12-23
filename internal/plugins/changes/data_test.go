package changes

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func read(t *testing.T, c Context) Data {
	t.Helper()
	d, _ := Read(t.Context(), c, Lookup{})
	if d.Error != "" {
		t.Fatal(d.Error)
	}
	return d
}

func scopeIn(t *testing.T, d Data, id string) Scope {
	t.Helper()
	for _, s := range d.Scopes {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no scope %s in %+v", id, d.Scopes)
	return Scope{}
}

func ids(d Data) []string {
	var out []string
	for _, s := range d.Scopes {
		out = append(out, s.ID)
	}
	return out
}

func fileList(s Scope) []string {
	var out []string
	for _, f := range s.Files {
		out = append(out, strings.TrimSpace(f.Mark+" "+f.Path+" "+f.From))
	}
	return out
}

func TestReadUncommitted(t *testing.T) {
	folder := repository(t)
	write(t, folder, "a.go", "1\n2\n")
	write(t, folder, "gone.go", "1\n")
	commit(t, folder)
	write(t, folder, "a.go", "1\n3\n4\n")
	write(t, folder, "added.go", "added\n")
	do(t, folder, "add", "added.go")
	write(t, folder, "new.txt", "1\n2\n")
	do(t, folder, "mv", "gone.go", "moved.go")

	d := read(t, Context{Agent: "claude", Repo: folder})
	if d.Root != folder || d.Branch != "main" || !slices.Equal(ids(d), []string{"turn", "uncommitted"}) {
		t.Errorf("%s on %s: %q", d.Root, d.Branch, ids(d))
	}
	s := scopeIn(t, d, "uncommitted")
	wantRows(t, "files", fileList(s), "M a.go", "A added.go", "R moved.go gone.go", "A new.txt")
	if s.Name != "Uncommitted" || s.Added != 5 || s.Removed != 1 || s.Note != "" || s.Base != "HEAD" {
		t.Errorf("%+v", s)
	}
	if turn := scopeIn(t, d, "turn"); turn.Name != "Last Turn" || turn.Note != "No edits since your last prompt." || turn.Files == nil {
		t.Errorf("%+v", turn)
	}
}

func TestReadBranch(t *testing.T) {
	folder := repository(t)
	write(t, folder, "a.go", "1\n")
	commit(t, folder)
	do(t, folder, "checkout", "-q", "-b", "feature")
	write(t, folder, "b.go", "1\n2\n")
	commit(t, folder)

	d := read(t, Context{Repo: folder})
	if !slices.Equal(ids(d), []string{"turn", "uncommitted", "branch"}) {
		t.Fatalf("scopes %q", ids(d))
	}
	s := scopeIn(t, d, "branch")
	wantRows(t, "files", fileList(s), "A b.go")
	if s.Name != "Branch" || s.Versus != "main" || s.Added != 2 || s.Base == "" {
		t.Errorf("%+v", s)
	}
	if u := scopeIn(t, d, "uncommitted"); u.Note != "No uncommitted changes." || len(u.Files) != 0 {
		t.Errorf("%+v", u)
	}
}

func TestReadWithoutCommits(t *testing.T) {
	folder := repository(t)
	write(t, folder, "a.go", "1\n")
	d := read(t, Context{Repo: folder})
	if d.Branch != "main" || !slices.Equal(ids(d), []string{"turn", "uncommitted"}) {
		t.Errorf("%s: %q", d.Branch, ids(d))
	}
	wantRows(t, "files", fileList(scopeIn(t, d, "uncommitted")), "A a.go")
}

func TestReadOutsideGit(t *testing.T) {
	repository(t)
	folder := t.TempDir()
	d := read(t, Context{Agent: "claude", Cwd: folder, Turn: []TurnFile{
		{Path: folder + "/a.go", Status: "M", Added: 3, Removed: 1, Patch: "@@ a"},
		{Path: folder + "/b.go", Status: "A", Added: 2, Patch: "@@ b"},
	}})
	if d.Branch != "" || !slices.Equal(ids(d), []string{"turn"}) {
		t.Fatalf("%s: %q", d.Branch, ids(d))
	}
	s := d.Scopes[0]
	wantRows(t, "files", fileList(s), "M a.go", "A b.go")
	if s.Added != 5 || s.Removed != 1 || s.Files[0].Patch != "@@ a" || s.Files[0].Mode != patchMode || s.Note != "" {
		t.Errorf("%+v", s)
	}
}

func TestReadGitFails(t *testing.T) {
	testenv.Isolate(t)
	stub(t, "git", "echo 'fatal: detected dubious ownership' >&2; exit 128")
	folder := t.TempDir()
	d, _ := Read(t.Context(), Context{Cwd: folder, Turn: []TurnFile{{Path: folder + "/a.go", Status: "M"}}}, Lookup{})
	if !strings.Contains(d.Error, "dubious ownership") || !slices.Equal(ids(d), []string{"turn"}) {
		t.Errorf("%+v", d)
	}
	wantRows(t, "files", fileList(d.Scopes[0]), "M a.go")
}

func TestReadCutsFiles(t *testing.T) {
	folder := repository(t)
	for i := range maxFiles + 1 {
		write(t, folder, fmt.Sprintf("f%03d", i), "")
	}
	s := scopeIn(t, read(t, Context{Repo: folder}), "uncommitted")
	if len(s.Files) != maxFiles || s.More != 1 {
		t.Errorf("%d files and %d more", len(s.Files), s.More)
	}
}

func TestReadPullRequest(t *testing.T) {
	folder := repository(t)
	commit(t, folder)
	do(t, folder, "branch", "develop")
	do(t, folder, "checkout", "-q", "-b", "feature")
	write(t, folder, "a.go", "1\n")
	commit(t, folder)
	calls := stubGh(t, folder, `{"number":12,"baseRefName":"develop","state":"OPEN"}`)

	d, pr := Read(t.Context(), Context{Repo: folder}, Lookup{})
	if s := scopeIn(t, d, "pr"); s.Name != "PR" || s.Versus != "develop · #12" {
		t.Errorf("%+v", s)
	}
	if _, again := Read(t.Context(), Context{Repo: folder}, pr); again.at != pr.at || calls() != 1 {
		t.Errorf("gh ran %d times", calls())
	}

	do(t, folder, "checkout", "-q", "-b", "other")
	stub(t, "gh", "exit 1")
	d, next := Read(t.Context(), Context{Repo: folder}, pr)
	if next.place != (place{folder, "other"}) || next.found != nil {
		t.Errorf("the other branch's lookup: %+v", next)
	}
	if s := scopeIn(t, d, "branch"); s.Versus != "main" {
		t.Errorf("%+v", s)
	}
}

func TestDataJSON(t *testing.T) {
	d := Data{Root: "/r", Branch: "main", Scopes: []Scope{{
		ID: "turn", Name: "Last Turn", Base: "HEAD",
		Files: []File{{Path: "a.go", Mark: "R", From: "b.go", Mode: patchMode, Patch: "@@ secret"}},
	}}}
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"root":"/r","branch":"main","scopes":[{"id":"turn","name":"Last Turn","added":0,"removed":0,` +
		`"files":[{"path":"a.go","mark":"R","from":"b.go"}]}]}`
	if string(data) != want {
		t.Errorf("got  %s\nwant %s", data, want)
	}
}

// A settings file that can't be read isn't replaced.
func TestUnreadableSettings(t *testing.T) {
	data := t.TempDir()
	write(t, data, "settings.json", `{"tree": true}`)
	path := SettingsFile(data)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	err := ChangeSaved(data, func(s *Saved) { s.Imported = true })
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error %v", err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0 {
		t.Fatalf("replaced: %v, %v", info, err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadSaved(data); err != nil || !s.Tree || s.Imported {
		t.Errorf("settings %+v, %v", s, err)
	}
}
