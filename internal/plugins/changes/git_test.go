package changes

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

const awkward = "a \"b\"\n'ü'\t1.txt"

// repository is a new one on main without commits, and git finds nothing of the
// user's. There is no gh until stubGh.
func repository(t *testing.T) string {
	t.Helper()
	testenv.Isolate(t)
	testenv.Git(t)
	folder := t.TempDir()
	do(t, folder, "init", "-q", "-b", "main")
	return folder
}

func do(t *testing.T, folder string, args ...string) string {
	t.Helper()
	out, err := git(t.Context(), folder, args...)
	if err != nil {
		t.Fatalf("git %q: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func write(t *testing.T, folder, name, text string) {
	t.Helper()
	path := filepath.Join(folder, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, folder string) {
	t.Helper()
	do(t, folder, "add", "-A")
	do(t, folder, "commit", "-q", "--allow-empty", "-m", "more")
}

func statusOf(t *testing.T, folder string) status {
	t.Helper()
	s, err := readStatus(t.Context(), folder)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// stub is a program on PATH, as a shell script.
func stub(t *testing.T, name, script string) {
	t.Helper()
	path := filepath.Join(os.Getenv("PATH"), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
}

// stubGh prints answer once there is no file $GH_CALLS.wait, and returns how often it
// ran in folder.
func stubGh(t *testing.T, folder, answer string) func() int {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("GH_CALLS", calls)
	t.Setenv("GH_ANSWER", answer)
	stub(t, "gh", `echo "$PWD $*" >> "$GH_CALLS"; while [ -e "$GH_CALLS.wait" ]; do /bin/sleep 0.02; done; printf '%s' "$GH_ANSWER"`)
	return func() int {
		t.Helper()
		data, err := os.ReadFile(calls)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		for _, line := range lines[:len(lines)-1] {
			if line != folder+" pr view --json number,baseRefName,state" {
				t.Errorf("gh ran as %q", line)
			}
		}
		return len(lines) - 1
	}
}

func TestParseStatus(t *testing.T) {
	for out, want := range map[string]status{
		"## main...origin/main [ahead 1]\x00 M a\x00R  new\x00old\x00 R b\x00old b\x00?? c/x\x00MM d\x00": {"main", true, []file{
			{" ", "M", "a", ""}, {"R", " ", "new", "old"}, {" ", "R", "b", "old b"}, {"?", "?", "c/x", ""}, {"M", "M", "d", ""},
		}},
		"## a/b.c\x00":                             {"a/b.c", true, nil},
		"## No commits yet on main\x00":            {"main", false, nil},
		"## No commits yet on x...origin/x [gone]": {"x", false, nil},
		"## HEAD (no branch)\x00":                  {detached, true, nil},
	} {
		if got := parseStatus(out); !reflect.DeepEqual(got, want) {
			t.Errorf("%q gives %+v, want %+v", out, got, want)
		}
	}
}

func TestCountLines(t *testing.T) {
	for out, want := range map[string][2]int{
		"": {},
		"3\t1\ta.go\x00-\t-\tpic.png\x002\t0\tb c\td\x00": {5, 1},
		"1\t2\t\x005\t5\told\x006\t6\tnew\x004\t4\tx\x00": {5, 6},
	} {
		added, removed := countLines(out)
		if got := [2]int{added, removed}; got != want {
			t.Errorf("%q gives %v, want %v", out, got, want)
		}
	}
}

func TestReadStatus(t *testing.T) {
	folder := repository(t)
	if got := statusOf(t, folder); got.branch != "main" || got.commits || got.files != nil {
		t.Errorf("without commits: %+v", got)
	}
	long := strings.Repeat("line\n", 20)
	for _, name := range []string{"staged", "moved", "moved later", "gone"} {
		write(t, folder, name, name+"\n"+long)
	}
	commit(t, folder)
	write(t, folder, "staged", "new")
	do(t, folder, "mv", "moved", "dir "+awkward)
	do(t, folder, "add", "-A")
	do(t, folder, "mv", "moved later", "later")
	do(t, folder, "reset", "-q", "later", "moved later")
	do(t, folder, "add", "-N", "later")
	if err := os.Remove(filepath.Join(folder, "gone")); err != nil {
		t.Fatal(err)
	}
	write(t, folder, "new/"+awkward, "")
	want := status{"main", true, []file{
		{"R", " ", "dir " + awkward, "moved"}, {" ", "D", "gone", ""}, {" ", "R", "later", "moved later"}, {"M", " ", "staged", ""}, {"?", "?", "new/" + awkward, ""},
	}}
	if got := statusOf(t, folder); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	do(t, folder, "checkout", "-q", "--detach")
	if got := statusOf(t, folder); got.branch != detached {
		t.Errorf("branch %q without one", got.branch)
	}
	bare := t.TempDir() // with its worktrees in folders beside .bare
	do(t, "", "init", "-q", "--bare", filepath.Join(bare, ".bare"))
	write(t, bare, ".git", "gitdir: ./.bare\n")
	for _, outside := range []string{"", t.TempDir(), bare} {
		if got := statusOf(t, outside); !reflect.DeepEqual(got, status{}) {
			t.Errorf("in %q: %+v", outside, got)
		}
	}
}

func TestRepositoryThatCameWithAClone(t *testing.T) {
	inner := filepath.Join(repository(t), "docs", "inner")
	mark := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "hook")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n: > '"+mark+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	do(t, "", "init", "-q", "--bare", inner)
	for name, value := range map[string]string{"core.bare": "false", "core.worktree": inner, "core.fsmonitor": hook} {
		do(t, "", "config", "--file", filepath.Join(inner, "config"), name, value)
	}

	got, err := readStatus(t.Context(), inner)
	if err != nil || got.branch != "" {
		t.Errorf("status %+v, %v", got, err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("a repository inside the project started a program")
	}
}

func TestNoAnswer(t *testing.T) {
	testenv.Isolate(t)
	if _, err := readStatus(t.Context(), t.TempDir()); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("without git: %v", err)
	}
	stub(t, "git", "exec /bin/sleep 60")
	start := time.Now()
	_, err := run(t.Context(), 50*time.Millisecond, t.TempDir(), "git")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 30*time.Second {
		t.Errorf("a slow git: %v after %v", err, time.Since(start))
	}
	stub(t, "git", `echo "$*"`)
	out, err := git(t.Context(), t.TempDir(), "status")
	if want := "-c safe.bareRepository=explicit --no-pager --no-optional-locks status\n"; out != want || err != nil {
		t.Errorf("git runs with %q, %v", out, err)
	}
	stub(t, "git", "echo broken >&2; exit 3")
	if _, err = git(t.Context(), t.TempDir()); err == nil || err.Error() != "git: exit status 3: broken" {
		t.Errorf("a failing git: %v", err)
	}
}

func TestGitCantTell(t *testing.T) {
	testenv.Isolate(t)
	stub(t, "git", "echo 'fatal: detected dubious ownership' >&2; exit 128")
	if got, err := readStatus(t.Context(), t.TempDir()); err == nil {
		t.Errorf("the status is %+v", got)
	}
	if got, err := defaultBranch(t.Context(), t.TempDir()); err == nil {
		t.Errorf("the default branch is %q", got)
	}
}

func TestUntrackedLines(t *testing.T) {
	folder := t.TempDir()
	write(t, folder, awkward, "1\n2\nno newline")
	write(t, folder, "empty", "")
	write(t, folder, "binary", "\x00\n\n")
	write(t, folder, "large", strings.Repeat("\n", countedSize+1))
	if err := syscall.Mkfifo(filepath.Join(folder, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	var files []file
	for _, name := range []string{awkward, "empty", "binary", "large", "pipe", "gone", "sub/"} {
		files = append(files, file{"?", "?", name, ""})
	}
	files = append(files, file{"M", " ", awkward, ""})
	if got := untrackedLines(folder, files); got != 3 {
		t.Errorf("%d lines", got)
	}
	var many []file
	for range countedFiles + 10 {
		many = append(many, files[0])
	}
	if got := untrackedLines(folder, many); got != 3*countedFiles {
		t.Errorf("%d lines in many files", got)
	}
}

func TestDefaultBranch(t *testing.T) {
	folder := repository(t)
	check := func(want string) {
		t.Helper()
		if got, err := defaultBranch(t.Context(), folder); got != want || err != nil {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
	check("")
	commit(t, folder)
	check("main")
	do(t, folder, "branch", "-m", "master")
	check("master")
	do(t, folder, "branch", "-m", "other")
	check("")
	do(t, folder, "update-ref", "refs/remotes/origin/develop", "HEAD")
	do(t, folder, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
	check("origin/develop")
}

func TestParsePullRequest(t *testing.T) {
	want := &pullRequest{12, "develop"}
	if got := parsePullRequest(`{"number":12,"baseRefName":"develop","state":"OPEN"}`); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	for _, out := range []string{
		"", "no pull requests found", "null",
		`{"number":12,"baseRefName":"develop","state":"MERGED"}`,
		`{"number":12,"state":"OPEN"}`,
		`{"baseRefName":"develop","state":"OPEN"}`,
		`{"number":12,"baseRefName":"--output=x","state":"OPEN"}`,
		`{"number":12,"baseRefName":"a b","state":"OPEN"}`,
		`{"number":12,"baseRefName":"a\nb","state":"OPEN"}`,
	} {
		if got := parsePullRequest(out); got != nil {
			t.Errorf("%s gives %+v", out, got)
		}
	}
}

func TestPullRequestLookup(t *testing.T) {
	folder := repository(t)
	do(t, folder, "checkout", "-q", "-b", "x")
	at := place{folder, "x"}
	if got := (Lookup{}).again(t.Context(), at); got.found != nil || got.due(status{branch: "x", commits: true}) {
		t.Errorf("without gh: %+v", got)
	}
	calls := stubGh(t, folder, `{"number":12,"baseRefName":"develop","state":"OPEN"}`)
	got := Lookup{}.again(t.Context(), at)
	if got.place != at || got.found == nil || got.found.number != 12 || calls() != 1 {
		t.Errorf("found %+v after %d calls", got, calls())
	}

	old := got
	old.at = old.at.Add(-prEvery)
	for _, c := range []struct {
		name string
		last Lookup
		s    status
		due  bool
	}{
		{"first", Lookup{}, status{branch: "x", commits: true}, true},
		{"known", got, status{branch: "x", commits: true}, false},
		{"5 minutes later", old, status{branch: "x", commits: true}, true},
		{"detached", Lookup{}, status{branch: detached, commits: true}, false},
		{"no commits", Lookup{}, status{branch: "y"}, false},
		{"outside git", Lookup{}, status{}, false},
	} {
		if due := c.last.due(c.s); due != c.due {
			t.Errorf("%s: due is %t", c.name, due)
		}
	}
}

func TestBranchChangesDuringGh(t *testing.T) {
	folder := repository(t)
	commit(t, folder)
	do(t, folder, "branch", "other")
	at := place{folder, "main"}
	stub(t, "gh", `git checkout -q other; echo '{"number":12,"baseRefName":"develop","state":"OPEN"}'`)
	if got := (Lookup{}).again(t.Context(), at); got.found != nil || got.retry != prRetry {
		t.Errorf("the other branch's pull request: %+v", got)
	}
	do(t, folder, "checkout", "-q", "main")
	known := Lookup{place: at, found: &pullRequest{5, "main"}}
	if got := known.again(t.Context(), at); got.found != known.found {
		t.Errorf("what was known became %+v", got)
	}
}

func TestFailedGh(t *testing.T) {
	folder := repository(t)
	do(t, folder, "checkout", "-q", "-b", "x")
	at, x := place{folder, "x"}, status{branch: "x", commits: true}
	expect := func(what string, l Lookup, known bool, wait time.Duration) {
		t.Helper()
		if got := l.found != nil; got != known {
			t.Errorf("%s: a pull request is known: %t", what, got)
		}
		l.at = time.Now().Add(10*time.Second - wait)
		early := l.due(x)
		l.at = time.Now().Add(-wait)
		if early || !l.due(x) {
			t.Errorf("%s: the next call isn't after %v", what, wait)
		}
	}
	stubGh(t, folder, `{"number":12,"baseRefName":"develop","state":"OPEN"}`)
	answered := Lookup{}.again(t.Context(), at)
	expect("an answer", answered, true, prEvery)

	stub(t, "gh", "echo 'error connecting to api.github.com' >&2; exit 1")
	l := answered
	for _, wait := range []time.Duration{prRetry, 2 * prRetry, 4 * prRetry, 8 * prRetry, prEvery, prEvery} {
		l = l.again(t.Context(), at)
		expect("offline", l, true, wait)
	}
	expect("offline at the start", Lookup{}.again(t.Context(), at), false, prRetry)

	stub(t, "gh", `echo 'no pull requests found for branch "x"' >&2; exit 1`)
	expect("none any more", l.again(t.Context(), at), false, prEvery)
}
