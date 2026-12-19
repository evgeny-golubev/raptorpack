package session

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// agentsLane is an agent's row in AGENTS. Its times are 0 when unknown.
type agentsLane struct {
	id          string // for a click, which opens its detail
	number      int
	live        bool
	start, stop int64
	mark, text  ui.Row
	bar         ui.Style
	detail      func(cols int) []ui.Row
}

// ownLane is one of the agent's own subagents.
func ownLane(a *transcript.Agent, colour ui.Colour, now time.Time) agentsLane {
	lane := agentsLane{
		id: AgentPrefix + a.ID, live: AgentRunning(a, now), start: a.Start, stop: cmp.Or(a.Last, a.Start),
		mark: dim("○"), text: plain(cmp.Or(a.Description, a.Type, "agent")), bar: ui.Style{Dim: true},
		detail: func(n int) []ui.Row { return agentsDetail(a, colour, n) },
	}
	switch {
	case a.Finished:
		lane.mark, lane.bar = coloured("✓", ui.Mint), ui.Style{Colour: ui.Mint, Dim: true}
	case lane.live:
		lane.stop = now.Unix()
		lane.mark, lane.bar = styled("●", ui.Style{Colour: colour, Bold: now.Unix()%2 == 0}), ui.Style{Colour: colour}
	}
	return lane
}

// agentsBox has the agent's own subagents and those it opened through Hub as lanes on
// one time axis, the running first, then newest first.
func agentsBox(s *Snapshot, v view) []ui.Row {
	now, colour := v.now.Unix(), ui.ThemeOf(s.Agent).Agent
	var lanes []agentsLane
	for _, a := range s.Agents {
		lanes = append(lanes, ownLane(a, colour, v.now))
	}
	for _, r := range s.Runs {
		if r.External {
			lanes = append(lanes, runLane(r, now))
		}
	}
	running, recent := 0, false
	for _, lane := range lanes {
		if lane.live {
			running++
		}
		recent = recent || now-cmp.Or(lane.stop, now) <= 86400
	}
	if !recent {
		return nil
	}
	slices.SortStableFunc(lanes, func(a, b agentsLane) int {
		return cmp.Compare(cmp.Or(a.start, a.stop, now), cmp.Or(b.start, b.stop, now))
	})
	for i := range lanes {
		lanes[i].number = i + 1
	}
	shown := agentsShown(lanes, running)

	from, to := int64(math.MaxInt64), int64(0)
	for _, lane := range shown {
		if lane.start != 0 {
			from, to = min(from, lane.start), max(to, lane.start, lane.stop)
		}
	}

	title, own := fmt.Sprintf("AGENTS · %d running", running), len(s.Agents)
	total, external := fmt.Sprintf("%d total", own), len(lanes)-own
	if external > 0 {
		total = fmt.Sprintf("%d own · ↗ %d external", own, external)
		if ui.Width(title)+ui.Width(total)+8 > v.cols { // with the frame around them
			total = fmt.Sprintf("%d · ↗ %d", own, external)
		}
	}
	box := v.box("Agents", title, ui.Ink{Colour: colour})
	box.Right = dim(total)
	return box.Rows(v.cols, func(n int) []ui.Row {
		nameCols := max(8, n*2/5)
		if external > 0 {
			nameCols = max(8, n/2)
		}
		var out []ui.Row
		for _, lane := range shown {
			out = append(out, lane.row(from, to, n, nameCols).WithID(lane.id))
			if v.Open[lane.id] {
				out = append(out, lane.detail(n)...)
			}
		}
		return out
	})
}

// agentsShown are the running lanes, then the latest others, up to 5 in all, each
// newest first.
func agentsShown(lanes []agentsLane, running int) []agentsLane {
	var live, rest []agentsLane
	for _, lane := range slices.Backward(lanes) {
		if lane.live {
			live = append(live, lane)
		} else if len(rest) < 5-running {
			rest = append(rest, lane)
		}
	}
	return append(live, rest...)
}

// row is the lane in n columns: mark and name in nameCols, bar between from and to, and
// time.
func (l agentsLane) row(from, to int64, n, nameCols int) ui.Row {
	const timeCols = 7
	line := "─"
	if l.live {
		line = "━"
	}
	row := slices.Concat(l.mark, plain(fmt.Sprintf(" %d: ", l.number)), l.text).Pad(nameCols)

	took := ""
	if l.start != 0 {
		took = clock(l.stop - l.start)
	}
	if cells := n - nameCols - timeCols - 2; cells >= 4 {
		before, on := cells, 0
		if l.start != 0 {
			before = column(l.start, from, to, cells)
			on = max(before, column(l.stop, from, to, cells)) - before + 1
		}
		rest := func(n int) ui.Row { return dim(strings.Repeat("·", n)) }
		row = slices.Concat(row, plain(" "), rest(before), styled(strings.Repeat(line, on), l.bar), rest(cells-before-on))
	}
	// From 10 hours on, the time takes the space before it too.
	return append(row, plain(fmt.Sprintf("%*s", timeCols+1, took))...)
}

// agentsDetail is under an open lane: type, context and steps, the latest tool
// calls and the start of the answer.
func agentsDetail(a *transcript.Agent, colour ui.Colour, n int) []ui.Row {
	var context ui.Row
	if a.Context > 0 {
		context = dim("ctx " + tokens(a.Context))
	}
	out := flow([]ui.Row{dim(cmp.Or(a.Type, "agent")), context, dim(fmt.Sprintf("%d steps", a.Steps))}, n)
	for _, tool := range a.Tools {
		name, target, found := strings.Cut(ui.Clean(tool), " ")
		row := slices.Concat(coloured("  ›", colour), plain(" "+name))
		if found {
			row = append(row, dim(" "+target)...)
		}
		out = append(out, row)
	}
	return append(out, wrap(a.Answer, n, plain("  "), plain("  "), ui.Style{Dim: true}, 2)...)
}

func processesBox(s *Snapshot, v view) []ui.Row {
	if len(s.Processes) == 0 {
		return nil
	}
	now := v.now.Unix()
	box := v.box("Processes", fmt.Sprintf("PROCESSES · %d running", len(s.Processes)), ui.Ink{Colour: ui.Teal})
	return box.Rows(v.cols, func(n int) []ui.Row {
		var out []ui.Row
		for _, p := range s.Processes {
			kind, colour := "shell", ui.Mint
			if p.Monitor {
				kind, colour = "monitor", ui.Blue
			}
			mark := styled("●", ui.Style{Colour: colour, Bold: now%2 == 0})
			tag := coloured("  "+kind, colour)
			took := plain(" " + clock(now-p.At))
			room := n - took.Width()
			name := plain(p.Name).Clip(max(1, room-tag.Width()-2))
			out = append(out, slices.Concat(slices.Concat(mark, plain(" "), name, tag).Pad(room), took))
		}
		return out
	})
}
