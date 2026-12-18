package tasks

import (
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Click IDs, each followed by a task's ID: its row, and the mark before its
// name, which completes it.
const (
	rowPrefix  = "task:"
	markPrefix = "mark:"
)

// estimateCols is the narrowest row that shows the estimate.
const estimateCols = 40

// The protocol's style names. They stand in for the colours of ui, so that its
// boxes can be drawn here and sent as rows of the protocol.
const (
	inkAccent ui.Colour = "accent"
	inkAdd    ui.Colour = "add"
	inkWarn   ui.Colour = "warn"
)

var (
	dimStyle     = ui.Style{Dim: true}
	ratingStyles = map[string]ui.Style{"A": {Colour: inkWarn, Bold: true}, "B": {Colour: inkWarn}, "C": dimStyle}
)

// taskRow is a row that can be selected: a task, or with depth 1 a step.
type taskRow struct {
	item  *item
	depth int
}

// withSteps are the tasks, each with its first open step, or all of them.
func (m *dayModel) withSteps(items []*item, allSteps bool) []taskRow {
	var out []taskRow
	for _, it := range items {
		out = append(out, taskRow{item: it})
		steps := m.steps[it.task.ID]
		if !allSteps {
			steps = steps[:min(1, len(steps))]
		}
		for _, s := range steps {
			out = append(out, taskRow{item: s, depth: 1})
		}
	}
	return out
}

// todayRows are the tasks done today, then those due by today. The Today
// view's list is todayRows, then comingRows.
func (m *dayModel) todayRows() []taskRow {
	var out []taskRow
	for _, it := range m.done {
		out = append(out, taskRow{item: it})
	}
	return append(out, m.withSteps(m.todayItems(), false)...)
}

// comingRows are the tasks due in the next 7 days.
func (m *dayModel) comingRows() []taskRow {
	return m.withSteps(m.comingItems(), false)
}

// allRows are the All view's list: every open task with all its steps.
func (m *dayModel) allRows() []taskRow {
	return m.withSteps(m.sortedItems(nil), true)
}

// rowsWhere are the rows whose task, or for a step the task it belongs to,
// passes keep.
func rowsWhere(rows []taskRow, keep func(*item) bool) []taskRow {
	var out []taskRow
	for _, r := range rows {
		top := r.item
		if top.stepOf != nil {
			top = top.stepOf
		}
		if keep(top) {
			out = append(out, r)
		}
	}
	return out
}

// followSelection is the ID to select in the rows after: selected while it is
// there, else preferred, else the first row's; "" without rows. When selected
// was open in the rows before and is gone or done after, the open row in its
// place is chosen instead, so the selection doesn't jump to the top.
func followSelection(before, after []taskRow, selected, preferred string) string {
	index := func(rows []taskRow, id string) int {
		return slices.IndexFunc(rows, func(r taskRow) bool { return r.item.task.ID == id })
	}
	wasAt := index(openRows(before), selected)
	if at := index(after, selected); at >= 0 && (wasAt < 0 || !after[at].item.done) {
		return selected
	}
	if open := openRows(after); wasAt >= 0 && len(open) > 0 {
		return open[min(wasAt, len(open)-1)].item.task.ID
	}
	if index(after, preferred) >= 0 {
		return preferred
	}
	if len(after) > 0 {
		return after[0].item.task.ID
	}
	return ""
}

// openRows leave out the tasks done today, which come first in Today.
func openRows(rows []taskRow) []taskRow {
	return slices.DeleteFunc(slices.Clone(rows), func(r taskRow) bool { return r.item.done })
}

// rowLines draws the row in cols columns: the selection mark, the indent, the
// mark that a click completes, the rating, the name, and at the end the
// estimate, from estimateCols, and the due day. A selected row shows its whole
// name, wrapped under the first line.
func (m *dayModel) rowLines(r taskRow, cols int, selected bool) []ui.Row {
	it := r.item
	today, _ := parseDay(m.today)
	due, late := dueLabel(it.due, today)
	if it.done {
		due, late = "done", false
	}
	var right ui.Row
	if n := m.remaining(it); n > 0 && cols >= estimateCols {
		right = rowText(formatMinutes(n), dimStyle)
	}
	if due != "" {
		if len(right) > 0 {
			right = append(right, ui.Text("  ", ui.Style{}))
		}
		style := dimStyle
		if late {
			style = ui.Style{Colour: inkWarn}
		}
		right = append(right, ui.Text(due, style))
	}

	prefix := rowText("  ", ui.Style{})
	if selected {
		prefix = rowText("› ", ui.Style{Colour: inkAccent})
	}
	prefix = append(prefix, ui.Text(strings.Repeat("  ", r.depth), ui.Style{}))
	circle := ui.Text("○", dimStyle)
	if it.done {
		circle = ui.Text("✓", ui.Style{Colour: inkAdd})
	}
	circle.ID = markPrefix + it.task.ID
	prefix = append(prefix, circle, ui.Text(" ", ui.Style{}))
	if style, ok := ratingStyles[it.rating]; ok {
		prefix = append(prefix, ui.Text(it.rating, style), ui.Text(" ", ui.Style{}))
	} else {
		prefix = append(prefix, ui.Text("  ", ui.Style{}))
	}

	room := cols - prefix.Width()
	if len(right) > 0 {
		room -= right.Width() + 1
	}
	room = max(4, room)
	name, suffix := ui.Clean(it.name), ""
	var style ui.Style
	if it.recurring && !it.done {
		style.Colour, suffix = inkAccent, " ↻"
	}
	// Dim also over the recurring colour: a change being sent shows as one.
	style.Dim = it.done || it.task.Pending
	var names []ui.Row
	if selected && ui.Width(name+suffix) > room {
		names = ui.Wrap(name+suffix, room, style)
	} else {
		names = []ui.Row{rowText(fitText(name, room-ui.Width(suffix))+suffix, style)}
	}

	id := rowPrefix + it.task.ID
	first := slices.Concat(prefix, names[0])
	lines := []ui.Row{slices.Concat(first.Pad(cols-right.Width()), right).Clip(cols).WithID(id)}
	gap := rowText(strings.Repeat(" ", prefix.Width()), ui.Style{})
	for _, n := range names[1:] {
		lines = append(lines, slices.Concat(gap, n).Clip(cols).WithID(id))
	}
	return lines
}

// fitText is s cut to n columns, with an ellipsis when cut.
func fitText(s string, n int) string {
	if ui.Width(s) <= n {
		return s
	}
	return ui.Clip(s, max(0, n-1)) + "…"
}

func rowText(s string, style ui.Style) ui.Row { return ui.Row{ui.Text(s, style)} }

// protocolRow joins the spans that differ in nothing but their text.
func protocolRow(r ui.Row) plugin.Row {
	out := plugin.Row{}
	for _, s := range r {
		span := plugin.Span{Text: s.Text(), Style: styleNames(s.Style), ID: s.ID}
		last := len(out) - 1
		switch {
		case span.Text == "":
		case last >= 0 && out[last].Style == span.Style && out[last].ID == span.ID:
			out[last].Text += span.Text
		default:
			out = append(out, span)
		}
	}
	return out
}

func styleNames(s ui.Style) string {
	names := string(s.Colour)
	if s.Bold {
		names += " bold"
	}
	if s.Dim {
		names += " dim"
	}
	if s.Reverse {
		names += " reverse"
	}
	return strings.TrimSpace(names)
}
