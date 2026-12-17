package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

type cursorTestEnv struct {
	*testing.T
	*cursorAdapter
	running map[int]testProcess
	now     int64
	blobs   int
}

// cursorTest is an adapter that looks again at every call.
func cursorTest(t *testing.T) *cursorTestEnv {
	t.Helper()
	running := map[int]testProcess{}
	c := adapters[Cursor](testHost(t, running)).(*cursorAdapter)
	c.sessions.ttl, c.subagents.ttl = 0, 0
	return &cursorTestEnv{T: t, cursorAdapter: c, running: running, now: time.Now().Unix()}
}

// pane starts a process this many seconds ago.
func (e *cursorTestEnv) pane(pid int, folder string, age int64, args string) Pane {
	e.running[pid] = testProcess{e.now - age, "cursor-agent" + args}
	return Pane{Identity: Identity{Cursor, pid, e.now - age}, Folder: folder}
}

func (e *cursorTestEnv) blobID() string {
	e.blobs++
	return fmt.Sprintf("%064x", e.blobs)
}

func (e *cursorTestEnv) get(p Pane) *Session {
	e.Helper()
	s, err := e.Session(e.Context(), p)
	if err != nil {
		e.Fatalf("process %d: %v", p.PID, err)
	}
	return s
}

func (e *cursorTestEnv) wantChat(what string, p Pane, want string) {
	e.Helper()
	got := ""
	if s := e.get(p); s != nil {
		got = s.ID
	}
	if got != want {
		e.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func (e *cursorTestEnv) children(s *Session, done ...string) []Subagent {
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

type cursorTestChat struct {
	env  *cursorTestEnv
	db   string
	ids  []string
	meta map[string]any
}

func (e *cursorTestEnv) chat(folder, id string, age int64, extra map[string]any, messages ...string) *cursorTestChat {
	e.Helper()
	c := &cursorTestChat{env: e, db: filepath.Join(e.folder(folder), id, "store.db"), meta: map[string]any{
		"agentId": id, "name": "Chat " + id, "createdAt": (e.now - age) * 1000, "lastUsedModel": "gpt-test",
	}}
	maps.Copy(c.meta, extra)
	testDB(e.T, c.db, "CREATE TABLE blobs (id TEXT PRIMARY KEY, data BLOB)", "CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT)")
	c.add(messages...)
	return c
}

func (c *cursorTestChat) blob(id, data string) {
	testDB(c.env.T, c.db, fmt.Sprintf("INSERT INTO blobs VALUES ('%s', X'%x')", id, data))
}

func (c *cursorTestChat) add(messages ...string) {
	for _, m := range messages {
		id := c.env.blobID()
		c.ids = append(c.ids, id)
		c.blob(id, m)
	}
	c.setRoot("")
}

// setRoot lists the chat's messages in a new root blob, unless data is given.
func (c *cursorTestChat) setRoot(data string) {
	c.env.Helper()
	if data == "" {
		for _, id := range c.ids {
			raw, err := hex.DecodeString(id)
			if err != nil {
				c.env.Fatal(err)
			}
			data += "\x0a\x20" + string(raw)
		}
		data += "\x4a\x03abP\x01"
	}
	root := c.env.blobID()
	c.blob(root, data)
	c.meta["latestRootBlobId"] = root
	c.setMeta()
}

func (c *cursorTestChat) setMeta() {
	c.env.Helper()
	meta, err := json.Marshal(c.meta)
	if err != nil {
		c.env.Fatal(err)
	}
	testDB(c.env.T, c.db, fmt.Sprintf("INSERT OR REPLACE INTO meta VALUES ('0', '%x')", meta))
}

const (
	cursorTestUser   = `{"role":"user","content":"<user_query>go</user_query>"}`
	cursorTestAnswer = `{"role":"assistant","content":[{"type":"text","text":"All good."}]}`
)

func TestCursorResumeID(t *testing.T) {
	for args, want := range map[string]string{
		"cursor-agent --resume=ab-12":                "ab-12",
		"agent --resume ab-12 fix it\n":              "ab-12",
		"agent --resume --model x":                   "",
		"agent --resume":                             "",
		"agent --resume ../x":                        "",
		"agent --no--resume ab":                      "",
		"agent --resume " + strings.Repeat("a", 200): "",
	} {
		if got := cursorResumeID(args); got != want {
			t.Errorf("%q: got %q", args, got)
		}
	}
}

func TestCursorSession(t *testing.T) {
	e := cursorTest(t)
	if got := filepath.Base(e.folder("/src/cu")); got != "b7c4d23c7af1b98582837facf2acf2db" { // from /sbin/md5
		t.Errorf("folder %s", got)
	}
	e.chat("/src/cu", "old-chat", 3600, nil, `{"role":"user","content":"old"}`)
	chat := e.chat("/src/cu", "new-chat", 30, nil,
		`{"role":"system","content":"You are\nhelpful"}`,
		`{"role":"user","content":"<user_info>\nOS</user_info>"}`,
		`{"role":"user","content":[{"type":"text","text":"<user_query>\nCafé ─ fix</user_query>"}]}`,
		"\x08\x01 no message",
		"{}",
		"{\n\"role\":\"assistant\",\r\n\"content\":[{\"type\":\"text\",\"text\":\"Done\"}]}",
	)
	p := e.pane(81, "/src/cu", 60, "")
	path := filepath.Join(e.host.paths.State, "transcripts", "cursor", "new-chat.jsonl")
	want := &Session{
		ID: "new-chat", Transcript: path, Folder: "/src/cu", Title: "Chat new-chat", Started: p.Started,
		Model: "gpt-test", ModelLabel: "gpt-test", State: Idle,
	}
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

	reader := transcript.NewReader(path, "cursor")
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
	chat.add(cursorTestAnswer)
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

func TestCursorMissingBlob(t *testing.T) {
	e := cursorTest(t)
	chat := e.chat("/src/cu", "chat", 30, nil, cursorTestUser, cursorTestAnswer)
	p := e.pane(81, "/src/cu", 60, "")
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
	chat.meta["latestRootBlobId"] = e.blobID()
	chat.setMeta()
	if s := e.get(p); s == nil || testRead(t, s.Transcript) != before {
		t.Errorf("without the root: %+v", s)
	}

	e = cursorTest(t)
	chat = e.chat("/src/cu", "chat", 30, nil)
	chat.ids = []string{e.blobID()}
	chat.setRoot("")
	if s := e.get(e.pane(81, "/src/cu", 60, "")); s == nil || s.ID != "chat" || s.Transcript != "" || s.State != Unknown {
		t.Errorf("never complete: %+v", s)
	}
	testDB(t, chat.db, "UPDATE blobs SET data = x''")
	if s := e.get(e.pane(81, "/src/cu", 60, "")); s == nil || s.ID != "chat" || s.Transcript != "" {
		t.Errorf("no message yet: %+v", s)
	}
}

func TestCursorFind(t *testing.T) {
	e := cursorTest(t)
	e.chat("/src/cu", "old-chat", 3600, nil, cursorTestUser)
	e.chat("/src/cu", "new-chat", 3, nil, cursorTestUser)
	e.wantChat("a resumed older chat", e.pane(82, "/src/cu", 5, " --resume old-chat"), "old-chat")
	e.wantChat("a resumed chat that isn't there", e.pane(83, "/src/cu", 5, " --resume=gone"), "")
	e.wantChat("no chat folder", e.pane(84, "/nowhere", 5, ""), "")
	e.wantChat("no workspace", e.pane(84, "", 5, ""), "")
	unknown := e.pane(85, "/src/cu", 5, "")
	unknown.Started = 0
	e.wantChat("an unknown start", unknown, "")

	e.chat("/src/cu-old", "stale", 3600, nil, cursorTestUser)
	e.wantChat("an older chat", e.pane(86, "/src/cu-old", 5, ""), "")
	e.chat("/src/odd", "x;touch y", 3, nil, cursorTestUser)
	e.wantChat("an odd folder name", e.pane(87, "/src/odd", 20, ""), "")
	e.chat("/src/types", "types", 3, map[string]any{"name": 7, "lastUsedModel": []int{1}}, cursorTestUser)
	if s := e.get(e.pane(88, "/src/types", 20, "")); s == nil || s.Title != "" || s.Model != "" {
		t.Errorf("odd values: %+v", s)
	}
	e.chat("/src/auto", "auto", 3, map[string]any{"lastUsedModel": "auto-smart"}, cursorTestUser)
	if s := e.get(e.pane(89, "/src/auto", 20, "")); s == nil || s.Model != "auto-smart" || s.ModelLabel != "Auto" {
		t.Errorf("an automatic model: %+v", s)
	}
}

func TestCursorUnknownFormat(t *testing.T) {
	e := cursorTest(t)
	e.chat("/src/cu", "root", 3, nil).setRoot("\xff\x00")
	e.chat("/src/cu", "cut", 3, nil).setRoot("\x0a\x20" + strings.Repeat("\xab", 31))
	testDB(t, e.chat("/src/cu", "hex", 3, nil).db, "UPDATE meta SET value = 'xyz'")
	testDB(t, e.chat("/src/cu", "json", 3, nil).db, "UPDATE meta SET value = '7b7b'")
	testWrite(t, filepath.Join(e.folder("/src/cu"), "junk", "store.db"), "not sqlite")
	testDB(t, filepath.Join(e.folder("/src/cu"), "tables", "store.db"), "CREATE TABLE other (n)")
	for _, id := range []string{"root", "cut", "hex", "json", "junk", "tables"} {
		s, err := e.Session(t.Context(), e.pane(84, "/src/cu", 5, " --resume "+id))
		if s != nil || err == nil || !strings.HasPrefix(err.Error(), "store.db: ") {
			t.Errorf("%s: got %+v, %v", id, s, err)
		}
	}

	testWrite(t, filepath.Join(e.folder("/src/two"), "junk", "store.db"), "not sqlite")
	p := e.pane(85, "/src/two", 20, "")
	if s, err := e.Session(t.Context(), p); s != nil || err == nil {
		t.Errorf("only an unreadable chat: got %+v, %v", s, err)
	}
	e.chat("/src/two", "older", 10, nil, cursorTestUser)
	e.wantChat("beside an unreadable chat", p, "older")
	newer := e.chat("/src/two", "newer", 5, nil, cursorTestUser)
	e.wantChat("a newer chat", p, "newer")
	testDB(t, newer.db, "UPDATE meta SET value = 'xyz'")
	if s, err := e.Session(t.Context(), p); s != nil || err == nil {
		t.Errorf("its own chat can't be read: got %+v, %v", s, err)
	}

	e.host.args = func(context.Context, int) (string, error) { return "", errors.New("no ps") }
	if s, err := e.Session(t.Context(), p); s != nil || err == nil {
		t.Errorf("without the command line: got %+v, %v", s, err)
	}
}

func TestCursorTwoPanes(t *testing.T) {
	for name, order := range map[string][]int{"late first": {92, 91}, "early first": {91, 92, 91}} {
		for _, ttl := range []time.Duration{0, time.Hour} {
			e := cursorTest(t)
			e.sessions.ttl = ttl
			e.chat("/src/two", "first", 50, nil, cursorTestUser)
			e.chat("/src/two", "second", 10, nil, cursorTestUser)
			panes := map[int]Pane{91: e.pane(91, "/src/two", 60, ""), 92: e.pane(92, "/src/two", 20, "")}
			for _, pid := range order {
				e.get(panes[pid])
			}
			e.wantChat(name+", the earlier pane", panes[91], "first")
			e.wantChat(name+", the later pane", panes[92], "second")
		}
	}

	e := cursorTest(t)
	e.chat("/src/one", "only", 10, nil, cursorTestUser)
	early, late := e.pane(95, "/src/one", 60, ""), e.pane(96, "/src/one", 20, "")
	e.wantChat("the earlier pane's only chat", early, "only")
	e.wantChat("not taken by the later pane", late, "")
	e.wantChat("still the earlier pane's", early, "only")
	delete(e.running, 95)
	e.wantChat("after the earlier pane's end", late, "only")

	e.wantChat("resumed in a folder without it", e.pane(90, "/elsewhere", 5, " --resume only"), "")
	e.wantChat("still guessed", late, "only")

	// A chat named on a command line isn't a guess.
	e.sessions.ttl = time.Hour
	one, two := e.pane(97, "/src/one", 5, " --resume only"), e.pane(98, "/src/one", 4, " --resume only")
	e.wantChat("resumed", one, "only")
	e.wantChat("no longer guessed", late, "")
	if s := e.get(late); s == nil {
		t.Error("a chat that is another's now counts as not known")
	}
	elsewhere := late
	elsewhere.Folder = "/src/one/sub"
	if s := e.get(elsewhere); s != nil {
		t.Errorf("a folder without chats tells nothing, but got %+v", s)
	}
	e.wantChat("resumed twice", two, "only")
	e.sessions.ttl = 0
	delete(e.running, 98)
	e.wantChat("one that resumed it still runs", late, "")
	delete(e.running, 97)
	e.wantChat("nobody else has it", late, "only")
}

func TestCursorReusedPID(t *testing.T) {
	e := cursorTest(t)
	old := e.chat("/src/re", "old", 20, nil, cursorTestUser)
	e.chat("/src/re", "new", 10, nil, cursorTestUser)
	p := e.pane(93, "/src/re", 60, "")
	e.holds[93] = cursorHold{Identity{Cursor, 93, p.Started - 5000}, "old", 1}
	testDB(t, old.db, "UPDATE meta SET value = 'xyz'")
	e.wantChat("not the dead process's chat", p, "new")
}

func TestCursorSubagents(t *testing.T) {
	e := cursorTest(t)
	child := func(parent, call, kind string) map[string]any {
		return map[string]any{"subagentInfo": map[string]any{"parentAgentId": parent, "toolCallId": call, "typeName": kind}}
	}
	parent := e.chat("/src/sub", "parent", 30, nil, cursorTestUser,
		`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"t1","toolName":"Task","args":{"description":"Check hub","prompt":"p"}}]}`)
	e.chat("/src/sub", "child", 10, child("parent", "t1", "generalPurpose"), cursorTestUser)
	e.chat("/src/sub", "a-later-child", 5, child("parent", "", ""), cursorTestUser)
	e.chat("/src/sub", "other", 10, child("someone", "t1", ""), cursorTestUser)
	p := e.pane(98, "/src/sub", 60, "")
	e.wantChat("a subagent's chat isn't a pane's", p, "parent")
	want := []Subagent{
		{ID: "child", Transcript: e.copies.path("child"), Type: "generalPurpose", Description: "Check hub"},
		{ID: "a-later-child", Transcript: e.copies.path("a-later-child")},
	}
	if got := e.children(e.get(p)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := testRead(t, want[0].Transcript); !strings.Contains(got, "<user_query>go") {
		t.Errorf("a subagent's copy: %s", got)
	}
	parent.add(`{"role":"tool","content":[{"type":"tool-result","toolCallId":"t1","toolName":"Task","result":"ok"}]}`)
	if got := e.children(e.get(p)); !got[0].Finished || got[1].Finished {
		t.Errorf("once the parent has the result: %+v", got)
	}

	e.chat("/src/sub2", "parent2", 3600, nil, cursorTestUser)
	kid := e.chat("/src/sub2", "kid", 10, child("parent2", "t2", ""), cursorTestUser)
	s := e.get(e.pane(99, "/src/sub2", 60, " --resume parent2"))
	kid.add(`{"role":"assistant","content":[{"type":"text","text":"Looking"},{"type":"tool-call","toolCallId":"x","toolName":"Read","args":{}}]}`)
	if got := e.children(s); len(got) != 1 || got[0].Finished {
		t.Errorf("still calling tools: %+v", got)
	}
	before := testRead(t, e.copies.path("kid"))
	kid.add(cursorTestAnswer)
	if got := e.children(s, "kid"); !got[0].Finished || testRead(t, got[0].Transcript) != before {
		t.Errorf("one known to be finished: %+v", got)
	}
	if got := e.children(s); !got[0].Finished || testRead(t, got[0].Transcript) == before {
		t.Errorf("once its own chat ends with an answer: %+v", got)
	}

	if got := e.children(&Session{ID: "parent", Folder: "/nowhere"}); len(got) != 0 {
		t.Errorf("no folder: %+v", got)
	}
}

func TestCursorState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.jsonl")
	if got := cursorState(path); got != Unknown {
		t.Errorf("no copy: %q", got)
	}
	long := strings.Repeat("x", 600<<10)
	for text, want := range map[string]State{
		cursorTestUser + "\n" + cursorTestAnswer + "\n\n":                                  Idle,
		`{"role":"assistant","content":"Done"}`:                                            Idle,
		`{"role":"assistant","content":" "}`:                                               Working,
		`{"role":"assistant","content":[{"type":"reasoning","text":"hm"}]}`:                Working,
		`{"role":"assistant","content":[{"type":"tool-call","toolCallId":"x"}]}`:           Working,
		`{"role":"assistant","content":[{"type":"text","text":"a"},{"type":"tool-call"}]}`: Working,
		`{"role":"assistant","content":[7,{"type":"text","text":"` + long + `"}]}`:         Idle,
		cursorTestUser + "\n" + `{"role":"assistant","content":"` + long + `"}` + "\n":     Idle,
		cursorTestAnswer + "\n" + `{"role":"tool","content":[]}` + "\n":                    Working,
		cursorTestAnswer + "\n" + cursorTestUser:                                           Working,
		"":                                                                                 Unknown, "\n\n": Unknown, "{": Unknown,
	} {
		testWrite(t, path, text)
		if got := cursorState(path); got != want {
			t.Errorf("%.100q: got %q, want %q", text, got, want)
		}
	}
}

func TestCursorResumeArgv(t *testing.T) {
	c := cursorTest(t)
	if got := c.ResumeArgv(&Session{ID: "c1"}); !slices.Equal(got, []string{"cursor-agent", "--resume", "c1"}) {
		t.Errorf("got %q", got)
	}
	for _, id := range []string{"", "-x", "a;b"} {
		if got := c.ResumeArgv(&Session{ID: id}); got != nil {
			t.Errorf("%q: got %q", id, got)
		}
	}
}
