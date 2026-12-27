package prompts

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// databaseFile isn't raptorpack.db, which only the daemon opens and an older RaptorPack
// refuses once it has a new table.
const databaseFile = "prompts.db"

type database struct{ folder string }

// with gives do the open database. A missing one is only made with create.
func (d database) with(ctx context.Context, create bool, do func(db *sql.DB) error) error {
	path := filepath.Join(d.folder, databaseFile)
	if create {
		if err := os.MkdirAll(d.folder, 0o700); err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	} else if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	source := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "_busy_timeout=3000"}
	db, err := sql.Open("sqlite", source.String())
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS prompts (
		id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL, text TEXT NOT NULL)`)
	if err == nil {
		err = do(db)
	}
	return errors.Join(err, db.Close())
}

func (d database) list(ctx context.Context) (all []Prompt, err error) {
	err = d.with(ctx, false, func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT id, title, text FROM prompts ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var p Prompt
			if err := rows.Scan(&p.ID, &p.Title, &p.Text); err != nil {
				return err
			}
			all = append(all, p)
		}
		return rows.Err()
	})
	return all, err
}

func (d database) add(ctx context.Context, title, text string) error {
	return d.with(ctx, true, func(db *sql.DB) error {
		_, err := db.ExecContext(ctx, `INSERT INTO prompts (title, text) VALUES (?, ?)`, title, text)
		return err
	})
}

func (d database) edit(ctx context.Context, p Prompt) error {
	return d.change(ctx, p.ID, `UPDATE prompts SET title = ?, text = ? WHERE id = ?`, p.Title, p.Text, p.ID)
}

func (d database) remove(ctx context.Context, id string) error {
	return d.change(ctx, id, `DELETE FROM prompts WHERE id = ?`, id)
}

func (d database) change(ctx context.Context, id, query string, args ...any) error {
	return d.with(ctx, true, func(db *sql.DB) error {
		result, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, errGone(id))
		}
		return nil
	})
}
