package transcript

import (
	"strings"
	"testing"
)

type textCase struct{ in, want string }

func checkText(t *testing.T, name string, f func(string) string, cases []textCase) {
	t.Helper()
	for _, c := range cases {
		if got := f(c.in); got != c.want {
			t.Errorf("%s(%q): got %q, want %q", name, c.in, got, c.want)
		}
	}
}

func TestFirstLine(t *testing.T) {
	checkText(t, "firstLine", firstLine, []textCase{
		{"", ""},
		{" \n\t\n", ""},
		{"one", "one"},
		{"\n\n  one \r\ntwo", "one"},
		{"\vone\v\n", "one"},
		{" é \n", " é "},
	})
}

func TestPlanTitle(t *testing.T) {
	checkText(t, "PlanTitle", PlanTitle, []textCase{
		{"", ""},
		{"\n## Fix the cart\n\nText", "Fix the cart"},
		{"Fix #3", "Fix #3"},
		{"#Fix", "Fix"},
	})
}

func TestTrimAnswer(t *testing.T) {
	a := strings.Repeat("a", 509)
	checkText(t, "trimAnswer", trimAnswer, []textCase{
		{"short é", "short é"},
		{a + "aaa", a + "aaa"},
		{a + "aaé tail", a + "aa"},
		{a + "aé tail", a + "aé"},
		{a + "\U0001f980 tail", a},
	})
}

func TestShortPath(t *testing.T) {
	t.Setenv("HOME", "/Users/me")
	for _, c := range []struct{ path, root, want string }{
		{"/src/app/lib/a.lua", "/src/app", "lib/a.lua"},
		{"/src/app", "/src/app", "/src/app"},
		{"/src/apple/a.lua", "/src/app", "/src/apple/a.lua"},
		{"/src/app/a.lua", "", "/src/app/a.lua"},
		{"/Users/me/app/a.lua", "/Users/me/app", "a.lua"},
		{"/Users/me/notes.md", "", "~/notes.md"},
		{"/Users/me", "/src/app", "~"},
		{"/Users/me2/notes.md", "", "/Users/me2/notes.md"},
		{"", "", ""},
	} {
		if got := ShortPath(c.path, c.root); got != c.want {
			t.Errorf("%q from %q: got %q, want %q", c.path, c.root, got, c.want)
		}
	}

	t.Setenv("HOME", "")
	if got := ShortPath("/a", ""); got != "/a" {
		t.Errorf("without a home: got %q", got)
	}
}

func TestShortURL(t *testing.T) {
	checkText(t, "shortURL", shortURL, []textCase{
		{"https://developers.openai.com/codex/cli/", "developers.openai.com/codex/cli"},
		{"http://a.example//", "a.example"},
		{"https://me:abc@a.example/x?token=abc&b=1", "•••@a.example/x?token=•••&b=1"},
		{"see https://a.example", "see https://a.example"},
		{"", ""},
	})
}

func TestShortMCP(t *testing.T) {
	for _, c := range []struct{ name, server, want string }{
		{"mcp__claude_ai_Atlassian_MCP__createJiraIssue", "", "atlassian·createJiraIssue"},
		{"mcp__plugin_engineering_Git_mcp__pull__all", "", "git·pull__all"},
		{"mcp__a___b", "", "a·_b"},
		{"createIssue", "Jira_MCP", "jira·createIssue"},
		{"mcp____x", "", "mcp____x"},
		{"mcp__a__", "", "mcp__a__"},
		{"Read", "", "Read"},
	} {
		if got := shortMCP(c.name, c.server); got != c.want {
			t.Errorf("%q of %q: got %q, want %q", c.name, c.server, got, c.want)
		}
	}
}

func TestEpoch(t *testing.T) {
	for stamp, want := range map[string]int64{
		"1970-01-01T00:01:05.123Z":             65,
		"2026-07-06T12:00:00.123Z":             1783339200,
		"2026-07-06T12:00:00":                  1783339200,
		"2026-07-06T13:00:00+01:00":            1783339200,
		"2026-07-06T06:30:00.5-0530":           1783339200,
		"2026-07-06T12:00:00 and more":         1783339200,
		"2026-07-06T12:00:00+01:00 x":          1783339200,
		"2024-02-29T23:59:59Z":                 1709251199,
		"2026-07-06 12:00:00Z":                 0,
		"99999999999999999999-07-06T12:00:00Z": 0,
		"99999999999-01-01T00:00:00Z":          0,
		"2026-999999999999-06T12:00:00Z":       0,
		"9999-12-31T23:59:59Z":                 253402300799,
		"":                                     0,
	} {
		if got := epoch(stamp); got != want {
			t.Errorf("%q: got %d, want %d", stamp, got, want)
		}
	}
}
