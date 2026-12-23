package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// goldenClock is the Lua tests' clock, 2026-12-23T09:30:00Z.
var goldenClock = time.Unix(1798018200, 0).UTC()

// The -update flag may come from another test file of the package, or from here.
func init() {
	if flag.Lookup("update") == nil {
		flag.Bool("update", false, "write the golden files anew")
	}
}

func updating() bool {
	f := flag.Lookup("update")
	return f != nil && f.Value.String() == "true"
}

func todayFake() *fakeFile {
	return &fakeFile{Default: "L1", Lists: []list{{ID: "L1", Title: "My Tasks", Tasks: []task{
		{ID: "t1", Title: "A. Write the report (1h)", Due: "2026-12-23", Status: statusOpen},
		{ID: "t2", Title: "B. Pay the rent (15m)", Due: "2026-12-21", Status: statusOpen},
		{ID: "t3", Title: "Water the plants (10m)", Due: "2026-12-23", Status: statusOpen, Recurring: true},
		{ID: "t4", Title: "A. Plan the trip (2h)", Due: "2026-12-23", Status: statusOpen},
		{ID: "t5", Title: "Book the hotel (30m)", Parent: "t4", Status: statusOpen},
		{ID: "t6", Title: "C. Read the paper", Due: "2026-12-23", Status: statusOpen},
		{ID: "t7", Title: "B. Call mum (5m)", Due: "2026-12-23", Status: statusCompleted, Completed: "2026-12-23"},
		{ID: "t8", Title: "Dentist (45m)", Due: "2026-12-26", Status: statusOpen},
	}}}}
}

// fakeView is the view of the fake provider's lists at the golden clock.
func fakeView(t *testing.T, f *fakeFile) View {
	t.Helper()
	useFake(t, f)
	lists, err := providerFor(false).Tasks(context.Background(), addDays(goldenClock.Format(dateLayout), -60))
	return buildView(false, lists, savedState{}, goldenClock, err)
}

func TestTasksFixtures(t *testing.T) {
	fixtures := map[string]*fakeFile{
		"today":      todayFake(),
		"empty":      {Default: "L1", Lists: []list{{ID: "L1", Title: "My Tasks"}}},
		"sign_in":    {SignIn: true, Lists: []list{{ID: "L1", Title: "My Tasks"}}},
		"not_set_up": nil,
	}
	for name, f := range fixtures {
		t.Run(name, func(t *testing.T) {
			data, err := json.MarshalIndent(fakeView(t, f), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			data = append(data, '\n')
			path := filepath.Join("..", "..", "..", "testdata", "tasks", name+".json")
			if updating() {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, want) {
				t.Errorf("%s differs; run go test -run TestTasksFixtures -update\ngot:\n%s", path, data)
			}
		})
	}
}

func TestBuildViewToday(t *testing.T) {
	v := fakeView(t, todayFake())
	if v.Problem != "" || v.Today != "2026-12-23" || v.Provider != "google" || v.Name != "Google Tasks" {
		t.Fatalf("view = %+v", v)
	}
	if want := (Progress{Done: 1, Total: 6, Left: 115, Unknown: 1}); v.Progress != want {
		t.Errorf("progress = %+v, want %+v", v.Progress, want)
	}
	var ids []string
	for _, it := range v.TodayItems {
		ids = append(ids, it.ID)
	}
	if want := []string{"t7", "t1", "t4", "t5", "t2", "t6", "t3"}; !slices.Equal(ids, want) {
		t.Errorf("today ids = %v, want %v", ids, want)
	}
	byID := map[string]ViewItem{}
	for _, it := range v.TodayItems {
		byID[it.ID] = it
	}
	checks := map[string]ViewItem{
		"t7": {ID: "t7", List: "L1", Title: "Call mum", Rating: "B", Estimate: 5, DueLabel: "done", Done: true},
		"t2": {ID: "t2", List: "L1", Title: "Pay the rent", Rating: "B", Estimate: 15, DueLabel: "2d past", Late: true},
		"t3": {ID: "t3", List: "L1", Title: "Water the plants", Estimate: 10, DueLabel: "today", Recurring: true},
		"t4": {ID: "t4", List: "L1", Title: "Plan the trip", Rating: "A", Estimate: 30, DueLabel: "today"},
		"t5": {ID: "t5", List: "L1", Title: "Book the hotel", Estimate: 30, Step: true},
	}
	for id, want := range checks {
		if byID[id] != want {
			t.Errorf("%s = %+v, want %+v", id, byID[id], want)
		}
	}
	if len(v.Coming) != 1 || v.Coming[0].ID != "t8" || v.Coming[0].DueLabel != "Sat 26" {
		t.Errorf("coming = %+v", v.Coming)
	}
}

func TestBuildViewProblems(t *testing.T) {
	cases := []struct {
		reminders bool
		err       error
		problem   string
		line      string
	}{
		{false, ErrNotSetUp, "not_set_up", "L or raptorpack tasks login signs in once the client is stored · r checks again · the Reminders tab needs no setup"},
		{false, ErrSignIn, "sign_in", "Or run raptorpack tasks login."},
		{false, errSignInExpired, "sign_in_expired", "Or run raptorpack tasks login."},
		{false, fmt.Errorf("refresh: %w", errSignInExpired), "sign_in_expired", "Or run raptorpack tasks login."},
		{true, ErrSignIn, "access", "Or run raptorpack tasks --reminders login."},
	}
	for _, c := range cases {
		v := buildView(c.reminders, []list{{ID: "L", Tasks: []task{{ID: "t1", Due: "2026-12-23"}}}}, savedState{}, goldenClock, c.err)
		if v.Problem != c.problem || v.Lines[len(v.Lines)-1] != c.line {
			t.Errorf("buildView(%v, %v) = %q %q", c.reminders, c.err, v.Problem, v.Lines)
		}
		if len(v.TodayItems) != 0 || v.Progress != (Progress{}) {
			t.Errorf("buildView(%v, %v) has tasks: %+v", c.reminders, c.err, v)
		}
	}
	if v := buildView(true, nil, savedState{}, goldenClock, nil); v.Provider != "reminders" || v.Name != "Reminders" || v.Problem != "" {
		t.Errorf("reminders view = %+v", v)
	}
}

func TestBuildViewHidesRemindersLists(t *testing.T) {
	lists := []list{
		{ID: "L", Tasks: []task{{ID: "a", Title: "Shown", Due: "2026-12-23"}}},
		{ID: "H", Tasks: []task{{ID: "b", Title: "Hidden", Due: "2026-12-23"}}},
	}
	saved := savedState{HiddenLists: map[string]bool{"H": true}}
	if v := buildView(true, lists, saved, goldenClock, nil); len(v.TodayItems) != 1 || v.TodayItems[0].ID != "a" {
		t.Errorf("reminders today = %+v", v.TodayItems)
	}
	if v := buildView(false, lists, saved, goldenClock, nil); len(v.TodayItems) != 2 {
		t.Errorf("google today = %+v", v.TodayItems)
	}
}
