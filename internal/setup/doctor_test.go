package setup

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const doctorVersion = "1.2.3"

// doctor can't be used beside a daemon: a snapshot can't read its socket.
func (h itemHome) doctor() Report {
	h.t.Helper()
	before := h.snapshot()
	r := Doctor(h.t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion)
	h.wantSnapshot(before)
	return r
}

// problems expects exactly these, each as a part of What and one of Fix.
func (h itemHome) problems(r Report, want ...[2]string) {
	h.t.Helper()
	if len(r.Problems) != len(want) {
		h.t.Fatalf("got %d problems, want %d: %q", len(r.Problems), len(want), r.Problems)
	}
	for i, p := range r.Problems {
		if !strings.Contains(p.What, want[i][0]) || !strings.Contains(p.Fix, want[i][1]) {
			h.t.Errorf("problem %q, want %q", p, want[i])
		}
	}
}

func (r Report) item(id string) ItemReport {
	for _, it := range r.Items {
		if it.ID == id {
			return it
		}
	}
	return ItemReport{}
}

func doctorRex(t *testing.T) *rextest.Server {
	t.Helper()
	s := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	return s
}

// doctorDaemon runs a daemon in this process until the test ends.
func (h itemHome) doctorDaemon(version string, ready func(wire.Status) bool) {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- daemon.Run(ctx, h.Paths, version, false) }()
	h.t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			h.t.Error(err)
		}
	})
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var status wire.Status
		c, err := wire.Dial(h.t.Context(), h.Socket(), wire.Hello{})
		if err == nil {
			err = c.Call(h.t.Context(), wire.MethodStatus, nil, &status)
			c.Close()
		}
		if err == nil && ready(status) {
			return
		}
		if time.Now().After(end) {
			h.t.Fatalf("the daemon isn't ready: %+v, %v", status, err)
		}
	}
}

func doctorConnected(s wire.Status) bool { return s.Rex.Connected }

func (h itemHome) doctorListen(serve func(net.Listener)) {
	h.t.Helper()
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		h.t.Fatal(err)
	}
	listener, err := net.Listen("unix", h.Socket())
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = listener.Close() })
	go serve(listener)
}

func TestDoctorHealthy(t *testing.T) {
	h := newItemHome(t)
	for program, version := range map[string]string{
		"claude": "2.1.347 (Claude Code)", "codex": "codex-cli 0.177.4", "agy": "1.5.22",
		"pi": "0.62.0", "opencode": "1.19.6", "cursor-agent": "2026.11.01\nmore",
	} {
		hookStub(t, program, version, "0")
	}
	items := []string{"rex-plugin", "hooks-claude", "hooks-codex", "hooks-agy", "hooks-pi", "hooks-opencode",
		"statusline-claude", "statusline-agy", "pi-status"}
	for _, id := range items {
		h.hookApply(id, hookBinary)
	}
	doctorRex(t)
	h.doctorDaemon(doctorVersion, doctorConnected)

	r := Doctor(t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion)
	h.problems(r)
	if !r.Daemon.Running || r.Daemon.Version != doctorVersion {
		t.Errorf("daemon %+v", r.Daemon)
	}
	if !r.Rex.Connected || r.Rex.Version != "0.0.0-fake" || r.Rex.Revision != 37 {
		t.Errorf("rex %+v", r.Rex)
	}
	for _, id := range items {
		if it := r.item(id); it.State != Current || it.Reason != "" {
			t.Errorf("item %+v", it)
		}
	}
	if len(r.Agents) != 6 || r.Agents[0].Version != "2.1.347 (Claude Code)" || r.Agents[5].Version != "2026.11.01" {
		t.Errorf("agents %+v", r.Agents)
	}
	if len(r.Hints) != 2 || !strings.Contains(r.Hints[0], "`/hooks`") || !strings.Contains(r.Hints[1], "`codex --no-daemon`") {
		t.Errorf("hints %q", r.Hints)
	}
}

func TestDoctorNothingInstalled(t *testing.T) {
	h := newItemHome(t)
	s := doctorRex(t)
	s.AddTab(s.AddSession("work"), "editor")
	r := h.doctor()
	h.problems(r)
	if r.Daemon != (DaemonReport{}) || len(r.Hints) > 0 {
		t.Errorf("daemon %+v, hints %q", r.Daemon, r.Hints)
	}
	if !r.Rex.Connected || r.Rex.Version != "0.0.0-fake" || r.Rex.Revision != 37 {
		t.Errorf("rex %+v", r.Rex)
	}
	if calls := s.Calls(); len(calls) != 1 || calls[0].Method != "server.version" {
		t.Errorf("calls to Rex: %+v", calls)
	}
	if _, err := os.Stat(h.State); !os.IsNotExist(err) {
		t.Errorf("the state folder: %v", err)
	}
	if it := r.item("hooks-claude"); it.State != Unavailable || it.Reason != "claude isn't installed" {
		t.Errorf("item %+v", it)
	}
	if r.Agents[0].Installed || r.Agents[0].Error != "" {
		t.Errorf("agent %+v", r.Agents[0])
	}
	text, err := json.Marshal(r)
	if err != nil || strings.Contains(string(text), "null") {
		t.Errorf("JSON %s, %v", text, err)
	}
}

func TestDoctorItems(t *testing.T) {
	const setup = "`raptorpack setup --only "
	stopped := [2]string{"The daemon isn't running, so the hooks deliver nothing", "`raptorpack daemon`"}
	for name, c := range map[string]struct {
		id, program, version string
		change               func(h itemHome)
		want                 [][2]string
	}{
		"outdated": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			h.hookApply("hooks-claude", "/old/raptorpack")
		}, [][2]string{{"Claude Code hooks: outdated, ", setup + "hooks-claude`"}}},
		"edited": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			h.edit(h.json, "86400", "5")
		}, [][2]string{{"Claude Code hooks: edited, ", setup + "hooks-claude`"}}},
		"broken file": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			h.edit(h.json, "{", "")
		}, [][2]string{{"settings.json", "Correct that, then run "}}},
		"read-only file": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			h.edit(h.json, "86400", "5")
			if err := os.Chmod(h.json, 0o400); err != nil {
				h.t.Fatal(err)
			}
		}, [][2]string{{"Claude Code hooks: edited, ", "Correct this, then run "}}},
		"another folder": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			h.t.Setenv("CLAUDE_CONFIG_DIR", h.t.TempDir())
		}, [][2]string{{"installed in /", "Set $CLAUDE_CONFIG_DIR in this shell as it was"}}},
		"linked folder": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			dir := filepath.Dir(h.json)
			if err := os.Rename(dir, dir+"2"); err != nil {
				h.t.Fatal(err)
			}
			h.link(".claude2", dir)
		}, [][2]string{{".claude is a link to .claude2", "Correct that"}}},
		"too old": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			hookStub(h.t, "claude", "2.1.68", "0")
		}, [][2]string{{"2.1.68 is too old", "`claude update`"}}},
		"moved folder": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			h.t.Setenv("CLAUDE_CONFIG_DIR", "some/folder")
		}, [][2]string{{"$CLAUDE_CONFIG_DIR must be a full path", "Correct that"}}},
		"OpenCode 2": {"hooks-opencode", "opencode", "1.19.6", func(h itemHome) {
			hookStub(h.t, "opencode", "2.5.1", "0")
		}, [][2]string{{"needs OpenCode 1", "/.config/opencode/plugins/raptorpack.ts'`"}}},
		"no agent any more": {"hooks-opencode", "opencode", "1.19.6", func(h itemHome) {
			if err := os.Remove(filepath.Join(os.Getenv("PATH"), "opencode")); err != nil {
				h.t.Fatal(err)
			}
		}, nil},
		"no version": {"hooks-opencode", "opencode", "1.19.6", func(h itemHome) {
			hookStub(h.t, "opencode", "", "1")
		}, nil},
		"broken record": {"hooks-claude", "claude", "2.1.347", func(h itemHome) {
			editPut(h.t, h.Installed(), "{", 0o600)
		}, [][2]string{{"installed.json", "installed.json.broken'`, then run the same"}}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newItemHome(t)
			doctorRex(t)
			hookStub(t, c.program, c.version, "0")
			h.hookApply(c.id, hookBinary)
			c.change(h)
			want := c.want
			if name != "broken record" {
				want = append(want, stopped)
			}
			h.problems(h.doctor(), want...)
		})
	}
}

// After the fix for OpenCode 2 nothing is broken any more.
func TestDoctorOpenCode2Fixed(t *testing.T) {
	h := newItemHome(t)
	doctorRex(t)
	hookStub(t, "opencode", "1.19.6", "0")
	h.hookApply("hooks-opencode", hookBinary)
	hookStub(t, "opencode", "2.5.1", "0")
	if err := os.Remove(filepath.Join(h.Home, ".config/opencode/plugins/raptorpack.ts")); err != nil {
		t.Fatal(err)
	}
	h.problems(h.doctor())
}

// Doctor lists the pond, and sees the 1.x line that loads again.
func TestDoctorPond(t *testing.T) {
	h := newItemHome(t)
	doctorRex(t)
	editPut(t, h.init, pondLine, 0o644)
	r := h.doctor()
	h.problems(r)
	if it := r.item("plugin-pond"); it.Title != "Pond plugin" || it.State != Absent {
		t.Errorf("off: %+v", it)
	}

	if _, err := h.setup("", SetupOptions{Yes: true, Only: onlyPond}); err != nil {
		t.Fatal(err)
	}
	r = h.doctor()
	h.problems(r)
	if it := r.item("plugin-pond"); it.State != Current {
		t.Errorf("on: %+v", it)
	}

	h.edit(h.init, pondOff, pondLine)
	r = h.doctor()
	h.problems(r, [2]string{"Pond plugin: outdated, " + h.init + " still loads 1.x", "Run `raptorpack setup --only plugin-pond`. " + pondNote})
	if it := r.item("plugin-pond"); it.State != Outdated {
		t.Errorf("1.x again: %+v", it)
	}

	// The user turns it off: the 1.x line stays off until uninstall.
	h.edit(h.init, pondLine, pondOff)
	if _, err := config.SetPlugin(h.Settings(), "pond", false); err != nil {
		t.Fatal(err)
	}
	r = h.doctor()
	h.problems(r)
	if it := r.item("plugin-pond"); it.State != Absent || it.Reason != "" {
		t.Errorf("off: %+v", it)
	}
	out, err := h.uninstall("", UninstallOptions{Yes: true})
	runWant(t, out, err, "Removed: Pond plugin.")
	if strings.Contains(out, "stays on") {
		t.Error(out)
	}
	editWant(t, h.init, pondLine, 0o644)
}

func TestDoctorSettings(t *testing.T) {
	h := newItemHome(t)
	doctorRex(t)
	h.problems(h.doctor()) // without the file
	for text, line := range map[string]string{
		"[log]\nlevel = \"debug\"\n":    "",
		"plugins = []\nbroken\n":        "line 2",
		"\n[sidecar]\nwidth = 200\n":    "line 3",
		"plugins = []\n\nnope = true\n": "line 3",
	} {
		editPut(t, h.Settings(), text, 0o644)
		r := h.doctor()
		if line == "" {
			h.problems(r)
			continue
		}
		h.problems(r, [2]string{"The settings can't be read: " + h.Settings() + ": ", "Correct the file."})
		if p := r.Problems[0]; !strings.Contains(p.What, line) || strings.Contains(p.Fix, "setup") {
			t.Errorf("%q: %q, want %s", text, p, line)
		}
		editWant(t, h.Settings(), text, 0o644)
	}
}

func TestDoctorRexServerWithoutInput(t *testing.T) {
	cantType := [2]string{
		"Rex Server 1.0.1 can't type into panes: Hub messages, partners, council and waking idle agents by a typed line don't work",
		"Update Rex Server to 1.0.2 or later; until Rex Server 1.0.2 is released, the Rex preview build.",
	}
	t.Run("its own connection", func(t *testing.T) {
		h := newItemHome(t)
		doctorRex(t).BeRex101()
		r := h.doctor()
		h.problems(r, cantType)
		if !r.Rex.NoInput || r.Rex.Revision != 31 {
			t.Errorf("rex %+v", r.Rex)
		}
	})
	t.Run("the daemon's", func(t *testing.T) {
		h := newItemHome(t)
		doctorRex(t).BeRex101()
		h.doctorDaemon(doctorVersion, func(s wire.Status) bool { return s.Rex.Connected && s.Rex.NoInput })
		h.problems(Doctor(t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion), cantType)
	})
}

func TestDoctorRexReadsAnotherFile(t *testing.T) {
	h := newItemHome(t)
	doctorRex(t)
	t.Setenv("REX_CONFIG", "/elsewhere/init.lua")
	h.problems(h.doctor())

	h.hookApply("rex-plugin", hookBinary)
	stopped := [2]string{"The daemon isn't running", "`rex config reload`"}
	h.problems(h.doctor(), [2]string{"With $REX_CONFIG set, Rex reads /elsewhere/init.lua", "Remove $REX_CONFIG"}, stopped)
	t.Setenv("REX_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h.problems(h.doctor(), [2]string{"With $XDG_CONFIG_HOME set", "Remove $XDG_CONFIG_HOME"}, stopped)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h.Home, ".config"))
	h.problems(h.doctor(), stopped)
}

func TestDoctorDaemon(t *testing.T) {
	restart := "`raptorpack daemon stop`"
	t.Run("another version", func(t *testing.T) {
		h := newItemHome(t)
		doctorRex(t)
		h.doctorDaemon("0.9", doctorConnected)
		r := Doctor(t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion)
		h.problems(r, [2]string{"The daemon is raptorpack 0.9, and this is 1.2.3", restart})
		if !r.Rex.Connected {
			t.Errorf("rex %+v", r.Rex)
		}
	})
	t.Run("no answer", func(t *testing.T) {
		h := newItemHome(t)
		doctorRex(t)
		h.doctorListen(func(l net.Listener) {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		})
		r := Doctor(t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion)
		h.problems(r, [2]string{"The daemon doesn't answer", restart})
		if !r.Rex.Connected || r.Daemon.Running {
			t.Errorf("rex %+v, daemon %+v", r.Rex, r.Daemon)
		}
	})
	t.Run("in a sandbox", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root may do everything")
		}
		h := newItemHome(t)
		doctorRex(t)
		h.doctorListen(func(net.Listener) {})
		if err := os.Chmod(h.Socket(), 0); err != nil {
			t.Fatal(err)
		}
		r := Doctor(t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion)
		h.problems(r, [2]string{wire.ErrSandboxed.Error(), "Run the same command again outside the sandbox."})
		if len(r.Problems) == 1 && strings.Contains(r.Problems[0].Fix, "daemon") {
			t.Errorf("fix %q", r.Problems[0].Fix)
		}
	})
	t.Run("not connected", func(t *testing.T) {
		h := newItemHome(t)
		t.Setenv("REX_SERVER", "unix:///tmp/raptorpack-none/rex.sock")
		h.doctorDaemon(doctorVersion, func(s wire.Status) bool { return s.Rex.Error != "" })
		env := NewEnv(h.Paths, hookBinary)
		h.problems(Doctor(t.Context(), env, doctorVersion), [2]string{"Rex can't be reached", "`rex server start`"})

		// This process can't have another $REX_SERVER than its daemon.
		s := rextest.New(t)
		env.Getenv = func(name string) string { return map[string]string{"REX_SERVER": "unix://" + s.Socket}[name] }
		h.problems(Doctor(t.Context(), env, doctorVersion), [2]string{"The daemon isn't connected to Rex: ", restart})
	})
}

func TestDoctorRex(t *testing.T) {
	h := newItemHome(t)
	socket := filepath.Join(os.Getenv("RAPTORPACK_HOME"), "rex.sock")
	for _, c := range []struct{ server, what, fix string }{
		{"unix://" + socket, "Rex can't be reached", "`rex server start`"},
		{"ssh://host", "Rex's address is wrong", "`unset REX_SERVER`"},
	} {
		t.Setenv("REX_SERVER", c.server)
		r := h.doctor()
		h.problems(r, [2]string{c.what, c.fix})
		if r.Rex.Connected || r.Rex.Error == "" {
			t.Errorf("rex %+v", r.Rex)
		}
	}

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.NotFoundHandler()}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	t.Setenv("REX_SERVER", "unix://"+socket)
	h.problems(h.doctor(), [2]string{"Rex refuses the connection", "update Rex and raptorpack"})

	if os.Geteuid() == 0 {
		t.Skip("root may do everything")
	}
	if err := os.Chmod(socket, 0); err != nil {
		t.Fatal(err)
	}
	r := h.doctor()
	h.problems(r, [2]string{"doesn't let raptorpack reach Rex", leaveSandbox})
	if strings.Contains(r.Problems[0].Fix, "Rex") {
		t.Errorf("fix %q", r.Problems[0].Fix)
	}
}

func TestDoctorRunsEachProgramOnce(t *testing.T) {
	h := newItemHome(t)
	doctorRex(t)
	runs := make(chan string, 100)
	env := NewEnv(h.Paths, hookBinary)
	env.Version = func(program string) (string, error) {
		runs <- program
		return "1.0.0", nil
	}
	Doctor(t.Context(), env, doctorVersion)
	close(runs)
	got := map[string]int{}
	for program := range runs {
		got[program]++
	}
	want := map[string]int{"claude": 1, "codex": 1, "agy": 1, "pi": 1, "opencode": 1, "cursor-agent": 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("runs %v", got)
	}
}
