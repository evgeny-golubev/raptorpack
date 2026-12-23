package session

import (
	"cmp"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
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

	// Where its pane is. Without Open it's closed, or Rex hasn't told.
	Open      bool `json:"open,omitempty"`
	Docked    bool `json:"docked,omitempty"`
	Minimized bool `json:"minimized,omitempty"`
}

func (r Run) Running() bool { return r.State == hub.Running }

// NewRun takes a run and what it saved: its answer, or else its errors. A running
// run's answer isn't one yet, so its last line shows how far it got.
func NewRun(r hub.Run, saved string, answer bool) Run {
	answer = answer && r.Status != hub.Running
	if !answer {
		saved = cmp.Or(r.Error, saved[strings.LastIndexByte(saved, '\n')+1:])
	}
	return Run{
		ID: r.ID, Block: r.Block, Agent: r.Agent, Kind: r.Mode, State: r.Status, Name: r.Name, Start: r.Started, End: r.Ended,
		Task: oneLine(r.Task, maxRunTask), Answer: answer, Output: oneLine(saved, maxRunOutput),
	}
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
