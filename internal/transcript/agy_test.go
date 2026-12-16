package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func agyRecord(t *testing.T, s *State, second int, fields string) {
	t.Helper()
	broken := s.Broken
	s.record(fmt.Appendf(nil, `{"created_at":%q,%s}`, stateStamp(second), fields))
	if s.Broken != broken {
		t.Fatalf("not JSON: %s", fields)
	}
}

// agyRun is the state after one call with its result.
func agyRun(t *testing.T, name, args, status, content string) *State {
	t.Helper()
	s := NewState("agy")
	s.Root = "/src/app"
	agyRecord(t, s, 0, `"type":"USER_INPUT","content":"Go"`)
	agyRecord(t, s, 1, fmt.Sprintf(`"type":"PLANNER_RESPONSE","tool_calls":[{"name":%q,"args":%s}]`, name, args))
	agyRecord(t, s, 2, fmt.Sprintf(`"type":"GENERIC","status":%q,"content":%q`, status, content))
	return s
}

func TestAgyTurnGoesOn(t *testing.T) {
	s := NewState("agy")
	agyRecord(t, s, 0, `"type":"USER_INPUT","content":"Build it"`)
	equal(t, "a new turn", msText(s.Turn.MS), "none")
	agyRecord(t, s, 60, `"type":"PLANNER_RESPONSE","content":"The build runs."`)
	equal(t, "a reply ends the turn", msText(s.Turn.MS), "60000")
	agyRecord(t, s, 70, `"type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command","args":{"CommandLine":"ls"}}]`)
	equal(t, "a call goes on with it", msText(s.Turn.MS), "none")
	equal(t, "the working time meanwhile", s.ClaudeMS, 0)
	agyRecord(t, s, 80, `"type":"PLANNER_RESPONSE","content":"Nearly."`)
	agyRecord(t, s, 90, `"type":"PLANNER_RESPONSE","content":"Built."`)
	equal(t, "the turn's second end", msText(s.Turn.MS), "90000")
	equal(t, "the working time, each second once", s.ClaudeMS, 90000)
	equal(t, "the turn's last text", s.LastText.Text, "Built.")
	equal(t, "the prompt's run", msText(s.Runs[0].MS), "90000")

	agyRecord(t, s, 100, `"type":"USER_INPUT","content":"Thanks"`)
	agyRecord(t, s, 100, `"type":"PLANNER_RESPONSE","tool_calls":[{"name":"ask_question","args":{"questions":["Ship it?",{"question":"When?"}]}}]`)
	equal(t, "a question that ends the turn at once", msText(s.Turn.MS), "0")
	equal(t, "the working time of both turns", s.ClaudeMS, 90000)
	equal(t, "the questions", fmt.Sprint(s.Tools["7:1"].Input.Questions), "[{Ship it?} {When?}]")
}

func TestAgyEffort(t *testing.T) {
	for model, want := range map[string]string{
		"gemini-4-neon-high": "high", "gemini-4-MAX": "max", "gemini-4-neon": "", "high": "high", "gemini-": "", "": "",
	} {
		if got := AgyEffort(model); got != want {
			t.Errorf("%q: got %q", model, got)
		}
	}
}

func TestAgyLog(t *testing.T) {
	for _, c := range []struct{ name, args, status, content, log string }{
		{"read_file", `{"AbsolutePath":"/src/app/a.go"}`, "DONE", "", "main|explore|read a.go|"},
		{"read_file", `{}`, "DONE", "", ""},
		{"search_web", `{"query":"go fuzzing"}`, "DONE", "", "main|search|go fuzzing|"},
		{"call_mcp_tool", `{"ServerName":"Linear","ToolName":"get_issue"}`, "DONE", "", "main|mcp|linear·get_issue|"},
		{"invoke_subagent", `{"TypeName":"self"}`, "DONE", "", "agent|agent|started · self|"},
		{"invoke_subagent", `{}`, "DONE", "", "agent|agent|started · subagent|"},
		{"run_workflow", `{"Description":"deploy TOKEN=abc123"}`, "DONE", "", "main||Workflow → deploy TOKEN=•••|"},
		{"create_file", `{"File":"/src/app/b.go","Content":""}`, "DONE", "", "main||Write → b.go|"},
		{"write_file", `{"File":"/src/app/b.go","Content":"x","Overwrite":true}`, "DONE", "", "main||Edit → b.go|"},
		{"edit_file", `{"Target":"a","Replacement":"b"}`, "DONE", "", ""},
		{
			"run_command", `{"CommandLine":"TOKEN=abc123 ./run","toolSummary":"Run it"}`, "DONE",
			"The command exited with code 0.", "main|cmd|Run it|TOKEN=••• ./run",
		},
		{"run_command", `{"CommandLine":"make"}`, "RUNNING", "In the background", ""},
	} {
		s := agyRun(t, c.name, c.args, c.status, c.content)
		equal(t, c.name+" "+c.args, logText(s), strings.TrimSuffix("main||› Go|\n"+c.log, "\n"))
		equal(t, c.name+": errors", s.Turn.Errors, 0)
		equal(t, c.name+": calls without a result", len(s.AgyPending), 0)
	}
}

func TestAgyFailures(t *testing.T) {
	for _, c := range []struct{ name, args, status, content, failure, tests string }{
		{
			"run_command", `{"CommandLine":"TOKEN=abc123 ./run"}`, "DONE",
			"The command exited with code -1.\nOutput:\n\n  no API_KEY=abc123 \nmore", "TOKEN=••• ./run: exit -1: no API_KEY=•••", "[]",
		},
		{"run_command", `{"CommandLine":"go test ./..."}`, "DONE", "exited with code 99999999999999999999", "go test ./...: exit 99999999999999999999: exited with code 99999999999999999999", "[{go test ./... false}]"},
		{"run_command", `{"CommandLine":"make"}`, "FAILED", "", "make: error", "[]"},
		{"run_workflow", `{"Description":"Unit","Script":"go test ./..."}`, "DONE", "FAIL a", "Unit: tests failed", "[{Unit false}]"},
		{"run_workflow", `{"Description":"npm test","Script":"jest"}`, "DONE", "exit=1", "npm test: tests failed", "[{npm test false}]"},
		{"run_workflow", `{"Description":"Unit","Script":"jest"}`, "ERROR", "Error: a\nRuntimeError: b\nc", "Unit: b", "[{Unit false}]"},
		{"run_workflow", `{"Script":"make"}`, "ERROR", "x\nError: a", "workflow: a", "[]"},
		{"run_workflow", `{"Description":"Build"}`, "FAILED", "", "Build: workflow failed", "[]"},
		{"read_file", `{}`, "ERROR", "gone", "", "[]"},
		{"invoke_subagent", `{"Role":"Reviewer"}`, "ERROR", "gone", "", "[]"},
	} {
		s := agyRun(t, c.name, c.args, c.status, c.content)
		failure := ""
		for _, f := range s.Failures {
			failure += f.Command + ": " + f.Error
		}
		what := c.name + " " + c.args
		equal(t, what, failure, c.failure)
		equal(t, what+": tests", fmt.Sprint(s.Tests), c.tests)
		equal(t, what+": errors", s.Turn.Errors, 1)
	}
}

func TestAgyHunks(t *testing.T) {
	for _, c := range []struct{ args, want string }{
		{`{"Path":"/a","ReplacementChunks":[{"TargetContent":"a","ReplacementContent":"b\n"},{"Target":"c"}]}`, "2 hunks, 1 added, 2 removed"},
		{`{"Path":"/a","ReplacementChunks":[],"Target":"a"}`, "0 hunks, 0 added, 0 removed"},
		{`{"Path":"/a","TargetContent":"a","ReplacementContent":"b"}`, "1 hunks, 1 added, 1 removed"},
		{`{"Path":"/a"}`, "0 hunks, 0 added, 0 removed"},
	} {
		s := agyRun(t, "replace_file_content", c.args, "DONE", "")
		f := s.Turn.Files["/a"]
		equal(t, c.args, fmt.Sprintf("%d hunks, %d added, %d removed", len(f.Hunks), f.Added, f.Removed), c.want)
	}
}

func TestAgyAgentTools(t *testing.T) {
	a, gate := NewAgent("sub", "agy"), newGate()
	for _, line := range []string{
		`{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"dropped"},{"name":"run_command","args":{"CommandLine":"TOKEN=abc123 ls\nrm x"}},{"name":"search_web","args":{"query":"go"}}]}`,
		`{"type":"PLANNER_RESPONSE","content":" \n","tool_calls":[{},{"name":"list_dir","args":7}]}`,
		`{"type":"GENERIC","content":"ignored"}`,
	} {
		if err := a.record([]byte(line), &gate); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, "the latest three", strings.Join(a.Tools, ", "), "run_command TOKEN=••• ls, search_web go, list_dir")
	equal(t, "steps and answer", fmt.Sprint(a.Steps, a.Answer), "2")
	if a.record([]byte("{broken"), &gate) == nil {
		t.Error("a broken line: got no error")
	}
}

// TestAgyOddRecords reads each case with every value in turn missing or of
// another type. Nothing may panic, and each line still counts as JSON.
func TestAgyOddRecords(t *testing.T) {
	cases, err := loadCases(filepath.Join("testdata", "agy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		lines := bytes.Split(bytes.TrimSpace(c.transcript), []byte("\n"))
		for i, line := range lines {
			agyVariants(caseValue(line), func(v any) {
				s, a, gate := NewState("agy"), NewAgent("sub", "agy"), newGate()
				odd := caseJSON(v)
				for j, other := range lines {
					if j == i {
						other = odd
					}
					s.record(other)
					if err := a.record(other, &gate); err != nil {
						t.Errorf("%s: %v", other, err)
					}
				}
				if s.Broken > 0 {
					t.Errorf("%s: counted as broken", odd)
				}
				caseJSON(s)
			})
		}
	}
}

// agyVariants calls use with v after each single change to a value in it.
func agyVariants(v any, use func(any)) {
	for _, odd := range []any{nil, true, "", "x", -1, json.Number("1e300"), json.Number("9223372036854775807"), []any{}, []any{nil, 7}, map[string]any{}} {
		use(odd)
	}
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			agyVariants(value, func(odd any) { v[key] = odd; use(v) })
			delete(v, key)
			use(v)
			v[key] = value
		}
	case []any:
		for i, value := range v {
			agyVariants(value, func(odd any) { v[i] = odd; use(v) })
			v[i] = value
		}
	}
}
