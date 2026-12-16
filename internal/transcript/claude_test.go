package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func claudeCases(t *testing.T) []parserCase {
	t.Helper()
	cases, err := loadCases("testdata/claude")
	if err != nil {
		t.Fatal(err)
	}
	return cases
}

// claudeRead adds lines, given without their time, at a second each.
func claudeRead(t *testing.T, s *State, second int, lines ...string) {
	t.Helper()
	for _, line := range lines {
		line = strings.Replace(line, "{", fmt.Sprintf(`{"timestamp":%q,`, stateStamp(second)), 1)
		if err := (claudeParser{}).Record(s, []byte(line)); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		second++
	}
}

// Claude ended while its question was open, so that never gets a result.
func TestClaudeQuestionAfterACrash(t *testing.T) {
	for _, tool := range []string{"AskUserQuestion", "ExitPlanMode"} {
		s := NewState("claude")
		read := func(line string) { s.record([]byte(line)) }
		read(`{"type":"user","message":{"content":"Go"}}`)
		read(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"q1","name":"` + tool + `","input":{}}]}}`)
		for _, line := range []string{
			`{"type":"user","isMeta":true,"message":{"content":"Caveat"}}`,
			`{"type":"user","message":{"content":"<system-reminder>x</system-reminder>"}}`,
			`{"type":"attachment","attachment":{"type":"queued_command","prompt":"And then?"}}`,
		} {
			read(line)
			equal(t, tool+" waits after "+line, s.Waiting["q1"], true)
		}
		read(`{"type":"user","message":{"content":"Go on"}}`)
		equal(t, tool+" waits after a new prompt", s.Waiting["q1"], false)
	}
}

func TestClaudeTurnEnds(t *testing.T) {
	const prompt = `{"type":"user","message":{"content":"Go"}}`
	say := func(id, reason string) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"id":%q,"stop_reason":%q,"content":[{"type":"text","text":"x"}]}}`, id, reason)
	}
	for _, c := range []struct {
		name  string
		lines []string
		ms    string
	}{
		{"a prompt", []string{prompt}, "none"},
		{"a tool call", []string{prompt, say("m1", "tool_use")}, "none"},
		{"a final message", []string{prompt, say("m1", "end_turn")}, "1000"},
		{"a stop sequence", []string{prompt, say("m1", "stop_sequence")}, "1000"},
		{"its later record", []string{prompt, say("m1", "end_turn"), say("m1", "end_turn")}, "2000"},
		{"two without an ID", []string{prompt, say("", "end_turn"), say("", "end_turn")}, "1000"},
		{"a length of 0", []string{prompt, `{"type":"system","subtype":"turn_duration","durationMs":0}`}, "0"},
		{"no length", []string{prompt, say("m1", "end_turn"), `{"type":"system","subtype":"turn_duration"}`}, "1000"},
		{"a negative length", []string{prompt, `{"type":"system","subtype":"turn_duration","durationMs":-5}`}, "none"},
		{"no prompt", []string{say("m1", "end_turn")}, "none"},
	} {
		s := NewState("claude")
		claudeRead(t, s, 0, c.lines...)
		equal(t, c.name, msText(s.Turn.MS), c.ms)
	}
}

func TestClaudeInterrupt(t *testing.T) {
	s := NewState("claude")
	for second, content := range []string{"Go", "[Request interrupted by user]"} {
		s.record(fmt.Appendf(nil, `{"type":"user","timestamp":%q,"message":{"content":%q}}`, stateStamp(second), content))
	}
	equal(t, "the turn", msText(s.Turn.MS), "1000")
	equal(t, "its run, which counts as stopped", msText(s.Runs[0].MS), "none")
}

func TestClaudePrompts(t *testing.T) {
	for _, c := range []struct{ name, line, want string }{
		{"a command without arguments", `{"type":"user","message":{"content":"<command-message>x</command-message>\n<command-name>/clear</command-name>\n<command-args></command-args>"}}`, "/clear"},
		{"arguments of two lines", `{"type":"user","message":{"content":"<command-name>/a</command-name><command-args>b\nc</command-args>"}}`, "/a b\nc"},
		{"an open tag", `{"type":"user","message":{"content":"Use <command-name> here"}}`, "Use <command-name> here"},
		{"two texts", `{"type":"user","message":{"content":[{"type":"text","text":"a"},{"type":"image"},{"type":"text","text":"b"}]}}`, "a\nb"},
		{"Claude Code's own list", `{"type":"user","isMeta":true,"message":{"content":[{"type":"text","text":"a"}]}}`, ""},
		{"a queued list", `{"type":"attachment","attachment":{"type":"queued_command","prompt":[{"type":"text","text":"a"}]}}`, "a"},
		{"a queued notice", `{"type":"attachment","attachment":{"type":"queued_command","prompt":"x <task-notification></task-notification>"}}`, ""},
		{"another attachment", `{"type":"attachment","attachment":{"type":"file","prompt":"a"}}`, ""},
	} {
		s := NewState("claude")
		claudeRead(t, s, 0, c.line)
		got := ""
		if len(s.Prompts) > 0 {
			got = s.Prompts[0].Text
		}
		equal(t, c.name, got, c.want)
	}
}

func TestClaudeSkip(t *testing.T) {
	for _, c := range []struct {
		line     string
		skip     bool
		requests int
	}{
		{`{"type":"api-request","querySource":"repl_main_thread","x":`, true, 1},
		{`{"type":"api-request","querySource":"agent"}`, true, 0},
		{`{"type":"api-request-blob","querySource":"repl_main_thread"}`, true, 0},
		{`{"type":"file-history-snapshot","x":`, true, 0},
		{`{"type":"user"}`, false, 0},
		{`{"x":1,"type":"api-request"}`, false, 0},
		{`{"type":"api-request`, false, 0},
		{``, false, 0},
	} {
		s := NewState("claude")
		equal(t, c.line, claudeSkip(s, []byte(c.line)), c.skip)
		equal(t, "requests of "+c.line, s.Requests, c.requests)
	}
}

// TestClaudeOddRecords reads the cases with each field in turn missing or of
// another kind, which must not panic.
func TestClaudeOddRecords(t *testing.T) {
	for _, c := range claudeCases(t) {
		lines := bytes.Split(bytes.TrimSpace(c.transcript), []byte("\n"))
		for i, line := range lines {
			var record any
			if json.Unmarshal(line, &record) != nil {
				continue
			}
			claudeVary(record, func() {
				s, a := NewState("claude"), NewAgent("sub", "claude")
				for j, other := range lines {
					if j == i {
						other = caseJSON(record)
					}
					if c.want["agent"] != nil {
						_ = a.record(other, &s.Gate)
					} else {
						s.record(other)
					}
				}
			})
		}
	}
}

// claudeVary calls try with each value inside v replaced.
func claudeVary(v any, try func()) {
	odd := []any{nil, true, -1.0, 1e300, "x", []any{nil, "x"}, map[string]any{"type": 1.0}}
	switch v := v.(type) {
	case map[string]any:
		for _, key := range slices.Collect(maps.Keys(v)) {
			value := v[key]
			for _, v[key] = range odd {
				try()
			}
			delete(v, key)
			try()
			v[key] = value
			claudeVary(value, try)
		}
	case []any:
		for i, value := range v {
			for _, v[i] = range odd {
				try()
			}
			v[i] = value
			claudeVary(value, try)
		}
	}
}
