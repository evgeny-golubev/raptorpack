package transcript

import (
	"fmt"
	"strings"
	"testing"
)

// claudeCall is a tool call and its result.
func claudeCall(name, input, result string) []string {
	return []string{
		fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":%q,"input":%s}]}}`, name, input),
		fmt.Sprintf(`{"type":"user",%s"message":{"content":[{"type":"tool_result","tool_use_id":"c1","content":"ok"}]}}`, result),
	}
}

func TestClaudeToolLog(t *testing.T) {
	for _, c := range []struct{ tool, input, want string }{
		{"Read", `{"file_path":"/src/app/a.lua"}`, "main|explore|read a.lua|"},
		{"Grep", `{"pattern":"TOKEN=abc","path":"/src"}`, "main|explore|grep TOKEN=•••|"},
		{"Glob", `{"path":"/src"}`, "main|explore|glob /src|"},
		{"Grep", `{}`, ""},
		{"WebSearch", `{"query":"go json"}`, "main|search|go json|"},
		{"WebFetch", `{"url":"https://a.example/b/?token=abc"}`, "main|web|a.example/b/?token=•••|"},
		{"mcp__claude_ai_Atlassian_MCP__createJiraIssue", `{}`, "main|mcp|atlassian·createJiraIssue|"},
		{"mcp__chrome__navigate_page", `{"url":"https://a.example/"}`, "main|web|a.example|"},
		{"NotebookEdit", `{"notebook_path":"/src/app/a.ipynb"}`, "main||NotebookEdit → a.ipynb|"},
		{"Agent", `{"subagent_type":"Explore"}`, "agent||started · Explore|\nagent||done · Explore|"},
		{"Task", `{"description":"Try TOKEN=abc"}`, "agent||started · Try TOKEN=•••|\nagent||done · Try TOKEN=•••|"},
		{"SendMessage", `{"to":"rev-1","content":"ready"}`, "agent|agent|msg · rev-1: ready|"},
		{"SendMessage", `{"to":"rev-1","message":{"type":"shutdown_request","reason":"All done"}}`, "agent|agent|msg · rev-1: All done|"},
		{"SendMessage", `{"to":"rev-1","summary":" "}`, "agent|agent|msg · rev-1|"},
		{"SendMessage", `{"to":"a788bf8a9b8107fe1"}`, ""},
		{"Unknown", `{"url":"x"}`, ""},
	} {
		s := NewState("claude")
		s.Root = "/src/app"
		claudeRead(t, s, 0, claudeCall(c.tool, c.input, "")...)
		equal(t, c.tool+" "+c.input, logText(s), c.want)
	}
}

func TestClaudeTaskIDs(t *testing.T) {
	s := NewState("claude")
	claudeRead(t, s, 0, claudeCall("TaskCreate", `{"description":"Draw"}`, `"toolUseResult":{"task":{"id":7}},`)...)
	claudeRead(t, s, 2, claudeCall("TaskUpdate", `{"taskId":7,"status":"in_progress","subject":"Draw tabs"}`, "")...)
	claudeRead(t, s, 4, claudeCall("TaskCreate", `{"subject":"No ID"}`, "")...)
	equal(t, "tasks", len(s.Tasks), 1)
	equal(t, "a task", *s.Tasks["7"], Task{Text: "Draw tabs", Status: "in_progress"})
}

func TestClaudeNewFiles(t *testing.T) {
	huge := strings.Repeat("x", 1200000)
	for _, c := range []struct {
		name, content string
		added         int
	}{
		{"a very long line", `head\n` + huge + `\n`, 2},
		{"an empty file", "", 0},
	} {
		s := NewState("claude")
		claudeRead(t, s, 0, claudeCall("Write", `{"file_path":"/a"}`, `"toolUseResult":{"type":"create","content":"`+c.content+`"},`)...)
		file := s.Turn.Files["/a"]
		equal(t, c.name+", created", file.Created, true)
		equal(t, c.name+", lines", file.Added, c.added)
		if c.added > 0 {
			equal(t, c.name+", whole", file.Hunks[0].Lines[1] == "+"+huge, true)
		}
	}
}

func TestClaudeKeptInput(t *testing.T) {
	const large = "LARGE"
	input := `{"file_path":"/src/app/a.go","description":"Edit","content":"LARGE","message":"LARGE","old_string":"LARGE","new_string":"LARGE","prompt":"LARGE"}`
	for _, tool := range []string{"Write", "Edit", "MultiEdit", "Agent"} {
		s := NewState("claude")
		claudeRead(t, s, 0, claudeCall(tool, input, "")[0])
		equal(t, tool+" keeps the path", s.Tools["c1"].Input.FilePath, "/src/app/a.go")
		if kept := fmt.Sprintf("%+v", s.Tools["c1"]); strings.Contains(kept, large) {
			t.Errorf("%s keeps large texts: %s", tool, kept)
		}
	}
}

func TestClaudePlanPrompt(t *testing.T) {
	s := NewState("claude")
	claudeRead(t, s, 0,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"--- Review phase 1: Early ---"}]}}`,
		`{"type":"user","cwd":"/src/app","message":{"content":"<command-name>/rex-flow:exec</command-name><command-args>docs/plans/a.md</command-args>"}}`,
	)
	start := epoch(stateStamp(1))
	equal(t, "a typed command", *s.Plan, Plan{Path: "docs/plans/a.md", Cwd: "/src/app", At: start, Last: start})
	failed := claudeCall("Bash", `{"command":"git mv docs/plans/a.md docs/plans/completed/"}`, "")
	claudeRead(t, s, 2, failed[0], strings.Replace(failed[1], `"content":"ok"`, `"content":"no","is_error":true`, 1))
	equal(t, "a failed move", s.Plan.DoneAt, 0)
}

func TestClaudeQueuedNotices(t *testing.T) {
	queued := func(prompt string) string {
		return fmt.Sprintf(`{"type":"attachment","attachment":{"type":"queued_command","prompt":%q}}`, prompt)
	}
	s := NewState("claude")
	s.TasksBG["b1"] = BackgroundTask{}
	s.TasksBG["b2"] = BackgroundTask{}
	claudeRead(t, s, 0,
		queued("<task-notification><task-id> b1 </task-id><status>failed</status></task-notification>"+
			"<task-notification><task-id>b2</task-id><status>running</status></task-notification>"),
		queued(`<teammate-message teammate_id="rev-1">Done</teammate-message>`),
	)
	equal(t, "tasks that still run", len(s.TasksBG), 1)
	equal(t, "a member's report", s.TeammateReport["rev-1"], epoch(stateStamp(1)))
	equal(t, "prompts", len(s.Prompts), 0)
}

// The lines are too long for a case.
func TestClaudeAgentLargeResults(t *testing.T) {
	result := func(second int, id, decision, text string) string {
		return fmt.Sprintf(`{"type":"user","timestamp":%q,%s"message":{"content":[{"type":"tool_result","tool_use_id":%q,"content":%q}]}}`,
			stateStamp(second), decision, id, text)
	}
	a, gate := NewAgent("sub", "claude"), newGate()
	for _, line := range []string{
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"content":[`+
			`{"type":"tool_use","id":"c1","name":"Write","input":{"file_path":"/src/app/b.go"}},`+
			`{"type":"tool_use","id":"c2","name":"Bash","input":{"command":"go test ./..."}},{"type":"text","text":%q}]}}`,
			stateStamp(1), strings.Repeat("z", 1200)),
		result(5, "c1", "", strings.Repeat("output ", 500)),
	} {
		if err := a.record([]byte(line), &gate); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, "calls after a skipped result", len(a.Calls), 1)
	equal(t, "its time", a.Last, epoch(stateStamp(5)))
	checked := result(9, "c2", `"permissionDecision":{"decision":"accept","source":"config","reasonType":"classifier"},`, strings.Repeat("pass ", 500))
	if err := a.record([]byte(checked), &gate); err != nil {
		t.Fatal(err)
	}
	equal(t, "calls", len(a.Calls), 0)
	equal(t, "checks", gate.Verdicts["classifier"], 1)
	equal(t, "start", a.Start, epoch(stateStamp(1)))
	equal(t, "last", a.Last, epoch(stateStamp(9)))
	equal(t, "answer", len(a.Answer), 512)
}

func TestClaudeBackgroundTests(t *testing.T) {
	const (
		flagged = `{"command":"TOKEN=abc npm test","run_in_background":true}`
		plain   = `{"command":"TOKEN=abc npm test"}`
		started = `"toolUseResult":{"backgroundTaskId":"b1"},`
	)
	for _, c := range []struct{ name, input, result, status, summary, want string }{
		{"one that runs", flagged, started, "running", "", ""},
		{"a pass", flagged, started, "completed", `Background command "Run" completed (exit code 0)`, "true"},
		{"moved to the background", plain, started, "completed", `Background command "Run" completed (exit code 0)`, "true"},
		{"another exit code", flagged, started, "completed", `Background command "Run" completed (exit code 10)`, "false"},
		{"a failure", flagged, started, "failed", `Background command "Run" failed with exit code 1`, "false"},
		{"a failure without a code", flagged, started, "failed", "", "false"},
		{"a killed one", flagged, started, "killed", `Background command "Run" was stopped`, ""},
		{"no exit code", flagged, started, "completed", `Background command "Expect exit code 0" completed`, ""},
		{"no summary", flagged, started, "completed", "", ""},
		{"no task", flagged, "", "completed", "(exit code 0)", ""},
		{"no test", `{"command":"make","run_in_background":true}`, started, "completed", "(exit code 0)", ""},
	} {
		s := NewState("claude")
		claudeRead(t, s, 0, claudeCall("Bash", c.input, c.result)...)
		equal(t, c.name+", tests at its start", len(s.Tests), 0)
		notice := fmt.Sprintf("<task-notification><task-id>b1</task-id><status>%s</status><summary>%s</summary></task-notification>", c.status, c.summary)
		line := fmt.Sprintf(`{"type":"user","message":{"content":%q}}`, notice)
		claudeRead(t, s, 2, line, line)
		got := ""
		for _, test := range s.Tests {
			equal(t, c.name+", command", test.Command, "TOKEN=••• npm test")
			got += fmt.Sprint(test.OK)
		}
		equal(t, c.name, got, c.want)
	}
}

func TestClaudeBackgroundTestLog(t *testing.T) {
	s := NewState("claude")
	call := claudeCall("Bash", `{"command":"npm test","run_in_background":true}`, "")
	claudeRead(t, s, 0, call...)
	claudeRead(t, s, 2, call[0], strings.Replace(call[1], `"content":"ok"`, `"content":"no shell","is_error":true`, 1))
	equal(t, "log", logText(s), "main|cmd|npm test|\nmain|error|✗ npm test|")
	equal(t, "tests", len(s.Tests), 0)
	equal(t, "failures", len(s.Failures), 1)
}
