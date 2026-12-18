package session

import (
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

func equal[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %#v, want %#v", what, got, want)
	}
}

func TestWrap(t *testing.T) {
	for _, c := range []struct {
		name, text string
		cols, rows int
		want       string
	}{
		{"words", "one two three four", 9, 0, "> one two|  three|  four"},
		{"a long word", "abcdefghij", 6, 0, "> abcd|  efgh|  ij"},
		{"a long word between others", "a bcdefgh i", 6, 0, "> a|  bcde|  fgh|  i"},
		{"paragraphs", "a\n\nb", 9, 0, "> a|  b"},
		{"no-break spaces", "a b\u00a0c", 6, 0, "> a|  b\u00a0c"},
		{"max rows", "a\nb\nc", 9, 2, "> a|  b …"},
		{"max rows on a full row", "abcdef ghijkl mnopqr", 8, 2, "> abcdef|  ghij …"},
		{"wide characters", "日本語", 6, 0, "> 日本|  語"},
		{"a wide character in one column", "日 a", 3, 0, "> a"},
		{"escape sequences", "a\x1b]0;x y\ab", 9, 0, "> ab"},
		{"nothing", " \n ", 9, 0, ""},
	} {
		rows := wrap(c.text, c.cols, plain("> "), plain("  "), ui.Style{Dim: true}, c.rows)
		equal(t, c.name, strings.ReplaceAll(strings.TrimSuffix(ui.Plain(rows), "\n"), "\n", "|"), c.want)
	}
}

func TestSpreadAndFlow(t *testing.T) {
	a, b := plain("aaa"), plain("bb")
	equal(t, "room", ui.Plain(spread(a, b, 8)), "aaa   bb\n")
	equal(t, "two columns between", ui.Plain(spread(a, b, 7)), "aaa  bb\n")
	equal(t, "one column between", ui.Plain(spread(a, b, 6)), "aaa\nbb\n")
	equal(t, "only right", ui.Plain(spread(nil, b, 6)), "bb\n")
	equal(t, "neither", len(spread(nil, nil, 6)), 0)
	equal(t, "flow", ui.Plain(flow([]ui.Row{a, nil, b, a}, 8)), "aaa  bb\naaa\n")
	equal(t, "dots", dots(a, nil, b).String(), "aaa · bb")
}

func TestLengths(t *testing.T) {
	equal(t, "span", strings.Join([]string{span(-1), span(59), span(157), span(3900)}, " "), "0s 59s 2m37s 1h05m")
	equal(t, "clock", strings.Join([]string{clock(42), clock(65), clock(3723)}, " "), "0:42 1:05 1:02:03")
	equal(t, "tokens", strings.Join([]string{tokens(999), tokens(1500), tokens(999499), tokens(999500)}, " "), "999 2k 999k 1.0M")
	equal(t, "time left", strings.Join([]string{timeLeft(1), timeLeft(61), timeLeft(3600), timeLeft(90000)}, " "), "1m 2m 1h0m 1d1h")
	equal(t, "minutes", minutes(59)+" "+minutes(65), "59m 1h 05m")
	equal(t, "percent", percent(58.5), "59%")
}

// clicked is the text that a click ID covers, one line for each row with it.
func clicked(rows []ui.Row, id string) string {
	var out []string
	for _, row := range rows {
		own := slices.DeleteFunc(slices.Clone(row), func(s ui.Span) bool { return s.ID != id })
		if len(own) > 0 {
			out = append(out, own.String())
		}
	}
	return strings.Join(out, "\n")
}
