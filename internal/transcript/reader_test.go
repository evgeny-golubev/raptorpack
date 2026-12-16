package transcript

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func writeTranscript(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// replaceTranscript puts a new file in the place of the old one.
func replaceTranscript(t *testing.T, path, text string) {
	t.Helper()
	writeTranscript(t, path+".tmp", text)
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}

// titleParser's lines are {"t": …}, and the title gets every t so far.
type titleParser struct{}

func (titleParser) Record(s *State, line []byte) error {
	var r struct{ T string }
	if err := Decode(line, &r); err != nil {
		return err
	}
	s.Title += r.T
	return nil
}

func (titleParser) RecordAgent(a *Agent, line []byte, gate *Gate) error {
	var r struct{ T string }
	if err := Decode(line, &r); err != nil {
		return err
	}
	a.Answer += r.T
	a.Steps++
	gate.check(Decision{}, "Read", ToolInput{}, true)
	return nil
}

func titleLines(titles string) string {
	var b strings.Builder
	for _, title := range titles {
		fmt.Fprintf(&b, "{\"t\":\"%c\"}\n", title)
	}
	return b.String()
}

func newTestReader(t *testing.T, text string) (r *Reader, path string) {
	t.Helper()
	useParser(t, titleParser{})
	path = filepath.Join(t.TempDir(), "session.jsonl")
	writeTranscript(t, path, text)
	return NewReader(path, "test"), path
}

func readAll(t *testing.T, read func() (int64, error)) {
	t.Helper()
	for {
		left, err := read()
		if err != nil {
			t.Fatal(err)
		}
		if left == 0 {
			return
		}
	}
}

func TestReadOn(t *testing.T) {
	r, path := newTestReader(t, "")
	state := r.State
	text := ""
	for _, step := range []struct{ add, title string }{
		{"", ""},
		{titleLines("ab"), "ab"},
		{"", "ab"},
		{titleLines("c") + `{"t":"`, "abc"},
		{"\xc3", "abc"},
		{"\xb6\"}", "abc"},
		{"\n", "abcö"},
		{strings.Repeat(" ", 100) + titleLines("d"), "abcöd"},
	} {
		text += step.add
		writeTranscript(t, path, text)
		readAll(t, r.Read)
		equal(t, fmt.Sprintf("title after %q", step.add), r.State.Title, step.title)
	}
	equal(t, "the same state", r.State == state, true)
	equal(t, "lines", r.State.Seq, 5)
	equal(t, "broken", r.State.Broken, 0)
}

func TestReadChangedFile(t *testing.T) {
	long := titleLines("abcdefghijklmnop")
	for _, c := range []struct {
		name, old, text, title string
		again                  bool
	}{
		{"shorter", titleLines("abc"), titleLines("x"), "x", true},
		{"shorter with the same start", titleLines("abc"), titleLines("ab"), "ab", true},
		{"empty", titleLines("abc"), "", "", true},
		{"the same size", titleLines("abc"), titleLines("abx"), "abx", true},
		{"longer", titleLines("abc"), titleLines("xyzuv"), "xyzuv", true},
		{"longer than the bytes compared", long, titleLines("ABCDEFGHIJKLMNOPQ"), "ABCDEFGHIJKLMNOPQ", true},
		{"after half a line", titleLines("a") + `{"t":"b`, titleLines("xyz"), "xyz", true},
		{"unchanged", titleLines("abc"), titleLines("abc"), "abc", false},
		{"longer with the same start", titleLines("abc"), titleLines("abcd"), "abcd", false},
	} {
		for how, write := range map[string]func(*testing.T, string, string){"written": writeTranscript, "replaced": replaceTranscript} {
			t.Run(c.name+" "+how, func(t *testing.T) {
				r, path := newTestReader(t, c.old)
				readAll(t, r.Read)
				before := r.State
				title := before.Title

				write(t, path, c.text)
				readAll(t, r.Read)
				equal(t, "title", r.State.Title, c.title)
				again := c.again || how == "replaced"
				equal(t, "read again", r.State != before, again)
				equal(t, "parser", r.State.Parser, "test")
				if again {
					equal(t, "the old state", before.Title, title)
				}
			})
		}
	}
}

// The bytes before the old end are the same, and only an earlier line differs.
func TestReadReplacedFileWithTheSameEnd(t *testing.T) {
	r, path := newTestReader(t, titleLines("abcdefghijklmnop"))
	readAll(t, r.Read)
	replaceTranscript(t, path, titleLines("XbcdefghijklmnopQ"))
	readAll(t, r.Read)
	equal(t, "title", r.State.Title, "XbcdefghijklmnopQ")
}

func TestReadHugeLine(t *testing.T) {
	r, path := newTestReader(t, titleLines("a"))
	// A hole, so that the line is never written.
	if err := os.Truncate(path, 3*lineLimit); err != nil {
		t.Fatal(err)
	}
	readAll(t, r.Read)
	equal(t, "kept of the line", cap(r.file.partial), 0)
	equal(t, "lines", r.State.Seq, 2)
	equal(t, "broken", r.State.Broken, 1)

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err == nil {
		_, err = f.WriteString("end\n" + titleLines("b"))
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	readAll(t, r.Read)
	equal(t, "title", r.State.Title, "ab")
	equal(t, "lines after it", r.State.Seq, 3)
	equal(t, "broken after it", r.State.Broken, 1)

	// A prompt with several pictures is long, but not too long.
	writeTranscript(t, path, `{"x":"`+strings.Repeat("x", 20<<20)+`","t":"c"}`+"\n")
	readAll(t, r.Read)
	equal(t, "title of a long line", r.State.Title, "c")
}

func TestReadPipe(t *testing.T) {
	r, path := newTestReader(t, titleLines("a"))
	readAll(t, r.Read)
	err := os.Remove(path)
	if err == nil {
		err = syscall.Mkfifo(path, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{path, "/dev/zero", t.TempDir()} {
		r.file.path = path
		if _, err := r.Read(); err == nil {
			t.Errorf("read %s", path)
		}
	}
	equal(t, "title", r.State.Title, "a")
}

func TestReadMissingFile(t *testing.T) {
	r, path := newTestReader(t, titleLines("ab"))
	readAll(t, r.Read)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v", err)
	}
	equal(t, "title", r.State.Title, "ab")

	writeTranscript(t, path, titleLines("abc"))
	readAll(t, r.Read)
	equal(t, "title once it's back", r.State.Title, "abc")
}

func TestReadLargeFile(t *testing.T) {
	// One line is longer than a Read, and the others end anywhere in a chunk.
	line := `{"x":"` + strings.Repeat("x", 997) + `"}` + "\n"
	text := strings.Repeat(line, 1000) + `{"x":"` + strings.Repeat("y", readLimit+readChunk) + `","t":"z"}` + "\n" + strings.Repeat(line, 500)
	r, path := newTestReader(t, text)

	calls, want := 0, int64(len(text))
	for want > 0 {
		left, err := r.Read()
		if err != nil {
			t.Fatal(err)
		}
		calls++
		want = max(0, want-readLimit)
		equal(t, fmt.Sprintf("left after call %d", calls), left, want)
	}
	equal(t, "calls", calls, 3)
	equal(t, "lines", r.State.Seq, 1501)
	equal(t, "broken", r.State.Broken, 0)
	equal(t, "title", r.State.Title, "z")

	// Rewritten while it is still being read.
	r = NewReader(path, "test")
	if left, err := r.Read(); err != nil || left == 0 {
		t.Fatalf("got %d left, %v", left, err)
	}
	writeTranscript(t, path, titleLines("ab"))
	readAll(t, r.Read)
	equal(t, "title after a rewrite", r.State.Title, "ab")
}

func TestReadBrokenLines(t *testing.T) {
	r, path := newTestReader(t, "{\"t\":\nnope\n")
	equal(t, "before reading", r.State.Unreadable(), false)
	readAll(t, r.Read)
	equal(t, "nothing parsed", r.State.Unreadable(), true)

	writeTranscript(t, path, "{\"t\":\nnope\n"+titleLines("a")+"nope\n"+titleLines("b"))
	readAll(t, r.Read)
	equal(t, "title", r.State.Title, "ab")
	equal(t, "lines", r.State.Seq, 5)
	equal(t, "broken", r.State.Broken, 3)
	equal(t, "something parsed", r.State.Unreadable(), false)
}

func TestReadColourCodes(t *testing.T) {
	r, _ := newTestReader(t, `{"t":"\u001b[1;31mred\u001b[0m \u001b[?25lend"}`+"\n"+
		`{"t":" \\u001b[0m \\\u001b[0m"}`+"\n")
	readAll(t, r.Read)
	equal(t, "title", r.State.Title, `red end \u001b[0m \`)
	equal(t, "broken", r.State.Broken, 0)
}

func TestReadAgent(t *testing.T) {
	_, path := newTestReader(t, titleLines("ab")+`{"t":"c`)
	a, gate := NewAgent("kid", "test"), newGate()
	r := NewAgentReader(path, a)
	read := func() (int64, error) { return r.Read(&gate) }

	readAll(t, read)
	equal(t, "answer", a.Answer, "ab")
	equal(t, "checks", gate.Total, 2)
	writeTranscript(t, path, titleLines("abc")+"nope\n")
	readAll(t, read)
	equal(t, "answer read on", a.Answer, "abc")
	equal(t, "checks read on", gate.Total, 3)

	a.Type, a.Description, a.Teammate, a.Finished = "Explore", "Look", "kim", true
	a.Model, a.Start, a.Last = "m", 1, 2
	a.Calls["x"] = Tool{}
	for _, titles := range []string{"uvwxyz", "x"} {
		writeTranscript(t, path, titleLines(titles))
		readAll(t, read)
		got := fmt.Sprint(a.ID, a.Parser, a.Answer, a.Steps, a.Type, a.Description, a.Teammate, a.Finished, a.Model, a.Start, a.Last, len(a.Calls))
		want := fmt.Sprint("kid", "test", titles, len(titles), "Explore", "Look", "kim", true, "", int64(0), int64(0), 0)
		equal(t, "rewritten to "+titles, got, want)
	}
	equal(t, "the same agent", r.Agent == a, true)
}
