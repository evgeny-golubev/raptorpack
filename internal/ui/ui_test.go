package ui

import (
	"strings"
	"testing"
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
	}
}

func TestVisible(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a\r\n\tb é 日本", "a\n\tb é 日本"},
		{"\x1b[2J\u202e\u200b\u00ad", `\x1b[2J\u202e\u200b\u00ad`},
		{"a\ufe00b\ufe0fc\U000e0100\U000e01ef", `a\ufe00b\ufe0fc\U000e0100\U000e01ef`},
		{"\u034f\u115f\u1160\u17b4\u180b\u180f\u2800\u3164\uffa0", `\u034f\u115f\u1160\u17b4\u180b\u180f\u2800\u3164\uffa0`},
		{"❤\ufe0f ⚠\ufe0f ▶\ufe0f ↔\ufe0f", "❤\ufe0f ⚠\ufe0f ▶\ufe0f ↔\ufe0f"},
		{"❤\ufe0f\ufe0f❤\ufe0e\ufe0f", "❤\ufe0f\\ufe0f❤\\ufe0e\\ufe0f"},
		{"\ufe0f \ufe0f", `\ufe0f \ufe0f`},
		{"e\u0301 🇺🇦 👍🏽", "e\u0301 🇺🇦 👍🏽"},
	} {
		equal(t, "Visible", Visible(c.in), c.want)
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
