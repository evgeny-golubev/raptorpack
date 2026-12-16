package transcript

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"syscall"
)

const (
	readLimit = 1 << 20  // of one Read
	readChunk = 32 << 10 // in memory at once, beside an unfinished line
	lineLimit = 32 << 20 // of one line: a prompt can hold several pictures of some MB
	tailSize  = 64
)

// Reader follows a session's transcript.
type Reader struct {
	// State is a new one after the file was cut or rewritten. The one before
	// stays as it was.
	State *State
	file  lineReader
}

func NewReader(path, parser string) *Reader {
	return &Reader{State: NewState(parser), file: lineReader{path: path}}
}

// Read adds what is new in the file to State, up to 1 MiB, and returns how many
// bytes are left for the next call. After an error State is as far as it got.
func (r *Reader) Read() (left int64, err error) {
	return r.file.read(func() { r.State = NewState(r.State.Parser) }, r.line)
}

// Percent is how much of the file has been read, after a Read without an error.
func (r *Reader) Percent() int {
	return int(100 * r.file.offset / max(1, r.file.info.Size()))
}

func (r *Reader) line(line []byte) {
	r.State.record(stripColours(line))
}

// AgentReader follows a subagent's own transcript.
type AgentReader struct {
	Agent *Agent
	file  lineReader
}

func NewAgentReader(path string, a *Agent) *AgentReader {
	return &AgentReader{Agent: a, file: lineReader{path: path}}
}

// Read is Reader.Read for Agent, which starts again in place and keeps what
// isn't from the transcript. The permission checks go to gate, the session's.
func (r *AgentReader) Read(gate *Gate) (left int64, err error) {
	return r.file.read(r.restart, func(line []byte) { r.line(line, gate) })
}

func (r *AgentReader) restart() {
	a := r.Agent
	fresh := NewAgent(a.ID, a.Parser)
	fresh.Type, fresh.Description, fresh.Teammate, fresh.Finished = a.Type, a.Description, a.Teammate, a.Finished
	*a = *fresh
}

// line skips a broken line: an Agent has no count of them.
func (r *AgentReader) line(line []byte, gate *Gate) {
	_ = r.Agent.record(line, gate)
}

// Unreadable says that the transcript has lines and none is JSON.
func (s *State) Unreadable() bool {
	return s.Seq > 0 && s.Broken == s.Seq
}

// The first part keeps an escaped backslash whole: text that shows `\u001b` is no
// colour code, and cutting it would break the JSON.
var colourCode = regexp.MustCompile(`(\\\\)|\\u001b\[[0-9;?]*[A-Za-z]`)

func stripColours(line []byte) []byte {
	if !bytes.Contains(line, []byte(`\u001b`)) {
		return line
	}
	return colourCode.ReplaceAll(line, []byte("$1"))
}

// lineReader reads the lines that are new in a file since its last read.
type lineReader struct {
	path     string
	info     fs.FileInfo // of the file read so far
	offset   int64
	tail     []byte // the last bytes before offset
	partial  []byte // a line without its end yet
	skipping bool   // the rest of a line over lineLimit
}

// OpenFile opens only a regular file, for a path that an agent wrote: a named pipe
// or a device could block or never end.
func OpenFile(path string) (*os.File, fs.FileInfo, error) {
	// Without O_NONBLOCK, opening a named pipe would wait for its writer.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = &fs.PathError{Op: "open", Path: path, Err: errors.New("not a file")}
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// read calls line for each new complete line, and restart before them when the
// file is no longer the one read so far.
func (r *lineReader) read(restart func(), line func([]byte)) (left int64, err error) {
	f, info, err := OpenFile(r.path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	same, err := r.same(f, info)
	if err != nil {
		return 0, err
	}
	if !same {
		*r = lineReader{path: r.path}
		restart()
	}
	r.info = info

	size := info.Size()
	section := io.NewSectionReader(f, r.offset, min(size-r.offset, readLimit))
	chunk := make([]byte, min(section.Size(), readChunk))
	for len(chunk) > 0 {
		n, err := section.Read(chunk)
		r.offset += int64(n)
		r.tail = append(r.tail, chunk[max(0, n-tailSize):n]...)
		r.tail = bytes.Clone(r.tail[max(0, len(r.tail)-tailSize):])
		r.feed(chunk[:n], line)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return size - r.offset, err
		}
	}
	return size - r.offset, nil
}

// same says whether this is still the file read so far, with what was read last
// just before offset.
func (r *lineReader) same(f io.ReaderAt, info fs.FileInfo) (bool, error) {
	if r.info != nil && !os.SameFile(r.info, info) || info.Size() < r.offset {
		return false, nil
	}
	tail := make([]byte, len(r.tail))
	n, err := f.ReadAt(tail, r.offset-int64(len(tail)))
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return bytes.Equal(tail[:n], r.tail), nil
}

// feed passes an empty line, which counts as broken, for one over lineLimit.
func (r *lineReader) feed(chunk []byte, line func([]byte)) {
	for {
		head, rest, ended := bytes.Cut(chunk, []byte("\n"))
		if !r.skipping && len(r.partial)+len(head) > lineLimit {
			r.partial, r.skipping = nil, true
			line(nil)
		}
		if !r.skipping && (len(r.partial) > 0 || !ended) {
			r.partial = append(r.partial, head...)
			head = r.partial
		}
		if !ended {
			return
		}
		r.partial = nil
		if !r.skipping {
			line(head)
		}
		r.skipping = false
		chunk = rest
	}
}
