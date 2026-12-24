package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// The test binary is also the daemon that startProcess starts.
func TestMain(m *testing.M) {
	if version := os.Getenv("DAEMON_TEST_VERSION"); version != "" {
		time.AfterFunc(20*time.Second, func() { os.Exit(3) })
		p, err := paths.New()
		if err == nil {
			err = Run(context.Background(), p, version, false)
		}
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func isolate(t *testing.T) paths.Paths {
	t.Helper()
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

var eventually = testenv.Eventually

func result[T any](t *testing.T, what string, from <-chan T) T {
	t.Helper()
	select {
	case got := <-from:
		return got
	case <-time.After(10 * time.Second):
		t.Fatalf("not in time: %s", what)
		panic("unreachable")
	}
}

// start runs a daemon in this process and gives what Run returns.
func start(t *testing.T, p paths.Paths, version string, replace bool) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended, done := make(chan error, 1), make(chan struct{})
	go func() {
		ended <- Run(ctx, p, version, replace)
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "daemon "+version, func() bool { return runningVersion(p) == version })
	return ended
}

func runningVersion(p paths.Paths) string {
	c, err := wire.Dial(context.Background(), p.Socket(), wire.Hello{})
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.DaemonVersion()
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func readLog(t *testing.T, p paths.Paths) string {
	t.Helper()
	data, err := os.ReadFile(p.Log())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSecondDaemonLeavesTheFirstAlone(t *testing.T) {
	p := isolate(t)
	if err := os.MkdirAll(p.State, 0o755); err != nil {
		t.Fatal(err)
	}
	start(t, p, "1", false)
	if folder, socket := mode(t, p.State), mode(t, p.Socket()); folder != 0o700 || socket != 0o600 {
		t.Errorf("folder %o, socket %o", folder, socket)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(p.SnapBin()); err != nil || string(got) != binary {
		t.Errorf("snap/bin has %q, %v", got, err)
	}
	if err := Run(testContext(t), p, "2", false); err != nil {
		t.Errorf("the second daemon: %v", err)
	}
	if got := runningVersion(p); got != "1" {
		t.Errorf("version %q runs", got)
	}
}

func TestProcesses(t *testing.T) {
	p := isolate(t)
	t.Setenv("DAEMON_TEST_VERSION", "1")
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type exit struct {
		cmd *exec.Cmd
		err error
	}
	exits := make(chan exit, 2)
	var both []*exec.Cmd
	for range 2 {
		cmd := exec.Command(bin)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		both = append(both, cmd)
		go func() { exits <- exit{cmd, cmd.Wait()} }()
	}
	loser := result(t, "the second daemon's end", exits)
	if loser.err != nil {
		t.Errorf("the second daemon: %v", loser.err)
	}
	if got := runningVersion(p); got != "1" {
		t.Errorf("version %q runs", got)
	}

	winner := both[0]
	if winner == loser.cmd {
		winner = both[1]
	}
	if err := winner.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if got := result(t, "the end after TERM", exits); got.err != nil {
		t.Errorf("after TERM: %v", got.err)
	}
	if _, err := os.Lstat(p.Socket()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the socket after TERM: %v", err)
	}
	if log := readLog(t, p); !strings.Contains(log, "msg=stopped") {
		t.Errorf("log: %s", log)
	}
}

func TestReplaceAndStop(t *testing.T) {
	p := isolate(t)
	first := start(t, p, "1", false)
	second := start(t, p, "2", true)
	if err := result(t, "the first daemon's end", first); err != nil {
		t.Errorf("the first daemon: %v", err)
	}
	if ran, err := Stop(testContext(t), p); err != nil || !ran {
		t.Fatalf("Stop: %v, %v", ran, err)
	}
	if err := result(t, "the second daemon's end", second); err != nil {
		t.Errorf("the second daemon: %v", err)
	}
	if _, err := os.Lstat(p.Socket()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the socket after the stop: %v", err)
	}
	start(t, p, "3", true)
}

func TestStopWithoutDaemon(t *testing.T) {
	p := isolate(t)
	if ran, err := Stop(testContext(t), p); err != nil || ran {
		t.Errorf("Stop: %v, %v", ran, err)
	}
	if _, err := os.Lstat(p.State); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the stop made a state folder: %v", err)
	}
	if err := os.MkdirAll(p.State, 0o700); err != nil {
		t.Fatal(err)
	}
	if ran, err := Stop(testContext(t), p); err != nil || ran {
		t.Errorf("Stop: %v, %v", ran, err)
	}
	if _, err := os.Lstat(p.Lock()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the stop made a lock file: %v", err)
	}
}

// A daemon that starts meanwhile waits for the lock.
func TestStopAndHold(t *testing.T) {
	p := isolate(t)
	lock, ran, err := StopAndHold(testContext(t), p)
	if err != nil || ran {
		t.Fatalf("without a daemon: %v, %v", ran, err)
	}
	if _, err := tryLock(p.Lock()); !errors.Is(err, errRunning) {
		t.Errorf("the lock isn't held: %v", err)
	}
	ended := make(chan error, 1)
	go func() { ended <- Run(testContext(t), p, "1", false) }()
	time.Sleep(10 * lockPoll)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "daemon 1", func() bool { return runningVersion(p) == "1" })

	lock, ran, err = StopAndHold(testContext(t), p)
	if err != nil || !ran {
		t.Fatalf("with a daemon: %v, %v", ran, err)
	}
	if err := result(t, "the daemon's end", ended); err != nil {
		t.Errorf("the daemon: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
}

// stopForUninstall lets the next daemon start at once.
func stopForUninstall(ctx context.Context, p paths.Paths) error {
	unlock, err := StopForUninstall(ctx, p)
	if err == nil {
		unlock()
	}
	return err
}

func TestStopForUninstallHolds(t *testing.T) {
	p := isolate(t)
	unlock, err := StopForUninstall(testContext(t), p)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	if _, err := os.Lstat(p.State); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the stop made a state folder: %v", err)
	}

	start(t, p, "1", false)
	if unlock, err = StopForUninstall(testContext(t), p); err != nil {
		t.Fatal(err)
	}
	if _, err := tryLock(p.Lock()); !errors.Is(err, errRunning) {
		t.Errorf("the lock isn't held: %v", err)
	}
	unlock()
	start(t, p, "2", false)
}

// One that has the lock and doesn't listen yet is starting: Stop waits for it.
func TestStopWhileStarting(t *testing.T) {
	p := isolate(t)
	if err := os.MkdirAll(p.State, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := tryLock(p.Lock())
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(5*lockPoll, func() { _ = lock.Close() })
	if ran, err := Stop(testContext(t), p); err != nil || !ran {
		t.Errorf("Stop: %v, %v", ran, err)
	}
}

func stopped(t *testing.T, p paths.Paths) error {
	t.Helper()
	_, err := Stop(testContext(t), p)
	return err
}

func TestStopInASandbox(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may do everything")
	}
	p := isolate(t)
	start(t, p, "1", false)
	if err := os.Chmod(p.Socket(), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := Stop(testContext(t), p); !errors.Is(err, wire.ErrSandboxed) {
		t.Errorf("got %v", err)
	}
	if err := os.Chmod(p.Socket(), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := runningVersion(p); got != "1" {
		t.Errorf("version %q runs", got)
	}
}

func TestOnlyASocketIsReplaced(t *testing.T) {
	p := isolate(t)
	if err := os.MkdirAll(p.State, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Socket(), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Run(testContext(t), p, "1", false); err == nil {
		t.Error("no error")
	}
	if data, err := os.ReadFile(p.Socket()); err != nil || string(data) != "mine" {
		t.Errorf("the file is now %q, %v", data, err)
	}
}

func TestStaleSocket(t *testing.T) {
	p := isolate(t)
	if err := os.MkdirAll(p.State, 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: p.Socket()})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	_ = listener.Close()

	// While another one has the lock, the socket isn't ours to remove.
	lock, err := tryLock(p.Lock())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := Run(ctx, p, "1", false); err != nil {
		t.Errorf("with the lock held: %v", err)
	}
	if _, err := os.Lstat(p.Socket()); err != nil {
		t.Errorf("with the lock held: %v", err)
	}
	_ = lock.Close()
	start(t, p, "1", false)
}

func TestStateFolderOfOthers(t *testing.T) {
	p := isolate(t)
	if err := os.Symlink(t.TempDir(), p.State); err != nil {
		t.Fatal(err)
	}
	if err := Run(testContext(t), p, "1", false); err == nil || !strings.Contains(err.Error(), "not a link") {
		t.Errorf("a link: %v", err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root owns /usr")
	}
	if err := secureFolder("/usr"); err == nil || !strings.Contains(err.Error(), "another user") {
		t.Errorf("another user's: %v", err)
	}
}

func TestSettings(t *testing.T) {
	for settings, want := range map[string]struct{ started, broken bool }{
		"[log]\nlevel = \"warn\"\n": {false, false},
		"oops":                      {true, true},
	} {
		t.Run(settings, func(t *testing.T) {
			p := isolate(t)
			if err := os.MkdirAll(p.Config, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p.Settings(), []byte(settings), 0o600); err != nil {
				t.Fatal(err)
			}
			start(t, p, "1", false)
			log := readLog(t, p)
			if strings.Contains(log, "started") != want.started || strings.Contains(log, "settings not used") != want.broken {
				t.Errorf("log: %s", log)
			}
		})
	}
}

func TestLogSize(t *testing.T) {
	p := isolate(t)
	if err := os.MkdirAll(p.State, 0o700); err != nil {
		t.Fatal(err)
	}
	log, err := openLog(p.Log())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	for i := range 80 {
		line := fmt.Appendf(nil, "%d %s\n", i, strings.Repeat("x", 100_000))
		if _, err := log.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	old, err := os.ReadFile(p.Log() + ".old")
	if err != nil {
		t.Fatal(err)
	}
	now := readLog(t, p)
	if size := len(old) + len(now); size >= 5_000_000 || size < 2_000_000 {
		t.Errorf("the logs have %d bytes", size)
	}
	if !strings.Contains(now, "\n79 ") {
		t.Error("the last line is missing")
	}
}

func TestPath(t *testing.T) {
	got := Path("/usr/bin:/usr/local/bin", "/home/u")
	if want := "/usr/bin:/usr/local/bin:/opt/homebrew/bin:/home/u/.local/bin:/home/u/.cargo/bin"; got != want {
		t.Errorf("got %s", got)
	}
	if again := Path(got, "/home/u"); again != got {
		t.Errorf("twice gives %s", again)
	}
	t.Setenv("RAPTORPACK_FIXED_PATH", "1")
	if fixed := Path("/usr/bin", "/home/u"); fixed != "/usr/bin" {
		t.Errorf("a fixed PATH gives %s", fixed)
	}
}

// serve runs a server with the methods that add registers.
func serve(t *testing.T, log io.Writer, add func(*server)) (*server, string) {
	t.Helper()
	p := isolate(t)
	if err := os.MkdirAll(p.State, 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := listen(p.Socket())
	if err != nil {
		t.Fatal(err)
	}
	s := newServer("1", slog.New(slog.NewTextHandler(log, nil)))
	add(s)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- s.serve(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	return s, p.Socket()
}

func dial(t *testing.T, socket, role string) *wire.Client {
	t.Helper()
	c, err := wire.Dial(testContext(t), socket, wire.Hello{Version: "1", Role: role})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestCalls(t *testing.T) {
	waiting, left := make(chan struct{}), make(chan struct{})
	_, socket := serve(t, io.Discard, func(s *server) {
		s.handle("wait", func(ctx context.Context, _ wire.Hello, _ json.RawMessage) (any, *wire.Error) {
			close(waiting)
			<-ctx.Done()
			close(left)
			return nil, nil
		})
		s.handle("role", func(_ context.Context, hello wire.Hello, params json.RawMessage) (any, *wire.Error) {
			return hello.Role + string(params), nil
		})
		s.handle("fail", func(context.Context, wire.Hello, json.RawMessage) (any, *wire.Error) {
			return nil, &wire.Error{Code: "no", Message: "not now"}
		})
		s.handle("huge", func(context.Context, wire.Hello, json.RawMessage) (any, *wire.Error) {
			return strings.Repeat("x", wire.MaxLine), nil
		})
	})
	c, ctx := dial(t, socket, "pane"), testContext(t)
	go func() { _ = c.Call(ctx, "wait", nil, nil) }()
	result(t, "the waiting call", waiting)

	var got string
	if err := c.Call(ctx, "role", 7, &got); err != nil || got != "pane7" {
		t.Errorf("a call beside a waiting one: %q, %v", got, err)
	}
	for method, code := range map[string]string{
		"fail": "no", "nope": "unknown_method", "huge": "bad_result", wire.MethodSubscribe: "bad_params",
	} {
		if failed, ok := errors.AsType[*wire.Error](c.Call(ctx, method, nil, nil)); !ok || failed.Code != code {
			t.Errorf("%s: %v", method, failed)
		}
	}

	c.Close()
	result(t, "the end of the waiting call", left)
}

func TestSlowClientIsDropped(t *testing.T) {
	var log bytes.Buffer // only read after the drop, the only thing logged
	ended := make(chan struct{})
	s, socket := serve(t, &log, func(s *server) {
		s.handle("wait", func(ctx context.Context, _ wire.Hello, _ json.RawMessage) (any, *wire.Error) {
			<-ctx.Done()
			close(ended)
			return nil, nil
		})
	})
	slow, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = slow.Close() }()
	if _, err := io.WriteString(slow, `{"hello":{"version":"1","role":"slow"}}
{"id":1,"method":"subscribe","params":{"event":"e"}}
{"id":2,"method":"wait"}
`); err != nil {
		t.Fatal(err)
	}
	subscribers := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.subscribers["e"])
	}
	eventually(t, "the slow client's subscription", func() bool { return subscribers() == 1 })

	good := dial(t, socket, "good")
	if err := good.Subscribe(testContext(t), "e"); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("secret", 10_000)
	for i := range 2 * clientQueue {
		s.publish("e", fmt.Sprint(i, text))
		event := result(t, "an event for the good client", good.Events())
		if want := fmt.Sprintf("%q", fmt.Sprint(i, text)); string(event.Data) != want {
			t.Fatalf("event %d is %.20s", i, event.Data)
		}
	}
	result(t, "the slow client's call ends", ended)
	eventually(t, "the slow client is gone", func() bool { return subscribers() == 1 })
	if got := log.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "role=slow") || strings.Contains(got, "secret") {
		t.Errorf("log: %.200s", got)
	}
}
