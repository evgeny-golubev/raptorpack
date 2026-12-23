package session

import (
	"fmt"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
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
	run.Status, run.Error, run.Ended = hub.Running, "", 0
	got = NewRun(run, "a\nb", true)
	equal(t, "a running run's last line", got.Output, "b")
	equal(t, "no answer yet", got.Answer, false)
}
