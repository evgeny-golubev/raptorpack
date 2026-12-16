package session

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

func boxesOpen(ids ...string) view {
	v := view{cols: 60, now: testNow, Pane: Pane{Open: map[string]bool{}}}
	for _, id := range ids {
		v.Open[id] = true
	}
	return v
}

// boxesStyle is the style of the first span with this text.
func boxesStyle(t *testing.T, rows []ui.Row, text string) ui.Style {
	t.Helper()
	for _, row := range rows {
		for _, span := range row {
			if span.Text() == text {
				return span.Style
			}
		}
	}
	t.Errorf("no span %q in:\n%s", text, ui.Plain(rows))
	return ui.Style{}
}

// boxesAgents are a finished, a quiet and a running one.
func boxesAgents() []*transcript.Agent {
	return []*transcript.Agent{
		{ID: "a1", Description: "Review the parser", Type: "Explore", Finished: true, Start: ago(50), Last: ago(8),
			Steps: 2, Context: 12000, Tools: []string{"Read /r/a.lua", "TodoWrite"},
			Answer: "All good. " + strings.Repeat("The parser keeps half a line until the rest of it comes. ", 5)},
		{ID: "a2", Description: "Map the hooks", Start: ago(20), Last: ago(10)},
		{ID: "t1", Description: "Translate listings", Start: ago(950), Last: ago(850)},
	}
}

func TestAgentsGolden(t *testing.T) {
	s := Snapshot{Agent: agent.Claude, Agents: boxesAgents()}
	golden(t, "agents_closed", s, view{}, agentsBox)
	golden(t, "agents_open", s, boxesOpen(AgentPrefix+"a1", AgentPrefix+"a2"), agentsBox)
	golden(t, "agents_folded", s, view{Pane: Pane{Folded: map[string]bool{"Agents": true}}}, agentsBox)
	golden(t, "agents_none", Snapshot{}, view{}, agentsBox)
}

func TestAgentsBox(t *testing.T) {
	s := Snapshot{Agent: agent.Claude, Agents: boxesAgents()[:2]}
	rows := agentsBox(&s, boxesOpen(AgentPrefix+"a1"))
	text := ui.Plain(rows)
	for _, part := range []string{"AGENTS · 1 running", "2 total", "✓ 1: Review the", "● 2: Map the", " 0:42 ", " 0:20 ",
		"Explore  ctx 12k  2 steps", "› Read /r/a.lua", "All good."} {
		has(t, text, part)
	}
	equal(t, "newest first", strings.Index(text, "2: Map the") < strings.Index(text, "1: Review the"), true)
	lane := clicked(rows, AgentPrefix+"a1")
	has(t, lane, "1: Review the")
	hasnt(t, lane, "Explore")

	colour := ui.ThemeOf(agent.Claude).Agent
	equal(t, "running, an even second", boxesStyle(t, rows, "●"), ui.Style{Colour: colour, Bold: true})
	v := boxesOpen()
	v.now = testNow.Add(time.Second)
	equal(t, "running, an odd second", boxesStyle(t, agentsBox(&s, v), "●"), ui.Style{Colour: colour})
	equal(t, "done", boxesStyle(t, rows, "✓"), ui.Style{Colour: ui.Mint})
	equal(t, "a tool's target", boxesStyle(t, rows, " /r/a.lua"), ui.Style{Dim: true})

	s.Agents[0].Tools = []string{"\x1b]0;hidden words\aRead /r/b.lua"}
	text = ui.Plain(agentsBox(&s, boxesOpen(AgentPrefix+"a1")))
	has(t, text, "› Read /r/b.lua")
	hasnt(t, text, "words")

	s.Agents = boxesAgents()
	text = ui.Plain(agentsBox(&s, boxesOpen()))
	for _, part := range []string{"AGENTS · 1 running", "3 total", "○ 1: Translate", " 1:40 "} {
		has(t, text, part)
	}
	equal(t, "the snapshot's own order", s.Agents[0].ID, "a1")

	v = boxesOpen()
	v.cols = 30
	text = ui.Plain(agentsBox(&s, v))
	has(t, text, "▾ AGENTS")
	hasnt(t, text, "╭")
}

func TestAgentsShown(t *testing.T) {
	for _, c := range []struct {
		past, live int
		want       string
	}{
		{9, 0, "9 8 7 6 5"},
		{9, 2, "11 10 9 8 7"},
		{9, 7, "16 15 14 13 12 11 10"},
		{1, 1, "2 1"},
	} {
		var s Snapshot
		for i := range c.past + c.live {
			s.Agents = append(s.Agents, &transcript.Agent{ID: fmt.Sprint(i + 1), Description: "job",
				Start: ago(int64(100 - i)), Last: ago(50), Finished: i < c.past})
		}
		var shown []string
		for _, row := range agentsBox(&s, boxesOpen()) {
			if id, ok := strings.CutPrefix(row[0].ID, AgentPrefix); ok {
				shown = append(shown, id)
			}
		}
		equal(t, fmt.Sprintf("%d past, %d live", c.past, c.live), strings.Join(shown, " "), c.want)
	}

	// One that runs shows also behind newer ones that are done.
	s := Snapshot{Agents: []*transcript.Agent{{ID: "old", Start: ago(5000), Last: ago(5)}}}
	for i := range 6 {
		s.Agents = append(s.Agents, &transcript.Agent{ID: fmt.Sprint(i), Start: ago(100), Last: ago(50), Finished: true})
	}
	has(t, clicked(agentsBox(&s, boxesOpen()), AgentPrefix+"old"), "● 1: agent")
}

func TestAgentsTimes(t *testing.T) {
	draw := func(agents ...transcript.Agent) string {
		var s Snapshot
		for i := range agents {
			s.Agents = append(s.Agents, &agents[i])
		}
		return ui.Plain(agentsBox(&s, boxesOpen()))
	}
	equal(t, "older than a day", draw(transcript.Agent{Finished: true, Start: ago(86401), Last: ago(86401)}), "")
	has(t, draw(transcript.Agent{Finished: true, Start: ago(86400), Last: ago(86400)}), "AGENTS · 0 running")
	has(t, draw(transcript.Agent{Start: ago(90000), Last: ago(5)}), "AGENTS · 1 running")

	has(t, draw(transcript.Agent{Start: ago(36000), Last: ago(5)}), "━10:00:00 │")
	has(t, draw(transcript.Agent{Start: ago(-5), Last: ago(-5)}), "━···")
	text := draw(transcript.Agent{Description: "new"}, transcript.Agent{Description: "old", Start: ago(9), Last: ago(9)})
	has(t, text, "● 2: new")
	has(t, text, "● 1: old")
	has(t, text, "····         │")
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
	ages := ShellAges(200, running, now)
	equal(t, "only the agent's own shells", fmt.Sprint(ages), "[5 30 125]")
	equal(t, "another process", len(ShellAges(301, map[int]agent.Process{}, now)), 0)

	state := transcript.NewState("claude")
	for id, task := range map[string]transcript.BackgroundTask{
		"dev":     {Name: "npm run dev", At: now - 127},
		"watch":   {Name: "Watch the build", At: now - 31, Monitor: true, Expires: now + 60},
		"expired": {Name: "Expired watch", At: now - 6, Monitor: true, Expires: now - 1},
		"gone":    {Name: "ended while Claude restarted", At: now - 300},
		"second":  {Name: "shares the shell of dev", At: now - 128},
	} {
		task.ID = id
		state.TasksBG[id] = task
	}
	var names []string
	for _, task := range state.RunningTasks(now, ages) {
		names = append(names, task.Name)
	}
	equal(t, "tasks with a shell of their own", strings.Join(names, ", "), "Watch the build, npm run dev")
}

func TestProcessesGolden(t *testing.T) {
	s := Snapshot{Processes: []transcript.BackgroundTask{
		{Name: "Watch the build", At: ago(31), Monitor: true},
		{Name: "npm run dev", At: ago(125)},
		{Name: "TOKEN=••• ./batch.sh --all --region eu-west-1 --region us-east-1 --retries 3 --verbose", At: ago(3725)},
	}}
	golden(t, "processes_running", s, view{}, processesBox)
	golden(t, "processes_folded", s, view{Pane: Pane{Folded: map[string]bool{"Processes": true}}}, processesBox)
	golden(t, "processes_none", Snapshot{}, view{}, processesBox)

	rows := processesBox(&s, boxesOpen())
	text := ui.Plain(rows)
	has(t, text, "PROCESSES · 3 running")
	has(t, text, "● npm run dev  shell")
	has(t, text, "● Watch the build  monitor")
	has(t, text, " 2:05 ")
	equal(t, "a monitor's mark", boxesStyle(t, rows, "●"), ui.Style{Colour: ui.Blue, Bold: true})
	equal(t, "a shell's tag", boxesStyle(t, rows, "  shell"), ui.Style{Colour: ui.Mint})
}

func TestOpenGolden(t *testing.T) {
	s := Snapshot{
		Questions: []string{"Plan awaiting approval: Tabbed panel", "Should the panel keep its scroll position when you come back to a tab, or start at the top?"},
		Tasks:     []transcript.Task{{Text: "Draw the tab bar", Status: "in_progress"}, {Text: "Write the tests for every tab and for the keys that switch between them", Status: "pending"}},
	}
	golden(t, "open_items", s, view{}, openBox)
	golden(t, "open_folded", s, view{Pane: Pane{Folded: map[string]bool{"Open": true}}}, openBox)
	golden(t, "open_none", Snapshot{}, view{}, openBox)

	rows := openBox(&s, boxesOpen())
	equal(t, "a question's mark", boxesStyle(t, rows, "?"), ui.Style{Colour: ui.Yellow})
	equal(t, "a started task's mark", boxesStyle(t, rows, "▸"), ui.Style{Colour: ui.Yellow})
	equal(t, "a waiting task's mark", boxesStyle(t, rows, "○"), ui.Style{})
}

// boxesReceipt has more tests and failed commands than are listed.
func boxesReceipt() Snapshot {
	state := transcript.NewState("claude")
	for i := range 12 {
		state.Tests = append(state.Tests, transcript.TestRun{Command: fmt.Sprintf("go test ./internal/p%d", i+1), OK: i%4 != 3})
		state.Failures = append(state.Failures, transcript.Failure{Command: fmt.Sprintf("make step%d", i+1), Error: fmt.Sprintf("exit status %d", i+1)})
	}
	var s Snapshot
	s.Fill(nil, state)
	s.Agent = agent.Claude
	s.Turn = Turn{At: ago(400), MS: ptr[int64](157_000), Agents: 1, Edits: 4, Errors: 1}
	return s
}

func TestReceiptGolden(t *testing.T) {
	s := boxesReceipt()
	golden(t, "receipt_finished", s, view{}, receiptBox)
	golden(t, "receipt_tests", s, boxesOpen(ShowPrefix+"tests"), receiptBox)
	golden(t, "receipt_failed", s, boxesOpen(ShowPrefix+"failed"), receiptBox)
	folded := boxesOpen(ShowPrefix + "tests")
	folded.Folded = map[string]bool{"Receipt": true}
	golden(t, "receipt_folded", s, folded, receiptBox)
	golden(t, "receipt_running", Snapshot{Agent: agent.Claude, Turn: Turn{At: ago(30)}}, view{}, receiptBox)
	golden(t, "receipt_none", Snapshot{}, view{}, receiptBox)
}

func TestReceiptBox(t *testing.T) {
	s := sent(t, boxesReceipt())
	rows := receiptBox(&s, boxesOpen(ShowPrefix+"tests"))
	text := ui.Plain(rows)
	has(t, text, "✓ last turn 2m37s")
	has(t, text, "1 agent  4 edits  1 error ")
	has(t, text, "✗ go test ./internal/p12")
	hasnt(t, text, "internal/p4 ")
	equal(t, "tests button", clicked(rows, ShowPrefix+"tests"), "tests 12 ✓9 ✗3")
	equal(t, "failed button", clicked(rows, ShowPrefix+"failed"), "failed commands 12")
	equal(t, "errors", boxesStyle(t, rows, "1 error"), ui.Style{Colour: ui.Red})
	equal(t, "the open button", boxesStyle(t, rows, "✓9"), ui.Style{Colour: ui.Green, Reverse: true})
	equal(t, "the other button", boxesStyle(t, rows, "failed commands 12"), ui.Style{})

	// Without a turn, tests or failed commands alone are enough.
	for _, s := range []Snapshot{{TestsPassed: 1}, {FailedTotal: 1}} {
		rows := receiptBox(&s, boxesOpen())
		has(t, ui.Plain(rows), "╭ turns ")
		equal(t, "rows", len(rows), 3)
	}

	s.Turn = Turn{At: ago(30)}
	v := boxesOpen()
	border := func() ui.Style { return receiptBox(&s, v)[1][0].Style }
	before := border()
	v.now = testNow.Add(time.Second)
	equal(t, "a running turn's frame moves", before != border(), true)

	v.cols = 30
	text = ui.Plain(receiptBox(&s, v))
	has(t, text, "▾ ")
	equal(t, "no frame when narrow", strings.ContainsAny(text, "╭│"), false)
	equal(t, "buttons when narrow", slices.ContainsFunc(receiptBox(&s, v), func(r ui.Row) bool {
		return strings.HasPrefix(r.String(), "tests 12 ✓9 ✗3  failed")
	}), true)
}
