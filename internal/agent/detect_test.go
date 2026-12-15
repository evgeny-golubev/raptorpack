package agent

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

func startedAt(at int64) func(context.Context, int) (int64, error) {
	return func(context.Context, int) (int64, error) { return at, nil }
}

func noChildren(t *testing.T) func(context.Context, int) ([]rex.Proc, error) {
	return func(context.Context, int) ([]rex.Proc, error) {
		t.Error("looked for children")
		return nil, nil
	}
}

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
		id, _, err := Detect(t.Context(), p, startedAt(100))
		if err != nil || id.Kind != want {
			t.Errorf("%q: got %q, %v, want %q", argv0, id.Kind, err, want)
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
		"in front":             {rex.Process{Foreground: &codex, Ancestors: []rex.Proc{claude}}, Identity{Codex, 9, 100}, "/src"},
		"above a command":      {rex.Process{Foreground: &git, Ancestors: []rex.Proc{codex, claude, shell}}, Identity{Codex, 9, 100}, "/src"},
		"without its folder":   {rex.Process{Foreground: &git, Ancestors: []rex.Proc{claude, shell}}, Identity{Claude, 7, 100}, "/src/sub"},
		"without a foreground": {rex.Process{Ancestors: []rex.Proc{codex}}, Identity{Codex, 9, 100}, "/src"},
	} {
		id, cwd, err := Detect(t.Context(), c.process, startedAt(100))
		if err != nil || id != c.want || cwd != c.cwd {
			t.Errorf("%s: got %+v in %q, %v", name, id, cwd, err)
		}
	}
}

func TestReusedPID(t *testing.T) {
	p := rex.Process{Foreground: &rex.Proc{PID: 7, Argv0: "claude"}}
	first, _, _ := Detect(t.Context(), p, startedAt(100))
	same, _, _ := Detect(t.Context(), p, startedAt(100))
	next, _, _ := Detect(t.Context(), p, startedAt(200))
	if first != same || first == next {
		t.Errorf("got %+v, %+v, %+v", first, same, next)
	}
}

func TestUnknownStart(t *testing.T) {
	gone := errors.New("gone")
	p := rex.Process{Foreground: &rex.Proc{PID: 7, Argv0: "claude"}}
	started := func(context.Context, int) (int64, error) { return 0, gone }
	for name, detect := range map[string]func() (Identity, string, error){
		"pane":     func() (Identity, string, error) { return Detect(t.Context(), p, started) },
		"Hub pane": func() (Identity, string, error) { return DetectHub(t.Context(), p, noChildren(t), started) },
	} {
		if id, _, err := detect(); !errors.Is(err, gone) || id != (Identity{Kind: Claude, PID: 7}) {
			t.Errorf("%s: got %+v, %v", name, id, err)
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
	listing := func(out string) func(context.Context, int) ([]rex.Proc, error) {
		return func(_ context.Context, pid int) ([]rex.Proc, error) {
			if pid != 10 {
				t.Errorf("children of %d", pid)
			}
			return parseChildren(out, pid), nil
		}
	}

	id, cwd, err := DetectHub(t.Context(), wrapper, listing("   11    10 tee /tmp/out\n   12    10 /opt/bin/codex --full-auto\n"), startedAt(100))
	if err != nil || id != (Identity{Codex, 12, 100}) || cwd != "/src" {
		t.Errorf("wrapped: got %+v in %q, %v", id, cwd, err)
	}

	id, cwd, err = DetectHub(t.Context(), wrapper, listing("   11    10 tee claude\n   12    99 claude\n"), startedAt(100))
	if err != nil || id != (Identity{}) || cwd != "" {
		t.Errorf("no agent: got %+v in %q, %v", id, cwd, err)
	}

	direct := rex.Process{Foreground: &rex.Proc{PID: 5, Argv0: "claude"}}
	id, _, err = DetectHub(t.Context(), direct, noChildren(t), startedAt(100))
	if err != nil || id != (Identity{Claude, 5, 100}) {
		t.Errorf("in front: got %+v, %v", id, err)
	}

	if id, _, err = DetectHub(t.Context(), rex.Process{}, noChildren(t), startedAt(100)); err != nil || id != (Identity{}) {
		t.Errorf("no process: got %+v, %v", id, err)
	}

	broken := errors.New("no ps")
	failing := func(context.Context, int) ([]rex.Proc, error) { return nil, broken }
	if id, _, err = DetectHub(t.Context(), wrapper, failing, startedAt(100)); !errors.Is(err, broken) || id != (Identity{}) {
		t.Errorf("failing: got %+v, %v", id, err)
	}
}

func TestParseChildren(t *testing.T) {
	got := parseChildren("  110     1 /sbin/launchd\n   12    10 /opt/bin/codex --full-auto 10\n   13   100 pi\n   14    10\nx 10 pi\n", 10)
	if want := []rex.Proc{{PID: 12, Argv0: "/opt/bin/codex"}}; !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestParseStarted(t *testing.T) {
	for out, want := range map[string]int64{
		"Thu Jan  1 00:01:40 1970    \n": 100,
		"Tue Dec 15 19:33:39 2026    \n": 1797363219,
	} {
		if got, err := parseStarted(out); err != nil || got != want {
			t.Errorf("%q: got %d, %v", out, got, err)
		}
	}
	if _, err := parseStarted(""); err == nil {
		t.Error("empty output: no error")
	}
}
