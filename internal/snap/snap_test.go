package snap

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newWriter(t *testing.T, dir string) (*Writer, *clock) {
	t.Helper()
	c := &clock{t: time.UnixMilli(1_700_000_000_000)}
	w, err := New(dir, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return w, c
}

func read(t *testing.T, dir, name string) Envelope {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var e Envelope
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func seqFile(t *testing.T, dir, name string) (seq, hb int64) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name+".seq"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Sscanf(string(b), "%d %d\n", &seq, &hb); err != nil {
		t.Fatalf("seq file %q: %v", b, err)
	}
	return seq, hb
}

func TestEnvelope(t *testing.T) {
	dir := t.TempDir()
	w, c := newWriter(t, dir)
	if err := w.Write("w1", "sidecar", []byte(`{"tab":"t1"}`)); err != nil {
		t.Fatal(err)
	}
	e := read(t, dir, "w1")
	if e.Schema != Schema || e.Kind != "sidecar" || !e.RexLink || string(e.Data) != `{"tab":"t1"}` {
		t.Errorf("envelope %+v", e)
	}
	if e.Heartbeat != c.now().UnixMilli() || e.Seq != c.now().UnixMilli() {
		t.Errorf("seq %d, heartbeat %d", e.Seq, e.Heartbeat)
	}
	if seq, hb := seqFile(t, dir, "w1"); seq != e.Seq || hb != e.Heartbeat {
		t.Errorf("seq file %d %d", seq, hb)
	}
	var keys map[string]any
	b, _ := os.ReadFile(filepath.Join(dir, "w1.json"))
	_ = json.Unmarshal(b, &keys)
	for _, k := range []string{"schema", "kind", "seq", "heartbeat", "rex_link", "data"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("no %q key in %s", k, b)
		}
	}
}

func TestAtomicWrites(t *testing.T) {
	dir := t.TempDir()
	w, _ := newWriter(t, dir)
	big := strings.Repeat("x", 4096)
	if err := w.Write("w", "sidecar", fmt.Appendf(nil, `{"n":-1,"s":%q}`, big)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	bad := make(chan string, 1)
	go func() {
		defer close(bad)
		for {
			select {
			case <-done:
				return
			default:
			}
			b, err := os.ReadFile(filepath.Join(dir, "w.json"))
			if err != nil || !json.Valid(b) {
				bad <- fmt.Sprintf("%v: %.80q", err, b)
				return
			}
		}
	}()
	for i := range 1000 {
		if err := w.Write("w", "sidecar", fmt.Appendf(nil, `{"n":%d,"s":%q}`, i, big)); err != nil {
			t.Fatal(err)
		}
	}
	close(done)
	if msg, ok := <-bad; ok {
		t.Fatalf("reader saw a partial file: %s", msg)
	}
}

func TestSeqRises(t *testing.T) {
	dir := t.TempDir()
	w, _ := newWriter(t, dir)
	var last int64
	for i := range 5 {
		if err := w.Write("w", "sidecar", fmt.Appendf(nil, `{"n":%d}`, i)); err != nil {
			t.Fatal(err)
		}
		seq, _ := seqFile(t, dir, "w")
		if seq <= last {
			t.Fatalf("seq %d after %d", seq, last)
		}
		last = seq
	}
	if err := w.Write("w", "sidecar", []byte(`{"n":4}`)); err != nil {
		t.Fatal(err)
	}
	if seq, _ := seqFile(t, dir, "w"); seq != last {
		t.Errorf("an unchanged write moved seq to %d", seq)
	}

	again, _ := newWriter(t, dir)
	if _, err := os.Stat(filepath.Join(dir, "w.json")); !os.IsNotExist(err) {
		t.Errorf("a new writer kept the old snapshot: %v", err)
	}
	if err := again.Write("w", "sidecar", []byte(`{"n":0}`)); err != nil {
		t.Fatal(err)
	}
	if seq, _ := seqFile(t, dir, "w"); seq != last+1 {
		t.Errorf("seq after restart is %d, want %d", seq, last+1)
	}
}

func TestHeartbeat(t *testing.T) {
	dir := t.TempDir()
	w, c := newWriter(t, dir)
	if err := w.Write("w", "sidecar", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	seq, hb := seqFile(t, dir, "w")
	c.add(time.Second)
	if err := w.beat(); err != nil {
		t.Fatal(err)
	}
	seq2, hb2 := seqFile(t, dir, "w")
	if seq2 != seq || hb2 != hb+1000 {
		t.Errorf("after a tick: %d %d, before: %d %d", seq2, hb2, seq, hb)
	}
}

func TestRunStops(t *testing.T) {
	w, _ := newWriter(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestSetLink(t *testing.T) {
	dir := t.TempDir()
	w, _ := newWriter(t, dir)
	if err := w.Write("w", "sidecar", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	before := read(t, dir, "w")
	if err := w.SetLink(false); err != nil {
		t.Fatal(err)
	}
	after := read(t, dir, "w")
	if after.RexLink || after.Seq <= before.Seq {
		t.Errorf("after SetLink(false): %+v", after)
	}
	if seq, _ := seqFile(t, dir, "w"); seq != after.Seq {
		t.Errorf("seq file %d, snapshot %d", seq, after.Seq)
	}
	if err := w.SetLink(false); err != nil {
		t.Fatal(err)
	}
	if again := read(t, dir, "w"); again.Seq != after.Seq {
		t.Errorf("an unchanged link moved seq to %d", again.Seq)
	}
	if err := w.SetLink(true); err != nil {
		t.Fatal(err)
	}
	if up := read(t, dir, "w"); !up.RexLink || up.Seq <= after.Seq {
		t.Errorf("after SetLink(true): %+v", up)
	}
}

func TestSetLinkFails(t *testing.T) {
	dir := t.TempDir()
	w, _ := newWriter(t, dir)
	if err := w.Write("w", "sidecar", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	before := read(t, dir, "w")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	err := w.SetLink(false)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err == nil {
		t.Fatal("SetLink wrote to a read-only folder")
	}
	if err := w.beat(); err != nil {
		t.Fatal(err)
	}
	if seq, _ := seqFile(t, dir, "w"); seq != before.Seq {
		t.Errorf("seq file %d after a failed write, snapshot %d", seq, before.Seq)
	}
	if err := w.Write("w", "sidecar", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if after := read(t, dir, "w"); after.RexLink || after.Seq <= before.Seq {
		t.Errorf("the same data after a failed SetLink: %+v", after)
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	w, _ := newWriter(t, dir)
	if err := w.Write("w", "sidecar", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := w.Remove("w"); err != nil {
		t.Fatal(err)
	}
	if err := w.Remove("w"); err != nil {
		t.Errorf("a second remove: %v", err)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 0 {
		t.Errorf("left %v", files)
	}
}

func TestModesAndWipe(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "snap")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"old.json", "old.seq", "old.json.tmp123", "bin"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("1 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w, _ := newWriter(t, dir)
	if err := w.Write("w", "sidecar", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", info.Mode().Perm())
	}
	files, _ := os.ReadDir(dir)
	var names []string
	for _, f := range files {
		names = append(names, f.Name())
		info, _ := f.Info()
		if f.Name() != "bin" && info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", f.Name(), info.Mode().Perm())
		}
	}
	if want := []string{"bin", "w.json", "w.seq"}; !slices.Equal(names, want) {
		t.Errorf("files %v, want %v", names, want)
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"w1":                     "w1",
		"Ab.9_-z":                "Ab.9_-z",
		"a/b":                    "a_b",
		"../x":                   ".._x",
		"a b:c":                  "a_b_c",
		"é":                      "__",
		"":                       "",
		"7f3e-01aa/window:2\x00": "7f3e-01aa_window_2_",
	} {
		if got := FileName(in); got != want {
			t.Errorf("FileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWriteTiming(t *testing.T) {
	dir := t.TempDir()
	w, _ := newWriter(t, dir)
	pad := bytes.Repeat([]byte("x"), 64*1024)
	var took []time.Duration
	for i := range 20 {
		data := fmt.Appendf(nil, `{"n":%d,"s":%q}`, i, pad)
		start := time.Now()
		if err := w.Write("w", "sidecar", data); err != nil {
			t.Fatal(err)
		}
		took = append(took, time.Since(start))
	}
	slices.Sort(took)
	if median := took[len(took)/2]; median > 200*time.Millisecond {
		t.Errorf("median write of 64 KB took %v", median)
	}
}
