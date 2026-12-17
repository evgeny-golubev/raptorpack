package agent

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

func TestDetectProgram(t *testing.T) {
	for argv0, want := range map[string]Kind{
		"claude":                            Claude,
		"Claude":                            Claude,
		"/bin/claude":                       Claude,
		"/opt/homebrew/bin/codex":           Codex,
		"/Users/me/.local/bin/agy":          Agy,
		"AGY":                               Agy,
		"/usr/local/bin/pi":                 Pi,
		"opencode":                          OpenCode,
		"/x/node_modules/.bin/.opencode":    OpenCode,
		"/Users/me/.local/bin/cursor-agent": Cursor,
		"agent":                             Cursor,
		"claude-code":                       "",
		"/src/claude/run":                   "",
		"codex-helper":                      "",
		"agy-statusline.sh":                 "",
		"pip":                               "",
		"opencode2":                         "",
		"cursor":                            "",
		"agents":                            "",
		"nvim":                              "",
		"-zsh":                              "",
		"claude/":                           "",
		"":                                  "",
	} {
		// Only argv0 counts.
		p := rex.Process{Foreground: &rex.Proc{PID: 7, Argv0: argv0, Name: "claude", Path: "/bin/claude"}}
		if id, _ := Detect(p); id.Kind != want {
			t.Errorf("%q: got %q, want %q", argv0, id.Kind, want)
		}
	}
}

func TestDetectPane(t *testing.T) {
	shell := rex.Proc{PID: 2, Argv0: "-zsh", Cwd: "/home"}
	codex := rex.Proc{PID: 9, Argv0: "/bin/codex", Cwd: "/src"}
	claude := rex.Proc{PID: 7, Argv0: "claude"}
	git := rex.Proc{PID: 10, Argv0: "git", Cwd: "/src/sub"}

	for name, c := range map[string]struct {
		process rex.Process
		want    Identity
		cwd     string
	}{
		"nothing":              {},
		"a shell":              {process: rex.Process{Foreground: &shell}},
		"the child only":       {process: rex.Process{Foreground: &shell, Child: &claude}},
		"in front":             {rex.Process{Foreground: &codex, Ancestors: []rex.Proc{claude}}, Identity{Codex, 9, 0}, "/src"},
		"above a command":      {rex.Process{Foreground: &git, Ancestors: []rex.Proc{codex, claude, shell}}, Identity{Codex, 9, 0}, "/src"},
		"without its folder":   {rex.Process{Foreground: &git, Ancestors: []rex.Proc{claude, shell}}, Identity{Claude, 7, 0}, "/src/sub"},
		"without a foreground": {rex.Process{Ancestors: []rex.Proc{codex}}, Identity{Codex, 9, 0}, "/src"},
	} {
		if id, cwd := Detect(c.process); id != c.want || cwd != c.cwd {
			t.Errorf("%s: got %+v in %q", name, id, cwd)
		}
	}
}

func TestIsHub(t *testing.T) {
	for label, want := range map[string]bool{
		"Hub: codex · fix": true, "shell": false, "Sidecar: rex": false, "Hub:": false, "My Hub: x": false, "": false,
	} {
		if IsHub(label) != want {
			t.Errorf("%q: want %v", label, want)
		}
	}
}

func TestDetectHub(t *testing.T) {
	wrapper := rex.Process{Foreground: &rex.Proc{PID: 10, Argv0: "bash", Cwd: "/src"}}
	var login rex.Process // Rex's answer for a Hub pane
	if err := json.Unmarshal([]byte(`{"last_exit":null,
		"child":{"pid":61192,"user_id":0,"user":"root","name":"login","path":"/usr/bin/login"},
		"foreground":{"pid":61192,"user_id":0,"user":"root","name":"login","path":"/usr/bin/login"},"home":"/Users/me"}`), &login); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		process rex.Process
		running map[int]Process
		want    Identity
		cwd     string
	}{
		"wrapped":       {wrapper, map[int]Process{11: {10, 90, "tee"}, 12: {10, 100, "/opt/bin/codex"}}, Identity{Codex, 12, 100}, "/src"},
		"two agents":    {wrapper, map[int]Process{13: {10, 90, "pi"}, 12: {10, 100, "codex"}}, Identity{Codex, 12, 100}, "/src"},
		"no agent":      {process: wrapper, running: map[int]Process{11: {10, 90, "tee"}, 12: {99, 100, "claude"}}},
		"no process":    {running: map[int]Process{12: {0, 100, "claude"}}},
		"its own agent": {wrapper, map[int]Process{11: {10, 90, "node"}, 12: {11, 100, "codex"}}, Identity{}, ""},

		"under login": {login, map[int]Process{
			61192: {58293, 80, "/usr/bin/login"}, 61204: {61192, 90, "/x/raptorpack"}, 61820: {61204, 100, "claude"},
			100: {61820, 110, "codex"}, 101: {61820, 110, "/bin/zsh"}, 102: {101, 120, "pi"},
		}, Identity{Claude, 61820, 100}, ""},
		"right under login":     {login, map[int]Process{61204: {61192, 90, "claude"}, 100: {61204, 100, "codex"}}, Identity{Claude, 61204, 90}, ""},
		"not yet under login":   {login, map[int]Process{61204: {61192, 90, "/x/raptorpack"}}, Identity{}, ""},
		"too deep under login":  {login, map[int]Process{61204: {61192, 90, "/x/raptorpack"}, 61820: {61204, 100, "node"}, 100: {61820, 110, "codex"}}, Identity{}, ""},
		"under another's login": {login, map[int]Process{7: {1, 80, "login"}, 8: {7, 90, "/x/raptorpack"}, 9: {8, 100, "claude"}}, Identity{}, ""},
	} {
		if id, cwd := DetectHub(c.process, c.running); id != c.want || cwd != c.cwd {
			t.Errorf("%s: got %+v in %q", name, id, cwd)
		}
	}
}

func TestProcesses(t *testing.T) {
	before := time.Now()
	cmd := exec.Command("/bin/cat")
	cmd.Args = []string{"/with a space/codex", "-u"}
	stdin, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()
	child := cmd.Process.Pid

	all, err := Processes(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	got := all[child]
	if got.Parent != os.Getpid() || got.Argv0 != cmd.Args[0] || got.Started < before.Unix()-1 || got.Started > time.Now().Unix()+1 {
		t.Errorf("got %+v", got)
	}
	if _, ok := all[os.Getppid()]; !ok {
		t.Error("the parent isn't listed")
	}
	if one, err := Processes(t.Context(), child); err != nil || len(one) != 1 || one[child] != got {
		t.Errorf("alone: got %+v, %v", one, err)
	}
	if args, err := Args(t.Context(), child); err != nil || strings.TrimSpace(args) != "/with a space/codex -u" {
		t.Errorf("arguments %q, %v", args, err)
	}
	if none, err := Processes(t.Context(), 1<<30); err == nil { // over the highest PID
		t.Errorf("no process: got %+v", none)
	}
}

func TestFolder(t *testing.T) {
	for _, name := range []string{"plain", "é a\\b 漢"} {
		folder, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		folder = filepath.Join(folder, name)
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sleep", "60")
		cmd.Dir = folder
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		got, err := Folder(t.Context(), cmd.Process.Pid)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if err != nil || got != folder {
			t.Errorf("got %q and %v, want %q", got, err, folder)
		}
	}
	if got, err := Folder(t.Context(), 1<<30); err == nil {
		t.Errorf("no process: got %q", got)
	}
}

func TestParseProcesses(t *testing.T) {
	got := parseProcesses("    1     0 Thu Jan  1 00:01:40 1970     /sbin/launchd\n" +
		"   12    10 Tue Dec 15 19:33:39 2026     /a b/codex\n" +
		"   13    10 Tue Foo 15 19:33:39 2026     pi\n" +
		"   14    10\n" +
		"    x    10 Tue Dec 15 19:33:39 2026     pi\n")
	want := map[int]Process{1: {0, 100, "/sbin/launchd"}, 12: {10, 1797363219, "/a b/codex"}}
	if !maps.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}
