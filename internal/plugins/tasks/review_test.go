package tasks

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

// reviewLists are tasks on 2026-11-21, the day of modelToday. The review's
// queue is reply, report and site; gym is late but recurring.
func reviewLists() []list {
	open := func(id, title, due string) task { return task{ID: id, Title: title, Due: due, Status: statusOpen} }
	step := open("step1", "Call (10m)", "")
	step.Parent = "reply"
	gym := open("gym", "Gym", "2026-11-20")
	gym.Recurring = true
	return []list{{ID: "L", Title: "To Do", Tasks: []task{
		open("piano", "A. Piano practice (30m)", "2026-11-21"),
		open("reply", "A. Reply to the landlord", "2026-11-19"),
		step,
		open("report", "B. Write the report (1h)", "2026-11-18"),
		open("site", "C. Fix the site", "2026-11-14"),
		gym,
		open("swim", "A. Swim", "2026-11-23"),
		{ID: "done1", Title: "B. Water the plants", Due: "2026-11-21", Status: statusCompleted, Completed: "2026-11-21"},
	}}}
}

// reviewOverDay are reviewLists with 6h10m of A work.
func reviewOverDay() []list {
	lists := reviewLists()
	for i, x := range lists[0].Tasks {
		switch x.ID {
		case "piano":
			lists[0].Tasks[i].Title = "A. Piano practice (3h)"
		case "swim":
			lists[0].Tasks[i].Title = "A. Swim (3h)"
		}
	}
	return lists
}

// reviewTest is keysTest on the day of modelToday, with the review as the
// tab's reviewer.
func reviewTest(t *testing.T, reminders bool, lists func() []list, state func(*savedState),
	test func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview)) {
	keysTest(t, reminders, func(string) []list { return lists() }, state, func(t *testing.T, f *fakeProvider, tb *tab, _ string) {
		today := modelToday(t)
		tb.now = func() time.Time { return today }
		r := &dailyReview{}
		tb.review = r
		test(t, f, tb, r)
	})
}

// reviewGolden compares the tab at 40 and 80 columns with
// testdata/review_<name>.<columns>.txt.
func reviewGolden(t *testing.T, tb *tab, name string) {
	t.Helper()
	defer func(cols int) { tb.cols = cols }(tb.cols)
	for _, cols := range []int{40, 80} {
		tb.cols = cols
		file := filepath.Join("testdata", fmt.Sprintf("review_%s.%d.txt", name, cols))
		got := shownText(t, tb)
		compareGolden(t, file, got)
	}
}

func TestReviewSteps(t *testing.T) {
	state := func(st *savedState) { st.Review = reviewRecord{Last: "2026-11-20", Streak: 4} }
	reviewTest(t, false, reviewLists, state, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		press(t, tb, "v")
		reviewGolden(t, tb, "late")

		press(t, tb, "t")
		if got := shownTask(t, tb, "reply").Due; got != "2026-11-21" {
			t.Errorf("t planned reply for %q", got)
		}
		synctest.Wait()
		text := shownText(t, tb)
		has(t, text, "2 of 3", "t moves on")
		has(t, text, "Write the report", "the next late task")

		press(t, tb, "-")
		reviewGolden(t, tb, "drop")
		press(t, tb, "?", "esc")
		hasnt(t, shownText(t, tb), "Drop this task?", "? keeps the task")
		press(t, tb, "-", "n")
		text = shownText(t, tb)
		hasnt(t, text, "Drop this task?", "another key keeps the task")
		has(t, text, "2 of 3", "and stays on it")

		press(t, tb, "d")
		tb.answer(typed(entryDate, "soon"))
		has(t, shownText(t, tb), "2 of 3", "a wrong date stays")
		tb.answer(typed(entryDate, "+3"))
		if got := shownTask(t, tb, "report").Due; got != "2026-11-24" {
			t.Errorf("new date %q", got)
		}
		synctest.Wait()
		has(t, shownText(t, tb), "3 of 3", "a new date moves on")

		press(t, tb, "-", "y")
		if got := shownTask(t, tb, "site"); got.Status != statusCompleted || got.Notes != dropNote {
			t.Errorf("dropped: %+v", got)
		}
		synctest.Wait()
		reviewGolden(t, tb, "today")

		press(t, tb, "enter")
		if got := tb.sync.View().Saved.Review; got != (reviewRecord{Last: "2026-11-21", Streak: 5}) {
			t.Errorf("the review saved as %+v", got)
		}
		text = shownText(t, tb)
		hasnt(t, text, "Daily review", "finished")
		has(t, text, "streak 5", "the streak")
		if r.run != nil || tb.view != viewNow {
			t.Errorf("after the review: run %v, view %q", r.run, tb.view)
		}
		expectCalls(t, f, "update L reply", "tasks", "update L report", "tasks", "update L site", "tasks")
	})
}

func TestReviewOverDay(t *testing.T) {
	reviewTest(t, false, reviewOverDay, nil, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		press(t, tb, "v", "]", "]", "]")
		reviewGolden(t, tb, "limit")
		press(t, tb, "j")
		if r.run.selected != "reply" {
			t.Errorf("j selected %q", r.run.selected)
		}
		tb.click(rowPrefix + "swim")
		press(t, tb, "B")
		if got := shownTask(t, tb, "swim").Title; got != "B. Swim (3h)" {
			t.Errorf("rated B: %q", got)
		}
		text := shownText(t, tb)
		has(t, text, "Daily review · A work", "rating keeps the A stage")
		hasnt(t, text, "Swim", "the task rated B")
		if tb.view != viewNow {
			t.Errorf("j or the click changed the view to %q", tb.view)
		}
		press(t, tb, "enter")
		has(t, shownText(t, tb), "Daily review · today", "Enter goes on")
		press(t, tb, "esc")
		if got := tb.sync.View().Saved.Review; got != (reviewRecord{}) {
			t.Errorf("leaving saved %+v", got)
		}
	})
}

func TestReviewWithinDay(t *testing.T) {
	reviewTest(t, false, reviewLists, nil, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		press(t, tb, "v", "]", "]", "]")
		has(t, shownText(t, tb), "Daily review · today", "A work within a day skips the A stage")
	})
}

func TestReviewTaskKeys(t *testing.T) {
	reviewTest(t, false, reviewLists, nil, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		press(t, tb, "v")
		// Keys of the screen behind the review do nothing.
		press(t, tb, "V", "z", "enter", "j", "k", "y", "n")
		if v := tb.sync.View(); tb.view != viewNow || len(v.Saved.Snoozed) > 0 {
			t.Errorf("behind the review: view %q, snoozed %v", tb.view, v.Saved.Snoozed)
		}
		for _, k := range []string{"g", "pgdown", "m", "l"} {
			expectSent(t, tb.key(k), "render, unused "+k)
		}
		has(t, shownText(t, tb), "1 of 3", "nothing moved on")

		press(t, tb, "?")
		reviewGolden(t, tb, "help")
		press(t, tb, "esc")
		text := shownText(t, tb)
		hasnt(t, text, "? closes", "Esc closes the keys")
		has(t, text, "1 of 3", "and keeps the review")

		// Some keys change the task without deciding it.
		press(t, tb, "e")
		tb.answer(typed(entryEstimate, "1h"))
		press(t, tb, "E")
		tb.answer(typed(entryEdit, "A. Reply to the landlord (1h)"))
		press(t, tb, "a")
		tb.answer(typed(entryAdd, "Buy milk"))
		press(t, tb, "s")
		tb.answer(plugin.Input{ID: entrySteps})
		has(t, shownText(t, tb), "1 of 3", "estimate, edit, add and no steps")
		synctest.Wait()

		press(t, tb, "s")
		tb.answer(typed(entrySteps, "Pay (5m)"))
		has(t, shownText(t, tb), "1 of 3", "steps move on once they end")
		tb.answer(plugin.Input{ID: entrySteps})
		has(t, shownText(t, tb), "2 of 3", "steps move on")

		press(t, tb, "A")
		if got := shownTask(t, tb, "report").Title; got != "A. Write the report (1h)" {
			t.Errorf("rated A: %q", got)
		}
		has(t, shownText(t, tb), "3 of 3", "a rating moves on")
		press(t, tb, "x")
		if got := shownTask(t, tb, "site"); got.Status != statusCompleted || got.Notes != "" {
			t.Errorf("done: %+v", got)
		}
		has(t, shownText(t, tb), "Daily review · today", "done moves on")

		press(t, tb, "D", "y")
		if got := tb.sync.View().Saved.Review.Last; got != "" {
			t.Errorf("D and y finished the review: %q", got)
		}
	})
}

func TestReviewDelete(t *testing.T) {
	reviewTest(t, false, reviewLists, nil, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		press(t, tb, "v", "D")
		has(t, shownText(t, tb), "Delete? y deletes, other keys keep: Reply to the landlord", "D asks")
		press(t, tb, "y")
		text := shownText(t, tb)
		hasnt(t, text, "Reply to the landlord", "deleted")
		has(t, text, "2 of 3", "the next late task")
	})
}

func TestReviewLeave(t *testing.T) {
	reviewTest(t, false, reviewLists, nil, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		press(t, tb, "v", "t", "esc")
		expectSelected(t, tb, "piano")
		text := shownText(t, tb)
		hasnt(t, text, "Daily review ·", "Esc leaves")
		has(t, text, "NOW", "the Now view")
		if r.run != nil || tb.sync.View().Saved.Review.Last != "" {
			t.Errorf("after Esc: run %v, saved %+v", r.run, tb.sync.View().Saved.Review)
		}
		press(t, tb, "v")
		has(t, shownText(t, tb), "1 of 2", "v starts again without the task planned for today")

		press(t, tb, "-", "esc")
		if got := shownTask(t, tb, "report"); got.Status != statusOpen || r.run != nil {
			t.Errorf("Esc while asking to drop: %+v, run %v", got, r.run)
		}

		press(t, tb, "v")
		tb.click(viewPrefix + viewAll)
		if r.run != nil || tb.view != viewAll {
			t.Errorf("a view's click: run %v, view %q", r.run, tb.view)
		}

		press(t, tb, "v", "d", "esc")
		tb.answer(typed(entryDate, "+1"))
		if got := shownTask(t, tb, "report").Due; got != "2026-11-22" {
			t.Errorf("the date after leaving: %q", got)
		}
		if r.run != nil {
			t.Error("the date started the review again")
		}
		press(t, tb, "v")
		text = shownText(t, tb)
		has(t, text, "1 of 1", "a fresh queue")
		has(t, text, "Fix the site", "the one late task left")
		if got := tb.sync.View().Saved.Review.Last; got != "" {
			t.Errorf("leaving saved the review: %q", got)
		}
	})
}

func TestReviewOtherDevice(t *testing.T) {
	reviewTest(t, false, reviewLists, nil, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		press(t, tb, "v", "-")
		f.edit(func(lists []list) {
			for i, x := range lists[0].Tasks {
				switch x.ID {
				case "reply":
					lists[0].Tasks[i].Status, lists[0].Tasks[i].Completed = statusCompleted, "2026-11-21"
				case "site":
					lists[0].Tasks[i].Status, lists[0].Tasks[i].Completed = statusCompleted, "2026-11-20"
				}
			}
		})
		press(t, tb, "r")
		synctest.Wait()
		text := shownText(t, tb)
		has(t, text, "2 of 3", "the task done elsewhere is skipped")
		has(t, text, "Write the report", "the next one")
		hasnt(t, text, "Drop this task?", "the question was about the task done elsewhere")
		press(t, tb, "y")
		if got := shownTask(t, tb, "report"); got.Status != statusOpen {
			t.Errorf("y dropped the next task: %+v", got)
		}
		press(t, tb, "]")
		has(t, shownText(t, tb), "Daily review · today", "the later task done elsewhere is skipped too")
		synctest.Wait()
		expectCalls(t, f, "tasks")
	})
}

func TestReviewReports(t *testing.T) {
	state := func(st *savedState) { st.Proposals = map[string]string{"swim": "swam"} }
	reviewTest(t, false, reviewLists, state, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		has(t, shownText(t, tb), "An agent reports done: Swim: swam", "the report")
		press(t, tb, "n")
		if got := tb.sync.View().Saved.Proposals; len(got) > 0 {
			t.Errorf("n left %v", got)
		}
		if got := shownTask(t, tb, "swim"); got.Status != statusOpen {
			t.Errorf("n completed swim: %+v", got)
		}
		synctest.Wait()
		expectCalls(t, f)

		tb.changeState(func(st *savedState) { st.Proposals["report"] = "sent" })
		tb.render()
		press(t, tb, "y")
		if got := shownTask(t, tb, "report"); got.Status != statusCompleted || got.Notes != "" {
			t.Errorf("y: %+v", got)
		}
		synctest.Wait()
		expectCalls(t, f, "update L report", "tasks")
		if got := tb.sync.View().Saved.Proposals; len(got) > 0 {
			t.Errorf("y left %v", got)
		}

		has(t, shownText(t, tb), "Daily review due", "no report shown")
		expectSent(t, tb.key("y"), "render, unused y")
		tb.changeState(func(st *savedState) { st.Proposals["swim"] = "" })
		tb.click(viewPrefix + viewAll)
		expectSent(t, tb.key("y"), "render, unused y")
		tb.click(viewPrefix + viewNow)
		press(t, tb, "v", "y", "n", "esc")
		if got := tb.sync.View().Saved.Proposals; got["swim"] != "" || len(got) != 1 {
			t.Errorf("y or n in the review settled the report: %v", got)
		}
		expectCalls(t, f)
	})
}

func TestReviewReportNotCompleted(t *testing.T) {
	state := func(st *savedState) { st.Proposals = map[string]string{"swim": "swam"} }
	reviewTest(t, false, reviewLists, state, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		// y and n settle only the report that the tab showed last.
		has(t, shownText(t, tb), "An agent reports done: Swim: swam", "the report")
		tb.changeState(func(st *savedState) { st.Proposals["piano"] = "practised" })
		expectSent(t, tb.key("y"), "render, unused y")
		if got := shownTask(t, tb, "swim"); got.Status != statusOpen {
			t.Errorf("y completed swim after another report came: %+v", got)
		}
		has(t, shownText(t, tb), "An agent reports done: Piano practice: practised", "the new report")

		// y takes the report out before the completion is sent, so another
		// sidecar can't complete the task too, and a failed one doesn't put it
		// back, as it may have been done all the same.
		release := f.hold("update")
		f.fail("update", errors.New("offline"))
		press(t, tb, "y")
		if got := readState(tb.sync.statePath).Proposals; len(got) != 1 || got["swim"] != "swam" {
			t.Errorf("reports while the completion is sent: %v", got)
		}
		close(release)
		synctest.Wait()
		expectCalls(t, f, "update L piano", "tasks")
		if got := tb.sync.View().Saved.Proposals; len(got) != 1 || got["swim"] != "swam" {
			t.Errorf("a failed completion left %v", got)
		}
		if got := shownTask(t, tb, "piano"); got.Status != statusOpen {
			t.Errorf("piano after the failed completion: %+v", got)
		}
	})
}

func TestReviewReportReplaced(t *testing.T) {
	state := func(st *savedState) { st.Proposals = map[string]string{"swim": "swam"} }
	reviewTest(t, false, reviewLists, state, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		// A new report of the same task, which the tab read but didn't show.
		has(t, shownText(t, tb), "An agent reports done: Swim: swam", "the report")
		tb.changeState(func(st *savedState) { st.Proposals["swim"] = "swam twice" })
		expectSent(t, tb.key("y"), "render")
		if got := shownTask(t, tb, "swim"); got.Status != statusOpen {
			t.Errorf("y completed swim for a report not shown: %+v", got)
		}
		text := shownText(t, tb)
		has(t, text, "The agent's report changed: read it again.", "the notice")
		has(t, text, "An agent reports done: Swim: swam twice", "the new report")

		// One that only the state file has.
		if _, err := changeState(tb.sync.statePath, func(st *savedState) { st.Proposals["swim"] = "swam thrice" }); err != nil {
			t.Fatal(err)
		}
		press(t, tb, "n")
		if got := readState(tb.sync.statePath).Proposals["swim"]; got != "swam thrice" {
			t.Errorf("n on the report shown left %q, want the new one", got)
		}
		has(t, shownText(t, tb), "An agent reports done: Swim: swam thrice", "the newest report")
		press(t, tb, "n")
		if got := readState(tb.sync.statePath).Proposals; len(got) > 0 {
			t.Errorf("n left %v", got)
		}
		synctest.Wait()
		expectCalls(t, f)
	})
}

func TestReviewReminders(t *testing.T) {
	reviewTest(t, true, remindersLists, nil, func(t *testing.T, f *fakeProvider, tb *tab, r *dailyReview) {
		press(t, tb, "v")
		text := shownText(t, tb)
		has(t, text, "Renew the passport", "the late task")
		hasnt(t, text, "steps", "no steps in Reminders")
		expectSent(t, tb.key("s"), "render, unused s")
		press(t, tb, "m")
		has(t, shownText(t, tb), "Move to list · Renew the passport", "the picker")
		press(t, tb, "j", "enter")
		synctest.Wait()
		expectCalls(t, f, "move L1 d1 L2", "tasks")
		text = shownText(t, tb)
		has(t, text, "1 of 1", "the moved task stays")
		has(t, text, "Renew the passport", "under its new ID")
		press(t, tb, "x")
		synctest.Wait()
		expectCalls(t, f, "update L2 moved-1", "tasks")
		has(t, shownText(t, tb), "Daily review · today", "done moves on")
	})
}
