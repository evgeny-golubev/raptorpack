package dashboard

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Other test files of this package may define the same flag: a second one
// would panic.
func init() {
	if flag.Lookup("update") == nil {
		flag.Bool("update", false, "write the golden files anew")
	}
}

func updating() bool { return flag.Lookup("update").Value.String() == "true" }

// cardsNow is 18:22:20 UTC on 30 November 2026.
const cardsNow int64 = 1796062940

// cardsAgents have every state, with all that a card can show and with little.
func cardsAgents() []Agent {
	agents := []Agent{
		{
			SessionID: "s1", Session: "work", TabID: "w1", Tab: "api", BlockID: "b1", Agent: agent.Claude,
			Name: "claude-1", Title: "Release notes", State: rex.PaneBlocked, Kind: "permission",
			Msg: "Allow Bash: git push?", Updated: cardsNow - 120, Model: "Opus 5.5", Effort: "high",
			Used: used(41), Folder: "/Users/me/src/app",
		},
		{
			SessionID: "s1", Session: "work", TabID: "w1", Tab: "api", BlockID: "b2", Agent: agent.Codex, Hub: true,
			Name: "codex-1", Task: "Review the diff", State: rex.PaneBlocked, Kind: "question",
			Updated: cardsNow - 30, Model: "gpt-5.5", Effort: "xhigh", Folder: "/Users/me/src/app",
		},
		{
			SessionID: "s2", Session: "home", TabID: "w2", Tab: "site", BlockID: "b3", Agent: agent.Agy,
			Name: "agy-1", Title: "Blog layout", State: rex.PaneError, Msg: "API error: 529 overloaded",
			Updated: cardsNow - 7200, Model: "Gemini 4 Neon", Used: used(93), Folder: "/srv/site",
		},
		{
			SessionID: "s1", Session: "work", TabID: "w1", Tab: "api", BlockID: "b4", Agent: agent.Pi,
			Name: "pi-1", Title: "Fix the flaky test", State: rex.PaneWorking, Updated: cardsNow - 5,
			Model: "claude-sonnet-5", Effort: "medium", Used: used(72), Folder: "/Users/me/src/app",
		},
		{
			SessionID: "s1", Session: "work", TabID: "w3", Tab: "docs", BlockID: "b5", Agent: agent.Cursor,
			Name: "cursor-1", State: rex.PaneWorking, Msg: "Running go test ./...",
			Model: "composer-2", Used: used(12), Folder: "/Users/me/src/docs",
		},
		{
			SessionID: "s1", Session: "work", TabID: "w3", Tab: "docs", BlockID: "b6", Agent: agent.OpenCode,
			Name: "opencode-1", Title: "Write the guide", State: rex.PaneDone, Msg: "Finished: 12 files changed",
			Updated: cardsNow - 3*86400, Model: "kimi-k3", Used: used(55), Folder: "/Users/me/src/docs",
		},
		{SessionID: "s2", Session: "home", TabID: "w4", BlockID: "b7", Agent: agent.Claude, State: rex.PaneIdle},
		{
			SessionID: "s2", Session: "home", TabID: "w4", BlockID: "b8", Agent: agent.Claude,
			Title: "Old plan", State: "nonsense", Folder: "/Users/me",
		},
	}
	for i := range agents {
		agents[i].Order = i
	}
	return agents
}

// inState are the sorted agents in the state, or all of them for "".
func inState(state string) []Agent {
	agents := slices.DeleteFunc(cardsAgents(), func(a Agent) bool {
		return state != "" && shownState(a.State) != state
	})
	Sort(agents)
	return agents
}

// cardsSent are the agents as a pane gets them.
func cardsSent(t *testing.T, agents []Agent) []Agent {
	t.Helper()
	data, err := json.Marshal(Snapshot{Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	var out Snapshot
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out.Agents
}

func everyIndex(agents []Agent) []int {
	items := make([]int, len(agents))
	for i := range items {
		items[i] = i
	}
	return items
}

// cardsView is all the cards, with the first one selected, and the list of tabs
// under them.
func cardsView(agents []Agent, cols int) []ui.Row {
	o := Options{All: true, Now: cardsNow}
	if len(agents) > 0 {
		o.Selected = agents[0].BlockID
	}
	rows := Lines(agents, everyIndex(agents), cols, o)
	return append(append(rows, nil), SpaceLines(Spaces(agents), ListWidth(cols), 0, 0)...)
}

// cardsGolden compares cardsView of the agents at 60, 100 and 160 columns with
// testdata/cards_<name>.<columns>.txt.
func cardsGolden(t *testing.T, name string, agents []Agent) {
	t.Helper()
	t.Setenv("HOME", "/Users/me")
	agents = cardsSent(t, agents)
	for _, cols := range []int{60, 100, 160} {
		rows := cardsView(agents, cols)
		for _, row := range rows {
			if row.Width() > cols {
				t.Errorf("%s: %d columns in %d: %q", name, row.Width(), cols, row)
			}
		}
		file := filepath.Join("testdata", fmt.Sprintf("cards_%s.%d.txt", name, cols))
		got := ui.Plain(rows)
		if updating() {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("no %s: run go test ./internal/dashboard -run '^%s$' -update, and check the file", file, t.Name())
		} else if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s:\n%s\nwant:\n%s", file, got, want)
		}
	}
}

func TestCardsGolden(t *testing.T) {
	cardsGolden(t, "needs_you", inState(rex.PaneBlocked))
	cardsGolden(t, "failed", inState(rex.PaneError))
	cardsGolden(t, "working", inState(rex.PaneWorking))
	cardsGolden(t, "done", inState(rex.PaneDone))
	cardsGolden(t, "idle", inState(rex.PaneIdle))
	cardsGolden(t, "no_agents", nil)
	cardsGolden(t, "all", inState(""))
}

// idAt is the click ID at a column of the row.
func idAt(row ui.Row, col int) string {
	for _, s := range row {
		col -= ui.Width(s.Text())
		if col < 0 {
			return s.ID
		}
	}
	return ""
}

func TestCardClicks(t *testing.T) {
	// The idle one has an empty last row.
	for _, a := range []Agent{inState(rex.PaneBlocked)[1], inState(rex.PaneIdle)[0]} {
		for _, w := range []int{CardMin, 30} {
			for i, row := range Card(a, w, Options{}) {
				what := fmt.Sprintf("%s, row %d at %d columns", a.BlockID, i, w)
				equal(t, "the width of "+what, row.Width(), w)
				for _, s := range row {
					equal(t, "the ID on "+what, s.ID, AgentPrefix+a.BlockID)
				}
			}
		}
	}

	agents := inState("")
	rows := Lines(agents, everyIndex(agents), 160, Options{})
	equal(t, "a heading does nothing", idAt(rows[0], 0), "")
	equal(t, "the first column's card", idAt(rows[1], 0), AgentPrefix+agents[0].BlockID)
	equal(t, "the gap between the columns", idAt(rows[1], CardMin), "")
	equal(t, "the second column's card", idAt(rows[1], CardMin+1), AgentPrefix+agents[2].BlockID)
	equal(t, "the third column's card", idAt(rows[1], 2*(CardMin+1)), AgentPrefix+agents[3].BlockID)
	gap := slices.IndexFunc(rows, func(r ui.Row) bool { return len(r) == 0 })
	equal(t, "the second row of states, under a blank row", strings.HasPrefix(rows[gap+1].String(), "DONE · 1"), true)
}

func reversed(rows []ui.Row) bool {
	return slices.ContainsFunc(rows, func(r ui.Row) bool {
		return slices.ContainsFunc(r, func(s ui.Span) bool { return s.Style.Reverse })
	})
}

func TestCardSelected(t *testing.T) {
	agents := inState("")
	rows := Card(agents[1], CardMin, Options{Selected: agents[1].BlockID})
	equal(t, "the selected card's title stands out", reversed(rows[:1]), true)
	equal(t, "only its title", reversed(rows[1:]), false)
	equal(t, "nothing stands out with none selected", reversed(Lines(agents, everyIndex(agents), 160, Options{})), false)
	equal(t, "an agent without a block ID isn't selected", reversed(Card(Agent{}, CardMin, Options{})), false)
}

func TestCardText(t *testing.T) {
	t.Setenv("HOME", "/Users/me")
	a := inState(rex.PaneBlocked)[1]
	a.Msg = "Run\x1b[2J rm?\nyes token=abc123secret"
	a.Title = "a\x1b]8;;http://x\x07b\u202ec"
	a.Name = "claude\t1"
	text := ui.Plain(Card(a, 100, Options{All: true, Now: cardsNow}))
	for _, part := range []string{"claude 1 · abc", "Run rm? yes token=•••", "● needs you · 2m", "⌂ ~/src/app", "work › api", "ctx ▰▰▰▱▱▱▱▱ 41%", "▮▮▮▯▯ high"} {
		equal(t, "the card has "+part, strings.Contains(text, part), true)
	}
	for _, part := range []string{"\x1b", "abc123secret", "\u202e"} {
		equal(t, fmt.Sprintf("the card has no %q", part), strings.Contains(text, part), false)
	}
	equal(t, "only the tab for this session", strings.Contains(ui.Plain(Card(a, 100, Options{})), "work ›"), false)

	hub := inState(rex.PaneBlocked)[0]
	hub.Task = "Use password=hunter2 to log in"
	text = ui.Plain(Card(hub, 100, Options{}))
	equal(t, "a Hub run's mark and task", strings.Contains(text, "codex-1 ⇄ · Use password=•••"), true)
	equal(t, "a task without its secret", strings.Contains(text, "hunter2"), false)
	equal(t, "no context known", strings.Contains(text, "ctx -"), true)
}

func TestColumns(t *testing.T) {
	for _, c := range []struct{ cols, states, want int }{
		{60, 1, 1}, {104, 1, 1}, {105, 1, 2}, {160, 1, 3}, {160, 5, 3}, {300, 1, 3}, {300, 4, 4}, {400, 5, 5},
	} {
		equal(t, fmt.Sprintf("columns for %d states in %d", c.states, c.cols), Columns(c.cols, c.states), c.want)
	}
}

func TestNoAgents(t *testing.T) {
	equal(t, "in Rex", ui.Plain(Lines(nil, nil, 100, Options{All: true})), "No coding agents are running in Rex.\n")
	equal(t, "in this session", ui.Plain(Lines(nil, nil, 100, Options{})),
		"No coding agents are running in this session. Press a for all sessions.\n")
}

func TestSpaceLines(t *testing.T) {
	agents := inState("")
	spaces := Spaces(agents)
	rows := SpaceLines(spaces, 24, 0, 0)
	for i, row := range rows {
		equal(t, fmt.Sprintf("row %d fits", i), row.Width() <= 24, true)
		if strings.Contains(row.String(), "site") {
			equal(t, "a tab's click ID", idAt(row, 0), SpacePrefix+spaces[2].ID)
		}
	}
	text := ui.Plain(rows)
	equal(t, "the heading counts the tabs", strings.HasPrefix(text, "TABS · 4\n"), true)
	equal(t, "the selected tab", strings.Contains(text, "› ● api"), true)
	equal(t, "a tab without a label", strings.Contains(text, "○ tab"), true)

	short := SpaceLines(spaces, 24, 3, 4)
	equal(t, "cut to the height", len(short), 4)
	equal(t, "with its heading", short[0].String(), rows[0].String())
	at := slices.IndexFunc(short, func(r ui.Row) bool { return strings.Contains(r.String(), "› ") })
	equal(t, "and the selected tab", at > 0, true)
	if at > 0 {
		equal(t, "whose click still selects it", idAt(short[at], 0), SpacePrefix+spaces[3].ID)
	}
	equal(t, "none selected shows the top", SpaceLines(spaces, 24, -1, 4)[1].String(), rows[1].String())
}
