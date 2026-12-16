package session

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// advisorConsult is a consult of the agent, or of one of its subagents.
type advisorConsult struct {
	transcript.Consult
	sub bool
}

func advisorBox(s *Snapshot, v view) []ui.Row {
	consults, bySubs := advisorConsults(s, v)
	if len(consults) == 0 {
		return nil
	}
	last, state := consults[len(consults)-1], "on call"
	for _, c := range consults {
		if c.Done == 0 {
			last, state = c, "consulting"
		}
	}

	box := v.box("Advisor", "ADVISOR · "+state, ui.Ink{Colour: ui.Purple})
	box.Right = dim(fmt.Sprintf("consults %d", len(consults)))
	return box.Rows(v.cols, func(n int) []ui.Row {
		now := v.now.Unix()
		var when, took, subs ui.Row
		switch {
		case last.At == 0:
		case last.Done == 0:
			when = plain("consulting " + span(now-last.At))
		default:
			when = plain("last " + span(now-last.Done) + " ago")
			took = plain("took " + span(last.Done-last.At))
		}
		if bySubs > 0 {
			subs = plain(fmt.Sprintf("%d by subagents", bySubs))
		}
		from := cmp.Or(s.FirstPromptAt, consults[0].At, now)
		return []ui.Row{advisorTimeline(consults, from, now, n), dots(when, took, subs)}
	})
}

// advisorConsults are all consults, oldest first, and how many are subagents'.
func advisorConsults(s *Snapshot, v view) (all []advisorConsult, bySubs int) {
	for _, c := range s.Consults {
		all = append(all, advisorConsult{Consult: c})
	}
	for _, a := range s.Agents {
		running := AgentRunning(a, v.now)
		for _, c := range a.Consults {
			if c.Done == 0 && !running {
				c.Done = cmp.Or(a.Last, c.At) // it stopped while it consulted
			}
			all = append(all, advisorConsult{c, true})
			bySubs++
		}
	}
	slices.SortStableFunc(all, func(a, b advisorConsult) int { return cmp.Compare(a.At, b.At) })
	return all, bySubs
}

// advisorTimeline is a line of n columns between two times, with a mark for each
// consult.
func advisorTimeline(consults []advisorConsult, from, to int64, n int) ui.Row {
	faint := ui.Style{Colour: ui.Purple, Dim: true}
	marks := map[int]ui.Row{}
	for _, c := range consults {
		if c.At == 0 {
			continue
		}
		i := int((c.At - from) * int64(n-1) / max(1, to-from))
		i = max(0, min(i, n-1))
		// The agent's own consult wins a shared column.
		if !c.sub {
			marks[i] = coloured("♦", ui.Purple)
		} else if marks[i] == nil {
			marks[i] = styled("◇", faint)
		}
	}
	var out ui.Row
	for i := range n {
		before, after := marks[i-1] != nil, marks[i+1] != nil
		switch {
		case marks[i] != nil:
			out = append(out, marks[i]...)
		case before && after:
			out = append(out, plain(" ")...)
		case after:
			out = append(out, styled("╴", faint)...)
		case before:
			out = append(out, styled("╶", faint)...)
		default:
			out = append(out, styled("─", faint)...)
		}
	}
	return out
}

var gateColours = map[string]ui.Colour{"allowed": ui.Mint, "classifier": ui.Aqua, "you": ui.Blue, "denied": ui.Red}

func gateBox(s *Snapshot, v view) []ui.Row {
	gate := s.Gate
	if gate.Total == 0 {
		return nil
	}
	box := v.box("Gate", "GATE · permissions", ui.Ink{Colour: ui.Mint})
	box.Right = dim(fmt.Sprintf("%d checks", gate.Total))
	return box.Rows(v.cols, func(n int) []ui.Row {
		out := gateCells(gate.Checks, n)
		out = append(out, gateVerdicts(gate.Verdicts, n)...)

		var families, checks []ui.Row
		for _, f := range []struct{ key, name string }{{"f", "file"}, {"s", "shell"}, {"o", "other"}} {
			id := GatePrefix + f.name
			open := v.Open[id]
			text := fmt.Sprintf("%s: %s %d", f.key, f.name, gate.Families[f.name])
			families = append(families, styled(text, ui.Style{Reverse: open}).WithID(id))
			if open {
				checks = append(checks, gateChecks(gate.Checks, f.name)...)
			}
		}
		out = append(out, join(plain("  "), families))
		return append(out, checks...)
	})
}

// gateCells has a cell for each check, the latest ones in up to two rows.
func gateCells(checks []transcript.Check, n int) []ui.Row {
	n = max(1, n)
	var out []ui.Row
	for row := range slices.Chunk(lastN(checks, 2*n), n) {
		var cells ui.Row
		for _, c := range row {
			cell := "⣿"
			if c.Verdict == "denied" {
				cell = "✗"
			}
			cells = append(cells, ui.Text(cell, ui.Style{Colour: gateColours[c.Verdict], Dim: c.Sub}))
		}
		out = append(out, cells)
	}
	return out
}

func gateVerdicts(count map[string]int, n int) []ui.Row {
	var out []ui.Row
	for _, verdict := range []string{"allowed", "classifier", "you", "denied"} {
		mark := coloured("■", gateColours[verdict])
		switch {
		case verdict == "you" && count[verdict] == 0:
			continue
		case verdict == "denied" && count[verdict] == 0:
			mark = dim("✗")
		case verdict == "denied":
			mark = coloured("✗", ui.Red)
		}
		out = append(out, slices.Concat(mark, plain(fmt.Sprintf(" %d %s", count[verdict], verdict))))
	}
	return flow(out, n)
}

// gateChecks are the latest checks of a family, newest first.
func gateChecks(checks []transcript.Check, family string) []ui.Row {
	var out []ui.Row
	for _, c := range slices.Backward(checks) {
		if c.Family != family {
			continue
		}
		mark := "✓"
		if c.Verdict == "denied" {
			mark = "✗"
		}
		row := slices.Concat(coloured(mark, gateColours[c.Verdict]), plain(" "+c.Tool))
		if c.Target != "" {
			row = slices.Concat(row, plain(" "), dim(c.Target))
		}
		if out = append(out, row); len(out) == familyChecks {
			break
		}
	}
	return out
}
