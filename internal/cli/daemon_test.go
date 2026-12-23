package cli

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestDaemon(t *testing.T) {
	testenv.Isolate(t) // also brings PATH back, which the daemon changes
	t.Setenv("REX_SERVER", "unix://"+rextest.New(t).Socket)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	daemon := func(args ...string) (code int, output string) {
		var out strings.Builder
		code = Main(append([]string{"daemon"}, args...), strings.NewReader(""), &out, &out)
		return code, out.String()
	}
	const usage = "Usage: raptorpack daemon"
	for _, c := range []struct {
		args   string
		code   int
		output string
	}{
		{"--help", 0, usage},
		{"--nope", 2, usage},
		{"start", 2, usage},
		{"stop now", 2, usage},
		{"--replace stop", 2, usage},
		{"stop", 0, ""},
	} {
		code, output := daemon(strings.Fields(c.args)...)
		if code != c.code {
			t.Errorf("%s: exit code %d", c.args, code)
		}
		check(t, c.args, output, c.output)
	}
	if _, err := os.Lstat(p.State); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a state folder without a daemon: %v", err)
	}

	start := func(args ...string) <-chan int {
		ended := make(chan int, 1)
		go func() {
			code, _ := daemon(args...)
			ended <- code
		}()
		return ended
	}
	expectEnd := func(what string, ended <-chan int) {
		t.Helper()
		select {
		case code := <-ended:
			if code != 0 {
				t.Errorf("%s: exit code %d", what, code)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: still runs", what)
		}
	}
	expectRuns := func() {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if _, stdout, _ := status(t); strings.Contains(stdout, "0.0.0-fake connected\n") {
				return
			}
			if time.Now().After(end) {
				t.Fatal("no daemon follows Rex in time")
			}
		}
	}
	first := start()
	expectRuns()
	second := start("--replace")
	expectEnd("the replaced daemon", first)
	expectRuns()
	if code, output := daemon("stop"); code != 0 || output != "" {
		t.Errorf("stop: %d, %q", code, output)
	}
	expectEnd("the stopped daemon", second)
}

func TestStartDaemon(t *testing.T) {
	testenv.Isolate(t)
	var started []string
	old := runDaemonProgram
	t.Cleanup(func() { runDaemonProgram = old })
	runDaemonProgram = func(_ context.Context, binary, socket string) error {
		started = append(started, binary+" "+socket)
		return nil
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		serve func(net.Conn) // nil without a daemon
		want  int
	}{
		{"none", nil, 1},
		{"one that runs", func(conn net.Conn) {
			line, err := wire.Encode(wire.Message{Welcome: &wire.Welcome{Version: "another"}})
			if _, readErr := wire.NewReader(conn).Read(); err == nil && readErr == nil {
				_, _ = conn.Write(line)
			}
		}, 0},
		{"one that refuses", func(net.Conn) {}, 0},
	} {
		started = nil
		socket := filepath.Join(os.Getenv("RAPTORPACK_HOME"), "d.sock")
		if c.serve != nil {
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				if conn, err := listener.Accept(); err == nil {
					c.serve(conn)
					_ = conn.Close()
				}
			}()
			defer func() { _ = listener.Close() }()
		}
		if err := startDaemon(t.Context(), socket); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if len(started) != c.want || c.want == 1 && started[0] != binary+" "+socket {
			t.Errorf("%s: started %q", c.name, started)
		}
		_ = os.Remove(socket)
	}
}
