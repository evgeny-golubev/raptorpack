package session

import (
	"fmt"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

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
