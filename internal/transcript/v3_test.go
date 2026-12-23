package transcript

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// The checks of RaptorPack 3's test_transcripts.lua, on its made-up samples.

const (
	v3Data = "../../testdata/snap/src/"
	v3Now  = 1796205630 // 2026-12-02T10:00:30Z, 30 s after the Claude sample's prompt
)

// v3Read reads a whole transcript.
func v3Read(t *testing.T, path, parser string) *State {
	t.Helper()
	r := NewReader(path, parser)
	for {
		left, err := r.Read()
		if err != nil {
			t.Fatal(err)
		}
		if left == 0 {
			return r.State
		}
	}
}

// v3Subagent reads the Claude sample's subagent with its meta file into s's gate.
func v3Subagent(t *testing.T, s *State) *Agent {
	t.Helper()
	folder := v3Data + "claude/session/subagents/"
	meta, err := os.ReadFile(folder + "agent-a77.meta.json")
	if err != nil {
		t.Fatal(err)
	}
	a := NewAgent("a77", "claude")
	if err := json.Unmarshal(meta, &struct {
		Type        *string `json:"agentType"`
		Description *string `json:"description"`
	}{&a.Type, &a.Description}); err != nil {
		t.Fatal(err)
	}
	r := NewAgentReader(folder+"agent-a77.jsonl", a)
	if _, err := r.Read(&s.Gate); err != nil {
		t.Fatal(err)
	}
	return a
}

// v3Lines are lines 1 and 2 of the Claude sample, the title and the prompt.
func v3Lines(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(v3Data + "claude/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(data), "\n")
	return lines[0] + lines[1]
}

// v3Write reads a transcript written to a temporary file.
func v3Write(t *testing.T, text string) *State {
	t.Helper()
	path := t.TempDir() + "/t.jsonl"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return v3Read(t, path, "claude")
}

// v3Waiting are the open questions in order of their tool IDs, as the snapshot
// lists them.
func v3Waiting(s *State) string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(s.Waiting)) {
		tool := s.Tools[id]
		if tool.Name == "AskUserQuestion" {
			for _, q := range tool.Input.Questions {
				out = append(out, q.Question)
			}
		} else {
			out = append(out, "Plan awaiting approval: "+PlanTitle(tool.Input.Plan))
		}
	}
	return strings.Join(out, "|")
}

func TestV3ClaudeSample(t *testing.T) {
	s := v3Read(t, v3Data+"claude/session.jsonl", "claude")
	equal(t, "running", s.Turn.Running(), true)
	equal(t, "turn at", s.Turn.At, int64(v3Now-30))
	equal(t, "gate total", s.Gate.Total, 1)
	equal(t, "gate allowed", s.Gate.Verdicts["allowed"], 1)
	equal(t, "gate file", s.Gate.Families["file"], 1)
	equal(t, "gate check", s.Gate.Checks[0], Check{Verdict: "allowed", Family: "file", Tool: "Read", Target: "/src/app/docs/plans/20261202-tabs.md"})
	equal(t, "question", v3Waiting(s), "Keep the old tab order?")
	equal(t, "todos", len(s.Todos), 1)
	equal(t, "todo", s.Todos[0], Todo{Content: "Fix the parser test", Status: "in_progress"})
	equal(t, "no tasks", len(s.Tasks), 0)
	equal(t, "turn counts", [3]int{s.Turn.Agents, s.Turn.Edits, s.Turn.Errors}, [3]int{1, 0, 1})
	equal(t, "failed command", s.Failures[0].Command, "rex do test.lua")
	equal(t, "tests", len(s.Tests), 1)
	equal(t, "test failed", s.Tests[0].OK, false)
	equal(t, "log entries", len(s.Log), 4)

	plan := s.PlanView(v3Data+"claude", nil, true, v3Now)
	equal(t, "plan name", plan.Name, "20261202-tabs")
	equal(t, "plan progress", [2]int{plan.Done, plan.Total}, [2]int{3, 6})
	equal(t, "plan state", plan.State, "running")
	equal(t, "plan task 1", plan.Tasks[0].State, "done")
}

func TestV3ClaudeSubagent(t *testing.T) {
	s := v3Read(t, v3Data+"claude/session.jsonl", "claude")
	a := v3Subagent(t, s)
	equal(t, "type", a.Type, "general-purpose")
	equal(t, "description", a.Description, "Task 2: Draw the tabs")
	equal(t, "start", a.Start, int64(v3Now-24))
	equal(t, "last", a.Last, int64(v3Now-22))
	equal(t, "the subagent's check", s.Gate.Total, 2)
	equal(t, "marked as a subagent's", s.Gate.Checks[1].Sub, true)

	running := s.PlanView(v3Data+"claude", []*Agent{a}, true, v3Now)
	equal(t, "its plan task runs", running.Tasks[1].State, "running")
	quiet := s.PlanView(v3Data+"claude", nil, true, v3Now+1)
	equal(t, "its plan task waits", quiet.Tasks[1].State, "waiting")
}

const v3Use = `{"type":"assistant","timestamp":"2026-12-02T10:00:01Z","message":{"role":"assistant","model":"claude-test","content":[{"type":"tool_use","id":"%s","name":"%s","input":%s}]}}` + "\n"

func v3Call(id, name, input string) string {
	return fmt.Sprintf(v3Use, id, name, input)
}

func TestV3PlanApprovalWaits(t *testing.T) {
	s := v3Write(t, v3Lines(t)+v3Call("p1", "ExitPlanMode", `{"plan":"# Tabbed panel\n\n1. Draw"}`))
	equal(t, "plan approval", v3Waiting(s), "Plan awaiting approval: Tabbed panel")
}

func TestV3WaitingKeepsItsOrder(t *testing.T) {
	ask := func(id, question string) string {
		return v3Call(id, "AskUserQuestion", `{"questions":[{"question":"`+question+`"}]}`)
	}
	s := v3Write(t, v3Lines(t)+ask("q-b", "Second?")+ask("q-a", "First?"))
	for range 5 {
		equal(t, "same order every time", v3Waiting(s), "First?|Second?")
	}
}

func TestV3MalformedInputsAreSkipped(t *testing.T) {
	s := v3Write(t, v3Lines(t)+
		v3Call("q1", "AskUserQuestion", `{"questions":5}`)+
		v3Call("q2", "AskUserQuestion", `{"questions":[7,{"question":{"a":1}},{"question":"Ok?"}]}`)+
		v3Call("t1", "TodoWrite", `{"todos":[3,{"content":{"a":1},"status":"pending"},{"content":"Fix","status":"pending"}]}`))
	equal(t, "bad questions skipped", v3Waiting(s), "Ok?")
	equal(t, "bad todos skipped", len(s.Todos), 1)
	equal(t, "the good todo", s.Todos[0].Content, "Fix")

	s = v3Write(t, v3Lines(t)+v3Call("t2", "TodoWrite", `{"todos":5}`))
	equal(t, "todos not a list", len(s.Todos), 0)

	result := func(id, task string) string {
		return `{"type":"user","timestamp":"2026-12-02T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + id + `","content":"ok"}]},"toolUseResult":{"task":{"id":"` + task + `"}}}` + "\n"
	}
	// v3 sorts a number ID next to string ones. Go reads IDs as strings only,
	// so the number is an empty ID, and only the order is checked.
	numberID := strings.Replace(v3Call("", "AskUserQuestion", `{"questions":[{"question":"Num?"}]}`), `"id":""`, `"id":7`, 1)
	s = v3Write(t, v3Lines(t)+
		v3Call("p1", "ExitPlanMode", `{"plan":{"a":1}}`)+
		numberID+
		v3Call("q3", "AskUserQuestion", `{"questions":[{"question":"Str?"}]}`)+
		v3Call("c1", "TaskCreate", `{"subject":{"a":1}}`)+result("c1", "1")+
		v3Call("c2", "TaskCreate", `{"subject":"Ship"}`)+result("c2", "2"))
	equal(t, "bad plan skipped, ids sorted", v3Waiting(s), "Num?|Str?")
	equal(t, "bad task skipped", len(s.Tasks), 1)
	equal(t, "the good task", s.Tasks["2"].Text, "Ship")

	s = v3Write(t, v3Lines(t)+v3Call("p2", "ExitPlanMode", `{"plan":null}`)+v3Call("p3", "ExitPlanMode", `{}`))
	equal(t, "a null or missing plan still waits", strings.Join(slices.Sorted(maps.Keys(s.Waiting)), "|"), "p2|p3")
}

func TestV3ClaudeFields(t *testing.T) {
	s := v3Read(t, v3Data+"claude/session.jsonl", "claude")
	equal(t, "title", s.Title, "Panel tabs")
	equal(t, "branch", s.Branch, "main")
	equal(t, "model", s.Model, "claude-test")
	equal(t, "counts", [3]int64{int64(s.Requests), s.WorkedMS, int64(s.Compactions)}, [3]int64{0, 0, 0})
	equal(t, "no recorded window", s.Status == nil, true)

	s = v3Write(t, `{"type":"permission-mode","permissionMode":"plan"}`+"\n"+
		`{"type":"user","timestamp":"2026-12-02T10:00:00Z","gitBranch":"HEAD","message":{"role":"user","content":"Go"}}`+"\n"+
		`{"type":"assistant","timestamp":"2026-12-02T10:00:01Z","effort":"xhigh","message":{"role":"assistant","model":"claude-opus-5-5","usage":{"input_tokens":10,"cache_read_input_tokens":400000},"content":[{"type":"text","text":"Ok"}]}}`+"\n"+
		`{"type":"system","subtype":"compact_boundary","timestamp":"2026-12-02T10:00:02Z"}`+"\n"+
		`{"type":"system","subtype":"turn_duration","durationMs":4000,"timestamp":"2026-12-02T10:00:03Z"}`+"\n")
	equal(t, "HEAD is dropped", s.Branch, "")
	equal(t, "mode", s.Mode, "plan")
	equal(t, "effort", s.Effort, "xhigh")
	equal(t, "model", s.Model, "claude-opus-5-5")
	equal(t, "context", s.Context, int64(400010))
	equal(t, "compactions", s.Compactions, 1)
	equal(t, "time worked", s.WorkedMS, int64(4000))
	equal(t, "turn", msText(s.Turn.MS), "4000")
}

func TestV3CodexSample(t *testing.T) {
	s := v3Read(t, v3Data+"codex/rollout.jsonl", "codex")
	equal(t, "running", s.Turn.Running(), false)
	equal(t, "turn at", s.Turn.At, epoch("2026-11-18T04:19:39Z"))
	equal(t, "turn", msText(s.Turn.MS), "65000")
	equal(t, "turn counts", [3]int{s.Turn.Agents, s.Turn.Edits, s.Turn.Errors}, [3]int{1, 3, 2})
	equal(t, "failed command", s.Failures[0].Command, "pytest -q tests")
	equal(t, "test", s.Tests[0], TestRun{Command: "pytest -q tests", OK: false})
	equal(t, "no questions", len(s.Waiting), 0)
	equal(t, "log entries", len(s.Log), 9)
	equal(t, "branch", s.Branch, "feature")
	equal(t, "mode", s.Mode, "on-request · workspace-write")
	equal(t, "effort", s.Effort, "high")
	equal(t, "model", s.Model, "gpt-test")
	equal(t, "context", s.Context, int64(50000))
	equal(t, "window", s.Status.Window, int64(200000))
	equal(t, "time worked", s.WorkedMS, int64(65000))
	equal(t, "limits", len(s.Status.Limits), 2)
	equal(t, "5h limit", s.Status.Limits[0], Limit{Label: "5h", Used: 40, ResetsAt: 2000})
	equal(t, "7d limit", s.Status.Limits[1], Limit{Label: "7d", Used: 10})
}
