package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

func TestGatherGitAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		runs, answer := 0, ""
		s := &sources{git: func(context.Context, string) (string, error) {
			if runs++; answer == "" {
				return "", errors.New("no repository")
			}
			return answer, nil
		}}
		g := s.gitState(t.Context(), gitState{}, "/src/new")
		g = s.gitState(t.Context(), g, "/src/new")
		if runs != 1 || g.root != "/src/new" || g.branch != "" {
			t.Errorf("no repository: %d runs, %+v", runs, g)
		}
		answer = fmt.Sprintf("/src/trees/feat-ui\n%s\n/src/app/.git\nfeat/ui\n", dir)
		time.Sleep(gitAgain)
		g = s.gitState(t.Context(), g, "/src/new")
		if runs != 2 || g.root != "/src/trees/feat-ui" || g.worktree != "feat-ui" || g.repo != "app" || g.branch != "feat/ui" {
			t.Errorf("a worktree: %d runs, %+v", runs, g)
		}

		for _, c := range []struct{ head, want string }{
			{"ref: refs/heads/fix/it\n", "fix/it"},
			{"0123456789abcdef\n", "HEAD"},
			{"ref: refs/heads/.invalid\n", ""},
			{"", ""},
		} {
			if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte(c.head), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := gitHead(dir); got != c.want {
				t.Errorf("HEAD %q gives %q", c.head, got)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/next"), 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(gitAgain)
		if g = s.gitState(t.Context(), g, "/src/new"); runs != 2 || g.branch != "next" {
			t.Errorf("another branch: %d runs, %+v", runs, g)
		}
	})
}

func TestGatherRealGit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git isn't installed")
	}
	p := isolate(t)
	t.Setenv("PATH", filepath.Dir(git))
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app, tree := filepath.Join(folder, "app"), filepath.Join(folder, "tree")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", app},
		{"-C", app, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "--allow-empty", "-m", "first"},
		{"-C", app, "worktree", "add", "-q", "-b", "fix", tree},
	} {
		if out, err := exec.Command(git, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", args[0], err, out)
		}
	}
	s := newSources(p)
	if len(s.adapters) != 6 {
		t.Errorf("%d adapters", len(s.adapters))
	}
	if g := s.gitState(t.Context(), gitState{}, app); g.root != app || g.branch != "main" || g.worktree != "" {
		t.Errorf("the repository: %+v", g)
	}
	if g := s.gitState(t.Context(), gitState{}, tree); g.root != tree || g.branch != "fix" || g.worktree != "tree" || g.repo != "app" {
		t.Errorf("the worktree: %+v", g)
	}
}

// gatherView is a view with a read transcript of these lines.
func gatherView(t *testing.T, f *followTrial, kind agent.Kind, lines ...string) *view {
	t.Helper()
	path := f.write("main.jsonl", lines...)
	v := newView(kind, &agent.Session{Transcript: path, Folder: "/src/app"})
	gatherRead(t, v)
	return v
}

func gatherRead(t *testing.T, v *view) {
	t.Helper()
	for more := true; more; {
		more, _ = v.read()
	}
	if v.err != nil {
		t.Fatal(v.err)
	}
}

func gatherAgents(v *view, found ...agent.Subagent) string {
	v.list(found)
	for len(v.unread) > 0 {
		v.readAgent()
	}
	var out []string
	for _, a := range v.lanes {
		out = append(out, fmt.Sprintf("%s:%s:%d:%v", a.ID, a.Description, a.Steps, a.Finished))
	}
	return strings.Join(out, " ")
}

func gatherStep(at int) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-11T10:00:%02dZ","message":{"role":"assistant","content":[{"type":"tool_use","id":"t%d","name":"Read","input":{"file_path":"/a"}}]}}`, at, at)
}

func TestGatherSubagents(t *testing.T) {
	f := newFollowTrial(t, followModel())
	v := gatherView(t, f, agent.Claude, followPrompt("go"))
	one := agent.Subagent{ID: "x", Description: "one", Transcript: f.write("one.jsonl", gatherStep(2))}
	two := agent.Subagent{ID: "x", Description: "two", Transcript: f.write("two.jsonl", gatherStep(1))}
	if got := gatherAgents(v, one, two); got != "x:two:1:false x:one:1:false" {
		t.Errorf("two with one ID, by their start: %s", got)
	}
	one.Finished = true
	f.write("one.jsonl", gatherStep(3))
	if got := gatherAgents(v, one, two); got != "x:two:1:false x:one:2:true" {
		t.Errorf("one finished: %s", got)
	}
	if len(v.finishedIDs()) != 0 {
		t.Error("an ID counts as finished while one with it runs")
	}
	two.Finished = true
	gatherAgents(v, one, two)
	if !v.finishedIDs()["x"] {
		t.Error("both finished, but not their ID")
	}
	// The adapter only names a finished one.
	f.write("one.jsonl", gatherStep(4))
	if got := gatherAgents(v, agent.Subagent{ID: "x", Transcript: one.Transcript, Finished: true}); got != "x:two:1:true x:one:2:true" {
		t.Errorf("a finished one was read again: %s", got)
	}
}

func TestGatherManySubagents(t *testing.T) {
	f := newFollowTrial(t, followModel())
	v := gatherView(t, f, agent.Codex, `{}`)
	var found []agent.Subagent
	for i := range agentsKept + 2 {
		id := fmt.Sprintf("a%02d", i)
		found = append(found, agent.Subagent{ID: id, Finished: true})
		v.list(found[i:])
		v.agents[i].Last = int64(i + 1)
	}
	gatherAgents(v, found...)
	if len(v.lanes) != agentsKept || !v.agents[0].pruned || !v.agents[1].pruned || v.agents[2].pruned {
		t.Errorf("%d lanes", len(v.lanes))
	}
	found[0].Finished, found[0].Description = false, "more work"
	if got := gatherAgents(v, found...); len(v.lanes) != agentsKept+1 || !strings.Contains(got, "a00:more work:0:false") {
		t.Errorf("a forgotten one works again: %s", got)
	}
	v.state.SubagentStatus["a00"] = "completed"
	if got := gatherAgents(v, found...); strings.Contains(got, "false") {
		t.Errorf("its parent says that it's done: %s", got)
	}
}

func TestGatherTeammate(t *testing.T) {
	f := newFollowTrial(t, followModel())
	v := gatherView(t, f, agent.Claude, followPrompt("go"))
	ann := agent.Subagent{ID: "a1", Teammate: "ann", Finished: true, Transcript: f.write("ann.jsonl", gatherStep(5))}
	if got := gatherAgents(v, ann); got != "a1::1:false" {
		t.Errorf("before its report: %s", got)
	}
	v.state.TeammateReport["ann"] = v.agents[0].Last
	if got := gatherAgents(v, ann); got != "a1::1:true" || len(v.finishedIDs()) != 0 {
		t.Errorf("after its report: %s", got)
	}
	f.write("ann.jsonl", strings.Replace(gatherStep(59), "2026", "2099", 1))
	if got := gatherAgents(v, ann); got != "a1::2:false" {
		t.Errorf("with more work: %s", got)
	}
}

func TestGatherRewrittenTranscript(t *testing.T) {
	f := newFollowTrial(t, followModel())
	v := gatherView(t, f, agent.Claude, followPrompt("one"), followPrompt("two"))
	gatherAgents(v, agent.Subagent{ID: "x"})
	v.ended["b1"] = true
	old := v.state
	if err := os.WriteFile(v.path, []byte(followPrompt("new")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if more, changed := v.read(); !more || changed || v.state != old {
		t.Error("the old picture doesn't stay until the file is read again")
	}
	gatherRead(t, v)
	if len(v.state.Prompts) != 1 || v.state.Root != "/src/app" || len(v.agents)+len(v.lanes)+len(v.ended) != 0 {
		t.Errorf("after the rewrite: %d prompts in %q", len(v.state.Prompts), v.state.Root)
	}
}

func TestGatherTasksWithOneShell(t *testing.T) {
	f := newFollowTrial(t, followModel())
	v := gatherView(t, f, agent.Claude, followPrompt("go"))
	now := time.Now().Unix()
	for i, id := range []string{"gone", "live"} {
		task := v.state.TasksBG[id]
		task.ID, task.Name, task.At = id, id, now-100-int64(i)
		v.state.TasksBG[id] = task
	}
	v.ended["gone"] = true
	v.matchTasks(1, map[int]agent.Process{9: {Parent: 1, Started: now - 101, Argv0: "zsh"}})
	if got := v.liveProcesses(); len(got) != 1 || got[0].ID != "live" || v.ended["live"] {
		t.Errorf("an ended task took the shell of another: %+v", got)
	}
	if len(v.state.TasksBG) != 2 {
		t.Error("the parser lost a task")
	}
}

// A pane that closes while ps runs is no reason for the others to go without.
func TestGatherCancelledProcesses(t *testing.T) {
	runs := 0
	s := &sources{processes: func(ctx context.Context, _ int) (map[int]agent.Process, error) {
		runs++
		return map[int]agent.Process{1: {}}, ctx.Err()
	}}
	closing, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.allProcesses(closing); !errors.Is(err, context.Canceled) {
		t.Errorf("the pane that closes: %v", err)
	}
	for range 2 {
		if running, err := s.allProcesses(t.Context()); err != nil || len(running) != 1 {
			t.Errorf("another pane: %v, %v", running, err)
		}
	}
	if runs != 2 {
		t.Errorf("%d runs", runs)
	}
}

func TestShellAges(t *testing.T) {
	const now = 100_000
	running := map[int]agent.Process{
		100: {Parent: 1, Started: now - 3600, Argv0: "/bin/zsh"},
		200: {Parent: 100, Started: now - 600, Argv0: "/Applications/Claude"},
		300: {Parent: 200, Started: now - 125, Argv0: "/bin/zsh"},
		301: {Parent: 300, Started: now - 125, Argv0: "npm"},
		302: {Parent: 301, Started: now - 124, Argv0: "sh"},
		310: {Parent: 200, Started: now - 30, Argv0: "-bash"},
		320: {Parent: 200, Started: now - 5, Argv0: "/opt/my tools/fish"},
		330: {Parent: 200, Started: now - 120, Argv0: "caffeinate"},
		400: {Parent: 1, Started: now - 300, Argv0: "/bin/zsh"},
	}
	ages := shellAges(200, running, now)
	if !slices.Equal(ages, []int64{5, 30, 125}) {
		t.Errorf("the agent's own shells: %v", ages)
	}
	if none := shellAges(301, nil, now); len(none) != 0 {
		t.Errorf("without processes: %v", none)
	}

	tasks := map[string]transcript.BackgroundTask{}
	for id, task := range map[string]transcript.BackgroundTask{
		"dev":     {Name: "npm run dev", At: now - 127},
		"watch":   {Name: "Watch the build", At: now - 31, Monitor: true, Expires: now + 60},
		"expired": {Name: "Expired watch", At: now - 6, Monitor: true, Expires: now - 1},
		"gone":    {Name: "ended while Claude restarted", At: now - 300},
		"second":  {Name: "shares the shell of dev", At: now - 128},
	} {
		task.ID = id
		tasks[id] = task
	}
	var names []string
	for _, task := range transcript.RunningTasks(tasks, now, ages) {
		names = append(names, task.Name)
	}
	if got := strings.Join(names, ", "); got != "Watch the build, npm run dev" {
		t.Errorf("tasks with a shell of their own: %s", got)
	}
}
