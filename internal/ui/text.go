// Package ui cleans and measures the text that commands and panes show.
package ui

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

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

// Visible is s with a code such as \x1b for each character that can't be seen, but for
// tabs and line ends. So nothing that an agent would read is missing from it.
func Visible(s string) string {
	return Escape(strings.ReplaceAll(s, "\r\n", "\n"), func(r rune) string { return strings.Trim(strconv.QuoteRuneToASCII(r), "'") })
}

// Escape is s with a code for each character that can't be seen, but for tabs and line ends.
func Escape(s string, code func(rune) string) string {
	var out strings.Builder
	before := rune(0)
	for _, r := range s {
		if r == '\n' || r == '\t' || seen(r, before) {
			out.WriteRune(r)
		} else {
			out.WriteString(code(r))
		}
		before = r
	}
	return out.String()
}

const (
	blankBraille = '\u2800'
	emojiStyle   = '\ufe0f' // shows the symbol before it as an emoji
)

func seen(r, before rune) bool {
	switch {
	case r == emojiStyle:
		return unicode.In(before, unicode.So, unicode.Sm)
	case r == blankBraille || unicode.In(r, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point):
		return false
	}
	return strconv.IsGraphic(r)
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
