package dashboard

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

const failedColour ui.Colour = "209" // orange

// activityBox is LAST ACTIVITY, height rows in all: the newest runs at the top,
// and the oldest give way.
func activityBox(s Snapshot, cols, height int, now time.Time) []ui.Row {
	n, body := cols, max(1, height-1)
	if cols >= ui.BoxMin {
		n, body = cols-4, max(1, height-2)
	}
	lines, total := activityLines(s.Agents, n, now)
	running := 0
	for _, a := range s.Agents {
		if a.State == rex.PaneWorking {
			running++
		}
	}
	right := fmt.Sprintf("%d runs", total)
	if running > 0 {
		right = fmt.Sprintf("%d running · %s", running, right)
	}
	if len(lines) == 0 {
		lines = []ui.Row{detailText("Loading runs…", detailDim)}
		if s.RunsRead {
			lines = []ui.Row{detailText("No runs in the last hour.", detailDim)}
		}
	}
	lines = lines[:min(len(lines), body)]
	box := ui.Box{Title: "LAST ACTIVITY (1 HOUR)", Ink: ui.Ink{Colour: ui.Grey}, Right: detailText(right, detailDim)}
	return box.Rows(cols, func(int) []ui.Row {
		return append(lines, make([]ui.Row, body-len(lines))...)
	})
}

type agentRun struct {
	run   Run
	agent *Agent
}

// activityLines has each run of the agents that began in the last hour, and a
// current one that began before it, the newest first. A line has when it began,
// how it ended, the agent's Rex session and its title or task, the prompt, and on the right
// how long it took or has run so far. The second result is how many there are.
func activityLines(agents []Agent, n int, now time.Time) ([]ui.Row, int) {
	var runs []agentRun
	for i := range agents {
		a := &agents[i]
		for _, r := range a.Runs {
			current := r.Last && (a.State == rex.PaneWorking || a.State == rex.PaneBlocked)
			if r.At != 0 && (r.At >= now.Unix()-Hour || current) {
				runs = append(runs, agentRun{r, a})
			}
		}
	}
	slices.SortStableFunc(runs, func(x, y agentRun) int { return cmp.Compare(y.run.At, x.run.At) })

	var out []ui.Row
	shown := ""
	for _, x := range runs {
		r, a := x.run, x.agent
		theme := ui.ThemeOf(a.Agent)
		mark, right := runEnd(r, a.State, theme, now.Unix())
		when := time.Unix(r.At, 0).In(now.Location()).Format("15:04")
		if when == shown {
			when = "     "
		} else {
			shown = when
		}
		where := cmp.Or(oneLineText(a.Session), a.Agent.Name())
		title := cmp.Or(oneLineText(a.Title), transcript.Mask(oneLineText(a.Task)), oneLineText(a.Name), a.Agent.Name())
		left := slices.Concat(detailText(when+" ", detailDim), mark, detailText(" ", ui.Style{}),
			detailText(where, ui.Style{Colour: theme.Accent}), detailText(" · ", detailDim),
			detailText(title, ui.Style{Colour: theme.Agent}), detailText(" › "+oneLineText(r.Text), detailDim))
		out = append(out, detailSpread(left, right, n))
	}
	return out, len(runs)
}

// runEnd is a run's mark and what it says on the right. The agent's own state
// wins for its last run: work can go on after the turn ended, as when a
// background job's report wakes the agent.
func runEnd(r Run, state string, theme ui.Theme, now int64) (mark, right ui.Row) {
	coloured := func(s string, colour ui.Colour) ui.Row { return detailText(s, ui.Style{Colour: colour}) }
	switch {
	case r.Last && state == rex.PaneWorking:
		return coloured("●", theme.Accent), coloured("running "+runLength(now-r.At), theme.Accent)
	case r.Last && state == rex.PaneBlocked:
		return coloured("●", ui.Red), coloured(Label(rex.PaneBlocked), ui.Red)
	case r.Last && state == rex.PaneError:
		return coloured("✕", failedColour), coloured(Label(rex.PaneError), failedColour)
	case r.MS != nil:
		return coloured("✓", ui.Green), detailText(runLength(*r.MS/1000), detailDim)
	case r.Last && state == rex.PaneDone:
		return coloured("✓", ui.Green), nil
	}
	return coloured("○", ui.Grey), detailText("stopped", detailDim)
}

// runLength is how long a run took: 55s, 12m, 1h05m.
func runLength(seconds int64) string {
	s := max(0, seconds)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	}
	return fmt.Sprintf("%dh%02dm", s/3600, s%3600/60)
}

// oneLineText is a raw text on one line, without escapes and extra spaces.
func oneLineText(s string) string { return strings.Join(strings.Fields(ui.Clean(s)), " ") }
