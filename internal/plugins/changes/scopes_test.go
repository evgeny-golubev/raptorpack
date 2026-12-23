package changes

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// show gives each row as "mark mode path", under the titles of the groups.
func show(groups []group) []string {
	var out []string
	for _, g := range groups {
		out = append(out, g.title)
		out = append(out, showRows(g.rows)...)
	}
	return out
}

func showRows(rows []row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.mark+" "+r.mode+" "+r.path)
	}
	return out
}

func wantRows(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\ngot  %q\nwant %q", what, got, want)
	}
}

func load(t *testing.T, c Context, want scope) listing {
	t.Helper()
	return loadPR(t, c, nil, want)
}

func loadPR(t *testing.T, c Context, pr *pullRequest, want scope) listing {
	t.Helper()
	out, err := list(t.Context(), c, statusOf(t, folderOf(c)), pr, want)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantTotals(t *testing.T, l listing, added, removed int) {
	t.Helper()
	if l.added != added || l.removed != removed {
		t.Errorf("%s: +%d -%d, want +%d -%d", l.scope, l.added, l.removed, added, removed)
	}
}

func TestScopes(t *testing.T) {
	inGit := status{branch: "x"}
	for _, c := range []struct {
		s     status
		third scope
		want  scope
		shown scope
		count int
	}{
		{status{}, "", uncommitted, lastTurn, 1},
		{inGit, "", uncommitted, uncommitted, 2},
		{inGit, "", onBranch, lastTurn, 2},
		{inGit, onPR, onBranch, onPR, 3},
		{inGit, onBranch, onPR, onBranch, 3},
		{inGit, onBranch, lastTurn, lastTurn, 3},
		{inGit, onBranch, "", lastTurn, 3},
	} {
		scopes := scopesOf(c.s, c.third)
		if got := pick(scopes, c.want); got != c.shown || len(scopes) != c.count {
			t.Errorf("%+v: %q of %q", c, got, scopes)
		}
	}
}

func TestUncommittedRows(t *testing.T) {
	s := parseStatus("## main\x00 M a\x00R  new\x00old\x00?? x\x00MD both\x00")
	got := s.uncommitted()
	wantRows(t, "groups", show(got.groups),
		"Staged", "R staged new", "M staged both",
		"Unstaged", "M unstaged a", "A untracked x", "D unstaged both")
	wantRows(t, "tree", showRows(got.merged), "M head a", "R head new", "A untracked x", "D head both")
	if got.merged[1].from != "old" || got.groups[0].rows[0].from != "old" {
		t.Errorf("the rename's old path: %+v", got.merged[1])
	}
	s.commits = false
	wantRows(t, "tree without commits", showRows(s.uncommitted().merged),
		"M base a", "R base new", "A untracked x", "D base both")
	if got := (status{}).uncommitted(); len(got.groups) != 0 || got.note == "" {
		t.Errorf("nothing changed: %+v", got)
	}
}

func TestBranchRows(t *testing.T) {
	untracked := []file{{"?", "?", "c", ""}, {" ", "M", "z", ""}}
	rows := branchRows("R100\x00old\x00new\x00M\x00z\x00D\x00b\x00", untracked)
	wantRows(t, "rows", showRows(rows), "D base b", "A untracked c", "R base new", "M base z")
	if rows[2].from != "old" || rows[3].from != "" {
		t.Errorf("old paths %q and %q", rows[2].from, rows[3].from)
	}
	wantRows(t, "none", showRows(branchRows("", nil)))
}

func TestLastTurn(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	c := Context{Agent: "claude", Repo: "/src/app", Cwd: "/src/app/lib", Turn: []TurnFile{
		{Path: "/src/app/lib/" + awkward, Status: "M", Added: 3, Removed: 2, Patch: "@@"},
		{Path: "/src/app/changed", Status: "M", Added: 1, Cut: true},
		{Path: "/src/app/new", Status: "A", Added: 1, Cut: true},
		{Path: "/home/u/notes", Status: "D", Removed: 1, Cut: true},
		{Path: "/src/app/committed", Status: "M", Cut: true},
	}}
	s := status{branch: "main", commits: true, files: []file{{" ", "M", "changed", ""}, {"?", "?", "new", ""}}}
	got := turnListing(c, s)
	wantRows(t, "rows", show(got.groups), "Changed",
		"M patch lib/"+awkward, "M head changed", "A untracked new", "D patch ~/notes", "M patch committed")
	if row := got.groups[0].rows[1]; !reflect.DeepEqual(row.turn, c.Turn[1]) {
		t.Errorf("the row has %+v", row.turn)
	}
	wantTotals(t, got, 5, 3)

	s.commits = false
	wantRows(t, "without commits", showRows(turnListing(c, s).groups[0].rows[1:2]), "M base changed")
	c.Repo, c.Cwd = "", "/src/app"
	wantRows(t, "outside git", showRows(turnListing(c, status{}).groups[0].rows[1:2]), "M patch changed")
	c.Turn = nil
	if got := turnListing(c, s); len(got.groups) != 0 || got.note != "No edits since your last prompt." {
		t.Errorf("no edits: %+v", got)
	}
	c.TurnUnknown = true
	if got := turnListing(c, s); !strings.Contains(got.note, "isn't known") {
		t.Errorf("an unknown turn: %+v", got)
	}
	if got := turnListing(Context{}, s); got.note != "No agent is selected." {
		t.Errorf("no agent: %+v", got)
	}
}

func TestLastTurnBehindALink(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
	c := Context{Repo: folder, Cwd: link, Turn: []TurnFile{
		{Path: link + "/a", Status: "M", Cut: true},
		{Path: link + "/gone/b", Status: "D", Cut: true},
	}}
	s := status{branch: "main", commits: true, files: []file{{" ", "M", "a", ""}, {" ", "D", "gone/b", ""}}}
	wantRows(t, "rows", showRows(turnListing(c, s).groups[0].rows), "M head a", "D head gone/b")
}

func TestLoadOutsideGit(t *testing.T) {
	repository(t)
	c := Context{Cwd: t.TempDir()}
	c.Turn = []TurnFile{{Path: c.Cwd + "/a", Status: "M"}}
	got := load(t, c, uncommitted)
	if got.scope != lastTurn || len(got.scopes) != 1 {
		t.Errorf("%q of %q", got.scope, got.scopes)
	}
	wantRows(t, "rows", show(got.groups), "Changed", "M patch a")
}

func TestLoadWithoutCommits(t *testing.T) {
	folder := repository(t)
	write(t, folder, "staged", "1\n2\n")
	do(t, folder, "add", ".")
	write(t, folder, "new", "1\n")
	write(t, folder, "staged", "1\n2\nnot staged\n")
	got := load(t, Context{Repo: folder}, uncommitted)
	if len(got.scopes) != 2 {
		t.Errorf("scopes %q", got.scopes)
	}
	wantRows(t, "tree", showRows(got.merged), "M base staged", "A untracked new")
	wantTotals(t, got, 4, 0)
	for _, s := range []scope{uncommitted, lastTurn} {
		base := load(t, Context{Repo: folder}, s).base
		if diff := do(t, folder, "diff", base, "--", "staged"); !strings.Contains(diff, "+2\n+not staged") {
			t.Errorf("%s compares with %q, which gives %q", s, base, diff)
		}
	}
}

func TestLoadDefaultBranch(t *testing.T) {
	folder := repository(t)
	write(t, folder, "text", "1\n2\n")
	write(t, folder, "binary", "\x00\n1")
	commit(t, folder)
	c := Context{Repo: folder}
	got := load(t, c, uncommitted)
	if len(got.scopes) != 2 || len(got.groups) != 0 {
		t.Errorf("a clean one: %+v", got)
	}

	write(t, folder, "text", "1\n3\n4\n")
	write(t, folder, "binary", "\x00\n2\n3")
	write(t, folder, awkward, "1\n")
	write(t, folder, "more.bin", "\x00\n")
	got = load(t, c, uncommitted)
	wantRows(t, "rows", show(got.groups), "Unstaged",
		"M unstaged binary", "M unstaged text", "A untracked "+awkward, "A untracked more.bin")
	wantTotals(t, got, 3, 1)
}

func TestLoadBranch(t *testing.T) {
	folder := repository(t)
	write(t, folder, "old", strings.Repeat("line\n", 20))
	write(t, folder, "gone", "1\n")
	commit(t, folder)
	base := do(t, folder, "rev-parse", "HEAD")
	do(t, folder, "checkout", "-q", "-b", "feature")
	do(t, folder, "mv", "old", awkward)
	commit(t, folder)
	do(t, folder, "checkout", "-q", "main")
	write(t, folder, "only on main", "1\n")
	commit(t, folder)
	do(t, folder, "checkout", "-q", "feature")
	if err := os.Remove(filepath.Join(folder, "gone")); err != nil {
		t.Fatal(err)
	}
	write(t, folder, "new", "1\n")

	c := Context{Repo: folder}
	got := load(t, c, onPR)
	if got.scope != onBranch || got.base != base || got.versus != "main" {
		t.Errorf("%q since %q, %q", got.scope, got.base, got.versus)
	}
	wantRows(t, "rows", show(got.groups), "Changed", "R base "+awkward, "D base gone", "A untracked new")
	wantTotals(t, got, 1, 1)

	do(t, folder, "checkout", "-q", "--detach", "main")
	if got := load(t, c, onBranch); got.scope != onBranch {
		t.Errorf("without a branch: %q", got.scopes)
	}

	do(t, folder, "stash", "-qu")
	do(t, folder, "checkout", "-q", "feature")
	do(t, folder, "branch", "-m", "main", "trunk")
	got = load(t, c, onBranch)
	if got.problem != "No main or master branch to compare with." || got.groups != nil {
		t.Errorf("nothing to compare with: %+v", got)
	}
	do(t, folder, "update-ref", "refs/remotes/origin/trunk", "trunk")
	do(t, folder, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	if got = load(t, c, onBranch); got.versus != "trunk" || got.base != base {
		t.Errorf("with origin/HEAD: %+v", got)
	}
	do(t, folder, "checkout", "-q", "trunk")
	if got = load(t, c, onBranch); got.scope != lastTurn || len(got.scopes) != 2 {
		t.Errorf("on the default branch: %q", got.scopes)
	}
}

func TestFilesNamedLikeRevisions(t *testing.T) {
	folder := repository(t)
	write(t, folder, "a", "1\n")
	commit(t, folder)
	base := do(t, folder, "rev-parse", "HEAD")
	do(t, folder, "update-ref", "refs/remotes/origin/main", "main")
	do(t, folder, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	do(t, folder, "checkout", "-q", "-b", "feature")
	write(t, folder, "a", "2\n")
	names := []string{"HEAD", base, "feature", "main", "origin/main/b"}
	for _, name := range names {
		write(t, folder, name, "1\n")
	}
	c := Context{Repo: folder}
	for _, want := range []scope{uncommitted, onBranch} {
		got := load(t, c, want)
		if got.scope != want || len(got.groups) != 1 || len(got.groups[0].rows) != 1+len(names) {
			t.Errorf("%s: %+v", want, got)
		}
		wantTotals(t, got, 1+len(names), 1)
	}
}

func TestLoadWithoutATarget(t *testing.T) {
	folder := repository(t)
	commit(t, folder)
	write(t, folder, "new", "1\n")
	write(t, folder, ".git/refs/remotes/origin/HEAD", "broken\n")
	c := Context{Repo: folder, Turn: []TurnFile{{Path: folder + "/edited", Status: "M"}}}
	wantRows(t, "the last turn", show(load(t, c, lastTurn).groups), "Changed", "M patch edited")
	wantRows(t, "uncommitted", show(load(t, c, uncommitted).groups), "Unstaged", "A untracked new")
	if got, err := list(t.Context(), c, statusOf(t, folder), nil, onBranch); err == nil {
		t.Errorf("the branch: %+v", got)
	}
}

func TestLoadPullRequest(t *testing.T) {
	folder := repository(t)
	commit(t, folder)
	base := do(t, folder, "rev-parse", "HEAD")
	do(t, folder, "branch", "develop")
	write(t, folder, "a", "1\n")
	commit(t, folder)
	pr := func(base string) *pullRequest { return &pullRequest{12, base} }

	c := Context{Repo: folder}
	got := loadPR(t, c, pr("develop"), onBranch)
	if got.scope != onPR || got.base != base || got.versus != "develop · #12" {
		t.Errorf("%q since %q, %q", got.scope, got.base, got.versus)
	}
	wantRows(t, "rows", show(got.groups), "Changed", "A base a")

	do(t, folder, "update-ref", "refs/remotes/origin/develop", "HEAD")
	if got = loadPR(t, c, pr("develop"), onPR); got.base == base || len(got.groups) != 0 || got.note == "" {
		t.Errorf("origin/develop comes first: %+v", got)
	}
	if got = loadPR(t, c, pr("gone"), onPR); got.problem != "No gone branch to compare with." {
		t.Errorf("a base that isn't here: %+v", got)
	}
}
