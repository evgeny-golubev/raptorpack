package hook

import (
	"encoding/json"
	"io"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const askPayload = `{"session_id":"s","hook_event_name":"PermissionRequest","tool_name":"AskUserQuestion","tool_input":{
	"questions":[
		{"question":"Which <fruit>?","header":"Fruit","multiSelect":true,"new":1.0,
			"options":[{"label":"Apple","description":"red","preview":"<b>"},{"label":"Plum","description":"blue"}]},
		{"question":"When?","header":"Time","multiSelect":false,"options":[{"label":"Now","description":""}]}],
	"big":12345678901234567890,"metadata":{"source":"x"}}}`

// questionDaemon gives each question the next of its replies: a wire.HookAnswers,
// a *wire.Error, or nil to keep it open.
type questionDaemon struct {
	listener net.Listener

	mu        sync.Mutex
	replies   []any
	conns     []net.Conn
	questions []wire.HookQuestion
	done      []string
}

func startQuestionDaemon(t *testing.T, socket string, replies ...any) *questionDaemon {
	t.Helper()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	d := &questionDaemon{listener: listener, replies: replies}
	t.Cleanup(d.stop)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			d.mu.Lock()
			d.conns = append(d.conns, conn)
			d.mu.Unlock()
			go d.serve(conn)
		}
	}()
	return d
}

func (d *questionDaemon) stop() {
	_ = d.listener.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, conn := range d.conns {
		_ = conn.Close()
	}
}

func (d *questionDaemon) serve(conn net.Conn) {
	send := func(m wire.Message) {
		line, _ := wire.Encode(m)
		_, _ = conn.Write(line)
	}
	lines := wire.NewReader(conn)
	if _, err := lines.Read(); err != nil {
		return
	}
	send(wire.Message{Welcome: &wire.Welcome{Version: "1"}})
	for {
		m, err := lines.Read()
		if err != nil {
			return
		}
		if reply := d.reply(m); reply != nil {
			send(*reply)
		}
	}
}

func (d *questionDaemon) reply(m wire.Message) *wire.Message {
	d.mu.Lock()
	defer d.mu.Unlock()
	if m.Method == wire.MethodHookQuestionDone {
		var p wire.HookQuestionDone
		_ = json.Unmarshal(m.Params, &p)
		d.done = append(d.done, p.ID)
		return &wire.Message{ID: m.ID}
	}
	var p wire.HookQuestion
	_ = json.Unmarshal(m.Params, &p)
	d.questions = append(d.questions, p)
	if len(d.replies) == 0 {
		return nil
	}
	next := d.replies[0]
	d.replies = d.replies[1:]
	switch next := next.(type) {
	case nil:
		return nil
	case *wire.Error:
		return &wire.Message{ID: m.ID, Error: next}
	}
	raw, _ := json.Marshal(next)
	return &wire.Message{ID: m.ID, Result: raw}
}

func (d *questionDaemon) got() (questions []wire.HookQuestion, done []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.questions), slices.Clone(d.done)
}

func questionSocket(t *testing.T) string {
	t.Helper()
	d := newFakeDaemon(t)
	d.stop()
	return d.socket
}

func asking(t *testing.T, socket string, adjust func(*Hook)) <-chan result {
	t.Helper()
	var stdout, stderr strings.Builder
	h := newHook(socket, askPayload, "claude --resume", &stdout, &stderr)
	if adjust != nil {
		adjust(h)
	}
	ended := make(chan result, 1)
	go func() {
		code := h.Run(t.Context(), []string{"claude", "question"})
		ended <- result{code, stdout.String(), stderr.String()}
	}()
	return ended
}

var answers = wire.HookAnswers{Answers: map[string]string{"Which <fruit>?": "Apple, Plum", "When?": "later"}}

func expectAnswer(t *testing.T, ended <-chan result) {
	t.Helper()
	var got result
	select {
	case got = <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("still asks")
	}
	if got.code != 0 || got.stderr != "" {
		t.Errorf("got %+v", got)
	}
	parse := func(text string) (out any) {
		t.Helper()
		numbers := json.NewDecoder(strings.NewReader(text))
		numbers.UseNumber()
		if err := numbers.Decode(&out); err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		return out
	}
	updated := parse(askPayload).(object)["tool_input"].(object)
	updated["answers"] = object{"Which <fruit>?": "Apple, Plum", "When?": "later"}
	want := object{"hookSpecificOutput": object{
		"hookEventName": "PermissionRequest",
		"decision":      object{"behavior": "allow", "updatedInput": updated},
	}}
	if out := parse(got.stdout); !reflect.DeepEqual(out, any(want)) {
		t.Errorf("got %s", got.stdout)
	}
}

func TestQuestionAnswered(t *testing.T) {
	socket := questionSocket(t)
	d := startQuestionDaemon(t, socket, answers)
	expectAnswer(t, asking(t, socket, nil))
	questions, done := d.got()
	if len(questions) != 1 || len(questions[0].ID) < 20 || !slices.Equal(done, []string{questions[0].ID}) {
		t.Fatalf("questions %+v, done %q", questions, done)
	}
	if q := questions[0]; q.Agent != "claude" || q.PID == 0 || q.Started != started || q.Event != "question" {
		t.Errorf("the call: %+v", q.HookCall)
	}
	if want := []wire.Question{
		{Header: "Fruit", Text: "Which <fruit>?", MultiSelect: true, Options: []wire.QuestionOption{
			{Label: "Apple", Description: "red"}, {Label: "Plum", Description: "blue"},
		}},
		{Header: "Time", Text: "When?", Options: []wire.QuestionOption{{Label: "Now"}}},
	}; !reflect.DeepEqual(questions[0].Questions, want) {
		t.Errorf("got %+v", questions[0].Questions)
	}
}

func TestQuestionAcrossARestart(t *testing.T) {
	socket := questionSocket(t)
	d := startQuestionDaemon(t, socket)
	ended := asking(t, socket, func(h *Hook) { h.limit = 300 * time.Millisecond })
	eventually(t, "the question", func() bool { questions, _ := d.got(); return len(questions) == 1 })
	before, _ := d.got()
	d.stop()
	time.Sleep(600 * time.Millisecond)
	d = startQuestionDaemon(t, socket, &wire.Error{Code: "stopping"}, answers)
	expectAnswer(t, ended)
	after, done := d.got()
	if len(after) != 2 || !reflect.DeepEqual(after[0], before[0]) || !reflect.DeepEqual(after[1], before[0]) ||
		!slices.Equal(done, []string{before[0].ID}) {
		t.Errorf("before %+v, after %+v, done %q", before, after, done)
	}
}

func TestQuestionEndsSilently(t *testing.T) {
	socket := questionSocket(t)
	short := func(h *Hook) { h.limit = 20 * time.Millisecond }
	expectEnd(t, "no daemon", asking(t, socket, short), result{})

	d := startQuestionDaemon(t, socket, wire.HookAnswers{Over: true}, &wire.Error{Code: wire.CodeBadParams}, answers)
	expectEnd(t, "over", asking(t, socket, nil), result{})
	expectEnd(t, "a call the daemon doesn't take", asking(t, socket, nil), result{})
	_, closed := io.Pipe()
	_ = closed.Close()
	expectEnd(t, "a closed output", asking(t, socket, func(h *Hook) { h.stdout = closed }), result{})
	expectEnd(t, "its time is up", asking(t, socket, func(h *Hook) { h.waitLimit = time.Second }), result{})
	if questions, done := d.got(); len(questions) != 4 || len(done) != 0 {
		t.Errorf("%d questions, done %q", len(questions), done)
	}
}

func TestQuestionIgnored(t *testing.T) {
	socket := questionSocket(t)
	d := startQuestionDaemon(t, socket, answers)
	for name, c := range map[string]struct{ stdin, process string }{
		"claude -p":         {askPayload, "claude -p hi"},
		"a subagent":        {strings.Replace(askPayload, `{`, `{"agent_id":"a",`, 1), "claude"},
		"Grok":              {askPayload, "grok"},
		"another tool":      {strings.Replace(askPayload, "AskUserQuestion", "Bash", 1), "claude"},
		"a plan":            {strings.Replace(askPayload, "AskUserQuestion", "ExitPlanMode", 1), "claude"},
		"broken input":      {askPayload[:200], "claude"},
		"no tool input":     {`{"tool_name":"AskUserQuestion"}`, "claude"},
		"no questions":      {`{"tool_name":"AskUserQuestion","tool_input":{"questions":[]}}`, "claude"},
		"other questions":   {`{"tool_name":"AskUserQuestion","tool_input":{"questions":"why?"}}`, "claude"},
		"an empty question": {`{"tool_name":"AskUserQuestion","tool_input":{"questions":[{"header":"a"}]}}`, "claude"},
	} {
		if got := run(t, socket, c.stdin, c.process, "claude", "question"); got != (result{}) {
			t.Errorf("%s: got %+v", name, got)
		}
	}
	if questions, _ := d.got(); len(questions) != 0 {
		t.Errorf("asked %+v", questions)
	}
}

func TestPostToolTellsItsTool(t *testing.T) {
	d := newFakeDaemon(t)
	if got := run(t, d.socket, `{"tool_name":"AskUserQuestion"}`, "claude", "claude", "post-tool"); got != (result{}) {
		t.Errorf("got %+v", got)
	}
	want := strings.TrimSuffix(callLine("hook_claim", "claude", "post-tool"), "}") + `,"tool":"AskUserQuestion"}`
	if called := d.called(); !slices.Equal(called, []string{want}) {
		t.Errorf("calls: %q", called)
	}
}
