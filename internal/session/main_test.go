package session

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var update = flag.Bool("update", false, "write the golden files anew")

// testNow is 18:04 on Sunday, 22 November 2026.
var testNow = time.Date(2026, 11, 22, 18, 4, 0, 0, time.UTC)

func ago(seconds int64) int64 { return testNow.Unix() - seconds }

func ptr[T any](v T) *T { return &v }

// golden compares what draw makes of s at 40 and 80 columns with
// testdata/<name>.<columns>.txt. It draws the snapshot as a pane gets it, through
// JSON, and at testNow unless v has another time.
func golden(t *testing.T, name string, s Snapshot, v view, draw func(*Snapshot, view) []ui.Row) {
	t.Helper()
	s = sent(t, s)
	if v.now.IsZero() {
		v.now = testNow
	}
	for _, cols := range []int{40, 80} {
		v.cols = cols
		rows := draw(&s, v)
		for _, row := range rows {
			if row.Width() > cols {
				t.Errorf("%s: %d columns in %d: %q", name, row.Width(), cols, row)
			}
		}
		file := filepath.Join("testdata", fmt.Sprintf("%s.%d.txt", name, cols))
		got := ui.Plain(rows)
		if *update {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("no %s: run go test ./internal/session -run '^%s$' -update, and check the file", file, t.Name())
		} else if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s:\n%s\nwant:\n%s", file, got, want)
		}
	}
}

// sent is s as a pane gets it.
func sent(t *testing.T, s Snapshot) Snapshot {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var out Snapshot
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// headerAndMain is the header, the main box and the turn line.
func headerAndMain(s *Snapshot, v view) []ui.Row {
	rows := slices.Concat(header(s, v), []ui.Row{nil}, mainBox(s, v))
	if s.Turn.At == 0 {
		return rows
	}
	turn := turnBox(s, v).Rows(v.cols, func(int) []ui.Row { return nil })
	return slices.Concat(rows, []ui.Row{nil}, turn)
}

// claudeSession is one with every field of the main box.
func claudeSession() Snapshot {
	return Snapshot{
		Tab:      "api",
		Agent:    agent.Claude,
		Selected: "a",
		Members: []Member{
			{Block: "a", Agent: agent.Claude, State: rex.PaneIdle},
			{Block: "b", Agent: agent.Codex, State: rex.PaneWorking},
		},
		Title:       "Fix the login form",
		Model:       "Opus 5.5",
		Effort:      "high",
		Mode:        "auto",
		Branch:      "feat/login",
		Worktree:    "login",
		Repo:        "app",
		Requests:    12,
		WorkedMS:    3_900_000,
		Context:     250_000,
		Window:      1_000_000,
		Compactions: 2,
		Limits: []transcript.Limit{
			{Label: "5h", Used: 58, ResetsAt: ago(-300)},
			{Label: "7d", Used: 91, ResetsAt: ago(-200_000)},
		},
	}
}

func TestMainGolden(t *testing.T) {
	golden(t, "main_idle", claudeSession(), view{}, headerAndMain)

	s := claudeSession()
	s.Members[0].State = rex.PaneWorking
	s.CodeMode = true
	s.Turn = Turn{At: ago(12)}
	golden(t, "main_working", s, view{now: testNow.Add(400 * time.Millisecond)}, headerAndMain)

	s = claudeSession()
	s.Members[0].State = rex.PaneBlocked
	s.Turn = Turn{At: ago(157)}
	golden(t, "main_needs_you", s, view{}, headerAndMain)

	s = claudeSession()
	s.Turn = Turn{At: ago(400), MS: ptr[int64](157_000)}
	golden(t, "main_finished", s, view{}, headerAndMain)

	golden(t, "main_unreadable", Snapshot{
		Agent:   agent.Codex,
		Members: []Member{{Block: "a", Agent: agent.Codex, State: rex.PaneUnknown}},
		Title:   "Parser fix",
		Error:   "state_5.sqlite has no table threads",
	}, view{}, headerAndMain)

	golden(t, "main_nothing", Snapshot{Agent: agent.Codex}, view{}, headerAndMain)
}

func drawMain(s Snapshot, cols int) string {
	return ui.Plain(mainBox(&s, view{cols: cols, now: testNow}))
}

func has(t *testing.T, text, part string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Errorf("no %q in:\n%s", part, text)
	}
}

func hasnt(t *testing.T, text, part string) {
	t.Helper()
	if strings.Contains(text, part) {
		t.Errorf("%q in:\n%s", part, text)
	}
}

func TestMainBox(t *testing.T) {
	s := claudeSession()
	s.Worktree, s.Branch = "login", "login"
	s.Limits = []transcript.Limit{{Label: "5h", Used: 58, ResetsAt: ago(1)}, {Label: "7d", Used: 17}, {Label: "30d", Used: 75}}
	text := drawMain(s, 60)
	has(t, text, "⎇ login")
	has(t, text, "⑂ app wt")
	has(t, text, "5h ▱▱▱▱▱ 0%  7d ▰▱▱▱▱ 17%  30d ▰▰▰▰▱ 75%")

	s.Repo, s.Window = "", 0
	text = drawMain(s, 60)
	has(t, text, "⑂ worktree")
	has(t, text, "ctx 250k")
	has(t, drawMain(Snapshot{}, 60), "Claude · main")
	has(t, drawMain(Snapshot{}, 30), "▾ Claude · main ○ idle\nNothing from Claude yet.")

	for _, title := range []string{" ", "\x1b[0m\n"} {
		text = drawMain(Snapshot{Title: title, Branch: "main"}, 60)
		equal(t, "rows with a blank title", strings.Count(text, "\n"), 3)
	}

	s = claudeSession()
	rows := mainBox(&s, view{cols: 60, now: testNow, Pane: Pane{Folded: map[string]bool{"Main": true}, Focus: "Main"}})
	equal(t, "folded", len(rows), 1)
	has(t, clicked(rows, ui.FoldPrefix+"Main"), "▸ Opus 5.5 · main")
	equal(t, "highlighted", slices.ContainsFunc(rows[0], func(s ui.Span) bool { return s.Style.Reverse }), true)

	s.Error = "no access"
	rows = mainBox(&s, view{cols: 60, now: testNow})
	equal(t, "the reason", rows[1][1], ui.Text("Can't read Claude's files: no access", ui.Style{Colour: ui.Red}))
	has(t, ui.Plain(rows), "Fix the login form")
}

func TestTurnLine(t *testing.T) {
	title := func(turn Turn, now time.Time) string {
		s := sent(t, Snapshot{Turn: turn})
		rows := turnBox(&s, view{cols: 60, now: now}).Rows(60, func(int) []ui.Row { return nil })
		equal(t, "width", rows[0].Width(), 60)
		return strings.Trim(rows[0].String(), "╭─╮ ")
	}
	for _, c := range []struct {
		turn  Turn
		after time.Duration
		want  string
	}{
		{Turn{}, 0, "turns"},
		{Turn{At: ago(0)}, 12_460 * time.Millisecond, "turn 12.4s"},
		{Turn{At: ago(0)}, 59_990 * time.Millisecond, "turn 59.9s"},
		{Turn{At: ago(0)}, 60 * time.Second, "turn 1m00s"},
		{Turn{At: ago(-5)}, 0, "turn 0.0s"},
		{Turn{At: ago(9), MS: ptr[int64](0)}, 0, "✓ last turn 0s"},
		{Turn{At: ago(9), MS: ptr[int64](7000), Stopped: true}, 0, "○ last turn 7s"},
		// An agent that doesn't record when its turns start.
		{Turn{Edits: 1}, 0, "turns"},
	} {
		if got := title(c.turn, testNow.Add(c.after)); !strings.HasSuffix(got, c.want) {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}

	s := Snapshot{Turn: Turn{At: ago(5)}}
	a := turnBox(&s, view{cols: 60, now: testNow})
	b := turnBox(&s, view{cols: 60, now: testNow.Add(100 * time.Millisecond)})
	if a.Phase == b.Phase || a.Title == b.Title {
		t.Error("the turn line doesn't move")
	}
}

func TestLogRows(t *testing.T) {
	for _, c := range []struct{ cols, rows, above, want int }{
		{60, 40, 20, 17},
		{30, 40, 20, 18},
		{60, 40, 34, 3},
		{60, 40, 35, 37},
		{60, 4, 0, 3},
	} {
		v := view{Pane: Pane{Rows: c.rows}, cols: c.cols, above: c.above}
		equal(t, fmt.Sprintf("%+v", c), v.logRows(), c.want)
	}
}

func TestFill(t *testing.T) {
	state := transcript.NewState("claude")
	state.Branch, state.Model, state.Title = "HEAD", "claude-opus-5-5", "From the transcript"
	state.Status = &transcript.Status{Window: 1000, Limits: []transcript.Limit{{Label: "5h", Used: 1}}}
	state.LastPrompt = 3
	state.LastText = transcript.Reply{Seq: 4, Text: "Done.\n- **Should I also add `tabs`?** \n2) TOKEN=abc ok?\nNo question"}
	state.Waiting = map[string]bool{"b": true, "a": true, "gone": true}
	state.Tools = map[string]transcript.Tool{
		"a":    {Name: "AskUserQuestion", Input: transcript.ToolInput{Questions: []transcript.Question{{Question: "Ship it?"}}}},
		"b":    {Name: "ExitPlanMode", Input: transcript.ToolInput{Plan: "# Tabbed panel\nsteps"}},
		"runs": {Name: "Bash", Input: transcript.ToolInput{Command: "not shown"}},
	}
	state.TaskOrder = []string{"1", "2", "lost"}
	state.Tasks = map[string]*transcript.Task{"1": {Text: "done", Status: "completed"}, "2": {Text: "Draw", Status: "pending"}}
	state.Todos = []transcript.Todo{{Subject: "Write", Status: "in_progress"}, {Content: "old", Status: "deleted"}}
	for i := range 12 {
		state.Tests = append(state.Tests, transcript.TestRun{Command: fmt.Sprint("test ", i), OK: i > 2})
		state.Failures = append(state.Failures, transcript.Failure{Command: fmt.Sprint("run ", i)})
	}

	var s Snapshot
	s.Fill(&agent.Session{Title: "From the session", ModelLabel: "Opus 5.5 (High)", Effort: "high",
		Status: transcript.Status{Window: 2000}}, state)
	equal(t, "title", s.Title, "From the transcript")
	equal(t, "model", s.Model, "Opus 5.5")
	equal(t, "branch", s.Branch, "")
	equal(t, "window", s.Window, 2000)
	equal(t, "limits", s.Limits[0].Label, "5h")
	equal(t, "questions", strings.Join(s.Questions, "|"),
		"Ship it?|Plan awaiting approval: Tabbed panel|Should I also add tabs?|TOKEN=••• ok?")
	if want := []transcript.Task{{Text: "Draw", Status: "pending"}, {Text: "Write", Status: "in_progress"}}; !reflect.DeepEqual(s.Tasks, want) {
		t.Errorf("tasks: %+v", s.Tasks)
	}
	s = sent(t, s)
	equal(t, "tests", fmt.Sprintln(s.TestsPassed, s.TestsFailed, len(s.Tests), s.Tests[7].Command), "9 3 8 test 11\n")
	equal(t, "failed", fmt.Sprintln(s.FailedTotal, len(s.Failed), s.Failed[0].Command), "12 8 run 4\n")
	equal(t, "the state's own tests", len(state.Tests), 12)

	state.LastPrompt = 5
	s = Snapshot{}
	s.Fill(nil, state)
	equal(t, "questions after an answer", len(s.Questions), 2)
	equal(t, "model without a label", s.Model, "Opus 5.5")

	s = Snapshot{}
	s.Fill(&agent.Session{ModelLabel: "Neon (High)"}, nil)
	equal(t, "label without an effort", s.Model, "Neon (High)")
	s.Fill(&agent.Session{ModelLabel: "gemini-4-neon-high"}, nil)
	equal(t, "an ID as label, as MEMBERS has it", s.Model, "Gemini 4 Neon")
	s.Fill(nil, &transcript.State{Seq: 2, Broken: 2})
	equal(t, "unreadable", s.Error, "its transcript has an unknown format")
}

func TestAgentRunning(t *testing.T) {
	for _, c := range []struct {
		agent transcript.Agent
		want  bool
	}{
		{transcript.Agent{}, true},
		{transcript.Agent{Last: ago(300)}, true},
		{transcript.Agent{Last: ago(301)}, false},
		{transcript.Agent{Finished: true}, false},
	} {
		equal(t, fmt.Sprintf("%+v", c.agent), AgentRunning(&c.agent, testNow), c.want)
	}
}

// fixedFields are the fields with IDs and words that no agent writes.
var fixedFields = []string{"ID", "Block", "Selected", "Session", "Agent", "State", "Verdict", "Family", "Who", "Kind"}

// fillAll puts n items in every list and long text in every string that v holds.
func fillAll(v reflect.Value, n int, long string) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(long)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), n, n))
		for i := range n {
			fillAll(v.Index(i), n/10, long)
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillAll(v.Elem(), n, long)
	case reflect.Struct:
		for i := range v.NumField() {
			text := long
			if slices.Contains(fixedFields, v.Type().Field(i).Name) {
				text = "an-id-or-a-fixed-word"
			}
			fillAll(v.Field(i), n, text)
		}
	}
}

func TestSnapshotStaysSmall(t *testing.T) {
	var s Snapshot
	// Control characters are the longest in JSON, with 6 bytes for one.
	fillAll(reflect.ValueOf(&s).Elem(), 1000, strings.Repeat("\x01", 2000))
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > wire.MaxLine*3/4 {
		t.Errorf("%d bytes at the limits", len(data))
	}
	t.Logf("%d bytes at the limits", len(data))
	equal(t, "the log shared with the state", len(s.Log[0].Text), 2000)
}

func TestSnapshotSendsOnlyWhatIsDrawn(t *testing.T) {
	s := Snapshot{
		Agents: []*transcript.Agent{{ID: "a1", Description: "Review", Calls: map[string]transcript.Tool{"c": {Name: "hidden"}}}},
		Processes: []transcript.BackgroundTask{
			{ID: "hidden", Name: "npm run dev", At: 5},
		},
		Consults: []transcript.Consult{{ID: "hidden", At: 7}},
	}
	for i := range 7 {
		s.Gate.Checks = append(s.Gate.Checks, transcript.Check{Family: "file", Tool: "Read", Target: fmt.Sprint(i)})
	}
	s.Gate.Checks = append(s.Gate.Checks, transcript.Check{Family: "shell", Tool: "Bash", Target: "ls"})
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	hasnt(t, string(data), "hidden")
	got := sent(t, s)
	equal(t, "agent", got.Agents[0].Description, "Review")
	equal(t, "process", got.Processes[0].Name, "npm run dev")
	var targets []string
	for _, c := range got.Gate.Checks {
		targets = append(targets, c.Target)
	}
	equal(t, "targets", strings.Join(targets, ","), ",,2,3,4,5,6,ls")
	equal(t, "the state's own agent", len(s.Agents[0].Calls), 1)
}

func TestCut(t *testing.T) {
	equal(t, "short", cut("aé", 3), "aé")
	equal(t, "inside a character", cut("aéb", 2), "a…")
}
