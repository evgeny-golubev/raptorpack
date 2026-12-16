package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const opencodeTestTables = `create table session_v2 (id text primary key, parent_id text, directory text, title text, model text,
		agent text, time_created integer, time_updated integer, time_busy integer, time_idle integer, time_archived integer);
	create table session_message (id text primary key, session_id text, type text, seq integer, data text);
	create table session_part (message_id text, ordinal integer, type text, data text);
	create table kv (key text primary key, value text)`

const opencodeTestSession = `insert into session_v2 values ('ses_1', null, '/src/oc', 'Hello',
	'{"id":"big","providerID":"zen","variant":"high"}', null, 1000000, 2000000, 5, 9, null)`

// opencodeTestAdapter has a database that these statements filled, and keeps
// nothing between two calls.
func opencodeTestAdapter(t *testing.T, running map[int]testProcess, statements ...string) (*opencodeAdapter, string) {
	t.Helper()
	o := adapters[OpenCode](testHost(t, running)).(*opencodeAdapter)
	o.sessions.ttl = 0
	testDB(t, o.db(), append([]string{opencodeTestTables}, statements...)...)
	return o, o.db()
}

func opencodeTestPane(pid int, started int64, folder string) Pane {
	return Pane{Identity: Identity{OpenCode, pid, started}, Folder: folder}
}

func opencodeTestRead(t *testing.T, o *opencodeAdapter) *Session {
	t.Helper()
	s, err := o.Session(t.Context(), opencodeTestPane(1, 0, "/src/oc"))
	if err != nil || s == nil {
		t.Fatalf("got %v, %v", s, err)
	}
	return s
}

func opencodeTestLines(t *testing.T, path string, want ...string) {
	t.Helper()
	if got := testRead(t, path); got != strings.Join(want, "\n")+"\n" {
		t.Errorf("got the copy\n%swant\n%s", got, strings.Join(want, "\n"))
	}
}

func TestOpenCodeSessionID(t *testing.T) {
	for args, want := range map[string]string{
		"opencode -s ses_abc12\n":            "ses_abc12",
		"opencode --session=ses_x9":          "ses_x9",
		"opencode --session ses_x9 --prompt": "ses_x9",
		"opencode -s other":                  "",
		"opencode --sessions ses_x9":         "",
		"opencode":                           "",
	} {
		if got := opencodeSessionID(args); got != want {
			t.Errorf("%q: got %q", args, got)
		}
	}
}

func TestOpenCodeDB(t *testing.T) {
	h := testHost(t, nil)
	o := adapters[OpenCode](h).(*opencodeAdapter)
	want := func(path string) {
		t.Helper()
		if got := o.db(); got != path {
			t.Errorf("got %q, want %q", got, path)
		}
	}
	want(filepath.Join(h.paths.Home, ".local", "share", "opencode", "opencode.db"))
	t.Setenv("XDG_DATA_HOME", "/data")
	want("/data/opencode/opencode.db")
	t.Setenv("OPENCODE_DB", "/own.db")
	want("/own.db")
}

func TestOpenCodeFindSession(t *testing.T) {
	var sessions []string
	for _, values := range []string{
		"'ses_old', null, '/src/oc', 100000, null", "'ses_new', null, '/src/oc', 200000, null",
		"'ses_child', 'ses_new', '/src/oc', 300000, null", "'ses_archived', null, '/src/oc', 300000, 1",
		"'ses_other', null, '/src/other', 300000, null",
	} {
		sessions = append(sessions, "insert into session_v2 (id, parent_id, directory, time_updated, time_archived) values ("+values+")")
	}
	o, _ := opencodeTestAdapter(t, map[int]testProcess{
		1: {args: "opencode"}, 2: {args: "opencode -s ses_old"}, 3: {args: "opencode --session=ses_gone"},
	}, sessions...)
	for name, test := range map[string]struct {
		pane Pane
		want string
	}{
		"the folder's newest":       {opencodeTestPane(1, 150, "/src/oc"), "ses_new"},
		"just before the start":     {opencodeTestPane(1, 202, "/src/oc"), "ses_new"},
		"none since the start":      {opencodeTestPane(1, 203, "/src/oc"), ""},
		"an unknown start":          {opencodeTestPane(1, 0, "/src/oc"), "ses_new"},
		"the process is gone":       {opencodeTestPane(9, 150, "/src/oc"), "ses_new"},
		"named, though older":       {opencodeTestPane(2, 900, "/elsewhere"), "ses_old"},
		"a named one that is gone":  {opencodeTestPane(3, 150, "/src/oc"), ""},
		"a folder without sessions": {opencodeTestPane(1, 0, "/src"), ""},
		"no folder":                 {opencodeTestPane(1, 0, ""), ""},
	} {
		s, err := o.Session(t.Context(), test.pane)
		got := ""
		if s != nil {
			got = s.ID
		}
		if err != nil || got != test.want {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, test.want)
		}
	}
}

func TestOpenCodeSession(t *testing.T) {
	o, db := opencodeTestAdapter(t, nil, opencodeTestSession,
		`insert into kv values ('models-dev:1:catalog', '{"body":"{}"}'), ('other', 'x'),
			('models-dev:2:catalog', '{"body":"{\"zen\":{\"models\":{\"big\":{\"limit\":{\"context\":200000}}}}}"}')`)
	o.sessions.ttl = time.Hour
	pane := opencodeTestPane(1, 1900, "/src/oc")
	want := Session{
		ID: "ses_1", Transcript: o.copies.path("ses_1"), Folder: "/src/oc", Title: "Hello", Started: 1900,
		Model: "big", ModelLabel: "big", Effort: "high", State: Idle, Status: transcript.Status{Window: 200000},
	}
	check := func(what string) {
		t.Helper()
		if s, err := o.Session(t.Context(), pane); err != nil || s == nil || !reflect.DeepEqual(*s, want) {
			t.Errorf("%s: got %+v, %v", what, s, err)
		}
	}
	check("a session")
	testDB(t, db, "update session_v2 set time_busy = 10, model = '[1]'", "drop table kv")
	check("reused")
	o.sessions.ttl = 0
	want.State, want.Model, want.ModelLabel, want.Effort, want.Status = Working, "", "", "", transcript.Status{}
	check("an unknown model")
	testDB(t, db, `update session_v2 set model = '{"id":"new","providerID":"zen","variant":7}'`)
	want.Model, want.ModelLabel = "new", "new"
	check("no list of models")
}

func TestOpenCodeState(t *testing.T) {
	for _, test := range []struct {
		busy, idle any
		want       State
	}{
		{int64(5), int64(9), Idle}, {int64(9), int64(5), Working}, {int64(5), int64(5), Idle},
		{int64(0), int64(0), Unknown}, {nil, nil, Unknown}, {"x", []byte("y"), Unknown},
	} {
		if got := opencodeState(row{"time_busy": test.busy, "time_idle": test.idle}); got != test.want {
			t.Errorf("%v, %v: got %q", test.busy, test.idle, got)
		}
	}
}

const (
	opencodeTestQuestion = `{"id":"q1","name":"question","state":{"status":"running","input":{"questions":[{"question":"A <b> & c?"}]}}}`

	opencodeLineSession  = `{"type":"session","seq":0,"id":"ses_1","data":{"directory":"/src/oc"}}`
	opencodeLinePrompt   = `{"type":"user","seq":1,"id":"msg_1","data":{"text":"hi","time":{"created":1000}},"parts":[]}`
	opencodeLineReply    = `{"type":"assistant","seq":2,"id":"msg_2","data":{"time":{"created":2000,"completed":3000}},"parts":[{"type":"text","text":"hello there"},{"type":"reasoning"}]}`
	opencodeLineQuestion = `{"type":"question","seq":2,"id":"q1","data":{"type":"tool",` + `"id":"q1","name":"question","state":{"status":"running","input":{"questions":[{"question":"A <b> & c?"}]}}}}`
)

func TestOpenCodeCopy(t *testing.T) {
	o, db := opencodeTestAdapter(t, nil, opencodeTestSession,
		`insert into session_message values
			('msg_3', 'ses_1', 'assistant', 3, '{"time":{"created":4000,"completed":null}}'),
			('msg_2', 'ses_1', 'assistant', 2, '{"time":{"created":2000,"completed":3000}}'),
			('msg_1', 'ses_1', 'user', 1, '{"text":"hi","time":{"created":1000}}'),
			('msg_x', 'ses_2', 'user', 1, '{"text":"another session"}')`,
		`insert into session_part values ('msg_2', 2, 'reasoning', null), ('msg_2', 1, 'text', '{"text":"hello there"}'),
			('msg_3', 1, 'tool', '`+opencodeTestQuestion+`')`)
	s := opencodeTestRead(t, o)
	opencodeTestLines(t, s.Transcript, opencodeLineSession, opencodeLinePrompt, opencodeLineReply, opencodeLineQuestion)

	reader := transcript.NewReader(s.Transcript, string(OpenCode))
	read := func() *transcript.State {
		t.Helper()
		if left, err := reader.Read(); err != nil || left != 0 || reader.State.Broken != 0 {
			t.Fatalf("%d bytes left, %d broken lines, %v", left, reader.State.Broken, err)
		}
		return reader.State
	}
	state := read()
	if state.Root != "/src/oc" || len(state.Prompts) != 1 || state.LastText.Text != "hello there" ||
		!state.Waiting["q1"] || state.Tools["q1"].Input.Questions[0].Question != "A <b> & c?" {
		t.Errorf("the parser read %+v", state)
	}

	// After a restart nothing is known but the copy.
	touch := func() { testDB(t, db, "update session_v2 set time_updated = time_updated + 1") }
	clear(o.copied)
	opencodeTestRead(t, o)
	touch()
	opencodeTestRead(t, o)
	opencodeTestLines(t, s.Transcript, opencodeLineSession, opencodeLinePrompt, opencodeLineReply, opencodeLineQuestion)

	testDB(t, db, `update session_message set data = '{"time":{"created":4000,"completed":6000}}' where id = 'msg_3'`,
		`update session_part set data = '{"type":"tool","id":"q1","name":"question","state":{"status":"completed"}}' where message_id = 'msg_3'`)
	opencodeTestRead(t, o)
	if strings.Contains(testRead(t, s.Transcript), "msg_3") {
		t.Error("copied without a change of the session")
	}
	touch()
	opencodeTestRead(t, o)
	opencodeTestLines(t, s.Transcript, opencodeLineSession, opencodeLinePrompt, opencodeLineReply, opencodeLineQuestion,
		`{"type":"assistant","seq":3,"id":"msg_3","data":{"time":{"created":4000,"completed":6000}},"parts":[{"type":"tool","id":"q1","name":"question","state":{"status":"completed"}}]}`)
	if after := read(); after != state || len(after.Waiting) != 0 || after.Requests != 2 {
		t.Errorf("after the answer the parser read %+v", after)
	}
}

func TestOpenCodeCopyRepairs(t *testing.T) {
	long := strings.Repeat("x", 100<<10)
	o, db := opencodeTestAdapter(t, nil, opencodeTestSession,
		`insert into session_message values ('msg_1', 'ses_1', 'user', 1, '{"text":"hi","time":{"created":1000}}'),
			('msg_2', 'ses_1', 'shell', 2, '{"output":"`+long+`"}')`)
	want := []string{opencodeLineSession, opencodeLinePrompt, `{"type":"shell","seq":2,"id":"msg_2","data":{"output":"` + long + `"},"parts":[]}`}
	path := o.copies.path("ses_1")
	whole := strings.Join(want, "\n") + "\n"
	for name, before := range map[string]string{
		"whole, with a long last line": whole,
		"half a line":                  whole[:len(whole)-50],
		"half of the first line":       opencodeLineSession[:20],
		"empty":                        "",
		"another format":               "not JSON\n",
		"no record":                    "null\n",
	} {
		testWrite(t, path, before)
		clear(o.copied)
		opencodeTestRead(t, o)
		if got := testRead(t, path); got != whole {
			t.Errorf("%s: got %d bytes, want %d", name, len(got), len(whole))
		}
	}

	var more []string
	for i := 3; i <= 600; i++ {
		more = append(more, fmt.Sprintf("('m%d', 'ses_1', 'user', %d, '{}')", i, i))
	}
	testDB(t, db, "insert into session_message values "+strings.Join(more, ","), "update session_v2 set time_updated = 3000000")
	opencodeTestRead(t, o)
	if got := strings.Count(testRead(t, path), "\n"); got != 601 {
		t.Errorf("a long session has %d lines", got)
	}
}

// opencodeTestState is what the parser makes of the session's copy.
func opencodeTestState(t *testing.T, o *opencodeAdapter) *transcript.State {
	t.Helper()
	r := transcript.NewReader(opencodeTestRead(t, o).Transcript, string(OpenCode))
	if left, err := r.Read(); err != nil || left != 0 || r.State.Broken != 0 {
		t.Fatalf("%d bytes left, %d broken lines, %v", left, r.State.Broken, err)
	}
	return r.State
}

const opencodeTestTouch = "update session_v2 set time_updated = time_updated + 1"

func TestOpenCodeQuestionChanges(t *testing.T) {
	o, db := opencodeTestAdapter(t, nil, opencodeTestSession,
		`insert into session_message values ('msg_1', 'ses_1', 'user', 1, '{"text":"hi"}'), ('msg_2', 'ses_1', 'assistant', 2, '{}')`)
	part := func(id, status, question string) string {
		return fmt.Sprintf(`('msg_2', 1, 'tool', '{"id":"%s","name":"question","state":{"status":"%s","input":{"questions":[{"question":"%s"}]}}}')`, id, status, question)
	}
	before := 0
	for _, step := range []struct {
		name, parts, want string
		lines             int // added
	}{
		{"asked", part("q1", "running", "One?"), "One?", 3},
		{"still open", part("q1", "running", "One?"), "One?", 0},
		{"changed", part("q1", "running", "One or two?"), "One or two?", 1},
		{"another", part("q1", "error", "One or two?") + "," + part("q2", "running", "Two?"), "Two?", 1},
		{"answered, and its message goes on", part("q2", "completed", "Two?"), "", 1},
		{"still none", part("q2", "completed", "Two?"), "", 0},
		{"a later one", part("q3", "pending", "Three?"), "Three?", 1},
		{"its message is gone", "", "", 1},
	} {
		testDB(t, db, opencodeTestTouch, "delete from session_part")
		if step.parts == "" {
			testDB(t, db, "delete from session_message where id = 'msg_2'")
		} else {
			testDB(t, db, "insert into session_part values "+step.parts)
		}
		state := opencodeTestState(t, o)
		got := ""
		for id := range state.Waiting {
			got += state.Tools[id].Input.Questions[0].Question
		}
		if got != step.want || state.Seq-before != step.lines {
			t.Errorf("%s: %q waits after %d more lines, want %q after %d", step.name, got, state.Seq-before, step.want, step.lines)
		}
		before = state.Seq
	}
}

// OpenCode was killed in the middle of an answer, and the session went on later.
func TestOpenCodeAnswerThatNeverEnds(t *testing.T) {
	o, db := opencodeTestAdapter(t, nil, opencodeTestSession,
		`insert into session_message values ('m1', 'ses_1', 'user', 1, '{"text":"one"}'), ('m2', 'ses_1', 'assistant', 2, '{}'),
			('m3', 'ses_1', 'user', 3, '{"text":"two"}')`,
		`insert into session_part values ('m2', 1, 'tool', '`+opencodeTestQuestion+`')`)
	// The second prompt may be queued while the answer still goes on.
	if s := opencodeTestState(t, o); len(s.Prompts) != 1 || len(s.Waiting) != 1 {
		t.Errorf("before the next answer: %+v", s)
	}
	testDB(t, db, opencodeTestTouch, `insert into session_message values ('m4', 'ses_1', 'assistant', 4, '{}')`)
	if s := opencodeTestState(t, o); len(s.Prompts) != 2 || s.Requests != 0 || len(s.Waiting) != 0 {
		t.Errorf("once the next answer has begun: %+v", s)
	}
	testDB(t, db, opencodeTestTouch, `update session_message set data = '{"error":"x"}' where id = 'm4'`)
	if s := opencodeTestState(t, o); len(s.Prompts) != 2 || s.Requests != 1 {
		t.Errorf("after the next answer: %+v", s)
	}
}

func TestOpenCodeCopyInParts(t *testing.T) {
	o, db := opencodeTestAdapter(t, nil, opencodeTestSession,
		"insert into session_v2 (id, parent_id, time_updated, time_busy, time_idle) values ('ses_2', 'ses_1', 5, 1, 2)")
	const count = 3*opencodeBatch - 1
	var messages, parts []string
	for _, session := range []string{"1", "2"} {
		for i := 1; i <= count; i++ {
			messages = append(messages, fmt.Sprintf(`('%s-%d', 'ses_%s', 'assistant', %d, '{"error":"x"}')`, session, i, session, i))
			parts = append(parts, fmt.Sprintf(`('%s-%d', 1, 'text', '{"text":"%d"}')`, session, i, i))
		}
	}
	testDB(t, db, "insert into session_message values "+strings.Join(messages, ","), "insert into session_part values "+strings.Join(parts, ","))

	o.copyTime = 0
	for i, want := range []int{opencodeBatch, 2 * opencodeBatch, count, count} {
		s := opencodeTestState(t, o)
		if s.Requests != want || s.LastText.Text != fmt.Sprint(want) {
			t.Errorf("reading %d: %d messages, the last %q, want %d", i+1, s.Requests, s.LastText.Text, want)
		}
		subagents, err := o.Subagents(t.Context(), &Session{ID: "ses_1"}, nil)
		if err != nil || len(subagents) != 1 || subagents[0].Finished != (want == count) {
			t.Errorf("reading %d: got %+v, %v", i+1, subagents, err)
		}
	}

	o.copyTime = time.Minute
	path := o.copies.path("ses_1")
	before := testRead(t, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	opencodeTestRead(t, o)
	if testRead(t, path) != before {
		t.Error("a copy that was deleted differs at once")
	}
}

// The cleanup of old copies must not take the messages of one still in use.
func TestOpenCodeOldCopy(t *testing.T) {
	for name, more := range map[string]string{
		"only looked at": "",
		"goes on":        `insert into session_message values ('m3', 'ses_1', 'user', 3, '{"text":"three"}')`,
	} {
		h := testHost(t, nil)
		start := func() *opencodeAdapter { return adapters[OpenCode](h).(*opencodeAdapter) }
		o := start()
		testDB(t, o.db(), opencodeTestTables, opencodeTestSession,
			`insert into session_message values ('m1', 'ses_1', 'user', 1, '{"text":"one"}'), ('m2', 'ses_1', 'user', 2, '{"text":"two"}')`)
		opencodeTestRead(t, o)
		path := o.copies.path("ses_1")
		want := testRead(t, path)
		long := time.Now().Add(-copiesKept - 24*time.Hour)
		if err := os.Chtimes(path, long, long); err != nil {
			t.Fatal(err)
		}
		if more != "" {
			testDB(t, o.db(), opencodeTestTouch, more)
			want += `{"type":"user","seq":3,"id":"m3","data":{"text":"three"},"parts":[]}` + "\n"
		}

		opencodeTestRead(t, start())
		if got := testRead(t, path); got != want {
			t.Errorf("%s: got\n%swant\n%s", name, got, want)
		}
	}
}

func TestOpenCodeOddOrder(t *testing.T) {
	o, db := opencodeTestAdapter(t, nil, opencodeTestSession)
	testDB(t, db, `insert into session_message values ('m1', 'ses_1', 'user', 'first', '{"text":"one"}')`)
	for range 2 {
		if s, err := o.Session(t.Context(), opencodeTestPane(1, 0, "/src/oc")); err == nil {
			t.Errorf("got %+v", s)
		}
	}
}

func TestOpenCodeLines(t *testing.T) {
	message := func(kind, data string) []row {
		return []row{{"id": "m", "type": kind, "seq": int64(8), "data": data}}
	}
	line := func(kind, data string) string {
		return `{"type":"` + kind + `","seq":8,"id":"m","data":` + data + `,"parts":[]}` + "\n"
	}
	first := func(lines []byte, _ int64, _ []string, _ bool) []byte { return lines }
	for name, test := range map[string]struct{ kind, data, want string }{
		"completed":             {"assistant", `{"time":{"completed":1}}`, line("assistant", `{"time":{"completed":1}}`)},
		"failed":                {"assistant", `{"error":{"name":"x"}}`, line("assistant", `{"error":{"name":"x"}}`)},
		"unfinished":            {"assistant", `{"time":{"created":1}}`, ""},
		"a time of wrong type":  {"assistant", `{"time":7}`, ""},
		"no JSON":               {"assistant", `{"time":`, ""},
		"more than one line":    {"user", "{\n \"text\": \"a\\nb\"\n}", line("user", `{"text":"a\nb"}`)},
		"a prompt without JSON": {"user", "hi", line("user", "{}")},
		"a list":                {"user", "[1]", line("user", "{}")},
	} {
		if got := string(first(opencodeLines(message(test.kind, test.data), nil, 0, 0))); got != test.want {
			t.Errorf("%s: got %s", name, got)
		}
	}

	for part, want := range map[string]string{
		`{"name":"question"}`: "q", `{"name":"question","state":7}`: "q", `{"name":"question","state":{"status":"completed"}}`: "",
		`{"name":"question","state":{"status":"error"}}`: "", `{"name":"shell"}`: "",
	} {
		data := strings.Replace(part, "{", `{"id":"q",`, 1)
		if line := opencodeQuestion(5, []string{"{}", data}); !strings.HasPrefix(line, `{"type":"question","seq":5,"id":"`+want+`"`) {
			t.Errorf("%s: got %s", part, line)
		}
	}
}

func TestOpenCodeSubagents(t *testing.T) {
	o, db := opencodeTestAdapter(t, nil, opencodeTestSession,
		`insert into session_v2 (id, parent_id, directory, title, agent, time_created, time_updated, time_busy, time_idle) values
			('ses_b', 'ses_1', '/src/oc', 'Explore', 'explore', 20000, 30000, 2, 1), ('ses_a', 'ses_1', '/src/oc', 'Plan', 'plan', 10000, 15000, 1, 2),
			('ses_c', 'ses_1', '/src/oc', 'New', null, 30000, 30000, null, null), ('../ses_d', 'ses_1', '/src/oc', 'Odd', null, 1, 1, 1, 2),
			('ses_e', 'ses_a', '/src/oc', 'Its own', null, 1, 1, 1, 2)`,
		`insert into session_message values ('m1', 'ses_a', 'assistant', 1, '{"model":{"id":"big"},"error":"x"}')`)
	want := []Subagent{
		{ID: "ses_a", Transcript: o.copies.path("ses_a"), Type: "plan", Description: "Plan", Started: 10, Updated: 15, Finished: true},
		{ID: "ses_b", Transcript: o.copies.path("ses_b"), Type: "explore", Description: "Explore", Started: 20, Updated: 30, Running: true},
		{ID: "ses_c", Transcript: o.copies.path("ses_c"), Description: "New", Started: 30, Updated: 30, Running: true},
	}
	check := func(done map[string]bool) {
		t.Helper()
		if got, err := o.Subagents(t.Context(), &Session{ID: "ses_1"}, done); err != nil || !slices.Equal(got, want) {
			t.Errorf("got %+v, %v", got, err)
		}
	}
	check(nil)
	opencodeTestLines(t, want[0].Transcript, `{"type":"assistant","seq":1,"id":"m1","data":{"model":{"id":"big"},"error":"x"},"parts":[]}`)
	agent := transcript.NewAgent("ses_a", string(OpenCode))
	if _, err := transcript.NewAgentReader(want[0].Transcript, agent).Read(&transcript.Gate{}); err != nil || agent.Steps != 1 || agent.Model != "big" {
		t.Errorf("the parser read %+v, %v", agent, err)
	}

	testDB(t, db, "update session_v2 set time_updated = 40000 where id = 'ses_b'",
		"insert into session_message values ('m2', 'ses_b', 'user', 1, '{}')")
	before := testRead(t, want[1].Transcript)
	want[1].Updated, want[1].Finished, want[1].Running = 40, true, false
	check(map[string]bool{"ses_b": true})
	if testRead(t, want[1].Transcript) != before {
		t.Error("copied a finished subagent again")
	}
}

func TestOpenCodeResumeArgv(t *testing.T) {
	o := &opencodeAdapter{}
	if got := o.ResumeArgv(&Session{ID: "ses_1"}); !slices.Equal(got, []string{"opencode", "--session", "ses_1"}) {
		t.Errorf("got %q", got)
	}
	for _, id := range []string{"", "--last", "a b"} {
		if got := o.ResumeArgv(&Session{ID: id}); got != nil {
			t.Errorf("%q: got %q", id, got)
		}
	}
}

func TestOpenCodeUnreadable(t *testing.T) {
	o := adapters[OpenCode](testHost(t, nil)).(*opencodeAdapter)
	o.sessions.ttl = 0
	read := func() [2]error {
		t.Helper()
		s, sessionErr := o.Session(t.Context(), opencodeTestPane(1, 0, "/src/oc"))
		subagents, err := o.Subagents(t.Context(), &Session{ID: "ses_1"}, nil)
		if s != nil || subagents != nil {
			t.Errorf("got %v, %v", s, subagents)
		}
		return [2]error{sessionErr, err}
	}
	if errs := read(); errors.Join(errs[:]...) != nil {
		t.Errorf("a missing folder: %v", errs)
	}
	testWrite(t, o.db(), strings.Repeat("not a database\n", 100))
	for _, err := range read() {
		if err == nil || err.Error() != "opencode.db: file is not a database" {
			t.Errorf("another format: %v", err)
		}
	}
	old := filepath.Join(t.TempDir(), "opencode.db")
	t.Setenv("OPENCODE_DB", old)
	testDB(t, old, "create table session (id text)")
	for _, err := range read() {
		if err == nil || err.Error() != "opencode.db: no such table: session_v2" {
			t.Errorf("OpenCode 1.x: %v", err)
		}
	}

	testDB(t, old, opencodeTestTables, strings.Replace(opencodeTestSession, "ses_1", "../ses_1", 1))
	if s, err := o.Session(t.Context(), opencodeTestPane(1, 0, "/src/oc")); err == nil {
		t.Errorf("an ID that is a path: got %+v", s)
	}
}
