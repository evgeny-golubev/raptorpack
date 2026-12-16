package session

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// The colours of the log, softer than those of the boxes.
const (
	logMint     ui.Colour = "#86BD86"
	logSand     ui.Colour = "#D4B26A"
	logRose     ui.Colour = "#D96B6B"
	logCyan     ui.Colour = "#7AA8B8"
	logTeal     ui.Colour = "#6BA8A0"
	logBlue     ui.Colour = "#7A9EC2"
	logLavender ui.Colour = "#A498C4"
	logPurple   ui.Colour = "#A98ED4"
)

const (
	logExplore = "explore" // the kind of a read or a search in files
	logBurst   = 12        // the entries that an open burst lists
)

var logIndent = strings.Repeat(" ", 8) // under the text of an entry

// logBox is the session log, newest at the bottom.
func logBox(s *Snapshot, v view) []ui.Row {
	if len(s.Log) == 0 {
		return nil
	}
	theme := ui.ThemeOf(s.Agent)
	box := v.box("Log", "LOG", ui.Ink{Colour: ui.Grey})
	box.Right = dim(fmt.Sprint(len(s.Log)))
	return box.Rows(v.cols, func(n int) []ui.Row {
		var out []ui.Row
		shown := ""
		for _, group := range lastN(logGroups(s.Log), v.logRows()) {
			at := "--:--"
			if last := group[len(group)-1]; last.At != 0 {
				at = time.Unix(last.At, 0).In(v.now.Location()).Format("15:04")
			}
			when := dim(at + " ")
			if at == shown {
				when = plain("      ")
			}
			shown = at
			out = append(out, logGroup(group, when, v, theme, n)...)
		}
		return out
	})
}

// logGroups puts reads in a row together, and the same entry in a row, but never
// prompts. A group's last entry has its latest time and detail.
func logGroups(log []transcript.LogEntry) [][]transcript.LogEntry {
	var out [][]transcript.LogEntry
	for _, e := range log {
		last := len(out) - 1
		if last < 0 || !logTogether(out[last][0], e) {
			out = append(out, []transcript.LogEntry{e})
			continue
		}
		before := out[last][len(out[last])-1]
		e.At, e.Detail = cmp.Or(e.At, before.At), cmp.Or(e.Detail, before.Detail)
		out[last] = append(out[last], e)
	}
	return out
}

func logTogether(a, b transcript.LogEntry) bool {
	if a.Kind != b.Kind {
		return false
	}
	return a.Kind == logExplore || a.Who == b.Who && a.Text == b.Text && !strings.HasPrefix(a.Text, "›")
}

// logGroup is a group's row, and the rows under it when it's open.
func logGroup(group []transcript.LogEntry, when ui.Row, v view, theme ui.Theme, n int) []ui.Row {
	id := LogPrefix + fmt.Sprint(group[0].ID)
	if group[0].Kind == logExplore && len(group) > 1 {
		arrow := "▸ "
		if v.Open[id] {
			arrow = "▾ "
		}
		out := []ui.Row{slices.Concat(when, dim(arrow+logSummary(group))).WithID(id)}
		if !v.Open[id] {
			return out
		}
		if earlier := len(group) - logBurst; earlier > 0 {
			out = append(out, dim(fmt.Sprintf("%s… %d earlier", logIndent, earlier)))
		}
		for _, e := range lastN(group, logBurst) {
			icon, text := logEntry(e, theme, max(8, n-10))
			out = append(out, slices.Concat(plain(logIndent), icon, plain(" "), text))
		}
		return out
	}

	e, times := group[len(group)-1], ""
	if len(group) > 1 {
		times = fmt.Sprintf(" ×%d", len(group))
	}
	room := max(8, n-8-ui.Width(times))
	icon, text := logEntry(e, theme, room)
	if times != "" {
		text = slices.Concat(text.Clip(room), styled(times, ui.Style{Colour: icon[0].Style.Colour, Dim: true}))
	}
	row := slices.Concat(when, icon, plain(" "), text)
	if e.Detail == "" || e.Detail == e.Text {
		return []ui.Row{row}
	}
	out := []ui.Row{row.WithID(id)}
	if v.Open[id] {
		out = append(out, dim(logIndent+"$ "+e.Detail))
	}
	return out
}

func logSummary(group []transcript.LogEntry) string {
	for _, e := range group {
		if !strings.HasPrefix(e.Text, "read ") {
			return fmt.Sprintf("explored %d", len(group))
		}
	}
	return fmt.Sprintf("read %d files", len(group))
}

var logFile = regexp.MustCompile(`[^/]+/[^/]+$`)

// logEntry is an entry's icon and its text, where a path gets n columns.
func logEntry(e transcript.LogEntry, theme ui.Theme, n int) (icon, text ui.Row) {
	all := ui.Clean(e.Text)
	failed := strings.TrimSpace(strings.TrimPrefix(all, "✗"))
	switch e.Who {
	case "gate":
		return coloured("✗", logRose), coloured(failed, logRose)
	case "advisor":
		return coloured("♦", logPurple), plain(all)
	case "agent":
		text = plain(all)
		if phase, rest, ok := strings.Cut(all, " · "); ok {
			text = slices.Concat(dim(phase+" · "), plain(rest))
		}
		return coloured("✦", theme.Agent), text
	}
	switch e.Kind {
	case "test_ok":
		return coloured("✓", logMint), plain(all)
	case "cmd":
		return coloured("$", logCyan), plain(all)
	case "web":
		text = plain(all)
		if slash := strings.Index(all, "/"); slash > 0 {
			text = slices.Concat(plain(all[:slash]), dim(all[slash:]))
		}
		return coloured("↗", logBlue), text
	case "search":
		return coloured("◎", logBlue), plain(all)
	case "mcp":
		text = plain(all)
		if server, tool, ok := strings.Cut(all, "·"); ok {
			text = slices.Concat(dim(server+"·"), plain(tool))
		}
		return coloured("⬡", logLavender), text
	case "workflow":
		return coloured("▷", logTeal), plain(all)
	case "error":
		return coloured("✗", logRose), styled(failed, ui.Style{Colour: logRose, Bold: true})
	case "lifecycle":
		return coloured("⟲", ui.Grey), dim(all)
	case logExplore:
		if path, ok := strings.CutPrefix(all, "read "); ok {
			all = "read " + cmp.Or(logFile.FindString(path), path)
		}
		return dim("◦"), dim(all)
	}

	if prompt, ok := strings.CutPrefix(all, "›"); ok {
		return styled("›", ui.Style{Colour: theme.Accent, Bold: true}), bold(strings.TrimSpace(prompt))
	}
	if all == "interrupted" {
		return coloured("⟲", ui.Grey), dim(all)
	}
	verb, what, ok := strings.Cut(all, " → ")
	if !ok {
		return coloured("•", theme.Accent), plain(all)
	}
	sign, colour := "•", theme.Accent
	switch verb {
	case "Workflow":
		return coloured("▷", logTeal), plain(what)
	case "Write":
		sign, colour = "+", logMint
	case "Delete":
		sign, colour = "-", logRose
	case "Edit":
		sign, colour = "✎", logSand
	}
	return coloured(sign, colour), logPath(what, colour, n)
}

// logPath is a path's file name, after its folder when both fit in n columns.
func logPath(path string, colour ui.Colour, n int) ui.Row {
	short := cmp.Or(logFile.FindString(path), path)
	folder, name, ok := strings.Cut(short, "/")
	switch {
	case !ok || folder == "":
		return coloured(strings.TrimPrefix(short, "/"), colour)
	case ui.Width(short) > n:
		return coloured(name, colour)
	}
	return slices.Concat(dim(folder+"/"), coloured(name, colour))
}
