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

	"github.com/evgeny-golubev/raptorpack/internal/pane"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestPaneErrors(t *testing.T) {
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()

	const usage, terminal = "Usage: raptorpack pane session|dashboard|settings|plugin <name>\n", "raptorpack pane: this needs a terminal\n"
	const dashboardUsage = "Usage: raptorpack pane dashboard [--float] [--session id] [--tab id]\n"
	for _, c := range []struct {
		name, block string
		args        []string
		code        int
		stderr      string
	}{
		{"no kind", "b", nil, 2, usage},
		{"unknown kind", "b", []string{"nope"}, 2, usage},
		{"too many", "b", []string{"session", "more"}, 2, usage},
		{"no block", "", []string{"session"}, 1, "raptorpack pane: $REX_BLOCK isn't set, run this in a Rex pane\n"},
		{"no terminal", "b", []string{"session"}, 1, terminal},
		{"settings without a terminal", "b", []string{"settings"}, 1, terminal},
		{"dashboard without a terminal", "b", []string{"dashboard", "--float", "--session", "s1", "--tab", "w1"}, 1, terminal},
		{"unknown dashboard flag", "b", []string{"dashboard", "--nope"}, 2, "flag provided but not defined: -nope\n" + dashboardUsage},
		{"dashboard with more", "b", []string{"dashboard", "--float", "more"}, 2, dashboardUsage},
		{"plugin without a terminal", "b", []string{"plugin", "pond"}, 1, terminal},
		{"plugin without a name", "b", []string{"plugin"}, 2, usage},
		{"plugin with an empty name", "b", []string{"plugin", ""}, 2, usage},
		{"plugin with more", "b", []string{"plugin", "pond", "more"}, 2, usage},
	} {
		t.Setenv("REX_BLOCK", c.block)
		var stdout, stderr strings.Builder
		code := Main(append([]string{"pane"}, c.args...), null, &stdout, &stderr)
		if code != c.code || stdout.String() != "" || stderr.String() != c.stderr {
			t.Errorf("%s: %d, %q, %q", c.name, code, stdout.String(), stderr.String())
		}
	}
	if err := drawPane(drawSettings, null, null); err == nil || err.Error() != "this needs a terminal" {
		t.Errorf("with %s: %v", os.DevNull, err)
	}
	if _, err := os.Stat(p.State); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a pane that can't run started a daemon: %v", err)
	}
}

func TestDashboardFlags(t *testing.T) {
	var stderr strings.Builder
	at, code, done := dashboardFlags([]string{"--float", "--session", "s1", "--tab", "w1"}, &stderr)
	if want := (pane.DashboardPlace{Float: true, Session: "s1", Tab: "w1"}); at != want || code != 0 || done || stderr.Len() > 0 {
		t.Errorf("%+v, %d, %v, %q", at, code, done, stderr.String())
	}
	if at, _, done := dashboardFlags(nil, &stderr); at != (pane.DashboardPlace{}) || done {
		t.Errorf("without flags: %+v, %v", at, done)
	}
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
