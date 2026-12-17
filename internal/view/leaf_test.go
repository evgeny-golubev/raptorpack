package view

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	asks   = "Don't ask again"
	pauses = "Press any key"
	brews  = "brew [install] [deepanshumishraa/tap/leaf]\n"
)

// person has a terminal, and types a key once a text was written to it.
type person struct {
	text               strings.Builder
	terminal, keyboard *os.File
	keys               map[string]string // by the text
}

func newPerson(t *testing.T, keys map[string]string) *person {
	t.Helper()
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keyboard.Close() })
	var name [128]byte
	for _, call := range []struct{ request, argument uintptr }{
		{unix.TIOCPTYGRANT, 0}, {unix.TIOCPTYUNLK, 0}, {unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name))},
	} {
		if _, _, failed := syscall.Syscall(syscall.SYS_IOCTL, keyboard.Fd(), call.request, call.argument); failed != 0 {
			t.Fatal(failed)
		}
	}
	terminal, err := os.OpenFile(unix.ByteSliceToString(name[:]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	return &person{terminal: terminal, keyboard: keyboard, keys: keys}
}

func (p *person) Write(data []byte) (int, error) {
	for text, key := range p.keys {
		if strings.Contains(string(data), text) {
			_, _ = p.keyboard.WriteString(key)
		}
	}
	return p.text.Write(data)
}

// stubDaemon answers as the daemon does, and notes the calls.
func stubDaemon(ask bool, calls *[]string) func(context.Context, string, any, any) error {
	return func(_ context.Context, method string, params, result any) error {
		*calls = append(*calls, strings.TrimSuffix(fmt.Sprint(method, " ", params), " <nil>"))
		if offer, ok := result.(*wire.LeafOffer); ok {
			offer.Ask = ask
		}
		return nil
	}
}

// stubBrew installs a leaf that prints how it's called.
func stubBrew(t *testing.T) {
	t.Helper()
	leaf := filepath.Join(os.Getenv("PATH"), "leaf")
	stub(t, "brew", `printf '#!/bin/sh\necho leaf "$1"\n' >'`+leaf+`' && /bin/chmod 700 '`+leaf+`'`)
}

func TestOfferLeaf(t *testing.T) {
	const (
		bat   = "bat [--paging=always] [--style=numbers] [--color=always] [--pager=less -cR~] [--] [FILE]\n"
		offer = wire.MethodLeafOffer
		never = wire.MethodLeafNever
	)
	for _, c := range []struct {
		name, file string
		line       int
		programs   string // "brew+" installs leaf
		earlier    bool   // "Don't ask again", or asked in this tab
		key        string
		question   bool
		calls      string
		want       string // after the question
	}{
		{"install", "a.md", 0, "brew+ bat less", false, "i", true, offer + "|" + never + " {false}", "\n" + brews + "leaf open\n"},
		{"install fails", "a.md", 0, "brew! bat less", false, "i", true, offer + "|" + never + " {false}",
			"\n" + brews + "\n  leaf wasn't installed: exit status 3. Press any key to go on.\n" + bat},
		{"install without leaf", "a.md", 0, "brew bat less", false, "i", true, offer + "|" + never + " {false}",
			"\n" + brews + "\n  leaf wasn't installed: it isn't there after the installation. Press any key to go on.\n" + bat},
		{"not now", "a.md", 0, "brew+ bat less", false, "n", true, offer, bat},
		{"Enter", "a.md", 0, "brew+ bat less", false, "\r", true, offer, bat},
		{"Ctrl+C", "a.md", 0, "brew+ bat less", false, "\x03", true, offer, bat},
		{"an arrow key", "a.md", 0, "brew+ bat less", false, "\x1b[A", true, offer, bat},
		{"never", "a.md", 0, "brew+ bat less", false, "d", true, offer + "|" + never + " {true}", bat},
		{"asked earlier", "a.md", 0, "brew+ bat less", true, "i", false, offer, bat},
		{"no Homebrew", "a.md", 0, "bat less", false, "i", false, "", bat},
		{"has leaf", "a.md", 0, "brew+ leaf bat less", false, "i", false, "", "leaf [open] [FILE]\n"},
		{"code", "a.go", 0, "brew+ bat less", false, "i", false, "", bat},
		{"a line", "a.md", 7, "brew+ bat less", false, "i", false, "",
			"bat [--paging=always] [--style=numbers] [--color=always] [--highlight-line=7] [--pager=less -cR~ +7g] [--] [FILE]\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			testenv.Isolate(t)
			file := filepath.Join(t.TempDir(), c.file)
			write(t, file, "# a", 0o600)
			others, installs := strings.CutPrefix(c.programs, "brew+ ")
			programs(t, others, "")
			if installs {
				stubBrew(t)
			}
			p := newPerson(t, map[string]string{asks: c.key, pauses: " "})
			var calls []string
			s := Screen{In: p.terminal, Out: p, Err: p, Daemon: stubDaemon(!c.earlier, &calls)}
			if err := File(t.Context(), s, file, c.line); err != nil {
				t.Error(err)
			}
			got := strings.ReplaceAll(p.text.String(), file, "FILE")
			if c.question {
				c.want = leafQuestion + "\n  Without an answer, it opens without leaf in 30 seconds.\n" + c.want
			}
			if got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
			if got := strings.Join(calls, "|"); got != c.calls {
				t.Errorf("calls %q, want %q", got, c.calls)
			}
		})
	}
}

func TestOfferLeafForADiff(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"hunks", change, "leaf diff\n"},
		{"nothing for leaf", noHunk, noHunk},
	} {
		testenv.Isolate(t)
		programs(t, "less", "")
		stubBrew(t)
		patch := filepath.Join(t.TempDir(), "patch")
		write(t, patch, c.text, 0o600)
		p := newPerson(t, map[string]string{asks: "i"})
		var calls []string
		s := Screen{In: p.terminal, Out: p, Err: p, Daemon: stubDaemon(true, &calls)}
		if err := (Diff{Mode: "patch", Path: patch}).Show(t.Context(), s); err != nil {
			t.Error(err)
		}
		if asked := len(calls) > 0; asked != (c.text == change) || !strings.HasSuffix(p.text.String(), c.want) {
			t.Errorf("%s: calls %q, shown %q", c.name, calls, p.text.String())
		}
	}
}

func TestOfferLeafWithoutDaemon(t *testing.T) {
	testenv.Isolate(t)
	stubBrew(t)
	p := newPerson(t, map[string]string{asks: "i"})
	s := Screen{In: p.terminal, Out: p, Err: p}
	s.offerLeaf(t.Context())
	s.Daemon = func(context.Context, string, any, any) error { return wire.ErrNotRunning }
	if s.offerLeaf(t.Context()); p.text.String() != "" {
		t.Errorf("shown %q", p.text.String())
	}
}

func TestKey(t *testing.T) {
	p := newPerson(t, map[string]string{"now": "b"})
	mode := func() unix.Termios {
		t.Helper()
		now, err := unix.IoctlGetTermios(int(p.terminal.Fd()), unix.TIOCGETA)
		if err != nil {
			t.Fatal(err)
		}
		return *now
	}
	before := mode()
	s := Screen{In: p.terminal, Out: p}
	if _, err := p.keyboard.WriteString("a"); err != nil {
		t.Fatal(err)
	}
	if got := s.key(t.Context(), time.Minute, "now"); got != 'b' {
		t.Errorf("got %q, which was typed before the question", got)
	}
	if got := s.key(t.Context(), time.Millisecond, "nobody"); got != 0 {
		t.Errorf("got %q from nobody", got)
	}
	if mode() != before {
		t.Error("the terminal isn't as before")
	}
	if got := (Screen{In: strings.NewReader("a"), Out: p}).key(t.Context(), time.Minute, ""); got != 0 {
		t.Errorf("got %q without a terminal", got)
	}
}

func TestSizeOfATerminal(t *testing.T) {
	p := newPerson(t, nil)
	if err := unix.IoctlSetWinsize(int(p.keyboard.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 30, Col: 100}); err != nil {
		t.Fatal(err)
	}
	if got := (Screen{Out: p.terminal}).now(); got != (size{rows: 30, cols: 100}) {
		t.Errorf("got %+v", got)
	}
	if got := (Screen{Out: p}).now(); got != (size{}) {
		t.Errorf("without a terminal: %+v", got)
	}
}

func TestFloatClosesWhileItAsks(t *testing.T) {
	testenv.Isolate(t)
	programs(t, "brew bat less", "")
	file := filepath.Join(t.TempDir(), "a.md")
	write(t, file, "# a", 0o600)
	p := newPerson(t, nil)
	out := &signalled{when: asks, does: func() { _ = syscall.Kill(os.Getpid(), syscall.SIGHUP) }}
	var calls []string
	s := Screen{In: p.terminal, Out: out, Daemon: stubDaemon(true, &calls)}
	if err := File(t.Context(), s, file, 0); err != nil || len(calls) != 1 || strings.Contains(out.text.String(), "bat [") {
		t.Errorf("%v, calls %q, shown %q", err, calls, out.text.String())
	}
}

func TestInstallLeaf(t *testing.T) {
	for _, c := range []struct{ name, programs, key, calls, want string }{
		{"installed already", "leaf less", "i", "", "\n  leaf is installed already.\n"},
		{"no Homebrew", "less", "i", "", "\n  Homebrew isn't installed. https://leaf.dipxsy.app has other ways to install leaf.\n"},
		{"install", "brew+ less", "i", wire.MethodLeafNever + " {false}",
			"\n  leaf is installed. Diffs, Markdown, pictures and documents open in it from now on.\n"},
		{"install fails", "brew! less", "i", wire.MethodLeafNever + " {false}", "exit status 3. Press any key to go on.\n"},
		{"not now", "brew+ less", "n", "", asks + "\n"},
		{"never", "brew+ less", "d", wire.MethodLeafNever + " {true}", asks + "\n"},
	} {
		testenv.Isolate(t)
		others, installs := strings.CutPrefix(c.programs, "brew+ ")
		programs(t, others, "")
		if installs {
			stubBrew(t)
		}
		p := newPerson(t, map[string]string{asks: c.key, pauses: " "})
		var calls []string
		err := InstallLeaf(t.Context(), Screen{In: p.terminal, Out: p, Err: p, Daemon: stubDaemon(false, &calls)})
		if err != nil || strings.Join(calls, "|") != c.calls || !strings.HasSuffix(p.text.String(), c.want) {
			t.Errorf("%s: %v, calls %q, shown %q", c.name, err, calls, p.text.String())
		}
	}

	testenv.Isolate(t)
	stubBrew(t)
	programs(t, "less", "")
	p := newPerson(t, map[string]string{asks: "d"})
	s := Screen{In: p.terminal, Out: p, Daemon: func(context.Context, string, any, any) error { return wire.ErrNotRunning }}
	if err := InstallLeaf(t.Context(), s); !errors.Is(err, wire.ErrNotRunning) {
		t.Errorf("an answer that nobody saved: %v", err)
	}
	s.Daemon = nil
	if err := InstallLeaf(t.Context(), s); !errors.Is(err, wire.ErrNotRunning) {
		t.Errorf("without a daemon: %v", err)
	}
	p.keys = map[string]string{asks: "i"}
	if err := InstallLeaf(t.Context(), s); err != nil || !find("leaf") {
		t.Errorf("installed without a daemon: %v, %q", err, p.text.String())
	}
}
