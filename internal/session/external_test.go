package session

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// externalTab is claude-1 with what it opened through Hub: a run that works, one that
// waits for the user, a done one, a failed one, and a partner.
func externalTab() Snapshot {
	return Snapshot{
		Tab: "api", Agent: agent.Claude, Selected: "a",
		Members: []Member{
			{Block: "a", Agent: agent.Claude, Name: "claude-1", State: rex.PaneWorking},
			{Block: "i", Agent: agent.Codex, Name: "codex-1", State: rex.PaneWorking, Hub: true},
			{Block: "b", Agent: agent.Codex, Name: "codex-2", State: rex.PaneBlocked, Hub: true, Asked: 2, Used: ptr(40.0)},
			{Block: "p", Agent: agent.Codex, Name: "codex-3", State: rex.PaneIdle, Hub: true},
		},
		Runs: []Run{
			{ID: "agy-1", External: true, Agent: agent.Agy, Kind: hub.Oneshot, State: hub.Done, Task: "Review the parser",
				Start: ago(300), End: ago(200), Answer: true, Output: "All good. The parser keeps half a line until the rest comes."},
			{ID: "pi-1", External: true, Agent: agent.Pi, Kind: hub.Oneshot, State: hub.Failed, Task: "Map the hooks",
				Start: ago(250), End: ago(240), Output: "pi: command not found"},
			{ID: "codex-p", Block: "p", Agent: agent.Codex, Kind: hub.Partner, State: hub.Running, Name: "codex-3",
				Start: ago(200), Open: true, Minimized: true},
			{ID: "codex-i", Block: "i", External: true, Agent: agent.Codex, Kind: hub.Interactive, State: hub.Running, Name: "codex-1",
				Task: "Fix the login", Start: ago(125), Open: true, Docked: true},
			{ID: "codex-b", Block: "b", External: true, Agent: agent.Codex, Kind: hub.Interactive, State: hub.Running, Name: "codex-2",
				Task: "Explain the cache", Blocked: true, Start: ago(42), Open: true, Minimized: true},
		},
	}
}

func externalOpen() view {
	return boxesOpen(RunPrefix+"agy-1", RunPrefix+"pi-1", RunPrefix+"codex-i", RunPrefix+"codex-b")
}

func TestExternalGolden(t *testing.T) {
	golden(t, "external_tab", externalTab(), view{Pane: Pane{Rows: 30}}, tabRows)
	golden(t, "external_closed", externalTab(), view{}, agentsBox)
	golden(t, "external_open", externalTab(), externalOpen(), agentsBox)

	s := externalTab()
	s.Agents = boxesAgents()
	golden(t, "external_and_own", s, view{}, agentsBox)

	s.Selected = "p"
	for i := range s.Runs {
		s.Runs[i].External = false
	}
	golden(t, "external_members", s, view{}, membersBox)
	s.Runs[2].Docked = true
	golden(t, "external_members_docked", s, view{}, membersBox)
}

func TestExternalLanes(t *testing.T) {
	s := externalTab()
	rows := agentsBox(&s, externalOpen())
	text := ui.Plain(rows)
	for _, want := range []string{
		"AGENTS · 2 running", "0 own · ↗ 4 external", "✓ 1: ↗ agy Review", "✗ 2: ↗ pi Map", "● 3: ↗⇄⧉ codex-1 Fix", "? 4: ↗⇄ codex-2 Ex",
		" 1:40 ", " 0:10 ", " 2:05 ", " 0:42 ",
		"  done · float closed", "  failed · float closed", "  running · docked", "  needs you · float minimized", "  pi: command not found", "  All good.",
	} {
		has(t, text, want)
	}
	hasnt(t, text, "codex-3")
	equal(t, "newest first", strings.Index(text, "4: ") < strings.Index(text, "3: ") && strings.Index(text, "2: ") < strings.Index(text, "1: "), true)
	equal(t, "waiting", boxesStyle(t, rows, "?"), ui.Style{Colour: ui.Red, Bold: true})
	equal(t, "waiting, in words", boxesStyle(t, rows, "needs you"), ui.Style{Colour: ui.Red})
	equal(t, "running", boxesStyle(t, rows, "●"), ui.Style{Colour: ui.ThemeOf(agent.Codex).Accent, Bold: true})
	equal(t, "failed", boxesStyle(t, rows, "✗"), ui.Style{Colour: ui.Red})
	equal(t, "its agent", boxesStyle(t, rows, "↗ agy"), ui.Style{Colour: ui.ThemeOf(agent.Agy).Accent})

	s.Runs[0].State = hub.Stopped
	has(t, ui.Plain(agentsBox(&s, boxesOpen())), "■ 1: ↗ agy")
	s.Runs = s.Runs[:1]
	s.Runs[0].Start, s.Runs[0].End = ago(90_000), ago(86_401)
	equal(t, "rows for an old run", len(agentsBox(&s, boxesOpen())), 0)
	s.Runs[0].State = hub.Running
	has(t, ui.Plain(agentsBox(&s, boxesOpen())), "AGENTS · 1 running")
}

// externalButtons are the click IDs of the buttons, in their order.
func externalButtons(rows []ui.Row) string {
	var ids []string
	for _, row := range rows {
		for _, span := range row {
			if strings.HasPrefix(span.ID, "run-") {
				ids = append(ids, span.Text()+span.ID)
			} else if text := span.Text(); strings.Contains(text, "[") {
				ids = append(ids, text+" without an ID")
			}
		}
	}
	return strings.Join(ids, " ")
}

func TestExternalButtons(t *testing.T) {
	for _, c := range []struct {
		name string
		run  Run
		want string
	}{
		{"a float", Run{Kind: hub.Interactive, State: hub.Running, Open: true}, "[Open]run-open:x [Stop]run-stop:x [Dock]run-dock:x"},
		{"docked", Run{Kind: hub.Interactive, State: hub.Running, Open: true, Docked: true}, "[Open]run-open:x [Stop]run-stop:x [Float]run-float:x"},
		{"a oneshot", Run{Kind: hub.Oneshot, State: hub.Running, Open: true}, "[Open]run-open:x [Stop]run-stop:x"},
		{"done, its pane open", Run{Kind: hub.Interactive, State: hub.Done, Open: true}, "[Open]run-open:x [Stop]run-stop:x"},
		{"an answer", Run{Kind: hub.Oneshot, State: hub.Done, Answer: true}, "[View output]run-read:x"},
		{"a pane that Rex didn't tell of", Run{Kind: hub.Interactive, State: hub.Running}, ""},
		{"failed", Run{Kind: hub.Oneshot, State: hub.Failed}, ""},
	} {
		c.run.ID, c.run.External, c.run.Start = "x", true, ago(5)
		s := Snapshot{Runs: []Run{c.run}}
		equal(t, c.name, externalButtons(agentsBox(&s, boxesOpen(RunPrefix+"x"))), c.want)
		equal(t, c.name+", closed", externalButtons(agentsBox(&s, boxesOpen())), "")
	}

	s := externalTab()
	equal(t, "no partner is selected", externalButtons(membersBox(&s, boxesOpen())), "")
	s.Selected = "p"
	equal(t, "a partner is", externalButtons(membersBox(&s, boxesOpen())), "[Open]run-open:codex-p [Stop]run-stop:codex-p [Dock]run-dock:codex-p")
}

// Every Hub agent is one row in MEMBERS. All but partners are also a lane in AGENTS, while
// the agent that opened them is selected.
func TestExternalBoxes(t *testing.T) {
	s := externalTab()
	s.Members = append(s.Members, Member{Block: "o", Agent: agent.Pi, Name: "pi-1", State: rex.PaneWorking, Hub: true})
	s.Runs = append(s.Runs, Run{ID: "pi-2", Block: "o", Agent: agent.Pi, Kind: hub.Oneshot, State: hub.Running, Start: ago(5)})
	for _, selected := range []string{"a", "p"} {
		s.Selected = selected
		for i := range s.Runs {
			s.Runs[i].External = selected == "a" && s.Runs[i].Kind != hub.Partner
		}
		v := boxesOpen()
		rows := membersBox(&s, v)
		members, lanes := ui.Plain(rows), ui.Plain(agentsBox(&s, v))
		equal(t, "members", strings.Count(members, "● "), 5)
		for _, want := range []string{"● codex-1 ⇄⧉  working", "● codex-2 ⇄  needs you", "?2 40%", "● codex-3 ∞  idle", "● pi-1 ⇄  working"} {
			has(t, members, want)
		}
		has(t, clicked(rows, MemberPrefix+"b"), "codex-2")
		for _, name := range []string{"codex-1", "codex-2", "↗ pi"} {
			equal(t, name+" in AGENTS beside "+selected, strings.Contains(lanes, name), selected == "a")
		}
		hasnt(t, lanes, "codex-3")
	}

	// Before its run is known, only the pane's label tells.
	s.Runs = nil
	has(t, ui.Plain(membersBox(&s, boxesOpen())), "codex-3 ⇄  idle")
}

func TestExternalLimits(t *testing.T) {
	var s Snapshot
	for i := range 60 {
		r := Run{ID: fmt.Sprint(i), State: hub.Done, External: true, Task: strings.Repeat("é", 500), Output: strings.Repeat("x", 500)}
		if i%10 == 0 {
			r.State = hub.Running
		}
		s.Runs = append(s.Runs, r)
	}
	got := sent(t, s)
	var ids []string
	for _, r := range got.Runs {
		ids = append(ids, r.ID)
	}
	equal(t, "the running and the newest", strings.Join(ids, " "), "0 10 20 30 40 45 46 47 48 49 50 51 52 53 54 55 56 57 58 59")
	equal(t, "a task and an output", len(got.Runs[0].Task) < 130 && len(got.Runs[0].Output) < 250, true)
	equal(t, "the list itself", len(s.Runs[0].Task), 1000)
}

func TestNewRun(t *testing.T) {
	run := hub.Run{ID: "pi-1", Task: "fix\n\x1b[31mit TOKEN=abcdef", Status: hub.Failed, Agent: agent.Pi, Mode: hub.Oneshot, Started: 5, Ended: 9}
	got := NewRun(run, "Reading\nno access, PASSWORD=abcdef", false)
	equal(t, "the task", got.Task, "fix it TOKEN=•••")
	equal(t, "the last line of the errors", got.Output, "no access, PASSWORD=•••")
	got.Task, got.Output = "", ""
	equal(t, "the rest", got, Run{ID: "pi-1", Agent: agent.Pi, Kind: hub.Oneshot, State: hub.Failed, Start: 5, End: 9})
	run.Error = "Rex refused the pane"
	equal(t, "a pane that didn't open", NewRun(run, "", false).Output, "Rex refused the pane")
	got = NewRun(run, "# Answer\nAll good.", true)
	equal(t, "the start of an answer", got.Output, "# Answer All good.")
}

func TestExternalWithHostileText(t *testing.T) {
	const hostile = " \x1b]0;pwn\a\x1b[31m\x1b[2J\x00\x07\r\n\t\x9b1m\u202e\xff日本語日本語日本語日本語 \U0001F468\u200d\U0001F469\u200d\U0001F467"
	for _, fixed := range []bool{false, true} {
		for _, selected := range []string{"a", "p"} {
			full := externalTab()
			full.Selected = selected
			full.Agents = []*transcript.Agent{{ID: "own", Description: "Look"}}
			tabAppend(reflect.ValueOf(&full).Elem(), hostile, fixed)
			pane := Pane{Rows: 60, Open: map[string]bool{}}
			for _, r := range full.Runs {
				pane.Open[RunPrefix+r.ID] = true
			}
			for _, s := range []Snapshot{full, sent(t, full)} {
				for cols := range 100 {
					rows := Rows(&s, cols, testNow, pane)
					for _, row := range rows {
						if text := row.String(); row.Width() > cols || ui.Clean(text) != text {
							t.Errorf("%d columns in %d: %q", row.Width(), cols, text)
						}
					}
					hasnt(t, ui.Plain(rows), "pwn")
				}
			}
		}
	}
}

func TestExternalWithExtremeNumbers(t *testing.T) {
	for _, start := range []int64{math.MinInt64, -1, 0, ago(5), 99_999_999_999, math.MaxInt64} {
		for _, end := range []int64{math.MinInt64, -1, 0, ago(1), math.MaxInt64} {
			s := externalTab()
			for i := range s.Runs {
				s.Runs[i].Start, s.Runs[i].End = start, end
			}
			for _, cols := range []int{0, 1, 35, 40, 83} {
				for _, row := range Rows(&s, cols, testNow, externalOpen().Pane) {
					if row.Width() > cols {
						t.Errorf("from %d to %d: %d columns in %d: %q", start, end, row.Width(), cols, row)
					}
				}
			}
		}
	}
}
