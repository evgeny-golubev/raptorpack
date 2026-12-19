package plugin

import (
	"regexp"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

const maxRows = 5000

// Render is everything that the plugin's tab shows.
type Render struct {
	Rows     []Row   `json:"rows"`
	Footer   Row     `json:"footer,omitempty"`   // one row at the bottom
	Pinned   int     `json:"pinned,omitempty"`   // how many of the first Rows stay on top
	Selected *[2]int `json:"selected,omitempty"` // the first and last selected of Rows, from 0
}

// Row is one line, in parts that differ in style or click ID.
type Row []Span

type Span struct {
	Text string `json:"text"`
	// Style has names with spaces between: accent, dim, add, del, warn, error,
	// bold and reverse. Others do nothing, and the last colour wins.
	Style string `json:"style,omitempty"`
	ID    string `json:"id,omitempty"` // in the Click on it
	// Fg and Bg are #rrggbb colours that win over the style's. Others do
	// nothing.
	Fg string `json:"fg,omitempty"`
	Bg string `json:"bg,omitempty"`
}

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// The colours that a plugin draws its rows with in ui, so that RowOf can send
// them as style names, which the pane turns into the theme's colours.
const (
	InkAccent ui.Colour = "accent"
	InkAdd    ui.Colour = "add"
	InkDel    ui.Colour = "del"
	InkWarn   ui.Colour = "warn"
	InkError  ui.Colour = "error"
)

// UI is the row as a pane draws it.
func (r Row) UI(theme ui.Theme) ui.Row {
	out := make(ui.Row, len(r))
	for i, s := range r {
		style := styleOf(s.Style, theme)
		if hexColour.MatchString(s.Fg) {
			style.Colour = ui.Colour(s.Fg)
		}
		if hexColour.MatchString(s.Bg) {
			style.Background = ui.Colour(s.Bg)
		}
		out[i] = ui.Text(s.Text, style)
		out[i].ID = s.ID
	}
	return out
}

func styleOf(names string, theme ui.Theme) ui.Style {
	var style ui.Style
	for name := range strings.FieldsSeq(names) {
		switch name {
		case "accent":
			style.Colour = theme.Accent
		case "add":
			style.Colour = ui.Green
		case "del", "error":
			style.Colour = ui.Red
		case "warn":
			style.Colour = ui.Yellow
		case "bold":
			style.Bold = true
		case "dim":
			style.Dim = true
		case "reverse":
			style.Reverse = true
		}
	}
	return style
}

// RowOf is a row drawn in ui with the Ink colours and #rrggbb ones, as the
// protocol sends it. It joins the spans that differ in nothing but their text.
func RowOf(r ui.Row) Row {
	out := Row{}
	for _, s := range r {
		span := Span{Text: s.Text(), ID: s.ID}
		style := s.Style
		if hexColour.MatchString(string(style.Colour)) {
			span.Fg, style.Colour = string(style.Colour), ""
		}
		if hexColour.MatchString(string(style.Background)) {
			span.Bg = string(style.Background)
		}
		span.Style = styleNames(style)
		last := len(out) - 1
		switch {
		case span.Text == "":
		case last >= 0 && SameLook(out[last], span):
			out[last].Text += span.Text
		default:
			out = append(out, span)
		}
	}
	return out
}

// SameLook tells whether two spans differ only in their text.
func SameLook(a, b Span) bool {
	a.Text = b.Text
	return a == b
}

// styleNames is the reverse of styleOf.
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

func (r Render) fit() Render {
	r.Rows = r.Rows[:min(len(r.Rows), maxRows)]
	for room(r) < 0 && len(r.Rows) > 0 {
		r.Rows = r.Rows[:len(r.Rows)*9/10]
	}
	return r
}

// clean makes r safe to draw: Pinned and Selected are always inside Rows.
func (r Render) clean() Render {
	r.Rows = r.Rows[:min(len(r.Rows), maxRows)]
	for _, row := range r.Rows {
		row.clean()
	}
	r.Footer.clean()
	r.Pinned = max(0, min(r.Pinned, len(r.Rows)))
	if s := r.Selected; s != nil && (s[0] < 0 || s[1] < s[0] || s[1] >= len(r.Rows)) {
		r.Selected = nil
	}
	return r
}

func (r Row) clean() {
	for i := range r {
		r[i].Text = ui.Clean(r[i].Text)
		if !hexColour.MatchString(r[i].Fg) {
			r[i].Fg = ""
		}
		if !hexColour.MatchString(r[i].Bg) {
			r[i].Bg = ""
		}
	}
}
