package session

import (
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

func membersOfTab() Snapshot {
	return Snapshot{Selected: "c", Members: []Member{
		{Block: "a", Agent: agent.Claude, Model: "Opus 5.5", State: rex.PaneWorking, Title: "Fix login", Used: ptr(40.0)},
		{Block: "b", Agent: agent.Codex, Model: "GPT-5", State: rex.PaneBlocked, Title: "\x1b]0;pwn\aNeeds\x1b[31m approval\nnow", Used: ptr(92.4)},
		{Block: "c", Agent: agent.Claude, State: rex.PaneIdle, Title: strings.Repeat("long title ", 20)},
		{Block: "d", Agent: agent.Agy, State: rex.PaneUnknown, Used: ptr(0.0)},
	}}
}

func TestMembersGolden(t *testing.T) {
	golden(t, "members", membersOfTab(), view{}, membersBox)
	golden(t, "members_named", membersNamed(), view{}, membersBox)
	golden(t, "members_folded", membersOfTab(), view{Pane: Pane{Folded: map[string]bool{"Members": true}}}, membersBox)
}

// membersNamed are in the conversation, but for the last, a Hub oneshot that shows
// the next name of its kind.
func membersNamed() Snapshot {
	s := membersOfTab()
	for i, name := range []string{"claude-1", "codex-1", "claude-2", "agy-1"} {
		s.Members[i].Name = name
	}
	s.Members[3].Hub = true
	s.Members[1].Asked, s.Members[2].Asked = 2, 1
	return s
}

func TestMembersBox(t *testing.T) {
	s := membersOfTab()
	for _, cols := range []int{30, 40, 80, 120} {
		rows := membersBox(&s, view{cols: cols, now: testNow})
		for _, m := range s.Members {
			line := clicked(rows, MemberPrefix+m.Block)
			has(t, line, "● "+m.Agent.Name())
			equal(t, "one row", strings.Count(line, "\n"), 0)
			equal(t, "marked "+m.Block, strings.Contains(line, "▸"), m.Block == "c")
		}
		hasnt(t, ui.Plain(rows), "pwn")
	}

	rows := membersBox(&s, view{cols: 80, now: testNow})
	for _, want := range []ui.Span{
		ui.Text("● ", ui.Style{Colour: ui.ThemeOf(agent.Codex).Accent}),
		ui.Text("working", ui.Style{Colour: ui.ThemeOf(agent.Claude).Accent}),
		ui.Text("needs you", ui.Style{Colour: ui.Red}),
		ui.Text("idle", ui.Style{Dim: true}),
		ui.Text("40%", ui.Style{Colour: ui.Mint}),
		ui.Text("92%", ui.Style{Colour: ui.Red}),
	} {
		if !slices.ContainsFunc(slices.Concat(rows...), func(s ui.Span) bool {
			return s.Text() == want.Text() && s.Style == want.Style
		}) {
			t.Errorf("no %q in %+v", want.Text(), want.Style)
		}
	}

	named := membersNamed()
	equal(t, "open requests", boxesStyle(t, membersBox(&named, view{cols: 80, now: testNow}), "?2"), ui.Style{Colour: ui.Yellow})
	hasnt(t, ui.Plain(membersBox(&named, view{cols: 80, now: testNow})), "Antigravity")

	s.Members = s.Members[:1]
	equal(t, "rows for one member", len(membersBox(&s, view{cols: 80, now: testNow})), 0)
	equal(t, "rows for none", len(membersBox(&Snapshot{}, view{cols: 80, now: testNow})), 0)
}

func TestSelect(t *testing.T) {
	members := []Member{{Block: "a"}, {Block: "b"}, {Block: "hub"}}
	for _, c := range []struct{ name, pinned, focused, last, want string }{
		{"the focused one", "", "b", "a", "b"},
		{"a shell in focus keeps the last one", "", "shell", "b", "b"},
		{"the pinned one wins", "hub", "b", "a", "hub"},
		{"a pinned one that left", "gone", "b", "a", "b"},
		{"else the first", "gone", "self", "gone", "a"},
		{"nothing known", "", "", "", "a"},
	} {
		equal(t, c.name, Select(members, c.pinned, c.focused, c.last), c.want)
	}
	equal(t, "no members", Select(nil, "a", "a", "a"), "")
}
