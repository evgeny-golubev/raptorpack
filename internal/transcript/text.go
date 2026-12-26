// Package transcript reads agents' transcripts into a state.
package transcript

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Lua's %s. Go's \s lacks \v, and unicode.IsSpace has more.
const space = " \t\n\v\f\r"

func hasText(s string) bool { return strings.Trim(s, space) != "" }

// firstLine is the first line that isn't blank, trimmed.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimLeft(s, space), "\n")
	return strings.TrimRight(line, space)
}

// PlanTitle is a plan's first line without Markdown heading marks.
func PlanTitle(plan string) string {
	line := firstLine(plan)
	if title := strings.TrimLeft(line, "#"); title != line {
		return strings.TrimLeft(title, space)
	}
	return line
}

// Start is the first n bytes of a long text and the rest of the word there, since Mask
// doesn't know half a credential.
func Start(text string, n int) string {
	if len(text) > n {
		if end := strings.IndexAny(text[n:], space); end >= 0 {
			return text[:n+end]
		}
	}
	return text
}

const answerLimit = 512

// trimAnswer cuts a subagent's stored answer, of which only two lines are shown.
func trimAnswer(text string) string {
	if len(text) <= answerLimit {
		return text
	}
	end := answerLimit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	// A copy, or the whole answer would stay in memory.
	return strings.Clone(text[:end])
}

// ShortPath is a path from root, which may be "", or else from the home folder.
func ShortPath(path, root string) string {
	if root != "" {
		if rest, ok := strings.CutPrefix(path, root+"/"); ok {
			return rest
		}
	}
	if home := os.Getenv("HOME"); home != "" {
		if rest, ok := strings.CutPrefix(path, home); ok && (rest == "" || rest[0] == '/') {
			return "~" + rest
		}
	}
	return path
}

var urlScheme = regexp.MustCompile(`^https?://`)

func shortURL(url string) string {
	return strings.TrimRight(urlScheme.ReplaceAllString(Mask(url), ""), "/")
}

var mcpName = regexp.MustCompile(`(?s)^mcp__([^_].*?)__(.+)$`)

// shortMCP is an MCP tool as `server·tool`. Without a server, the name may hold
// it, as in mcp__server__tool.
func shortMCP(name, server string) string {
	if server == "" {
		m := mcpName.FindStringSubmatch(name)
		if m == nil {
			return name
		}
		server, name = m[1], m[2]
	}
	for _, prefix := range []string{"claude_ai_", "plugin_engineering_", "plugin_"} {
		server = strings.TrimPrefix(server, prefix)
	}
	for _, suffix := range []string{"_MCP", "_mcp"} {
		server = strings.TrimSuffix(server, suffix)
	}
	return strings.ToLower(server) + "·" + name
}

var timestamp = regexp.MustCompile(`^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d):(\d\d)[.\d]*(?:([+-]\d\d):?(\d\d)$)?`)

// epoch is a transcript's time stamp in whole seconds since 1970, or 0 when it
// isn't one. A numeric offset counts; anything else after the time is UTC.
func epoch(stamp string) int64 {
	m := timestamp.FindStringSubmatch(stamp)
	if m == nil {
		return 0
	}
	var n [6]int
	for i := range n {
		var err error
		if n[i], err = strconv.Atoi(m[i+1]); err != nil {
			return 0
		}
	}
	at := time.Date(n[0], time.Month(n[1]), n[2], n[3], n[4], n[5], 0, time.UTC)
	if m[7] != "" {
		offset, err := time.ParseDuration(m[7] + "h" + m[8] + "m")
		if err != nil {
			return 0
		}
		at = at.Add(-offset)
	}
	return at.Unix()
}
