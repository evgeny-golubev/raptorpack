package ui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
)

const (
	family = "👩‍👩‍👧" // one character of 2 columns, from 5 code points
	flag   = "🇺🇦"
)

func equal[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %#v, want %#v", what, got, want)
	}
}

func plain(s string) Row { return Row{Text(s, Style{})} }

func body(lines ...string) func(int) []Row {
	return func(int) []Row {
		var out []Row
		for _, l := range lines {
			out = append(out, plain(l))
		}
		return out
	}
}

func TestClean(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a\x1b[H\x1b[2Jb\x1bc\ad", "abcd"},
		{"\x1b[1;38;2;1;2;3mé ✓\x1b[0m", "é ✓"},
		{"a\x1b]0;title\ab\x1b]8;;http://x\x1b\\c", "abc"},
		{"a\x1bP1$r\x1b\\b", "ab"},
		{"a\x1b]never ended", "anever ended"},
		{"a\x1b\x1b[H[2Jb", "a[2Jb"},
		{"a\u009b2Jb\x7f", "a2Jb"},
		{"a\x9b2Jb", "a�2Jb"},
		{"cut \xf0\x9f\x91", "cut �"},
		{"one\r\n\ttwo\vthree", "one two three"},
		{"abc\u202edef\u2066", "abcdef"},
		{family + flag, family + flag},
	} {
		equal(t, "Clean", Clean(c.in), c.want)
		equal(t, "Clean again", Clean(c.want), c.want)
		equal(t, "Text", Text(c.in, Style{}).Text(), c.want)
		equal(t, "Paint", Ink{Colour: Red}.Paint(c.in, Style{}, 0, 9, 0).String(), c.want)
	}
}

func TestWidthAndClip(t *testing.T) {
	for _, c := range []struct {
		in    string
		width int
		n     int
		want  string
	}{
		{"é ✓", 3, 2, "é "},
		{"abcdef", 6, 3, "abc"},
		{"日本語", 6, 5, "日本"},
		{"a" + family + "b", 4, 2, "a"},
		{"a" + family + "b", 4, 3, "a" + family},
		{flag + flag, 4, 3, flag},
		{"👍🏽!", 3, 1, ""},
		{"❤️x", 3, 2, "❤️"},
		{"ée", 2, 1, "é"},
		{"abc", 3, 0, ""},
		{"abc", 3, -1, ""},
		{"", 0, 5, ""},
	} {
		equal(t, "width of "+c.in, Width(c.in), c.width)
		equal(t, "clip of "+c.in, Clip(c.in, c.n), c.want)
	}
	for _, glyph := range strings.Split("╭╮╰╯│─╶╴▸▾▰▱▮▯●○✓✗", "") {
		equal(t, "width of "+glyph, Width(glyph), 1)
	}
}

func TestRow(t *testing.T) {
	row := Row{Text("ab", Style{Colour: Red}), Text("日本", Style{Bold: true})}
	equal(t, "width", row.Width(), 6)
	clipped := row.Clip(5)
	equal(t, "clip", clipped.String(), "ab日")
	equal(t, "clip keeps the style", clipped[1].Style, Style{Bold: true})
	equal(t, "nothing after a cut", Row{Text("日", Style{}), Text("x", Style{})}.Clip(1).String(), "")
	equal(t, "pad after a wide character", row.Pad(5).String(), "ab日 ")
	equal(t, "pad", row.Pad(8).String(), "ab日本  ")
	equal(t, "pad of nothing", Row(nil).Pad(3).String(), "   ")

	row[0].ID = "mark"
	with := row.WithID("row")
	equal(t, "a span's own ID", with[0].ID, "mark")
	equal(t, "the row's ID", with[1].ID, "row")
	equal(t, "the row itself", row[1].ID, "")
	padded := with.Pad(8)
	equal(t, "padding between two IDs", padded[len(padded)-1].ID, "")
	padded = plain("a").WithID("row").Pad(8)
	equal(t, "padding of a clickable row", padded[1].ID, "row")
	equal(t, "Plain", Plain([]Row{plain("a"), nil, plain("b")}), "a\n\nb\n")
}

func TestModelName(t *testing.T) {
	for id, want := range map[string]string{
		"claude-haiku-5-5":          "Haiku 5.5",
		"claude-haiku-4-5-20251001": "Haiku 4.5",
		"claude-opus-5-5[1m]":       "Opus 5.5",
		"claude-sonnet-4-20250514":  "claude-sonnet-4-20250514",
		"gemini-4-neon-high":        "Gemini 4 Neon",
		"gemini-4-neon":             "Gemini 4 Neon",
		"gemini-high":               "Gemini High",
		"gpt-6":                     "gpt-6",
		"":                          "",
	} {
		equal(t, id, ModelName(id), want)
	}
	equal(t, "effort", Efforts["high"], 3)
}

func TestThemes(t *testing.T) {
	colour := regexp.MustCompile(`^#[0-9A-F]{6}$`)
	accents := map[Colour]bool{}
	for _, kind := range []agent.Kind{agent.Claude, agent.Codex, agent.Agy, agent.Pi, agent.OpenCode, agent.Cursor} {
		theme := ThemeOf(kind)
		accents[theme.Accent] = true
		for _, c := range []Colour{theme.Accent, theme.Agent, theme.Clock} {
			equal(t, string(kind)+" colour "+string(c), colour.MatchString(string(c)), true)
		}
		equal(t, string(kind)+" ink", theme.Ink.Colour, theme.Accent)
		equal(t, string(kind)+" gradient", len(theme.Ink.Gradient) >= 2 && !slices.Contains(theme.Ink.Gradient, rgb("")), true)
	}
	equal(t, "different accents", len(accents), 6)
	equal(t, "an unknown agent", ThemeOf("other").Accent, ThemeOf(agent.Claude).Accent)

	codex := ThemeOf(agent.Codex).Ink
	equal(t, "the gradient's start", codex.at(0, 40, 0), "#3B82F6")
	equal(t, "the gradient's end", codex.at(39, 40, 0), "#6366F1")
}

func TestGradient(t *testing.T) {
	g := Gradient{{0, 0, 0}, {255, 0, 0}, {255, 255, 0}}
	for _, c := range []struct {
		t, phase float64
		want     Colour
	}{
		{0, 0, "#000000"},
		{0.25, 0, "#800000"},
		{1, 0, "#FFFF00"},
		{0, 1, "#FFFF00"},
		{0, 2, "#000000"},
		{1, 7, "#000000"},
		{0.5, 0.5, "#000000"},
	} {
		equal(t, "colour", g.at(c.t, c.phase), c.want)
	}
	equal(t, "one colour", Gradient{{1, 2, 3}}.at(0.7, 0), "#010203")

	ink := Ink{Gradient: g}
	row := ink.Paint("a"+family+"b", Style{Bold: true}, 0, 4, 0)
	equal(t, "text", row.String(), "a"+family+"b")
	equal(t, "an emoji is one span", row[1].Text(), family)
	equal(t, "columns count", row[2].Style, Style{Colour: "#FFFF00", Bold: true})
	equal(t, "one colour is one span", len(Ink{Colour: Red}.Paint("abc", Style{}, 0, 3, 0)), 1)
}

func TestGauge(t *testing.T) {
	half := Ink{Colour: Mint}.Gauge(0.5, 4, "▰", "▱")
	equal(t, "half", half.String(), "▰▰▱▱")
	equal(t, "on", half[0].Style, Style{Colour: Mint})
	equal(t, "off", half[1].Style, Style{Dim: true})
	equal(t, "full", ThemeOf(agent.Agy).Ink.Gauge(1, 5, "▮", "▯").String(), "▮▮▮▮▮")
	equal(t, "over", Ink{}.Gauge(1.7, 3, "▰", "▱").String(), "▰▰▰")
	equal(t, "under", Ink{}.Gauge(-1, 3, "▰", "▱").String(), "▱▱▱")
	equal(t, "high", LevelColour(95), Red)
	equal(t, "middle", LevelColour(75), Yellow)
	equal(t, "low", LevelColour(10), Mint)
}

func TestBox(t *testing.T) {
	box := Box{Title: "TITLE", Right: Row{Text("right", Style{Dim: true})}, Ink: Ink{Colour: Grey}}
	rows := box.Rows(40, func(n int) []Row {
		equal(t, "columns inside", n, 36)
		return body(strings.Repeat("x", n+10), "日本"+family, "")(n)
	})
	equal(t, "box", Plain(rows), strings.Join([]string{
		"╭ TITLE " + strings.Repeat("─", 24) + " right ╮",
		"│ " + strings.Repeat("x", 36) + " │",
		"│ 日本" + family + strings.Repeat(" ", 30) + " │",
		"│ " + strings.Repeat(" ", 36) + " │",
		"╰" + strings.Repeat("─", 38) + "╯",
		"",
	}, "\n"))
	equal(t, "title", rows[0][1].Style, Style{Colour: Grey, Bold: true})
	equal(t, "border", rows[0][0].Style, Style{Colour: Grey})

	// Every row fills the width, whatever the title.
	for _, cols := range []int{BoxMin, 41, 80} {
		for _, title := range []string{"", strings.Repeat("日", 50), strings.Repeat("a"+family, 30)} {
			box.Title, box.Ink = title, ThemeOf(agent.Claude).Ink
			for _, row := range box.Rows(cols, body(title)) {
				equal(t, "width of "+row.String(), row.Width(), cols)
			}
		}
	}

	box.Title, box.Right = "TITLE", plain(strings.Repeat("r", 33))
	equal(t, "no room for the right", box.Rows(40, body())[0].String(), "╭ TITLE "+strings.Repeat("─", 31)+"╮")
}

func TestBoxFolds(t *testing.T) {
	box := Box{Name: "Log", Title: "LOG", Right: plain("7"), Ink: ThemeOf(agent.Claude).Ink, Folded: true}
	rows := box.Rows(40, func(int) []Row {
		t.Error("drew the body of a folded box")
		return nil
	})
	equal(t, "folded", Plain(rows), "╶ ▸ LOG "+strings.Repeat("─", 28)+" 7 ╴\n")
	for _, span := range rows[0] {
		equal(t, "click on "+span.Text(), span.ID, "fold:Log")
	}
	equal(t, "folded and narrow", Plain(box.Rows(20, nil)), "▸ LOG 7\n")

	box.Folded, box.Focus = false, true
	title := func(text string) Style {
		top := box.Rows(40, body())[0]
		i := slices.IndexFunc(top, func(s Span) bool { return s.Text() == text })
		if i < 0 {
			t.Fatalf("no span %q in %q", text, top)
		}
		return top[i].Style
	}
	equal(t, "focus", title("LOG"), Style{Colour: box.Ink.Colour, Reverse: true})
	box.Styled = Row{Text("✓", Style{Colour: Mint}), Text(" last turn", Style{Bold: true})}
	equal(t, "styled title", title("✓"), Style{Colour: Mint, Reverse: true})
	box.Focus, box.Folded = false, true
	equal(t, "mark of a styled title", title("▸ "), Style{Colour: box.Ink.Colour, Bold: true})
	equal(t, "the title given stays", box.Styled[0].Style, Style{Colour: Mint})
}

func TestBoxClicks(t *testing.T) {
	rows := Box{}.Rows(40, func(int) []Row {
		return []Row{
			plain("member").WithID("member:1"),
			{Text("a", Style{}), {text: "[Stop]", ID: "stop"}},
		}
	})
	for _, span := range rows[1] {
		equal(t, "the whole line", span.ID, "member:1")
	}
	ids := []string{}
	for _, span := range rows[2] {
		ids = append(ids, span.ID)
	}
	if !slices.Equal(ids, []string{"", "", "stop", "", ""}) {
		t.Errorf("a button: %q", ids)
	}
	equal(t, "no fold without a name", rows[0][0].ID, "")
}

func TestNarrowBox(t *testing.T) {
	box := Box{Title: "TITLE"}
	equal(t, "heading", Plain(box.Rows(BoxMin-1, body("body"))), "TITLE\nbody\n")

	box = Box{Name: "Main", Title: "日本語 · main", Right: plain("running"), Ink: ThemeOf(agent.Pi).Ink}
	rows := box.Rows(20, func(n int) []Row {
		equal(t, "columns", n, 20)
		return body("1234567890123456789"+family, strings.Repeat("日", 30))(n)
	})
	equal(t, "width 20", Plain(rows), "▾ 日本語 · main runn\n1234567890123456789\n"+strings.Repeat("日", 10)+"\n")
	equal(t, "right is dim", rows[0][len(rows[0])-1].Style, Style{Dim: true})
	equal(t, "the right given stays", box.Right[0].Style, Style{})
}

func TestBoxPhase(t *testing.T) {
	ink := ThemeOf(agent.Codex).Ink
	still := Box{Title: "turn", Ink: ink}.Rows(40, body("x"))
	moved := Box{Title: "turn", Ink: ink, Phase: 1}.Rows(40, body("x"))
	equal(t, "same text", Plain(moved), Plain(still))
	for i := range still {
		first, last := still[i][0].Style, still[i][len(still[i])-1].Style
		equal(t, "left", first.Colour, Colour("#3B82F6"))
		equal(t, "right", last.Colour, Colour("#6366F1"))
		equal(t, "moved left", moved[i][0].Style, last)
		equal(t, "moved right", moved[i][len(moved[i])-1].Style, first)
	}
}
