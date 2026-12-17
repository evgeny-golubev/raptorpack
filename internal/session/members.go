package session

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Select is the block ID of the member that the tab shows: the pinned one, else
// the focused one, else the last one shown, else the first. One that is no longer
// a member doesn't count. It is empty without members.
func Select(members []Member, pinned, focused, last string) string {
	for _, block := range []string{pinned, focused, last} {
		if slices.ContainsFunc(members, func(m Member) bool { return m.Block == block }) {
			return block
		}
	}
	if len(members) == 0 {
		return ""
	}
	return members[0].Block
}

func membersBox(s *Snapshot, v view) []ui.Row {
	if len(s.Members) <= 1 {
		return nil
	}
	box := v.box("Members", "MEMBERS", ui.Ink{Colour: ui.Aqua})
	box.Right = dim(fmt.Sprint(len(s.Members)))
	return box.Rows(v.cols, func(n int) []ui.Row {
		var out []ui.Row
		for _, m := range s.Members {
			r, selected := s.runIn(m.Block), m.Block == s.Selected
			out = append(out, memberRow(m, r, selected, n).WithID(MemberPrefix+m.Block))
			if r != nil && selected {
				out = append(out, runButtons(*r, ui.ThemeOf(m.Agent).Accent, n)...)
			}
		}
		return out
	})
}

// memberRow takes the Hub run in the member's pane, or nil.
func memberRow(m Member, r *Run, selected bool, n int) ui.Row {
	accent := ui.ThemeOf(m.Agent).Accent
	mark := plain("  ")
	if selected {
		mark = bold("▸ ")
	}
	var model, asked, used ui.Row
	if m.Model != "" {
		model = dim(" · " + m.Model)
	}
	state := m.state()
	shown := dim(state)
	switch state {
	case needsYou:
		shown = coloured(state, ui.Red)
	case working:
		shown = coloured(state, accent)
	}
	if m.Asked > 0 {
		asked = coloured(fmt.Sprintf("?%d", m.Asked), ui.Yellow)
	}
	if m.Used != nil {
		used = coloured(percent(*m.Used), ui.LevelColour(*m.Used))
	}

	right := join(plain(" "), []ui.Row{asked, used})
	room := n - right.Width() - 1
	marks := runMarks(m, r)
	name := slices.Concat(mark, coloured("● ", accent), bold(cmp.Or(m.Name, m.Agent.Name())))
	row := slices.Concat(name, model, marks, plain("  "), shown)
	if row.Width() > room { // the state matters more than the model
		row = slices.Concat(name, marks, plain("  "), shown)
	}
	title := strings.TrimSpace(ui.Clean(m.Title))
	if left := room - row.Width(); title != "" && left > 4 {
		row = slices.Concat(row, plain("  "), plain(title).Clip(left-2))
	}
	return slices.Concat(row.Pad(room), plain(" "), right)
}
