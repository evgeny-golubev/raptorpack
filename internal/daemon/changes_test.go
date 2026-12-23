package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// changesTrial runs test in a bubble with git on PATH behind a wrapper that logs
// each call to the returned file.
func changesTrial(t *testing.T, on bool, test func(t *testing.T, f *followTrial, log string)) {
	t.Helper()
	isolate(t)
	testenv.Git(t)
	bin := os.Getenv("PATH")
	real, err := os.Readlink(filepath.Join(bin, "git"))
	uiMust(t, err, os.Remove(filepath.Join(bin, "git")))
	log := filepath.Join(t.TempDir(), "git.log")
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> %q\nexec %q \"$@\"\n", log, real)
	uiMust(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700))
	synctest.Test(t, func(t *testing.T) {
		f := newFollowTrial(t, followModel())
		f.config = func() config.Config {
			c := config.Defaults()
			if on {
				c.Plugins = []string{"changes"}
			}
			return c
		}
		test(t, f, log)
	})
}

// dirtyRepo is a repository with a commit, and then a change of file.
func dirtyRepo(t *testing.T, file string) string {
	t.Helper()
	folder := t.TempDir()
	gitDo := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", folder}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v %s", args, err, out)
		}
	}
	gitDo("init", "-q", "-b", "main")
	uiMust(t, os.WriteFile(filepath.Join(folder, file), []byte("1\n"), 0o600))
	gitDo("add", "-A")
	gitDo("commit", "-q", "-m", "first")
	uiMust(t, os.WriteFile(filepath.Join(folder, file), []byte("1\n2\n"), 0o600))
	return folder
}

func repoAgent(block string, pid int, folder string) wire.AgentPane {
	p := followAgent(block, pid)
	p.Folder = folder
	return p
}

func uncommittedFiles(d *changes.Data) []string {
	if d == nil {
		return nil
	}
	var out []string
	for _, s := range d.Scopes {
		if s.ID == "uncommitted" {
			for _, file := range s.Files {
				out = append(out, file.Mark+" "+file.Path)
			}
		}
	}
	return out
}

func gitCalls(t *testing.T, log, what string) int {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		if slices.Contains(strings.Fields(line), what) {
			n++
		}
	}
	return n
}

func TestChangesBeforeATranscript(t *testing.T) {
	changesTrial(t, true, func(t *testing.T, f *followTrial, log string) {
		repo := dirtyRepo(t, "a.go")
		f.tab(true, "a", repoAgent("a", 1, repo))
		follower := f.follow("side")
		followWait(2 * pollEvery)
		got := f.last()
		if want := []string{"M a.go"}; !slices.Equal(uncommittedFiles(got.Changes), want) {
			t.Errorf("changes %+v", got.Changes)
		}
		if got.Session != "" {
			t.Errorf("has a session: %+v", got.Snapshot)
		}
		follower.mu.Lock()
		shown := follower.shownChanges
		follower.mu.Unlock()
		if !slices.Equal(uncommittedFiles(shown), []string{"M a.go"}) {
			t.Errorf("shown changes %+v", shown)
		}
	})
}

func TestChangesOff(t *testing.T) {
	changesTrial(t, false, func(t *testing.T, f *followTrial, log string) {
		repo := dirtyRepo(t, "a.go")
		f.tab(true, "a", repoAgent("a", 1, repo))
		follower := f.follow("side")
		followWait(4 * changesEvery)
		if got := f.last(); got.Selected != "a" || got.Changes != nil {
			t.Errorf("got %+v", got.Snapshot)
		}
		follower.mu.Lock()
		shown := follower.shownChanges
		follower.mu.Unlock()
		if shown != nil {
			t.Errorf("shown changes %+v", shown)
		}
		if n := gitCalls(t, log, "diff") + gitCalls(t, log, "status"); n != 0 {
			t.Errorf("%d git calls", n)
		}
	})
}

func TestChangesWhenDue(t *testing.T) {
	changesTrial(t, true, func(t *testing.T, f *followTrial, log string) {
		repo := dirtyRepo(t, "a.go")
		path := f.write("1.jsonl", followPrompt("go"))
		f.adapter.set(func() { f.adapter.sessions[1] = agent.Session{ID: "s", Transcript: path, Folder: repo} })
		f.tab(true, "a", repoAgent("a", 1, repo))
		f.follow("side")
		followWait(time.Second)
		if !slices.Equal(uncommittedFiles(f.last().Changes), []string{"M a.go"}) {
			t.Fatalf("changes %+v", f.last().Changes)
		}
		first := gitCalls(t, log, "status") // also once the transcript was read: a new turn
		followWait(2 * time.Second)
		if n := gitCalls(t, log, "status"); n != first {
			t.Errorf("%d readings before 5 s, want %d", n, first)
		}
		f.write("1.jsonl", followPrompt("again"))
		followWait(readIdle)
		if n := gitCalls(t, log, "status"); n != first+1 {
			t.Errorf("%d readings after a new turn, want %d", n, first+1)
		}
		followWait(3 * time.Second)
		if n := gitCalls(t, log, "status"); n != first+1 {
			t.Errorf("%d readings within 5 s of the last, want %d", n, first+1)
		}
		followWait(3 * time.Second)
		if n := gitCalls(t, log, "status"); n != first+2 {
			t.Errorf("%d readings 5 s after the last, want %d", n, first+2)
		}
	})
}

func TestChangesFollowTheShownMember(t *testing.T) {
	changesTrial(t, true, func(t *testing.T, f *followTrial, log string) {
		a, b := dirtyRepo(t, "a.go"), dirtyRepo(t, "b.go")
		agents := []wire.AgentPane{repoAgent("a", 1, a), repoAgent("b", 2, b)}
		f.tab(true, "a", agents...)
		follower := f.follow("side")
		shown := func() []string {
			follower.mu.Lock()
			defer follower.mu.Unlock()
			return uncommittedFiles(follower.shownChanges)
		}
		followWait(2 * pollEvery)
		if got := shown(); !slices.Equal(got, []string{"M a.go"}) {
			t.Errorf("a: %q", got)
		}
		f.tab(true, "b", agents...)
		followWait(2 * pollEvery)
		if got := shown(); !slices.Equal(got, []string{"M b.go"}) || f.last().Selected != "b" {
			t.Errorf("b: %q", got)
		}
	})
}

func TestTurnFiles(t *testing.T) {
	hunk := []transcript.Hunk{{NewStart: 1, NewLines: 1, Lines: []string{"+x"}}}
	turn := transcript.Turn{
		Order: []string{"/r/new", "/r/gone", "/r/part", "sub/relative", "/elsewhere/x"},
		Files: map[string]*transcript.FileEdit{
			"/r/new":       {Hunks: hunk, Added: 1, Created: true},
			"/r/gone":      {Created: true, Deleted: true},
			"/r/part":      {Hunks: hunk, Added: 9, Cut: true},
			"sub/relative": {Hunks: hunk},
			"/elsewhere/x": {Hunks: hunk, Removed: 2},
		},
	}
	patch := func(name string) string {
		return fmt.Sprintf("diff --git a/%[1]s b/%[1]s\n--- a/%[1]s\n+++ b/%[1]s\n@@ -0,0 +1,1 @@\n+x\n", name)
	}
	want := []changes.TurnFile{
		{Path: "/r/new", Status: "A", Added: 1, Patch: patch("new")},
		{Path: "/r/gone", Status: "D", Cut: true},
		{Path: "/r/part", Status: "M", Added: 9, Patch: patch("part"), Cut: true},
		{Path: "/r/cwd/sub/relative", Status: "M", Patch: patch("cwd/sub/relative")},
		{Path: "/elsewhere/x", Status: "M", Removed: 2, Patch: patch("/elsewhere/x")},
	}
	if got := turnFiles(turn, "/r/cwd", "/r"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestChangesDue(t *testing.T) {
	now := time.Unix(goldenClock, 0)
	m := &member{}
	if !changesDue(m, now) {
		t.Error("never read")
	}
	m.changesAt = now
	if changesDue(m, now.Add(changesEvery-time.Millisecond)) || !changesDue(m, now.Add(changesEvery)) {
		t.Error("the 5 s")
	}
	m.view = &view{state: &transcript.State{Turn: transcript.Turn{Seq: 3}}}
	if !changesDue(m, now) {
		t.Error("a new turn")
	}
	m.changesSeq = 3
	m.view.state.Turn.Edits = 1
	if !changesDue(m, now) {
		t.Error("a new edit")
	}
}
