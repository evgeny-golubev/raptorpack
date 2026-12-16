package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

// host is what the adapters read from. Tests replace the functions.
type host struct {
	paths     paths.Paths
	processes func(context.Context, int) (map[int]Process, error)
	args      func(context.Context, int) (string, error)
}

// running tells whether a process is still the same run. When ps can't tell,
// it is.
func (h *host) running(ctx context.Context, id Identity) bool {
	all, err := h.processes(ctx, id.PID)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return false // ps found no such process
	}
	if err != nil {
		return true
	}
	p, ok := all[id.PID]
	return ok && (id.Started == 0 || p.Started == id.Started)
}

// envPath is the full path in an agent's environment variable, else fallback.
func envPath(name, fallback string) string {
	if path := os.Getenv(name); filepath.IsAbs(path) {
		return path
	}
	return fallback
}

const idChars = `[A-Za-z0-9][A-Za-z0-9_-]{0,127}`

var idPattern = regexp.MustCompile(`^` + idChars + `$`)

// validID tells whether an ID from an agent's files is safe as a file name and
// as an argument of a command.
func validID(id string) bool { return idPattern.MatchString(id) }

// fileInfo is of a regular file with a full path, also behind a link. A path
// from an agent's files could name a pipe, which would never end.
func fileInfo(path string) (fs.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%q isn't a full path", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, briefly(path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a file", filepath.Base(path))
	}
	return info, nil
}

// briefly names only the file of a full path, for an error that a narrow pane
// shows.
func briefly(path string, err error) error {
	if failed, ok := errors.AsType[*fs.PathError](err); ok {
		err = failed.Err
	}
	return fmt.Errorf("%s: %w", filepath.Base(path), err)
}

func openFile(path string) (*os.File, error) {
	if _, err := fileInfo(path); err != nil {
		return nil, err
	}
	f, _, err := transcript.OpenFile(path) // again a regular file: it can have changed since
	if err != nil {
		return nil, briefly(path, err)
	}
	return f, nil
}

// readJSON leaves out values of an unexpected type.
func readJSON(path string, v any) error {
	f, err := openFile(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err == nil {
		err = json.Unmarshal(data, v)
	}
	if _, wrongType := errors.AsType[*json.UnmarshalTypeError](err); err != nil && !wrongType {
		return briefly(path, err)
	}
	return nil
}

// tail is the last size bytes of a file, which may start within a line.
func tail(path string, size int64) ([]byte, error) {
	f, err := openFile(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, briefly(path, err)
	}
	text, err := io.ReadAll(io.NewSectionReader(f, max(0, end-size), size))
	if err != nil {
		return nil, briefly(path, err)
	}
	return text, nil
}

// cache keeps what was read for ttl. A failure isn't kept, so the next call
// tries again.
type cache[K comparable, V any] struct {
	ttl  time.Duration
	hits map[K]cached[V]
}

type cached[V any] struct {
	value V
	at    time.Time
}

func (c *cache[K, V]) get(key K, read func() (V, error)) (V, error) {
	maps.DeleteFunc(c.hits, func(_ K, hit cached[V]) bool { return time.Since(hit.at) >= c.ttl })
	if hit, ok := c.hits[key]; ok {
		return hit.value, nil
	}
	value, err := read()
	if err == nil {
		if c.hits == nil {
			c.hits = map[K]cached[V]{}
		}
		c.hits[key] = cached[V]{value, time.Now()}
	}
	return value, err
}

const (
	copiesKept = 30 * 24 * time.Hour
	pruneEvery = 24 * time.Hour
)

// copies is the folder for the messages of an agent that has them in a
// database, with one JSONL file per session.
type copies struct {
	folder string
	pruned time.Time
}

func (c *copies) path(id string) string { return filepath.Join(c.folder, id+".jsonl") }

// prepare makes the folder ready for a session's copy.
func (c *copies) prepare(id string) error {
	if !validID(id) {
		return fmt.Errorf("%q isn't a session's ID", id)
	}
	if err := os.MkdirAll(c.folder, 0o700); err != nil {
		return briefly(c.folder, err)
	}
	if time.Since(c.pruned) >= pruneEvery {
		c.pruned = time.Now()
		c.prune()
	}
	return nil
}

// add puts data at the end of the copy.
func (c *copies) add(id string, data []byte) error {
	if err := c.prepare(id); err != nil {
		return err
	}
	if err := appendFile(c.path(id), data); err != nil {
		return briefly(c.path(id), err)
	}
	return nil
}

// write makes data the whole copy. When it only adds to the copy, the file
// stays the same one, so that its reader can go on from where it was.
func (c *copies) write(id string, data []byte) error {
	if err := c.prepare(id); err != nil {
		return err
	}
	path := c.path(id)
	old, err := os.ReadFile(path)
	if err == nil && bytes.HasPrefix(data, old) {
		err = appendFile(path, data[len(old):])
	} else if err == nil || errors.Is(err, fs.ErrNotExist) {
		err = replaceFile(path, data)
	}
	if err != nil {
		return briefly(path, err)
	}
	return nil
}

// copyName is the name of a copy, or of one that a crash left half written.
var copyName = regexp.MustCompile(`^(?:` + idChars + `\.jsonl|\.` + idChars + `\.jsonl\.\d+\.tmp)$`)

// prune deletes old copies, and no file that somebody else put there.
func (c *copies) prune() {
	entries, _ := os.ReadDir(c.folder)
	for _, e := range entries {
		if !copyName.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > copiesKept {
			_ = os.Remove(filepath.Join(c.folder, e.Name()))
		}
	}
}

func appendFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func replaceFile(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = temp.Write(data)
	if err = errors.Join(err, temp.Close()); err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(temp.Name())
	}
	return err
}
