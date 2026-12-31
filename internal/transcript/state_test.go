package transcript

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// stepParser's lines are {"at": …, "do": …}, where do names one of its steps.
type stepParser map[string]func(*State)

func (p stepParser) Record(s *State, line []byte) error {
	var r struct{ At, Do string }
	if err := Decode(line, &r); err != nil {
		return err
	}
	s.At = r.At
	if step := p[r.Do]; step != nil {
		step(s)
	}
	return nil
}

func (p stepParser) RecordAgent(a *Agent, line []byte, gate *Gate) error {
	var r struct{ At string }
	if err := Decode(line, &r); err != nil {
		return err
	}
	a.seen(epoch(r.At))
	gate.check(Decision{}, "Read", ToolInput{}, true)
	return nil
}

func useParser(t *testing.T, p Parser) {
	t.Helper()
	parsers["test"] = p
	t.Cleanup(func() { delete(parsers, "test") })
}

func stateStamp(second int) string {
	return fmt.Sprintf("2026-12-02T10:%02d:%02dZ", second/60, second%60)
}

func stateStep(s *State, second int, do string) {
	s.record(fmt.Appendf(nil, `{"at":%q,"do":%q}`, stateStamp(second), do))
}

func equal[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func msText(ms *int64) string {
	if ms == nil {
		return "none"
	}
	return fmt.Sprint(*ms)
}

func logText(s *State) string {
	var lines []string
	for _, e := range s.Log {
		lines = append(lines, fmt.Sprintf("%s|%s|%s|%s", e.Who, e.Kind, e.Text, e.Detail))
	}
	return strings.Join(lines, "\n")
}

func TestDecode(t *testing.T) {
	var r struct {
		A struct{ N int }
		B string
	}
	if err := Decode([]byte(`{"a":{"n":"x"},"b":"ok"}`), &r); err != nil || r.B != "ok" {
		t.Errorf("a value of another type: got %+v, %v", r, err)
	}
	for _, line := range []string{``, `{"a":{"n":"x"},"b":`, `nope`} {
		if Decode([]byte(line), &r) == nil {
			t.Errorf("%q: got no error", line)
		}
	}
}

func TestPromptsAndReplies(t *testing.T) {
	s := NewState("test")
	s.addPrompt(" \n ")
	equal(t, "prompts after a blank one", len(s.Prompts), 0)

	say := func(prompt, reply string) {
		s.Seq++
		if prompt != "" {
			s.addPrompt(prompt)
		}
		if reply != "" {
			s.reply(reply)
		}
	}
	say("\n first go ", "")
	say("", "thinking")
	say("", "first reply")
	say("go", "")
	say("", "second reply")
	say("go", "")
	say("", "third reply")
	say("queued", "")
	say("queued", "")

	equal(t, "prompts, without the repeated record", len(s.Prompts), 4)
	equal(t, "a prompt is trimmed", s.Prompts[0].Text, "first go")
	equal(t, "runs", len(s.Runs), 4)
	equal(t, "the last text", s.LastText, Reply{Text: "third reply", Seq: 7})
	equal(t, "the last prompt", s.LastPrompt, 8)
	equal(t, "a prompt in the log", s.Log[0].Text, "› first go")

	long := strings.Repeat("é", 3000)
	say("", long)
	equal(t, "a long reply is whole", s.LastText.Text, long)
}

func TestLimits(t *testing.T) {
	s := NewState("test")
	for i := 1; i <= 250; i++ {
		s.At = stateStamp(i)
		s.Seq++
		s.addPrompt(fmt.Sprint("prompt ", i))
		s.Seq++
		s.reply(fmt.Sprint("reply ", i))
		s.commandRan(commandRun{Command: fmt.Sprint("go test ./pkg", i), Failed: true, Error: fmt.Sprint("fail ", i)})
	}
	equal(t, "prompts", len(s.Prompts), 200)
	equal(t, "oldest prompt", s.Prompts[0].Text, "prompt 51")
	equal(t, "runs", len(s.Runs), 200)
	equal(t, "tests", len(s.Tests), 200)
	equal(t, "failures", len(s.Failures), 200)
	equal(t, "log", len(s.Log), 300)
	equal(t, "oldest log ID", s.Log[0].ID, 201)
	equal(t, "latest log ID", s.Log[299].ID, 500)

	for range 401 {
		s.Gate.check(Decision{}, "Read", ToolInput{}, false)
	}
	equal(t, "checks", len(s.Gate.Checks), 400)
	equal(t, "all checks", s.Gate.Total, 401)
}

func TestRunsEndWithTheirTurn(t *testing.T) {
	end := func(ms int64, final string) func(*State) {
		return func(s *State) { s.Turn.MS, s.Turn.Final = new(ms), final }
	}
	useParser(t, stepParser{
		"prompt":  func(s *State) { s.addPrompt("Go") },
		"reply":   func(s *State) { s.reply("Done") },
		"end":     end(20000, ""),
		"end now": end(0, ""),
		"final":   end(1, "m1"),
		"stop":    (*State).stopTurn,
	})
	for _, c := range []struct {
		name  string
		steps []string // one every 10 seconds
		run   string
	}{
		{"still going", []string{"prompt", "reply"}, "none"},
		{"by the clock", []string{"prompt", "reply", "end"}, "20000"},
		{"with no length of its own", []string{"prompt", "end now"}, "10000"},
		{"stopped", []string{"prompt", "stop"}, "none"},
		{"recorded twice", []string{"prompt", "prompt", "end"}, "20000"},
		{"ended again", []string{"prompt", "end", "end"}, "10000"},
		{"the final message's later record", []string{"prompt", "final", "final"}, "20000"},
		{"a record after the final message", []string{"prompt", "final", "other"}, "10000"},
	} {
		s := NewState("test")
		for i, do := range c.steps {
			stateStep(s, i*10, do)
		}
		equal(t, c.name+": runs", len(s.Runs), 1)
		equal(t, c.name, msText(s.Runs[0].MS), c.run)
	}

	s := NewState("test")
	s.record([]byte(`{"do":"prompt"}`))
	s.record([]byte(`{"do":"end"}`))
	equal(t, "without times the turn's own length", msText(s.Runs[0].MS), "20000")
}

func TestStopTurn(t *testing.T) {
	s := NewState("test")
	s.At = stateStamp(70)
	s.stopTurn()
	equal(t, "no turn", msText(s.Turn.MS), "none")

	s.addPrompt("Go on")
	s.At = stateStamp(90)
	s.stopTurn()
	equal(t, "length", msText(s.Turn.MS), "20000")
	equal(t, "stopped", s.Turn.Stopped, true)

	s.At = stateStamp(99)
	s.stopTurn()
	equal(t, "an ended turn stays", msText(s.Turn.MS), "20000")

	s.addPrompt("More")
	s.At = stateStamp(80)
	ms, ok := s.elapsed()
	equal(t, "a clock that went back", fmt.Sprint(ms, ok), "0 true")
}

func TestUnknownAgent(t *testing.T) {
	claude, had := parsers["claude"]
	t.Cleanup(func() {
		delete(parsers, "claude")
		if had {
			parsers["claude"] = claude
		}
	})
	parsers["claude"] = stepParser{"prompt": func(s *State) { s.addPrompt("Go") }}
	s := NewState("")
	s.record([]byte(`{"do":"prompt"}`))
	equal(t, "read as Claude's", len(s.Prompts), 1)
}

func TestBrokenLines(t *testing.T) {
	useParser(t, stepParser{"prompt": func(s *State) { s.addPrompt("Go") }})
	s := NewState("test")
	for _, line := range []string{`{"do":"prompt"}`, `{"do":`, `[]`, `x`} {
		s.record([]byte(line))
	}
	equal(t, "lines", s.Seq, 4)
	equal(t, "broken", s.Broken, 2)
}

func TestEdited(t *testing.T) {
	s := NewState("test")
	s.Root = "/src/app"
	hunk := Hunk{OldStart: 3, OldLines: 2, NewStart: 3, NewLines: 3, Lines: []string{" k", "-a", "+b", "+c"}}
	s.edited("Write", "/src/app/a.lua", []Hunk{hunk}, true)
	s.edited("Edit", "/src/app/b.lua", nil, false)
	f := s.edited("Edit", "/src/app/a.lua", []Hunk{hunk}, false)

	equal(t, "a file", fmt.Sprint(len(f.Hunks), f.Added, f.Removed, f.Created), "2 4 2 true")
	equal(t, "order", strings.Join(s.Turn.Order, " "), "/src/app/a.lua /src/app/b.lua")
	equal(t, "edits", s.Turn.Edits, 3)
	equal(t, "log", logText(s), "main||Write → a.lua|\nmain||Edit → b.lua|\nmain||Edit → a.lua|")

	for path, want := range map[string]string{"/x/a": "/x/a", "./a": "/src/app/a", "lib/a": "/src/app/lib/a"} {
		equal(t, path, s.absolute(path), want)
	}
	equal(t, "without a root", NewState("test").absolute("a"), "a")
}

// A turn of many hours must not keep all the text that it wrote.
func TestHunkLimit(t *testing.T) {
	s := NewState("test")
	big := createdHunks(strings.Repeat(strings.Repeat("x", 99)+"\n", hunkLimit/200))
	var f *FileEdit
	for range 5 {
		f = s.edited("Write", "/a", big, true)
	}
	equal(t, "hunks", len(f.Hunks), 1)
	equal(t, "cut", f.Cut, true)
	equal(t, "added, with those left out", f.Added, 5*(hunkLimit/200))
	small := s.edited("Edit", "/b", replacedHunks("a", "b"), false)
	equal(t, "a small edit still fits", fmt.Sprint(len(small.Hunks), small.Cut), "1 false")
	equal(t, "empty lines count too", s.edited("Write", "/c", createdHunks(strings.Repeat("\n", hunkLimit/4)), true).Cut, true)

	s.Seq++
	s.addPrompt("More")
	equal(t, "the next turn", s.edited("Write", "/a", big, true).Cut, false)
}

// What is kept of a long text must not hold all of it in memory.
func TestKeptTextIsSmall(t *testing.T) {
	const long = 64 << 10
	output := "boom\\n" + strings.Repeat("x", long)
	for name, records := range map[string][]string{
		"pi": piCall("bash", `{"command":"run"}`, `,"isError":true,"content":"`+output+`"`),
		"agy": {`{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command","args":{"CommandLine":"run"}}]}`,
			`{"type":"GENERIC","status":"ERROR","content":"` + output + `"}`},
		"claude": {`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"1","name":"Bash","input":{"command":"run <<E\n` + output + `"}}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"1","is_error":true,"content":"` + output + `"}]}}`},
		"codex": {codexItemLine(1, `{"type":"CommandExecution","status":"failed","command":"run","aggregated_output":"`+output+`"}`)},
		"grok": {`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"1","toolName":"Shell","args":{"command":"run"}}]}`,
			`{"role":"tool","content":[{"type":"tool-result","toolCallId":"1","isError":true,"result":"` + output + `"}]}`},
		"opencode": {openCodeTools(`{"type":"tool","id":"1","name":"shell","state":{"status":"error","input":{"command":"run"},"content":[{"text":"` + output + `"}]}}`)},
	} {
		s := NewState(name)
		before := heapInUse()
		for range 100 {
			for _, record := range records {
				s.record([]byte(record))
			}
		}
		grown := heapInUse() - before
		equal(t, name+": failures", len(s.Failures), 100)
		if grown > 20*long {
			t.Errorf("%s: kept %d KB", name, grown>>10)
		}
		runtime.KeepAlive(s)
	}
}

func heapInUse() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func TestCompacted(t *testing.T) {
	s := NewState("test")
	s.compacted()
	equal(t, "count", s.Compactions, 1)
	equal(t, "log", logText(s), "main|lifecycle|Compacted context|")
}

func TestAgentRecord(t *testing.T) {
	useParser(t, stepParser{})
	a, gate := NewAgent("a1", "test"), newGate()
	for _, line := range []string{`{}`, `{"at":"` + stateStamp(1) + `"}`, `{"at":"` + stateStamp(9) + `"}`} {
		if err := a.record([]byte(line), &gate); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, "start", a.Start, epoch(stateStamp(1)))
	equal(t, "last", a.Last, epoch(stateStamp(9)))
	equal(t, "a subagent's check", gate.Checks[0].Sub, true)

	for _, target := range []string{"a", "", "c", "TOKEN=abc ./run"} {
		a.usedTool("Read", target)
	}
	equal(t, "tools", strings.Join(a.Tools, ", "), "Read, Read c, Read TOKEN=••• ./run")
}

// A running turn and one that ended at once must not look the same to a pane.
func TestStateJSON(t *testing.T) {
	s := NewState("test")
	s.At = stateStamp(0)
	s.addPrompt("Go")
	s.Tools["b1"] = Tool{Name: "Bash", Input: ToolInput{Command: "TOKEN=abc ./run", Args: "API_KEY=abc"}}
	s.AgyPending = []Tool{s.Tools["b1"]}
	const url = "https://me:abc@x.example/a?token=abc&b=1"
	fetch := ToolInput{
		URL: url, FilePath: url, NotebookPath: url, Path: url, Pattern: url, Description: url, Plan: url,
		Questions: []Question{{"Use " + url + " ?"}},
	}
	s.Tools["w1"] = Tool{Name: "WebFetch", Input: fetch}
	send := func() (State, string) {
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var got State
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		return got, string(data)
	}

	got, data := send()
	equal(t, "a running turn", msText(got.Turn.MS), "none")
	equal(t, "a command", got.Tools["b1"].Input.Command, "TOKEN=••• ./run")
	equal(t, "the parser's own command", s.Tools["b1"].Input.Command, "TOKEN=abc ./run")
	const masked = "https://•••@x.example/a?token=•••&b=1"
	equal(t, "a URL", got.Tools["w1"].Input.URL, masked)
	equal(t, "a question", got.Tools["w1"].Input.Questions[0].Question, "Use "+masked+" ?")
	equal(t, "the parser's own question", fetch.Questions[0].Question, "Use "+url+" ?")
	equal(t, "a URL as the target", fetch.target(), masked)
	if strings.Contains(data, "abc") {
		t.Errorf("a secret in %s", data)
	}

	s.Turn.MS = new(int64)
	got, _ = send()
	equal(t, "a turn that ended at once", msText(got.Turn.MS), "0")
}

func TestAsks(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{"The tests pass. Should I commit this?", true},
		{"Two ways:\n\n1. Keep the flag\n2. Drop it\n\n**Which one do you want?**\n\n", true},
		{"I can also update the docs (or do you want to do that yourself?)", true},
		{"It ended with \"Continue?\"", true},
		{"変更をコミットしますか？", true},
		{"「コミットしますか？」\r\n", true},
		{strings.Repeat("A long report.\n", 1000) + "Shall I go on?", true},
		{"Why did it fail? The port was taken. It's fixed now.", false},
		{"Should I commit this?\n\nUntil then I leave the branch as it is.", false},
		{"The prompt is now:\n\n```\nOverwrite the file?\n```", false},
		{"The prompt is now:\n\n~~~text\nOverwrite the file?\n~~~\n", false},
		{"The pattern is `colou?`", false},
		{"Overwrite?\n)", false},
		{"Done.", false},
	} {
		s := NewState("test")
		s.Seq, s.At = 1, stateStamp(1)
		s.addPrompt("go")
		s.Seq++
		s.reply(c.text)
		equal(t, "while the turn runs", s.Asks(), false)
		s.Turn.MS = new(int64)
		if got := s.Asks(); got != c.want {
			t.Errorf("%q: got %v, want %v", c.text, got, c.want)
		}
	}
}

// Each agent's own records of a question that ends a turn, and of the next prompt.
func TestAsksOfEachAgent(t *testing.T) {
	codex := func(item string) string {
		return `{"timestamp":"2026-12-02T10:00:01Z","type":"event_msg","payload":` + item + `}`
	}
	for agent, c := range map[string]struct {
		asks []string
		next []string
	}{
		"claude": {[]string{
			`{"type":"user","timestamp":"2026-12-02T10:00:00Z","message":{"content":"Fix it"}}`,
			`{"type":"assistant","timestamp":"2026-12-02T10:00:01Z","message":{"id":"m1","stop_reason":"end_turn","content":[{"type":"text","text":"Fixed. Commit it?"}]}}`,
		}, []string{`{"type":"user","timestamp":"2026-12-02T10:00:02Z","message":{"content":"Yes"}}`}},
		"codex": {[]string{
			codex(`{"type":"task_started"}`),
			codex(`{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Fix it"}]}}`),
			codex(`{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"Fixed. Commit it?"}]}}`),
			codex(`{"type":"task_complete","duration_ms":1000}`),
		}, []string{codex(`{"type":"task_started"}`)}},
		"agy": {[]string{
			`{"type":"USER_INPUT","created_at":"2026-12-02T10:00:00Z","content":"Fix it"}`,
			`{"type":"PLANNER_RESPONSE","created_at":"2026-12-02T10:00:01Z","content":"Fixed. Commit it?"}`,
		}, []string{`{"type":"USER_INPUT","created_at":"2026-12-02T10:00:02Z","content":"Yes"}`}},
		"pi": {[]string{
			`{"type":"message","timestamp":"2026-12-02T10:00:00Z","message":{"role":"user","content":"Fix it"}}`,
			`{"type":"message","timestamp":"2026-12-02T10:00:01Z","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Fixed. Commit it?"}]}}`,
		}, []string{`{"type":"message","timestamp":"2026-12-02T10:00:02Z","message":{"role":"user","content":"Yes"}}`}},
		"opencode": {[]string{
			`{"type":"user","id":"m1","data":{"text":"Fix it","time":{"created":1780000000000}}}`,
			`{"type":"assistant","id":"m2","data":{"time":{"created":1780000001000,"completed":1780000002000}},"parts":[{"type":"text","text":"Fixed. Commit it?"}]}`,
		}, []string{`{"type":"user","id":"m3","data":{"text":"Yes","time":{"created":1780000003000}}}`}},
		"grok": {[]string{
			`{"role":"user","content":"Fix it"}`,
			`{"role":"assistant","content":[{"type":"text","text":"Fixed. Commit it?"}]}`,
		}, []string{`{"rexAt":1780000003,"role":"user","content":"Yes"}`}},
	} {
		s := NewState(agent)
		for _, line := range c.asks {
			s.record([]byte(line))
		}
		equal(t, agent+" asks", s.Asks(), true)
		for _, line := range c.next {
			s.record([]byte(line))
		}
		equal(t, agent+" goes on", s.Asks(), false)
	}

	s := NewState("claude")
	for _, line := range []string{
		`{"type":"user","timestamp":"2026-12-02T10:00:00Z","message":{"content":"Fix it"}}`,
		`{"type":"assistant","timestamp":"2026-12-02T10:00:01Z","message":{"id":"m1","stop_reason":"tool_use","content":[{"type":"text","text":"What does the log say?"}]}}`,
		`{"type":"user","timestamp":"2026-12-02T10:00:02Z","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
	} {
		s.record([]byte(line))
	}
	equal(t, "an interrupted turn", s.Asks(), false)

	s.addPrompt("Go on")
	s.Seq++
	s.reply("RESULT good: Fixed.")
	s.stopTurn()
	equal(t, "the result of an interrupted turn", s.Result(), Report{})

	s = NewState("codex")
	for _, item := range []string{
		`{"type":"task_started"}`,
		`{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Fix it"}]}}`,
		`{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"What does the log say?"}]}}`,
		`{"type":"turn_aborted","duration_ms":1000}`,
	} {
		s.record([]byte(codex(item)))
	}
	equal(t, "an interrupted turn of codex", s.Asks(), false)
}
