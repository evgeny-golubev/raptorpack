package agent

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"

	"modernc.org/sqlite"
)

const (
	busyTimeout  = "250" // ms
	queryTimeout = 5 * time.Second
)

// row is a row of an agent's database, by column. Its values can have any type,
// as in SQLite itself.
type row map[string]any

// text is empty for NULL, a missing column and a number.
func (r row) text(column string) string {
	switch v := r[column].(type) {
	case string:
		return v
	case []byte:
		return string(v)
	}
	return ""
}

// number is 0 for NULL, a missing column and a text that isn't a whole number.
func (r row) number(column string) int64 {
	switch v := r[column].(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	}
	return 0
}

// queryDB reads from an agent's database, which the agent may be writing to.
// Values go into args, never into query. Without the file the error is
// fs.ErrNotExist.
func queryDB(ctx context.Context, path, query string, args ...any) ([]row, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	if _, err := fileInfo(path); err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(path) // SQLite keeps its other files beside this one
	if err != nil {
		return nil, files.Briefly(path, err)
	}

	// Reading a database in WAL mode creates its -wal and -shm files when they
	// aren't there, and a read-only connection leaves them behind. Without a
	// -wal nobody is writing, so it's read as a fixed file, and again in the
	// normal way when it was opened or changed meanwhile.
	if before, closed := closedWAL(real); closed {
		rows, err := readRows(ctx, real, "immutable=1", query, args)
		after, closed := closedWAL(real)
		if closed && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()) {
			return rows, sqliteReason(path, err)
		}
	}
	rows, err := readRows(ctx, real, "mode=ro", query, args)
	return rows, sqliteReason(path, err)
}

// closedWAL tells whether a database is in WAL mode and nobody has it open.
// Closing the file here ends the locks of this process's other connections to
// it, so an agent's database may only be read by its adapter, one at a time.
func closedWAL(path string) (fs.FileInfo, bool) {
	if _, err := os.Lstat(path + "-wal"); !errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	f, _, err := transcript.OpenFile(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	header := make([]byte, 20)
	if _, err := io.ReadFull(f, header); err != nil || header[18] != 2 {
		return nil, false
	}
	info, err := f.Stat()
	return info, err == nil
}

func readRows(ctx context.Context, path, mode, query string, args []any) (found []row, err error) {
	source := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: mode + "&_busy_timeout=" + busyTimeout}
	db, err := sql.Open("sqlite", source.String())
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		r := row{}
		for i, column := range columns {
			r[column] = values[i]
		}
		found = append(found, r)
	}
	return found, rows.Err()
}

var sqliteNoise = regexp.MustCompile(`^SQL logic error: |( \([^ )]*\))+$`)

// sqliteReason is err for the pane, without SQLite's codes.
func sqliteReason(path string, err error) error {
	if err == nil {
		return nil
	}
	if failed, ok := errors.AsType[*sqlite.Error](err); ok {
		err = errors.New(sqliteNoise.ReplaceAllString(failed.Error(), ""))
	}
	return files.Briefly(path, err)
}
