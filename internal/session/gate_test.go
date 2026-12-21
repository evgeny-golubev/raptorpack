package session

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// gateSession has 100 checks: more than fit in two rows of cells at 40 columns,
// but not at 80.
func gateSession() Snapshot {
	gate := transcript.Gate{
		Total:    100,
		Verdicts: map[string]int{"allowed": 60, "classifier": 28, "you": 10, "denied": 2},
		Families: map[string]int{"file": 60, "shell": 30, "other": 10},
	}
	for i := range 100 {
		c := transcript.Check{Verdict: "allowed", Family: "file", Tool: "Read", Target: fmt.Sprintf("src/page%d.ts", i), Sub: i%9 == 0}
		switch i % 10 {
		case 2, 5, 8:
			c.Family, c.Tool, c.Target = "shell", "Bash", fmt.Sprintf("npm test -- page%d --reporter=dot --coverage --run", i)
			c.Verdict = "classifier"
		case 7:
			c.Family, c.Tool, c.Target = "other", "WebFetch", "docs.example.com"
			c.Verdict = "you"
		}
		if i == 45 || i == 95 {
			c.Verdict = "denied"
		}
		gate.Checks = append(gate.Checks, c)
	}
	return Snapshot{Agent: agent.Claude, Gate: gate}
}

func planSession() Snapshot {
	plan := &transcript.PlanView{Name: "20261202-tabs", State: "running", Phase: "review 2: Smells", Done: 9, Total: 24}
	for i := 1; i <= 12; i++ {
		state := "waiting"
		if i <= 4 {
			state = "done"
		} else if i == 5 {
			state = "running"
		}
		plan.Tasks = append(plan.Tasks, transcript.PlanTask{ID: fmt.Sprint(i), Title: fmt.Sprintf("Draw part %d of the tab bar and its keys", i), State: state})
	}
	return Snapshot{Agent: agent.Claude, Plan: plan}
}

func TestGateGolden(t *testing.T) {
	s := gateSession()
	golden(t, "gate_closed", s, view{}, gateBox)
	golden(t, "gate_open", s, view{Pane: Pane{Open: map[string]bool{GatePrefix + "shell": true}}}, gateBox)
	golden(t, "gate_folded", s, view{Pane: Pane{Folded: map[string]bool{"Gate": true}}}, gateBox)
	golden(t, "gate_empty", Snapshot{Agent: agent.Claude}, view{}, gateBox)
}

func TestPlanGolden(t *testing.T) {
	s := planSession()
	golden(t, "plan_open", s, view{}, planBox)
	golden(t, "plan_folded", s, view{Pane: Pane{Folded: map[string]bool{"Plan": true}}}, planBox)
	golden(t, "plan_empty", Snapshot{Agent: agent.Claude}, view{}, planBox)
}

func TestGateBox(t *testing.T) {
	s := Snapshot{Gate: transcript.Gate{
		Checks: []transcript.Check{
			{Verdict: "classifier", Family: "shell", Tool: "Bash", Target: "npm test"},
			{Verdict: "allowed", Family: "file", Tool: "Read", Target: "/r/a.lua"},
			{Verdict: "you", Family: "other", Tool: "WebFetch", Target: "a.example"},
			{Verdict: "denied", Family: "shell", Tool: "Bash", Target: "curl x"},
			{Verdict: "allowed", Family: "file", Tool: "Read", Target: "/r/b.lua", Sub: true},
		},
		Total:    5,
		Verdicts: map[string]int{"allowed": 2, "classifier": 1, "you": 1, "denied": 1},
		Families: map[string]int{"file": 2, "shell": 2, "other": 1},
	}}
	v := view{cols: 60, now: testNow, Pane: Pane{Open: map[string]bool{GatePrefix + "shell": true}}}
	rows := gateBox(&s, v)
	text := ui.Plain(rows)
	has(t, text, "GATE · permissions")
	has(t, text, "5 checks")
	has(t, text, "⣿⣿⣿✗⣿")
	has(t, text, "■ 2 allowed  ■ 1 classifier  ■ 1 you  ✗ 1 denied")
	has(t, text, "f: file 2  s: shell 2  o: other 1")
	if denied, passed := strings.Index(text, "✗ Bash curl x"), strings.Index(text, "✓ Bash npm test"); denied < 0 || passed < denied {
		t.Errorf("not the shell checks, newest first:\n%s", text)
	}
	hasnt(t, text, "/r/a.lua")

	for id, want := range map[string]string{"file": "f: file 2", "shell": "s: shell 2", "other": "o: other 1"} {
		equal(t, "a click on "+id, clicked(rows, GatePrefix+id), want)
	}
	for _, row := range rows {
		for _, span := range row {
			if strings.HasPrefix(span.ID, GatePrefix) {
				equal(t, span.ID+" highlighted", span.Style.Reverse, span.ID == GatePrefix+"shell")
			}
		}
	}
	cells := rows[1][1:6]
	equal(t, "classifier", cells[0].Style, ui.Style{Colour: ui.Aqua})
	equal(t, "allowed", cells[1].Style, ui.Style{Colour: ui.Mint})
	equal(t, "you", cells[2].Style, ui.Style{Colour: ui.Blue})
	equal(t, "denied", cells[3], ui.Text("✗", ui.Style{Colour: ui.Red}))
	equal(t, "a subagent's", cells[4].Style, ui.Style{Colour: ui.Mint, Dim: true})

	none := gateVerdicts(map[string]int{"allowed": 1}, 60)
	equal(t, "none denied", none[0].String(), "■ 1 allowed  ■ 0 classifier  ✗ 0 denied")
	equal(t, "its mark", slices.Contains(none[0], ui.Text("✗", ui.Style{Dim: true})), true)
	gateBox(&s, view{}) // a pane without a size yet
}

func TestPlanBox(t *testing.T) {
	plan := &transcript.PlanView{Name: "20261202-tabs", State: "paused", Tasks: []transcript.PlanTask{
		{ID: "1", Title: "Read", State: "done"},
		{ID: "2", Title: "Draw", State: "running"},
		{ID: "3", Title: "Write", State: "waiting"},
	}}
	s := Snapshot{Agent: agent.Claude, Plan: plan}
	v := view{cols: 60, now: testNow}
	rows := planBox(&s, v)
	text := ui.Plain(rows)
	has(t, text, "─ paused ╮")
	has(t, text, "● 2 Draw")
	hasnt(t, text, "0/0")
	hasnt(t, text, "+")
	accent := ui.ThemeOf(agent.Claude).Accent
	equal(t, "running", rows[2][1], ui.Text("●", ui.Style{Colour: accent}))
	equal(t, "done", rows[3][1], ui.Text("✓", ui.Style{Colour: ui.Mint}))
	equal(t, "its title", rows[3][3], ui.Text("1 Read", ui.Style{Dim: true}))
	equal(t, "waiting", rows[4][1], ui.Text("○", ui.Style{Colour: ui.Grey}))

	plan.State, plan.Done, plan.Total = "done", 4, 4
	text = ui.Plain(planBox(&s, v))
	has(t, text, "✓ done ╮")
	has(t, text, strings.Repeat("▰", 20)+" 4/4")
}

func TestPlanShown(t *testing.T) {
	tasks := planSession().Plan.Tasks
	shown, done, waiting := planShown(tasks)
	equal(t, "a long plan", fmt.Sprint(len(shown), done, waiting), "7 4 1")
	equal(t, "the first", shown[0].ID, "5")
	shown, done, waiting = planShown(tasks[:8])
	equal(t, "8 tasks", fmt.Sprint(len(shown), done, waiting), "8 0 0")
	equal(t, "running first, then plan order", shown[0].ID+" "+shown[1].ID, "5 1")

	states := map[string]string{"1": "done", "2": "done", "4": "done", "6": "done", "10": "done",
		"3": "running", "11": "running", "13": "running", "14": "ready"}
	tasks = nil
	for i := 1; i <= 14; i++ {
		id := fmt.Sprint(i)
		tasks = append(tasks, transcript.PlanTask{ID: id, Title: "part", State: cmp.Or(states[id], "waiting")})
	}
	shown, done, waiting = planShown(tasks)
	var ids []string
	for _, task := range shown {
		ids = append(ids, task.ID)
	}
	equal(t, "running, ready, then waiting", strings.Join(ids, " "), "3 11 13 14 5 7 8")
	equal(t, "left out", fmt.Sprint(done, waiting), "5 2")
}
