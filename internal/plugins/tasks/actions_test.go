package tasks

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// call calls an action and gives its result's JSON, or its error.
func (a *app) call(action string, args map[string]string) (string, string) {
	a.t.Helper()
	a.called++
	id := strconv.Itoa(a.called)
	a.send(plugin.Call{ID: id, Action: action, Args: args})
	var found []plugin.Result
	for _, m := range a.take() {
		if r, ok := m.(plugin.Result); ok {
			found = append(found, r)
		}
	}
	if len(found) != 1 || found[0].ID != id {
		a.t.Fatalf("results %+v for call %s", found, id)
	}
	return string(found[0].Result), found[0].Error
}

func (a *app) expectResult(action string, args map[string]string, want string) {
	a.t.Helper()
	if got, err := a.call(action, args); got != want || err != "" {
		a.t.Errorf("%s %v: %s, error %q, want %s", action, args, got, err, want)
	}
}

func (a *app) expectError(action string, args map[string]string, want string) {
	a.t.Helper()
	if got, err := a.call(action, args); got != "" || err != want {
		a.t.Errorf("%s %v: %s, error %q, want %q", action, args, got, err, want)
	}
}

// fakeTask is the task in the fake provider.
func (a *app) fakeTask(id string) task {
	a.t.Helper()
	var t task
	a.f.edit(func(lists []list) {
		if l, i := locateTask(lists, "", id); l != nil {
			t = l.Tasks[i]
		}
	})
	if t.ID == "" {
		a.t.Fatalf("no task %s", id)
	}
	return t
}

func TestActionList(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		a.expectResult("list", nil, fmt.Sprintf(`[{"id":"L","title":"To Do","tasks":[`+
			`{"id":"piano","title":"A. Piano practice","due":"%s","rating":"A"},`+
			`{"id":"reply","title":"A. Reply to the landlord","due":"%s","rating":"A"},`+
			`{"id":"step1","title":"Call (10m)","parent":"reply"},`+
			`{"id":"course","title":"B. Sign up for a course","rating":"B"},`+
			`{"id":"swim","title":"A. Swim","due":"%s","rating":"A"}]}]`,
			a.today, addDays(a.today, -2), addDays(a.today, 2)))
		// A process for actions alone never fetches for a tab.
		if calls := a.f.takeCalls(); strings.Join(calls, ", ") != "tasks" {
			t.Errorf("calls %q", calls)
		}
	})
	pluginTest(t, false, func(string) []list { return nil }, nil, func(t *testing.T, a *app) {
		a.expectResult("list", map[string]string{}, `[]`)
	})
}

func TestActionListTooBig(t *testing.T) {
	huge := func(string) []list {
		return []list{{ID: "L", Title: "To Do", Tasks: []task{{ID: "t1", Title: strings.Repeat("x", plugin.MaxLine)}}}}
	}
	pluginTest(t, false, huge, nil, func(t *testing.T, a *app) {
		if got, err := a.call("list", nil); got != "" || !strings.HasPrefix(err, "the answer is too big: ") {
			t.Errorf("list: %.100s, error %q", got, err)
		}
		a.expectError("report_done", map[string]string{"id": "t9"}, `no open task with ID "t9"`)
	})
}

func TestActionListHiddenList(t *testing.T) {
	hidden := func(st *savedState) { st.HiddenLists = map[string]bool{"L2": true} }
	pluginTest(t, true, keysReminders, hidden, func(t *testing.T, a *app) {
		a.expectResult("list", nil, fmt.Sprintf(`[{"id":"L1","title":"Personal","tasks":[`+
			`{"id":"a1","title":"Swim","due":"%[1]s","rating":"A"},`+
			`{"id":"b1","title":"B. Old prefix (20m)","due":"%[1]s","rating":"B"}]}]`, a.today))
	})
}

func TestActionAdd(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		a.expectResult("add", map[string]string{"title": "A. Write the report (1h)", "due": "today", "notes": "for Ann"},
			`{"id":"real-1","list":"L","title":"A. Write the report (1h)"}`)
		if got := a.fakeTask("real-1"); got.Due != a.today || got.Notes != "for Ann" || got.Parent != "" {
			t.Errorf("added %+v", got)
		}
		if st := readState(a.statePath); st.ChangedAt == 0 {
			t.Error("changed_at isn't set, so open tabs fetch only later")
		}

		a.expectResult("add", map[string]string{"title": "B. Plan", "due": "tomorrow", "list": "L"},
			`{"id":"real-2","list":"L","title":"B. Plan"}`)
		if got := a.fakeTask("real-2").Due; got != addDays(a.today, 1) {
			t.Errorf("due %q", got)
		}
		a.expectResult("add", map[string]string{"title": "Call the agency", "due": "2026-12-01", "parent": "reply"},
			`{"id":"real-3","list":"L","title":"Call the agency"}`)
		if got := a.fakeTask("real-3"); got.Due != "2026-12-01" || got.Parent != "reply" {
			t.Errorf("step %+v", got)
		}
		if calls := a.f.takeCalls(); strings.Join(calls, "\n") != "tasks\nadd L A. Write the report (1h) parent= previous=\n"+
			"tasks\nadd L B. Plan parent= previous=\ntasks\nadd L Call the agency parent=reply previous=" {
			t.Errorf("calls %q", calls)
		}
	})
}

func TestActionAddRefuses(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		for _, c := range []struct {
			args map[string]string
			want string
		}{
			{nil, "a title is required"},
			{map[string]string{"title": "  ", "due": "today"}, "a title is required"},
			{map[string]string{"title": "A. Plan"}, "a due date is required: today, tomorrow or YYYY-MM-DD"},
			{map[string]string{"title": "Plan", "due": "today"}, `the title must start with a rating: "A. ", "B. " or "C. "`},
			{map[string]string{"title": "A. Plan", "due": "fri"}, `a due date is today, tomorrow or YYYY-MM-DD, not "fri"`},
			{map[string]string{"title": "A. Plan", "due": "2026-02-30"}, `a due date is today, tomorrow or YYYY-MM-DD, not "2026-02-30"`},
			{map[string]string{"title": "A. Plan", "due": "today", "list": "nope"}, `no list with ID "nope". The lists are L (To Do)`},
			{map[string]string{"title": "Step", "due": "today", "parent": "gone"}, `no open task with ID "gone"`},
			{map[string]string{"title": "Step", "due": "today", "parent": "done1"}, `no open task with ID "done1"`},
		} {
			a.expectError("add", c.args, c.want)
		}
		a.f.fail("add", googleError(429, []byte(`{"error":{"message":"quota exceeded\nmore"}}`), ""))
		a.expectError("add", map[string]string{"title": "A. Plan", "due": "today"}, "Google Tasks failed: google tasks answered HTTP 429: quota exceeded more")
		for _, call := range a.f.takeCalls() {
			if strings.HasPrefix(call, "add") && !strings.HasSuffix(call, "A. Plan parent= previous=") {
				t.Errorf("called %q", call)
			}
		}
		if st := readState(a.statePath); st.ChangedAt != 0 {
			t.Errorf("changed_at %d without a change", st.ChangedAt)
		}
	})
}

func TestActionAddReminders(t *testing.T) {
	state := func(st *savedState) {
		st.DefaultList, st.HiddenLists = "L2", map[string]bool{"L3": true}
	}
	lists := func(today string) []list {
		return append(keysReminders(today), list{ID: "L3", Title: "Errands"})
	}
	pluginTest(t, true, lists, state, func(t *testing.T, a *app) {
		a.expectResult("add", map[string]string{"title": "A. Swim more (30m)", "due": "today"},
			`{"id":"real-1","list":"L2","title":"A. Swim more (30m)"}`)
		if got := a.fakeTask("real-1"); got.Title != "Swim more (30m)" || got.Priority != "A" {
			t.Errorf("added %+v", got)
		}
		a.expectError("add", map[string]string{"title": "A. Milk", "due": "today", "list": "L3"},
			`no list with ID "L3". The lists are L1 (Personal), L2 (Work)`)
	})

	// A hidden default list isn't where a new task can be seen.
	state = func(st *savedState) {
		st.DefaultList, st.HiddenLists = "L2", map[string]bool{"L2": true}
	}
	pluginTest(t, true, keysReminders, state, func(t *testing.T, a *app) {
		a.expectResult("add", map[string]string{"title": "C. Milk", "due": "today"}, `{"id":"real-1","list":"L1","title":"C. Milk"}`)
	})
}

func TestActionReportDone(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		a.send(plugin.Visible{Visible: true})
		a.take()
		a.f.takeCalls()

		a.expectResult("report_done", map[string]string{"id": "piano", "note": "Practised"},
			`{"reported":"piano","title":"A. Piano practice"}`)
		if st := readState(a.statePath); st.Proposals["piano"] != "Practised" || st.ChangedAt == 0 {
			t.Errorf("state %+v", st)
		}
		// The tab reads changed_at within pollEvery, and fetches.
		time.Sleep(pollEvery)
		has(t, a.expectTaken("badge 2!"), "An agent reports done: Piano practice: Practised", "the report")
		// A report only waits for the user.
		if calls := a.f.takeCalls(); strings.Join(calls, ", ") != "tasks, tasks" {
			t.Errorf("calls %q", calls)
		}
		if got := a.fakeTask("piano").Status; got != statusOpen {
			t.Errorf("status %q", got)
		}

		a.expectError("report_done", nil, "the ID of a task is required")
		a.expectError("report_done", map[string]string{"id": "nope"}, `no open task with ID "nope"`)
		a.expectError("report_done", map[string]string{"id": "done1"}, `no open task with ID "done1"`)
		a.expectError("report_done", map[string]string{"id": "step1"},
			`"step1" is a step of the task "reply": report that task done once its steps are done`)
	})
}

func TestActionReportDoneHiddenList(t *testing.T) {
	hidden := func(st *savedState) { st.HiddenLists = map[string]bool{"L2": true} }
	pluginTest(t, true, keysReminders, hidden, func(t *testing.T, a *app) {
		a.expectError("report_done", map[string]string{"id": "w1"}, `no open task with ID "w1"`)
		a.expectResult("report_done", map[string]string{"id": "a1"}, `{"reported":"a1","title":"Swim"}`)
		if st := readState(a.statePath); len(st.Proposals) != 1 || st.Proposals["a1"] != "" {
			t.Errorf("proposals %v", st.Proposals)
		}
	})
}

func TestActionProblems(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		a.expectError("nope", nil, `there is no action "nope"`)
		for err, want := range map[error]string{
			fmt.Errorf("google: %w", ErrSignIn): "sign-in needed: press L in the Tasks tab, or run `raptorpack plugin-run tasks login`",
			ErrNotSetUp:                         "Google Tasks is not set up: see the Tasks tab",
			errors.New("HTTP 500\nbody"):        "Google Tasks failed: HTTP 500",
		} {
			a.f.fail("tasks", err)
			a.expectError("list", nil, want)
		}
	})
	pluginTest(t, true, keysReminders, nil, func(t *testing.T, a *app) {
		a.f.fail("tasks", ErrSignIn)
		a.expectError("report_done", map[string]string{"id": "a1"}, "access to Reminders needed: press L in the Reminders tab")
	})
}

func TestActionTimeLimit(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		// The plugin answers before the daemon stops waiting.
		a.f.hold("add")
		a.send(plugin.Call{ID: "1", Action: "add", Args: map[string]string{"title": "A. Plan", "due": "today"}})
		time.Sleep(wire.ActionLimit - time.Second)
		var got []plugin.Result
		for _, m := range a.take() {
			if r, ok := m.(plugin.Result); ok {
				got = append(got, r)
			}
		}
		if len(got) != 1 || got[0].Error != "Google Tasks failed: context deadline exceeded. "+plugin.MayBeDone {
			t.Errorf("results %+v", got)
		}

		// A list that runs out of time has added nothing.
		a.f.hold("tasks")
		a.send(plugin.Call{ID: "2", Action: "add", Args: map[string]string{"title": "A. Plan", "due": "today"}})
		time.Sleep(wire.ActionLimit - time.Second)
		got = nil
		for _, m := range a.take() {
			if r, ok := m.(plugin.Result); ok {
				got = append(got, r)
			}
		}
		if len(got) != 1 || got[0].Error != "Google Tasks failed: context deadline exceeded" {
			t.Errorf("results %+v", got)
		}
	})
}

// An add may have added the task unless the provider refused it.
func TestActionAddUnanswered(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		args := map[string]string{"title": "A. Plan", "due": "today"}
		for err, want := range map[error]string{
			fmt.Errorf("google tasks: %w", &url.Error{Op: "Post", URL: "https://tasks", Err: errors.New("connection reset")}): "google tasks: Post \"https://tasks\": connection reset",
			errors.New("google tasks: unexpected EOF"):            "google tasks: unexpected EOF",
			errors.New("google tasks: the answer has no task ID"): "google tasks: the answer has no task ID",
			googleError(503, nil, ""):                             "google tasks answered HTTP 503",
		} {
			a.f.fail("add", err)
			a.expectError("add", args, "Google Tasks failed: "+want+". "+plugin.MayBeDone)
		}
		for err, want := range map[error]string{
			googleError(400, []byte(`{"error":{"message":"Invalid value"}}`), ""): "Google Tasks failed: google tasks answered HTTP 400: Invalid value",
			ErrSignIn:   "sign-in needed: press L in the Tasks tab, or run `raptorpack plugin-run tasks login`",
			ErrNotSetUp: "Google Tasks is not set up: see the Tasks tab",
		} {
			a.f.fail("add", err)
			a.expectError("add", args, want)
		}
	})
	pluginTest(t, true, keysReminders, nil, func(t *testing.T, a *app) {
		args := map[string]string{"title": "A. Plan", "due": "today"}
		a.f.fail("add", refused{errors.New("No such list: L1")})
		a.expectError("add", args, "Reminders failed: No such list: L1")
		a.f.fail("add", errors.New("reminders: signal: killed"))
		a.expectError("add", args, "Reminders failed: reminders: signal: killed. "+plugin.MayBeDone)
	})
}
