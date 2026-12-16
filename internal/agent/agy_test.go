package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

// agyTest is an adapter, its empty folder and the conversation whose lock each
// process holds. For any other process lsof fails.
func agyTest(t *testing.T) (a *agyAdapter, home string, locks map[int]string) {
	t.Helper()
	h := testHost(t, nil)
	a = adapters[Agy](h).(*agyAdapter)
	home, locks = filepath.Join(h.paths.Home, ".gemini", "antigravity-cli"), map[int]string{}
	a.openFiles = func(_ context.Context, pid int) (string, error) {
		if id, ok := locks[pid]; ok {
			return "p51\nfcwd\nn/src/app\nf9\nn" + home + "/presence/" + id + ".lock\n", nil
		}
		return "", errors.New("lsof: exit status 1")
	}
	return a, home, locks
}

func agyTranscript(home, id string) string {
	return home + "/brain/" + id + "/.system_generated/logs/transcript_full.jsonl"
}

func agyTestPane(pid int, folder string, started int64) Pane {
	return Pane{Identity: Identity{Kind: Agy, PID: pid, Started: started}, Folder: folder}
}

func agyGet(t *testing.T, a Adapter, p Pane) *Session {
	t.Helper()
	s, err := a.Session(t.Context(), p)
	if err != nil || s == nil {
		t.Fatalf("process %d: got %v, %v", p.PID, s, err)
	}
	return s
}

const agyTestSteps = `{"type":"USER_INPUT"}
{"type":"PLANNER_RESPONSE","model":"gemini-a"}
{"type":"PLANNER_RESPONSE","model":"gemini-b-high","tool_calls":[{"name":"x","args":{"model":"other"}}]}
{"type":"GENERIC"}
`

func TestAgyConversation(t *testing.T) {
	a, home, locks := agyTest(t)
	now := time.Now().Unix()
	testWrite(t, agyTranscript(home, "conv-1"), agyTestSteps)
	testWrite(t, agyTranscript(home, "conv-2"), `{"type":"USER_INPUT"}`)
	testWrite(t, home+"/cache/last_conversations.json", `{"/src/app":"conv-2","/bad":"../conv-2","/number":7,"/gone":"conv-3"}`)

	locks[51] = "conv-1"
	want := &Session{
		ID: "conv-1", Transcript: agyTranscript(home, "conv-1"), Folder: "/src/app", Started: 5,
		Model: "gemini-b-high", ModelLabel: "gemini-b-high", Effort: "high", State: Working,
		Status: transcript.Status{Window: 1048576},
	}
	if got := agyGet(t, a, agyTestPane(51, "/src/app", 5)); !reflect.DeepEqual(got, want) {
		t.Errorf("the locked conversation: got %+v, want %+v", got, want)
	}
	if got := agyGet(t, a, agyTestPane(52, "/src/app", now-10)); got.ID != "conv-2" || got.Model != "" || got.Status.Window != 0 {
		t.Errorf("the folder's last conversation: got %+v", got)
	}
	locks[53] = "conv-3"
	want = &Session{ID: "conv-3", Folder: "/src/app", Started: 5}
	if got := agyGet(t, a, agyTestPane(53, "/src/app", 5)); !reflect.DeepEqual(got, want) {
		t.Errorf("a lock before the transcript: got %+v, want %+v", got, want)
	}
	for name, p := range map[string]Pane{
		"another folder":                 agyTestPane(52, "/elsewhere", now-10),
		"a path as ID":                   agyTestPane(52, "/bad", now-10),
		"a number as ID":                 agyTestPane(52, "/number", now-10),
		"no transcript":                  agyTestPane(52, "/gone", now-10),
		"an unknown start":               agyTestPane(52, "/src/app", 0),
		"an older conversation than agy": agyTestPane(52, "/src/app", now+100),
	} {
		if s, err := a.Session(t.Context(), p); s != nil || err != nil {
			t.Errorf("%s: got %+v, %v", name, s, err)
		}
	}
}

func TestAgyStatusline(t *testing.T) {
	a, home, locks := agyTest(t)
	a.sessions.ttl = 0
	locks[54] = "conv-1"
	testWrite(t, agyTranscript(home, "conv-1"), agyTestSteps)
	line := home + "/state/statusline/conv-1.json"
	get := func(text string) *Session {
		t.Helper()
		testWrite(t, line, text)
		return agyGet(t, a, agyTestPane(54, "/src/app", 5))
	}
	const quota = `"quota":{"gemini-5h":{"remaining_fraction":0.75,"reset_time":"2026-07-06T12:00:00Z"},
		"gemini-weekly":{"remaining_fraction":0.5,"reset_time":"2026-07-13T13:00:00.5+01:00"},
		"3p-5h":{"remaining_fraction":0,"reset_time":"soon"},"3p-weekly":{"remaining_fraction":"x"}}`

	got := get(`{"conversation_title":"Fix it","cycle_mode":"plan","model":{"id":"gemini-4-neon","display_name":"Gemini 4 Neon (High)","effort":"high"},
		"context_window":{"context_window_size":2000000,"used_percentage":12.5},` + quota + `}`)
	used := 12.5
	want := &Session{
		ID: "conv-1", Transcript: agyTranscript(home, "conv-1"), Folder: "/src/app", Title: "Fix it", Started: 5,
		Model: "gemini-4-neon", ModelLabel: "Gemini 4 Neon (High)", Effort: "high", Mode: "plan", State: Working, Used: &used,
		Status: transcript.Status{Window: 2000000, Limits: []transcript.Limit{
			{Label: "5h", Used: 25, ResetsAt: 1783339200}, {Label: "7d", Used: 50, ResetsAt: 1783339200 + 7*86400},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	got = get(`{"model":{"id":"claude-x"},` + quota + `}`)
	if want := (transcript.Status{Limits: []transcript.Limit{{Label: "5h", Used: 100}}}); !reflect.DeepEqual(got.Status, want) || got.Effort != "" {
		t.Errorf("another model: got %+v", got)
	}

	// An infinite percentage isn't JSON, and no pane would get its picture.
	got = get(`{"model":{"id":"claude-x"},"quota":{"3p-5h":{"remaining_fraction":-1e308},"3p-weekly":{"remaining_fraction":1e308}}}`)
	if want := []transcript.Limit{{Label: "5h", Used: 100}, {Label: "7d", Used: 0}}; !reflect.DeepEqual(got.Status.Limits, want) {
		t.Errorf("impossible quotas: got %+v", got.Status)
	}

	for _, text := range []string{``, `{"model":`, `[]`, `{}`,
		`{"conversation_title":7,"cycle_mode":{},"model":"x","context_window":{"context_window_size":"x","used_percentage":"x"},"quota":[1]}`,
		`{"conversation_title":" ","quota":{"gemini-5h":7,"gemini-weekly":{"remaining_fraction":null}}}`,
	} {
		got := get(text)
		if got.Model != "gemini-b-high" || got.Effort != "high" || got.Title != "" || got.Mode != "" || got.Used != nil ||
			!reflect.DeepEqual(got.Status, transcript.Status{Window: 1048576}) {
			t.Errorf("status line %s: got %+v", text, got)
		}
	}
}

func TestAgyState(t *testing.T) {
	a, home, locks := agyTest(t)
	locks[51] = "conv-1"
	// All within the time the session is kept: the state is always read again.
	for _, c := range []struct {
		name, text string
		want       State
	}{
		{"after a reply without tools", `{"type":"USER_INPUT"}` + "\n" + `{"type":"PLANNER_RESPONSE","content":"Done"}` + "\n" + `{"type":"CHECKPOINT"}` + "\n", Idle},
		{"with an empty list of calls", `{"type":"PLANNER_RESPONSE","tool_calls":[]}`, Idle},
		{"calling a tool", `{"type":"USER_INPUT"}` + "\n" + `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"view_file"}]}` + "\n", Working},
		{"after a tool result", `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"x"}]}` + "\n" + `{"type":"GENERIC"}` + "\n", Working},
		{"asking the user", `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"ask_question"}]}` + "\n", Blocked},
		{"asking the user beside a tool", `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"ask_question"},{"name":"x"}]}` + "\n", Working},
		{"after the user's answer", `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"ask_question"}]}` + "\n" + `{"type":"USER_INPUT"}` + "\n", Working},
		{"after a prompt", `{"type":"USER_INPUT"}` + "\n", Working},
		{"after a long step", `{"type":"USER_INPUT","content":"` + strings.Repeat("x", 70<<10) + `"}` + "\n" + `{"type":"PLANNER_RESPONSE"}` + "\n", Idle},
		{"with no step", "", Unknown},
		{"in an unknown format", "[1]\n7\n{\"type\":7}\nnot JSON\n", Unknown},
	} {
		testWrite(t, agyTranscript(home, "conv-1"), c.text)
		if got := agyGet(t, a, agyTestPane(51, "/src/app", 5)).State; got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAgyDatabase(t *testing.T) {
	a, home, locks := agyTest(t)
	a.sessions.ttl = 0
	locks[51] = "conv-1"
	testWrite(t, agyTranscript(home, "conv-1"), agyTestSteps)
	for _, id := range []string{"sub-1", "sub-2", "sub-3", "other"} {
		testWrite(t, agyTranscript(home, id), "")
	}
	get := func() *Session { return agyGet(t, a, agyTestPane(51, "/src/app", 5)) }
	if subs, err := a.Subagents(t.Context(), get(), nil); len(subs) != 0 || err != nil {
		t.Errorf("no database: got %v, %v", subs, err)
	}

	path := home + "/conversation_summaries.db"
	testDB(t, path,
		`create table conversation_summaries (conversation_id text, parent_conversation_id text, agent_name text, status text, title text, last_modified_time)`,
		`insert into conversation_summaries values
			('conv-1', null, null, 'CASCADE_RUN_STATUS_RUNNING', 'From the database', 9),
			('sub-2', 'conv-1', 'reviewer', 'CASCADE_RUN_STATUS_RUNNING', 'Review it', 3),
			('sub-1', 'conv-1', '', 'CASCADE_RUN_STATUS_IDLE', null, 2),
			('sub-3', 'conv-1', 7, null, x'6869', 4),
			('no-file', 'conv-1', 'x', 'CASCADE_RUN_STATUS_IDLE', 'x', 1),
			('../other', 'conv-1', 'x', 'CASCADE_RUN_STATUS_IDLE', 'x', 1),
			('other', 'conv-2', 'x', 'CASCADE_RUN_STATUS_IDLE', 'x', 1)`)
	s := get()
	if s.Title != "From the database" {
		t.Errorf("title %q", s.Title)
	}
	want := []Subagent{
		{ID: "sub-1", Transcript: agyTranscript(home, "sub-1"), Type: "subagent", Finished: true},
		{ID: "sub-2", Transcript: agyTranscript(home, "sub-2"), Type: "reviewer", Description: "Review it", Running: true},
		// SQLite turns the 7 into text, as the column is.
		{ID: "sub-3", Transcript: agyTranscript(home, "sub-3"), Type: "7", Description: "hi", Finished: true},
	}
	if subs, err := a.Subagents(t.Context(), s, nil); err != nil || !reflect.DeepEqual(subs, want) {
		t.Errorf("got %+v, %v, want %+v", subs, err, want)
	}

	testWrite(t, path, strings.Repeat("not a database\n", 100))
	if got := get(); got.Title != "" {
		t.Errorf("another format: title %q", got.Title)
	}
	if subs, err := a.Subagents(t.Context(), s, nil); subs != nil || err == nil || err.Error() != "conversation_summaries.db: file is not a database" {
		t.Errorf("another format: got %v, %v", subs, err)
	}
}

func TestAgyUnreadable(t *testing.T) {
	a, home, locks := agyTest(t)
	p := agyTestPane(52, "/src/app", 5)
	if s, err := a.Session(t.Context(), p); s != nil || err != nil {
		t.Errorf("no folder: got %v, %v", s, err)
	}
	a.sessions.ttl = 0
	for text, want := range map[string]string{
		``:             "last_conversations.json: unexpected end of JSON input",
		`{"/src/app":`: "last_conversations.json: unexpected end of JSON input",
		`["/src/app"]`: "last_conversations.json: unknown format",
		`"/src/app"`:   "last_conversations.json: unknown format",
	} {
		testWrite(t, home+"/cache/last_conversations.json", text)
		if s, err := a.Session(t.Context(), p); s != nil || err == nil || err.Error() != want {
			t.Errorf("%s: got %v, %v", text, s, err)
		}
	}

	locks[51] = "conv-1"
	if err := os.MkdirAll(agyTranscript(home, "conv-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if s, err := a.Session(t.Context(), agyTestPane(51, "/src/app", 5)); s != nil || err == nil || err.Error() != "transcript_full.jsonl isn't a file" {
		t.Errorf("a folder as transcript: got %v, %v", s, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if s, err := a.Session(ctx, p); s != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: got %v, %v", s, err)
	}
}

// Asking every 2 s doesn't run lsof every time, and a result stays as it was.
func TestAgyCache(t *testing.T) {
	a, home, locks := agyTest(t)
	locks[51] = "conv-1"
	runs, openFiles := 0, a.openFiles
	a.openFiles = func(ctx context.Context, pid int) (string, error) { runs++; return openFiles(ctx, pid) }
	path := agyTranscript(home, "conv-1")
	testWrite(t, path, `{"type":"PLANNER_RESPONSE"}`)
	first := agyGet(t, a, agyTestPane(51, "/src/app", 5))
	testWrite(t, path, `{"type":"USER_INPUT"}`)
	second := agyGet(t, a, agyTestPane(51, "/src/app", 5))
	if runs != 1 || first.State != Idle || second.State != Working {
		t.Errorf("%d runs of lsof, %q then %q", runs, first.State, second.State)
	}
	agyGet(t, a, agyTestPane(51, "/src/app", 6))
	if runs != 2 {
		t.Errorf("%d runs of lsof after another process got the PID", runs)
	}
}

func TestAgyResumeArgv(t *testing.T) {
	a, _, _ := agyTest(t)
	if got := a.ResumeArgv(&Session{ID: "conv-1"}); !slices.Equal(got, []string{"agy", "--conversation", "conv-1"}) {
		t.Errorf("got %q", got)
	}
	for _, id := range []string{"", "--help", "a b"} {
		if got := a.ResumeArgv(&Session{ID: id}); got != nil {
			t.Errorf("%q: got %q", id, got)
		}
	}
}
