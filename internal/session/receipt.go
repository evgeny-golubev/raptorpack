package session

import (
	"fmt"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// receiptBox has what the running turn or the last one did, then the session's
// tests and failed commands, each opening its list.
func receiptBox(s *Snapshot, v view) []ui.Row {
	tests := s.TestsPassed + s.TestsFailed
	if s.Turn.At == 0 && tests == 0 && s.FailedTotal == 0 {
		return nil
	}
	return turnBox(s, v).Rows(v.cols, func(n int) []ui.Row {
		var out []ui.Row
		if s.Turn.At != 0 {
			style := ui.Style{}
			if s.Turn.Errors > 0 {
				style.Colour = ui.Red
			}
			out = flow([]ui.Row{
				plain(receiptCount(s.Turn.Agents, "agent")),
				plain(receiptCount(s.Turn.Edits, "edit")),
				styled(receiptCount(s.Turn.Errors, "error"), style),
			}, n)
		}

		const testsID, failedID = ShowPrefix + "tests", ShowPrefix + "failed"
		tested := plain(fmt.Sprintf("tests %d", tests))
		if tests > 0 {
			failed := ui.Style{Dim: true}
			if s.TestsFailed > 0 {
				failed = ui.Style{Colour: ui.Red}
			}
			tested = slices.Concat(tested, plain(" "), coloured(fmt.Sprintf("✓%d", s.TestsPassed), ui.Green),
				plain(" "), styled(fmt.Sprintf("✗%d", s.TestsFailed), failed))
		}
		failed := plain(fmt.Sprintf("failed commands %d", s.FailedTotal))
		out = append(out, slices.Concat(receiptButton(tested, testsID, v), plain("  "), receiptButton(failed, failedID, v)))

		switch {
		case v.Open[testsID]:
			for _, test := range slices.Backward(s.Tests) {
				mark := coloured("✓ ", ui.Green)
				if !test.OK {
					mark = coloured("✗ ", ui.Red)
				}
				out = append(out, slices.Concat(mark, plain(test.Command)))
			}
		case v.Open[failedID]:
			for _, f := range slices.Backward(s.Failed) {
				out = append(out, slices.Concat(coloured("✗ ", ui.Red), plain(f.Command)), dim("  "+f.Error))
			}
		}
		return out
	})
}

func receiptCount(n int, one string) string {
	if n != 1 {
		one += "s"
	}
	return fmt.Sprintf("%d %s", n, one)
}

// receiptButton is the text with its click ID, highlighted while its list is open.
func receiptButton(text ui.Row, id string, v view) ui.Row {
	text = text.WithID(id)
	for i := range text {
		text[i].Style.Reverse = v.Open[id]
	}
	return text
}
