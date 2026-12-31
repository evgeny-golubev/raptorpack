package session

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// testNow is 18:04 on Sunday, 22 November 2026.
var testNow = time.Date(2026, 11, 22, 18, 4, 0, 0, time.UTC)

func ago(seconds int64) int64 { return testNow.Unix() - seconds }

func equal[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %#v, want %#v", what, got, want)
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

func hasnt(t *testing.T, text, part string) {
	t.Helper()
	if strings.Contains(text, part) {
		t.Errorf("%q in:\n%s", part, text)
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

	s = Snapshot{}
	s.Fill(&agent.Session{ModelLabel: "  ", Model: "claude-other"}, state)
	equal(t, "a blank label", s.Model, "Opus 5.5")
	equal(t, "the waiting plan", waitingQuestions(state)[1], "Plan awaiting approval: Tabbed panel")
	state.Effort = "high"
	s.Fill(&agent.Session{ModelLabel: "Gemini 4 Neon (High)"}, state)
	equal(t, "the transcript's effort strips the label's", s.Model, "Gemini 4 Neon")
	s.Fill(&agent.Session{Status: transcript.Status{Limits: []transcript.Limit{{Label: "7d", Used: 2}}}}, state)
	if want := []transcript.Limit{{Label: "7d", Used: 2}}; !reflect.DeepEqual(s.Limits, want) {
		t.Errorf("the session's limits before the recorded: %+v", s.Limits)
	}
}

func TestAsk(t *testing.T) {
	state := transcript.NewState("claude")
	state.LastText = transcript.Reply{Seq: 1, Text: "Which color?"}
	state.Waiting = map[string]bool{"a": true, "b": true}
	state.Tools = map[string]transcript.Tool{
		"a": {Name: "AskUserQuestion", Input: transcript.ToolInput{Questions: []transcript.Question{
			{Question: "Is TOKEN=abc\nright? "}, {Question: "Which color?"}, {Question: "Not in the held one?"},
		}}},
		"b": {Name: "ExitPlanMode", Input: transcript.ToolInput{Plan: "# Tabbed panel"}},
	}
	texts := []string{"Is TOKEN=abc\nright? ", "Which color?"}

	var s Snapshot
	s.Fill(nil, state)
	s.SetAsk(nil, nil)
	equal(t, "questions without an ask", len(sent(t, s).Questions), 5)
	s.SetAsk(NewAsk("q", texts), texts)
	got := sent(t, s)
	equal(t, "the ask", *got.Ask, Ask{ID: "q", Text: "Is TOKEN=••• right?", Count: 2})
	equal(t, "the other questions", strings.Join(got.Questions, "|"), "Not in the held one?|Plan awaiting approval: Tabbed panel")

	long := NewAsk("q", []string{"\x1b[31m" + strings.Repeat("a ", 140) + "https://bot:" + strings.Repeat("s", 300) + "@git.example"})
	hasnt(t, long.Text, "sss")
	long = NewAsk("q", []string{strings.Repeat("é", 500)})
	equal(t, "a long text", long.Text, strings.Repeat("é", maxText/2)+"…")
	equal(t, "a long text in the JSON", sent(t, Snapshot{Ask: long}).Ask.Text, long.Text)
}

func TestAutopilot(t *testing.T) {
	ask := NewAsk("q", []string{"Which token?"})
	ask.SetClock(testNow, "TOKEN=abc\n\x1b[31mor none")
	equal(t, "the clock", *sent(t, Snapshot{Ask: ask}).Ask, Ask{ID: "q", Text: "Which token?", Count: 1, Ends: testNow.Unix(), Answer: "TOKEN=••• or none"})
	ask.SetClock(testNow, strings.Repeat("é", 500))
	equal(t, "a long answer", sent(t, Snapshot{Ask: ask}).Ask.Answer, strings.Repeat("é", maxAutopilot/2)+"…")

	state := transcript.NewState("claude")
	state.Log = append(make([]transcript.LogEntry, 0, 9), transcript.LogEntry{Text: "no time"}, transcript.LogEntry{At: ago(20), Text: "old"}, transcript.LogEntry{At: ago(10), Text: "new"})
	var s Snapshot
	s.Fill(nil, state)
	long := strings.Repeat("a ", 200)
	s.AddGiven([]Given{
		{At: testNow.Add(-time.Hour), Question: "First?", Answer: "Yes"},
		{At: testNow.Add(-20 * time.Second), Question: "Is TOKEN=abc\nright?", Answer: "PASSWORD=hunter2"},
		{At: testNow, Question: long, Answer: long},
	})
	var got []string
	for _, e := range sent(t, s).Log {
		got = append(got, e.Text)
	}
	cutLong := strings.Repeat("a ", maxAutopilot/2) + "…"
	equal(t, "LOG", strings.Join(got, "|"), "no time|autopilot answered: First? → Yes|old|"+
		"autopilot answered: Is TOKEN=••• right? → PASSWORD=•••|new|autopilot answered: "+cutLong+" → "+cutLong)
	equal(t, "the state's own log", len(state.Log), 3)
	equal(t, "its second entry", state.Log[1].Text, "old")
}

func TestReportLimits(t *testing.T) {
	long := transcript.Report{Kind: "good", Text: strings.Repeat("é", 500)}
	want := transcript.Report{Kind: "good", Text: strings.Repeat("é", maxReport/2) + "…"}
	equal(t, "as made", ShownReport(long), want)
	s := Snapshot{
		Members:  []Member{{Stage: long, Result: long}},
		Runs:     []Run{{Stage: long, Result: want}},
		Routines: []Routine{{Stage: long, Result: want}},
	}
	got := sent(t, s)
	for i, r := range []transcript.Report{
		got.Members[0].Stage, got.Members[0].Result, got.Runs[0].Stage, got.Runs[0].Result, got.Routines[0].Stage, got.Routines[0].Result,
	} {
		equal(t, fmt.Sprint("in the JSON ", i), r, want)
	}
	data, err := json.Marshal(Snapshot{Members: []Member{{}}, Runs: []Run{{}}, Routines: []Routine{{}}})
	if err != nil {
		t.Fatal(err)
	}
	hasnt(t, string(data), "stage")
	hasnt(t, string(data), "result")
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
var fixedFields = []string{"ID", "Block", "Selected", "Session", "Agent", "State", "Verdict", "Family", "Who", "Kind", "Key"}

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
	// A setting's choices and unit are constants of config.Items, not data that grows.
	for i := range s.Settings {
		s.Settings[i].Choices, s.Settings[i].Unit = nil, ""
	}
	// SetChat leaves no control characters but line breaks in Full.
	for i := range s.Talk.Chat {
		s.Talk.Chat[i].Full = strings.Repeat("\n", maxFull)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > wire.MaxLine*4/5 {
		t.Errorf("%d bytes at the limits", len(data))
	}
	t.Logf("%d bytes at the limits", len(data))
	equal(t, "the log shared with the state", len(s.Log[0].Text), 2000)

	var sent struct{ Changes json.RawMessage }
	if err := json.Unmarshal(data, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Changes) > maxChangesBytes {
		t.Errorf("changes: %d bytes, over the budget", len(sent.Changes))
	}
	t.Logf("changes: %d bytes", len(sent.Changes))
}

func TestSnapshotChangesBudget(t *testing.T) {
	d := changes.Data{Root: "/src/app", Branch: "main"}
	for _, id := range []string{"turn", "uncommitted", "branch", "pr", "fifth"} {
		sc := changes.Scope{ID: id, Name: id}
		for i := range 400 {
			sc.Files = append(sc.Files, changes.File{Path: fmt.Sprintf("internal/package/file%03d.go", i), Mark: "M"})
		}
		d.Scopes = append(d.Scopes, sc)
	}
	got := sent(t, Snapshot{Changes: &d}).Changes
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > maxChangesBytes || len(data) < maxChangesBytes*9/10 {
		t.Errorf("%d bytes", len(data))
	}
	equal(t, "scopes", len(got.Scopes), maxScopes)
	for _, sc := range got.Scopes {
		equal(t, sc.ID+" files and more", len(sc.Files)+sc.More, 400)
		if n := len(got.Scopes[0].Files); len(sc.Files) < n-1 || len(sc.Files) > n+1 {
			t.Errorf("%s: %d files, the first scope %d", sc.ID, len(sc.Files), n)
		}
	}
	equal(t, "the caller's files", len(d.Scopes[0].Files), 400)
}

func TestSnapshotChangesKeepWholePaths(t *testing.T) {
	long := "/Users/someone/src/" + strings.Repeat("deep/", 40) + "file.go"
	d := changes.Data{Scopes: []changes.Scope{{ID: "turn", Files: []changes.File{{Path: long, From: long + ".old", Mark: "R"}}}}}
	got := sent(t, Snapshot{Changes: &d}).Changes
	equal(t, "path", got.Scopes[0].Files[0].Path, long)
	equal(t, "from", got.Scopes[0].Files[0].From, long+".old")
}

func TestSnapshotSendsOnlyWhatIsDrawn(t *testing.T) {
	s := Snapshot{
		Agents: []*transcript.Agent{{ID: "a1", Description: "Review", Calls: map[string]transcript.Tool{"c": {Name: "hidden"}}}},
		Processes: []transcript.BackgroundTask{
			{ID: "hidden", Name: "npm run dev", At: 5},
		},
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

func TestSnapshotRoutinesMore(t *testing.T) {
	for n, more := range map[int]int{0: 0, maxRoutines: 0, maxRoutines + 5: 5} {
		got := sent(t, Snapshot{Routines: make([]Routine, n)})
		equal(t, "routines", len(got.Routines), n-more)
		equal(t, "left out", got.RoutinesMore, more)
	}
}

func TestSnapshotSettings(t *testing.T) {
	s := Snapshot{Settings: config.Items(config.Defaults())}
	s.Settings[1].Note = strings.Repeat("n", 400)
	data, err := json.Marshal(Snapshot{Settings: config.Items(config.Defaults())})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"settings":[{"key":"sidecar.auto_show","label":"Auto-show sidecar","kind":"bool","value":true},`) {
		t.Errorf("JSON %s", data)
	}
	got := sent(t, s)
	equal(t, "items", len(got.Settings), len(s.Settings))
	equal(t, "width", got.Settings[1].Value, any(float64(30)))
	equal(t, "note", got.Settings[1].Note, strings.Repeat("n", maxText)+"…")
	equal(t, "the caller's note", len(s.Settings[1].Note), 400)
	if data, _ := json.Marshal(Snapshot{}); strings.Contains(string(data), "settings") {
		t.Errorf("JSON without settings %s", data)
	}
}

func TestCut(t *testing.T) {
	equal(t, "short", cut("aé", 3), "aé")
	equal(t, "inside a character", cut("aéb", 2), "a…")
}
