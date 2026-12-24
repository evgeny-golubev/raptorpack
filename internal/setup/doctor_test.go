package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/version"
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

// doctorPlugin has Rex run the installed plugin.
func (h itemHome) doctorPlugin(s *rextest.Server) {
	h.t.Helper()
	s.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 1})
	h.doctorLoaded(version.Version)
}

func (h itemHome) doctorLoaded(v string) {
	h.t.Helper()
	editPut(h.t, filepath.Join(h.State, "plugin.loaded"), v, 0o600)
}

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
	h.doctorPlugin(doctorRex(t))
	h.doctorDaemon(doctorVersion, doctorConnected)

	r := Doctor(t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion)
	h.problems(r)
	if !r.Daemon.Running || r.Daemon.Version != doctorVersion {
		t.Errorf("daemon %+v", r.Daemon)
	}
	if !r.Rex.Connected || r.Rex.Version != "0.0.0-fake" || r.Rex.Revision != 64 {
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
	if !r.Rex.Connected || r.Rex.Version != "0.0.0-fake" || r.Rex.Revision != 64 {
		t.Errorf("rex %+v", r.Rex)
	}
	if calls := s.Calls(); len(calls) != 2 || calls[0].Method != "server.version" || calls[1].Method != "server.status" {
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

// Doctor sees the line of the 1.x pond that loads again.
func TestDoctorSwitch(t *testing.T) {
	h := newItemHome(t)
	s := doctorRex(t)
	editPut(t, h.init, pondLine, 0o644)
	want := func(state State, problems ...[2]string) {
		t.Helper()
		r := h.doctor()
		h.problems(r, problems...)
		if it := r.item("switch-from-1x"); it.State != state {
			t.Errorf("%+v, want %s", it, state)
		}
	}
	want(Absent)
	if _, err := h.setup("", SetupOptions{Yes: true, Only: switchAndRex}); err != nil {
		t.Fatal(err)
	}
	h.doctorPlugin(s)
	stopped := [2]string{"The daemon isn't running", "Run `raptorpack daemon --ensure`, which starts it."}
	want(Current, stopped)
	h.edit(h.init, pondOff, pondOff+pondLine)
	want(Outdated, [2]string{"Switch from 1.x: outdated, " + h.init + " has a 1.x line that is active again", "Run `raptorpack setup --only switch-from-1x`. " + switchNote}, stopped)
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

func TestDoctorOldRexServer(t *testing.T) {
	tooOld := [2]string{"RaptorPack needs Rex Server 1.1 or newer; this is 1.0.1", "Update Rex, then restart its server."}
	t.Run("its own connection", func(t *testing.T) {
		h := newItemHome(t)
		doctorRex(t).BeRex101()
		r := h.doctor()
		h.problems(r, tooOld)
		if !r.Rex.NoInput || r.Rex.Revision != 31 {
			t.Errorf("rex %+v", r.Rex)
		}
	})
	t.Run("the daemon's", func(t *testing.T) {
		h := newItemHome(t)
		doctorRex(t).BeRex101()
		h.doctorDaemon(doctorVersion, func(s wire.Status) bool { return s.Rex.Connected && s.Rex.NoInput })
		h.problems(Doctor(t.Context(), NewEnv(h.Paths, hookBinary), doctorVersion), tooOld)
	})
}

func TestDoctorRexReadsAnotherFile(t *testing.T) {
	h := newItemHome(t)
	s := doctorRex(t)
	t.Setenv("REX_CONFIG", "/elsewhere/init.lua")
	h.problems(h.doctor())

	h.hookApply("rex-plugin", hookBinary)
	stopped := [2]string{"The daemon isn't running", "Run `raptorpack daemon --ensure`, which starts it."}
	h.problems(h.doctor(), [2]string{"With $REX_CONFIG set, Rex reads /elsewhere/init.lua", "Remove $REX_CONFIG"}, stopped)
	t.Setenv("REX_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h.problems(h.doctor(), [2]string{"With $XDG_CONFIG_HOME set", "Remove $XDG_CONFIG_HOME"}, stopped)
	h.doctorPlugin(s)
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
		h.problems(r, [2]string{"The daemon is RaptorPack 0.9, and this is 1.2.3", restart})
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
	socket := filepath.Join(filepath.Dir(h.Home), "rex.sock")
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
	h.problems(h.doctor(), [2]string{"Rex refuses the connection", "update Rex and RaptorPack"})

	if os.Geteuid() == 0 {
		t.Skip("root may do everything")
	}
	if err := os.Chmod(socket, 0); err != nil {
		t.Fatal(err)
	}
	r := h.doctor()
	h.problems(r, [2]string{"doesn't let RaptorPack reach Rex", leaveSandbox})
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

// doctorNow is doctor beside a daemon of this version.
func (h itemHome) doctorNow(binary string) Report {
	h.t.Helper()
	return Doctor(h.t.Context(), NewEnv(h.Paths, binary), doctorVersion)
}

// doctorInstall installs the Rex plugin as a running Rex and daemon have it.
func (h itemHome) doctorInstall() *rextest.Server {
	h.t.Helper()
	s := doctorRex(h.t)
	out, err := h.setup("", onlyRex)
	runWant(h.t, out, err, "Installed: Rex plugin.")
	h.doctorPlugin(s)
	h.doctorDaemon(doctorVersion, doctorConnected)
	h.problems(h.doctorNow(hookBinary))
	return s
}

func TestDoctorAfterSetupOverAnOlderVersion(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T) itemHome{
		"2.0": func(t *testing.T) itemHome {
			h := newItemHome(t)
			h.install20()
			return h
		},
		"1.x": func(t *testing.T) itemHome {
			h := newV1Clone(t)
			editPut(t, h.init, "require(\"extensions.rex-flow\")\n"+pondLine, 0o644)
			return h
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := prepare(t)
			s := doctorRex(t)
			out, err := h.setup("", SetupOptions{Yes: true})
			runWant(t, out, err, "Installed: ", "Rex plugin")
			h.doctorPlugin(s)
			h.doctorDaemon(doctorVersion, doctorConnected)
			r := h.doctorNow(hookBinary)
			h.problems(r)
			if it := r.item("rex-plugin"); it.State != Current {
				t.Errorf("item %+v", it)
			}
		})
	}
}

func TestDoctorPluginInRex(t *testing.T) {
	h := newItemHome(t)
	s := h.doctorInstall()
	failed := rex.PluginAvailability{Reason: "plugin_failed", Message: "the plugin failed to start"}
	lua := rex.PluginError{Message: "exit status 1", PluginMessage: "sidecar.lua:3: oops"}
	const reload = "`rex config reload`"
	for name, c := range map[string]struct {
		plugins []rex.Plugin
		want    [][2]string
	}{
		"not listed":  {[]rex.Plugin{{Name: "other", PID: 1}}, [][2]string{{"Rex doesn't run the Rex plugin", reload}}},
		"a Lua error": {[]rex.Plugin{{Name: "raptorpack", Availability: failed, LastError: lua}}, [][2]string{{"doesn't run: sidecar.lua:3: oops", reload}}},
		"another error": {[]rex.Plugin{{Name: "raptorpack", Availability: failed, LastError: rex.PluginError{Message: "exit status 1"}}},
			[][2]string{{"doesn't run: exit status 1", reload}}},
		"still starting": {[]rex.Plugin{{Name: "raptorpack", Availability: rex.PluginAvailability{Message: "starting"}}}, nil},
		"runs again":     {[]rex.Plugin{{Name: "raptorpack", PID: 2, LastError: lua}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			h := h
			h.t = t
			s.SetPlugins(c.plugins...)
			h.problems(h.doctorNow(hookBinary), c.want...)
		})
	}
}

func TestDoctorPluginVersion(t *testing.T) {
	h := newItemHome(t)
	s := h.doctorInstall()
	restarts := func() { s.BeforeAnswer(configReload, func() { h.doctorLoaded(version.Version) }) }
	for _, c := range []struct{ loaded, what string }{
		{"1.0.0", "Rex runs the Rex plugin of RaptorPack 1.0.0, and this is dev"},
		{"", "Rex hasn't started the Rex plugin of this version"},
	} {
		h.doctorLoaded(c.loaded)
		r := h.doctorNow(hookBinary)
		h.problems(r, [2]string{c.what, "Run `raptorpack setup --only rex-plugin`"})
		if want := (LuaReport{Installed: "dev", Loaded: c.loaded}); r.Lua != want {
			t.Errorf("lua %+v, want %+v", r.Lua, want)
		}
		restarts()
		out, err := h.setup("", SetupOptions{Only: onlyRex.Only})
		runWant(t, out, err, "Rex has read its configuration again.")
		h.problems(h.doctorNow(hookBinary))
	}

	// Setup also has Rex load the files that it corrects.
	setVersion(t, "9.9.9")
	h.problems(h.doctorNow(hookBinary), [2]string{"Rex plugin: outdated, ", "`raptorpack setup --only rex-plugin`"})
	restarts()
	out, err := h.setup("", onlyRex)
	runWant(t, out, err, "Installed: Rex plugin.")
	h.problems(h.doctorNow(hookBinary))
}

func TestDoctorWithoutAServer(t *testing.T) {
	h := newItemHome(t)
	h.doctorInstall()
	h.doctorLoaded("1.0.0")
	t.Setenv("REX_SERVER", "unix:///tmp/raptorpack-none/rex.sock")
	h.problems(h.doctorNow(hookBinary), [2]string{"Rex can't be reached", "`rex server start`"})
}

func TestDoctorDev(t *testing.T) {
	h := newItemHome(t)
	s := doctorRex(t)
	binary, lua := h.devCheckout()
	h.loginPath("/usr/bin", filepath.Dir(h.binLink()))
	out, err := h.setupFrom(binary, "", SetupOptions{Yes: true, Dev: true, Only: []string{"rex-plugin", "bin-link"}})
	runWant(t, out, err, "Installed: ")
	h.doctorPlugin(s)
	const build = "dev+153ff0a"
	h.doctorDaemon(build, doctorConnected)
	doctor := func(binary string) Report { return Doctor(t.Context(), NewEnv(h.Paths, binary), build) }
	r := doctor(binary)
	h.problems(r)
	links := []LinkReport{{Path: h.LuaPlugin(), Target: lua}, {Path: h.binLink(), Target: binary}}
	if want := (LuaReport{Installed: "dev", Loaded: "dev", Dev: true}); r.Lua != want || !reflect.DeepEqual(r.Links, links) {
		t.Errorf("lua %+v, links %+v", r.Lua, r.Links)
	}
	h.doctorLoaded("2.5.0")
	h.problems(doctor(binary), [2]string{"of RaptorPack 2.5.0, and this is dev", "`raptorpack setup --dev --only rex-plugin`"})
	h.doctorLoaded("dev")

	// The checkout's Lua is gone, and setup puts files in its place.
	if err := os.RemoveAll(filepath.Dir(lua)); err != nil {
		t.Fatal(err)
	}
	r = doctor(binary)
	h.problems(r, [2]string{h.LuaPlugin() + " is a link to " + lua + ", and the plugin isn't there any more", "Run `raptorpack setup --only rex-plugin`."})
	if !r.Links[0].Missing || r.item("rex-plugin").State != Outdated {
		t.Errorf("links %+v, items %+v", r.Links, r.item("rex-plugin"))
	}
	out, err = h.setupFrom(binary, "", onlyRex)
	runWant(t, out, err, "Installed: Rex plugin.")
	h.problems(doctor(binary))
}

// RaptorPack 3's setup puts its link and its line back.
func TestDoctorExtensionsLinkIsBack(t *testing.T) {
	h := newV3Home(t)
	s := doctorRex(t)
	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err, "Installed: ")
	h.doctorPlugin(s)
	h.doctorDaemon(doctorVersion, doctorConnected)
	h.problems(h.doctorNow(rexBinary))

	if err := os.RemoveAll(h.extensions()); err != nil {
		t.Fatal(err)
	}
	h.link(h.v3, h.extensions())
	back := h.extensions() + " is a link to " + h.v3 + " again"
	r := h.doctorNow(rexBinary)
	h.problems(r, [2]string{back, "Run `raptorpack setup --only rex-plugin`."})
	if len(r.Links) == 0 || r.Links[0] != (LinkReport{Path: h.extensions(), Target: h.v3}) || r.Lua.Installed != "" {
		t.Errorf("links %+v, lua %+v", r.Links, r.Lua)
	}
	h.edit(h.init, "\n"+switchMarker+v3HomeLine, "\n"+v3HomeLine)
	r = h.doctorNow(rexBinary)
	if !slices.ContainsFunc(r.Problems, func(p Problem) bool {
		return strings.Contains(p.What, back) && strings.HasPrefix(p.Fix, "Run `raptorpack setup --only rex-plugin,switch-from-3`.")
	}) {
		t.Errorf("problems %+v", r.Problems)
	}

	out, err = h.setupFrom(rexBinary, "", SetupOptions{Yes: true, Only: []string{"rex-plugin", "switch-from-3"}})
	runWant(t, out, err, "Installed: ")
	h.problems(h.doctorNow(rexBinary))
}

func TestDoctorV3Parts(t *testing.T) {
	const theirs = "RaptorPack 3 installed these: "
	for _, over20 := range []bool{false, true} {
		h := newV3Home(t)
		h.addAgents(over20)
		doctorRex(t)
		listed := readAll(t, []string{h.setupJSON(), h.Installed()})
		r := h.doctor()
		if readAll(t, []string{h.setupJSON(), h.Installed()}) != listed {
			t.Error("a list changed")
		}
		hint := slices.IndexFunc(r.Hints, func(hint string) bool { return strings.HasPrefix(hint, theirs) })
		if hint < 0 || !strings.Contains(r.Hints[hint], "run `raptorpack setup --only "+strings.Join(v3Agents, ",")+"`") {
			t.Fatalf("hints %q", r.Hints)
		}
		for _, p := range r.Problems {
			for _, id := range v3Agents {
				if strings.Contains(p.What, r.item(id).Title) || strings.Contains(p.What, "hooks deliver") {
					t.Errorf("problem %+v", p)
				}
			}
		}

		// What the user changed since is a problem as before.
		skill := filepath.Join(h.Home, ".codex/skills/raptorpack-hub/SKILL.md")
		h.edit(skill, "RaptorPack 3", "mine")
		r = h.doctor()
		if !slices.ContainsFunc(r.Problems, func(p Problem) bool { return strings.HasPrefix(p.What, "Codex skills: edited") }) {
			t.Errorf("problems %+v", r.Problems)
		}
		h.edit(skill, "mine", "RaptorPack 3")

		out, err := h.setupFrom(hookBinary, "", SetupOptions{Yes: true, Only: v3Agents})
		runWant(t, out, err, "Installed: ")
		r = h.doctor()
		if slices.ContainsFunc(r.Hints, func(hint string) bool { return strings.HasPrefix(hint, theirs) }) {
			t.Errorf("hints %q", r.Hints)
		}
	}
}

// Neither update nor uninstall touches it, so it is no problem either.
func TestDoctorV3ClaudePlugin(t *testing.T) {
	for _, listed := range []bool{true, false} {
		h, _ := newV3ClaudeHome(t)
		doctorRex(t)
		if !listed {
			h.edit(h.Installed(), `"Programs": ["claude-plugin"]`, `"Programs": null`)
		}
		out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
		runWant(t, out, err)
		check := func(hint bool) {
			t.Helper()
			r := h.doctor()
			const text = "RaptorPack 3 installed these: Claude Code plugin. To have this version take them over, run `raptorpack setup --only claude-plugin`."
			if slices.Contains(r.Hints, text) != hint {
				t.Errorf("hints %q", r.Hints)
			}
			if slices.ContainsFunc(r.Problems, func(p Problem) bool { return strings.Contains(p.What, "Claude Code plugin") }) {
				t.Errorf("problems %+v", r.Problems)
			}
		}
		check(true)
		kept := h.setupJSON() + ".kept"
		if err := os.Rename(h.setupJSON(), kept); err != nil {
			t.Fatal(err)
		}
		editPut(t, h.setupJSON(), "{", 0o600)
		check(false)
		if err := os.Rename(kept, h.setupJSON()); err != nil {
			t.Fatal(err)
		}

		out, err = h.setupFrom(rexBinary, "", SetupOptions{Yes: true, Only: onlyClaudePlugin})
		runWant(t, out, err, "Installed: Claude Code plugin.")
		check(false)
	}
}

func TestDoctorV3BrokenList(t *testing.T) {
	h := newItemHome(t)
	doctorRex(t)
	list := filepath.Join(h.State, "setup.json")
	editPut(t, list, "{", 0o600)
	h.problems(h.doctor(), [2]string{"Setup can't run: RaptorPack 3's list " + list + " is broken", "Run `mv '" + list + "' '" + list + ".broken'`."})
}

// The fix also moves the plugin's folder, which setup refuses without the list.
func TestDoctorPluginWithoutTheList(t *testing.T) {
	const again = "`raptorpack setup --only rex-plugin`"
	for _, broken := range []bool{true, false} {
		h := newItemHome(t)
		h.doctorInstall()
		if broken {
			editPut(t, h.Installed(), "{", 0o600)
			folder := h.LuaPlugin()
			h.problems(h.doctorNow(hookBinary), [2]string{"The list of what is installed can't be read",
				" && mv '" + folder + "' '" + folder + ".broken'`, then run the same `raptorpack setup`"})
			if err := os.Rename(h.Installed(), h.Installed()+".broken"); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.Remove(h.Installed()); err != nil {
				t.Fatal(err)
			}
		}
		h.problems(h.doctorNow(hookBinary), [2]string{h.LuaPlugin() + " is there already", "Correct that, then run " + again})
		if err := os.Rename(h.LuaPlugin(), h.LuaPlugin()+".broken"); err != nil {
			t.Fatal(err)
		}
		out, err := h.setup("y\n", SetupOptions{Only: onlyRex.Only})
		runWant(t, out, err, "Installed: Rex plugin.")
		h.problems(h.doctorNow(hookBinary))
	}
}

// The broken list is the only place that has the target of the replaced link.
func TestDoctorNamesTheLinkOfABrokenList(t *testing.T) {
	h := newV3Home(t)
	doctorRex(t)
	out, err := h.setupFrom(rexBinary, "", switchV3AndRex)
	runWant(t, out, err)
	list, err := os.ReadFile(h.Installed())
	if err != nil {
		t.Fatal(err)
	}
	editPut(t, h.Installed(), string(list[:len(list)-3]), 0o600)
	r := h.doctor()
	want := "put back the link " + h.extensions() + ", whose target is under `Replaced` in " + h.Installed() + ".broken, and run the same"
	if !slices.ContainsFunc(r.Problems, func(p Problem) bool { return strings.Contains(p.Fix, want) }) {
		t.Errorf("%q is missing in %+v", want, r.Problems)
	}
}

// Setup refuses the plugin without the switch, so the command has both.
func TestDoctorStartsTheDaemonWithTheSwitch(t *testing.T) {
	h := newV1Clone(t)
	doctorRex(t)
	hookStub(t, "codex", "codex-cli 0.177.4", "0")
	editPut(t, h.init, "require(\"extensions.rex-flow\")\n", 0o644)
	out, err := h.setup("", SetupOptions{Yes: true, Only: []string{"hooks-codex"}})
	runWant(t, out, err, "Installed: Codex hooks.")
	h.problems(h.doctor(), [2]string{"The daemon isn't running, so the hooks deliver nothing", "Run `raptorpack setup --only rex-plugin,switch-from-1x`, so that Rex starts it"})
}

func TestDoctorLoginPath(t *testing.T) {
	h := newItemHome(t)
	h.doctorInstall()
	binary := h.linkBinary()
	other := t.TempDir()
	theirs := filepath.Join(other, "raptorpack")
	editPut(t, theirs, "x", 0o755)
	bin := filepath.Dir(h.binLink())
	first := "In the shell's startup file, put " + bin + " first in PATH."
	const link = "Run `raptorpack setup --only bin-link`."
	const notFound = "A login shell doesn't find `raptorpack`"
	isOther := "In a login shell, `raptorpack` is " + theirs + " and not this one, " + binary
	check := func(want ...[2]string) {
		t.Helper()
		r := h.doctorNow(binary)
		h.problems(r, want...)
		for i, p := range r.Problems {
			if p.Fix != want[i][1] {
				t.Errorf("fix %q, want %q", p.Fix, want[i][1])
			}
		}
	}

	h.loginPath("/usr/bin", filepath.Dir(binary))
	check()
	t.Setenv("SHELL", "")
	check()
	h.loginPath("/usr/bin", bin)
	check([2]string{notFound, link})
	h.loginPath("/usr/bin")
	check([2]string{notFound, link + " " + first})
	h.loginPath(bin, other)
	check([2]string{isOther, link})
	h.loginPath(other, bin)
	check([2]string{isOther, link + " " + first})
	editPut(t, h.binLink(), "mine", 0o644)
	check([2]string{isOther + ", and setup can't make a link: " + h.binLink() + " is there already: move it away first",
		"Correct that, then run `raptorpack setup --only bin-link`. " + first})
	if err := os.Remove(h.binLink()); err != nil {
		t.Fatal(err)
	}

	out, err := h.setupFrom(binary, "", onlyBinLink)
	runWant(t, out, err, "Installed: Command link.")
	check([2]string{isOther, first})
	h.loginPath("/usr/bin")
	check([2]string{notFound, first})
	h.loginPath(bin, other)
	check()
}

// Setup never writes behind a linked ~/.local/bin.
func TestDoctorLinkedBinFolder(t *testing.T) {
	h := newItemHome(t)
	h.doctorInstall()
	binary, bin := h.linkBinary(), filepath.Dir(h.binLink())
	dotfiles := filepath.Join(h.Home, "dotfiles")
	if err := os.Mkdir(dotfiles, 0o755); err != nil {
		t.Fatal(err)
	}
	h.link(dotfiles, bin)
	h.loginPath(bin)
	h.problems(h.doctorNow(binary), [2]string{bin + " is a link to " + dotfiles, "Correct that, then run `raptorpack setup --only bin-link`."})
	h.link(binary, h.binLink()) // by hand
	h.problems(h.doctorNow(binary))
}

func TestDoctorSnapshots(t *testing.T) {
	h := newItemHome(t)
	h.doctorInstall()
	now := time.Now().UnixMilli()
	for name, heartbeat := range map[string]int64{"fresh": now, "old": now - 6000} {
		editPut(t, filepath.Join(h.Snap(), name+".seq"), fmt.Sprintf("7 %d\n", heartbeat), 0o600)
		editPut(t, filepath.Join(h.Snap(), name+".json"), "{}", 0o600)
	}
	r := h.doctorNow(hookBinary)
	h.problems(r, [2]string{"The daemon runs but doesn't update what the sidecars, ponds and Dashboards show: old", "Run `raptorpack daemon stop && raptorpack daemon --ensure`, which starts it again."})
	if want := []SnapshotReport{{Name: "fresh", Heartbeat: now}, {Name: "old", Heartbeat: now - 6000, Stale: true}}; !reflect.DeepEqual(r.Snapshots, want) {
		t.Errorf("snapshots %+v, want %+v", r.Snapshots, want)
	}
}

func TestDoctorOldSnapshotsWithoutADaemon(t *testing.T) {
	h := newItemHome(t)
	doctorRex(t)
	editPut(t, filepath.Join(h.Snap(), "old.seq"), "7 1000\n", 0o600)
	if r := h.doctor(); len(r.Problems) > 0 || len(r.Snapshots) != 1 || !r.Snapshots[0].Stale {
		t.Errorf("%+v", r)
	}
}

func TestDoctorDaemonRefuses(t *testing.T) {
	for _, c := range []struct{ version, what string }{
		{doctorVersion, "The daemon refuses to tell its status: unknown method"},
		{"0.9", "The daemon is RaptorPack 0.9, and this is 1.2.3, which it doesn't understand: unknown method"},
	} {
		h := newItemHome(t)
		doctorRex(t)
		h.doctorListen(func(l net.Listener) {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			reader := wire.NewReader(conn)
			for {
				m, err := reader.Read()
				if err != nil {
					return
				}
				answer := wire.Message{ID: m.ID, Error: &wire.Error{Code: "unknown_method", Message: "unknown method"}}
				if m.Hello != nil {
					answer = wire.Message{Welcome: &wire.Welcome{Version: c.version}}
				}
				line, _ := wire.Encode(answer)
				_, _ = conn.Write(line)
			}
		})
		r := h.doctorNow(hookBinary)
		h.problems(r, [2]string{c.what, "Run `raptorpack daemon stop`."})
		if r.Daemon.Error == "" {
			t.Errorf("daemon %+v", r.Daemon)
		}
	}
}

// The Rex plugin and the links are the normal install's.
func TestDoctorTrialBesideTheRexPlugin(t *testing.T) {
	normal, trial := newTrial(t)
	out, err := normal.setup("", onlyRex)
	runWant(t, out, err, "Installed: Rex plugin.")
	normal.link("/nonexistent", normal.binLink())
	r := trial.doctor()
	trial.problems(r)
	if r.Lua != (LuaReport{}) || len(r.Links) > 0 {
		t.Errorf("lua %+v, links %+v", r.Lua, r.Links)
	}
	if n := len(normal.doctor().Problems); n != 2 { // no daemon, and not in Rex
		t.Errorf("%d problems in the normal install", n)
	}
}

func TestDoctorJSON(t *testing.T) {
	h := newItemHome(t)
	h.doctorInstall()
	h.link("/nonexistent", h.binLink())
	editPut(t, filepath.Join(h.Snap(), "w1.seq"), "7 1000\n", 0o600)
	data, err := json.Marshal(h.doctorNow(hookBinary))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"lua":{"installed":"dev","loaded":"dev","dev":false}`,
		`"links":[{"path":"` + h.binLink() + `","target":"/nonexistent","missing":true}]`,
		`"snapshots":[{"name":"w1","heartbeat":1000,"stale":true}]`,
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%s is missing in %s", want, data)
		}
	}
}
