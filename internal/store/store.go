// Package store keeps conversations, Hub runs and routines in raptorpack.db.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNewer means that a newer raptorpack wrote the database.
var ErrNewer = errors.New("a newer RaptorPack wrote this database, so update this one")

//go:embed schema.sql
var schema string

//go:embed routines.sql
var routines string

//go:embed reports.sql
var reports string

// steps make the tables. The database has the number of those that it went
// through, so a released step never changes: a new one goes to the end.
var steps = []string{schema, importedThreads, routines, reports}

// importedThreads marks the threads that setup --import made of 1.x's chats, by
// the workspace and the message that started them, such as ws-1a2b/m3. Each is
// imported once and never cleaned.
const importedThreads = `
ALTER TABLE threads ADD COLUMN imported TEXT;
CREATE UNIQUE INDEX imported_threads ON threads (imported) WHERE imported IS NOT NULL;
`

// grokForCursor runs at each start and isn't a step, so that 2.7 could still open 2.8's
// database. Grok's program took over from Cursor's in 2.8.
const grokForCursor = `
UPDATE routines SET agent = 'grok' WHERE agent = 'cursor';
UPDATE hub_runs SET agent = 'grok', resume_argv = replace(resume_argv, '"cursor-agent"', '"grok"') WHERE agent = 'cursor';
`

const (
	keepFor    = 30 * 24 * time.Hour
	wakeupsFor = time.Hour // as the limit on them counts
)

type Store struct {
	db *sql.DB
}

// Open makes the database, or brings an older one up to date. Its folder has to
// exist. Only the daemon opens it, and setup --import while no daemon runs.
func Open(ctx context.Context, path string) (*Store, error) {
	return open(ctx, path, steps)
}

func open(ctx context.Context, path string, steps []string) (*Store, error) {
	if err := makePrivate(path); err != nil {
		return nil, err
	}
	// In the address, since each new connection needs them.
	options := url.Values{
		"_journal_mode": {"WAL"},
		"_synchronous":  {"NORMAL"}, // only a power failure can lose the last changes
		"_foreign_keys": {"on"},
		"_busy_timeout": {"1000"}, // for someone who looks into the file by hand
	}
	source := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: options.Encode()}
	db, err := sql.Open("sqlite", source.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db}
	err = s.upgrade(ctx, steps)
	if err == nil && len(steps) >= 3 {
		_, err = db.ExecContext(ctx, grokForCursor)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("%s: %w", path, err), db.Close())
	}
	return s, nil
}

// makePrivate comes before SQLite, which gives its -wal and -shm files the
// permissions of the database.
func makePrivate(path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(file.Chmod(0o600), file.Close())
}

func (s *Store) upgrade(ctx context.Context, steps []string) error {
	var done int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&done); err != nil {
		return err
	}
	if done > len(steps) {
		return fmt.Errorf("%w (schema %d, known up to %d)", ErrNewer, done, len(steps))
	}
	for i, step := range steps[done:] {
		number := done + i + 1
		err := s.Tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, step); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", number))
			return err
		})
		if err != nil {
			return fmt.Errorf("schema step %d: %w", number, err)
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

// Tx runs do in a transaction, for reading too. When do fails, nothing of it
// stays. There is one connection, so a call of Tx or Clean within do never ends.
func (s *Store) Tx(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Clean deletes the threads that had no open request and nothing new for 30 days,
// but not those imported from 1.x, and the tabs that ended that long ago. A tab
// stays while a thread of it is kept, or a Hub run or a thread of another tab still
// names it or its agents.
func (s *Store) Clean(ctx context.Context, now time.Time) error {
	before := now.Add(-keepFor).Unix()
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM wakeups WHERE at < ?`, now.Add(-wakeupsFor).Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM threads WHERE imported IS NULL AND NOT EXISTS (
				SELECT 1 FROM posts p LEFT JOIN requests r ON r.post_id = p.id
				WHERE p.thread_id = threads.id
				AND (p.created_at >= ?1 OR r.changed_at >= ?1 OR r.state IN ('pending', 'delivered', 'held')))`, before); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			DELETE FROM tabs WHERE ended_at < ?
			AND NOT EXISTS (SELECT 1 FROM threads WHERE tab_id = tabs.id)
			AND NOT EXISTS (
				SELECT 1 FROM hub_runs r LEFT JOIN members m ON m.id IN (r.member_id, r.opener_id)
				WHERE tabs.id IN (r.tab_id, m.tab_id))
			AND NOT EXISTS (
				SELECT 1 FROM members m
				JOIN posts p ON p.member_id = m.id OR p.id IN (SELECT post_id FROM requests WHERE member_id = m.id)
				JOIN threads t ON t.id = p.thread_id
				WHERE m.tab_id = tabs.id AND t.tab_id <> tabs.id)`, before)
		return err
	})
}

// OldTab is a tab of rex-extensions 1.x, with its chat.
type OldTab struct {
	Instance, SessionID, Session, Window, Label string
	Position                                    int
	Ended                                       int64
	Closed                                      bool
	Members                                     []OldMember // every author of the posts too
	Threads                                     []OldThread
}

type OldMember struct {
	Agent  string
	Number int
	Role   string // plain, hub or partner
	State  string // away, or gone
	Block  string
	Folder string
}

type OldThread struct {
	Key   string // the workspace and the first message, such as ws-1a2b/m3
	Posts []OldPost
}

// OldPost is said by the member with Agent and Number, or by an unknown author
// without them.
type OldPost struct {
	Agent  string
	Number int
	Text   string
	At     int64
}

// Import adds the threads of tab that weren't imported before, and the tab and
// members that they need, in one transaction. A tab or member that is there
// already stays as it is, and so does a thread that was imported: a thread is
// imported once, without the replies that 1.x adds to it later.
func (s *Store) Import(ctx context.Context, tab OldTab) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var threads []OldThread
		for _, t := range tab.Threads {
			var found int
			err := tx.QueryRowContext(ctx, `SELECT count(*) FROM threads WHERE imported = ?`, t.Key).Scan(&found)
			if err != nil {
				return err
			}
			if found == 0 {
				threads = append(threads, t)
			}
		}
		if len(threads) == 0 {
			return nil
		}
		tabID, err := importTab(ctx, tx, tab)
		if err != nil {
			return err
		}
		members := map[string]int64{}
		for _, m := range tab.Members {
			if members[memberKey(m.Agent, m.Number)], err = importMember(ctx, tx, tabID, m); err != nil {
				return err
			}
		}
		for _, t := range threads {
			result, err := tx.ExecContext(ctx, `INSERT INTO threads (tab_id, imported) VALUES (?, ?)`, tabID, t.Key)
			if err != nil {
				return err
			}
			thread, err := result.LastInsertId()
			if err != nil {
				return err
			}
			for _, p := range t.Posts {
				author, member := "unknown", int64(0)
				if p.Agent != "" {
					author, member = "agent", members[memberKey(p.Agent, p.Number)]
					if member == 0 {
						return fmt.Errorf("%s-%d isn't a member", p.Agent, p.Number)
					}
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO posts (thread_id, author, member_id, kind, text, created_at)
					VALUES (?, ?, nullif(?, 0), 'say', ?, ?)`, thread, author, member, p.Text, p.At); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func memberKey(agent string, number int) string { return fmt.Sprintf("%s-%d", agent, number) }

func importTab(ctx context.Context, tx *sql.Tx, t OldTab) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM tabs WHERE instance_id = ? AND window_id = ?`, t.Instance, t.Window).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO tabs (instance_id, session_id, session_label, window_id, label, position, ended_at, closed)
		VALUES (?, ?, ?, ?, ?, ?, nullif(?, 0), ?) RETURNING id`,
		t.Instance, t.SessionID, t.Session, t.Window, t.Label, t.Position, t.Ended, t.Closed).Scan(&id)
	return id, err
}

func importMember(ctx context.Context, tx *sql.Tx, tab int64, m OldMember) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM members WHERE tab_id = ? AND agent = ? AND number = ?`, tab, m.Agent, m.Number).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO members (tab_id, agent, number, role, state, block_id, folder)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`, tab, m.Agent, m.Number, m.Role, m.State, m.Block, m.Folder).Scan(&id)
	return id, err
}

// OpenToRead opens the database as it is and never changes it, also while the
// daemon has it open. A missing one is fs.ErrNotExist.
func OpenToRead(ctx context.Context, path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	// Not with mode=ro, which leaves the -wal and -shm files of a database that
	// nobody has open.
	options := url.Values{"_busy_timeout": {"1000"}}
	source := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: options.Encode()}
	db, err := sql.Open("sqlite", source.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA query_only = 1"); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &Store{db}, nil
}

// Imported gives the keys of the threads imported from 1.x, without changing the
// database, which the daemon may have open. A missing database has none.
func Imported(ctx context.Context, path string) (map[string]bool, error) {
	keys := map[string]bool{}
	s, err := OpenToRead(ctx, path)
	if errors.Is(err, fs.ErrNotExist) {
		return keys, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = s.Close() }()
	var done int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&done); err != nil || done < slices.Index(steps, importedThreads)+1 {
		return keys, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT imported FROM threads WHERE imported IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys[key] = true
	}
	return keys, rows.Err()
}
