package transcript

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

func openCodeRead(lines ...string) *State {
	s := NewState("opencode")
	for _, line := range lines {
		s.record([]byte(line))
	}
	return s
}

// openCodeTools is a message with these tool parts.
func openCodeTools(parts ...string) string {
	return `{"type":"assistant","seq":2,"id":"m2","data":{"time":{"completed":1763829620000}},"parts":[` + strings.Join(parts, ",") + `]}`
}

const (
	openCodeSession  = `{"type":"session","seq":0,"id":"ses_1","data":{"directory":"/src/oc"}}`
	openCodePrompt   = `{"type":"user","seq":1,"id":"m1","data":{"text":" go\n","time":{"created":1763829615000}},"parts":[]}`
	openCodeQuestion = `{"type":"question","seq":1,"id":"q1","data":{"id":"q1","name":"question","state":{"status":"running","input":{"questions":[{"question":"Colour?"},{"header":"Size"}]}}}}`
)

func TestOpenCodeTurnEnds(t *testing.T) {
	s := openCodeRead(openCodePrompt, openCodeTools(`{"type":"text","text":"Let me look."}`, `{"type":"tool","id":"t1","name":"read"}`))
	equal(t, "a turn with a tool call", msText(s.Turn.MS), "none")
	equal(t, "its text", s.LastText.Text, "Let me look.")

	done := `{"type":"assistant","data":{"time":{"created":1763829621000,"completed":1763829625900}},"parts":[{"type":"reasoning","text":"hm"},{"type":"text","text":" "}]}`
	s.record([]byte(done))
	equal(t, "a turn without one", msText(s.Turn.MS), "10000")
	equal(t, "its run", msText(s.Runs[0].MS), "10000")
	equal(t, "neither reasoning nor a blank text is a reply", s.LastText.Text, "Let me look.")
	s.record([]byte(strings.ReplaceAll(done, "17638296259", "17638296309")))
	equal(t, "a turn ends once", msText(s.Turn.MS), "10000")
	equal(t, "the working time", s.ClaudeMS, 10000)

	s = openCodeRead(openCodePrompt, `{"type":"assistant","data":{"time":{"created":1,"completed":2}}}`)
	equal(t, "a turn that ends without a real time", msText(s.Turn.MS), "0")

	s = openCodeRead(openCodePrompt, `{"type":"assistant","data":{"content":[{"type":"text","text":"Hi."}]},"parts":[]}`)
	equal(t, "parts inside the message", s.LastText.Text, "Hi.")
}

func TestOpenCodeQuestionChanges(t *testing.T) {
	waits := func(s *State) string {
		ids := slices.Sorted(maps.Keys(s.Waiting))
		equal(t, "tools", len(s.Tools), len(ids))
		return strings.Join(ids, ",")
	}
	s := openCodeRead(openCodePrompt, openCodeQuestion, strings.ReplaceAll(openCodeQuestion, "q1", "q2"))
	equal(t, "replaced", waits(s), "q2")
	s.record([]byte(`{"type":"question","seq":1,"id":"","data":{}}`))
	equal(t, "withdrawn", waits(s), "")
	s = openCodeRead(openCodePrompt, openCodeQuestion, openCodeTools(`{"type":"text","text":"Never mind."}`))
	equal(t, "gone from its message", waits(s), "")

	s = openCodeRead(strings.Replace(openCodeQuestion, `{"header":"Size"}`, `"Size?"`, 1))
	equal(t, "a question that is only a text", s.Tools["q1"].Input.Questions[1].Question, "Size?")
}

func TestOpenCodeQuestions(t *testing.T) {
	s := openCodeRead(openCodePrompt, openCodeQuestion)
	equal(t, "questions", len(s.Tools["q1"].Input.Questions), 2)
	equal(t, "a question with only a header", s.Tools["q1"].Input.Questions[1].Question, "Size")
	equal(t, "it waits", s.Waiting["q1"], true)
	for _, status := range []string{"completed", "error"} {
		s := openCodeRead(openCodePrompt, openCodeQuestion,
			openCodeTools(`{"type":"tool","id":"q1","name":"question","state":{"status":"`+status+`"}}`))
		equal(t, status+": waiting", len(s.Waiting), 0)
		equal(t, status+": tools", len(s.Tools), 0)
	}
	s = openCodeRead(openCodeQuestion, `{"type":"user","data":{}}`)
	equal(t, "a user message without text ends it", len(s.Waiting)+len(s.Tools), 0)
	equal(t, "and is no prompt", len(s.Prompts), 0)
}

func TestOpenCodeTools(t *testing.T) {
	s := openCodeRead(openCodeSession, openCodePrompt, openCodeTools(
		`{"type":"tool","name":"read","state":{"input":{"path":"./a.go"}}}`,
		`{"type":"tool","name":"read","state":{"status":"error","input":{"path":"gone.go"}}}`,
		`{"type":"tool","name":"grep","state":{"input":{"pattern":"TOKEN=abc"}}}`,
		`{"type":"tool","name":"glob","state":{"input":{"filePath":"/src/oc/x","pattern":"*.go"}}}`,
		`{"type":"tool","name":"execute"}`,
		`{"type":"tool","name":"webfetch","state":{"input":{"url":"https://me:secret@example.com/docs/"}}}`,
		`{"type":"tool","name":"websearch","state":{"input":{"query":"TOKEN=abc"}}}`,
		`{"type":"tool","name":"subagent","state":{"input":{"description":"Find it","agent":"explore"}}}`,
		`{"type":"tool","name":"task","state":{"status":"error","input":{"agent":"explore"}}}`,
		`{"type":"tool","name":"write","state":{"status":"error","input":{"path":"no.go","content":"x"}}}`,
		`{"type":"tool","name":"apply_patch","state":{"metadata":{"files":[{"path":"new.go","diff":"@@ -0,0 +1 @@\n+x\n","type":"add"},{"patch":"no path"}]}}}`,
	), `{"type":"compaction","data":{}}`)
	equal(t, "log", logText(s), strings.Join([]string{
		"main||› go|",
		"main|explore|read a.go|",
		"main|explore|grep TOKEN=•••|",
		"main|explore|glob /src/oc/x|",
		"main|workflow|execute|",
		"main|web|•••@example.com/docs|",
		"main|search|TOKEN=•••|",
		"agent||done · Find it|",
		"agent||done · explore|",
		"main||Write → new.go|",
		"main|lifecycle|Compacted context|",
	}, "\n"))
	equal(t, "errors", s.Turn.Errors, 3)
	equal(t, "agents", s.Turn.Agents, 2)
	equal(t, "edits", s.Turn.Edits, 1)
	equal(t, "compactions", s.Compactions, 1)
	f := s.Turn.Files["/src/oc/new.go"]
	if f == nil {
		t.Fatalf("no relative path from the session's folder in %v", s.Turn.Order)
	}
	equal(t, "an added file", f.Created, true)
	equal(t, "its lines", f.Added, 1)
}

func TestOpenCodeCommands(t *testing.T) {
	s := openCodeRead(openCodePrompt, openCodeTools(
		`{"type":"tool","name":"bash","state":{"status":"completed","input":{"command":"make","description":"Build it"},"content":[{"type":"file"},{"type":"text","text":"TOKEN=abc123 is bad\nmore"}],"metadata":{"exit":2}}}`,
		`{"type":"tool","name":"shell","state":{"status":"error","input":{"command":"make all"},"content":[{"type":"text","text":"denied"}],"metadata":{"exit":1}}}`,
		`{"type":"tool","name":"shell","state":{"status":"error","input":{"command":"make it"},"content":[{"type":"text","text":"aborted"}]}}`,
	),
		`{"type":"shell","data":{"command":"make typed","output":"oops\nmore","exit":3}}`,
		`{"type":"shell","data":{"command":"make fine","output":"ok","exit":0}}`,
		`{"type":"shell","data":{"command":"make unknown","output":"ok","exit":null}}`,
	)
	equal(t, "errors, each call once", s.Turn.Errors, 3)
	var failures []string
	for _, f := range s.Failures {
		failures = append(failures, f.Command+"|"+f.Error)
	}
	equal(t, "failures", strings.Join(failures, "\n"), strings.Join([]string{
		"make|exit 2: TOKEN=••• is bad",
		"make all|exit 1: denied",
		"make it|aborted",
		"make typed|oops",
	}, "\n"))
	equal(t, "a command's own words", s.Log[1].Text+"|"+s.Log[1].Detail, "✗ Build it|make")
	equal(t, "the last log line", s.Log[len(s.Log)-1].Text, "make unknown")
}

func TestOpenCodeSubagent(t *testing.T) {
	a, gate := NewAgent("ses_c", "opencode"), newGate()
	for _, line := range []string{
		`{"type":"user","data":{"text":"look","time":{"created":1763829615000}},"parts":[]}`,
		`{"type":"assistant","data":{"model":{"id":"small"},"tokens":{"input":5,"cache":{"read":20,"write":3}},"time":{"created":1763829616000,"completed":1763829620999}},"parts":[` +
			`{"type":"tool","name":"read","state":{"input":{"path":"/src/oc/a.go"}}},` +
			`{"type":"tool","name":"shell","state":{"input":{"command":"TOKEN=abc123 make","description":"Build"}}},` +
			`{"type":"tool","name":"grep","state":{"input":{"pattern":"x y"}}},` +
			`{"type":"tool","name":"execute"}]}`,
		`{"type":"assistant","data":{"time":{"created":1763829630000}},"parts":[{"type":"text","text":"Found it."},{"type":"text","text":" "}]}`,
	} {
		if err := a.record([]byte(line), &gate); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, "steps", a.Steps, 2)
	equal(t, "start", a.Start, 1763829615)
	equal(t, "last", a.Last, 1763829630)
	equal(t, "model", a.Model, "small")
	equal(t, "context", a.Context, 28)
	equal(t, "the latest tools", strings.Join(a.Tools, "|"), "shell TOKEN=••• make|grep x y|execute")
	equal(t, "answer", a.Answer, "Found it.")
	equal(t, "gate", gate.Total, 0)

	line := openCodeTools(`{"type":"tool","name":"edit","state":{"input":{"filePath":"/src/oc/b.go"}}}`)
	if err := a.record([]byte(line), &gate); err != nil {
		t.Fatal(err)
	}
	equal(t, "a path under its other name", a.Tools[2], "edit /src/oc/b.go")
}

// Each value of a real line is replaced by one of every type, or left out.
func TestOpenCodeOddRecords(t *testing.T) {
	transcript, err := os.ReadFile("testdata/opencode/reply.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	odd := []any{nil, true, "", "x", -1.5, 1e300, []any{}, []any{nil, "x", map[string]any{}}, map[string]any{}}
	for line := range strings.Lines(string(transcript)) {
		var record any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		check := func() {
			data := caseJSON(record)
			s := openCodeRead(openCodeSession, openCodePrompt, openCodeQuestion, string(data), openCodePrompt)
			if s.Broken != 0 || len(s.Prompts) == 0 {
				t.Errorf("%s: got %d broken lines and %d prompts", data, s.Broken, len(s.Prompts))
			}
			caseJSON(s)
			a, gate := NewAgent("sub", "opencode"), newGate()
			if err := a.record(data, &gate); err != nil {
				t.Errorf("%s: %v", data, err)
			}
		}
		var walk func(v any)
		walk = func(v any) {
			switch v := v.(type) {
			case map[string]any:
				for _, key := range slices.Collect(maps.Keys(v)) {
					value := v[key]
					delete(v, key)
					check()
					for _, o := range odd {
						v[key] = o
						check()
					}
					v[key] = value
					walk(value)
				}
			case []any:
				for i, value := range v {
					for _, o := range odd {
						v[i] = o
						check()
					}
					v[i] = value
					walk(value)
				}
			}
		}
		walk(record)
	}

	s := openCodeRead(openCodePrompt, openCodeTools(`5`, `{"type":"tool","name":7,"state":"x"}`,
		`{"type":"tool","name":"write","state":{"status":3,"input":{"path":"/a","content":{}}}}`))
	equal(t, "a good part beside odd ones", strings.Join(s.Turn.Order, " "), "/a")
	equal(t, "a broken line", openCodeRead(`{"type":`).Broken, 1)
}
