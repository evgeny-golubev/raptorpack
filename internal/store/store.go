// Package store keeps conversations and Hub runs in raptorpack.db.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNewer means that a newer raptorpack wrote the database.
var ErrNewer = errors.New("a newer raptorpack wrote this database, so update this one")

//go:embed schema.sql
var schema string

// steps make the tables. The database has the number of those that it went
// through, so a released step never changes: a new one goes to the end.
var steps = []string{schema}

const (
	keepFor    = 30 * 24 * time.Hour
	wakeupsFor = time.Hour // as the limit on them counts
)

type Store struct {
	db *sql.DB
}

// Open makes the database, or brings an older one up to date. Its folder has to
// exist. Only the daemon opens it.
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
	if err := s.upgrade(ctx, steps); err != nil {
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
// and the tabs that ended that long ago. A tab stays while a thread of it is kept, or a
// Hub run or a thread of another tab still names it or its agents.
func (s *Store) Clean(ctx context.Context, now time.Time) error {
	before := now.Add(-keepFor).Unix()
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM wakeups WHERE at < ?`, now.Add(-wakeupsFor).Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM threads WHERE NOT EXISTS (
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
