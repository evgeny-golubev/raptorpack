package pond

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const jobsNow = 1000

// tree is ps's processes as {pid, parent, age, argv0}.
func jobTree(procs ...[4]any) map[int]agent.Process {
	running := map[int]agent.Process{}
	for _, p := range procs {
		running[p[0].(int)] = agent.Process{Parent: p[1].(int), Started: jobsNow - int64(p[2].(int)), Argv0: p[3].(string)}
	}
	return running
}

func claudeJobTree() map[int]agent.Process {
	return jobTree(
		[4]any{10, 1, 0, "claude"},
		[4]any{11, 10, 90, "/bin/zsh"},
		[4]any{12, 11, 0, "/bin/bash"},
		[4]any{13, 12, 0, "/Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild"},
		[4]any{14, 10, 0, "/bin/zsh"},
		[4]any{15, 14, 0, "tail"},
		[4]any{16, 14, 0, "ugrep"},
		[4]any{17, 10, 0, "-zsh"},
		[4]any{18, 17, 0, "sleep"},
		[4]any{19, 10, 0, "node"},
		[4]any{20, 10, 0, "caffeinate"},
		[4]any{21, 10, 0, "/bin/sh"},
		[4]any{22, 21, 0, "/usr/bin/git"},
	)
}

func TestJobsOf(t *testing.T) {
	found := jobsOf(10, claudeJobTree(), nil, jobsNow, agent.Claude)
	if len(found) != 3 {
		t.Fatalf("jobs, without MCP servers or helpers: %+v", found)
	}
	want := []job{
		{name: "xcodebuild", kind: "program", detail: "Claude's shell", age: 90, state: busy},
		{name: "monitor", kind: "monitor", detail: "watching output", state: busy},
		{name: "waiting", kind: "shell", detail: "Claude's shell", state: asleep},
	}
	for i, w := range want {
		if found[i] != w {
			t.Errorf("job %d = %+v, want %+v", i, found[i], w)
		}
	}
	codex := jobsOf(10, claudeJobTree(), nil, jobsNow, agent.Codex)
	if got := codex[0].detail; got != "Codex's shell" {
		t.Errorf("named for its agent: %q", got)
	}
	if len(codex) != 4 || codex[3].name != "git" {
		t.Errorf("only a Claude's sh is its own helper: %+v", codex)
	}
	plain := jobsOf(10, jobTree([4]any{30, 10, 5, "(bash)"}), nil, jobsNow, agent.Claude)
	if len(plain) != 1 || plain[0].name != "shell" || plain[0].state != busy {
		t.Errorf("an exiting shell with nothing in it: %+v", plain)
	}
	if got := jobsOf(99, claudeJobTree(), nil, jobsNow, agent.Claude); got != nil {
		t.Errorf("another agent's: %+v", got)
	}
}

func TestJobMonitors(t *testing.T) {
	watch := []transcript.BackgroundTask{{ID: "m1", Name: "errors in deploy.log", At: 900, Expires: 2000, Monitor: true}}
	monitored := func(age int, monitors []transcript.BackgroundTask) job {
		running := jobTree([4]any{30, 10, age, "/bin/zsh"}, [4]any{31, 30, 0, "sleep"})
		return jobsOf(10, running, monitors, jobsNow, agent.Claude)[0]
	}
	got := monitored(100, watch)
	if want := (job{name: "errors in deploy.log", kind: "monitor", detail: "Claude's monitor", age: 100, state: busy}); got != want {
		t.Errorf("a shell started as a monitor was recorded = %+v, want %+v", got, want)
	}
	expired := []transcript.BackgroundTask{{ID: "m1", Name: "x", At: 900, Expires: 950, Monitor: true}}
	persistent := []transcript.BackgroundTask{{ID: "m1", Name: "forever", At: 900, Monitor: true}}
	for name, c := range map[string]struct {
		age      int
		monitors []transcript.BackgroundTask
		want     string
	}{
		"an expired monitor":              {100, expired, "waiting"},
		"a shell started at another time": {150, watch, "waiting"},
		"no transcript":                   {100, nil, "waiting"},
		"a monitor without an expiry":     {100, persistent, "forever"},
		"ten seconds apart":               {110, watch, "errors in deploy.log"},
	} {
		if got := monitored(c.age, c.monitors).name; got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	two := jobsOf(10, jobTree([4]any{30, 10, 100, "/bin/zsh"}, [4]any{32, 10, 99, "/bin/zsh"}), []transcript.BackgroundTask{
		{ID: "a", Name: "first", At: 900, Expires: 2000, Monitor: true},
		{ID: "b", Name: "second", At: 901, Expires: 2000, Monitor: true},
	}, jobsNow, agent.Claude)
	if len(two) != 2 || two[0].name != "first" || two[1].name != "second" {
		t.Errorf("the monitor closest in time, each for one shell: %+v", two)
	}
}

func jobLines(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

var monitorStream = jobLines(
	`{"type":"api-request","tools":[{"name":"Monitor"}],"timeoutMs":1}`,
	`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"m1","name":"Monitor","input":{"description":"CI checks","command":"secret"}}]}}`,
	`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b1","name":"Bash","input":{"command":"ls","timeout":5}}]}}`,
	`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b1"}]},"timestamp":"2026-11-03T10:00:00Z","toolUseResult":{"timeoutMs":9}}`,
	`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"m1"}]},"timestamp":"2026-11-03T10:00:00.5Z","toolUseResult":{"taskId":"t","timeoutMs":60000}}`,
)

func writeTranscript(t *testing.T, path, text string, flag int) {
	t.Helper()
	f, err := os.OpenFile(path, flag|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestJobsReadMonitors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	j := newJobs()
	writeTranscript(t, path, monitorStream[:90], os.O_TRUNC)
	if got := j.monitors(path); len(got) != 0 {
		t.Errorf("half a transcript: %+v", got)
	}
	writeTranscript(t, path, monitorStream[90:], os.O_APPEND)
	got := j.monitors(path)
	at := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC).Unix()
	if len(got) != 1 || got[0].Name != "CI checks" || got[0].At != at || got[0].Expires != at+60 {
		t.Fatalf("only monitors, read on across writes: %+v", got)
	}
	if strings.Contains(got[0].Name, "secret") {
		t.Error("the command isn't kept")
	}

	writeTranscript(t, path, jobLines(`{"type":"user","message":{"content":"hi"}}`), os.O_TRUNC)
	if got := j.monitors(path); len(got) != 0 {
		t.Errorf("a cut transcript is read again: %+v", got)
	}
	if got := j.monitors(filepath.Join(t.TempDir(), "gone.jsonl")); got != nil || len(j.readers) != 1 {
		t.Errorf("a missing transcript: %+v, %d readers", got, len(j.readers))
	}
}

func TestJobsOfTab(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writeTranscript(t, path, monitorStream, os.O_TRUNC)
	at := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC).Unix()
	running := jobTree(
		[4]any{10, 1, 0, "claude"},
		[4]any{11, 10, 0, "/bin/zsh"},
		[4]any{12, 11, 0, "sleep"},
		[4]any{40, 1, 0, "codex"},
		[4]any{41, 40, 0, "/bin/zsh"},
		[4]any{42, 41, 0, "sleep"},
	)
	shell := running[11]
	shell.Started = at // as the monitor was recorded
	running[11] = shell
	now := at + 30
	j := newJobs()
	j.processes = func(context.Context) (map[int]agent.Process, error) { return running, nil }
	agents := []plugin.TabAgent{
		{Block: "b1", Agent: "claude", Pid: 10, Transcript: path},
		{Block: "b2", Agent: "codex", Pid: 40, Transcript: path},
		{Block: "b3", Agent: "claude"},
	}
	found, err := j.of(context.Background(), agents, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found["b1"][0].name != "CI checks" || found["b2"][0].detail != "Codex's shell" || found["b2"][0].name != "waiting" {
		t.Errorf("jobs by pane: %+v", found)
	}
	if len(j.readers) != 1 {
		t.Errorf("readers: %d", len(j.readers))
	}

	if _, err := j.of(context.Background(), agents[1:], now); err != nil || len(j.readers) != 0 {
		t.Errorf("a transcript no longer listed is dropped: %v, %d readers", err, len(j.readers))
	}

	j.processes = func(context.Context) (map[int]agent.Process, error) { return nil, errors.New("ps: failed") }
	if _, err := j.of(context.Background(), agents, now); err == nil {
		t.Error("ps failed")
	}
}
