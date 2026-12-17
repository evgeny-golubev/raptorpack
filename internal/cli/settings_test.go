package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/pane"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func settingsRun(args ...string) (code int, stdout, stderr string) {
	var out, failed strings.Builder
	code = Main(args, strings.NewReader(""), &out, &failed)
	return code, out.String(), failed.String()
}

func TestSettingsArguments(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	for _, command := range []string{"settings", "install-leaf"} {
		usage := "Usage: raptorpack " + command + " [--session id] [--block id]"
		for _, c := range []struct {
			args   string
			code   int
			stderr string
		}{
			{"--help", 0, usage},
			{"more", 2, usage},
			{"--nope", 2, usage},
			{"", 1, "raptorpack " + command + ": $REX_BLOCK isn't set"},
		} {
			code, stdout, stderr := settingsRun(append([]string{command}, strings.Fields(c.args)...)...)
			if code != c.code || stdout != "" {
				t.Errorf("%s %s: %d, %q", command, c.args, code, stdout)
			}
			check(t, command+" "+c.args, stderr, c.stderr)
		}
	}
}

func TestSettingsFloat(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	session := s.AddSession("work")
	_, one := s.AddTab(session, "one")
	two, _ := s.AddTab(session, "two") // the shown one
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	running := false
	t.Cleanup(func() {
		cancel()
		if running {
			if err := <-ended; err != nil {
				t.Error(err)
			}
		}
	})
	starts := sidecarStub(t, func() {
		running = true
		go func() { ended <- daemon.Run(ctx, p, version, false) }()
		// The socket's file is there a moment before the daemon listens.
		testenv.Eventually(t, "the daemon", func() bool {
			conn, err := net.Dial("unix", p.Socket())
			if err == nil {
				_ = conn.Close()
			}
			return err == nil
		})
	})

	open := func(command string, args ...string) (tab, label, program string) {
		t.Helper()
		if code, stdout, stderr := settingsRun(append([]string{command}, args...)...); code != 0 || stdout+stderr != "" {
			t.Fatalf("%s %v: %d, %q, %q", command, args, code, stdout, stderr)
		}
		calls := s.Calls("session.new_layer")
		var p struct {
			Window string `json:"window_id"`
			Layout struct {
				Block struct {
					Label   string
					Options struct{ Command []string }
				}
			}
		}
		if err := json.Unmarshal(calls[len(calls)-1].Payload, &p); err != nil {
			t.Fatal(err)
		}
		words := p.Layout.Block.Options.Command
		return p.Window, p.Layout.Block.Label, strings.Join(words[len(words)-2:], " ")
	}
	// A daemon that just started isn't connected to Rex yet.
	if tab, label, program := open("settings", "--session", session); tab != two || label != "raptorpack: Settings" || program != "pane settings" {
		t.Errorf("over %s, %q runs %q", tab, label, program)
	}
	t.Setenv("REX_BLOCK", one)
	if tab, label, program := open("install-leaf"); tab == two || label != "View: Install leaf" || program != "view --install-leaf" {
		t.Errorf("over %s, %q runs %q", tab, label, program)
	}
	if code, _, stderr := settingsRun("settings", "--block", "block:none"); code != 1 || stderr != "raptorpack settings: the tab wasn't found\n" {
		t.Errorf("a pane that isn't there: %d, %q", code, stderr)
	}
	if *starts != 1 {
		t.Errorf("%d starts", *starts)
	}
}

func TestPluginsForTheSettings(t *testing.T) {
	s := pluginTest(t)
	pluginFolder(t, s.Plugin("notes"), "notes", "Notes")
	pluginWrite(t, s.Settings(), `plugins = ["notes", "gone"]`, 0o644)
	got, err := s.forSettings()
	want := []pane.Plugin{
		{Name: "notes", Title: "Notes", Enabled: true},
		{Name: "gone", Enabled: true, Error: `the plugin "gone" isn't installed`},
		{Name: "changes", Title: "Changes"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if err := errors.Join(os.RemoveAll(s.Plugins()), os.WriteFile(filepath.Join(s.Config, "plugins"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.forSettings(); err == nil {
		t.Error("no error without a folder to read")
	}
}
