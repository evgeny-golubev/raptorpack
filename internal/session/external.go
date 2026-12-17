package session

import (
	"cmp"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Click IDs with the ID of a Hub run: of its lane, then of its buttons.
const (
	RunPrefix      = "run:"
	RunOpenPrefix  = "run-open:"
	RunStopPrefix  = "run-stop:"
	RunDockPrefix  = "run-dock:"
	RunFloatPrefix = "run-float:"
	RunReadPrefix  = "run-read:"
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

// NewRun takes a run and what it saved: its answer, or else its errors.
func NewRun(r hub.Run, saved string, answer bool) Run {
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

// runIn is the run in this pane, or nil.
func (s *Snapshot) runIn(block string) *Run {
	i := slices.IndexFunc(s.Runs, func(r Run) bool { return r.Block == block })
	if block == "" || i < 0 {
		return nil
	}
	return &s.Runs[i]
}

// runLane is an agent of another kind that the selected one opened through Hub.
func runLane(r Run, now int64) agentsLane {
	colour := ui.ThemeOf(r.Agent).Accent
	symbols := "↗"
	if r.Kind == hub.Interactive {
		symbols += "⇄"
	}
	if r.Docked {
		symbols += "⧉"
	}
	lane := agentsLane{
		id: RunPrefix + r.ID, live: r.Running(), start: r.Start, stop: cmp.Or(r.End, r.Start),
		text:   slices.Concat(coloured(symbols+" "+cmp.Or(r.Name, string(r.Agent)), colour), plain(" "+r.Task)),
		mark:   dim("■"),
		bar:    ui.Style{Dim: true},
		detail: func(n int) []ui.Row { return runDetail(r, n) },
	}
	switch {
	case r.Running():
		lane.stop = now
		lane.mark, lane.bar = styled("●", ui.Style{Colour: colour, Bold: now%2 == 0}), ui.Style{Colour: colour}
		if r.Blocked {
			lane.mark, lane.bar = styled("?", ui.Style{Colour: ui.Red, Bold: true}), ui.Style{Colour: ui.Red}
		}
	case r.State == hub.Done:
		lane.mark, lane.bar = coloured("✓", ui.Mint), ui.Style{Colour: ui.Mint, Dim: true}
	case r.State == hub.Failed, r.State == hub.Timeout:
		lane.mark, lane.bar = coloured("✗", ui.Red), ui.Style{Colour: ui.Red}
	}
	return lane
}

// runDetail is under an open lane: state and place, buttons, and the output's start.
func runDetail(r Run, n int) []ui.Row {
	state := dim(string(r.State))
	if r.Running() && r.Blocked {
		state = coloured(needsYou, ui.Red)
	}
	var place ui.Row
	switch {
	case r.Docked:
		place = dim("docked")
	case r.Minimized:
		place = dim("float minimized")
	case r.Open:
		place = dim("float open")
	case !r.Running():
		place = dim("float closed")
	}
	out := []ui.Row{slices.Concat(plain("  "), dots(state, place))}
	out = append(out, runButtons(r, ui.ThemeOf(r.Agent).Accent, n)...)
	return append(out, wrap(r.Output, n, plain("  "), plain("  "), ui.Style{Dim: true}, 2)...)
}

func runButtons(r Run, colour ui.Colour, n int) []ui.Row {
	var buttons []ui.Row
	add := func(text string, colour ui.Colour, prefix string) {
		buttons = append(buttons, coloured(text, colour).WithID(prefix+r.ID))
	}
	if r.Open {
		add("[Open]", colour, RunOpenPrefix)
		add("[Stop]", ui.Red, RunStopPrefix)
		switch {
		case !r.Running() || r.Kind == hub.Oneshot:
		case r.Docked:
			add("[Float]", ui.Teal, RunFloatPrefix)
		default:
			add("[Dock]", ui.Teal, RunDockPrefix)
		}
	}
	if r.Answer {
		add("[View output]", ui.Teal, RunReadPrefix)
	}
	rows := flow(buttons, n-2)
	for i := range rows {
		rows[i] = slices.Concat(plain("  "), rows[i])
	}
	return rows
}

// runMarks are a member's symbols: ∞ for a partner, ⇄ for another Hub agent, and ⧉ for
// a docked one.
func runMarks(m Member, r *Run) ui.Row {
	marks := ""
	switch {
	case r != nil && r.Kind == hub.Partner:
		marks = " ∞"
	case r != nil || m.Hub:
		marks = " ⇄"
	}
	if r != nil && r.Docked {
		marks += "⧉"
	}
	if marks == "" {
		return nil
	}
	const lavender ui.Colour = "147"
	return coloured(marks, lavender)
}
