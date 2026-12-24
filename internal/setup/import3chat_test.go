package setup

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The chat files of RaptorPack 3: the last line of a key or number wins, and an
// empty list may be {}.
const (
	v3Tabs = `{"key":"i1/w1","instance":"i1","session_id":"s1","session":"work","window_id":"w1","label":"old","position":1,"members":{}}
{"key":"i2/w2","instance":"i2","session_id":"s1","session":"work","window_id":"w2","label":"docs","position":2.0,"ended":1700000000,"closed":true,"members":{}}
{"key":"i1/w1","instance":"i9","session_id":"s9","session":"work","window_id":"w9","label":"api","position":3,"next":{"claude":1},"members":[` +
		`{"name":"claude-1","kind":"claude","number":1,"role":"plain","state":"here","block":"b1","pid":7,"folder":"/repo"},` +
		`{"name":"codex-1","kind":"codex","number":1,"role":"hub","state":"here","block":"b2","folder":"/repo"},` +
		`{"name":"pi-1","kind":"pi","number":1,"role":"plain","state":"gone","folder":"/repo"}]}
`
	v3Posts = `{"n":1,"thread":1,"tab":"i1/w1","kind":"ask","request":[1],"from":{"author":"agent","tab":"i1/w1","name":"claude-1"},"text":"Which nmae?","at":1734000001}
{"n":2,"thread":2,"tab":"i1/w1","kind":"say","from":{"author":"unknown","tab":"i1/w1"},"text":"Release is out","at":1734000002}
{"n":3,"thread":1,"tab":"i1/w1","kind":"note","request":1,"from":{"author":"raptorpack"},"text":"codex-1 isn't running.","at":1734000003}
{"n":4,"thread":1,"tab":"i1/w1","kind":"answer","request":1,"from":{"author":"agent","tab":"i1/w1","name":"codex-1"},"text":"parse","at":1734000004.0}
{"n":5,"thread":1,"tab":"i1/w1","kind":"say","from":{"author":"agent","tab":"i2/w2","name":"claude-1"},"text":"agreed","at":1734000005}
{"n":6,"thread":3,"tab":"i1/w1","kind":"note","from":{"author":"raptorpack"},"text":"only a note","at":1734000006}
{"n":7,"thread":2,"tab":"i1/w1","kind":"say","from":{"author":"user"},"text":"thanks","at":1734000007}
{"n":8,"thread":2,"tab":"i1/w1","kind":"say","from":{"author":"agent","tab":"i1/w1","name":"reviewer"},"text":"done","at":1734000008}
{"n":1,"thread":1,"tab":"i1/w1","kind":"ask","request":[1],"from":{"author":"agent","tab":"i1/w1","name":"claude-1"},"text":"Which name?","at":1734000001}
`
	v3Requests = `{"n":1,"thread":1,"tab":"i1/w1","post":1,"to":{"tab":"i1/w1","name":"codex-1"},"from":{"author":"agent","tab":"i1/w1","name":"claude-1"},"hop":1,"state":"pending","at":1734000001,"state_at":1734000001}
`
	threadKeys = "SELECT imported FROM threads ORDER BY id"
)

func (h v1Home) putV3Chat(tabs, posts string) {
	h.put(v3Chat(h.Home, "tabs.jsonl"), tabs)
	h.put(v3Chat(h.Home, "posts.jsonl"), posts)
	h.put(v3Chat(h.Home, "requests.jsonl"), v3Requests)
}

func (h v1Home) wantThread(key string, parts ...string) string {
	h.t.Helper()
	got := h.thread(key)
	for _, part := range parts {
		if !strings.Contains(got, part) {
			h.t.Errorf("%q is missing in\n%s", part, got)
		}
	}
	return got
}

func TestImportV3Chats(t *testing.T) {
	h := newV1Home(t)
	h.putV3Chat(v3Tabs, v3Posts)
	out, err := h.run("", SetupOptions{DryRun: true}, false)
	runWant(t, out, err, "RaptorPack 3 is here.", "  - 2 chat threads of the tab \"api\", to "+h.Database()+"\n")
	wantNone(t, out, "Left out", `"docs"`)
	if _, err := os.Lstat(h.Database()); err == nil {
		t.Error("a dry run made the database")
	}

	runWant(t, h.importAll(), nil, "\nCopied from RaptorPack 3:\n  - 2 chat threads of the tab \"api\", to ")
	h.wantRows(threadKeys, "v3/1", "v3/2")
	first := h.wantThread("v3/1", "api/claude-1 says\n  Which name?\n", "api/codex-1 says\n  parse\n",
		"an unknown agent says\n  claude-1 of another tab: agreed\n")
	wantNone(t, first, "nmae", "isn't running")
	h.wantThread("v3/2", "an unknown agent says\n  Release is out\n",
		"an unknown agent says\n  user: thanks\n", "an unknown agent says\n  reviewer: done\n")
	h.wantRows("SELECT concat_ws(' ', instance_id, session_id, window_id, label, position, closed) FROM tabs", "i9 s9 w9 api 3 0")
	h.wantRows("SELECT concat_ws(' ', name, role, state, block_id, folder) FROM members ORDER BY id",
		"claude-1 plain away b1 /repo", "codex-1 hub gone b2 /repo", "pi-1 plain gone  /repo")

	// Nobody is asked anything, although the request was open in RaptorPack 3.
	h.wantRows("SELECT kind || ' ' || created_at FROM posts WHERE thread_id = 1 ORDER BY id",
		"say 1734000001", "say 1734000004", "say 1734000005")
	h.wantRows("SELECT count(*) FROM requests", "0")
	h.wantRows("SELECT count(*) FROM wakeups", "0")

	imported := h.snapshot()
	runWant(t, h.importAll(), nil, nothingLeftV3)
	h.wantSnapshot(imported)
	for file, text := range map[string]string{"tabs.jsonl": v3Tabs, "posts.jsonl": v3Posts, "requests.jsonl": v3Requests} {
		editWant(t, v3Chat(h.Home, file), text, 0o644)
	}
}

func TestImportV3ChatsImportedBefore(t *testing.T) {
	const posts = `{"n":1,"thread":1,"tab":"i1/w1","kind":"say","from":{"author":"agent","tab":"i1/w1","name":"claude-1"},"text":"Review the parser","at":1,"imported":true,"part":"v1/ws-00aa/m1","orig":1}
{"n":3,"thread":1,"tab":"i1/w1","kind":"say","from":{"author":"agent","tab":"i1/w1","name":"claude-2"},"text":"said in RaptorPack 3","at":3}
`
	putV1 := func(h v1Home) {
		h.put(filepath.Join(h.flow, "workspaces.json"), v1Spaces)
		h.put(filepath.Join(h.flow, "chat", "ws-00aa.jsonl"), v1Chat)
	}

	t.Run("after an import of 1.x", func(t *testing.T) {
		h := newV1Home(t)
		putV1(h)
		h.importAll()
		h.putV3Chat("", posts)
		runWant(t, h.importAll(), nil, "\nCopied from 1.x and RaptorPack 3:\n  - 1 chat thread of the tab \"backend\", to "+h.Database()+"\n")
		h.wantRows(threadKeys, "ws-00aa/m1", "ws-00aa/m3", "v3/1")
		h.wantRows("SELECT text FROM posts WHERE thread_id = 3", "said in RaptorPack 3")
		h.wantRows("SELECT label FROM tabs", "backend")
		runWant(t, h.importAll(), nil, "is left to copy.\n")
	})

	// RaptorPack 3 is newer, so its copy of a thread wins, in the tab of 1.x.
	t.Run("together with 1.x", func(t *testing.T) {
		h := newV1Home(t)
		putV1(h)
		h.putV3Chat("", posts)
		runWant(t, h.importAll(), nil, "\nCopied from 1.x and RaptorPack 3:\n"+strings.Repeat("  - 1 chat thread of the tab \"backend\", to "+h.Database()+"\n", 2))
		h.wantRows(threadKeys, "ws-00aa/m1", "ws-00aa/m3")
		h.wantThread("ws-00aa/m1", "backend/claude-1 says\n  Review the parser\n", "backend/claude-2 says\n  said in RaptorPack 3\n")
		h.wantRows("SELECT label FROM tabs", "backend")
		runWant(t, h.importAll(), nil, "is left to copy.\n")
	})

	t.Run("without 1.x", func(t *testing.T) {
		h := newV1Home(t)
		h.putV3Chat("", posts)
		runWant(t, h.importAll(), nil, "Copied from RaptorPack 3:\n  - 1 chat thread of the tab \"w1\", to ")
		h.wantThread("ws-00aa/m1", "w1/claude-2 says\n  said in RaptorPack 3\n")
		h.wantRows(threadKeys, "ws-00aa/m1")
		h.wantRows("SELECT concat_ws(' ', instance_id, window_id, closed) FROM tabs", "i1 w1 1")
		runWant(t, h.importAll(), nil, nothingLeftV3)
	})
}

// RaptorPack 3 names the threads that it imported from 2.0 by their number there.
func TestImportV3ChatsOf20(t *testing.T) {
	const (
		from20 = `{"n":1,"thread":4,"tab":"i1/w1","kind":"ask","request":[1],"from":{"author":"agent","tab":"i1/w1","name":"claude-1"},"text":"from 2.0","at":1700000001,"imported":true,"part":"v2/7","orig":9}
{"n":2,"thread":4,"tab":"i1/w1","kind":"note","request":1,"from":{"author":"raptorpack"},"text":"expired","at":1700000002,"imported":true,"part":"v2/7","orig":"note1"}
`
		since = `{"n":3,"thread":4,"tab":"i1/w1","kind":"say","from":{"author":"agent","tab":"i1/w1","name":"claude-2"},"text":"said in RaptorPack 3","at":1700000003}
`
		tab     = "INSERT INTO tabs (id, instance_id, session_id, session_label, window_id, label, position) VALUES (1, 'i1', 's1', 'work', 'w1', 'mine', 1);"
		thread7 = tab + "INSERT INTO threads (id, tab_id) VALUES (7, 1);"
		post    = "INSERT INTO posts (id, thread_id, author, kind, text, created_at) VALUES (9, 7, 'unknown', 'say', 'from 2.0', 1700000001);"
		another = "INSERT INTO posts (id, thread_id, author, kind, text, created_at) VALUES (9, 7, 'unknown', 'say', 'new', 1800000000);"
		copied  = "Copied from RaptorPack 3:\n  - 1 chat thread of the tab "
	)
	for name, c := range map[string]struct {
		database, posts string
		want            []string // the posts of the new thread, or none
	}{
		"nothing said since":      {thread7 + post, from20, nil},
		"went on":                 {thread7 + post, from20 + since, []string{"say said in RaptorPack 3"}},
		"no database":             {"", from20 + since, []string{"say from 2.0", "say said in RaptorPack 3"}},
		"no such thread":          {tab, from20, []string{"say from 2.0"}},
		"a new database's thread": {thread7 + another, from20 + since, []string{"say from 2.0", "say said in RaptorPack 3"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newV1Home(t)
			if c.database != "" {
				h.putV2(c.database)
			}
			h.putV3Chat("", c.posts)
			if c.want == nil {
				runWant(t, h.importAll(), nil, nothingLeftV3)
				return
			}
			runWant(t, h.importAll(), nil, copied)
			h.wantRows("SELECT kind || ' ' || text FROM posts JOIN threads ON threads.id = thread_id WHERE imported = 'v3/4' ORDER BY posts.id", c.want...)
			h.wantRows("SELECT count(*) FROM threads WHERE imported IS NOT NULL", "1")
			h.wantRows("SELECT count(*) FROM tabs", "1")
			imported := h.snapshot()
			runWant(t, h.importAll(), nil, nothingLeftV3)
			h.wantSnapshot(imported)
		})
	}
}

// A tab that hasn't ended ends when findV1 is told that it is now.
func TestImportV3ChatsNow(t *testing.T) {
	h := newV1Home(t)
	h.putV3Chat(v3Tabs, v3Posts)
	r := &importRun{ctx: context.Background(), p: h.Paths}
	for _, part := range findV1(r.ctx, h.Paths, time.Unix(1750000000, 0)).parts {
		if err := part.copy(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.db.Close(); err != nil {
		t.Fatal(err)
	}
	h.wantRows("SELECT ended_at FROM tabs", "1750000000")
}

func TestImportV3ChatsOnlyTabs(t *testing.T) {
	h := newV1Home(t)
	h.put(v3Chat(h.Home, "tabs.jsonl"), v3Tabs)
	out, err := h.run("", SetupOptions{Yes: true}, false)
	runWant(t, out, err)
	wantNone(t, out, "RaptorPack 3")
	runWant(t, h.importAll(), nil, nothingLeftV3)
	if _, err := os.Lstat(h.Database()); err == nil {
		t.Error("made a database without chats")
	}
}

func TestImportV3ChatsBroken(t *testing.T) {
	h := newV1Home(t)
	posts := v3Chat(h.Home, "posts.jsonl")
	h.putV3Chat("oops\n"+v3Tabs, "not json\n[1]\n{\"n\":8}\n\n"+v3Posts+`{"n":9,"thread":1,"tab":"i1/w1","kind":"say","te`)
	out := h.importAll()
	runWant(t, out, nil, "  - 1 broken line of "+v3Chat(h.Home, "tabs.jsonl")+"\n", "  - 3 broken lines of "+posts+"\n",
		"Copied from RaptorPack 3:\n  - 2 chat threads of the tab \"api\", to ")
	h.wantRows("SELECT count(*) FROM posts", "6")

	h = newV1Home(t)
	h.put(filepath.Join(v3Chat(h.Home, "posts.jsonl"), "file"), "")
	runWant(t, h.importAll(), nil, nothingLeftV3, "  - "+v3Chat(h.Home, "posts.jsonl")+", which can't be read: ")

	h = newV1Home(t)
	h.putV3Chat(v3Tabs, v3Posts)
	h.put(h.Database(), "not a database")
	runWant(t, h.importAll(), nil, nothingLeftV3, "  - the chats of RaptorPack 3, since ")
}

// putV2 makes the database of a 2.0 from before the import.
func (h v1Home) putV2(rows string) {
	h.t.Helper()
	schema, err := os.ReadFile("../store/schema.sql")
	if err != nil {
		h.t.Fatal(err)
	}
	h.put(h.Database(), "")
	db, err := sql.Open("sqlite", h.Database())
	if err != nil {
		h.t.Fatal(err)
	}
	_, err = db.Exec(string(schema) + rows + "PRAGMA user_version = 1;")
	if err := errors.Join(err, db.Close()); err != nil {
		h.t.Fatal(err)
	}
}

// The database of a 2.0 from before the import has the first step of the schema.
func TestImportIntoAnOlderDatabase(t *testing.T) {
	h := newV1Home(t)
	h.putV2(`
		INSERT INTO tabs (id, instance_id, session_id, session_label, window_id, label, position) VALUES (1, 'i0', 's0', 'work', 'w0', 'mine', 1);
		INSERT INTO threads (id, tab_id) VALUES (1, 1);`)
	h.putV3Chat(v3Tabs, v3Posts)
	runWant(t, h.importAll(), nil, "Copied from RaptorPack 3:\n  - 2 chat threads of the tab \"api\", to ")
	h.wantRows("SELECT label || ' ' || coalesce(imported, 'none') FROM threads JOIN tabs ON tabs.id = tab_id ORDER BY threads.id",
		"mine none", "api v3/1", "api v3/2")
	h.wantRows("PRAGMA user_version", "2")
}
