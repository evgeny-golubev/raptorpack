package session

import (
	"fmt"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

const planRows = 8 // tasks listed, with the row that counts the others

func planBox(s *Snapshot, v view) []ui.Row {
	plan := s.Plan
	if plan == nil {
		return nil
	}
	theme := ui.ThemeOf(s.Agent)
	box := v.box("Plan", "PLAN", theme.Ink)
	switch plan.State {
	case "done":
		box.Right = coloured("✓ done", ui.Mint)
	case "running":
		box.Right = coloured("● running", theme.Accent)
	default:
		box.Right = dim("paused")
	}
	return box.Rows(v.cols, func(n int) []ui.Row {
		out := []ui.Row{bold(plan.Name)}
		if plan.Total > 0 {
			count := bold(fmt.Sprintf("%d/%d", plan.Done, plan.Total))
			cells := max(3, min(20, n-count.Width()-1))
			gauge := theme.Ink.Gauge(float64(plan.Done)/float64(plan.Total), cells, "▰", "▱")
			var phase ui.Row
			if plan.Phase != "" {
				phase = dim(plan.Phase)
			}
			out = append(out, flow([]ui.Row{slices.Concat(gauge, plain(" "), count), phase}, n)...)
		}
		tasks, done, waiting := planShown(plan.Tasks)
		for _, t := range tasks {
			mark, text := coloured("○", ui.Grey), plain(t.ID+" "+t.Title)
			switch t.State {
			case "done":
				mark, text = coloured("✓", ui.Mint), dim(t.ID+" "+t.Title)
			case "running":
				mark = coloured("●", theme.Accent)
			}
			out = append(out, slices.Concat(mark, plain(" "), text))
		}
		var rest []ui.Row
		if waiting > 0 {
			rest = append(rest, dim(fmt.Sprintf("+%d waiting", waiting)))
		}
		if done > 0 {
			rest = append(rest, dim(fmt.Sprintf("+%d done", done)))
		}
		if len(rest) > 0 {
			out = append(out, dots(rest...))
		}
		return out
	})
}

// planShown is the tasks to list, running first, then ready, then the rest, each in
// plan order, and how many done and waiting ones it leaves out: a long plan keeps
// its running tasks, then the next others that aren't done.
func planShown(tasks []transcript.PlanTask) (shown []transcript.PlanTask, done, waiting int) {
	rank := func(t transcript.PlanTask) int {
		switch t.State {
		case "running":
			return 0
		case "ready":
			return 1
		}
		return 2
	}
	tasks = slices.Clone(tasks)
	slices.SortStableFunc(tasks, func(a, b transcript.PlanTask) int { return rank(a) - rank(b) })
	if len(tasks) <= planRows {
		return tasks, 0, 0
	}
	room := planRows - 1
	for _, t := range tasks {
		switch {
		case t.State == "running":
			room--
			shown = append(shown, t)
		case t.State == "done":
			done++
		case room > 0:
			room--
			shown = append(shown, t)
		default:
			waiting++
		}
	}
	return shown, done, waiting
}
