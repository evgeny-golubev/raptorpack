package agent

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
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

type grokTestEnv struct {
	*testing.T
	*grokAdapter
	now    int64
	blobs  int
	active []map[string]any
	files  map[int]string // as lsof prints them
}

// grokTest is an adapter that looks again at every call.
func grokTest(t *testing.T) *grokTestEnv {
	t.Helper()
	g := adapters[Grok](testHost(t, map[int]testProcess{})).(*grokAdapter)
	g.sessions.ttl, g.subagents.ttl = 0, 0
	e := &grokTestEnv{T: t, grokAdapter: g, now: time.Now().Unix(), files: map[int]string{}}
	g.openFiles = func(_ context.Context, pid int) (string, error) {
		if e.files[pid] == "" {
			return "", errors.New("lsof found nothing")
		}
		return e.files[pid], nil
	}
	return e
}

func (e *grokTestEnv) pane(pid int, folder string) Pane {
	return Pane{Identity: Identity{Grok, pid, e.now - 60}, Folder: folder}
}

// lists adds a session to those that Grok lists as open.
func (e *grokTestEnv) lists(p Pane, id, opened string) {
	e.Helper()
	e.active = append(e.active, map[string]any{
		"session_id": id, "pid": p.PID, "pid_start": p.Started*1e6 + 5, "cwd": p.Folder, "opened_at": opened,
	})
	data, err := json.Marshal(e.active)
	if err != nil {
		e.Fatal(err)
	}
	testWrite(e.T, filepath.Join(e.home(), "active_sessions.json"), string(data))
}

// open is a pane with this session.
func (e *grokTestEnv) open(pid int, id string) Pane {
	e.Helper()
	p := e.pane(pid, "/src/g")
	e.lists(p, id, "2026-12-27T10:00:00Z")
	return p
}

func (e *grokTestEnv) blobID() string {
	e.blobs++
	return fmt.Sprintf("%064x", e.blobs)
}

func (e *grokTestEnv) get(p Pane) *Session {
	e.Helper()
	s, err := e.Session(e.Context(), p)
	if err != nil {
		e.Fatalf("process %d: %v", p.PID, err)
	}
	return s
}

func (e *grokTestEnv) wantSession(what string, p Pane, want string) {
	e.Helper()
	got := ""
	if s := e.get(p); s != nil {
		got = s.ID
	}
	if got != want {
		e.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func (e *grokTestEnv) children(s *Session, done ...string) []Subagent {
	e.Helper()
	finished := map[string]bool{}
	for _, id := range done {
		finished[id] = true
	}
	all, err := e.Subagents(e.Context(), s, finished)
	if err != nil {
		e.Fatal(err)
	}
	return all
}

type grokTestSession struct {
	env  *grokTestEnv
	path string
	ids  []string
	call string // that started it, for a subagent
}

func (e *grokTestEnv) session(id, call string, messages ...string) *grokTestSession {
	e.Helper()
	s := &grokTestSession{env: e, path: e.db(id), call: call}
	testDB(e.T, s.path, "CREATE TABLE ItemTable (key TEXT PRIMARY KEY, value BLOB)", "CREATE TABLE cursorDiskKV (key TEXT PRIMARY KEY, value BLOB)")
	s.item("agentHost:listingProjection", `{"title":"Chat `+id+`","updatedAtMs":1}`)
	s.item("agentHost:turnModel", `{"modelId":"grok-test","parameters":[{"id":"context","value":"256k"},{"id":"reasoning_effort","value":"high"}]}`)
	s.item("agentHost:other", "not JSON")
	s.add(messages...)
	return s
}

func (s *grokTestSession) item(key, value string) {
	testDB(s.env.T, s.path, fmt.Sprintf("INSERT OR REPLACE INTO ItemTable VALUES ('%s', X'%x')", key, value))
}

func (s *grokTestSession) blob(id, data string) {
	testDB(s.env.T, s.path, fmt.Sprintf("INSERT INTO cursorDiskKV VALUES ('agentKv:blob:%s', X'%x')", id, data))
}

func (s *grokTestSession) add(messages ...string) {
	for _, m := range messages {
		id := s.env.blobID()
		s.ids = append(s.ids, id)
		s.blob(id, m)
	}
	s.setRoot("")
}

func grokTestField(field uint64, value string) string {
	return string(binary.AppendUvarint(binary.AppendUvarint(nil, field<<3|2), uint64(len(value)))) + value
}

// setRoot lists the messages in a new root blob, unless data is given.
func (s *grokTestSession) setRoot(data string) {
	s.env.Helper()
	if data == "" {
		for _, id := range s.ids {
			raw, err := hex.DecodeString(id)
			if err != nil {
				s.env.Fatal(err)
			}
			data += grokTestField(1, string(raw))
		}
		data += grokTestField(5, "\x08\xc0\x3e\x10\x80\x7d") // 8000 of 16000 tokens
		data += grokTestField(9, "file:///src/g") + "\xd0\x01\x07"
		data += grokTestField(38, grokCallPrefix+s.call)
	}
	root := s.env.blobID()
	s.blob(root, data)
	s.item("agentHost:sessionManifest", `{"latestRootBlobIdHex":"`+root+`"}`)
}

const (
	grokTestUser   = `{"role":"user","content":"<user_query>go</user_query>"}`
	grokTestAnswer = `{"role":"assistant","content":[{"type":"text","text":"All good."}]}`
)

func TestGrokSession(t *testing.T) {
	e := grokTest(t)
	chat := e.session("new-chat", "",
		`{"role":"system","content":"You are\nhelpful"}`,
		`{"role":"user","content":"<user_info>\nOS</user_info>"}`,
		`{"role":"user","content":[{"type":"text","text":"<user_query>\nCafé ─ fix</user_query>"}]}`,
		"\x08\x01 no message",
		"{}",
		"{\n\"role\":\"assistant\",\r\n\"content\":[{\"type\":\"text\",\"text\":\"Done\"}]}",
	)
	p := e.open(81, "new-chat")
	path := filepath.Join(e.host.paths.State, "transcripts", "grok", "new-chat.jsonl")
	used := 50.0
	want := &Session{
		ID: "new-chat", Transcript: path, Folder: "/src/g", Title: "Chat new-chat", Started: p.Started,
		Model: "grok-test", ModelLabel: "grok-test", Effort: "high", State: Idle, Used: &used,
	}
	want.Status.Window = 16000
	if got := e.get(p); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	copied := fmt.Sprintf(`{"rexId":"%s","role":"system","content":"You are\nhelpful"}
{"rexId":"%s","role":"user","content":"<user_info>\nOS</user_info>"}
{"rexId":"%s","role":"user","content":[{"type":"text","text":"<user_query>\nCafé ─ fix</user_query>"}]}
{"rexId":"%s","role":"assistant",  "content":[{"type":"text","text":"Done"}]}
`, chat.ids[0], chat.ids[1], chat.ids[2], chat.ids[5])
	if got := testRead(t, path); got != copied {
		t.Errorf("copy:\n%s\nwant:\n%s", got, copied)
	}

	reader := transcript.NewReader(path, "grok")
	if left, err := reader.Read(); left != 0 || err != nil {
		t.Fatal(left, err)
	}
	state := reader.State
	if state.Broken != 0 || state.Requests != 1 || len(state.Prompts) != 1 || state.Prompts[0].Text != "Café ─ fix" {
		t.Errorf("read: %d broken, %d requests, prompts %+v", state.Broken, state.Requests, state.Prompts)
	}

	// Later messages have the time they were first seen, which stays the same
	// after a restart.
	chat.add(`{"role":"user","content":"more"}`)
	if got := e.get(p); got.State != Working {
		t.Errorf("after a prompt: %q", got.State)
	}
	longer := testRead(t, path)
	var at int64
	added, ok := strings.CutPrefix(longer, copied)
	if _, err := fmt.Sscanf(added, `{"rexId":"`+chat.ids[6]+`","rexAt":%d,"role":"user","content":"more"}`, &at); !ok || err != nil || at < e.now || at > time.Now().Unix() {
		t.Errorf("a later message: %q, %v", added, err)
	}
	early := strings.Replace(longer, fmt.Sprint(at), "1000000000", 1)
	testWrite(t, path, early)
	clear(e.copied)
	chat.add(grokTestAnswer)
	e.get(p)
	if got := testRead(t, path); !strings.HasPrefix(got, early) || strings.Count(got, "rexAt") != 2 {
		t.Errorf("after a restart:\n%s", got)
	}

	testWrite(t, path, longer)
	clear(e.copied)
	e.get(p)
	if left, err := reader.Read(); left != 0 || err != nil || reader.State != state || len(state.Prompts) != 2 || state.Requests != 2 {
		t.Errorf("the reader didn't go on: %d left, %v, %d prompts, %d requests", left, err, len(state.Prompts), state.Requests)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if e.get(p); strings.Count(testRead(t, path), "\n") != 6 {
		t.Error("a deleted copy isn't written again")
	}
	// A copy cut short by a crash is made whole.
	whole := testRead(t, path)
	testWrite(t, path, whole[:len(whole)-9])
	clear(e.copied)
	if e.get(p); !strings.HasSuffix(testRead(t, path), `"All good."}]}`+"\n") {
		t.Errorf("a cut copy stays:\n%s", testRead(t, path))
	}
}

func TestGrokMissingBlob(t *testing.T) {
	e := grokTest(t)
	chat := e.session("chat", "", grokTestUser, grokTestAnswer)
	p := e.open(81, "chat")
	before := testRead(t, e.get(p).Transcript)

	late := e.blobID()
	chat.ids = append([]string{late}, chat.ids...)
	chat.setRoot("")
	if s := e.get(p); s == nil || testRead(t, s.Transcript) != before {
		t.Errorf("without a message: %+v", s)
	}
	chat.blob(late, `{"role":"user","content":"late"}`)
	if got := testRead(t, e.get(p).Transcript); strings.Count(got, "\n") != 3 || !strings.HasPrefix(got, `{"rexId":"`+late) {
		t.Errorf("once the message is there:\n%s", got)
	}

	before = testRead(t, e.copies.path("chat"))
	chat.item("agentHost:sessionManifest", `{"latestRootBlobIdHex":"`+e.blobID()+`"}`)
	if s := e.get(p); s == nil || testRead(t, s.Transcript) != before {
		t.Errorf("without the root: %+v", s)
	}

	empty := e.session("empty", "")
	testDB(t, empty.path, "DELETE FROM ItemTable")
	if s := e.get(e.open(82, "empty")); s == nil || s.ID != "empty" || s.Transcript != "" || s.State != Unknown || s.Used != nil {
		t.Errorf("no message yet: %+v", s)
	}
}

func TestGrokFind(t *testing.T) {
	e := grokTest(t)
	for _, id := range []string{"one", "two", "headless"} {
		e.session(id, "", grokTestUser)
	}
	e.wantSession("without Grok's list", e.pane(80, "/src/g"), "")
	p := e.open(81, "one")
	e.wantSession("listed", p, "one")
	e.wantSession("another process", e.pane(82, "/src/g"), "")
	e.lists(p, "two", "2026-12-27T11:00:00Z")
	e.lists(p, "one", "2026-12-27T09:00:00Z")
	e.wantSession("the one opened last", p, "two")
	e.lists(p, "../x", "2026-12-27T12:00:00Z")
	e.wantSession("an odd ID", p, "two")

	dead := p
	dead.PID, dead.Started = 83, p.Started-5000
	e.lists(dead, "one", "2026-12-27T10:00:00Z")
	e.wantSession("left by a dead process with the same PID", e.pane(83, "/src/g"), "")

	e.files[84] = "p84\nn/dev/null\nn" + e.home() + "/agent-host/session-leases/headless.lock\n"
	e.wantSession("of grok -p", e.pane(84, "/src/g"), "headless")
	e.files[85] = "p85\nn/dev/null\n"
	e.wantSession("no lock", e.pane(85, "/src/g"), "")
	e.wantSession("not on disk yet", e.open(86, "new"), "")

	testWrite(t, filepath.Join(e.home(), "active_sessions.json"), "{")
	if s, err := e.Session(t.Context(), p); s != nil || err == nil {
		t.Errorf("an unreadable list: got %+v, %v", s, err)
	}
}

func TestGrokHome(t *testing.T) {
	e, home := grokTest(t), t.TempDir()
	t.Setenv("GROK_HOME", home)
	if e.db("a") != filepath.Join(home, "agent-host/sessions/a/session.sqlite") {
		t.Errorf("got %s", e.db("a"))
	}
}

func TestGrokUnknownFormat(t *testing.T) {
	e := grokTest(t)
	e.session("root", "").setRoot("\xff\x00")
	e.session("cut", "").setRoot("\x0a\x20" + strings.Repeat("\xab", 31))
	e.session("short", "").setRoot("\x0a\x02ab")
	e.session("json", "").item("agentHost:sessionManifest", "{")
	testWrite(t, e.db("junk"), "not sqlite")
	testDB(t, e.db("tables"), "CREATE TABLE other (n)")
	for i, id := range []string{"root", "cut", "short", "json", "junk", "tables"} {
		s, err := e.Session(t.Context(), e.open(90+i, id))
		if s != nil || err == nil || !strings.HasPrefix(err.Error(), "session.sqlite: ") {
			t.Errorf("%s: got %+v, %v", id, s, err)
		}
	}
}

func TestGrokSubagents(t *testing.T) {
	e := grokTest(t)
	logs := filepath.Join(e.home(), "agent-host/projects/src-g/agent-transcripts")
	child := func(id, call string, messages ...string) *grokTestSession {
		s := e.session(id, call, messages...)
		testWrite(t, filepath.Join(logs, "parent/subagents", id, id+".jsonl"), "{}\n")
		at := time.Unix(e.now-100+int64(e.blobs), 0)
		if err := os.Chtimes(filepath.Join(logs, "parent/subagents", id), at, at); err != nil {
			t.Fatal(err)
		}
		return s
	}
	parent := e.session("parent", "", grokTestUser)
	p := e.open(98, "parent")
	p.Started -= 60
	s := e.get(p)
	if got := e.children(s); len(got) != 0 {
		t.Errorf("no subagents: %+v", got)
	}
	testWrite(t, filepath.Join(logs, "parent/parent.jsonl"), `{"role":"user","message":{"content":[{"type":"text","text":"subagent_type"}]}}
{"role":"assistant","message":{"content":[{"type":"tool_use","id":"t1\nfc_1","name":"CallDynamicTool","input":{"namespace":"n","toolName":"Task","arguments":{"description":"Check hub","subagent_type":"generalPurpose"}}},{"type":"tool_use","id":"t2","name":"Task","input":{"description":"Direct","subagent_type":"explore"}}]}}
`)
	kid := child("kid", "t1\nfc_1", grokTestUser)
	child("direct", "t2", grokTestUser)
	child("unnamed", "", grokTestUser)
	testWrite(t, filepath.Join(logs, "parent/subagents/kid.jsonl"), "{}\n")
	if err := os.MkdirAll(filepath.Join(logs, "parent/subagents/starting"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := []Subagent{
		{ID: "kid", Transcript: e.copies.path("kid"), Type: "generalPurpose", Description: "Check hub"},
		{ID: "direct", Transcript: e.copies.path("direct"), Type: "explore", Description: "Direct"},
		{ID: "unnamed", Transcript: e.copies.path("unnamed")},
		{ID: "starting"},
	}
	if got := e.children(s); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	parent.add(`{"role":"tool","content":[{"type":"tool-result","toolCallId":"t2","toolName":"Task","result":"ok"}]}`)
	if got := e.children(e.get(p)); !got[1].Finished || got[0].Finished || got[2].Finished {
		t.Errorf("once the parent has the result: %+v", got)
	}
	kid.add(grokTestAnswer)
	before := testRead(t, e.copies.path("kid"))
	if got := e.children(s, "kid"); !got[0].Finished || testRead(t, got[0].Transcript) != before {
		t.Errorf("one known to be finished: %+v", got)
	}
	if got := e.children(s); !got[0].Finished || testRead(t, got[0].Transcript) == before {
		t.Errorf("once it ends with an answer: %+v", got)
	}
	later := *s
	later.Started = e.now + 3600
	if got := e.children(&later); len(got) != 0 {
		t.Errorf("of an earlier process: %+v", got)
	}
	if got := e.children(&Session{ID: "../parent"}); len(got) != 0 {
		t.Errorf("an odd ID: %+v", got)
	}
}

func TestGrokState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.jsonl")
	if got := grokState(path); got != Unknown {
		t.Errorf("no copy: %q", got)
	}
	long := strings.Repeat("x", 600<<10)
	for text, want := range map[string]State{
		grokTestUser + "\n" + grokTestAnswer + "\n\n":                                      Idle,
		`{"role":"assistant","content":"Done"}`:                                            Idle,
		`{"role":"assistant","content":" "}`:                                               Working,
		`{"role":"assistant","content":[{"type":"reasoning","text":"hm"}]}`:                Working,
		`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"x"}]}`:           Working,
		`{"role":"assistant","content":[{"type":"text","text":"a"},{"type":"tool-call"}]}`: Working,
		`{"role":"assistant","content":[7,{"type":"text","text":"` + long + `"}]}`:         Idle,
		grokTestUser + "\n" + `{"role":"assistant","content":"` + long + `"}` + "\n":       Idle,
		grokTestAnswer + "\n" + `{"role":"tool","content":[]}` + "\n":                      Working,
		grokTestAnswer + "\n" + grokTestUser:                                               Working,
		"":                                                                                 Unknown, "\n\n": Unknown, "{": Unknown,
	} {
		testWrite(t, path, text)
		if got := grokState(path); got != want {
			t.Errorf("%.100q: got %q, want %q", text, got, want)
		}
	}
}

func TestGrokResumeArgv(t *testing.T) {
	g := grokTest(t)
	if got := g.ResumeArgv(&Session{ID: "c1"}); !slices.Equal(got, []string{"grok", "--resume", "c1"}) {
		t.Errorf("got %q", got)
	}
	for _, id := range []string{"", "-x", "a;b"} {
		if got := g.ResumeArgv(&Session{ID: id}); got != nil {
			t.Errorf("%q: got %q", id, got)
		}
	}
}
