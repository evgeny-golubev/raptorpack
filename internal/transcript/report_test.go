package transcript

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// reportLines makes an agent's records: a prompt, a text before more work, and the
// text that ends the turn.
type reportLines struct {
	prompt, working, final string // with %s for the text as JSON
	end                    string // a record after the final one, or ""
}

var reportAgents = map[string]reportLines{
	"claude": {
		prompt:  `{"type":"user","timestamp":"2026-12-02T10:00:00Z","message":{"content":%s}}`,
		working: `{"type":"assistant","timestamp":"2026-12-02T10:00:01Z","message":{"id":"m1","stop_reason":"tool_use","content":[{"type":"text","text":%s}]}}`,
		final:   `{"type":"assistant","timestamp":"2026-12-02T10:00:02Z","message":{"id":"m2","stop_reason":"end_turn","content":[{"type":"text","text":%s}]}}`,
	},
	"codex": {
		prompt:  `{"timestamp":"2026-12-02T10:00:00Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":%s}]}}}`,
		working: `{"timestamp":"2026-12-02T10:00:01Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":%s}]}}}`,
		final:   `{"timestamp":"2026-12-02T10:00:02Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":%s}]}}}`,
		end:     `{"timestamp":"2026-12-02T10:00:02Z","type":"event_msg","payload":{"type":"task_complete","duration_ms":2000}}`,
	},
	"agy": {
		prompt:  `{"type":"USER_INPUT","created_at":"2026-12-02T10:00:00Z","content":%s}`,
		working: `{"type":"PLANNER_RESPONSE","created_at":"2026-12-02T10:00:01Z","content":%s,"tool_calls":[{"name":"run_command","args":{"CommandLine":"ls"}}]}`,
		final:   `{"type":"PLANNER_RESPONSE","created_at":"2026-12-02T10:00:02Z","content":%s}`,
	},
	"pi": {
		prompt:  `{"type":"message","timestamp":"2026-12-02T10:00:00Z","message":{"role":"user","content":%s}}`,
		working: `{"type":"message","timestamp":"2026-12-02T10:00:01Z","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":%s}]}}`,
		final:   `{"type":"message","timestamp":"2026-12-02T10:00:02Z","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":%s}]}}`,
	},
	"opencode": {
		prompt:  `{"type":"user","id":"m1","data":{"text":%s,"time":{"created":1780000000000}}}`,
		working: `{"type":"assistant","id":"m2","data":{"time":{"created":1780000001000}},"parts":[{"type":"text","text":%s},{"type":"tool","id":"1","name":"read","state":{"status":"completed"}}]}`,
		final:   `{"type":"assistant","id":"m3","data":{"time":{"created":1780000002000}},"parts":[{"type":"text","text":%s}]}`,
	},
	"grok": {
		prompt:  `{"rexAt":1780000000,"role":"user","content":%s}`,
		working: `{"rexAt":1780000001,"role":"assistant","content":[{"type":"text","text":%s},{"type":"tool-call","toolCallId":"1","toolName":"Shell","args":{"command":"ls"}}]}`,
		final:   `{"rexAt":1780000002,"role":"assistant","content":[{"type":"text","text":%s}]}`,
	},
}

func reportRecord(t *testing.T, s *State, form, text string) {
	t.Helper()
	data, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	s.record(fmt.Appendf(nil, form, data))
	equal(t, "broken lines", s.Broken, 0)
}

func TestReportsOfEachAgent(t *testing.T) {
	none := Report{}
	planning, good := Report{"planning", "Reading the code."}, Report{"good", "All tests pass."}
	const stage, result = "STAGE planning: Reading the code.", "RESULT good: All tests pass."
	long := strings.Repeat("word ", 100000)
	cut := strings.TrimSpace(long[:reportLimit+3])
	for _, c := range []struct {
		name, working, final string
		stage, result        Report
	}{
		{"both", "I start.\n" + stage + "\nThen more.", "Done.\n\n" + result + "\n", planning, good},
		{"both in the final text", "I start.", stage + "\r\n" + result + "\r\n", planning, good},
		{"none", "I start.", "Done.", none, none},
		{"quoted", "> " + stage, "> " + result, none, none},
		{"in a list", "- " + stage + "\n1. " + stage + "\n  " + stage, "* " + result, none, none},
		{"in a fence", "```\n" + stage + "\n```", "```text\n" + result + "\n```", none, none},
		{"in an open fence", "~~~\n```\n" + stage, "~~~\n```\n" + result, none, none},
		{"after a fence", "- ```sh\n  ls\n  ```\n" + stage, "````\n```\n````\n" + result, planning, good},
		{"an unknown word", "STAGE dreaming: Sheep.", "RESULT great: All of it.", none, none},
		{"inside a line", "Now " + stage, "So " + result, none, none},
		{"without a sentence", "STAGE planning:", "RESULT good: ", none, none},
		{"text after the result", stage, result + "\nAnything else?", planning, none},
		{"a result before the final text", result, "Done.", none, none},
		{"a stage in a later text", "STAGE analyzing: Looking.\n" + stage, "STAGE waiting: For CI.\n" + result, Report{"waiting", "For CI."}, good},
		{"a very long line", "STAGE planning: " + long, "RESULT good: " + long, Report{"planning", cut}, Report{"good", cut}},
	} {
		for agent, lines := range reportAgents {
			t.Run(c.name+"/"+agent, func(t *testing.T) {
				s := NewState(agent)
				reportRecord(t, s, lines.prompt, stage+"\n"+result)
				equal(t, "the prompt's own stage", s.Turn.Stage, none)
				reportRecord(t, s, lines.working, c.working)
				equal(t, "a result while the turn runs", s.Result(), none)
				reportRecord(t, s, lines.final, c.final)
				if lines.end != "" {
					equal(t, "a result before the turn's end", s.Result(), none)
					s.record([]byte(lines.end))
				}
				equal(t, "stage", s.Turn.Stage, c.stage)
				equal(t, "result", s.Result(), c.result)

				reportRecord(t, s, lines.prompt, "Go on")
				equal(t, "stage after a prompt", s.Turn.Stage, none)
				equal(t, "result after a prompt", s.Result(), none)
			})
		}
	}
}

func TestResultOf(t *testing.T) {
	for _, c := range []struct {
		answer string
		want   Report
	}{
		{"", Report{}},
		{"\n \n", Report{}},
		{"Done.", Report{}},
		{"RESULT bad: The build fails.", Report{"bad", "The build fails."}},
		{"Report\n\nRESULT neutral: Nothing to do.\n\n", Report{"neutral", "Nothing to do."}},
		{"RESULT good: One.\nRESULT bad: Two.", Report{"bad", "Two."}},
		{"RESULT good: One.\nBut it's slow.", Report{}},
		{"Use ```RESULT good: x```\nRESULT good: Two.", Report{"good", "Two."}},
		{"```\nRESULT good: One.\n```", Report{}},
	} {
		equal(t, fmt.Sprintf("%q", c.answer), ResultOf(c.answer), c.want)
	}
}
