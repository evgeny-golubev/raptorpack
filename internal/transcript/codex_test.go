package transcript

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func codexState(lines ...string) *State {
	s := NewState("codex")
	for _, line := range lines {
		s.record([]byte(line))
	}
	return s
}

func codexEventLine(second int, payload string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":%s}`, stateStamp(second), payload)
}

func codexItemLine(second int, item string) string {
	return codexEventLine(second, `{"type":"item_completed","item":`+item+`}`)
}

func TestCodexTurns(t *testing.T) {
	prompt := codexItemLine(1, `{"type":"UserMessage","content":[{"type":"text","text":"Go"},{"type":"image"},{"type":"text","text":"on"}]}`)
	started := codexEventLine(0, `{"type":"task_started"}`)

	s := codexState(started)
	equal(t, "a turn without a prompt", msText(s.Turn.MS), "none")
	equal(t, "its start", s.Turn.At, epoch(stateStamp(0)))

	s = codexState(started, prompt, codexEventLine(9, `{"type":"task_complete","duration_ms":5000}`))
	equal(t, "the prompt", s.Prompts[0].Text, "Go\non")
	equal(t, "a turn's length", msText(s.Turn.MS), "5000")
	equal(t, "its run's, by the clock", msText(s.Runs[0].MS), "8000")
	s.record([]byte(codexEventLine(20, `{"type":"task_started"}`)))
	equal(t, "another turn without a prompt", msText(s.Turn.MS), "none")
	s.record([]byte(codexEventLine(30, `{"type":"turn_aborted","started_at":20,"completed_at":23}`)))
	equal(t, "an interrupted turn", msText(s.Turn.MS), "3000")
	equal(t, "the working time of both", s.ClaudeMS, 8000)
	equal(t, "the log", logText(s), "main||› Go|\nmain||interrupted|")

	s = codexState(prompt, codexEventLine(2, `{"type":"task_complete"}`))
	equal(t, "a turn of unknown length", msText(s.Turn.MS), "0")
}

func TestCodexSettings(t *testing.T) {
	s := codexState(
		`{"type":"turn_context","payload":{"cwd":"/src/app","model":"m1","effort":"low","approval_policy":"never","sandbox_policy":{"type":"read-only"}}}`,
		codexEventLine(1, `{"type":"thread_settings_applied","thread_settings":{"model":"m2","reasoning_effort":"high","approval_policy":"on-request"}}`),
	)
	equal(t, "settings", strings.Join([]string{s.Root, s.Model, s.Effort, s.Mode}, " "), "/src/app m2 high on-request")
	s.record([]byte(`{"type":"turn_context","payload":{"sandbox_policy":{"type":"read-only"}}}`))
	equal(t, "only a sandbox", s.Mode, "read-only")
}

func TestCodexLog(t *testing.T) {
	s := codexState(
		`{"type":"session_meta","payload":{"cwd":"/src/app"}}`,
		codexItemLine(1, `{"type":"CommandExecution","command":["zsh","-lc","rg x lib"],"parsed_cmd":[{"type":"search","cmd":"rg x lib","path":"/src/app/lib"}],"status":"completed","exit_code":0}`),
		codexItemLine(1, `{"type":"CommandExecution","command":["zsh","-lc","TOKEN=abc123 rg x"],"parsed_cmd":[{"type":"search","cmd":"TOKEN=abc123 rg x"}],"status":"completed","exit_code":0}`),
		codexItemLine(1, `{"type":"CommandExecution","command":["zsh","-lc","make x"],"status":"completed","exit_code":2,"aggregated_output":"\n  TOKEN=abc123 is bad\nmore"}`),
		codexItemLine(1, `{"type":"Extension","kind":"web.search","query":"go json"}`),
		codexItemLine(1, `{"type":"Extension","kind":"web.search","query":"https://a.example/x?token=abc123"}`),
		codexItemLine(1, `{"type":"Extension","kind":"image","query":"a cat"}`),
		codexItemLine(1, `{"type":"McpToolCall","server":"Linear_MCP","tool":"get_issue","status":"completed"}`),
		codexItemLine(1, `{"type":"SubAgentActivity","kind":"interrupted","agent_path":"/root/check"}`),
		codexItemLine(1, `{"type":"FileChange","status":"failed","changes":{"/src/app/a":{"type":"add"}}}`),
		codexItemLine(1, `{"type":"FileChange","status":"completed","changes":{"/src/app/a":{"type":"update","move_path":"/src/app/b"}}}`),
	)
	equal(t, "the log", logText(s), strings.Join([]string{
		"main|explore|read lib|",
		"main|explore|read TOKEN=••• rg x|",
		"main|error|✗ make x|",
		"main|search|go json|",
		"main|web|a.example/x?token=•••|",
		"main|mcp|linear·get_issue|",
		"agent||stopped · check|",
		"main||Edit → b|",
	}, "\n"))
	equal(t, "an error after a blank line", s.Failures[0].Error, "exit 2: TOKEN=••• is bad")
	equal(t, "errors", s.Turn.Errors, 2)
	equal(t, "edits", s.Turn.Edits, 1)
}

func TestCodexCommand(t *testing.T) {
	for _, c := range []struct{ command, want string }{
		{`["/bin/zsh","-lc","echo hi"]`, "echo hi"},
		{`["git","status"]`, "git status"},
		{`["git","-c","x=y","status"]`, "git -c x=y status"},
		{`"ls -l"`, "ls -l"},
		{`["a",1,null]`, "a 1 <nil>"},
		{`{}`, ""},
		{`null`, ""},
	} {
		var command any
		if err := json.Unmarshal([]byte(c.command), &command); err != nil {
			t.Fatal(err)
		}
		equal(t, c.command, codexCommand(command), c.want)
	}
}

func TestCodexLimits(t *testing.T) {
	s := codexState(codexEventLine(1, `{"type":"token_count","info":{"model_context_window":100},"rate_limits":{"primary":{"used_percent":12.5,"window_minutes":300,"resets_at":99},"secondary":{"window_minutes":10080}}}`),
		codexEventLine(2, `{"type":"token_count","info":null,"rate_limits":null}`))
	equal(t, "the window stays", s.Status.Window, 100)
	equal(t, "limits with a percentage", len(s.Status.Limits), 1)
	equal(t, "a limit", s.Status.Limits[0], Limit{Label: "5h", Used: 12.5, ResetsAt: 99})
	for minutes, want := range map[int64]string{0: "limit", 90: "90m", 300: "5h", 10080: "7d"} {
		equal(t, "a window", codexWindow(minutes), want)
	}
}

func TestCodexAgent(t *testing.T) {
	a, gate := NewAgent("t2", "codex"), newGate()
	for _, line := range []string{
		codexItemLine(1, `{"type":"McpToolCall","server":"linear","tool":"get_issue"}`),
		codexItemLine(2, `{"type":"CommandExecution","command":["zsh","-lc","TOKEN=abc123 make"]}`),
		codexItemLine(3, `{"type":"FileChange","changes":{"/b":{},"/a":{}}}`),
		// Not shown, but the subagent was still at work.
		fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"message"}}`, stateStamp(9)),
	} {
		if err := a.record([]byte(line), &gate); err != nil {
			t.Error(err)
		}
	}
	equal(t, "tools", strings.Join(a.Tools, ", "), "linear.get_issue, Shell TOKEN=••• make, Edit /a")
	equal(t, "the time it ran", a.Last-a.Start, 8)
}

// TestCodexOddRecords puts other values in place of each field of the cases.
func TestCodexOddRecords(t *testing.T) {
	files, err := filepath.Glob("testdata/codex/*.jsonl")
	if err != nil || len(files) == 0 {
		t.Fatal("no cases", err)
	}
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(text)) {
			var record any
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatal(err)
			}
			codexChangeEach(record, func() {
				odd := caseJSON(record)
				s, a, gate := NewState("codex"), NewAgent("t2", "codex"), newGate()
				s.record(odd)
				equal(t, string(odd)+": broken lines", s.Broken, 0)
				if err := a.record(odd, &gate); err != nil {
					t.Errorf("%s: %v", odd, err)
				}
			})
		}
	}
}

// codexChangeEach calls check with each value inside v gone or replaced in turn.
func codexChangeEach(v any, check func()) {
	odd := []any{nil, "x", "", -1, 1.5, 1e300, true, []any{}, []any{nil, 1, "x"}, map[string]any{}, map[string]any{"x": 1}}
	switch v := v.(type) {
	case map[string]any:
		for key, value := range maps.Clone(v) {
			delete(v, key)
			check()
			for _, v[key] = range odd {
				check()
			}
			v[key] = value
			codexChangeEach(value, check)
		}
	case []any:
		for i, value := range v {
			for _, v[i] = range odd {
				check()
			}
			v[i] = value
			codexChangeEach(value, check)
		}
	}
}
