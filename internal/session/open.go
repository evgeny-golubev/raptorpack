package session

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// HeldPrefix is a click ID with the number of a held request.
const HeldPrefix = "held:"

// openBox has what waits for the user, then the unfinished tasks.
func openBox(s *Snapshot, v view) []ui.Row {
	count := len(s.Questions) + len(s.Talk.Held) + len(s.Tasks)
	if count == 0 {
		return nil
	}
	box := v.box("Open", "OPEN", ui.Ink{Colour: ui.Gold})
	box.Right = dim(strconv.Itoa(count))
	return box.Rows(v.cols, func(n int) []ui.Row {
		var out []ui.Row
		item := func(mark ui.Row, text string) []ui.Row {
			return wrap(text, n, slices.Concat(mark, plain(" ")), plain("  "), ui.Style{}, 0)
		}
		for _, question := range s.Questions {
			out = append(out, item(coloured("?", ui.Yellow), question)...)
		}
		// A name stays on one row, so that a row can't end in "you" from "you /codex-1".
		name := func(s string) string {
			s = ChatName(s)
			if ui.Width(s) > n-3 { // beside the indent and a ":"
				s = ui.Clip(s, n-4) + "…"
			}
			return strings.ReplaceAll(s, " ", string(noBreak))
		}
		for _, h := range s.Talk.Held {
			text := fmt.Sprintf("%s holds request %d from %s: %s", name(h.Name), h.Request, name(h.From), h.Why)
			for _, row := range item(coloured("?", ui.Yellow), text) {
				out = append(out, row.WithID(HeldPrefix+fmt.Sprint(h.Request)))
			}
		}
		for _, task := range s.Tasks {
			mark := plain("○")
			if task.Status == "in_progress" {
				mark = coloured("▸", ui.Yellow)
			}
			out = append(out, item(mark, task.Text)...)
		}
		return out
	})
}
