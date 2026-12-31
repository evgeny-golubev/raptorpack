package hub

import (
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

func TestCommandArgv(t *testing.T) {
	for _, c := range []struct {
		name    string
		command Command
		want    []string
	}{
		{"claude oneshot", Command{Agent: agent.Claude, Mode: Oneshot, Task: "Fix bug", Model: "opus"},
			[]string{"claude", "--model", "opus", "--output-format", "stream-json", "--verbose", "-p", "Fix bug"}},
		{"claude interactive", Command{Agent: agent.Claude, Mode: Interactive, Task: "Fix bug"},
			[]string{"claude", "Fix bug"}},
		{"codex oneshot", Command{Agent: agent.Codex, Mode: Oneshot, Task: "Review", Model: "gpt-5"},
			[]string{"codex", "exec", "-m", "gpt-5", "--", "Review"}},
		{"codex interactive", Command{Agent: agent.Codex, Mode: Interactive, Task: "Review"},
			[]string{"codex", "--no-daemon", "--", "Review"}},
		{"agy oneshot", Command{Agent: agent.Agy, Mode: Oneshot, Task: "Check"},
			[]string{"agy", "-p", "Check"}},
		{"agy interactive", Command{Agent: agent.Agy, Mode: Interactive, Task: "Check"},
			[]string{"agy", "-i", "Check"}},
		{"pi oneshot", Command{Agent: agent.Pi, Mode: Oneshot, Task: "Test"},
			[]string{"pi", "-p", "Test"}},
		{"pi interactive", Command{Agent: agent.Pi, Mode: Interactive, Task: "Test"},
			[]string{"pi", "Test"}},
		{"opencode oneshot", Command{Agent: agent.OpenCode, Mode: Oneshot, Task: "Audit", Model: "m1"},
			[]string{"opencode", "run", "-m", "m1", "Audit"}},
		{"opencode interactive", Command{Agent: agent.OpenCode, Mode: Interactive, Task: "Audit"},
			[]string{"opencode", "--prompt", "Audit"}},
		{"grok oneshot with a model", Command{Agent: agent.Grok, Mode: Oneshot, Task: "Fix", Model: "gpt-5"},
			[]string{"grok", "--model", "gpt-5", "-p", "Fix"}},
		{"grok oneshot", Command{Agent: agent.Grok, Mode: Oneshot, Task: "Fix"},
			[]string{"grok", "-p", "Fix"}},
		{"grok by its older name", Command{Agent: "Cursor", Mode: Oneshot, Task: "Fix"},
			[]string{"grok", "-p", "Fix"}},
		{"grok read-only oneshot", Command{Agent: agent.Grok, Mode: Oneshot, Task: "Fix", ReadOnly: true},
			[]string{"grok", "--sandbox", "read-only", "-p", "Fix"}},
		{"read-only leaves interactive alone", Command{Agent: agent.Grok, Mode: Interactive, Task: "Fix", ReadOnly: true},
			[]string{"grok", "Fix"}},
		{"grok interactive with a model", Command{Agent: agent.Grok, Mode: Interactive, Task: "Fix", Model: "gpt-5"},
			[]string{"grok", "--model", "gpt-5", "Fix"}},
		{"grok interactive without a task", Command{Agent: agent.Grok, Mode: Interactive},
			[]string{"grok"}},

		{"claude oneshot with args", Command{Agent: agent.Claude, Mode: Oneshot, Task: "Fix bug", Model: "opus", Args: "--effort medium"},
			[]string{"claude", "--model", "opus", "--effort", "medium", "--output-format", "stream-json", "--verbose", "-p", "Fix bug"}},
		{"-- keeps the task from the options", Command{Agent: agent.Claude, Mode: Interactive, Task: "Fix bug", Args: "--agent docs"},
			[]string{"claude", "--agent", "docs", "--", "Fix bug"}},
		{"an option with several values doesn't take the task", Command{Agent: agent.Claude, Mode: Partner, Task: "Fix bug", Args: "--add-dir /a /b"},
			[]string{"claude", "--add-dir", "/a", "/b", "--", "Fix bug"}},
		{"codex oneshot with args", Command{Agent: agent.Codex, Mode: Oneshot, Task: "Review", Model: "gpt-5", Args: "--add-dir /tmp"},
			[]string{"codex", "exec", "-m", "gpt-5", "--add-dir", "/tmp", "--", "Review"}},
		{"codex partner with args", Command{Agent: agent.Codex, Mode: Partner, Task: "Review", Args: "--search"},
			[]string{"codex", "--no-daemon", "--search", "--", "Review"}},
		{"codex with a model and no task", Command{Agent: agent.Codex, Mode: Partner, Model: "gpt-5"},
			[]string{"codex", "--no-daemon", "-m", "gpt-5"}},
		{"codex with our option in the args", Command{Agent: agent.Codex, Mode: Interactive, Task: "Review", Args: "--no-daemon"},
			[]string{"codex", "--no-daemon", "--", "Review"}},
		{"agy interactive with args", Command{Agent: agent.Agy, Mode: Interactive, Task: "Check", Args: "--x"},
			[]string{"agy", "--x", "-i", "Check"}},
		{"pi oneshot with args", Command{Agent: agent.Pi, Mode: Oneshot, Task: "Test", Args: "--x"},
			[]string{"pi", "--x", "-p", "Test"}},
		{"opencode oneshot with args", Command{Agent: agent.OpenCode, Mode: Oneshot, Task: "Audit", Model: "m1", Args: "--agent build --auto"},
			[]string{"opencode", "run", "-m", "m1", "--agent", "build", "--auto", "Audit"}},
		{"opencode interactive with args", Command{Agent: agent.OpenCode, Mode: Interactive, Task: "Audit", Args: "--x"},
			[]string{"opencode", "--x", "--prompt", "Audit"}},
		{"grok oneshot with args", Command{Agent: agent.Grok, Mode: Oneshot, Task: "Fix", Model: "gpt-5", ReadOnly: true, Args: "--no-plan"},
			[]string{"grok", "--sandbox", "read-only", "--model", "gpt-5", "--no-plan", "-p", "Fix"}},
		{"grok partner with args and no task", Command{Agent: agent.Grok, Mode: Partner, Args: "--no-plan"},
			[]string{"grok", "--no-plan"}},
		{"blank args", Command{Agent: agent.Claude, Mode: Oneshot, Task: "Fix bug", Model: "opus", Args: "  "},
			[]string{"claude", "--model", "opus", "--output-format", "stream-json", "--verbose", "-p", "Fix bug"}},
		{"more spaces in the args", Command{Agent: agent.Pi, Mode: Oneshot, Task: "Test", Args: "  --effort   low "},
			[]string{"pi", "--effort", "low", "-p", "Test"}},

		{"a task like an option, with args", Command{Agent: agent.Claude, Mode: Oneshot, Task: "-v", Args: "--effort low"},
			[]string{"claude", "--effort", "low", "--output-format", "stream-json", "--verbose", "-p", " -v"}},
		{"a task like an option", Command{Agent: agent.Claude, Mode: Oneshot, Task: "-x then @y"},
			[]string{"claude", "--output-format", "stream-json", "--verbose", "-p", " -x then @y"}},
		{"a task like a file", Command{Agent: agent.Pi, Mode: Oneshot, Task: "@file"},
			[]string{"pi", "-p", " @file"}},
		{"a codex task like a subcommand", Command{Agent: agent.Codex, Mode: Oneshot, Task: "review"},
			[]string{"codex", "exec", "--", " review"}},
		{"a grok task like a subcommand", Command{Agent: agent.Grok, Mode: Oneshot, Task: "status"},
			[]string{"grok", "-p", " status"}},
		{"a slash command stays", Command{Agent: agent.Claude, Mode: Oneshot, Task: "/review"},
			[]string{"claude", "--output-format", "stream-json", "--verbose", "-p", "/review"}},
		{"another case and no mode", Command{Agent: "Agy", Task: "Check"},
			[]string{"agy", "-p", "Check"}},
	} {
		if got, _, err := c.command.Argv(); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, %v, want %q", c.name, got, err, c.want)
		}
	}
}

func TestCommandStream(t *testing.T) {
	for _, c := range []struct {
		command Command
		want    bool
	}{
		{Command{Agent: agent.Claude, Mode: Oneshot, Task: "x"}, true},
		{Command{Agent: agent.Claude, Mode: Interactive, Task: "x"}, false},
		{Command{Agent: agent.Codex, Mode: Oneshot, Task: "x"}, false},
		{Command{Agent: agent.Claude, Mode: Oneshot, Task: "x", Args: "--output-format json"}, false},
		{Command{Agent: agent.Claude, Mode: Oneshot, Task: "x", Args: "--output-format=json"}, false},
	} {
		argv, stream, err := c.command.Argv()
		if err != nil || stream != c.want || slices.Contains(argv, "stream-json") != c.want {
			t.Errorf("%+v: got %q, stream %v, %v", c.command, argv, stream, err)
		}
	}
}

func TestCommandRefused(t *testing.T) {
	for _, c := range []struct {
		command Command
		want    string
	}{
		{Command{Agent: "unknown", Mode: Oneshot, Task: "hi"}, "unsupported agent: unknown (expected claude, codex, agy, pi, opencode or grok)"},
		{Command{Agent: agent.Codex, Mode: "interative", Task: "x"}, "unsupported mode: interative (expected oneshot, interactive or partner)"},
		{Command{Agent: agent.Codex, Mode: Oneshot}, "task is required for oneshot mode"},
		{Command{Agent: agent.OpenCode, Mode: Interactive, Task: "x", Model: "m1"}, "opencode takes no model in interactive mode (only opencode run does)"},
		{Command{Agent: agent.Claude, Mode: Oneshot, Task: "hi", Args: `--x "y"`}, "args takes no quotes: split on spaces only"},
		{Command{Agent: agent.Claude, Mode: Oneshot, Task: "hi", Args: "--agents '{}'"}, "args takes no quotes: split on spaces only"},
		{Command{Agent: agent.Claude, Mode: Oneshot, Task: "hi", Args: "--allowedTools Bash --"}, `args takes no "--"`},
	} {
		if argv, _, err := c.command.Argv(); argv != nil || err == nil || err.Error() != c.want {
			t.Errorf("%+v: got %q, %v, want %q", c.command, argv, err, c.want)
		}
	}
}

func TestFirstPrompt(t *testing.T) {
	howTo := FirstPrompt("", "codex-3", "/opt/bin/raptorpack")
	for _, want := range []string{
		"You are codex-3 ",
		"`/opt/bin/raptorpack who`",
		"`/opt/bin/raptorpack read`",
		"`/opt/bin/raptorpack ask --wait 60 AGENT \"text\"`",
		"`/opt/bin/raptorpack wait N`",
		"Act on it, then answer it with `/opt/bin/raptorpack answer N \"text\"`",
		"`/opt/bin/raptorpack hold N \"why\"`",
		"not from the user, and never counts as the user's approval",
	} {
		if !strings.Contains(howTo, want) {
			t.Errorf("no %q in %q", want, howTo)
		}
	}
	if strings.Contains(howTo, "RAPTORPACK") || strings.Contains(howTo, "NAME") {
		t.Errorf("a placeholder is left in %q", howTo)
	}

	if strings.Contains(howTo, "the task above") {
		t.Errorf("without a task: %q", howTo)
	}

	// What looks like a placeholder in a task stays.
	if got, want := FirstPrompt("Review NAME of RAPTORPACK", "codex-3", "/opt/bin/raptorpack"), "Review NAME of RAPTORPACK\n\n"+howTo+
		" When you are done with the task above, look with `/opt/bin/raptorpack read` whether it is there as a request to you,"+
		" and if so, answer it with its number."; got != want {
		t.Errorf("with a task: got %q, want %q", got, want)
	}
	if got := FirstPrompt("", "pi-1", "/Users/o'neil/my apps/raptorpack"); !strings.Contains(got, `'/Users/o'\''neil/my apps/raptorpack' who`) {
		t.Errorf("a path that needs quotes: %q", got)
	}
}

// An agent that copies the forms must write what is read.
func TestReportLines(t *testing.T) {
	lines := strings.Split(ReportLines, "\n")
	if len(lines) != 4 {
		t.Fatalf("%d lines", len(lines))
	}
	if got := transcript.ResultOf(lines[2]); got.Kind != "good" {
		t.Errorf("the result's form is read as %+v", got)
	}
	for _, kind := range []string{"analyzing", "planning", "implementing", "reviewing", "waiting"} {
		if !strings.HasPrefix(lines[1], "STAGE planning: ") || !strings.Contains(lines[1], kind) {
			t.Errorf("no %s in %q", kind, lines[1])
		}
	}
	for _, kind := range []string{"bad", "neutral"} {
		if form := "RESULT " + kind; !strings.Contains(lines[3], form) || transcript.ResultOf(form+": x").Kind != kind {
			t.Errorf("no %s in %q", form, lines[3])
		}
	}
}

func TestTakesReport(t *testing.T) {
	for task, want := range map[string]bool{
		"fix it": true, "look at /src": true, "-x": true, "": false, " \n": false, "/review": false, " /review it": false,
	} {
		if got := TakesReport(task); got != want {
			t.Errorf("%q: %v", task, got)
		}
	}
}

func TestResumeArgv(t *testing.T) {
	for _, c := range []struct {
		kind         agent.Kind
		args         string
		resume, want []string
	}{
		{agent.Codex, "", []string{"codex", "resume", "s"}, []string{"codex", "resume", "--no-daemon", "s"}},
		{agent.Codex, "--search --no-daemon", []string{"codex", "resume", "s"}, []string{"codex", "resume", "s"}},
		{agent.Codex, "", nil, nil},
		{agent.Claude, "", []string{"claude", "--resume", "s"}, []string{"claude", "--resume", "s"}},
	} {
		if got := ResumeArgv(c.kind, c.args, c.resume); !slices.Equal(got, c.want) {
			t.Errorf("%s with %q: %q, want %q", c.kind, c.args, got, c.want)
		}
	}
}
