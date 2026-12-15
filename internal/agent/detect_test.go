package agent

import (
	"maps"
	"os"
	"os/exec"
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
	for name, c := range map[string]struct {
		process rex.Process
		running map[int]Process
		want    Identity
		cwd     string
	}{
		"wrapped":    {wrapper, map[int]Process{11: {10, 90, "tee"}, 12: {10, 100, "/opt/bin/codex"}}, Identity{Codex, 12, 100}, "/src"},
		"two agents": {wrapper, map[int]Process{13: {10, 90, "pi"}, 12: {10, 100, "codex"}}, Identity{Codex, 12, 100}, "/src"},
		"no agent":   {process: wrapper, running: map[int]Process{11: {10, 90, "tee"}, 12: {99, 100, "claude"}}},
		"no process": {running: map[int]Process{12: {0, 100, "claude"}}},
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
