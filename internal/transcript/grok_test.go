package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func grokCase(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata/grok", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestGrokPromptAt(t *testing.T) {
	for text, want := range map[string]int64{
		"Monday, Jul 6, 2026, 2:00 PM (UTC+2)":                   1783339200,
		"Sunday, Dec 6, 2026, 7:00 AM (UTC-5)":                   1796558400,
		"Monday, Jul 6, 2026, 12:00 PM (UTC)":                    1783339200,
		"Sunday, Dec 6, 2026, 9:33 PM (UTC+1)":                   1796589180,
		"Monday, Jan 5, 2026, 12:05 AM (UTC-5)":                  1767589500,
		"Monday, Jan 5, 2026, 10:35 AM (UTC+5:30)":               1767589500,
		"Monday, Jan 5, 2026, 5:05 AM (UTC)":                     1767589500,
		"Monday":                                                 0,
		"Monday, Foo 5, 2026, 5:05 AM (UTC)":                     0,
		"Monday, Jan 99999999999999999999, 2026, 5:05 AM (UTC)":  0,
		"Monday, Jan 5, 2026, 5:05 AM (UTC+9999999999999999999)": 0,
	} {
		equal(t, text, grokPromptAt("Hi <timestamp>"+text+"</timestamp>"), want)
	}
}

func TestGrokShellResult(t *testing.T) {
	for result, want := range map[string]string{
		"Exit code: 0\n\nCommand output:\n\n```\nok\n```\n\nDone.": "false ok",
		"\nExit code: 12\n\n```\n\n bad\nmore\n```":                "true bad",
		"Exit code: -1\n```\n```":                                  "true ",
		"Exit code: 10":                                            "true Exit code: 10",
		"```\nnot closed":                                          "false ```",
		"exit: 1\nls: /x: No such file\n":                          "true ls: /x: No such file",
		"exit: 0\nfine\n":                                          "false fine",
		"The user said no":                                         "false The user said no",
		"":                                                         "false ",
	} {
		failed, line := grokShellResult(result)
		equal(t, result, fmt.Sprint(failed, " ", line), want)
	}
}

// A case file can't tell a turn that runs from one that ended at once.
func TestGrokTurn(t *testing.T) {
	s := NewState("grok")
	for i, want := range []string{
		"1796589180 none none",
		"1796589180 none none",
		"1796589180 none none",
		"1796589180 90000 90000",
		"1796589180 none none",
		"0 none none",
	} {
		line := grokCase(t, "no_time")[i]
		s.record([]byte(line))
		run := s.Runs[len(s.Runs)-1]
		equal(t, "turn and run after "+line, fmt.Sprint(s.Turn.At, " ", msText(s.Turn.MS), " ", msText(run.MS)), want)
	}
}

func TestGrokSubagentPath(t *testing.T) {
	a, gate := NewAgent("kid", "grok"), newGate()
	line := `{"role":"assistant","content":[{"type":"tool-call","toolCallId":"r","toolName":"Read","args":{"target_file":"/src/a.lua"}}]}`
	if err := a.record([]byte(line), &gate); err != nil {
		t.Fatal(err)
	}
	equal(t, "tool", a.Tools[0], "Read /src/a.lua")
}

func TestGrokRewrittenSubagent(t *testing.T) {
	step := func(text string) string {
		return fmt.Sprintf(`{"rexAt":100,"role":"assistant","content":[{"type":"text","text":%q}]}`+"\n", text)
	}
	path := filepath.Join(t.TempDir(), "kid.jsonl")
	a, gate := NewAgent("kid", "grok"), newGate()
	a.Type = "generalPurpose"
	r := NewAgentReader(path, a)
	for _, c := range []struct{ name, text, want string }{
		{"both steps", step("one") + step("one"), "2 3 generalPurpose"},
		{"a rewritten copy", step(strings.Repeat("x", 200)), "1 200 generalPurpose"},
		{"a shorter copy", step("one"), "1 3 generalPurpose"},
	} {
		writeTranscript(t, path, c.text)
		readAll(t, func() (int64, error) { return r.Read(&gate) })
		equal(t, c.name, fmt.Sprint(a.Steps, len(a.Answer), " ", a.Type), c.want)
	}
}

func TestGrokOddRecords(t *testing.T) {
	var records []any
	for _, name := range []string{"no_time", "tools", "subagent"} {
		for _, line := range grokCase(t, name) {
			var record any
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatal(err)
			}
			records = append(records, record)
		}
	}
	for i, record := range records {
		oddValues(record, func() {
			s, a := NewState("grok"), NewAgent("sub", "grok")
			// The records around it, since a result needs its call.
			for _, r := range records[max(0, i-1):min(len(records), i+2)] {
				line := caseJSON(r)
				s.record(line)
				if err := a.record(line, &s.Gate); err != nil {
					t.Fatalf("%s: %v", line, err)
				}
			}
			if s.Broken > 0 {
				t.Fatalf("broken: %s", caseJSON(record))
			}
			caseJSON(s)
		})
	}
	s := NewState("grok")
	for _, line := range []string{"null", "[]", `"x"`, "1", "{}"} {
		s.record([]byte(line))
	}
	equal(t, "odd but JSON", s.Broken, 0)
	s.record([]byte(`{"role":`))
	equal(t, "not JSON", s.Broken, 1)
}

func TestGrokDynamicTool(t *testing.T) {
	a, gate := NewAgent("kid", "grok"), newGate()
	line := `{"role":"assistant","content":[{"type":"tool-call","toolCallId":"r","toolName":"CallDynamicTool",` +
		`"args":{"namespace":"n","toolName":"Task","arguments":{"description":"count files"}}}]}`
	if err := a.record([]byte(line), &gate); err != nil {
		t.Fatal(err)
	}
	equal(t, "tool", a.Tools[0], "Task count files")
}

func TestGrokExactTimes(t *testing.T) {
	s := NewState("grok")
	for _, line := range []string{
		`{"rexAt":1796589221,"role":"user","content":"<timestamp>Sunday, Dec 6, 2026, 9:33 PM (UTC+1)</timestamp><user_query>go</user_query>"}`,
		`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"t","toolName":"CallDynamicTool","args":{"toolName":"Task","arguments":{"description":"API_KEY=abc nap"}}}]}`,
		`{"role":"tool","content":[{"type":"tool-result","toolCallId":"t","toolName":"CallDynamicTool","result":"ok"}]}`,
		`{"rexAt":1796589248,"role":"assistant","content":[{"type":"text","text":"Done."}]}`,
	} {
		s.record([]byte(line))
	}
	equal(t, "turn", fmt.Sprint(s.Turn.At, " ", msText(s.Turn.MS), " ", s.Turn.Agents), "1796589221 27000 1")
	equal(t, "log", strings.Contains(string(caseJSON(s)), "abc"), false)
	s.record([]byte(`{"rexAt":1796599999,"role":"user","content":"<timestamp>Sunday, Dec 6, 2026, 9:40 PM (UTC+1)</timestamp><user_query>go</user_query>"}`))
	equal(t, "a prompt that was seen late", s.Turn.At, int64(1796589600))
}

func TestGrokErrors(t *testing.T) {
	s := NewState("grok")
	for _, line := range []string{
		`{"role":"user","content":"go"}`,
		`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"a","toolName":"StrReplace","args":{"path":"/a","old_string":"x","new_string":"y"}},` +
			`{"type":"tool-call","toolCallId":"b","toolName":"CallDynamicTool","args":{"toolName":"Task","arguments":{"description":"nap"}}}]}`,
		`{"role":"tool","content":[{"type":"tool-result","toolCallId":"a","result":"Error"}],"providerOptions":{"cursor":{"highLevelToolCallResult":{"isError":true}}}}`,
		`{"role":"tool","content":[{"type":"tool-result","toolCallId":"b","result":"Error"}],"providerOptions":{"cursor":{"highLevelToolCallResult":{"isError":true}}}}`,
	} {
		s.record([]byte(line))
	}
	equal(t, "turn", fmt.Sprint(s.Turn.Edits, " ", s.Turn.Agents, " ", s.Turn.Errors), "0 0 2")
}
