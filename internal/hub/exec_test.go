package hub

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// TestMain lets the test binary also play `raptorpack hub-exec`.
func TestMain(m *testing.M) {
	if os.Getenv("HUB_TEST_EXEC") == "" {
		os.Exit(m.Run())
	}
	run, err := ParseExec(os.Args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(run.Run(os.Stdin, os.Stdout, os.Stderr))
}

const execLabel = "Hub: claude · test"

// execRun is a run whose agent is a shell script in the folder work.
type execRun struct {
	Exec
	t    *testing.T
	work string
	cmd  *exec.Cmd
}

func newExecRun(t *testing.T, mode Mode, script string) *execRun {
	t.Helper()
	testenv.Isolate(t)
	t.Setenv("HUB_TEST_EXEC", "1")
	t.Setenv("OSC7577_TOKEN", "secret")
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "agent"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := &execRun{t: t, work: t.TempDir(), cmd: exec.Command(binary)}
	r.Exec = Exec{
		Dir: filepath.Join(t.TempDir(), "hub"), ID: "agent-1", Mode: mode, Folder: r.work, Label: execLabel,
		Argv: []string{"agent", "-x", "two words"},
	}
	return r
}

// start gives the run a process group of its own, which the test ends with it.
func (r *execRun) start() {
	r.t.Helper()
	r.cmd.Args = append(r.cmd.Args[:1], r.Args()...)
	if r.cmd.Stdout == nil {
		shown, err := os.Create(filepath.Join(r.work, "shown"))
		if err != nil {
			r.t.Fatal(err)
		}
		defer func() { _ = shown.Close() }()
		r.cmd.Stdout, r.cmd.Stderr = shown, shown
	}
	if r.cmd.SysProcAttr == nil {
		r.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := r.cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() {
		_ = syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
		_ = r.cmd.Wait()
	})
}

func (r *execRun) signal(s syscall.Signal) {
	r.t.Helper()
	if err := r.cmd.Process.Signal(s); err != nil {
		r.t.Fatal(err)
	}
}

// ends waits for the run and checks its exit code and its record.
func (r *execRun) ends(status string, code int) {
	r.t.Helper()
	ended := make(chan struct{})
	go func() {
		_ = r.cmd.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		r.t.Fatal("the run doesn't end")
	}
	if got := r.cmd.ProcessState.ExitCode(); got != code {
		r.t.Errorf("exit code %d, want %d", got, code)
	}
	r.recorded(status, code)
}

func (r *execRun) recorded(status string, code int) {
	r.t.Helper()
	record := r.read(r.path(".exit"))
	var gotStatus string
	var gotCode int
	var at int64
	if _, err := fmt.Sscanf(record, "%s %d %d\n", &gotStatus, &gotCode, &at); err != nil {
		r.t.Fatalf("the record is %q: %v", record, err)
	}
	if gotStatus != status || gotCode != code || time.Since(time.Unix(at, 0)).Abs() > time.Minute {
		r.t.Errorf("the record is %q, want %s %d", record, status, code)
	}
	if files, _ := filepath.Glob(filepath.Join(r.Dir, ".*")); len(files) > 0 {
		r.t.Errorf("left behind: %q", files)
	}
}

func (r *execRun) read(path string) string {
	r.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		r.t.Error(err)
	}
	return string(data)
}

func (r *execRun) saved(extension, want string) {
	r.t.Helper()
	if got := r.read(r.path(extension)); got != want {
		r.t.Errorf("%s has %q, want %q", extension, got, want)
	}
}

func (r *execRun) exists(name string) bool {
	info, err := os.Stat(filepath.Join(r.work, name))
	return err == nil && (info.IsDir() || info.Size() > 0)
}

// waitFor waits for a file that the agent writes.
func (r *execRun) waitFor(name string) string {
	r.t.Helper()
	testenv.Eventually(r.t, name, func() bool { return r.exists(name) })
	return strings.TrimSpace(r.read(filepath.Join(r.work, name)))
}

// reported checks the states that the terminal got, in their order.
func (r *execRun) reported(shown string, want ...string) {
	r.t.Helper()
	var got []string
	label := base64.StdEncoding.EncodeToString([]byte(execLabel))
	for _, m := range regexp.MustCompile(`\x1b\]7501;state=(\w+):id=hub:app=raptorpack:msg=([^\a]*)\a`).FindAllStringSubmatch(shown, -1) {
		got = append(got, m[1])
		if m[2] != label {
			r.t.Errorf("the label is %q", m[2])
		}
	}
	if !slices.Equal(got, want) {
		r.t.Errorf("reported %q, want %q", got, want)
	}
}

func (r *execRun) shown() string { return r.read(filepath.Join(r.work, "shown")) }

func (r *execRun) gone(pid string) {
	r.t.Helper()
	number, err := strconv.Atoi(pid)
	if err != nil {
		r.t.Fatal(err)
	}
	testenv.Eventually(r.t, "the end of "+pid, func() bool { return errors.Is(syscall.Kill(number, 0), syscall.ESRCH) })
}

func TestExecArgs(t *testing.T) {
	for _, e := range []Exec{
		{Dir: "/s", ID: "pi-1", Mode: Oneshot, Folder: "/w x", Limit: 90 * time.Second, Label: "-l", Stream: true, Argv: []string{"pi", "--", "-p", "a\nb"}},
		{Dir: "/s", ID: "pi-1", Mode: Partner, Folder: "/", Argv: []string{"pi", "--claude-stream", ""}},
	} {
		args := e.Args()
		if got, err := ParseExec(args[1:]); args[0] != "hub-exec" || err != nil || !reflect.DeepEqual(got, e) {
			t.Errorf("%q gives %+v, %v", args, got, err)
		}
	}
	if e, err := ParseExec(Exec{Dir: "/s", ID: "a", Folder: "/", Argv: []string{"pi"}}.Args()[1:]); err != nil || e.Mode != Oneshot {
		t.Errorf("without a mode: %+v, %v", e, err)
	}

	good := []string{"/s", "id", "oneshot", "/w", "0", "label", "--", "pi"}
	for _, c := range []struct {
		at   int
		arg  string
		want string
	}{
		{0, "s", "full paths"}, {1, "", "run's ID"}, {1, "../x", "run's ID"}, {1, "..", "run's ID"},
		{2, "", "unsupported mode"}, {3, "w", "full paths"}, {4, "-1", "seconds"}, {4, "1m", "seconds"},
		{6, "pi", "command is missing"}, {7, "", "command is missing"},
	} {
		args := slices.Clone(good)
		args[c.at] = c.arg
		if _, err := ParseExec(args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v", args, err)
		}
	}
	for n := range len(good) {
		if _, err := ParseExec(good[:n]); err == nil {
			t.Errorf("%q is taken", good[:n])
		}
	}
}

func TestExecOneshot(t *testing.T) {
	for _, c := range []struct {
		name, end string
		status    string
		code      int
		state     string
	}{
		{"done", "exit 0", "done", 0, "done"},
		{"failed", "exit 3", "failed", 3, "error"},
		{"killed", "kill -KILL $$", "failed", 137, "error"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newExecRun(t, Oneshot, `echo "${OSC7577_TOKEN-unset} $PPID $PWD $# $2" > seen
				echo "the answer"; echo "a warning" >&2; `+c.end)
			r.start()
			r.ends(c.status, c.code)
			if got, want := r.waitFor("seen"), fmt.Sprintf("unset %d %s 2 two words", r.cmd.Process.Pid, r.work); got != want {
				t.Errorf("the agent saw %q, want %q", got, want)
			}
			r.saved(".md", "the answer\n")
			r.saved(".err", "a warning\n")
			r.reported(r.shown(), "working", c.state)
			if !strings.Contains(r.shown(), "the answer\n") || !strings.Contains(r.shown(), "a warning\n") {
				t.Errorf("shown: %q", r.shown())
			}
		})
	}
}

func TestExecNotStarted(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*execRun) error
		code   int
		why    string
	}{
		{"no agent", func(r *execRun) error { r.Argv[0] = "nope"; return nil }, 127, `"nope"`},
		{"no folder", func(r *execRun) error { r.Folder += "/nope"; return nil }, 1, "no such file"},
		{"no place for the answer", func(r *execRun) error { return os.MkdirAll(r.path(".md"), 0o700) }, 1, "is a directory"},
	} {
		for _, mode := range []Mode{Oneshot, Partner} {
			if mode == Partner && c.name == "no place for the answer" {
				continue
			}
			t.Run(c.name+", "+string(mode), func(t *testing.T) {
				r := newExecRun(t, mode, "echo ran > ran")
				if err := c.change(r); err != nil {
					t.Fatal(err)
				}
				r.start()
				r.ends("failed", c.code)
				if text := r.read(r.path(".err")); !strings.Contains(text, c.why) || !strings.Contains(r.shown(), text) {
					t.Errorf("the reason is %q, shown: %q", text, r.shown())
				}
				if r.exists("ran") {
					t.Error("the agent ran")
				}
				if !strings.Contains(r.shown(), "state=error") {
					t.Errorf("no error reported: %q", r.shown())
				}
			})
		}
	}
}

func TestExecLimit(t *testing.T) {
	r := newExecRun(t, Oneshot, `echo "the answer"; /bin/sleep 60 & echo $! > child; wait`)
	r.Limit = time.Second
	r.start()
	r.ends("timeout", 124)
	r.gone(r.waitFor("child"))
	r.saved(".md", "the answer\n")
	r.reported(r.shown(), "working", "error")
}

func TestExecLimitOfStubbornAgent(t *testing.T) {
	r := newExecRun(t, Oneshot, `trap '' TERM; echo $$ > pid; while :; do /bin/sleep 0.1; done`)
	r.Limit = time.Second
	r.start()
	_ = r.cmd.Wait() // killed with its group
	r.recorded("timeout", 124)
	r.gone(r.waitFor("pid"))
	r.reported(r.shown(), "working", "error")
}

// What the agent left running ends with a run that ran out of time, also when it ignores
// the signal and has no output open.
func TestExecLimitOfStubbornLeftover(t *testing.T) {
	r := newExecRun(t, Oneshot, `(trap '' TERM; while :; do /bin/sleep 0.1; done) >/dev/null 2>&1 & echo $! > child; wait`)
	r.Limit = time.Second
	r.start()
	_ = r.cmd.Wait() // killed with its group
	r.recorded("timeout", 124)
	r.gone(r.waitFor("child"))
}

func TestExecNoLimitForInteractive(t *testing.T) {
	r := newExecRun(t, Interactive, `/bin/sleep 1.5`)
	r.Limit = time.Second
	r.start()
	r.ends("done", 0)
}

func TestExecStopped(t *testing.T) {
	for _, c := range []struct {
		mode Mode
		s    syscall.Signal
	}{
		{Oneshot, syscall.SIGHUP}, {Oneshot, syscall.SIGTERM}, {Oneshot, syscall.SIGINT}, {Oneshot, syscall.SIGQUIT},
		{Interactive, syscall.SIGHUP}, {Partner, syscall.SIGTERM},
	} {
		t.Run(fmt.Sprintf("%s, %s", c.mode, c.s), func(t *testing.T) {
			r := newExecRun(t, c.mode, `echo "so far"; echo $$ > pid; while :; do /bin/sleep 0.1; done`)
			r.start()
			pid := r.waitFor("pid")
			r.signal(c.s)
			r.ends("stopped", 128+int(c.s))
			r.gone(pid)
			if strings.Contains(r.shown(), "state=done") || strings.Contains(r.shown(), "state=error") {
				t.Errorf("an end was reported: %q", r.shown())
			}
		})
	}
}

func TestExecInteractive(t *testing.T) {
	r := newExecRun(t, Interactive, `echo $PPID > parent; while [ ! -e go ]; do /bin/sleep 0.05; done; echo "a reply"`)
	r.start()
	if parent := r.waitFor("parent"); parent != strconv.Itoa(r.cmd.Process.Pid) {
		t.Errorf("the agent's parent is %s", parent)
	}
	r.signal(syscall.SIGINT) // Ctrl-C is the agent's
	r.signal(syscall.SIGQUIT)
	if err := os.WriteFile(filepath.Join(r.work, "go"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.ends("done", 0)
	r.reported(r.shown(), "done")
	if files, _ := filepath.Glob(r.Dir + "/*"); len(files) != 1 {
		t.Errorf("the files are %q", files)
	}
}

func TestExecAgentIsFound(t *testing.T) {
	for _, mode := range []Mode{Oneshot, Interactive, Partner} {
		t.Run(string(mode), func(t *testing.T) {
			r := newExecRun(t, mode, "")
			if err := os.Symlink("/bin/sleep", filepath.Join(os.Getenv("PATH"), "claude")); err != nil {
				t.Fatal(err)
			}
			r.Argv = []string{"claude", "60"}
			r.start()
			pane := rex.Process{Foreground: &rex.Proc{PID: r.cmd.Process.Pid, Argv0: "raptorpack"}}
			testenv.Eventually(t, "the agent", func() bool {
				running, err := agent.Processes(t.Context(), 0)
				if err != nil {
					t.Fatal(err)
				}
				found, _ := agent.DetectHub(pane, running)
				return found.Kind == agent.Claude
			})
		})
	}
}

func TestExecFirstRecordStays(t *testing.T) {
	r := newExecRun(t, Oneshot, `echo "timeout 124 5" > "$RECORD"`)
	t.Setenv("RECORD", r.path(".exit"))
	r.start()
	_ = r.cmd.Wait()
	r.saved(".exit", "timeout 124 5\n")
	r.reported(r.shown(), "working")
}

func TestExecAnswerNotSaved(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream %t", stream), func(t *testing.T) {
			r := newExecRun(t, Oneshot, `echo x > started; while [ ! -e go ]; do /bin/sleep 0.05; done; echo "the answer"; echo more`)
			r.Stream = stream
			// Writing to a pipe that nobody reads fails.
			if err := errors.Join(os.MkdirAll(r.Dir, 0o700), syscall.Mkfifo(r.path(".md"), 0o600)); err != nil {
				t.Fatal(err)
			}
			reader, err := os.OpenFile(r.path(".md"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
			if err != nil {
				t.Fatal(err)
			}
			r.start()
			r.waitFor("started")
			if err := errors.Join(reader.Close(), os.WriteFile(filepath.Join(r.work, "go"), []byte("x"), 0o600)); err != nil {
				t.Fatal(err)
			}
			r.ends("failed", 1)
			r.reported(r.shown(), "working", "error")
			if !strings.Contains(r.shown(), "the answer\nmore\n") || !strings.Contains(r.read(r.path(".err")), "the answer wasn't saved") {
				t.Errorf("shown: %q, errors: %q", r.shown(), r.read(r.path(".err")))
			}
		})
	}
}

func TestExecStream(t *testing.T) {
	const events = `echo '{"type":"assistant","message":{"content":[{"type":"text","text":"Looking."}]}}'
		echo '{"type":"result","result":"Done."}'; echo "a warning" >&2; `
	r := newExecRun(t, Oneshot, events)
	r.Stream = true
	r.start()
	r.ends("done", 0)
	r.saved(".md", "Done.\n")
	r.saved(".err", "a warning\n")
	if shown := r.shown(); !strings.Contains(shown, "Looking.\n") || !strings.Contains(shown, "Done.\n") || strings.Contains(shown, "{") {
		t.Errorf("shown: %q", shown)
	}

	r = newExecRun(t, Oneshot, events+"exit 3")
	r.Stream = true
	r.start()
	r.ends("failed", 3)
	r.saved(".md", "Done.\n")
}

func TestExecClosedTerminal(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream %t", stream), func(t *testing.T) {
			r := newExecRun(t, Oneshot, `echo "the answer"; echo "a warning" >&2; echo more`)
			r.Stream = stream
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = writer.Close() }()
			_ = reader.Close()
			r.cmd.Stdout, r.cmd.Stderr = writer, writer
			r.start()
			r.ends("done", 0)
			r.saved(".md", "the answer\nmore\n")
			r.saved(".err", "a warning\n")
		})
	}
}

// What the agent left running holds its output open.
func TestExecLeftover(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream %t", stream), func(t *testing.T) {
			r := newExecRun(t, Oneshot, `echo "the answer"; /bin/sleep 60 &`)
			r.Stream = stream
			r.start()
			r.ends("done", 0)
			r.saved(".md", "the answer\n")
		})
	}
}

// execTerminal runs r in a terminal of its own, and returns the side that Rex has.
// Read it when the run has to end before the pane closes: macOS lets the last
// process of a terminal exit only once its output was read.
func execTerminal(r *execRun) *os.File {
	r.t.Helper()
	pane, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = pane.Close() })
	var name [128]byte
	for _, call := range []struct{ request, argument uintptr }{
		{unix.TIOCPTYGRANT, 0}, {unix.TIOCPTYUNLK, 0}, {unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name))},
	} {
		if _, _, failed := syscall.Syscall(syscall.SYS_IOCTL, pane.Fd(), call.request, call.argument); failed != 0 {
			r.t.Fatal(failed)
		}
	}
	terminal, err := os.OpenFile(unix.ByteSliceToString(name[:]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = terminal.Close() }()
	r.cmd.Stdin, r.cmd.Stdout, r.cmd.Stderr = terminal, terminal, terminal
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	r.start()
	return pane
}

func (r *execRun) types(pane *os.File, text string) {
	r.t.Helper()
	if _, err := pane.WriteString(text); err != nil {
		r.t.Fatal(err)
	}
}

// A full-screen agent needs the terminal itself, and has to be in its foreground.
func TestExecTerminal(t *testing.T) {
	for _, mode := range []Mode{Interactive, Partner} {
		t.Run(string(mode), func(t *testing.T) {
			r := newExecRun(t, mode, `
				[ -t 0 ] && [ -t 1 ] && [ -t 2 ] && echo yes > terminal
				/bin/ps -o pgid=,tpgid= -p $$ > groups
				trap '/bin/stty size > size' WINCH
				trap 'echo x > interrupted' INT
				echo x > ready
				while [ ! -e size ] || [ ! -e interrupted ]; do /bin/sleep 0.05; done
				kill -STOP $$
				read line
				echo "$line" > typed
				exit 4`)
			pane := execTerminal(r)
			go func() { _, _ = io.Copy(io.Discard, pane) }()
			r.waitFor("ready")
			r.waitFor("terminal")
			group := strconv.Itoa(r.cmd.Process.Pid)
			if got := strings.Fields(r.waitFor("groups")); !slices.Equal(got, []string{group, group}) {
				t.Errorf("the agent's group and the foreground one are %q, want %s", got, group)
			}
			if err := unix.IoctlSetWinsize(int(pane.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 33, Col: 111}); err != nil {
				t.Fatal(err)
			}
			if size := r.waitFor("size"); size != "33 111" {
				t.Errorf("the size is %q", size)
			}
			r.types(pane, "\x03")
			r.waitFor("interrupted")
			r.types(pane, "\x1ahello\n") // Ctrl-Z, and then it stops itself
			if line := r.waitFor("typed"); line != "hello" {
				t.Errorf("typed: %q", line)
			}
			r.ends("failed", 4)
		})
	}
}

func TestExecTerminalCtrlC(t *testing.T) {
	r := newExecRun(t, Oneshot, `echo $$ > pid; while :; do /bin/sleep 0.1; done`)
	pane := execTerminal(r)
	go func() { _, _ = io.Copy(io.Discard, pane) }()
	pid := r.waitFor("pid")
	r.types(pane, "\x03")
	r.ends("stopped", 130)
	r.gone(pid)
}

func TestExecTerminalCloses(t *testing.T) {
	for _, mode := range []Mode{Oneshot, Partner} {
		t.Run(string(mode), func(t *testing.T) {
			r := newExecRun(t, mode, `echo "so far"; echo $$ > pid; while :; do /bin/sleep 0.1; done`)
			pane := execTerminal(r)
			pid := r.waitFor("pid")
			if err := pane.Close(); err != nil {
				t.Fatal(err)
			}
			r.ends("stopped", 129)
			r.gone(pid)
			if mode == Oneshot {
				r.saved(".md", "so far\n")
			}
		})
	}
}

// The agent's input ends with the terminal, so it can end before we are told.
func TestExecTerminalClosesForAgentFirst(t *testing.T) {
	r := newExecRun(t, Partner, `trap '' HUP; echo x > ready; while read line; do :; done; exit 0`)
	pane := execTerminal(r)
	r.waitFor("ready")
	if err := pane.Close(); err != nil {
		t.Fatal(err)
	}
	r.ends("stopped", 129)
}
