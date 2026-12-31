package session

import (
	"fmt"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

func TestExternalLimits(t *testing.T) {
	var s Snapshot
	for i := range 60 {
		r := Run{ID: fmt.Sprint(i), State: hub.Done, External: true, Task: strings.Repeat("é", 500), Output: strings.Repeat("x", 500)}
		if i%10 == 0 {
			r.State = hub.Running
		}
		s.Runs = append(s.Runs, r)
	}
	got := sent(t, s)
	var ids []string
	for _, r := range got.Runs {
		ids = append(ids, r.ID)
	}
	equal(t, "the running and the newest", strings.Join(ids, " "), "0 10 20 30 40 45 46 47 48 49 50 51 52 53 54 55 56 57 58 59")
	equal(t, "a task and an output", len(got.Runs[0].Task) < 130 && len(got.Runs[0].Output) < 250, true)
	equal(t, "the list itself", len(s.Runs[0].Task), 1000)
}

func TestNewRun(t *testing.T) {
	run := hub.Run{ID: "pi-1", Task: "fix\n\x1b[31mit TOKEN=abcdef", Status: hub.Failed, Agent: agent.Pi, Mode: hub.Oneshot, Started: 5, Ended: 9}
	got := NewRun(run, "Reading\nno access, PASSWORD=abcdef", false)
	equal(t, "the task", got.Task, "fix it TOKEN=•••")
	equal(t, "the last line of the errors", got.Output, "no access, PASSWORD=•••")
	got.Task, got.Output = "", ""
	equal(t, "the rest", got, Run{ID: "pi-1", Agent: agent.Pi, Kind: hub.Oneshot, State: hub.Failed, Start: 5, End: 9})
	run.Error = "Rex refused the pane"
	equal(t, "a pane that didn't open", NewRun(run, "", false).Output, "Rex refused the pane")
	got = NewRun(run, "# Answer\nAll good.", true)
	equal(t, "the start of an answer", got.Output, "# Answer All good.")
}

func TestRunResult(t *testing.T) {
	secret := transcript.Report{Kind: "good", Text: "Set\x1b[31m PASSWORD=abcdef"}
	masked := transcript.Report{Kind: "good", Text: "Set PASSWORD=•••"}
	for _, c := range []struct {
		name string
		run  hub.Run
		want transcript.Report
		none bool
	}{
		{"good", hub.Run{Status: hub.Done, Reported: true, Result: secret}, masked, false},
		{"failed", hub.Run{Status: hub.Failed, Reported: true, Result: secret}, masked, false},
		{"none", hub.Run{Status: hub.Done, Reported: true}, transcript.Report{}, true},
		{"failed with none", hub.Run{Status: hub.Failed, Reported: true}, transcript.Report{}, false},
		{"running", hub.Run{Status: hub.Running, Reported: true}, transcript.Report{}, false},
		{"not asked", hub.Run{Status: hub.Done}, transcript.Report{}, false},
	} {
		got := NewRun(c.run, "", false)
		equal(t, c.name, got.Result, c.want)
		equal(t, c.name+", no result", got.NoResult, c.none)
	}
}

func TestReports(t *testing.T) {
	s := transcript.NewState("claude")
	s.Turn = transcript.Turn{Seq: 1, MS: new(int64), Stage: transcript.Report{Kind: "planning", Text: "TOKEN=abcdef"}}
	s.LastText = transcript.Reply{Seq: 2, Text: "RESULT bad: PASSWORD=abcdef " + strings.Repeat("é", 500)}
	stage := transcript.Report{Kind: "planning", Text: "TOKEN=•••"}
	for state, works := range map[string]bool{
		rex.PaneWorking: true, rex.PaneBlocked: true,
		rex.PaneDone: false, rex.PaneIdle: false, rex.PaneError: false, rex.PaneUnknown: false,
	} {
		gotStage, gotResult := Reports(s, state)
		if works {
			equal(t, state, gotStage, stage)
			equal(t, state+", result", gotResult, transcript.Report{})
			continue
		}
		equal(t, state, gotStage, transcript.Report{})
		equal(t, state+", result", strings.HasPrefix(gotResult.Text, "PASSWORD=••• éé") && len(gotResult.Text) <= maxReport+len("…"), true)
		equal(t, state+", kind", gotResult.Kind, "bad")
	}
}
