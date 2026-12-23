// Package ui builds the rows that every pane draws.
package ui

import (
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Style is how a span looks. The zero value is plain text.
type Style struct {
	Colour, Background Colour
	Bold, Dim, Reverse bool
}

// Colour is "#rrggbb", or a number from 0 to 255 in the terminal's palette. An
// empty one is the terminal's text colour.
type Colour string

const (
	Red    Colour = "1"
	Green  Colour = "2"
	Yellow Colour = "3"
	Blue   Colour = "75"
	Teal   Colour = "80"
	Aqua   Colour = "87"
	Mint   Colour = "114"
	Purple Colour = "141"
	Gold   Colour = "221"
	Grey   Colour = "245"
)

// Span is text in one style. Its text is private, so that only Text can set it
// and nothing unclean reaches the terminal.
type Span struct {
	text  string
	Style Style
	ID    string // what a click on it does, or ""
}

// Row is one line of a pane.
type Row []Span

// Text is a span of s, cleaned.
func Text(s string, style Style) Span {
	return Span{text: Clean(s), Style: style}
}

func (s Span) Text() string { return s.text }

var (
	escapes = regexp.MustCompile(`\x1b[\]PX^_][^\x07\x1b]*(?:\x07|\x1b\\)` + // OSC and other strings
		`|\x1b\[[0-9:;<=>?]*[ -/]*[@-~]` + // CSI
		`|\x1b[@-_]`)
	// Also the characters that reorder the text around them.
	controls = regexp.MustCompile(`[\x00-\x1f\x7f-\x{9f}\x{2028}-\x{202e}\x{2066}-\x{2069}]+`)
)

// Clean makes s one line of plain text: without escape sequences and control
// characters, and with a space for tabs and line ends.
func Clean(s string) string {
	s = escapes.ReplaceAllString(strings.ToValidUTF8(s, "�"), "")
	return controls.ReplaceAllStringFunc(s, func(run string) string {
		if strings.ContainsAny(run, "\t\n\v\f\r\u0085\u2028\u2029") {
			return " "
		}
		return ""
	})
}

// next is the first character of a clean, non-empty s, as the user sees it (an
// emoji sequence is one), and its columns.
func next(s string) (string, int) {
	return ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
}

// Width is the number of columns that clean text takes.
func Width(s string) int {
	width := 0
	for s != "" {
		char, w := next(s)
		width += w
		s = s[len(char):]
	}
	return width
}

// Clip is the start of clean text that fits in n columns. It can be a column
// short, when a wide character doesn't fit.
func Clip(s string, n int) string {
	end := 0
	for end < len(s) {
		char, w := next(s[end:])
		if w > n {
			break
		}
		n -= w
		end += len(char)
	}
	return s[:end]
}

// Wrap cleans text and breaks it into rows for n columns.
func Wrap(text string, n int, style Style) []Row {
	var rows []Row
	for line := range strings.SplitSeq(ansi.Wrap(Clean(text), n, ""), "\n") {
		rows = append(rows, Row{Text(line, style)})
	}
	return rows
}

func (r Row) String() string {
	var b strings.Builder
	for _, s := range r {
		b.WriteString(s.text)
	}
	return b.String()
}

func (r Row) Width() int {
	width := 0
	for _, s := range r {
		width += Width(s.text)
	}
	return width
}

// Clip cuts the row to n columns.
func (r Row) Clip(n int) Row {
	var out Row
	for _, s := range r {
		text := Clip(s.text, n)
		cut := len(text) < len(s.text)
		n -= Width(text)
		s.text = text
		if text != "" {
			out = append(out, s)
		}
		if cut {
			break
		}
	}
	return out
}

// Pad cuts or fills the row to n columns.
func (r Row) Pad(n int) Row {
	out := r.Clip(n)
	if room := n - out.Width(); room > 0 {
		out = append(out, Span{text: strings.Repeat(" ", room), ID: r.id()})
	}
	return out
}

// WithID is the row with the click ID on every span that has none.
func (r Row) WithID(id string) Row {
	out := slices.Clone(r)
	for i := range out {
		if out[i].ID == "" {
			out[i].ID = id
		}
	}
	return out
}

// id is the click ID that the whole row shares, or "".
func (r Row) id() string {
	if len(r) == 0 || slices.ContainsFunc(r, func(s Span) bool { return s.ID != r[0].ID }) {
		return ""
	}
	return r[0].ID
}

// Plain is the rows' text for golden files, one line each.
func Plain(rows []Row) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.String() + "\n")
	}
	return b.String()
}

var (
	// A longer last number is a date, not a version.
	claudeModel = regexp.MustCompile(`^claude-([a-zA-Z]+)-(\d+)-(\d{1,2})\b`)
	letterFirst = regexp.MustCompile(`^[a-zA-Z]`)
)

// Efforts are the effort levels, out of 5.
var Efforts = map[string]int{"low": 1, "medium": 2, "high": 3, "xhigh": 4, "max": 5}

// ModelName is "Opus 5.5" for "claude-opus-5-5" and "Gemini 4 Neon" for
// "gemini-4-neon-high". Other IDs stay as they are.
func ModelName(id string) string {
	if m := claudeModel.FindStringSubmatch(id); m != nil {
		return capital(m[1]) + " " + m[2] + "." + m[3]
	}
	if !strings.HasPrefix(id, "gemini-") {
		return id
	}
	parts := strings.FieldsFunc(id, func(r rune) bool { return r == '-' })
	if last := len(parts) - 1; last >= 2 && Efforts[strings.ToLower(parts[last])] > 0 {
		parts = parts[:last]
	}
	for i, part := range parts {
		parts[i] = capital(part)
	}
	return strings.Join(parts, " ")
}

func capital(s string) string {
	if !letterFirst.MatchString(s) {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
