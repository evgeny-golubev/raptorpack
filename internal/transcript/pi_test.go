package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
)

// piRead is a session of these records, without their time stamps.
func piRead(records ...string) *State {
	s := NewState("pi")
	for _, r := range records {
		s.record([]byte(r))
	}
	return s
}

func piMessageAt(second int, message string) string {
	return fmt.Sprintf(`{"type":"message","timestamp":%q,"message":%s}`, stateStamp(second), message)
}

// piCall is a call and its result, where result has more of the result's fields.
func piCall(name, arguments, result string) []string {
	return []string{
		piMessageAt(1, fmt.Sprintf(`{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":%q,"arguments":%s}]}`, name, arguments)),
		piMessageAt(2, `{"role":"toolResult","toolCallId":"c1"`+result+`}`),
	}
}

func TestPiTurn(t *testing.T) {
	s := piRead(
		piMessageAt(0, `{"role":"user","content":"Go"}`),
		piMessageAt(5, `{"role":"assistant","stopReason":"toolUse","content":[]}`),
	)
	equal(t, "a running turn", msText(s.Turn.MS), "none")

	s.record([]byte(piMessageAt(9, `{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Done."}]}`)))
	s.record([]byte(piMessageAt(20, `{"role":"assistant","stopReason":"stop","content":[]}`)))
	equal(t, "an ended turn", msText(s.Turn.MS), "9000")
	equal(t, "its run", msText(s.Runs[0].MS), "9000")
	equal(t, "working time", s.ClaudeMS, 9000)

	s.record([]byte(piMessageAt(30, `{"role":"user","content":"Again"}`)))
	s.record([]byte(piMessageAt(30, `{"role":"assistant","stopReason":"stop","content":[]}`)))
	equal(t, "a turn that ended at once", msText(s.Turn.MS), "0")
}

func TestPiOtherRecords(t *testing.T) {
	s := piRead(
		`{"type":"session","cwd":"/src/pi"}`,
		`{"type":"model_change","modelId":"model-a"}`,
		`{"type":"session_info","name":"Tidy"}`,
		`{"type":"compaction"}`,
	)
	equal(t, "model", s.Model, "model-a")
	equal(t, "title", s.Title, "Tidy")
	equal(t, "compactions", s.Compactions, 1)

	for _, r := range []string{`{"type":"session_info"}`, `{"type":"custom"}`, `{}`, `{"type":"message","message":"x"}`} {
		s.record([]byte(r))
	}
	equal(t, "title after a record without one", s.Title, "Tidy")
	s.record([]byte(`{"type":"session_info","name":""}`))
	equal(t, "title taken away", s.Title, "")
	equal(t, "broken", s.Broken, 0)
}

func TestPiPrompt(t *testing.T) {
	for text, want := range map[string]string{
		"\n Fix it \n":                         "Fix it",
		`<skill name="a b" location="/x">…`:    "/skill:a b",
		`<skill name="">x`:                     "",
		"<system-reminder>x</system-reminder>": "",
		"":                                     "",
	} {
		equal(t, text, piPrompt(text), want)
	}
	s := piRead(piMessageAt(0, `{"role":"user","content":[{"type":"text","text":"one"},{"type":"image","data":"x"},{"type":"text","text":"two"}]}`))
	equal(t, "two texts", s.Prompts[0].Text, "one\ntwo")
}

func TestPiQuestions(t *testing.T) {
	for _, c := range []struct{ name, arguments, want string }{
		{"ask_user", `{"question":"A?"}`, "A?"},
		{"question", `{"prompt":"A?"}`, "A?"},
		{"ask_user_question", `{"questions":[{"question":"A?"},{"prompt":"B?"},"C?"]}`, "A?|B?|C?"},
		{"ask_user", `{"questions":[]}`, ""},
	} {
		records := piCall(c.name, c.arguments, "")
		s := piRead(records[0])
		var got []string
		for _, q := range s.Tools["c1"].Input.Questions {
			got = append(got, q.Question)
		}
		equal(t, c.arguments, strings.Join(got, "|"), c.want)
		equal(t, c.arguments+" waits", s.Waiting["c1"], true)

		s.record([]byte(records[1]))
		equal(t, c.arguments+" waits after its answer", len(s.Waiting)+len(s.Tools), 0)
	}
}

func TestPiTools(t *testing.T) {
	const failed = `,"isError":true,"content":[{"type":"text","text":"no TOKEN=abc\nmore"}]`
	for _, c := range []struct{ name, arguments, result, log string }{
		{"read", `{"path":"./lib/a.ts"}`, "", "main|explore|read lib/a.ts|"},
		{"read", `{"path":"/x/a.ts"}`, "", "main|explore|read /x/a.ts|"},
		{"read", `{"path":"a.ts"}`, failed, ""},
		{"read", `{}`, "", ""},
		{"edit", `{"path":"a.ts"}`, failed, ""},
		{"write", `{"path":"a.ts"}`, "", "main||Write → a.ts|"},
		{"bash", `{"command":"TOKEN=abc ./run"}`, failed, "main|error|✗ TOKEN=••• ./run|"},
		{"subagent", `{"agent":"scout"}`, "", "agent||started · scout|\nagent||done · scout|"},
		{"subagent", `{}`, failed, "agent||started · subagent|"},
	} {
		s := piRead(append([]string{`{"type":"session","cwd":"/src/pi"}`}, piCall(c.name, c.arguments, c.result)...)...)
		what := c.name + " " + c.arguments + c.result
		equal(t, what, logText(s), c.log)
		equal(t, what+": errors", s.Turn.Errors, strings.Count(c.result, "isError"))
		equal(t, what+": open calls", len(s.Tools), 0)
		if c.name == "subagent" {
			equal(t, what+": subagents", s.Turn.Agents, 1)
		}
		if len(s.Failures) > 0 {
			equal(t, what+": error", s.Failures[0].Error, "no TOKEN=•••")
		}
	}
}

func TestPiDiffHunks(t *testing.T) {
	for _, c := range []struct{ name, diff, want string }{
		{
			"hunks that start with an added line",
			"+1 a\n+2 b\n 1 c\n ...\n+12 d\n   ...\n-20 e",
			"@@ -1,1 +1,3 @@\n+a\n+b\n c\n@@ -10,0 +12,1 @@\n+d\n@@ -20,1 +23,0 @@\n-e",
		},
		{"blank lines", "-  9\n+  9 \n  10 ", "@@ -9,2 +9,2 @@\n-\n+\n "},
		{"indented text", "+ 9 \tx  y", "@@ -9,0 +9,1 @@\n+\tx  y"},
		{"other lines", "--- a\n+++ b\nx\n-3 y\n+z", "@@ -3,1 +3,0 @@\n-y"},
		{"a huge number", "-99999999999999999999 x", "@@ -1,1 +1,0 @@\n-x"},
		{"only separators", "...\n\n ...", ""},
		{"empty", "", ""},
	} {
		equal(t, c.name, hunkText(piDiffHunks(c.diff)), c.want)
	}
}

func TestPiSubagent(t *testing.T) {
	a, gate := NewAgent("sub", "pi"), newGate()
	for _, r := range []string{
		`{"type":"session","timestamp":"` + stateStamp(0) + `","cwd":"/src/pi"}`,
		piMessageAt(1, `{"role":"user","content":"Look"}`),
		piMessageAt(2, `{"role":"assistant","model":"m","usage":{"input":10,"cacheRead":20,"cacheWrite":3},"content":[
			{"type":"toolCall","id":"c1","name":"bash","arguments":{"command":"cd /x && TOKEN=abc ./run"}},
			{"type":"toolCall","id":"c2","name":"read","arguments":{"path":"a.ts"}},
			{"type":"toolCall","id":"c3","name":"grep","arguments":{"pattern":"x"}}]}`),
		piMessageAt(9, `{"role":"assistant","usage":{},"content":[{"type":"text","text":"All good."},{"type":"text","text":" "}]}`),
	} {
		if err := a.record([]byte(r), &gate); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, "time", a.Last-a.Start, 9)
	equal(t, "steps, context, model and answer", fmt.Sprint(a.Steps, a.Context, " ", a.Model, " ", a.Answer), "2 33 m All good.")
	equal(t, "tools", strings.Join(a.Tools, ", "), "bash TOKEN=••• ./run, read a.ts, grep x")
	if a.record([]byte("{broken"), &gate) == nil {
		t.Error("a broken line: got no error")
	}
}

// piVariants calls try after each change of one value inside v.
func piVariants(v any, try func()) {
	change := func(value any, set func(any)) {
		for _, other := range []any{nil, "", "x", -1, 1.5, 1e300, true, []any{}, []any{nil, 1, "x"}, map[string]any{}} {
			set(other)
			try()
		}
		set(value)
		piVariants(value, try)
	}
	switch v := v.(type) {
	case map[string]any:
		for key, value := range maps.Clone(v) {
			delete(v, key)
			try()
			change(value, func(other any) { v[key] = other })
		}
	case []any:
		for i, value := range v {
			change(value, func(other any) { v[i] = other })
		}
	}
}

func TestPiDamagedRecords(t *testing.T) {
	cases, err := loadCases("testdata/pi")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		var records []any
		for line := range bytes.Lines(c.transcript) {
			records = append(records, caseValue(line))
		}
		piVariants(records, func() {
			s, a, gate := NewState("pi"), NewAgent("sub", "pi"), newGate()
			for _, r := range records {
				line := caseJSON(r)
				s.record(line)
				if err := a.record(line, &gate); err != nil {
					t.Fatalf("%s: %v", line, err)
				}
			}
			equal(t, "broken", s.Broken, 0)
			if _, err := json.Marshal(s); err != nil {
				t.Fatal(err)
			}
		})
	}
}
