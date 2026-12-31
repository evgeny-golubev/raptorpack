package session

import (
	"cmp"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

// Run is a Hub run. Its Output is the start of the answer, or why there is none.
type Run struct {
	ID       string     `json:"id"`
	Block    string     `json:"block,omitempty"`    // its pane's, while that can be open
	External bool       `json:"external,omitempty"` // the selected agent opened it, so it's in AGENTS
	Agent    agent.Kind `json:"agent"`
	Kind     hub.Mode   `json:"kind"`
	State    hub.Status `json:"state"`
	Blocked  bool       `json:"blocked,omitempty"`
	Name     string     `json:"name,omitempty"` // in the conversation
	Task     string     `json:"task,omitempty"`
	Start    int64      `json:"start"`
	End      int64      `json:"end,omitempty"`
	Answer   bool       `json:"answer,omitempty"` // there is one to open
	Output   string     `json:"output,omitempty"`

	Stage    transcript.Report `json:"stage,omitzero"`
	Result   transcript.Report `json:"result,omitzero"` // of its last turn, also while its pane is open
	NoResult bool              `json:"no_result,omitempty"`

	// Where its pane is. Without Open it's closed, or Rex hasn't told.
	Open      bool `json:"open,omitempty"`
	Docked    bool `json:"docked,omitempty"`
	Minimized bool `json:"minimized,omitempty"`
}

func (r Run) Running() bool { return r.State == hub.Running }

// NewRun takes a run and what it saved: its answer, or else its errors.
func NewRun(r hub.Run, saved string, answer bool) Run {
	if !answer {
		saved = cmp.Or(r.Error, saved[strings.LastIndexByte(saved, '\n')+1:])
	}
	return Run{
		ID: r.ID, Block: r.Block, Agent: r.Agent, Kind: r.Mode, State: r.Status, Name: r.Name, Start: r.Started, End: r.Ended,
		Task: oneLine(r.Task, maxRunTask), Answer: answer, Output: oneLine(saved, maxRunOutput),
		Result: ShownReport(r.Result), NoResult: r.NoResult(),
	}
}

// Reports are what the agent of a transcript says of its work: its stage while it works or
// waits for the user, else the result of its last turn. The state is as in a Member.
func Reports(t *transcript.State, state string) (stage, result transcript.Report) {
	if state == rex.PaneWorking || state == rex.PaneBlocked {
		return ShownReport(t.Turn.Stage), transcript.Report{}
	}
	return transcript.Report{}, ShownReport(t.Result())
}

// ShownReport has its text on one line, without credentials.
func ShownReport(r transcript.Report) transcript.Report {
	r.Text = oneLine(r.Text, maxReport)
	return r
}

// keptRuns are as many as may be sent. The oldest that have ended go first.
func keptRuns(runs []Run) []Run {
	runs = slices.Clone(runs)
	for len(runs) > maxRuns {
		i := max(0, slices.IndexFunc(runs, func(r Run) bool { return !r.Running() }))
		runs = slices.Delete(runs, i, i+1)
	}
	return runs
}
