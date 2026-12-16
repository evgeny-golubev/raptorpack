package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const codexTestTables = `create table threads (id text primary key, rollout_path text not null, cwd text not null, name text,
		model text, reasoning_effort text, created_at integer not null, updated_at integer not null,
		archived integer not null default 0, source text not null default 'cli', originator text,
		agent_path text, agent_nickname text, agent_role text);
	create table thread_spawn_edges (parent_thread_id text not null, child_thread_id text not null primary key, status text not null)`

// codexTestAdapter has a state database with these rows, each the values of
// id, cwd, name, created_at and updated_at.
func codexTestAdapter(t *testing.T, running map[int]testProcess, threads ...string) (*codexAdapter, string) {
	t.Helper()
	h := testHost(t, running)
	db := filepath.Join(h.paths.Home, ".codex", "state_5.sqlite")
	testDB(t, db, codexTestTables)
	for _, values := range threads {
		testDB(t, db, "insert into threads (rollout_path, id, cwd, name, created_at, updated_at) values ('/none.jsonl', "+values+")")
	}
	return adapters[Codex](h).(*codexAdapter), db
}

func codexTestPane(pid int, started int64, folder, title string) Pane {
	return Pane{Identity: Identity{Codex, pid, started}, Folder: folder, Title: title}
}

// codexTestEvents is a rollout with events of these types.
func codexTestEvents(types ...string) string {
	var text strings.Builder
	for _, name := range types {
		fmt.Fprintf(&text, `{"type":"event_msg","payload":{"type":"%s"}}`+"\n", name)
	}
	return text.String()
}

func TestCodexTitleName(t *testing.T) {
	for title, want := range map[string]struct {
		name string
		cut  bool
	}{
		"Check Hydra domain skill | precog":                         {"Check Hydra domain skill", false},
		"⠴ TAL-185: compare | TAL-185":                              {"TAL-185: compare", false},
		"Name | with | bars | folder":                               {"Name | with | bars", false},
		"⠋⠙ Two frames | x":                                         {"Two frames", false},
		"é first | x":                                               {"é first", false},
		"🚀 Launch | x":                                              {"🚀 Launch", false},
		"I want to do some hill climbing on [Image #1]... | precog": {"I want to do some hill climbing on [Image #1]", true},
		"Cut short… | x":                                            {"Cut short", true},
		"Whole | x":                                                 {"Whole", false},
		"codex | precog":                                            {},
		"⠴ Codex":                                                   {},
		"... | x":                                                   {},
		"":                                                          {},
	} {
		if name, cut := codexTitleName(title); name != want.name || cut != want.cut {
			t.Errorf("%q: got %q, %v", title, name, cut)
		}
	}
}

func TestCodexResumeID(t *testing.T) {
	for args, want := range map[string]string{
		"/x/codex resume 01a1e306-06f5-79d2-8798-94017387b6ca\n": "01a1e306-06f5-79d2-8798-94017387b6ca",
		"/x/codex":               "",
		"/x/codex resume --last": "",
	} {
		if got := codexResumeID(args); got != want {
			t.Errorf("%q: got %q", args, got)
		}
	}
}

func TestCodexDB(t *testing.T) {
	h := testHost(t, nil)
	c := adapters[Codex](h).(*codexAdapter)
	want := func(path string) {
		t.Helper()
		if got, err := c.db(); err != nil || got != path {
			t.Errorf("got %q, %v, want %q", got, err, path)
		}
	}
	want("")
	home := filepath.Join(h.paths.Home, ".codex")
	testWrite(t, filepath.Join(home, "logs_2.sqlite"), "")
	want("")
	for _, name := range []string{"state_4.sqlite", "state_12.sqlite", "state_5.sqlite", "state_13.sqlite-wal", "state_99999999999999999999.sqlite"} {
		testWrite(t, filepath.Join(home, name), "")
	}
	want(filepath.Join(home, "state_12.sqlite"))

	own := t.TempDir()
	testWrite(t, filepath.Join(own, "state_1.sqlite"), "")
	t.Setenv("CODEX_HOME", own)
	want(filepath.Join(own, "state_1.sqlite"))
}

func TestCodexFindThread(t *testing.T) {
	const resumed = "a1b2-aaaa-bbbb-cccc-dddd"
	c, db := codexTestAdapter(t, map[int]testProcess{
		1: {args: "/x/codex"},
		2: {args: "/x/codex resume " + resumed},
		3: {args: "/x/codex resume ffff-aaaa-bbbb-cccc-dddd"},
	},
		"'older', '/src/app', 'Fix parser', 100, 200",
		"'newer', '/src/app', 'Fix parser', 100, 300",
		"'other', '/src/other', 'Fix parser', 100, 400",
		"'quotes', '/src/app', 'it''s', 100, 100",
		"'"+resumed+"', '/src/app', null, 100, 100",
		"'single', '/src/one', null, 995, 1000",
		"'early', '/src/one', null, 994, 1000",
		"'twin-1', '/src/two', null, 1000, 1000",
		"'twin-2', '/src/two', null, 1001, 1001",
	)
	for i, hidden := range []string{"archived = 1", `source = '{"subagent":"review"}'`, "source = 'exec'", "originator = 'codex_exec'"} {
		testDB(t, db,
			fmt.Sprintf("insert into threads (id, rollout_path, cwd, name, created_at, updated_at) values ('hidden-%d', '', '/src/one', 'Fix parser', 1000, 9000)", i),
			fmt.Sprintf("update threads set %s where id = 'hidden-%d'", hidden, i))
	}

	for name, test := range map[string]struct {
		pane Pane
		want string
	}{
		"by title, the latest":                {codexTestPane(1, 0, "/src/app", "Fix parser | app"), "newer"},
		"a whole name anywhere":               {codexTestPane(1, 0, "/moved", "Fix parser | app"), "other"},
		"a cut name in its folder":            {codexTestPane(1, 0, "/src/app", "Fix par... | app"), "newer"},
		"a cut name elsewhere":                {codexTestPane(1, 0, "/elsewhere", "Fix par... | app"), ""},
		"only the start of a name":            {codexTestPane(1, 0, "/src/app", "parser... | app"), ""},
		"quotes in a name":                    {codexTestPane(1, 0, "", "it's | x"), "quotes"},
		"by resume":                           {codexTestPane(2, 0, "/src/app", "codex | app"), resumed},
		"the title before resume":             {codexTestPane(2, 0, "/src/app", "Fix parser | app"), "newer"},
		"an unknown resumed thread":           {codexTestPane(3, 0, "/src/app", "codex | app"), ""},
		"by folder and start":                 {codexTestPane(1, 1000, "/src/one", "codex | one"), "single"},
		"by folder, as the name is not saved": {codexTestPane(1, 1000, "/src/one", "New name | one"), "single"},
		"by folder, with the process gone":    {codexTestPane(9, 1000, "/src/one", ""), "single"},
		"no guess between two":                {codexTestPane(1, 1000, "/src/two", ""), ""},
		"an unknown start":                    {codexTestPane(1, 0, "/src/one", ""), ""},
		"no folder":                           {codexTestPane(1, 1000, "", ""), ""},
	} {
		s, err := c.Session(t.Context(), test.pane)
		got := ""
		if s != nil {
			got = s.ID
		}
		if err != nil || got != test.want {
			t.Errorf("%s: got %q, %v, want %q", name, got, err, test.want)
		}
	}
}

func TestCodexSession(t *testing.T) {
	c, db := codexTestAdapter(t, nil, "'t1', '/src/app', 'Fix parser', 100, 200", "'t2', '/src/b', null, 100, 300")
	folder := t.TempDir()
	own, latest := filepath.Join(folder, "t1.jsonl"), filepath.Join(folder, "t2.jsonl")
	testWrite(t, own, codexTestEvents("task_started"))
	testWrite(t, latest, `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":12.5,"window_minutes":300,"resets_at":99}}}}`)
	testDB(t, db, "update threads set model = 'gpt-test', reasoning_effort = 'high', rollout_path = '"+own+"' where id = 't1'",
		"update threads set rollout_path = '"+latest+"' where id = 't2'")

	pane := codexTestPane(5, 1000, "/src/app", "Fix parser | app")
	want := Session{
		ID: "t1", Transcript: own, Folder: "/src/app", Title: "Fix parser", Started: 1000,
		Model: "gpt-test", ModelLabel: "gpt-test", Effort: "high", State: Working,
		Status: transcript.Status{Limits: []transcript.Limit{{Label: "5h", Used: 12.5, ResetsAt: 99}}},
	}
	check := func(what string) *Session {
		t.Helper()
		s, err := c.Session(t.Context(), pane)
		if err != nil || s == nil || !reflect.DeepEqual(*s, want) {
			t.Errorf("%s: got %+v, %v", what, s, err)
		}
		return s
	}
	first := check("a session")

	testDB(t, db, "update threads set model = 'gpt-next' where id = 't1'")
	testWrite(t, own, codexTestEvents("task_started", "task_complete"))
	pane.Title = "⠴ Fix parser | app"
	want.State = Idle
	check("reused while the spinner turns, with a fresh state")
	if first.State != Working {
		t.Error("a returned session changed")
	}

	c.sessions.ttl = 0
	want.Model, want.ModelLabel = "gpt-next", "gpt-next"
	check("read again")

	pane.Started = 0
	want.Started = 100
	check("the thread's start, with the program's unknown")
}

func TestCodexState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	for _, test := range []struct {
		text string
		want State
	}{
		{codexTestEvents("task_started", "task_complete"), Idle},
		{codexTestEvents("task_complete", "task_started", "agent_message"), Working},
		{codexTestEvents("task_started", "turn_aborted"), Idle},
		{codexTestEvents("agent_message"), Unknown},
		{codexTestEvents("task_started") + `{"payload":{"type":"agent_message","message":"{\"type\":\"task_complete\"}"}}`, Working},
		{"", Unknown},
	} {
		testWrite(t, path, test.text)
		if got := codexState(path); got != test.want {
			t.Errorf("%s: got %q", test.text, got)
		}
	}
	if got := codexState(path + "x"); got != Unknown {
		t.Errorf("no rollout: got %q", got)
	}
}

func TestCodexLimits(t *testing.T) {
	event := func(limits string) string {
		return `{"type":"event_msg","payload":{"type":"token_count","rate_limits":` + limits + "}}\n"
	}
	for name, test := range map[string]struct {
		text string
		want []transcript.Limit
	}{
		"the last ones": {
			event(`{"primary":{"used_percent":5,"window_minutes":300}}`) + codexTestEvents("agent_message") +
				event(`{"primary":{"used_percent":77,"window_minutes":10080}}`) + codexTestEvents("task_complete"),
			[]transcript.Limit{{Label: "7d", Used: 77}},
		},
		"only with a percentage": {
			event(`{"primary":{"used_percent":12.5,"window_minutes":300,"resets_at":99},"secondary":{"window_minutes":10080}}`),
			[]transcript.Limit{{Label: "5h", Used: 12.5, ResetsAt: 99}},
		},
		"wrong types": {
			event(`{"primary":"x","secondary":{"used_percent":3,"window_minutes":"x","resets_at":[]}}`),
			[]transcript.Limit{{Label: "limit", Used: 3}},
		},
		"null":        {event("null"), nil},
		"half a line": {`{"payload":{"type":"token_count","rate_lim`, nil},
		"no event":    {codexTestEvents("task_complete"), nil},
	} {
		if got := codexLimits([]byte(test.text)); !slices.Equal(got, test.want) {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestCodexSubagents(t *testing.T) {
	now := time.Now().Unix()
	c, db := codexTestAdapter(t, nil,
		"'t1', '/src', null, 1, 1",
		fmt.Sprintf("'s2', '/src', null, 20, %d", now-1000),
		fmt.Sprintf("'s1', '/src', null, 10, %d", now-100),
		"'s3', '/src', null, 30, 100",
		"'unrelated', '/src', null, 5, 5",
	)
	testDB(t, db,
		"update threads set agent_path = '/root/review_parser', agent_nickname = 'Hume', model = 'gpt-test' where id = 's1'",
		"update threads set agent_nickname = 'Kant', agent_role = 'explorer' where id = 's2'",
		"insert into thread_spawn_edges values ('t1', 's1', 'open'), ('t1', 's2', 'open'), ('t1', 's3', 'open'), ('s1', 'unrelated', 'open')")
	want := []Subagent{
		{ID: "s1", Transcript: "/none.jsonl", Type: "Hume", Description: "review parser", Model: "gpt-test", Started: 10, Updated: now - 100, Running: true},
		{ID: "s2", Transcript: "/none.jsonl", Type: "explorer", Description: "Kant", Started: 20, Updated: now - 1000},
		{ID: "s3", Transcript: "/none.jsonl", Started: 30, Updated: 100},
	}
	check := func(what string) {
		t.Helper()
		if got, err := c.Subagents(t.Context(), &Session{ID: "t1"}, nil); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: got %+v, %v", what, got, err)
		}
	}
	check("subagents")
	testDB(t, db, "delete from thread_spawn_edges where child_thread_id = 's3'")
	check("reused")
	c.subagents.ttl = 0
	want = want[:2]
	check("read again")
	if got, err := c.Subagents(t.Context(), &Session{ID: "s2"}, nil); err != nil || len(got) != 0 {
		t.Errorf("without subagents: got %v, %v", got, err)
	}
}

// The IDs go into file names and commands.
func TestCodexOddIDs(t *testing.T) {
	c, db := codexTestAdapter(t, nil, "'../x', '/src', 'Odd', 1, 1", "'t1', '/src', null, 1, 1", "'--y', '/src', null, 1, 1")
	testDB(t, db, "insert into thread_spawn_edges values ('t1', '../x', 'open'), ('t1', '--y', 'open')")
	if s, err := c.Session(t.Context(), codexTestPane(1, 0, "/src", "Odd | src")); err == nil {
		t.Errorf("a session: got %+v", s)
	}
	if got, err := c.Subagents(t.Context(), &Session{ID: "t1"}, nil); err != nil || len(got) != 0 {
		t.Errorf("subagents: got %+v, %v", got, err)
	}
}

func TestCodexCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	c, db := codexTestAdapter(t, nil)
	c.host.args = func(context.Context, int) (string, error) {
		cancel()
		return "", ctx.Err()
	}
	if _, err := c.findThread(ctx, db, codexTestPane(1, 0, "", ""), "", false); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestCodexResumeArgv(t *testing.T) {
	c := &codexAdapter{}
	if got := c.ResumeArgv(&Session{ID: "t1"}); !slices.Equal(got, []string{"codex", "resume", "t1"}) {
		t.Errorf("got %q", got)
	}
	for _, id := range []string{"", "--last", "a b"} {
		if got := c.ResumeArgv(&Session{ID: id}); got != nil {
			t.Errorf("%q: got %q", id, got)
		}
	}
}

func TestCodexUnreadable(t *testing.T) {
	h := testHost(t, nil)
	c := adapters[Codex](h).(*codexAdapter)
	pane := codexTestPane(1, 1000, "/src", "Name | src")
	read := func() [2]error {
		t.Helper()
		s, sessionErr := c.Session(t.Context(), pane)
		subagents, err := c.Subagents(t.Context(), &Session{ID: "t1"}, nil)
		if s != nil || subagents != nil {
			t.Errorf("got %v, %v", s, subagents)
		}
		return [2]error{sessionErr, err}
	}
	if errs := read(); errors.Join(errs[:]...) != nil {
		t.Errorf("a missing folder: %v", errs)
	}

	c.sessions.ttl, c.subagents.ttl = 0, 0
	home := filepath.Join(h.paths.Home, ".codex")
	testWrite(t, filepath.Join(home, "state_5.sqlite"), strings.Repeat("not a database\n", 100))
	for _, err := range read() {
		if err == nil || err.Error() != "state_5.sqlite: file is not a database" {
			t.Errorf("another format: %v", err)
		}
	}
	testDB(t, filepath.Join(home, "state_6.sqlite"), "create table other (n)")
	for _, err := range read() {
		if err == nil || !strings.HasPrefix(err.Error(), "state_6.sqlite: no such table: thread") {
			t.Errorf("other tables: %v", err)
		}
	}
}
