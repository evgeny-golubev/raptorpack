package ui

import (
	"slices"
	"strings"
)

// BoxMin is the width below which a box is a heading with its rows under it.
const BoxMin = 36

// FoldPrefix starts the click ID of a box's top row, before the box's name.
const FoldPrefix = "fold:"

// Box is a framed part of a pane.
type Box struct {
	Name   string // in the click ID; a box without one doesn't fold
	Title  string // in bold and the box's ink
	Styled Row    // instead of Title, for one with its own colours
	Right  Row    // at the end of the top row, when it fits
	Ink    Ink
	Phase  float64 // moves the gradient, see Gradient
	Folded bool
	Focus  bool // highlights the title
}

// BoxInner is the columns and the rows, at least one, inside the frame of a box
// that is cols wide and height rows in all.
func BoxInner(cols, height int) (n, body int) {
	if cols < BoxMin {
		return cols, max(1, height-1)
	}
	return cols - 4, max(1, height-2)
}

// Rows draws the box in cols columns. body gets the columns inside the frame,
// and isn't called for a folded box.
func (b Box) Rows(cols int, body func(cols int) []Row) []Row {
	narrow := cols < BoxMin
	var top Row
	if narrow {
		top = b.title(cols)
		if len(b.Right) > 0 {
			right := len(top)
			top = slices.Concat(top, Row{Text(" ", Style{})}, b.Right)
			for i := range top[right:] {
				top[right+i].Style.Dim = true
			}
		}
		top = top.Clip(cols)
	} else {
		top = b.top(cols)
	}
	if b.Name != "" {
		top = top.WithID(FoldPrefix + b.Name)
	}
	out := []Row{top}
	if b.Folded {
		return out
	}
	if narrow {
		for _, r := range body(cols) {
			out = append(out, r.Clip(cols))
		}
		return out
	}
	left := Style{Colour: b.Ink.at(0, cols, b.Phase)}
	right := Style{Colour: b.Ink.at(cols-1, cols, b.Phase)}
	for _, r := range body(cols - 4) {
		framed := slices.Concat(Row{Text("│ ", left)}, r.Pad(cols-4), Row{Text(" │", right)})
		out = append(out, framed.WithID(r.id()))
	}
	return append(out, b.Ink.Paint("╰"+strings.Repeat("─", cols-2)+"╯", Style{}, 0, cols, b.Phase))
}

func (b Box) title(cols int) Row {
	mark := ""
	if b.Name != "" && b.Folded {
		mark = "▸ "
	} else if b.Name != "" && cols < BoxMin {
		mark = "▾ "
	}
	ink, style := b.Ink, Style{Bold: true}
	if b.Focus {
		ink.Gradient, style = nil, Style{Reverse: true}
	}
	if b.Styled == nil {
		return ink.Paint(mark+b.Title, style, 2, cols, b.Phase)
	}
	ink.Gradient = nil
	title := slices.Concat(ink.Paint(mark, style, 2, cols, b.Phase), b.Styled)
	for i := range title {
		title[i].Style.Reverse = title[i].Style.Reverse || b.Focus
	}
	return title
}

// top is the title on the left and Right at the end, joined by the border.
func (b Box) top(cols int) Row {
	var tail Row
	if len(b.Right) > 0 {
		space := Row{Text(" ", Style{})}
		tail = slices.Concat(space, b.Right, space)
	}
	room := cols - 5 - tail.Width()
	if room < 4 {
		tail, room = nil, cols-5
	}
	title := b.title(cols).Clip(room)
	start, end := "╭ ", "╮"
	if b.Folded {
		start, end = "╶ ", "╴"
	}
	from := 3 + title.Width()
	fill := cols - 1 - from - tail.Width()
	paint := func(text string, from int) Row {
		return b.Ink.Paint(text, Style{}, from, cols, b.Phase)
	}
	return slices.Concat(paint(start, 0), title, Row{Text(" ", Style{})},
		paint(strings.Repeat("─", fill), from), tail, paint(end, cols-1))
}
