package transcript

import (
	"fmt"
	"strings"
	"testing"
)

func TestCommandRan(t *testing.T) {
	t.Setenv("HOME", "/Users/me")
	for _, c := range []struct {
		name string
		run  commandRun
		log  string // who|kind|text|detail
	}{
		{"a command", commandRun{Command: "cd /src/app && rm -rf /src/app/.tmp"}, "main|cmd|rm -rf .tmp|"},
		{"a described one", commandRun{Command: "d=~/out; python3 sum.py", Description: "Sum up\nall"},
			"main|cmd|Sum up|d=~/out; python3 sum.py"},
		{"a read", commandRun{Command: "git status"}, "main|explore|git status|"},
		{"a described read", commandRun{Command: "ls /a", Description: "List it"}, "main|explore|List it|ls /a"},
		{"a test", commandRun{Command: "cd /a && npm test | tail", Description: "Test it"}, "main|test_ok|npm test|"},
		{"a failed test", commandRun{Command: "npm test", Description: "Test it", Failed: true, Error: "1 failed"}, "main|error|✗ npm test|"},
		{"a failure", commandRun{Command: "make lint", Failed: true}, "main|error|✗ make lint|"},
		{"a described failure", commandRun{Command: "make lint", Description: "Lint", Failed: true}, "main|error|✗ Lint|make lint"},
		{"a wait", commandRun{Command: "sleep 5"}, ""},
		{"a failed wait", commandRun{Command: "sleep 5", Failed: true}, "main|error|✗ sleep 5|"},
		{"nothing", commandRun{Command: "true"}, ""},
		{"a rename", commandRun{Command: `rex session rename "$REX_SESSION" foo`, Description: "Name session"}, ""},
		{"no command", commandRun{}, ""},
		{"in the log already", commandRun{Command: "cat a", Logged: true}, ""},
		{"a failure in the log already", commandRun{Command: "cat a", Failed: true, Logged: true}, ""},
	} {
		s := NewState("test")
		s.Root = "/src/app"
		s.commandRan(c.run)
		equal(t, c.name, logText(s), c.log)
		failures := 0
		if c.run.Failed {
			failures = 1
		}
		equal(t, c.name+": failures", len(s.Failures), failures)
	}
}

func TestCommandsAreMasked(t *testing.T) {
	s := NewState("test")
	s.commandRan(commandRun{Command: "API_KEY=abc go test ./...", Failed: true, Error: "\nexit 1: token=abc is wrong\nmore"})
	s.commandRan(commandRun{Command: "deploy --token abc", Description: "Deploy"})
	s.commandRan(commandRun{Command: "deploy --token abc", Failed: true})
	s.addTest("PASSWORD=abc vitest", true)
	s.commandRan(commandRun{Command: "./get", Description: "Get https://me:abc@x.example/?token=abc&b=1"})

	equal(t, "a test", s.Tests[0], TestRun{Command: "API_KEY=••• go test ./..."})
	equal(t, "a parser's test", s.Tests[1], TestRun{Command: "PASSWORD=••• vitest", OK: true})
	equal(t, "a failure", s.Failures[0], Failure{Command: "API_KEY=••• go test ./...", Error: "exit 1: token=••• is wrong"})
	equal(t, "the log", logText(s), strings.Join([]string{
		"main|error|✗ API_KEY=••• go test ./...|",
		"main|cmd|Deploy|deploy --token •••",
		"main|error|✗ deploy --token •••|",
		"main|cmd|Get https://•••@x.example/?token=•••&b=1|./get",
	}, "\n"))
}

func TestLog(t *testing.T) {
	s := NewState("test")
	s.log("agent", "\n one \ntwo", "")
	s.At = "2026-12-11T10:00:00Z"
	s.log("main", "x", "web")
	equal(t, "without a time", s.Log[0], LogEntry{ID: 1, Who: "agent", Text: "one"})
	equal(t, "with one", s.Log[1], LogEntry{ID: 2, At: 1796983200, Who: "main", Text: "x", Kind: "web"})
}

func TestGate(t *testing.T) {
	g := newGate()
	g.check(Decision{"accept", "config", "classifier"}, "Bash", ToolInput{Command: "cd /a && npm test"}, false)
	g.check(Decision{"accept", "config", ""}, "Read", ToolInput{FilePath: "/r/a.lua"}, false)
	g.check(Decision{"accept", "user_temporary", ""}, "WebFetch", ToolInput{URL: "https://a.example"}, false)
	g.check(Decision{"reject", "user_reject", ""}, "Bash", ToolInput{Command: "curl -H 'Authorization: Bearer abc' x"}, false)
	g.check(Decision{"accept", "config", ""}, "Read", ToolInput{FilePath: "/r/b.lua"}, true)

	equal(t, "total", g.Total, 5)
	equal(t, "verdicts", fmt.Sprint(g.Verdicts), "map[allowed:2 classifier:1 denied:1 you:1]")
	equal(t, "families", fmt.Sprint(g.Families), "map[file:2 other:1 shell:2]")
	equal(t, "a command", g.Checks[0], Check{Verdict: "classifier", Family: "shell", Tool: "Bash", Target: "npm test"})
	equal(t, "a subagent's", g.Checks[4], Check{Verdict: "allowed", Family: "file", Tool: "Read", Target: "/r/b.lua", Sub: true})
	if strings.Contains(g.Checks[3].Target, "abc") {
		t.Errorf("a secret in %q", g.Checks[3].Target)
	}
}

func TestBackgroundTasks(t *testing.T) {
	s := NewState("test")
	start := func(minute int, id, tool string, in ToolInput, timeoutMS int64, persistent bool) {
		s.At = fmt.Sprintf("1970-01-01T00:%02d:00Z", minute)
		s.taskStarted(id, tool, in, timeoutMS, persistent)
	}
	running := func(now int64, ages ...int64) string {
		var names []string
		for _, task := range RunningTasks(s.TasksBG, now, ages) {
			names = append(names, task.Name)
		}
		return strings.Join(names, ", ")
	}
	start(1, "bt1", "Bash", ToolInput{Command: "TOKEN=abc ./batch.sh all"}, 0, false)
	start(2, "mt2", "Monitor", ToolInput{Description: "Watch the batch"}, 600000, false)

	equal(t, "newest first", running(300, 240, 180), "Watch the batch, TOKEN=••• ./batch.sh all")
	equal(t, "a monitor ends at its timeout", running(721, 661, 601), "TOKEN=••• ./batch.sh all")
	equal(t, "and not before", running(720, 600), "Watch the batch")
	equal(t, "only with a live shell", running(300, 180), "Watch the batch")
	equal(t, "matched by its start", running(300, 250), "TOKEN=••• ./batch.sh all")
	equal(t, "no shell near it", running(300, 251, 10), "")
	equal(t, "no shells", running(300), "")

	start(2, "mt4", "Monitor", ToolInput{Description: "Poll with token=abc"}, 0, false)
	equal(t, "a monitor, masked", s.TasksBG["mt4"].Name, "Poll with token=•••")
	delete(s.TasksBG, "mt4")

	start(2, "mt3", "Monitor", ToolInput{}, 600000, true)
	equal(t, "a persistent one has no timeout", s.TasksBG["mt3"].Expires, 0)
	equal(t, "two need two shells", running(300, 180), "Watch the batch")
	equal(t, "at the same time", running(300, 180, 181), "Watch the batch, monitor")
}

func TestHubTasks(t *testing.T) {
	for command, want := range map[string]bool{
		"until ! rex do hub_status id=agy-1 | grep -q running; do sleep 20; done": true,
		"rex do --json hub_read id=agy-1":                                         true,
		"raptorpack hub read agy-1":                                               true,
		"cd /a && /opt/homebrew/bin/raptorpack hub run codex 'Review' --wait":     true,
		`"/Users/me/my bin/raptorpack" wait 42`:                                   true,
		`while [ "$(raptorpack hub status agy-1)" = running ]; do sleep 5; done`:  true,
		"raptorpack wait t7 --json":                                               true,
		`raptorpack ask codex-1 "Is it done; or not?" --wait 60`:                  true,
		"raptorpack ask codex-1 'Two\nlines & more' --wait 60":                    true,
		`raptorpack ask codex-1 It\'s\ done --wait`:                               true,
		"raptorpack ask --wait 60 codex-1 hi":                                     true,

		"npm test":                       false,
		"wait":                           false,
		"sleep 5 & wait $!":              false,
		"rex do tasks_list":              false,
		"rex do tasks_list; ls hub_x":    false,
		"cd ~/raptorpack\nwait":          false,
		"raptorpack status":              false,
		`raptorpack ask codex-1 "Done?"`: false,
		`raptorpack ask codex-1 "Do I need --wait?"`: false,
		`raptorpack ask codex-1 "Done?"; x --wait`:   false,
	} {
		s := NewState("test")
		s.taskStarted("b1", "Bash", ToolInput{Command: command}, 0, false)
		equal(t, command, s.TasksBG["b1"].Hub, want)
	}
}
