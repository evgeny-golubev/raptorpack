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
	if err == nil || !strings.Contains(err.Error(), path+": schema step 4: ") {
		t.Errorf("got the error %v", err)
	}
	s = testOpen(t, path, broken[:3])
	s.want(t, "SELECT colour FROM tabs", "red")
	s.want(t, "PRAGMA user_version", "3")
	s.want(t, "SELECT count(*) FROM good", "0")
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
		s.addAsk(t, 4, 1, 9, "answered", ago(40), ago(40)) // gone itself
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

	for what, query := range map[string]string{
		"a second answer":                    answer,
		"an answer to nothing":               `INSERT INTO posts (thread_id, author, kind, text, created_at) VALUES (1, 'user', 'answer', 'yes', 1)`,
		"an agent as the user":               `INSERT INTO posts (thread_id, author, member_id, kind, text, created_at) VALUES (1, 'user', 1, 'say', 'x', 1)`,
		"an agent without a name":            `INSERT INTO posts (thread_id, author, kind, text, created_at) VALUES (1, 'agent', 'say', 'x', 1)`,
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
	} {
		if err := s.try(t, query); err == nil || !strings.Contains(err.Error(), "constraint") {
			t.Errorf("%s: got the error %v", what, err)
		}
	}
}
