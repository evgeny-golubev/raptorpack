package session

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// plain is a row in the terminal's own colour.
func plain(s string) ui.Row { return styled(s, ui.Style{}) }

func dim(s string) ui.Row { return styled(s, ui.Style{Dim: true}) }

func bold(s string) ui.Row { return styled(s, ui.Style{Bold: true}) }

func coloured(s string, colour ui.Colour) ui.Row { return styled(s, ui.Style{Colour: colour}) }

func styled(s string, style ui.Style) ui.Row { return ui.Row{ui.Text(s, style)} }

// dots joins the parts with a dim "·".
func dots(parts ...ui.Row) ui.Row { return join(dim(" · "), parts) }

// join leaves out empty parts.
func join(between ui.Row, parts []ui.Row) ui.Row {
	var out ui.Row
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, between...)
		}
		out = append(out, part...)
	}
	return out
}

// spread puts left and right at the two ends of a row of n columns, or on a row
// each when less than two columns are left between them. Either can be empty.
func spread(left, right ui.Row, n int) []ui.Row {
	if len(left) > 0 && len(right) > 0 {
		if gap := n - left.Width() - right.Width(); gap >= 2 {
			return []ui.Row{slices.Concat(left, plain(strings.Repeat(" ", gap)), right)}
		}
	}
	return slices.DeleteFunc([]ui.Row{left, right}, func(r ui.Row) bool { return len(r) == 0 })
}

// flow joins parts with two spaces into as few rows of n columns as they fit.
func flow(parts []ui.Row, n int) []ui.Row {
	var out []ui.Row
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		if last := len(out) - 1; last >= 0 && out[last].Width()+2+part.Width() <= n {
			out[last] = slices.Concat(out[last], plain("  "), part)
		} else {
			out = append(out, part)
		}
	}
	return out
}

// wrap breaks text into rows of n columns, each paragraph on a new one, but not at
// a no-break space. The first row starts with first, the others with rest. With a
// maxRows, a longer text ends in "…"; 0 is no limit.
func wrap(text string, n int, first, rest ui.Row, style ui.Style, maxRows int) []ui.Row {
	var out []ui.Row
	start, line := first, ""
	room := func() int { return max(1, n-start.Width()) }
	end := func() {
		out = append(out, slices.Concat(start, styled(line, style)))
		start, line = rest, ""
	}
	for paragraph := range strings.SplitSeq(text, "\n") {
		for _, word := range strings.FieldsFunc(ui.Clean(paragraph), breaks) {
			if line != "" && ui.Width(line)+1+ui.Width(word) > room() {
				end()
			}
			for ui.Width(word) > room() {
				line = ui.Clip(word, room())
				if line == "" { // a wide character in one column
					word = ""
					break
				}
				word = word[len(line):]
				end()
			}
			if line != "" && word != "" {
				line += " "
			}
			line += word
		}
		if line != "" {
			end()
		}
	}
	if maxRows > 0 && len(out) > maxRows {
		out = out[:maxRows]
		out[maxRows-1] = slices.Concat(out[maxRows-1].Clip(n-2), styled(" …", style))
	}
	return out
}

func breaks(r rune) bool { return unicode.IsSpace(r) && r != noBreak }

const noBreak = '\u00a0'

// column is where t is on a line of n columns between two times. In floats, as a
// time from a file can be any number, and a product of two would overflow.
func column(t, from, to int64, n int) int {
	at := (float64(t) - float64(from)) * float64(n-1) / max(1, float64(to)-float64(from))
	return int(max(0, min(at, float64(n-1))))
}

func tokens(n int64) string {
	switch {
	case n >= 999500:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return fmt.Sprint(n)
}

// span is a length in seconds as 7s, 2m37s or 1h05m.
func span(seconds int64) string {
	s := max(0, seconds)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm%02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh%02dm", s/3600, s%3600/60)
}

// clock is a length in seconds as 0:42 or 1:02:03.
func clock(seconds int64) string {
	s := max(0, seconds)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s%3600/60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// percent is a rounded one, such as "58%".
func percent(p float64) string {
	return fmt.Sprintf("%.0f%%", math.Floor(p+0.5))
}
