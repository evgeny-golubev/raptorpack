package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// testProcess is a made-up process; args has its whole command line.
type testProcess struct {
	started int64
	args    string
}

// testHost has an empty home, h.paths.Home, and only the given processes. A
// test may add and delete some later.
func testHost(t *testing.T, running map[int]testProcess) *host {
	t.Helper()
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	return &host{
		paths: p,
		processes: func(_ context.Context, pid int) (map[int]Process, error) {
			found := map[int]Process{}
			for id, r := range running {
				if pid == 0 || pid == id {
					argv0, _, _ := strings.Cut(r.args, " ")
					found[id] = Process{Started: r.started, Argv0: argv0}
				}
			}
			return found, nil
		},
		args: func(_ context.Context, pid int) (string, error) {
			if r, ok := running[pid]; ok {
				return r.args + "\n", nil
			}
			return "", errors.New("no such process")
		},
	}
}

func testWrite(t *testing.T, path, text string) {
	t.Helper()
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, []byte(text), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func testRead(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestThemes(t *testing.T) {
	colour := regexp.MustCompile(`^#[0-9A-F]{6}$`)
	accents := map[string]bool{}
	for _, kind := range []Kind{Claude, Codex, Agy, Pi, OpenCode, Cursor} {
		theme := kind.Theme()
		accents[theme.Accent] = true
		for _, c := range append([]string{theme.Accent, theme.Agent, theme.Clock}, theme.Gradient...) {
			if !colour.MatchString(c) {
				t.Errorf("%s: %q", kind, c)
			}
		}
		if len(theme.Gradient) < 2 {
			t.Errorf("%s: gradient %v", kind, theme.Gradient)
		}
	}
	if len(accents) != 6 {
		t.Errorf("accents %v", accents)
	}
	if got := Kind("other").Theme().Accent; got != Claude.Theme().Accent {
		t.Errorf("an unknown agent's accent %s", got)
	}
}

func TestRunning(t *testing.T) {
	processes := map[int]testProcess{7: {started: 100, args: "codex resume x"}}
	h := testHost(t, processes)
	if args, err := h.args(t.Context(), 7); err != nil || strings.TrimSpace(args) != "codex resume x" {
		t.Errorf("arguments %q, %v", args, err)
	}
	for id, want := range map[Identity]bool{
		{Codex, 7, 100}: true, {Codex, 7, 0}: true, {Codex, 7, 90}: false, {Codex, 8, 100}: false,
	} {
		if got := h.running(t.Context(), id); got != want {
			t.Errorf("%v: got %v", id, got)
		}
	}
	delete(processes, 7)
	if h.running(t.Context(), Identity{Codex, 7, 100}) {
		t.Error("runs after its end")
	}

	h.processes = func(context.Context, int) (map[int]Process, error) { return nil, errors.New("no ps") }
	if !h.running(t.Context(), Identity{Codex, 7, 100}) {
		t.Error("ended, though ps failed")
	}

	h.processes = Processes
	child := exec.Command("/usr/bin/true")
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	if h.running(t.Context(), Identity{Codex, child.Process.Pid, 1}) {
		t.Error("an ended process runs")
	}
}

func TestEnvPath(t *testing.T) {
	testenv.Isolate(t)
	for value, want := range map[string]string{"": "/fallback", "relative": "/fallback", "/own": "/own"} {
		t.Setenv("CODEX_HOME", value)
		if got := envPath("CODEX_HOME", "/fallback"); got != want {
			t.Errorf("%q: got %q", value, got)
		}
	}
}

func TestValidID(t *testing.T) {
	for id, want := range map[string]bool{
		"01a1e306-06f5-79d2-8798-94017387b6ca": true, "ses_abc12": true, "a": true,
		"": false, "-rf": false, "_a": false, ".": false, "..": false, "../x": false, "a/b": false, "a.b": false,
		"x;touch y": false, "a\n": false, "é": false, strings.Repeat("a", 129): false,
	} {
		if validID(id) != want {
			t.Errorf("%q: want %v", id, want)
		}
	}
}

func TestTail(t *testing.T) {
	folder := t.TempDir()
	big := filepath.Join(folder, "big.jsonl")
	testWrite(t, big, "")
	// A hole, so that the 4 GB are never written or read.
	if err := os.Truncate(big, 4<<30); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(big, os.O_APPEND|os.O_WRONLY, 0)
	if err == nil {
		_, err = f.WriteString("{\"a\":1}\n{\"b\":2}\n")
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tail(big, 12); err != nil || string(got) != ":1}\n{\"b\":2}\n" {
		t.Errorf("a large file: got %q, %v", got, err)
	}

	small := filepath.Join(folder, "small")
	testWrite(t, small, "abc")
	for size, want := range map[int64]string{2: "bc", 3: "abc", 100: "abc"} {
		if got, err := tail(small, size); err != nil || string(got) != want {
			t.Errorf("%d bytes: got %q, %v", size, got, err)
		}
	}
	if _, err := tail(filepath.Join(folder, "none"), 5); !errors.Is(err, fs.ErrNotExist) || err.Error() != "none: no such file or directory" {
		t.Errorf("a missing file: %v", err)
	}

	pipe := filepath.Join(folder, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "small", folder, pipe} {
		if got, err := tail(path, 5); err == nil {
			t.Errorf("%q: got %q", path, got)
		}
	}
}

func TestReadJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "7.json")
	var got struct {
		ID  string `json:"id"`
		N   int    `json:"n"`
		Cwd string `json:"cwd"`
	}
	testWrite(t, path, `{"id":"a","n":"not a number","cwd":"/src"}`)
	if err := readJSON(path, &got); err != nil || got.ID != "a" || got.N != 0 || got.Cwd != "/src" {
		t.Errorf("got %+v, %v", got, err)
	}
	testWrite(t, path, `{"id":`)
	if err := readJSON(path, &got); err == nil || err.Error() != "7.json: unexpected end of JSON input" {
		t.Errorf("half a file: %v", err)
	}
	if err := readJSON(path+"x", &got); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
}

func TestCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := cache[string, int]{ttl: 5 * time.Second}
		reads := 0
		read := func() (int, error) { reads++; return reads, nil }
		get := func(key string, want int) {
			t.Helper()
			if got, err := c.get(key, read); err != nil || got != want {
				t.Errorf("got %d, %v, want %d", got, err, want)
			}
		}
		get("a", 1)
		get("b", 2)
		time.Sleep(4 * time.Second)
		get("a", 1)
		time.Sleep(time.Second)
		get("a", 3)
		if len(c.hits) != 1 {
			t.Errorf("an old entry stays: %v", c.hits)
		}

		failed := errors.New("locked")
		if _, err := c.get("c", func() (int, error) { return 0, failed }); err != failed {
			t.Errorf("got %v", err)
		}
		get("c", 4)
		c.ttl = 0
		get("c", 5)
		get("c", 6)
	})
}

func TestCopies(t *testing.T) {
	h := testHost(t, nil)
	c := copies{folder: h.paths.Transcripts("cursor")}
	theirs := []string{"notes.txt", "my notes.jsonl", ".hidden.jsonl", "a.b.jsonl", ".x.jsonl.y.tmp", "old.json"}
	putOld := func(names ...string) {
		t.Helper()
		long := time.Now().Add(-copiesKept - time.Hour)
		for _, name := range names {
			testWrite(t, filepath.Join(c.folder, name), "x")
			if err := os.Chtimes(filepath.Join(c.folder, name), long, long); err != nil {
				t.Fatal(err)
			}
		}
	}
	putOld(append([]string{"old.jsonl", ".old.jsonl.1234.tmp"}, theirs...)...)
	write := func(text string, same bool) {
		t.Helper()
		before, _ := os.Stat(c.path("a-1"))
		if err := c.write("a-1", []byte(text)); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(c.path("a-1"))
		if err != nil || testRead(t, c.path("a-1")) != text || after.Mode() != 0o600 {
			t.Errorf("after %q: %v, %v", text, after, err)
		}
		if before != nil && os.SameFile(before, after) != same {
			t.Errorf("after %q: want the same file %v", text, same)
		}
	}
	write("1\n", false)
	write("1\n2\n", true)
	write("1\n2\n", true)
	write("1\n3\n", false)
	write("", false)
	kept := slices.Sorted(slices.Values(append([]string{"a-1.jsonl"}, theirs...)))
	if files := testFolder(t, c.folder); !slices.Equal(slices.Sorted(slices.Values(files)), kept) {
		t.Errorf("files %v", files)
	}

	putOld("old.jsonl")
	write("1\n", true)
	if _, err := os.Stat(c.path("old")); err != nil {
		t.Errorf("looked for old copies again at once: %v", err)
	}
	c.pruned = c.pruned.Add(-pruneEvery)
	write("1\n2\n", true)
	if _, err := os.Stat(c.path("old")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an old copy stays in a daemon that runs for days: %v", err)
	}
	for _, id := range []string{"", "../a", "a/b"} {
		if err := c.write(id, nil); err == nil {
			t.Errorf("wrote %q", id)
		}
	}
}
