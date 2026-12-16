package session

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// logOf numbers the entries, and puts them a second apart where they have no time.
func logOf(entries ...transcript.LogEntry) Snapshot {
	for i := range entries {
		e := &entries[i]
		e.ID = i + 1
		if e.At == 0 {
			e.At = ago(60) + int64(i)
		}
		if e.Who == "" {
			e.Who = "main"
		}
	}
	return Snapshot{Agent: agent.Claude, Log: entries}
}

// logEveryKind has each kind of entry that a parser writes.
func logEveryKind() Snapshot {
	return logOf(
		transcript.LogEntry{Text: "› retry", At: ago(240)},
		transcript.LogEntry{Text: "› retry", At: ago(239)},
		transcript.LogEntry{Text: "Edit → internal/very/deep/src/panel.go", At: ago(238)},
		transcript.LogEntry{Text: "Edit → internal/very/deep/src/panel.go", At: ago(237)},
		transcript.LogEntry{Text: "Edit → internal/very/deep/src/panel.go", At: ago(236)},
		transcript.LogEntry{Text: "Write → /tmp/out/new.go", At: ago(235)},
		transcript.LogEntry{Text: "Delete → old.go", At: ago(234)},
		transcript.LogEntry{Text: "NotebookEdit → a/b/plot.ipynb", At: ago(233)},
		transcript.LogEntry{Text: "Workflow → build", At: ago(232)},
		transcript.LogEntry{Who: "advisor", Text: "consulted"},
		transcript.LogEntry{Text: "Compacted context", Kind: "lifecycle"},
		transcript.LogEntry{Text: "interrupted"},
		transcript.LogEntry{Who: "gate", Text: "✗ Write /etc/hosts"},
		transcript.LogEntry{Who: "agent", Text: "started · Review the parser"},
		transcript.LogEntry{Text: "read /x/SKILL.md", Kind: "explore"},
		transcript.LogEntry{Text: "Summarise hot threads", Kind: "cmd", Detail: "python3 summarize.py"},
		transcript.LogEntry{Text: "go test ./...", Kind: "test_ok"},
		transcript.LogEntry{Text: "✗ make lint", Kind: "error"},
		transcript.LogEntry{Text: "read src/a.go", Kind: "explore"},
		transcript.LogEntry{Text: "grep TODO", Kind: "explore"},
		transcript.LogEntry{Text: "developers.example.com/codex/cli", Kind: "web"},
		transcript.LogEntry{Text: "go slices package", Kind: "search"},
		transcript.LogEntry{Text: "atlassian·createJiraIssue", Kind: "mcp"},
		transcript.LogEntry{Text: "execute", Kind: "workflow"},
	)
}

func TestLogGolden(t *testing.T) {
	golden(t, "log", logEveryKind(), view{Pane: Pane{Rows: 40}}, logBox)
	open := map[string]bool{LogPrefix + "16": true, LogPrefix + "19": true}
	golden(t, "log_open", logEveryKind(), view{Pane: Pane{Rows: 40, Open: open}}, logBox)
	golden(t, "log_little_room", logEveryKind(), view{Pane: Pane{Rows: 1}}, logBox)
	golden(t, "log_folded", logEveryKind(), view{Pane: Pane{Rows: 40, Folded: map[string]bool{"Log": true}}}, logBox)
}

func TestLogBox(t *testing.T) {
	equal(t, "rows without a log", len(logBox(&Snapshot{}, view{cols: 60, now: testNow})), 0)

	s := logEveryKind()
	v := view{cols: 60, now: testNow, Pane: Pane{Rows: 40}}
	rows := logBox(&s, v)
	text := ui.Plain(rows)
	equal(t, "equal prompts", strings.Count(text, "› retry"), 2)
	has(t, text, "✎ src/panel.go ×3")
	has(t, text, "+ out/new.go")
	has(t, text, "18:03 ♦ consulted")
	has(t, text, "│       ⟲ Compacted context")
	has(t, text, "◦ read x/SKILL.md")
	hasnt(t, text, "summarize.py")
	has(t, clicked(rows, LogPrefix+"16"), "$ Summarise hot threads")
	has(t, clicked(rows, LogPrefix+"19"), "▸ explored 2")
	equal(t, "a click on a row without a detail", clicked(rows, LogPrefix+"17"), "")

	v.Open = map[string]bool{LogPrefix + "16": true}
	has(t, ui.Plain(logBox(&s, v)), "        $ python3 summarize.py")

	v.now = testNow.In(time.FixedZone("", 2*3600))
	has(t, ui.Plain(logBox(&s, v)), "20:03 ♦ consulted")

	s = Snapshot{Log: []transcript.LogEntry{{ID: 1, Who: "main", Text: "interrupted"}}}
	has(t, ui.Plain(logBox(&s, v)), "--:-- ⟲ interrupted")

	v.cols = 30
	s = logEveryKind()
	has(t, ui.Plain(logBox(&s, v)), "▾ LOG 24\n20:00 › retry\n")
}

func TestLogBurst(t *testing.T) {
	var entries []transcript.LogEntry
	for i := range 15 {
		entries = append(entries, transcript.LogEntry{Text: fmt.Sprintf("read /src/%d.go", i), Kind: "explore"})
	}
	s := logOf(entries...)
	v := view{cols: 60, now: testNow, Pane: Pane{Rows: 40}}
	text := ui.Plain(logBox(&s, v))
	has(t, text, "▸ read 15 files")
	hasnt(t, text, ".go")

	v.Open = map[string]bool{LogPrefix + "1": true}
	text = ui.Plain(logBox(&s, v))
	has(t, text, "▾ read 15 files")
	has(t, text, "        … 3 earlier")
	hasnt(t, text, "src/2.go")
	has(t, text, "        ◦ read src/3.go")
	has(t, text, "        ◦ read src/14.go")
}

func TestLogGroups(t *testing.T) {
	log := []transcript.LogEntry{
		{ID: 1, At: 10, Who: "main", Kind: "cmd", Text: "build", Detail: "make"},
		{ID: 2, Who: "main", Kind: "cmd", Text: "build"},
		{ID: 3, At: 12, Who: "main", Kind: "test_ok", Text: "build"},
		{ID: 4, At: 13, Who: "agent", Text: "build"},
		{ID: 5, At: 14, Who: "advisor", Text: "build"},
	}
	groups := logGroups(log)
	equal(t, "groups", len(groups), 4)
	equal(t, "the repeat's time and detail", fmt.Sprint(groups[0][1].At, " ", groups[0][1].Detail), "10 make")
	equal(t, "the snapshot's own entry", log[1].At, 0)
}

func TestLogEntry(t *testing.T) {
	theme := ui.ThemeOf(agent.Codex)
	dimmed, strong := ui.Style{Dim: true}, ui.Style{Bold: true}
	in := func(colour ui.Colour) ui.Style { return ui.Style{Colour: colour} }
	for _, c := range []struct {
		who, kind, text string
		icon            ui.Row
		want            ui.Row
	}{
		{"gate", "", "✗ Write a.go", coloured("✗", logRose), coloured("Write a.go", logRose)},
		{"advisor", "", "consulted", coloured("♦", logPurple), plain("consulted")},
		{"agent", "", "done · Review · twice", coloured("✦", theme.Agent), ui.Row{ui.Text("done · ", dimmed), ui.Text("Review · twice", ui.Style{})}},
		{"agent", "agent", "msg · hi", coloured("✦", theme.Agent), ui.Row{ui.Text("msg · ", dimmed), ui.Text("hi", ui.Style{})}},
		{"main", "test_ok", "go test", coloured("✓", logMint), plain("go test")},
		{"main", "cmd", "a → b", coloured("$", logCyan), plain("a → b")},
		{"main", "web", "go.dev/doc/x", coloured("↗", logBlue), ui.Row{ui.Text("go.dev", ui.Style{}), ui.Text("/doc/x", dimmed)}},
		{"main", "web", "go.dev", coloured("↗", logBlue), plain("go.dev")},
		{"main", "search", "go maps", coloured("◎", logBlue), plain("go maps")},
		{"main", "mcp", "jira·get", coloured("⬡", logLavender), ui.Row{ui.Text("jira·", dimmed), ui.Text("get", ui.Style{})}},
		{"main", "workflow", "execute", coloured("▷", logTeal), plain("execute")},
		{"main", "error", "✗ make", coloured("✗", logRose), styled("make", ui.Style{Colour: logRose, Bold: true})},
		{"main", "lifecycle", "Compacted context", coloured("⟲", ui.Grey), dim("Compacted context")},
		{"main", "explore", "read a/b/c.go", dim("◦"), dim("read b/c.go")},
		{"main", "explore", "read c.go", dim("◦"), dim("read c.go")},
		{"main", "explore", "ls a/b/c", dim("◦"), dim("ls a/b/c")},
		{"main", "", "› a → b", styled("›", ui.Style{Colour: theme.Accent, Bold: true}), ui.Row{ui.Text("a → b", strong)}},
		{"main", "", "interrupted", coloured("⟲", ui.Grey), dim("interrupted")},
		{"main", "", "Write → a/b/c.go", coloured("+", logMint), ui.Row{ui.Text("b/", dimmed), ui.Text("c.go", in(logMint))}},
		{"main", "", "Delete → /c.go", coloured("-", logRose), coloured("c.go", logRose)},
		{"main", "", "Edit → a/a-long-folder/c.go", coloured("✎", logSand), coloured("c.go", logSand)},
		{"main", "", "NotebookEdit → c.go", coloured("•", theme.Accent), coloured("c.go", theme.Accent)},
		{"main", "", "Workflow → a/b", coloured("▷", logTeal), plain("a/b")},
		{"main", "", "anything else", coloured("•", theme.Accent), plain("anything else")},
	} {
		icon, text := logEntry(transcript.LogEntry{Who: c.who, Kind: c.kind, Text: c.text}, theme, 12)
		if !slices.Equal(icon, c.icon) || !slices.Equal(text, c.want) {
			t.Errorf("%s %s %q: got %+v %+v", c.who, c.kind, c.text, icon, text)
		}
	}
}

func TestLogRepeats(t *testing.T) {
	long := strings.Repeat("word ", 20)
	s := logOf(transcript.LogEntry{Text: long, Kind: "cmd"}, transcript.LogEntry{Text: long, Kind: "cmd"})
	rows := logBox(&s, view{cols: 40, now: testNow, Pane: Pane{Rows: 40}})
	has(t, rows[1].String(), " ×2 │")
	times := ui.Text(" ×2", ui.Style{Colour: logCyan, Dim: true})
	equal(t, "the count's colour", slices.Contains(rows[1], times), true)
}
