package transcript

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func cursorCase(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata/cursor", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestCursorPromptAt(t *testing.T) {
	for text, want := range map[string]int64{
		"Sunday, Dec 6, 2026, 9:33 PM (UTC+1)":                   1796589180,
		"Monday, Jan 5, 2026, 12:05 AM (UTC-5)":                  1767589500,
		"Monday, Jan 5, 2026, 10:35 AM (UTC+5:30)":               1767589500,
		"Monday, Jan 5, 2026, 5:05 AM (UTC)":                     1767589500,
		"Monday":                                                 0,
		"Monday, Foo 5, 2026, 5:05 AM (UTC)":                     0,
		"Monday, Jan 99999999999999999999, 2026, 5:05 AM (UTC)":  0,
		"Monday, Jan 5, 2026, 5:05 AM (UTC+9999999999999999999)": 0,
	} {
		equal(t, text, cursorPromptAt("Hi <timestamp>"+text+"</timestamp>"), want)
	}
}

func TestCursorShellResult(t *testing.T) {
	for result, want := range map[string]string{
		"Exit code: 0\n\nCommand output:\n\n```\nok\n```\n\nDone.": "false ok",
		"\nExit code: 12\n\n```\n\n bad\nmore\n```":                "true bad",
		"Exit code: -1\n```\n```":                                  "true ",
		"Exit code: 10":                                            "true Exit code: 10",
		"```\nnot closed":                                          "false ```",
		"The user said no":                                         "false The user said no",
		"":                                                         "false ",
	} {
		failed, line := cursorShellResult(result)
		equal(t, result, fmt.Sprint(failed, " ", line), want)
	}
}

// A case file can't tell a turn that runs from one that ended at once.
func TestCursorTurn(t *testing.T) {
	s := NewState("cursor")
	for i, want := range []string{
		"1796589180 none none",
		"1796589180 none none",
		"1796589180 none none",
		"1796589180 90000 90000",
		"1796589180 none none",
		"0 none none",
	} {
		line := cursorCase(t, "no_time")[i]
		s.record([]byte(line))
		run := s.Runs[len(s.Runs)-1]
		equal(t, "turn and run after "+line, fmt.Sprint(s.Turn.At, " ", msText(s.Turn.MS), " ", msText(run.MS)), want)
	}
}

func TestCursorSubagentPath(t *testing.T) {
	a, gate := NewAgent("kid", "cursor"), newGate()
	line := `{"role":"assistant","content":[{"type":"tool-call","toolCallId":"r","toolName":"Read","args":{"target_file":"/src/a.lua"}}]}`
	if err := a.record([]byte(line), &gate); err != nil {
		t.Fatal(err)
	}
	equal(t, "tool", a.Tools[0], "Read /src/a.lua")
}

func TestCursorRewrittenSubagent(t *testing.T) {
	step := func(text string) string {
		return fmt.Sprintf(`{"rexAt":100,"role":"assistant","content":[{"type":"text","text":%q}]}`+"\n", text)
	}
	path := filepath.Join(t.TempDir(), "kid.jsonl")
	a, gate := NewAgent("kid", "cursor"), newGate()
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

// cursorVariants calls use with v's JSON, once for each value in it left out or
// replaced.
func cursorVariants(v any, use func()) {
	odd := []any{nil, "", "x", -1.0, 1e300, true, []any{}, []any{nil, "x"}, map[string]any{}, map[string]any{"x": 1.0}}
	switch v := v.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			value := v[key]
			cursorVariants(value, use)
			delete(v, key)
			use()
			for _, other := range odd {
				v[key] = other
				use()
			}
			v[key] = value
		}
	case []any:
		for i, value := range v {
			cursorVariants(value, use)
			for _, other := range odd {
				v[i] = other
				use()
			}
			v[i] = value
		}
	}
}

func TestCursorOddRecords(t *testing.T) {
	var records []any
	for _, name := range []string{"no_time", "tools", "subagent"} {
		for _, line := range cursorCase(t, name) {
			var record any
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatal(err)
			}
			records = append(records, record)
		}
	}
	for i, record := range records {
		cursorVariants(record, func() {
			s, a := NewState("cursor"), NewAgent("sub", "cursor")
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
	s := NewState("cursor")
	for _, line := range []string{"null", "[]", `"x"`, "1", "{}"} {
		s.record([]byte(line))
	}
	equal(t, "odd but JSON", s.Broken, 0)
	s.record([]byte(`{"role":`))
	equal(t, "not JSON", s.Broken, 1)
}
