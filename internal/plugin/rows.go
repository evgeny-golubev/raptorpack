package plugin

import (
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
}

// UI is the row as a pane draws it.
func (r Row) UI(theme ui.Theme) ui.Row {
	out := make(ui.Row, len(r))
	for i, s := range r {
		out[i] = ui.Text(s.Text, styleOf(s.Style, theme))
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
	}
}
