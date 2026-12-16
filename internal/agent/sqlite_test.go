package agent

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// testDB runs statements in a made-up database, which it creates when needed.
func testDB(t *testing.T, path string, statements ...string) {
	t.Helper()
	db := testOpenDB(t, path)
	testExec(t, db, statements...)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// testOpenDB is one open connection, as a running agent has it.
func testOpenDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func testExec(t *testing.T, db *sql.DB, statements ...string) {
	t.Helper()
	for _, s := range statements {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func testFolder(t *testing.T, path string) []string {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestQueryDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	testDB(t, path, "create table t (name text, n, data blob)",
		"insert into t values ('it''s', 7, x'6869'), (null, 2.9, null), ('x', '12', null), ('y', 'no', null)")

	rows, err := queryDB(t.Context(), path, "select name, n, data from t order by rowid")
	if err != nil || len(rows) != 4 {
		t.Fatalf("got %v, %v", rows, err)
	}
	if rows[0].text("name") != "it's" || rows[0].text("data") != "hi" || rows[1].text("name") != "" || rows[0].text("none") != "" {
		t.Errorf("texts of %v", rows)
	}
	for i, want := range []int64{7, 2, 12, 0} {
		if got := rows[i].number("n"); got != want {
			t.Errorf("number %d: got %d, want %d", i, got, want)
		}
	}
	if rows, err := queryDB(t.Context(), path, "select n from t where name = ?", "it's"); err != nil || len(rows) != 1 {
		t.Errorf("with an argument: got %v, %v", rows, err)
	}
	if rows, err := queryDB(t.Context(), path, "select n from t where name = ?", "' or 1 --"); err != nil || len(rows) != 0 {
		t.Errorf("an argument that looks like SQL: got %v, %v", rows, err)
	}
	if _, err := queryDB(t.Context(), path, "delete from t"); err == nil {
		t.Error("a write went through")
	}
}

func TestQueryDBPath(t *testing.T) {
	for _, name := range []string{"with space", "a?mode=rwc", "a#b", "a%20b", "a&b=c", "é"} {
		path := filepath.Join(t.TempDir(), name, "store.db")
		plain := filepath.Join(t.TempDir(), "store.db")
		testDB(t, plain, "create table t (n)", "insert into t values (1)")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(plain, path); err != nil {
			t.Fatal(err)
		}
		if rows, err := queryDB(t.Context(), path, "select n from t"); err != nil || len(rows) != 1 {
			t.Errorf("%s: got %v, %v", name, rows, err)
		}
	}
}

func TestQueryDBFailures(t *testing.T) {
	folder := t.TempDir()
	good, text := filepath.Join(folder, "good.db"), filepath.Join(folder, "text.db")
	testDB(t, good, "create table t (n)")
	testWrite(t, text, strings.Repeat("not a database\n", 100))
	before := testFolder(t, folder)

	for name, c := range map[string]struct{ path, query, want string }{
		"a missing table":  {good, "select * from threads", "good.db: no such table: threads"},
		"a missing column": {good, "select title from t", "good.db: no such column: title"},
		"another format":   {text, "select 1 from t", "text.db: file is not a database"},
		"a folder":         {folder, "select 1", filepath.Base(folder) + " isn't a file"},
		"a short path":     {"good.db", "select 1", `"good.db" isn't a full path`},
		"a missing file":   {filepath.Join(folder, "none.db"), "select 1", "none.db: no such file or directory"},
	} {
		rows, err := queryDB(t.Context(), c.path, c.query)
		if err == nil || err.Error() != c.want || rows != nil {
			t.Errorf("%s: got %v, %v", name, rows, err)
		}
		if errors.Is(err, fs.ErrNotExist) != (name == "a missing file") {
			t.Errorf("%s: fs.ErrNotExist in %v", name, err)
		}
	}
	if after := testFolder(t, folder); !slices.Equal(before, after) {
		t.Errorf("created files: %v", after)
	}
}

func TestQueryDBLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db := testOpenDB(t, path)
	testExec(t, db, "create table t (n)", "insert into t values (1)", "begin exclusive")

	start := time.Now()
	_, err := queryDB(t.Context(), path, "select n from t")
	if err == nil || err.Error() != "state.db: database is locked" {
		t.Errorf("locked: got %v", err)
	}
	if waited := time.Since(start); waited < 200*time.Millisecond || waited > 3*time.Second {
		t.Errorf("waited %v", waited)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := queryDB(ctx, path, "select n from t"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: got %v", err)
	}

	testExec(t, db, "commit")
	if rows, err := queryDB(t.Context(), path, "select n from t"); err != nil || len(rows) != 1 {
		t.Errorf("unlocked: got %v, %v", rows, err)
	}
}

// Nothing is left in the agent's folder, whoever has the database open.
func TestQueryDBLeavesNoFiles(t *testing.T) {
	read := func(path string, want int) {
		t.Helper()
		folder := filepath.Dir(path)
		before := testFolder(t, folder)
		if rows, err := queryDB(t.Context(), path, "select n from t"); err != nil || len(rows) != want {
			t.Errorf("got %v, %v, want %d rows", rows, err, want)
		}
		if after := testFolder(t, folder); !slices.Equal(before, after) {
			t.Errorf("before %v, after %v", before, after)
		}
	}

	rollback := filepath.Join(t.TempDir(), "state.db")
	testDB(t, rollback, "create table t (n)", "insert into t values (1)")
	read(rollback, 1)

	wal := filepath.Join(t.TempDir(), "state.db")
	testDB(t, wal, "pragma journal_mode = wal", "create table t (n)", "insert into t values (1)")
	if files := testFolder(t, filepath.Dir(wal)); len(files) != 1 {
		t.Fatalf("not a closed database: %v", files)
	}
	read(wal, 1)
	link := filepath.Join(t.TempDir(), "link.db")
	if err := os.Symlink(wal, link); err != nil {
		t.Fatal(err)
	}
	read(link, 1)
	if files := testFolder(t, filepath.Dir(wal)); len(files) != 1 {
		t.Errorf("read by a link: %v", files)
	}

	db := testOpenDB(t, wal)
	testExec(t, db, "insert into t values (2)")
	read(wal, 2) // the new row is only in the -wal file
	testExec(t, db, "begin immediate", "insert into t values (3)")
	read(wal, 2)
	testExec(t, db, "commit")
	read(wal, 3)
}

func TestAdapters(t *testing.T) {
	h := testHost(t, nil)
	old := maps.Clone(adapters)
	t.Cleanup(func() { adapters = old })
	adapters = map[Kind]func(*host) Adapter{Codex: func(got *host) Adapter {
		if got.paths != h.paths {
			t.Errorf("paths %+v", got.paths)
		}
		return &testAdapter{}
	}}
	all := Adapters(h.paths)
	if len(all) != 1 || all[Cursor] != nil {
		t.Fatalf("got %v", all)
	}
	done := make(chan error)
	for range 20 {
		go func() {
			s, err := all[Codex].Session(t.Context(), Pane{})
			if err == nil {
				_, err = all[Codex].Subagents(t.Context(), s, nil)
			}
			done <- err
		}()
	}
	for range 20 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

// testAdapter fails the race detector when it's called twice at once.
type testAdapter struct{ calls int }

func (a *testAdapter) Session(context.Context, Pane) (*Session, error) {
	a.calls++
	return &Session{}, nil
}

func (a *testAdapter) Subagents(context.Context, *Session, map[string]bool) ([]Subagent, error) {
	a.calls++
	return nil, nil
}

func (a *testAdapter) ResumeArgv(*Session) []string { return nil }
