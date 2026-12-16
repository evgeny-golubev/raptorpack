package session

import (
	"slices"
	"strconv"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// openBox has the questions that wait for the user, then the unfinished tasks.
func openBox(s *Snapshot, v view) []ui.Row {
	count := len(s.Questions) + len(s.Tasks)
	if count == 0 {
		return nil
	}
	box := v.box("Open", "OPEN", ui.Ink{Colour: ui.Gold})
	box.Right = dim(strconv.Itoa(count))
	return box.Rows(v.cols, func(n int) []ui.Row {
		var out []ui.Row
		add := func(mark ui.Row, text string) {
			out = append(out, wrap(text, n, slices.Concat(mark, plain(" ")), plain("  "), ui.Style{}, 0)...)
		}
		for _, question := range s.Questions {
			add(coloured("?", ui.Yellow), question)
		}
		for _, task := range s.Tasks {
			mark := plain("○")
			if task.Status == "in_progress" {
				mark = coloured("▸", ui.Yellow)
			}
			add(mark, task.Text)
		}
		return out
	})
}
