package transcript

import (
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	planRecent    = 600     // seconds that a finished or quiet plan stays on show
	planFileLimit = 1 << 20 // bytes read of a plan file
)

var (
	planSkills    = set("raptorpack:exec rex-flow:exec planning:exec") // the plugin was rex-flow up to 2.0.0-beta.3
	planArg       = regexp.MustCompile(`[^\s\v'"]+\.md`)
	planMention   = regexp.MustCompile("[^\\s\\v'\"`]*docs/plans/[A-Za-z0-9._-]+\\.md")
	planMove      = regexp.MustCompile(`(?:^|[\s\v;&(])mv[\s\v]`)
	planHeading   = regexp.MustCompile(`^###?[\s\v]`)
	planTask      = regexp.MustCompile(`^###[\s\v]+Task[\s\v]+([A-Za-z0-9]+):[\s\v]*(.*?)[\s\v]*$`)
	planCheckbox  = regexp.MustCompile(`^[\s\v]*[-*][\s\v]+\[([ xX])\]`)
	planAgentTask = regexp.MustCompile(`^[\s\v]*[Tt]ask[\s\v]+([A-Za-z0-9]+)(?:[:\s\v]|$)`)
	planDepends   = regexp.MustCompile(`^[\s\v]*\*\*Depends on:\*\*(.*)`)
	planDependsOn = regexp.MustCompile(`Task[\s\v]+([A-Za-z0-9]+)(?:[\s\v]*[-–][\s\v]*(?:Task[\s\v]+)?([0-9]+))?`)
)

// PlanView is what the PLAN box shows.
type PlanView struct {
	Name  string     `json:"name"`
	State string     `json:"state"` // running, paused or done
	Phase string     `json:"phase,omitempty"`
	Done  int        `json:"done"` // checkboxes
	Total int        `json:"total"`
	Tasks []PlanTask `json:"tasks,omitempty"`
}

type PlanTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"` // done, running, ready (all its dependencies are done) or waiting
}

// startPlan notes that a skill started, with or without a leading "/". Only an
// exec skill runs a plan; without a path in args, touchPlan finds it.
func (s *State) startPlan(skill, args string) {
	if !planSkills[strings.TrimPrefix(skill, "/")] {
		return
	}
	now := s.now()
	s.Plan = &Plan{Path: strings.Clone(planArg.FindString(args)), Cwd: s.Root, At: now, Last: now}
}

// touchPlan notes a tool call, which works on the plan when one of its texts
// names the plan's file: the call's file path, command or prompt.
func (s *State) touchPlan(texts ...string) {
	p := s.Plan
	if p == nil || p.DoneAt != 0 {
		return
	}
	text := strings.Join(texts, "\n")
	if p.Path == "" {
		// A copy, or the whole text would stay in memory.
		p.Path = strings.Clone(planMention.FindString(text))
	}
	if now := s.now(); p.Path != "" && now != 0 && strings.Contains(text, path.Base(p.Path)) {
		p.Last = now
	}
}

// finishPlan notes a command that succeeded, which ends the run when it moves
// the plan to completed/.
func (s *State) finishPlan(command string) {
	p := s.Plan
	if p != nil && p.Path != "" && p.DoneAt == 0 && strings.Contains(command, "plans/completed") && planMove.MatchString(command) {
		p.DoneAt = s.now()
	}
}

// PlanView is the plan on show, or nil when it neither runs nor just ended.
// root is the agent's repository or worktree, running its subagents that run,
// and working whether the agent itself says that it works.
func (s *State) PlanView(root string, running []*Agent, working bool, now int64) *PlanView {
	p := s.Plan
	if p == nil {
		return nil
	}
	// The agent can work without a new turn: a task notice wakes Claude.
	active := s.Turn.Running() && p.Last >= s.Turn.At || working && now-p.Last <= planRecent
	runningTasks := map[string]bool{}
	for _, a := range running {
		if a.Start < p.At-5 {
			continue
		}
		active = true
		if m := planAgentTask.FindStringSubmatch(a.Description); m != nil {
			runningTasks[m[1]] = true
		}
	}
	last := p.Last
	if p.DoneAt != 0 {
		last = p.DoneAt
	}
	recent := now-last <= planRecent
	if !recent && !active {
		return nil
	}
	text, completed, ok := p.read(root)
	if !ok || completed && !recent {
		return nil
	}

	view := parsePlan(text)
	view.Name = strings.TrimSuffix(path.Base(p.Path), ".md")
	switch {
	case completed:
		view.State = "done"
	case active:
		view.State = "running"
	default:
		view.State = "paused"
	}
	if !completed {
		view.Phase = p.Phase
		for i := range view.Tasks {
			if t := &view.Tasks[i]; t.State != "done" && runningTasks[t.ID] {
				t.State = "running"
			}
		}
	}
	return view
}

// read is the plan file's text, from root or else from the folder the run
// started in, and whether it is in completed/.
func (p *Plan) read(root string) (text string, completed, ok bool) {
	if !strings.HasSuffix(p.Path, ".md") {
		return "", false, false
	}
	bases := []string{root, p.Cwd}
	if path.IsAbs(p.Path) {
		bases = []string{"/"}
	}
	dir, file := path.Split(p.Path)
	for _, base := range bases {
		if base == "" {
			continue
		}
		if text, ok := readPlanFile(path.Join(base, p.Path)); ok {
			return text, false, true
		}
		if text, ok := readPlanFile(path.Join(base, dir, "completed", file)); ok {
			return text, true, true
		}
	}
	return "", false, false
}

func readPlanFile(name string) (string, bool) {
	f, _, err := OpenFile(name)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, planFileLimit))
	return string(data), err == nil
}

// parsePlan reads a plan's "### Task N: title" sections with their checkboxes
// and "**Depends on:**" lines. A section ends at the next ## or ### heading.
func parsePlan(text string) *PlanView {
	view := &PlanView{}
	done, total := 0, 0 // of the open section
	inTask := false
	needs := map[int][]planNeed{} // by task index; a task without the line has none
	closeTask := func() {
		if inTask && total > 0 && done == total {
			view.Tasks[len(view.Tasks)-1].State = "done"
		}
		inTask, done, total = false, 0, 0
	}
	for line := range strings.SplitSeq(text, "\n") {
		if planHeading.MatchString(line) {
			closeTask()
			if m := planTask.FindStringSubmatch(line); m != nil {
				view.Tasks = append(view.Tasks, PlanTask{ID: m[1], Title: m[2], State: "waiting"})
				inTask = true
			}
			continue
		}
		if !inTask {
			continue
		}
		if m := planDepends.FindStringSubmatch(line); m != nil {
			deps := []planNeed{}
			for _, dep := range planDependsOn.FindAllStringSubmatch(m[1], -1) {
				deps = append(deps, planNeed{first: dep[1], last: dep[2]})
			}
			needs[len(view.Tasks)-1] = deps
		}
		if m := planCheckbox.FindStringSubmatch(line); m != nil {
			total++
			view.Total++
			if m[1] != " " {
				done++
				view.Done++
			}
		}
	}
	closeTask()
	markReady(view.Tasks, needs)
	return view
}

// planNeed is a task, or with last the tasks from first to last, as in
// "Task 1–16".
type planNeed struct{ first, last string }

// markReady marks the waiting tasks whose dependencies are all done as ready.
// A range is done when each number in it is a done task, so one that can't be
// read keeps its task waiting.
func markReady(tasks []PlanTask, needs map[int][]planNeed) {
	finished := map[string]bool{}
	var doneNumbers []int // sorted, each once
	for _, t := range tasks {
		finished[t.ID] = t.State == "done"
	}
	for id, done := range finished {
		if n, err := strconv.Atoi(id); done && err == nil && strconv.Itoa(n) == id {
			doneNumbers = append(doneNumbers, n)
		}
	}
	slices.Sort(doneNumbers)
	done := func(need planNeed) bool {
		if need.last == "" {
			return finished[need.first]
		}
		from, err1 := strconv.Atoi(need.first)
		to, err2 := strconv.Atoi(need.last)
		if err1 != nil || err2 != nil || to < from {
			return false
		}
		start, _ := slices.BinarySearch(doneNumbers, from)
		end, found := slices.BinarySearch(doneNumbers, to)
		if found {
			end++
		}
		return end-start == to-from+1 // false also when it overflows
	}
	for i, deps := range needs {
		if tasks[i].State == "waiting" && !slices.ContainsFunc(deps, func(n planNeed) bool { return !done(n) }) {
			tasks[i].State = "ready"
		}
	}
}
