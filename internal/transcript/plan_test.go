package transcript

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

const (
	planTestPath = "docs/plans/20261202-tabs.md"
	planTestText = "# Tabs\n\n### Task 1: Parser\n- [x] a\n#### Notes\n- [x] b\n\n### Task 2: Draw\n- [ ] a\n\n### Task 3b: Docs\n- [ ] a\n\n## Post\n- [ ] manual\n"
)

// planState is a session in root that runs a plan from second 1 of its turn.
func planState(root, args string) *State {
	s := NewState("test")
	s.Root, s.At = root, stateStamp(0)
	s.addPrompt("Run it")
	s.At = stateStamp(1)
	s.startPlan("raptorpack:exec", args)
	return s
}

func planWrite(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func planText(v *PlanView) string {
	if v == nil {
		return "none"
	}
	out := []string{v.Name, v.State, v.Phase}
	for _, task := range v.Tasks {
		out = append(out, task.ID+" "+task.Title+" "+task.State)
	}
	return strings.Join(out, "|")
}

func TestPlanView(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, planTestPath)
	planWrite(t, file, planTestText)
	start := epoch(stateStamp(0))
	worker := []*Agent{{Description: "Task 2: Draw", Start: start + 10}}
	s := planState(root, planTestPath)
	view := func(second int64, running []*Agent) string {
		return planText(s.PlanView(root, running, false, start+second))
	}

	const name = "20261202-tabs"
	v := s.PlanView(root, worker, false, start+20)
	if v == nil {
		t.Fatal("got no plan")
	}
	equal(t, "checkboxes done, without those after the tasks", v.Done, 2)
	equal(t, "checkboxes", v.Total, 4)
	equal(t, "a running plan", planText(v), name+"|running||1 Parser done|2 Draw running|3b Docs waiting")
	equal(t, "a subagent from before the plan", view(20, []*Agent{{Description: "Task 2", Start: start - 60}}),
		name+"|running||1 Parser done|2 Draw waiting|3b Docs waiting")

	equal(t, "only a description that starts with the task", view(20, []*Agent{
		{Description: "Task 3b retry: docs", Start: start + 10},
		{Description: "Review task 2: draw", Start: start + 10},
		{Description: "Task 2b: other", Start: start + 10},
	}), name+"|running||1 Parser done|2 Draw waiting|3b Docs running")

	later := planState(root, "")
	equal(t, "a plan without a path", planText(later.PlanView(root, nil, false, start+2)), "none")
	later.touchPlan(file)
	equal(t, "the path from a later call", planText(later.PlanView(root, nil, false, start+20)),
		name+"|running||1 Parser done|2 Draw waiting|3b Docs waiting")
	later.At = stateStamp(30)
	later.addPrompt("Something else")
	equal(t, "a later turn without the plan", planText(later.PlanView(root, nil, false, start+40)),
		name+"|paused||1 Parser done|2 Draw waiting|3b Docs waiting")

	s.Plan.Phase = "review 2: Smells"
	ms := int64(60000)
	s.Turn.MS = &ms
	const waiting = "|review 2: Smells|1 Parser done|2 Draw waiting|3b Docs waiting"
	equal(t, "nothing runs", view(70, nil), name+"|paused"+waiting)
	equal(t, "the agent says it works", planText(s.PlanView(root, nil, true, start+70)), name+"|running"+waiting)
	equal(t, "a quiet plan", view(700, nil), "none")
	equal(t, "a quiet plan of a working agent", planText(s.PlanView(root, nil, true, start+700)), "none")
	equal(t, "a quiet plan with a subagent", view(700, worker),
		name+"|running|review 2: Smells|1 Parser done|2 Draw running|3b Docs waiting")

	s.At = stateStamp(91)
	s.finishPlan("git mv " + planTestPath + " docs/plans/completed/")
	equal(t, "the move ends the run", s.Plan.DoneAt, start+91)
	moved := filepath.Join(root, "docs/plans/completed", filepath.Base(file))
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file, moved); err != nil {
		t.Fatal(err)
	}
	equal(t, "a moved plan", view(100, worker), name+"|done||1 Parser done|2 Draw waiting|3b Docs waiting")
	equal(t, "a moved plan after 10 minutes", view(800, worker), "none")
	equal(t, "no plan", planText(NewState("test").PlanView(root, nil, true, start)), "none")
}

func TestParsePlanDepends(t *testing.T) {
	v := parsePlan("### Task 1: A\n**Depends on:** none\n- [x] a\n\n### Task 2: B\n**Depends on:** Task 1\n- [ ] a\n\n" +
		"### Task 3: C\n**Depends on:** Task 1, Task 2\n- [ ] a\n\n### Task 4: D\n**Depends on:** none\n- [ ] a\n\n### Task 5: E\n- [ ] a\n")
	equal(t, "ready with all its dependencies done; a task without the line waits", planText(v),
		"|||1 A done|2 B ready|3 C waiting|4 D ready|5 E waiting")
	v = parsePlan("### Task 1: A\n- [x] a\n\n### Task 2: B\n- [x] a\n\n### Task 3: C\n- [ ] a\n\n" +
		"### Task 4: D\n**Depends on:** Task 1–3\n- [ ] a\n\n### Task 5: E\n**Depends on:** Task 1-2, Task 3b\n- [ ] a\n\n" +
		"### Task 3b: F\n- [x] a\n\n### Task 6: G\n**Depends on:** Task 1 - Task 2\n- [ ] a\n")
	equal(t, "ranges of tasks", planText(v), "|||1 A done|2 B done|3 C waiting|4 D waiting|5 E ready|3b F done|6 G ready")

	huge := fmt.Sprintf("Task %d–%d", math.MaxInt, math.MaxInt)
	v = parsePlan("### Task 1: A\n- [x] a\n\n### Task 2: B\n**Depends on:** " + huge + "\n- [ ] a\n\n" +
		"### Task 3: C\n**Depends on:** Task 0-" + strconv.Itoa(math.MaxInt) + ", Task 99999999999999999999-1\n- [ ] a\n\n" +
		"### Task 4: D\n**Depends on:** " + strings.Repeat("Task 1–1, ", 100000) + "Task 3b-1\n- [ ] a\n\n" +
		"### Task 5: E\n**Depends on:** " + strings.Repeat("Task 1–1000000, ", 100000) + "\n- [ ] a\n")
	equal(t, "ranges that can't be read, or are of missing tasks", planText(v), "|||1 A done|2 B waiting|3 C waiting|4 D waiting|5 E waiting")
}

func TestStartPlan(t *testing.T) {
	for _, c := range []struct{ skill, args, want string }{
		{"raptorpack:exec", planTestPath, planTestPath},
		{"rex-flow:exec", planTestPath, planTestPath}, // in a transcript from before the plugin's new name
		{"/planning:exec", "run '/src/my.md' now", "/src/my.md"},
		{"raptorpack:exec", "", ""},
		{"raptorpack:plan", "x.md", "no plan"},
		{"exec", "x.md", "no plan"},
	} {
		s := NewState("test")
		s.Root, s.At = "/src/app", stateStamp(1)
		s.startPlan(c.skill, c.args)
		got := "no plan"
		if p := s.Plan; p != nil {
			got = p.Path
			equal(t, "folder", p.Cwd, "/src/app")
			equal(t, "start", p.At, s.now())
			equal(t, "latest work", p.Last, s.now())
		}
		equal(t, c.skill+" "+c.args, got, c.want)
	}

	s := planState("/src/app", planTestPath)
	s.startPlan("raptorpack:plan", "x.md")
	equal(t, "another skill keeps the plan", s.Plan.Path, planTestPath)
}

func TestTouchPlan(t *testing.T) {
	NewState("test").touchPlan(planTestPath)

	s := planState("/src/app", "")
	start := epoch(stateStamp(0))
	touch := func(second int, texts ...string) int64 {
		s.At = stateStamp(second)
		s.touchPlan(texts...)
		return s.Plan.Last - start
	}
	equal(t, "another file", touch(2, "/src/app/README.md"), 1)
	equal(t, "the first call that names a plan", touch(3, "", "cat `/src/app/"+planTestPath+"`"), 3)
	equal(t, "its path", s.Plan.Path, "/src/app/"+planTestPath)
	equal(t, "another plan", touch(4, "docs/plans/other.md"), 3)
	equal(t, "a subagent's prompt", touch(5, "", "", "Do Task 2 of 20261202-tabs.md"), 5)
	s.At = ""
	s.touchPlan(planTestPath)
	equal(t, "an unknown time", s.Plan.Last-start, 5)
	s.Plan.DoneAt = start + 6
	equal(t, "after its end", touch(7, planTestPath), 5)
}

func TestFinishPlan(t *testing.T) {
	NewState("test").finishPlan("mv a docs/plans/completed/")
	for command, want := range map[string]bool{
		"mv " + planTestPath + " docs/plans/completed/": true,
		"cd /src && (mv x docs/plans/completed/)":       true,
		"mkdir -p docs/plans/completed;mv x $_":         true,
		"ls docs/plans/completed":                       false,
		"mv " + planTestPath + " /tmp/":                 false,
		"rmv x docs/plans/completed/":                   false,
	} {
		s := planState("/src/app", planTestPath)
		s.finishPlan(command)
		equal(t, command, s.Plan.DoneAt != 0, want)
	}
	s := planState("/src/app", "")
	s.finishPlan("mv x docs/plans/completed/")
	equal(t, "a plan without a path", s.Plan.DoneAt, 0)
}

func TestReadPlan(t *testing.T) {
	root, cwd := t.TempDir(), t.TempDir()
	plan := &Plan{Path: planTestPath, Cwd: cwd}
	read := func(root string) string {
		text, completed, ok := plan.read(root)
		switch {
		case !ok:
			return "none"
		case completed:
			return text + " completed"
		}
		return text
	}
	completed := "docs/plans/completed/" + filepath.Base(planTestPath)

	equal(t, "no file", read(root), "none")
	planWrite(t, filepath.Join(cwd, planTestPath), "cwd")
	equal(t, "the run's folder", read(root), "cwd")
	equal(t, "without a root", read(""), "cwd")
	planWrite(t, filepath.Join(root, completed), "root")
	equal(t, "the root before the run's folder", read(root), "root completed")
	planWrite(t, filepath.Join(root, planTestPath), "open")
	equal(t, "open before completed", read(root), "open")
	plan.Path = filepath.Join(cwd, planTestPath)
	equal(t, "an absolute path", read(root), "cwd")
	plan.Path = ""
	equal(t, "no path", read(root), "none")
	planWrite(t, filepath.Join(root, "notes.txt"), "notes")
	plan.Path = "notes.txt"
	equal(t, "not Markdown", read(root), "none")
}

func TestReadPlanFile(t *testing.T) {
	dir := t.TempDir()
	folder, pipe, large := filepath.Join(dir, "folder.md"), filepath.Join(dir, "pipe.md"), filepath.Join(dir, "large.md")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{folder, pipe} {
		if _, ok := readPlanFile(name); ok {
			t.Errorf("read %s", filepath.Base(name))
		}
	}
	planWrite(t, large, strings.Repeat("x", planFileLimit+1))
	text, ok := readPlanFile(large)
	equal(t, "a large file is read", ok, true)
	equal(t, "up to the limit", len(text), planFileLimit)
}
