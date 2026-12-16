package session

import (
	"cmp"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// agentsLane is a subagent's row in AGENTS. Its times are 0 when unknown.
type agentsLane struct {
	*transcript.Agent
	number      int
	live        bool
	start, stop int64
}

// agentsBox has the subagents as lanes on one time axis, newest first.
func agentsBox(s *Snapshot, v view) []ui.Row {
	now := v.now.Unix()
	var lanes []agentsLane
	running, recent := 0, false
	for _, a := range s.Agents {
		lane := agentsLane{Agent: a, live: AgentRunning(a, v.now), start: a.Start, stop: cmp.Or(a.Last, a.Start)}
		if lane.live {
			lane.stop = now
			running++
		}
		recent = recent || now-cmp.Or(lane.stop, now) <= 86400
		lanes = append(lanes, lane)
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

	colour := ui.ThemeOf(s.Agent).Agent
	box := v.box("Agents", fmt.Sprintf("AGENTS · %d running", running), ui.Ink{Colour: colour})
	box.Right = dim(fmt.Sprintf("%d total", len(lanes)))
	return box.Rows(v.cols, func(n int) []ui.Row {
		var out []ui.Row
		for _, lane := range shown {
			id := AgentPrefix + lane.ID
			out = append(out, lane.row(colour, from, to, n, now%2 == 0).WithID(id))
			if v.Open[id] {
				out = append(out, agentsDetail(lane.Agent, colour, n)...)
			}
		}
		return out
	})
}

// agentsShown are the running lanes and the latest others, up to 5 in all, newest
// first.
func agentsShown(lanes []agentsLane, running int) []agentsLane {
	room := 5 - running
	var out []agentsLane
	for _, lane := range slices.Backward(lanes) {
		if !lane.live {
			if room <= 0 {
				continue
			}
			room--
		}
		out = append(out, lane)
	}
	return out
}

// row is the lane in n columns: mark, name, bar between from and to, and time.
func (l agentsLane) row(colour ui.Colour, from, to int64, n int, pulse bool) ui.Row {
	mark, bar, line := dim("○"), ui.Style{Dim: true}, "─"
	switch {
	case l.Finished:
		mark, bar = coloured("✓", ui.Mint), ui.Style{Colour: ui.Mint, Dim: true}
	case l.live:
		mark, bar, line = styled("●", ui.Style{Colour: colour, Bold: pulse}), ui.Style{Colour: colour}, "━"
	}
	const timeCols = 7
	nameCols := max(8, n*2/5)
	name := fmt.Sprintf(" %d: %s", l.number, cmp.Or(l.Description, l.Type, "agent"))
	row := slices.Concat(mark, plain(name)).Pad(nameCols)

	took := ""
	if l.start != 0 {
		took = clock(l.stop - l.start)
	}
	if cells := n - nameCols - timeCols - 2; cells >= 4 {
		before, on := cells, 0
		if l.start != 0 {
			at := func(t int64) int { return int((t - from) * int64(cells-1) / max(1, to-from)) }
			before = at(l.start)
			on = max(before, at(l.stop)) - before + 1
		}
		rest := func(n int) ui.Row { return dim(strings.Repeat("·", n)) }
		row = slices.Concat(row, plain(" "), rest(before), styled(strings.Repeat(line, on), bar), rest(cells-before-on))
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
		name, target, found := strings.Cut(tool, " ")
		row := slices.Concat(coloured("  ›", colour), plain(" "+name))
		if found {
			row = append(row, dim(" "+target)...)
		}
		out = append(out, row)
	}
	return append(out, wrap(a.Answer, n, plain("  "), plain("  "), ui.Style{Dim: true}, 2)...)
}

// ShellAges are the ages in seconds of the shells that the agent with this PID
// runs at now, newest first, for State.RunningTasks.
func ShellAges(pid int, running map[int]agent.Process, now int64) []int64 {
	var ages []int64
	for _, p := range running {
		if p.Parent != pid {
			continue
		}
		// Claude also starts caffeinate, which isn't one of its commands.
		switch strings.TrimPrefix(path.Base(p.Argv0), "-") {
		case "zsh", "bash", "sh", "fish":
			ages = append(ages, now-p.Started)
		}
	}
	slices.Sort(ages)
	return ages
}

// processesBox has the background tasks that run.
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
