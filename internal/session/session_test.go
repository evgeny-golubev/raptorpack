package session

import (
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// tabTitles are the starts of the boxes' titles, from top to bottom.
var tabTitles = []string{"MEMBERS", "Opus 5.5 · main", "ADVISOR", "GATE", "PLAN", "AGENTS", "PROCESSES", "OPEN", "last turn", "LOG"}

// tabFull has every box filled.
func tabFull() Snapshot {
	s := claudeSession()
	s.Members = membersOfTab().Members
	s.Consults, s.FirstPromptAt = advisorSession().Consults, ago(1000)
	s.Gate = gateSession().Gate
	s.Plan = planSession().Plan
	s.Agents = boxesAgents()
	s.Processes = []transcript.BackgroundTask{
		{Name: "Watch the build", At: ago(31), Monitor: true},
		{Name: "npm run dev", At: ago(125)},
	}
	s.Questions = []string{"Ship it?"}
	s.Tasks = []transcript.Task{{Text: "Draw the tab bar", Status: "in_progress"}, {Text: "Write the tests", Status: "pending"}}
	receipt := boxesReceipt()
	s.Turn, s.TestsPassed, s.TestsFailed, s.Tests = receipt.Turn, receipt.TestsPassed, receipt.TestsFailed, receipt.Tests
	s.Failed, s.FailedTotal = receipt.Failed, receipt.FailedTotal
	s.Log = logEveryKind().Log
	return s
}

func tabRows(s *Snapshot, v view) []ui.Row { return Rows(s, v.cols, v.now, v.Pane) }

func TestTabGolden(t *testing.T) {
	golden(t, "tab_full", tabFull(), view{Pane: Pane{Rows: 30}}, tabRows)
	golden(t, "tab_empty", Snapshot{Agent: agent.Claude}, view{Pane: Pane{Rows: 30}}, tabRows)
	golden(t, "tab_no_agent", Snapshot{}, view{Pane: Pane{Rows: 30}}, tabRows)

	s := tabFull()
	s.Reading = ptr(42)
	golden(t, "tab_reading", s, view{Pane: Pane{Rows: 30}}, tabRows)
}

func TestTabOrder(t *testing.T) {
	s := tabFull()
	for _, reason := range []string{"", "state_5.sqlite has no table threads"} {
		s.Error = reason
		rows := Rows(&s, 80, testNow, Pane{Rows: 30})
		text, at := ui.Plain(rows), -1
		for _, title := range tabTitles {
			next := strings.Index(text, title)
			if next <= at {
				t.Errorf("%s is missing or out of order in:\n%s", title, text)
			}
			at = next
		}
		equal(t, "the reason", strings.Contains(text, "Can't read Claude's files: "+reason), reason != "")
		for i, row := range rows {
			if i > 0 && len(row) > 0 && strings.HasPrefix(row[0].ID, ui.FoldPrefix) {
				equal(t, "columns over "+row.String(), rows[i-1].Width(), 0)
			}
		}
	}
}

func TestTabLogFillsThePane(t *testing.T) {
	s := Snapshot{Agent: agent.Claude}
	for i := range 100 {
		s.Log = append(s.Log, transcript.LogEntry{ID: i, Who: "main", Text: fmt.Sprint("step ", i)})
	}
	for _, cols := range []int{30, 80} {
		rows := Rows(&s, cols, testNow, Pane{Rows: 40})
		equal(t, fmt.Sprintf("rows at %d columns", cols), len(rows), 40)
		has(t, ui.Plain(rows), "step 99")
	}
}

// tabAppend adds text to every string in v, and to the fixed ones only on request.
func tabAppend(v reflect.Value, text string, fixed bool) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(v.String() + text)
	case reflect.Slice:
		for i := range v.Len() {
			tabAppend(v.Index(i), text, fixed)
		}
	case reflect.Pointer:
		if !v.IsNil() {
			tabAppend(v.Elem(), text, fixed)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if fixed || !slices.Contains(fixedFields, v.Type().Field(i).Name) {
				tabAppend(v.Field(i), text, fixed)
			}
		}
	}
}

func TestTabWithHostileText(t *testing.T) {
	// The last one is an emoji of several characters in two columns.
	const hostile = " \x1b]0;pwn\a\x1b[31m\x1b[2J\x00\x07\r\n\t\x9b1m\u202e\xff日本語日本語日本語日本語 \U0001F468\u200d\U0001F469\u200d\U0001F467"
	for _, fixed := range []bool{false, true} {
		for _, reading := range []*int{nil, ptr(42)} {
			for _, show := range []string{"tests", "failed"} {
				full := tabFull()
				full.Error, full.Reading = "no access", reading
				tabAppend(reflect.ValueOf(&full).Elem(), hostile, fixed)
				pane := Pane{Rows: 60, Open: map[string]bool{ShowPrefix + show: true}}
				for _, family := range []string{"file", "shell", "other"} {
					pane.Open[GatePrefix+family] = true
				}
				for _, a := range full.Agents {
					pane.Open[AgentPrefix+a.ID] = true
				}
				for _, e := range full.Log {
					pane.Open[LogPrefix+fmt.Sprint(e.ID)] = true
				}
				for _, s := range []Snapshot{full, sent(t, full)} {
					for cols := range 100 {
						rows := Rows(&s, cols, testNow, pane)
						for _, row := range rows {
							text := row.String()
							if row.Width() > cols || ui.Width(text) > cols {
								t.Errorf("%d columns in %d: %q", row.Width(), cols, text)
							}
							if ui.Clean(text) != text {
								t.Errorf("control characters in %q", text)
							}
						}
						text := ui.Plain(rows)
						hasnt(t, text, "pwn")
						if cols < 80 || reading != nil {
							continue
						}
						for _, title := range []string{"MEMBERS", "· main", "ADVISOR", "GATE", "PLAN", "AGENTS", "PROCESSES", "OPEN", "last turn", "LOG"} {
							has(t, text, title)
						}
					}
				}
			}
		}
	}
}

// tabNumbers are setters for every number and time in v.
func tabNumbers(v reflect.Value) []func(whole int64, real float64) {
	var all []func(int64, float64)
	switch v.Kind() {
	case reflect.Int, reflect.Int64:
		all = append(all, func(whole int64, _ float64) { v.SetInt(whole) })
	case reflect.Float64:
		all = append(all, func(_ int64, real float64) { v.SetFloat(real) })
	case reflect.Slice:
		for i := range v.Len() {
			all = append(all, tabNumbers(v.Index(i))...)
		}
	case reflect.Pointer:
		if !v.IsNil() {
			all = append(all, tabNumbers(v.Elem())...)
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			all = append(all, func(whole int64, _ float64) { v.SetMapIndex(key, reflect.ValueOf(int(whole))) })
		}
	case reflect.Struct:
		for i := range v.NumField() {
			all = append(all, tabNumbers(v.Field(i))...)
		}
	}
	return all
}

// The numbers come from files that an agent wrote, or somebody else.
func TestTabWithExtremeNumbers(t *testing.T) {
	values := []struct {
		whole int64
		real  float64
	}{
		{1, 0.5}, {99_999_999_999, 1e6}, {math.MinInt64 + 1, -1e18}, // only mixed
		{0, 0}, {-1, -1}, {testNow.AddDate(8000, 0, 0).Unix(), 1e18},
		{math.MinInt64, -math.MaxFloat64}, {math.MaxInt64, math.MaxFloat64},
	}
	draw := func(what string, s Snapshot, widths ...int) {
		t.Helper()
		defer func() {
			if problem := recover(); problem != nil {
				t.Errorf("%s: %v", what, problem)
			}
		}()
		s = sent(t, s)
		pane := Pane{Rows: 60, Open: map[string]bool{ShowPrefix + "tests": true, GatePrefix + "file": true}}
		for _, a := range s.Agents {
			pane.Open[AgentPrefix+a.ID] = true
		}
		for _, e := range s.Log {
			pane.Open[LogPrefix+fmt.Sprint(e.ID)] = true
		}
		for _, cols := range widths {
			for _, row := range Rows(&s, cols, testNow, pane) {
				if row.Width() > cols {
					t.Errorf("%s: %d columns in %d: %q", what, row.Width(), cols, row)
				}
			}
		}
		if wait := NextRedraw(&s, testNow); wait <= 0 || wait > time.Minute {
			t.Errorf("%s: draws again after %v", what, wait)
		}
	}
	fresh := func() (Snapshot, []func(int64, float64)) {
		s := tabFull()
		s.Members[0].Used, s.Turn.MS = ptr(5.0), nil
		s.Agents[0].Consults = []transcript.Consult{{At: ago(40), Done: ago(30)}, {At: ago(20)}}
		return s, tabNumbers(reflect.ValueOf(&s).Elem())
	}
	_, numbers := fresh()
	for i := range numbers {
		for _, value := range values[3:] {
			s, numbers := fresh()
			numbers[i](value.whole, value.real)
			draw(fmt.Sprintf("number %d is %d or %g", i, value.whole, value.real), s, 45+i%2*38)
		}
	}
	random := rand.New(rand.NewPCG(1, 2))
	for i := range 20 {
		s, numbers := fresh()
		for _, set := range numbers {
			if value := values[random.IntN(len(values))]; random.IntN(3) > 0 {
				set(value.whole, value.real)
			}
		}
		if i%2 == 0 {
			s.Turn.MS = ptr(values[random.IntN(len(values))].whole)
		}
		var widths []int
		for cols := i % 7; cols < 130; cols += 7 {
			widths = append(widths, cols)
		}
		draw(fmt.Sprintf("mix %d", i), s, widths...)
	}
}

func TestTabNarrow(t *testing.T) {
	s := tabFull()
	text := ui.Plain(Rows(&s, 20, testNow, Pane{Rows: 30}))
	for _, title := range []string{"▾ MEMBERS", "▾ Opus 5.5 · main", "▾ ADVISOR", "▾ GATE", "▾ PLAN", "▾ AGENTS", "▾ PROCESSES", "▾ OPEN", "▾ ✓ last turn", "▾ LOG"} {
		has(t, text, title)
	}
	for _, s := range []Snapshot{{}, {Agent: agent.Agy}, {Agent: agent.Agy, Reading: ptr(42)}} {
		for _, row := range Rows(&s, 20, testNow, Pane{Rows: 30}) {
			if row.Width() > 20 {
				t.Errorf("%d columns in 20: %q", row.Width(), row)
			}
		}
	}
}

func TestNextRedraw(t *testing.T) {
	at := testNow.Add(20*time.Second + 300*time.Millisecond)
	running := []*transcript.Agent{{ID: "a", Start: ago(20), Last: ago(1)}}
	for _, c := range []struct {
		name string
		s    Snapshot
		want time.Duration
	}{
		{"idle", Snapshot{Agent: agent.Claude, Turn: Turn{At: ago(9), MS: ptr[int64](0)}}, 39700 * time.Millisecond},
		{"a running subagent", Snapshot{Agent: agent.Claude, Agents: running}, 700 * time.Millisecond},
		{"a finished subagent", Snapshot{Agent: agent.Claude, Agents: []*transcript.Agent{{Start: ago(20), Last: ago(1), Finished: true}}}, 39700 * time.Millisecond},
		{"a process", Snapshot{Agent: agent.Claude, Processes: []transcript.BackgroundTask{{Name: "dev", At: ago(5)}}}, 700 * time.Millisecond},
		{"a running Hub agent", Snapshot{Agent: agent.Claude, Runs: []Run{{External: true, State: hub.Running, Start: ago(20)}}}, 700 * time.Millisecond},
		{"one that has ended, and a partner", Snapshot{Agent: agent.Claude, Runs: []Run{
			{External: true, State: hub.Done, Start: ago(20), End: ago(1)}, {Kind: hub.Partner, State: hub.Running, Start: ago(20)},
		}}, 39700 * time.Millisecond},
		{"a limit", Snapshot{Agent: agent.Claude, Limits: []transcript.Limit{{Label: "5h", ResetsAt: ago(-630)}}}, 9700 * time.Millisecond},
		{"a limit that resets", Snapshot{Agent: agent.Claude, Limits: []transcript.Limit{{Label: "5h", Used: 50, ResetsAt: ago(-21)}}}, 700 * time.Millisecond},
		{"a limit that was reset", Snapshot{Agent: agent.Claude, Limits: []transcript.Limit{{Label: "5h", ResetsAt: ago(0)}}}, 39700 * time.Millisecond},
		{"reading", Snapshot{Agent: agent.Claude, Reading: ptr(5), Turn: Turn{At: ago(5)}, Agents: running}, 39700 * time.Millisecond},
	} {
		wait := NextRedraw(&c.s, at)
		equal(t, c.name, wait, c.want)
		before := Rows(&c.s, 80, at, Pane{})
		equal(t, c.name+": the same until then", reflect.DeepEqual(Rows(&c.s, 80, at.Add(wait-time.Millisecond), Pane{}), before), true)
		equal(t, c.name+": changed then", reflect.DeepEqual(Rows(&c.s, 80, at.Add(wait), Pane{}), before), false)
	}

	s := Snapshot{Agent: agent.Claude, Turn: Turn{At: ago(5)}, Agents: running}
	equal(t, "a running turn", NextRedraw(&s, at), turnFrame)
	equal(t, "on the minute", NextRedraw(&Snapshot{Agent: agent.Claude}, testNow), time.Minute)
}
