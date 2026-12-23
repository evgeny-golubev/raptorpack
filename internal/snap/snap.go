// Package snap writes the snapshot files that the Lua blocks read.
package snap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Schema = 1

type Envelope struct {
	Schema    int             `json:"schema"`
	Kind      string          `json:"kind"`
	Seq       int64           `json:"seq"`
	Heartbeat int64           `json:"heartbeat"`
	RexLink   bool            `json:"rex_link"`
	Data      json.RawMessage `json:"data"`
}

type entry struct {
	kind string
	data []byte
	link bool
	seq  int64
}

// Writer keeps <name>.json and <name>.seq up to date in one folder.
type Writer struct {
	dir string
	now func() time.Time

	mu      sync.Mutex
	seq     int64
	link    bool
	entries map[string]*entry
}

// New wipes the snapshots an earlier daemon left, but keeps counting from
// its seq, so a reader never sees a seq go back.
func New(dir string, now func() time.Time) (*Writer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	last, err := wipe(dir)
	if err != nil {
		return nil, err
	}
	return &Writer{
		dir:     dir,
		now:     now,
		seq:     max(last, now().UnixMilli()-1),
		link:    true,
		entries: map[string]*entry{},
	}, nil
}

func wipe(dir string) (int64, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var last int64
	for _, f := range files {
		name := f.Name()
		path := filepath.Join(dir, name)
		switch {
		case strings.HasSuffix(name, ".seq"):
			if seq, ok := readSeq(path); ok {
				last = max(last, seq)
			}
		case strings.HasSuffix(name, ".json"), strings.Contains(name, ".tmp"):
		default:
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	return last, nil
}

func readSeq(path string) (int64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	seq, err := strconv.ParseInt(first, 10, 64)
	return seq, err == nil
}

// Write skips the files when nothing changed since the last write of name.
func (w *Writer) Write(name, kind string, data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e := w.entries[name]; e != nil && e.kind == kind && e.link == w.link && bytes.Equal(e.data, data) {
		return nil
	}
	return w.write(name, &entry{kind: kind, data: bytes.Clone(data)})
}

func (w *Writer) write(name string, e *entry) error {
	w.seq++
	e.seq, e.link = w.seq, w.link
	hb := w.now().UnixMilli()
	b, err := json.Marshal(Envelope{
		Schema: Schema, Kind: e.kind, Seq: e.seq, Heartbeat: hb, RexLink: e.link, Data: e.data,
	})
	if err != nil {
		return err
	}
	if err := w.put(name+".json", b); err != nil {
		return err
	}
	w.entries[name] = e
	return w.putSeq(name, e.seq, hb)
}

func (w *Writer) putSeq(name string, seq, hb int64) error {
	return w.put(name+".seq", fmt.Appendf(nil, "%d %d\n", seq, hb))
}

func (w *Writer) put(file string, b []byte) error {
	f, err := os.CreateTemp(w.dir, file+".tmp*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o600)
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(w.dir, file))
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

func (w *Writer) Remove(name string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.entries, name)
	var errs []error
	for _, file := range []string{name + ".json", name + ".seq"} {
		if err := os.Remove(filepath.Join(w.dir, file)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// SetLink rewrites every snapshot with a new seq when the Rex link changes.
func (w *Writer) SetLink(up bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.link == up {
		return nil
	}
	w.link = up
	var errs []error
	for name, e := range w.entries {
		next := *e
		errs = append(errs, w.write(name, &next))
	}
	return errors.Join(errs...)
}

// Run rewrites the heartbeat in every .seq file each second until ctx ends.
func (w *Writer) Run(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_ = w.beat()
		}
	}
}

func (w *Writer) beat() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	hb := w.now().UnixMilli()
	var errs []error
	for name, e := range w.entries {
		errs = append(errs, w.putSeq(name, e.seq, hb))
	}
	return errors.Join(errs...)
}

// FileName must match file_name in lua/raptorpack/snap.lua.
func FileName(window string) string {
	b := []byte(window)
	for i, c := range b {
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
		if !ok {
			b[i] = '_'
		}
	}
	return string(b)
}
