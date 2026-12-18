package tasks

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// keysGoogle is a Google Tasks list on today: in the Now view the rows are
// done1, piano, reply and its step.
func keysGoogle(today string) []list {
	open := func(id, title, due string) task { return task{ID: id, Title: title, Due: due, Status: statusOpen} }
	step := open("step1", "Call (10m)", "")
	step.Parent = "reply"
	return []list{
		{ID: "L", Title: "To Do", Tasks: []task{
			open("piano", "A. Piano practice", today),
			open("reply", "A. Reply to the landlord", addDays(today, -2)),
			step,
			open("course", "B. Sign up for a course", ""),
			open("swim", "A. Swim", addDays(today, 2)),
			{ID: "done1", Title: "B. Water the plants", Due: today, Status: statusCompleted, Completed: today},
		}},
	}
}

// keysReminders are two Reminders lists, the rating in the priority field.
func keysReminders(today string) []list {
	return []list{
		{ID: "L1", Title: "Personal", Tasks: []task{
			{ID: "a1", Title: "Swim", Priority: "A", Due: today, Status: statusOpen},
			{ID: "b1", Title: "B. Old prefix (20m)", Due: today, Status: statusOpen},
		}},
		{ID: "L2", Title: "Work", Tasks: []task{{ID: "w1", Title: "Ship it", Priority: "B", Due: today, Status: statusOpen}}},
	}
}

// keysTest runs test in a bubble of fake time, with a tab of 80 columns that
// the first fetch has shown. The lists are made for the bubble's today, and
// state, when not nil, is the state file before the start.
func keysTest(t *testing.T, reminders bool, lists func(today string) []list, state func(*savedState),
	test func(t *testing.T, f *fakeProvider, tb *tab, today string)) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), googleStateFile)
	if state != nil {
		if _, err := changeState(path, state); err != nil {
			t.Fatal(err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		today := time.Now().Format(dateLayout)
		f := newFakeProvider(lists(today)...)
		s := newSyncer(f, path)
		defer s.Close()
		s.SetVisible(true)
		synctest.Wait()
		f.takeCalls()
		tb := newTab(s, reminders)
		tb.cols = 80
		tb.render()
		test(t, f, tb, today)
	})
}

// sentKinds names the messages: "render", "unused g", "ask date: <title> = <value>".
func sentKinds(msgs []plugin.Message) string {
	var out []string
	for _, m := range msgs {
		switch m := m.(type) {
		case plugin.Render:
			out = append(out, "render")
		case plugin.Unused:
			out = append(out, "unused "+m.Key)
		case plugin.AskInput:
			out = append(out, fmt.Sprintf("ask %s: %s = %s", m.ID, m.Title, m.Value))
		default:
			out = append(out, fmt.Sprintf("%T", m))
		}
	}
	return strings.Join(out, ", ")
}

func expectSent(t *testing.T, msgs []plugin.Message, want string) {
	t.Helper()
	if got := sentKinds(msgs); got != want {
		t.Errorf("sent:\n%s\nwant:\n%s", got, want)
	}
}

// press sends keys, each expected to be used.
func press(t *testing.T, tb *tab, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if got := sentKinds(tb.key(k)); strings.Contains(got, "unused") {
			t.Errorf("key %q: %s", k, got)
		}
	}
}

func typed(id, text string) plugin.Input { return plugin.Input{ID: id, Text: &text} }

func shownText(t *testing.T, tb *tab) string {
	t.Helper()
	return screenText(sent(t, tb.render(), tb.cols))
}

func expectSelected(t *testing.T, tb *tab, want string) {
	t.Helper()
	tb.render()
	if tb.selected != want {
		t.Errorf("selected %q, want %q", tb.selected, want)
	}
}

func shownTask(t *testing.T, tb *tab, id string) task {
	t.Helper()
	l, i := locateTask(tb.sync.View().Lists, "", tb.sync.Resolve(id))
	if l == nil {
		t.Fatalf("no task %s", id)
	}
	return l.Tasks[i]
}

func TestKeysSelect(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		expectSelected(t, tb, "piano")
		press(t, tb, "j", "down")
		expectSelected(t, tb, "step1")
		press(t, tb, "j")
		expectSelected(t, tb, "step1")
		press(t, tb, "k", "up", "k", "k")
		expectSelected(t, tb, "done1")

		tb.click(viewPrefix + viewAll)
		tb.click(rowPrefix + "course")
		expectSelected(t, tb, "course")
		has(t, shownText(t, tb), "› ○ B Sign up for a course", "the clicked row")
		expectCalls(t, f)
	})
}

func TestKeysClickNext(t *testing.T) {
	undated := func(string) []list {
		return []list{{ID: "L", Title: "To Do", Tasks: []task{{ID: "plan", Title: "A. Plan the trip", Status: statusOpen}}}}
	}
	keysTest(t, false, undated, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		// Next shows an A task without a date, which the Now view doesn't list.
		tb.click(rowPrefix + "plan")
		expectSelected(t, tb, "plan")
		if tb.view != viewAll {
			t.Errorf("view %q after a click on Next", tb.view)
		}
	})
}

func TestKeysDone(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		expectSent(t, tb.key("x"), "render")
		if got := shownTask(t, tb, "piano"); got.Status != statusCompleted {
			t.Errorf("piano not done at once: %+v", got)
		}
		expectSelected(t, tb, "reply")
		synctest.Wait()
		expectCalls(t, f, "update L piano", "tasks")

		// Held, so that the step's change waits behind the task's.
		release := f.hold("update")
		press(t, tb, "x")
		close(release)
		synctest.Wait()
		expectCalls(t, f, "update L reply", "update L step1", "tasks")

		tb.click(markPrefix + "swim")
		synctest.Wait()
		expectCalls(t, f, "update L swim", "tasks")
		if got := shownTask(t, tb, "swim"); got.Status != statusCompleted {
			t.Errorf("a click on the mark: %+v", got)
		}
	})
}

func TestKeysNotDone(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		press(t, tb, "k")
		expectSelected(t, tb, "done1")
		expectSent(t, tb.key("t"), "render, unused t")
		press(t, tb, "x")
		if got := shownTask(t, tb, "done1"); got.Status != statusOpen {
			t.Errorf("done1 still done: %+v", got)
		}
		synctest.Wait()
		expectCalls(t, f, "update L done1", "tasks")
		tb.click(markPrefix + "piano")
		synctest.Wait()
		expectCalls(t, f, "update L piano", "tasks")
	})
}

func TestKeysRateAndPlan(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		tb.click(viewPrefix + viewAll)
		tb.click(rowPrefix + "course")
		press(t, tb, "C")
		if got := shownTask(t, tb, "course").Title; got != "C. Sign up for a course" {
			t.Errorf("rated C: %q", got)
		}
		synctest.Wait()
		expectCalls(t, f, "update L course", "tasks")
		press(t, tb, "t")
		if got := shownTask(t, tb, "course").Due; got != today {
			t.Errorf("planned for %q", got)
		}
	})
}

func TestKeysRemindersRate(t *testing.T) {
	keysTest(t, true, keysReminders, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		tb.click(rowPrefix + "b1")
		press(t, tb, "A")
		if got := shownTask(t, tb, "b1"); got.Title != "Old prefix (20m)" || got.Priority != "A" {
			t.Errorf("rated A: %+v", got)
		}
		expectSent(t, tb.key("e"), "render, ask estimate: "+entryTitles[entryEstimate]+" = ")
		tb.answer(typed(entryEstimate, "1h"))
		if got := shownTask(t, tb, "b1"); got.Title != "Old prefix (1h)" || got.Priority != "A" {
			t.Errorf("estimated: %+v", got)
		}
		expectSent(t, tb.key("s"), "render, unused s")
	})
}

func TestKeysDate(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		expectSent(t, tb.key("d"), "render, ask date: "+entryTitles[entryDate]+" = ")
		expectSent(t, tb.answer(typed(entryDate, " soon ")),
			"render, ask date: Not a date: soon. "+entryTitles[entryDate]+" =  soon ")
		tb.answer(typed(entryDate, "+3"))
		if got := shownTask(t, tb, "piano").Due; got != addDays(today, 3) {
			t.Errorf("new date %q", got)
		}
		synctest.Wait()
		expectCalls(t, f, "update L piano", "tasks")

		tb.click(viewPrefix + viewAll)
		tb.click(rowPrefix + "piano")
		press(t, tb, "d")
		expectSent(t, tb.answer(plugin.Input{ID: entryDate}), "render")
		press(t, tb, "d")
		tb.answer(typed(entryDate, ""))
		if got := shownTask(t, tb, "piano").Due; got != "" {
			t.Errorf("empty didn't clear: %q", got)
		}
	})
}

func TestKeysEstimate(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		press(t, tb, "e")
		expectSent(t, tb.answer(typed(entryEstimate, "abc")),
			"render, ask estimate: Not an estimate: abc. "+entryTitles[entryEstimate]+" = abc")
		tb.answer(typed(entryEstimate, "1h30"))
		if got := shownTask(t, tb, "piano").Title; got != "A. Piano practice (1h30)" {
			t.Errorf("estimated: %q", got)
		}
		press(t, tb, "e")
		tb.answer(typed(entryEstimate, ""))
		if got := shownTask(t, tb, "piano").Title; got != "A. Piano practice" {
			t.Errorf("empty didn't clear: %q", got)
		}
	})
}

func TestKeysEdit(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		press(t, tb, "e")
		tb.answer(typed(entryEstimate, "20m"))
		expectSent(t, tb.key("E"), "render, ask edit: "+entryTitles[entryEdit]+" = A. Piano practice (20m)")
		expectSent(t, tb.answer(typed(entryEdit, "B. (20m) fri")),
			"render, ask edit: A task needs a name. "+entryTitles[entryEdit]+" = B. (20m) fri")
		tb.answer(typed(entryEdit, "B. Piano lessons (45m)"))
		if got := shownTask(t, tb, "piano"); got.Title != "B. Piano lessons (45m)" || got.Due != today {
			t.Errorf("edited without a date: %+v", got)
		}
		press(t, tb, "E")
		tb.answer(typed(entryEdit, "B. Piano lessons +1"))
		if got := shownTask(t, tb, "piano"); got.Title != "B. Piano lessons" || got.Due != addDays(today, 1) {
			t.Errorf("edited with a date: %+v", got)
		}
	})
}

func TestKeysRemindersEdit(t *testing.T) {
	keysTest(t, true, keysReminders, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		expectSent(t, tb.key("E"), "render, ask edit: "+entryTitles[entryEdit]+" = A. Swim")
		tb.answer(typed(entryEdit, "Swim far (1h)"))
		if got := shownTask(t, tb, "a1"); got.Title != "Swim far (1h)" || got.Priority != "" {
			t.Errorf("edited: %+v", got)
		}
	})
}

func TestKeysAdd(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		release := f.hold("add")
		expectSent(t, tb.key("a"), "render, ask add: "+entryTitles[entryAdd]+" = ")
		expectSent(t, tb.answer(typed(entryAdd, "")), "render")
		press(t, tb, "a")
		expectSent(t, tb.answer(typed(entryAdd, "B. (20m) fri")),
			"render, ask add: A task needs a name. "+entryTitles[entryAdd]+" = B. (20m) fri")
		tb.answer(typed(entryAdd, "B. Call the bank (20m)"))
		expectSelected(t, tb, "pending 1")
		if got := shownTask(t, tb, "pending 1"); got.Title != "B. Call the bank (20m)" || got.Due != today || !got.Pending {
			t.Errorf("added in Now: %+v", got)
		}
		// A task being added takes keys; the change waits for its ID.
		press(t, tb, "x")
		synctest.Wait()
		expectCalls(t, f, "add L B. Call the bank (20m) parent= previous=")
		close(release)
		synctest.Wait()
		expectCalls(t, f, "update L real-1", "tasks")

		tb.click(viewPrefix + viewAll)
		press(t, tb, "a")
		tb.answer(typed(entryAdd, "Read"))
		synctest.Wait()
		press(t, tb, "a")
		tb.answer(typed(entryAdd, "Read more tomorrow"))
		synctest.Wait()
		expectCalls(t, f, "add L Read parent= previous=", "tasks", "add L Read more parent= previous=", "tasks")
		if got := shownTask(t, tb, "real-2").Due; got != "" {
			t.Errorf("added in All without a date: due %q", got)
		}
		if got := shownTask(t, tb, "real-3").Due; got != addDays(today, 1) {
			t.Errorf("added with a date: due %q", got)
		}
	})
}

func TestKeysRemindersAdd(t *testing.T) {
	hidden := func(st *savedState) { st.HiddenLists, st.DefaultList = map[string]bool{"L2": true}, "L2" }
	keysTest(t, true, keysReminders, hidden, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		press(t, tb, "a")
		tb.answer(typed(entryAdd, "B. Call the bank"))
		got := shownTask(t, tb, "pending 1")
		if l, _ := locateTask(tb.sync.View().Lists, "", tb.sync.Resolve("pending 1")); l.ID != "L1" || got.Title != "Call the bank" || got.Priority != "B" {
			t.Errorf("a hidden default isn't used: %s %+v", l.ID, got)
		}
		tb.picker = &picker{}
		press(t, tb, "j", "d", "esc")
		press(t, tb, "a")
		tb.answer(typed(entryAdd, "Plan"))
		if l, _ := locateTask(tb.sync.View().Lists, "", tb.sync.Resolve("pending 2")); l == nil || l.ID != "L2" {
			t.Errorf("the default list isn't used: %+v", l)
		}
	})
}

func TestKeysDelete(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		press(t, tb, "j", "D")
		has(t, shownText(t, tb), "Delete? y deletes, other keys keep: Reply to the landlord", "D asks")
		tb.cols = 40
		has(t, shownText(t, tb), "Delete? y deletes, other keys keep: Rep…", "D asks in 40 columns")
		tb.cols = 80
		press(t, tb, "n")
		hasnt(t, shownText(t, tb), "Delete", "n answers")
		release := f.hold("delete")
		press(t, tb, "D", "y")
		close(release)
		hasnt(t, shownText(t, tb), "Reply to the landlord", "deleted at once")
		synctest.Wait()
		expectCalls(t, f, "delete L step1", "delete L reply", "tasks")
	})
}

func TestKeysSteps(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		press(t, tb, "j", "j")
		expectSelected(t, tb, "step1")
		ask := "render, ask steps: " + entryTitles[entrySteps] + " = "
		expectSent(t, tb.key("s"), ask)
		expectSent(t, tb.answer(typed(entrySteps, "Book (20m)")), ask)
		synctest.Wait()
		expectSent(t, tb.answer(typed(entrySteps, "")), ask)
		expectSent(t, tb.answer(typed(entrySteps, "(5m)")), "render, ask steps: A step needs a name. "+entryTitles[entrySteps]+" = (5m)")
		expectSent(t, tb.answer(typed(entrySteps, "Pay")), ask)
		expectSent(t, tb.answer(plugin.Input{ID: entrySteps}), "render")
		synctest.Wait()
		expectCalls(t, f,
			"add L Book (20m) parent=reply previous=step1",
			"tasks",
			"add L Pay parent=reply previous=real-1",
			"tasks")
		tb.click(viewPrefix + viewAll)
		has(t, shownText(t, tb), "Call", "the steps")
		m, _ := tb.current()
		if got := itemIDs(m.steps["reply"]); got != "step1,real-1,real-2" {
			t.Errorf("steps in order: %s", got)
		}
	})
}

func TestKeysLists(t *testing.T) {
	keysTest(t, true, keysReminders, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		press(t, tb, "l")
		has(t, shownText(t, tb), "✓ Work", "every list shown")
		press(t, tb, "j", "space")
		if v := tb.sync.View(); !v.Saved.HiddenLists["L2"] {
			t.Errorf("Work not hidden: %v", v.Saved.HiddenLists)
		}
		press(t, tb, "k", "space")
		text := shownText(t, tb)
		has(t, text, "At least one list stays shown.", "the last list")
		has(t, text, "○ Work", "Work hidden")
		tb.click(pickPrefix + "L2")
		if v := tb.sync.View(); v.Saved.HiddenLists["L2"] || tb.picker.at != 1 {
			t.Errorf("a click shows Work again: %v, at %d", v.Saved.HiddenLists, tb.picker.at)
		}
		press(t, tb, "space", "d")
		if v := tb.sync.View(); v.Saved.DefaultList != "L2" || v.Saved.HiddenLists["L2"] {
			t.Errorf("default %q, hidden %v", v.Saved.DefaultList, v.Saved.HiddenLists)
		}
		has(t, shownText(t, tb), "Work ★", "the default")
		expectSent(t, tb.key("x"), "render, unused x")
		press(t, tb, "esc")
		if tb.picker != nil {
			t.Error("Esc doesn't close the picker")
		}
		expectSent(t, tb.key("esc"), "render, unused esc")

		// Another sidecar hid Personal, and this one hasn't read that yet.
		if _, err := changeState(tb.sync.statePath, func(st *savedState) { st.HiddenLists = map[string]bool{"L1": true} }); err != nil {
			t.Fatal(err)
		}
		press(t, tb, "l", "j", "space")
		has(t, shownText(t, tb), "At least one list stays shown.", "the last list shown elsewhere")
		if got := readState(tb.sync.statePath).HiddenLists; got["L2"] || !got["L1"] {
			t.Errorf("hidden %v", got)
		}
	})
}

func TestKeysMove(t *testing.T) {
	state := func(st *savedState) { st.Proposals = map[string]string{"a1": "swam"} }
	keysTest(t, true, keysReminders, state, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		expectSelected(t, tb, "a1")
		press(t, tb, "m")
		has(t, shownText(t, tb), "› Personal  now here", "the task's own list")
		press(t, tb, "enter")
		if tb.picker != nil {
			t.Error("Enter on its own list doesn't close")
		}
		press(t, tb, "m", "j", "enter")
		synctest.Wait()
		expectCalls(t, f, "move L1 a1 L2", "tasks")
		expectSelected(t, tb, "moved-1")
		if got := tb.sync.View().Saved.Proposals; got["moved-1"] != "swam" {
			t.Errorf("the report doesn't follow: %v", got)
		}

		press(t, tb, "m")
		tb.click(pickPrefix + "L1")
		synctest.Wait()
		expectCalls(t, f, "move L2 moved-1 L1", "tasks")
	})
}

func TestKeysViewsAndHelp(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		for _, want := range []string{viewToday, viewAll, viewNow} {
			press(t, tb, "V")
			if tb.view != want {
				t.Errorf("view %q, want %q", tb.view, want)
			}
		}
		// A new view selects as at first: Now its Next task.
		tb.click(viewPrefix + viewAll)
		tb.click(rowPrefix + "swim")
		press(t, tb, "V")
		expectSelected(t, tb, "piano")
		tb.click(viewPrefix + viewToday)
		has(t, shownText(t, tb), "Coming up", "a click on Today")
		press(t, tb, "?")
		has(t, shownText(t, tb), "Keys", "? shows the keys")
		press(t, tb, "esc")
		hasnt(t, shownText(t, tb), "? closes", "Esc closes them")
		press(t, tb, "?", "?")
		hasnt(t, shownText(t, tb), "? closes", "? closes them")
		press(t, tb, "r")
		synctest.Wait()
		expectCalls(t, f, "tasks")
	})
}

func TestKeysAttention(t *testing.T) {
	state := func(st *savedState) { st.Proposals = map[string]string{"course": "signed up"} }
	keysTest(t, false, keysGoogle, state, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		has(t, shownText(t, tb), "An agent reports done: Sign up for a course: signed up", "the report")
		hasnt(t, shownText(t, tb), "Daily review due", "no review before a key")
		expectSent(t, tb.key("y"), "render, unused y")
		has(t, shownText(t, tb), "1 of 2", "the review after a key")
		if got := tb.sync.View().Saved.Prompted; got != today {
			t.Errorf("the review's prompt saved for %q", got)
		}
		press(t, tb, "]")
		has(t, shownText(t, tb), "Daily review due", "] shows the next")
		press(t, tb, "z")
		if got := tb.sync.View().Saved.Snoozed["review"]; got != today {
			t.Errorf("z hid the review until %q", got)
		}
		text := shownText(t, tb)
		hasnt(t, text, "Daily review due", "the hidden item")
		has(t, text, "An agent reports done", "the report stays")
		expectSent(t, tb.key("]"), "render, unused ]")
		press(t, tb, "enter")
		if tb.selected != "course" {
			t.Errorf("Enter selected %q", tb.selected)
		}
		tb.click(viewPrefix + viewAll)
		expectSent(t, tb.key("z"), "render, unused z")
	})
}

// fakeReviewer takes v, and settles a report as the review does.
type fakeReviewer struct{ open bool }

func (r *fakeReviewer) key(t *tab, m *dayModel, s screen, k string) bool {
	switch it, _, ok := t.shownAttention(m, s); {
	case k == "v":
		r.open = true
	case ok && it.proposal && (k == "y" || k == "n"):
		t.changeState(func(st *savedState) { delete(st.Proposals, it.id) })
		if k == "y" {
			t.complete(m, m.byID[it.id], true, true)
		}
	default:
		return false
	}
	return true
}

func (r *fakeReviewer) click(t *tab, m *dayModel, s screen, id string) bool {
	used := r.open && strings.HasPrefix(id, viewPrefix)
	r.open = r.open && !used
	return used
}

func (r *fakeReviewer) render(t *tab, m *dayModel, s screen) (plugin.Render, bool) {
	return plugin.Render{Rows: []plugin.Row{{{Text: "Review"}}}}, r.open
}

func TestKeysReviewer(t *testing.T) {
	state := func(st *savedState) { st.Proposals = map[string]string{"reply": ""} }
	keysTest(t, false, keysGoogle, state, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		r := &fakeReviewer{}
		tb.review = r
		release := f.hold("update")
		press(t, tb, "y")
		close(release)
		synctest.Wait()
		expectCalls(t, f, "update L reply", "update L step1", "tasks")
		if got := shownTask(t, tb, "reply"); got.Status != statusCompleted || got.Notes != dropNote {
			t.Errorf("dropped: %+v", got)
		}
		press(t, tb, "v")
		if got := screenText(tb.render()); got != "Review\n" {
			t.Errorf("the review's render: %q", got)
		}
		tb.click(viewPrefix + viewAll)
		if r.open || tb.view != viewNow {
			t.Errorf("the reviewer didn't take the click: open %v, view %q", r.open, tb.view)
		}

		done := 0
		press(t, tb, "d")
		tb.input.after = func() { done++ }
		tb.answer(typed(entryDate, "nope"))
		tb.answer(typed(entryDate, "today"))
		press(t, tb, "s")
		tb.input.after = func() { done++ }
		tb.answer(plugin.Input{ID: entrySteps})
		press(t, tb, "s")
		tb.input.after = func() { done++ }
		tb.answer(typed(entrySteps, "One"))
		tb.answer(plugin.Input{ID: entrySteps})
		if done != 2 {
			t.Errorf("after ran %d times, want 2", done)
		}
	})
}

func TestKeysUnused(t *testing.T) {
	keysTest(t, false, keysGoogle, nil, func(t *testing.T, f *fakeProvider, tb *tab, today string) {
		for _, k := range []string{"g", "space", "pgdown", ",", "esc", "enter", "m", "l", "L", "n", "-"} {
			expectSent(t, tb.key(k), "render, unused "+k)
		}
		// An input that another replaced gets no answer.
		press(t, tb, "d", "E")
		if got := tb.answer(typed(entryDate, "today")); got != nil {
			t.Errorf("answer to a replaced input: %s", sentKinds(got))
		}
		expectCalls(t, f)
	})
}

func TestKeysEmptyView(t *testing.T) {
	keysTest(t, false, func(string) []list { return []list{{ID: "L", Title: "To Do"}} }, nil,
		func(t *testing.T, f *fakeProvider, tb *tab, today string) {
			for _, k := range []string{"j", "k", "x", "D"} {
				expectSent(t, tb.key(k), "render, unused "+k)
			}
			press(t, tb, "a")
			tb.answer(typed(entryAdd, "First"))
			expectSelected(t, tb, tb.sync.Resolve("pending 1"))
		})
}

func TestKeysSignIn(t *testing.T) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), googleStateFile)
	synctest.Test(t, func(t *testing.T) {
		f := newFakeProvider(keysGoogle(time.Now().Format(dateLayout))...)
		release := f.hold("tasks")
		s := newSyncer(f, path)
		defer s.Close()
		tb := newTab(s, false)
		tb.cols = 60
		s.SetVisible(true)
		synctest.Wait()
		has(t, shownText(t, tb), "Loading tasks…", "before the first fetch")
		expectSent(t, tb.key("x"), "render, unused x")

		f.fail("tasks", fmt.Errorf("%w: not signed in", ErrSignIn))
		close(release)
		synctest.Wait()
		has(t, shownText(t, tb), "Sign-in needed · press L to sign in", "signed out")
		for _, k := range []string{"x", "a", "j", "?"} {
			expectSent(t, tb.key(k), "render, unused "+k)
		}
		hold := f.hold("login")
		press(t, tb, "L")
		synctest.Wait()
		has(t, shownText(t, tb), "Signing in through the browser…", "while signing in")
		close(hold)
		synctest.Wait()
		expectCalls(t, f, "tasks", "login", "tasks")
		has(t, shownText(t, tb), "Piano practice", "signed in")

		f.fail("tasks", fmt.Errorf("network down"))
		press(t, tb, "r")
		synctest.Wait()
		has(t, shownText(t, tb), "Fetching the tasks failed: network down", "another error")
	})
}
