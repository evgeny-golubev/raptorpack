package store

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func testOpen(t *testing.T, path string, steps []string) *Store {
	t.Helper()
	s, err := open(t.Context(), path, steps)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func newStore(t *testing.T) *Store {
	t.Helper()
	return testOpen(t, filepath.Join(t.TempDir(), "raptorpack.db"), steps)
}

func (s *Store) try(t *testing.T, query string, args ...any) error {
	t.Helper()
	return s.Tx(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(query, args...)
		return err
	})
}

func (s *Store) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if err := s.try(t, query, args...); err != nil {
		t.Fatalf("%v in %s", err, query)
	}
}

// want compares the first column of the rows, as one text.
func (s *Store) want(t *testing.T, query, want string) {
	t.Helper()
	var got []string
	err := s.Tx(t.Context(), func(tx *sql.Tx) error {
		rows, err := tx.Query(query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				return err
			}
			got = append(got, value)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("%v in %s", err, query)
	}
	if strings.Join(got, " ") != want {
		t.Errorf("%s gives %q, want %q", query, got, want)
	}
}

// addTab makes a tab with the agent claude-1, both with this ID.
func (s *Store) addTab(t *testing.T, id int, endedAt any) {
	t.Helper()
	s.exec(t, `INSERT INTO tabs (id, instance_id, session_id, session_label, window_id, label, position, ended_at)
		VALUES (?, 'i1', 's1', 'work', ?, 'backend', 1, ?)`, id, fmt.Sprintf("w%d", id), endedAt)
	s.exec(t, `INSERT INTO members (id, tab_id, agent, number, state, block_id) VALUES (?1, ?1, 'claude', 1, 'here', ?2)`,
		id, fmt.Sprintf("b%d", id))
}

// addAsk makes a thread of this tab in which its agent asks a member, with one ID for
// the thread, the post and the request.
func (s *Store) addAsk(t *testing.T, id, tab, asked int, state string, askedAt, changedAt int64) {
	t.Helper()
	s.exec(t, `INSERT INTO threads (id, tab_id) VALUES (?, ?)`, id, tab)
	s.exec(t, `INSERT INTO posts (id, thread_id, author, member_id, kind, text, created_at) VALUES (?1, ?1, 'agent', ?2, 'ask', 'why?', ?3)`,
		id, tab, askedAt)
	s.exec(t, `INSERT INTO requests (id, post_id, member_id, state, changed_at, hops, expires_at) VALUES (?1, ?1, ?2, ?3, ?4, 1, ?4)`,
		id, asked, state, changedAt)
}

func TestNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a b?%20#.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	s.addTab(t, 1, nil)
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != 0o600 {
			t.Errorf("%s has the mode %v", name, info.Mode())
		}
	}
	s.want(t, "PRAGMA journal_mode", "wal")
	s.want(t, "PRAGMA foreign_keys", "1")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = testOpen(t, path, steps)
	s.want(t, "SELECT name FROM members", "claude-1")
	s.want(t, "PRAGMA user_version", fmt.Sprint(len(steps)))
}

func TestUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raptorpack.db")
	s := testOpen(t, path, steps)
	s.addTab(t, 1, nil)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	more := append(slices.Clone(steps), `ALTER TABLE tabs ADD COLUMN colour TEXT; UPDATE tabs SET colour = 'red';`)
	s = testOpen(t, path, more)
	s.want(t, "SELECT colour FROM tabs", "red")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	broken := append(slices.Clone(more), `CREATE TABLE good (a TEXT);`, `UPDATE tabs SET colour = 'blue'; CREATE TABLE bad (;`)
	_, err := open(t.Context(), path, broken)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%s: schema step %d: ", path, len(broken))) {
		t.Errorf("got the error %v", err)
	}
	s = testOpen(t, path, broken[:len(broken)-1])
	s.want(t, "SELECT colour FROM tabs", "red")
	s.want(t, "PRAGMA user_version", fmt.Sprint(len(broken)-1))
	s.want(t, "SELECT count(*) FROM good", "0")
}

// A database of 2.5.1 has the first two steps.
func TestUpgradeFrom25(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raptorpack.db")
	s := testOpen(t, path, steps[:2])
	s.addTab(t, 1, nil)
	s.addAsk(t, 1, 1, 1, "answered", 1, 1)
	s.exec(t, `INSERT INTO threads (id, tab_id, imported) VALUES (2, 1, 'ws-1/m1')`)
	s.exec(t, `INSERT INTO hub_runs (id, tab_id, agent, mode, folder, instance_id, rex_seen_at, started_at)
		VALUES ('a', 1, 'pi', 'oneshot', '/x', 'i1', 1, 1)`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	s.want(t, "PRAGMA user_version", fmt.Sprint(len(steps)))
	s.want(t, "SELECT name FROM members", "claude-1")
	s.want(t, "SELECT coalesce(imported, '-') FROM threads ORDER BY id", "- ws-1/m1")
	s.want(t, "SELECT text FROM posts", "why?")
	s.want(t, "SELECT state FROM requests", "answered")
	s.want(t, "SELECT id FROM hub_runs", "a")
	s.want(t, "SELECT count(*) FROM routines", "0")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := open(t.Context(), path, steps[:2]); !errors.Is(err, ErrNewer) {
		t.Errorf("2.5's steps give the error %v", err)
	}
}

// A database of 2.8 has the first three steps.
func TestUpgradeFrom28(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raptorpack.db")
	s := testOpen(t, path, steps[:3])
	s.addTab(t, 1, nil)
	s.addAsk(t, 1, 1, 1, "answered", 1, 1)
	s.exec(t, `INSERT INTO hub_runs (id, tab_id, agent, mode, task, folder, instance_id, rex_seen_at, started_at, status, ended_at)
		VALUES ('a', 1, 'pi', 'oneshot', 'fix it', '/x', 'i1', 1, 1, 'done', 2), ('b', 1, 'pi', 'partner', 'help', '/x', 'i1', 1, 1, 'running', NULL)`)
	s.exec(t, `INSERT INTO routines (id, name, prompt, folder, agent, mode) VALUES (1, 'nightly', 'fix it', '/x', 'pi', 'oneshot')`)
	s.exec(t, `INSERT INTO routine_runs (id, routine_id, hub_run, started_at, ended_at, state, answer)
		VALUES (1, 1, 'a', 1, 2, 'done', 'RESULT good: Fixed.'), (2, 1, 'b', 3, NULL, 'running', '')`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	s.want(t, "PRAGMA user_version", "4")
	s.want(t, "SELECT name FROM members", "claude-1")
	s.want(t, "SELECT state FROM requests", "answered")
	s.want(t, "SELECT name FROM routines", "nightly")
	s.want(t, "SELECT id || ' ' || task || ' ' || status || ' ' || reported || result || result_text FROM hub_runs ORDER BY id",
		"a fix it done 0 b help running 0")
	s.want(t, "SELECT id || ' ' || hub_run || ' ' || state || ' ' || answer || ' ' || reported || result || result_text FROM routine_runs ORDER BY id",
		"1 a done RESULT good: Fixed. 0 2 b running  0")
	for _, table := range []string{"hub_runs", "routine_runs"} {
		for _, wrong := range []string{"reported = 2", "result = 'great'"} {
			if err := s.try(t, "UPDATE "+table+" SET "+wrong); err == nil {
				t.Errorf("%s takes %s", table, wrong)
			}
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := open(t.Context(), path, steps[:3]); !errors.Is(err, ErrNewer) {
		t.Errorf("2.8's steps give the error %v", err)
	}
}

func TestGrokForCursor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raptorpack.db")
	s := testOpen(t, path, steps)
	s.addTab(t, 1, nil)
	s.exec(t, `INSERT INTO hub_runs (id, tab_id, agent, mode, folder, resume_argv, instance_id, rex_seen_at, started_at)
		VALUES ('cursor-a', 1, 'cursor', 'partner', '/x', '["cursor-agent","--resume","c1"]', 'i1', 1, 1),
			('pi-a', 1, 'pi', 'partner', '/x', '["pi","--session","p1"]', 'i1', 1, 1),
			('cursor-b', 1, 'cursor', 'oneshot', '/x', NULL, 'i1', 1, 1)`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	s.want(t, "SELECT id || ' ' || agent || ' ' || coalesce(resume_argv, '-') FROM hub_runs ORDER BY id",
		`cursor-a grok ["grok","--resume","c1"] cursor-b grok - pi-a pi ["pi","--session","p1"]`)
	s.want(t, "PRAGMA user_version", fmt.Sprint(len(steps)))
}

func TestNotOurs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raptorpack.db")
	s := testOpen(t, path, append(slices.Clone(steps), `CREATE TABLE later (a TEXT);`))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(t.Context(), path)
	if !errors.Is(err, ErrNewer) || !strings.Contains(err.Error(), path) {
		t.Errorf("got the error %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the newer database was changed, or %v", err)
	}

	if err := os.WriteFile(path, []byte(strings.Repeat("text ", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("got the error %v", err)
	}
	if _, err := Open(t.Context(), filepath.Join(path, "x")); err == nil {
		t.Error("opened a file in a file")
	}
}

func TestFullDisk(t *testing.T) {
	s := newStore(t)
	s.addTab(t, 1, nil)
	limit := func(pages string) {
		t.Helper()
		if _, err := s.db.Exec("PRAGMA max_page_count = " + pages); err != nil {
			t.Fatal(err)
		}
	}
	limit("1") // SQLite takes the size that the file has
	say := func(text string) error {
		return s.Tx(t.Context(), func(tx *sql.Tx) error {
			if _, err := tx.Exec(`INSERT INTO threads (tab_id) VALUES (1)`); err != nil {
				return err
			}
			_, err := tx.Exec(`INSERT INTO posts (thread_id, author, kind, text, created_at)
				VALUES (last_insert_rowid(), 'user', 'say', ?, 1)`, text)
			return err
		})
	}
	long := strings.Repeat("x", 100_000)
	if err := say(long); err == nil || !strings.Contains(err.Error(), "database or disk is full") {
		t.Errorf("got the error %v", err)
	}
	s.want(t, "SELECT count(*) FROM threads", "0")
	s.want(t, "SELECT name FROM members", "claude-1")
	limit("1000000")
	if err := say(long); err != nil {
		t.Error(err)
	}
	s.want(t, "SELECT length(text) FROM posts", "100000")
}

func TestTxPanic(t *testing.T) {
	s := newStore(t)
	func() {
		defer func() { _ = recover() }()
		_ = s.Tx(t.Context(), func(*sql.Tx) error { panic("x") })
	}()
	s.want(t, "SELECT count(*) FROM tabs", "0")
}

func TestClean(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ago := func(days int) int64 { return now.AddDate(0, 0, -days).Unix() }
	clean := func(s *Store) {
		t.Helper()
		if err := s.Clean(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		s.want(t, "PRAGMA foreign_key_check", "")
	}

	t.Run("threads", func(t *testing.T) {
		s := newStore(t)
		s.addTab(t, 1, nil)
		s.addAsk(t, 1, 1, 1, "answered", ago(40), ago(29))
		s.addAsk(t, 2, 1, 1, "held", ago(40), ago(40))
		s.addAsk(t, 3, 1, 1, "cancelled", ago(40), ago(31))
		s.addAsk(t, 4, 1, 1, "expired", ago(40), ago(39))
		s.addAsk(t, 5, 1, 1, "answered", ago(40), ago(40))
		s.exec(t, `INSERT INTO posts (thread_id, author, kind, request_id, text, created_at)
			VALUES (4, 'raptorpack', 'note', 4, 'expired', ?), (5, 'user', 'say', NULL, 'more', ?)`, ago(39), ago(1))
		s.exec(t, `INSERT INTO thread_guests VALUES (3, 1), (5, 1)`)
		clean(s)
		s.want(t, "SELECT id FROM threads", "1 2 5")
		s.want(t, "SELECT id FROM requests", "1 2 5")
		s.want(t, "SELECT thread_id FROM thread_guests", "5")

		s.exec(t, `DELETE FROM threads`)
		s.want(t, "SELECT count(*) FROM posts", "0")
		s.exec(t, `INSERT INTO threads (tab_id) VALUES (1)`)
		s.want(t, "SELECT id FROM threads", "6")
	})

	t.Run("tabs", func(t *testing.T) {
		s := newStore(t)
		for id, endedAt := range []any{nil, ago(31), ago(29), ago(31), ago(31), ago(31), ago(31), ago(31), ago(31), ago(31)} {
			s.addTab(t, id+1, endedAt)
		}
		s.addAsk(t, 1, 2, 2, "expired", ago(31), ago(31)) // goes, and then its tab
		s.addAsk(t, 2, 1, 4, "answered", ago(2), ago(2))  // asks an agent of tab 4
		s.addAsk(t, 3, 1, 1, "answered", ago(2), ago(2))
		s.addAsk(t, 4, 1, 9, "answered", ago(40), ago(40))   // gone itself
		s.addAsk(t, 5, 10, 10, "answered", ago(40), ago(40)) // where an agent of tab 1 goes on
		s.exec(t, `INSERT INTO posts (thread_id, author, member_id, kind, text, created_at) VALUES (3, 'agent', 5, 'say', 'also', ?1),
			(5, 'agent', 1, 'say', 'more', ?1)`, ago(2))
		s.exec(t, `INSERT INTO thread_guests VALUES (2, 4), (3, 5), (4, 9), (5, 1)`)
		s.exec(t, `INSERT INTO wakeups VALUES (2, ?)`, now.Unix())
		s.exec(t, `INSERT INTO hub_runs (id, tab_id, member_id, opener_id, agent, mode, folder, instance_id, rex_seen_at, started_at)
			VALUES ('a', 6, NULL, NULL, 'pi', 'oneshot', '/x', 'i1', 1, 1), ('b', 1, 7, 8, 'pi', 'partner', '/x', 'i1', 1, 1)`)
		clean(s)
		s.want(t, "SELECT id FROM tabs ORDER BY id", "1 3 4 5 6 7 8 10")
		s.want(t, "SELECT id FROM members", "1 3 4 5 6 7 8 10")
		s.want(t, "SELECT id FROM threads", "2 3 5")

		s.exec(t, `DELETE FROM hub_runs`)
		s.exec(t, `UPDATE posts SET created_at = 1`)
		s.exec(t, `UPDATE requests SET changed_at = 1`)
		clean(s)
		s.want(t, "SELECT id FROM tabs", "1 3")
		s.want(t, "SELECT count(*) FROM posts", "0")
	})

	t.Run("wake-ups", func(t *testing.T) {
		s := newStore(t)
		s.addTab(t, 1, nil)
		s.exec(t, `INSERT INTO wakeups VALUES (1, ?1 - 3601), (1, ?1 - 3600), (1, ?1)`, now.Unix())
		clean(s)
		s.want(t, "SELECT count(*) FROM wakeups", "2")
	})
}

func TestWrongStates(t *testing.T) {
	s := newStore(t)
	s.addTab(t, 1, nil)
	s.addTab(t, 2, nil)
	s.addAsk(t, 1, 1, 1, "pending", 1, 1)
	answer := `INSERT INTO posts (thread_id, author, kind, request_id, text, created_at) VALUES (1, 'user', 'answer', 1, 'yes', 1)`
	s.exec(t, answer)
	s.exec(t, `INSERT INTO members (tab_id, agent, number, state, role) VALUES (1, 'pi', 1, 'away', 'hub')`)
	run := `INSERT INTO hub_runs (id, tab_id, agent, mode, folder, instance_id, rex_seen_at, started_at, `
	s.exec(t, run+`resume_argv, dock_side, dock_share) VALUES ('pi-1_a', 1, 'pi', 'partner', '/x', 'i1', 1, 1, '["pi"]', 'left', 40)`)
	routine := `INSERT INTO routines (prompt, folder, agent, name, mode, reuse) VALUES ('x', '/x', 'pi', `
	s.exec(t, routine+`'Tests', 'oneshot', 0)`)
	s.exec(t, `INSERT INTO routine_runs (routine_id, started_at, state) VALUES (1, 1, 'running')`)

	for what, query := range map[string]string{
		"a second answer":                    answer,
		"an answer to nothing":               `INSERT INTO posts (thread_id, author, kind, text, created_at) VALUES (1, 'user', 'answer', 'yes', 1)`,
		"an agent as the user":               `INSERT INTO posts (thread_id, author, member_id, kind, text, created_at) VALUES (1, 'user', 1, 'say', 'x', 1)`,
		"an agent without a name":            `INSERT INTO posts (thread_id, author, kind, text, created_at) VALUES (1, 'agent', 'say', 'x', 1)`,
		"a routine's words as raptorpack's":  `INSERT INTO posts (thread_id, author, by_routine, kind, text, created_at) VALUES (1, 'raptorpack', 1, 'say', 'x', 1)`,
		"a name given out twice":             `INSERT INTO members (tab_id, agent, number, state) VALUES (1, 'claude', 1, 'away')`,
		"two agents in a pane":               `INSERT INTO members (tab_id, agent, number, state, block_id) VALUES (2, 'pi', 1, 'here', 'b1')`,
		"an agent here without a pane":       `INSERT INTO members (tab_id, agent, number, state) VALUES (2, 'pi', 1, 'here')`,
		"a member that is named":             `DELETE FROM members WHERE id = 1`,
		"a Rex tab twice":                    `UPDATE tabs SET window_id = 'w1' WHERE id = 2`,
		"a closed tab that didn't end":       `UPDATE tabs SET closed = 1 WHERE id = 1`,
		"a time as text":                     `UPDATE tabs SET ended_at = '2026-12-17' WHERE id = 1`,
		"an agent asked twice in a post":     `INSERT INTO requests (post_id, member_id, changed_at, hops, expires_at) VALUES (1, 1, 1, 1, 1)`,
		"an unknown state":                   `UPDATE requests SET state = 'lost'`,
		"Enter before the paste":             `UPDATE requests SET sent_at = 1`,
		"a paste into an unknown process":    `UPDATE requests SET pasted_at = 1`,
		"a run's ID that leaves the folder":  run + `task) VALUES ('../x', 1, 'pi', 'oneshot', '/x', 'i1', 1, 1, '')`,
		"a run without an ID":                run + `task) VALUES ('', 1, 'pi', 'oneshot', '/x', 'i1', 1, 1, '')`,
		"a oneshot with a name":              run + `member_id) VALUES ('c', 1, 'pi', 'oneshot', '/x', 'i1', 1, 1, 1)`,
		"a run that ended and still runs":    `UPDATE hub_runs SET ended_at = 1`,
		"a run that was stopped but is done": `UPDATE hub_runs SET ended_at = 1, status = 'done', stopped_by = 'user'`,
		"a side without a share":             `UPDATE hub_runs SET dock_share = NULL`,
		"a resume command that isn't JSON":   `UPDATE hub_runs SET resume_argv = 'pi --resume'`,
		"a routine's name twice":             routine + `'tests', 'oneshot', 0)`,
		"a routine without a name":           routine + `'', 'oneshot', 0)`,
		"a routine as a partner":             routine + `'b', 'partner', 0)`,
		"a oneshot by an existing agent":     routine + `'b', 'oneshot', 1)`,
		"a next start while it's off":        `UPDATE routines SET schedule = '0 9 * * *', next_at = 1`,
		"a next start without a schedule":    `UPDATE routines SET enabled = 1, next_at = 1`,
		"a missed start without its time":    `UPDATE routines SET missed_count = 1`,
		"two runs of a routine at once":      `INSERT INTO routine_runs (routine_id, started_at, state) VALUES (1, 2, 'running')`,
		"an ended run that still goes on":    `UPDATE routine_runs SET ended_at = 2`,
		"a routine's run in no known state":  `UPDATE routine_runs SET ended_at = 2, state = 'lost'`,
		"a run of no routine":                `INSERT INTO routine_runs (routine_id, started_at, state) VALUES (2, 1, 'running')`,
	} {
		if err := s.try(t, query); err == nil || !strings.Contains(err.Error(), "constraint") {
			t.Errorf("%s: got the error %v", what, err)
		}
	}
}

func oldTab() OldTab {
	return OldTab{
		Instance: "i1", SessionID: "s1", Session: "work", Window: "w1", Label: "backend", Position: 1, Ended: 100,
		Members: []OldMember{
			{Agent: "claude", Number: 2, Role: "plain", State: "away", Block: "b2", Folder: "/src"},
			{Agent: "codex", Number: 1, Role: "hub", State: "gone"},
		},
		Threads: []OldThread{
			{Key: "ws-1/m1", Posts: []OldPost{{Agent: "claude", Number: 2, Text: "why?", At: 10}, {Text: "agy-cli: because", At: 11}}},
			{Key: "ws-1/m3", Posts: []OldPost{{Agent: "codex", Number: 1, Text: "done", At: 12}}},
		},
	}
}

func TestImport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raptorpack.db")
	old := testOpen(t, path, steps[:1])
	old.addTab(t, 1, nil)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if keys, err := Imported(t.Context(), path); err != nil || len(keys) != 0 {
		t.Errorf("an older database has %v, %v", keys, err)
	}

	s := testOpen(t, path, steps)
	if err := s.Import(t.Context(), oldTab()); err != nil {
		t.Fatal(err)
	}
	// The tab that the daemon had already.
	s.want(t, "SELECT label || ' ' || coalesce(ended_at, 0) FROM tabs", "backend 0")
	s.want(t, "SELECT name || ' ' || role || ' ' || state || ' ' || block_id || folder FROM members ORDER BY id",
		"claude-1 plain here b1 claude-2 plain away b2/src codex-1 hub gone ")
	s.want(t, "SELECT imported FROM threads ORDER BY id", "ws-1/m1 ws-1/m3")
	s.want(t, "SELECT author || ' ' || coalesce(member_id, 0) || ' ' || kind || ' ' || text FROM posts ORDER BY id",
		"agent 2 say why? unknown 0 say agy-cli: because agent 3 say done")

	keys, err := Imported(t.Context(), path)
	if err != nil || !keys["ws-1/m1"] || !keys["ws-1/m3"] || len(keys) != 2 {
		t.Errorf("got %v, %v", keys, err)
	}

	more := oldTab()
	more.Members = append(more.Members, OldMember{Agent: "pi", Number: 1, Role: "plain", State: "gone"})
	more.Threads = append(more.Threads, OldThread{Key: "ws-1/m5", Posts: []OldPost{{Agent: "pi", Number: 1, Text: "late", At: 13}}})
	if err := s.Import(t.Context(), more); err != nil {
		t.Fatal(err)
	}
	s.want(t, "SELECT name FROM members ORDER BY id", "claude-1 claude-2 codex-1 pi-1")
	s.want(t, "SELECT imported FROM threads ORDER BY id", "ws-1/m1 ws-1/m3 ws-1/m5")
	// A thread is imported once, also when 1.x added a reply to it since.
	more.Threads[0].Posts = append(more.Threads[0].Posts, OldPost{Agent: "pi", Number: 1, Text: "later", At: 14})
	if err := s.Import(t.Context(), more); err != nil {
		t.Error(err)
	}
	s.want(t, "SELECT count(*) FROM threads", "3")
	s.want(t, "SELECT count(*) FROM posts", "4")

	broken := oldTab()
	broken.Window = "w9"
	broken.Threads = append(broken.Threads, OldThread{Key: "ws-9/m1", Posts: []OldPost{{Agent: "nobody", Number: 1, At: 1}}})
	broken.Threads[0].Key, broken.Threads[1].Key = "ws-9/m7", "ws-9/m8"
	if err := s.Import(t.Context(), broken); err == nil {
		t.Error("imported a post of no member")
	}
	s.want(t, "SELECT count(*) FROM tabs", "1")
	s.want(t, "SELECT count(*) FROM threads", "3")
}

func TestImportedReadsOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raptorpack.db")
	if keys, err := Imported(t.Context(), path); err != nil || len(keys) != 0 {
		t.Errorf("a missing database has %v, %v", keys, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("made the database, or %v", err)
	}
	s := testOpen(t, path, steps)
	if err := s.Import(t.Context(), oldTab()); err != nil {
		t.Fatal(err)
	}
	keys, err := Imported(t.Context(), path) // while it's open
	if err != nil || len(keys) != 2 {
		t.Errorf("got %v, %v", keys, err)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if keys, err := Imported(t.Context(), path); err != nil || len(keys) != 2 {
		t.Errorf("got %v, %v", keys, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("the database changed, or %v", err)
	}
	for _, name := range []string{path + "-wal", path + "-shm"} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("left %s, or %v", name, err)
		}
	}
}

func TestCleanKeepsImported(t *testing.T) {
	s := newStore(t)
	tab := oldTab()
	tab.Closed = true
	if err := s.Import(t.Context(), tab); err != nil {
		t.Fatal(err)
	}
	s.want(t, "SELECT concat_ws(' ', instance_id, session_id, session_label, window_id, label, position, ended_at, closed) FROM tabs",
		"i1 s1 work w1 backend 1 100 1")
	if err := s.Clean(t.Context(), time.Unix(100, 0).AddDate(0, 0, 400)); err != nil {
		t.Fatal(err)
	}
	s.want(t, "SELECT count(*) FROM threads", "2")
	s.want(t, "SELECT count(*) FROM tabs", "1")
}
