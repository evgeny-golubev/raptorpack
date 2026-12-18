package tasks

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// modelFixture is a made-up list on 2026-11-21: Swim was completed once and is
// open again, and Piano practice was completed twice.
func modelFixture() []list {
	open := func(id, title, due string) task { return task{ID: id, Title: title, Due: due, Status: statusOpen} }
	completed := func(id, title, day string) task {
		return task{ID: id, Title: title, Due: day, Status: statusCompleted, Completed: day}
	}
	old := completed("old", "B. Old thing", "2026-11-21")
	old.Notes = "Dropped in review"
	dentist := completed("dentist", "A. Go to the dentist", "2026-11-21")
	dentist.Due = ""
	return []list{{ID: "L", Title: "To Do", Tasks: []task{
		open("swim", "A. Swim", "2026-11-23"),
		open("piano", "A. Piano practice", "2026-11-21"),
		open("reply", "A. Reply to the landlord", "2026-11-19"),
		open("report", "A. Write the report", "2026-11-12"),
		open("photos", "B. Sort the photos", "2026-12-10"),
		open("course", "B. Sign up for a course", ""),
		open("refund", "C. Ask for a refund", "2026-11-30"),
		open("site", "A. Build the club website", "2026-11-10"),
		open("move", "B. Plan the move", "2026-12-01"),
		completed("s0", "Swim", "2026-11-18"),
		completed("j1", "A. Piano practice (10m)", "2026-11-20"),
		completed("j2", "A. Piano practice", "2026-11-19"),
		dentist,
		old,
	}}}
}

// fixtureTask is the task with the ID in lists, to change it.
func fixtureTask(t *testing.T, lists []list, id string) *task {
	t.Helper()
	for i := range lists {
		for j := range lists[i].Tasks {
			if lists[i].Tasks[j].ID == id {
				return &lists[i].Tasks[j]
			}
		}
	}
	t.Fatalf("no task %s", id)
	return nil
}

func modelToday(t *testing.T) time.Time {
	return at(t, "2026-11-21", 15, 0)
}

func itemIDs(items []*item) string {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.task.ID
	}
	return strings.Join(ids, ",")
}

func attentionKeys(items []attentionItem) string {
	keys := make([]string, len(items))
	for i, it := range items {
		keys[i] = it.key
	}
	return strings.Join(keys, ",")
}

func TestDayModelFixture(t *testing.T) {
	m := newDayModel(modelFixture(), modelToday(t), nil, true)
	if !m.byID["swim"].recurring {
		t.Error("completed once and open again is recurring")
	}
	if !m.byID["piano"].recurring {
		t.Error("completed twice is recurring")
	}
	if m.byID["reply"].recurring {
		t.Error("a one-off task is recurring")
	}
	if got := itemIDs(m.done); got != "dentist" {
		t.Errorf("done today %q, want only dentist, without the dropped task", got)
	}
	today := m.todayItems()
	if got := itemIDs(today); got != "piano,reply,report,site" {
		t.Errorf("due by today %q", got)
	}
	if next, parent := m.nextItem(); next.task.ID != "piano" || parent != nil {
		t.Errorf("Next is %s, want the first A task due by today in the provider's order", next.task.ID)
	}
	if got := m.byID["report"].late; got != 9 {
		t.Errorf("report is %d days past due, want 9", got)
	}
	if got := m.load(today, todayLimit); got != 15+3*72 {
		t.Errorf("today load %d, want recurring 15m and one-off 72m each", got)
	}
	if got := m.load(m.aItems(), aLimit); got != 360 {
		t.Errorf("A load %d, want 360 without the recurring tasks", got)
	}
	if m.aOverDay() {
		t.Error("A work of exactly a day is over a day")
	}
	items := m.attention(true, nil, nil)
	if got := attentionKeys(items); got != "review,slip report,slip site" {
		t.Errorf("attention %q, want review and two slipping A tasks", got)
	}
	if items[0].text != "Daily review due · press v" {
		t.Errorf("review prompt %q", items[0].text)
	}
	if items[1].text != "Write the report: 9d past. Split it into steps." {
		t.Errorf("slip text %q", items[1].text)
	}
	if items[2].text != "Build the club website: 11d past. Split it into steps." {
		t.Errorf("slip text of a task to split %q", items[2].text)
	}
	snoozed := map[string]string{"review": "2026-11-21", "slip report": "2026-11-21", "slip site": "2026-11-20"}
	if got := attentionKeys(m.attention(false, snoozed, nil)); got != "slip site" {
		t.Errorf("attention with snoozes %q, want only the one snoozed on an earlier day", got)
	}
	if got := itemIDs(m.lateItems()); got != "reply,report,site" {
		t.Errorf("late tasks %q, want the one-off ones in the provider's order", got)
	}
	if got := strings.Join(m.reviewQueue(), ","); got != "reply,report,site" {
		t.Errorf("review queue %q", got)
	}
	if got := itemIDs(m.sortedItems(nil)); got != "swim,piano,reply,report,site,photos,course,move,refund" {
		t.Errorf("All %q, want A, B, C, each in the provider's order", got)
	}
	if minutes, unknown := m.timeLeft(today); minutes != 0 || unknown != 4 {
		t.Errorf("time left %d, %d unknown; want 0 and 4", minutes, unknown)
	}
}

func TestDayModelRecurring(t *testing.T) {
	lists := modelFixture()
	lists[0].Tasks = slices.DeleteFunc(lists[0].Tasks, func(t task) bool { return t.ID == "j1" || t.ID == "j2" })
	m := newDayModel(lists, modelToday(t), nil, true)
	if !m.byID["swim"].recurring {
		t.Error("Swim, completed once and open again, isn't recurring")
	}
	if m.byID["piano"].recurring {
		t.Error("Piano practice, never completed, is recurring")
	}

	lists = modelFixture()
	fixtureTask(t, lists, "photos").Recurring = true
	if !newDayModel(lists, modelToday(t), nil, true).byID["photos"].recurring {
		t.Error("a provider's recurring task isn't recurring")
	}

	lists = modelFixture()
	lists[0].Tasks = append(lists[0].Tasks,
		task{ID: "w1", Title: "Water the plants", Status: statusCompleted, Completed: "2026-11-21"},
		task{ID: "w0", Title: "C. Water the plants", Status: statusCompleted, Completed: "2026-11-14"},
		task{ID: "n1", Title: "Call mum", Status: statusCompleted, Completed: "2026-11-21"},
		task{ID: "x1", Title: "Tidy up", Notes: "Dropped in review", Status: statusCompleted, Completed: "2026-11-14"},
		task{ID: "x2", Title: "Tidy up", Status: statusCompleted, Completed: "2026-11-21"},
	)
	m = newDayModel(lists, modelToday(t), nil, true)
	if !m.byID["w1"].recurring {
		t.Error("a task done today and completed twice isn't recurring")
	}
	if m.byID["n1"].recurring || m.byID["x2"].recurring {
		t.Error("a task completed once, or once besides a dropped one, is recurring")
	}
}

func TestDayModelSteps(t *testing.T) {
	lists := modelFixture()
	tasks := lists[0].Tasks
	i := slices.IndexFunc(tasks, func(t task) bool { return t.ID == "move" })
	lists[0].Tasks = slices.Insert(tasks, i,
		task{ID: "s1", Title: "Run the build (40m)", Parent: "site", Status: statusOpen},
		task{ID: "s2", Title: "Fix login crash (2h)", Parent: "site", Status: statusOpen},
	)
	for _, id := range []string{"piano", "reply", "report"} {
		fixtureTask(t, lists, id).Due = "2026-11-22"
	}
	m := newDayModel(lists, modelToday(t), nil, true)
	next, parent := m.nextItem()
	if next.task.ID != "s1" || parent == nil || parent.task.ID != "site" {
		t.Errorf("Next is %s of %v, want the first open step s1 with its task", next.task.ID, parent)
	}
	if got := m.remaining(m.byID["site"]); got != 160 {
		t.Errorf("remaining %d, want 160 from the steps' estimates", got)
	}
	if m.tooLarge(m.byID["site"]) {
		t.Error("a task with steps is too large")
	}
	if m.slipping(m.byID["site"]) {
		t.Error("a task with steps slips")
	}
	if m.byID["s1"].stepOf != m.byID["site"] {
		t.Error("a step doesn't know its task")
	}
	if got := itemIDs(m.todayItems()); got != "site" {
		t.Errorf("due by today %q, want the task without its steps", got)
	}
	if minutes, unknown := m.timeLeft(m.todayItems()); minutes != 160 || unknown != 0 {
		t.Errorf("time left %d, %d unknown; want 160 and 0", minutes, unknown)
	}

	lists = []list{{ID: "L", Tasks: []task{
		{ID: "gone", Title: "Done task", Status: statusCompleted, Completed: "2026-11-20"},
		{ID: "a", Title: "Step of a done task", Parent: "gone", Status: statusOpen},
		{ID: "b", Title: "Step of a missing task", Parent: "elsewhere", Status: statusOpen},
		{ID: "c", Title: "Step of a step", Parent: "b", Status: statusOpen},
		{ID: "d", Title: "Done step", Parent: "b", Status: statusCompleted, Completed: "2026-11-21"},
		{ID: "e", Title: "Unestimated step", Parent: "f", Status: statusOpen},
		{ID: "f", Title: "Task (1h)", Status: statusOpen},
	}}}
	m = newDayModel(lists, modelToday(t), nil, true)
	if got := itemIDs(m.open); got != "b,c,f" {
		t.Errorf("open tasks %q: a step of a done task is left out, other steps without a task are tasks", got)
	}
	if m.byID["a"] == nil {
		t.Error("a step of a done task isn't found by its ID")
	}
	if len(m.done) != 0 {
		t.Errorf("a step done today is among the done tasks: %s", itemIDs(m.done))
	}
	if got := itemIDs(m.steps["f"]); got != "e" {
		t.Errorf("steps of f %q, want a step listed before its task", got)
	}
	if got := m.remaining(m.byID["f"]); got != 60 {
		t.Errorf("remaining %d, want the task's own 60 when no step has an estimate", got)
	}
}

func TestDayModelOverload(t *testing.T) {
	lists := modelFixture()
	fixtureTask(t, lists, "reply").Title = "A. Reply to the landlord (5h)"
	fixtureTask(t, lists, "report").Title = "A. Write the report (2h)"
	m := newDayModel(lists, modelToday(t), nil, true)
	items := m.attention(false, nil, nil)
	if got := attentionKeys(items); got != "slip report,slip site,today load,A load,split reply" {
		t.Errorf("attention %q, want overload and split by estimates", got)
	}
	want := []string{
		"Today holds 8h27 of work, more than 6h. Move some to a later day.",
		"A work totals 9h, more than one day (6h). Rate some B.",
		"Reply to the landlord: estimated 5h. Split it into steps of at most 2h.",
	}
	for i, text := range want {
		if items[2+i].text != text {
			t.Errorf("attention %d is %q, want %q", 2+i, items[2+i].text, text)
		}
	}
	if !m.aOverDay() {
		t.Error("9h of A work isn't over a day")
	}
	if minutes, unknown := m.timeLeft(m.todayItems()); minutes != 420 || unknown != 2 {
		t.Errorf("time left %d, %d unknown; want 420 and 2", minutes, unknown)
	}
}

func TestDayModelSplitWithoutEstimate(t *testing.T) {
	lists := modelFixture()
	fixtureTask(t, lists, "course").Due = "2026-11-14"
	m := newDayModel(lists, modelToday(t), nil, true)
	if got := attentionKeys(m.attention(false, nil, nil)); !strings.HasSuffix(got, ",split course") {
		t.Errorf("attention %q, want a B task 7 days past due without estimate to split", got)
	}
	items := m.attention(false, nil, nil)
	if text := items[len(items)-1].text; text != "Sign up for a course: 7d past, no estimate. Split it into steps of at most 2h." {
		t.Errorf("split text %q", text)
	}
	if got := splitReason(m.byID["course"]); got != "7d past, no estimate: split it into steps" {
		t.Errorf("split reason %q", got)
	}
	fixtureTask(t, lists, "course").Due = "2026-11-15"
	m = newDayModel(lists, modelToday(t), nil, true)
	if m.tooLarge(m.byID["course"]) {
		t.Error("6 days past due without estimate is too large")
	}
}

func TestDayModelActions(t *testing.T) {
	lists := modelFixture()
	fixtureTask(t, lists, "reply").Title = "A. Reply to the landlord (2h30)"
	fixtureTask(t, lists, "report").Title = "A. Write the report (2h)"
	m := newDayModel(lists, modelToday(t), nil, true)
	if !m.tooLarge(m.byID["reply"]) {
		t.Error("more than 2h isn't too large")
	}
	if m.tooLarge(m.byID["report"]) {
		t.Error("2h is too large")
	}
	if got := splitReason(m.byID["reply"]); got != "More than 2h: split it into steps" {
		t.Errorf("split reason %q", got)
	}
	keys := func(it *item) string {
		var s string
		for _, a := range m.actionsFor(it) {
			s += a.key
		}
		return s
	}
	for id, want := range map[string]string{
		"reply":   "sdx", // a large task: split, new date, done
		"report":  "tdx", // a late task: today, new date, done
		"course":  "ex",  // a task without estimate: estimate, done
		"piano":   "x",   // a recurring task due today: done
		"dentist": "x",   // done today: not done
	} {
		if got := keys(m.byID[id]); got != want {
			t.Errorf("keys for %s %q, want %q", id, got, want)
		}
	}
	if got := m.actionsFor(m.byID["dentist"])[0].label; got != "not done" {
		t.Errorf("a done task's action %q", got)
	}
}

func TestDayModelMoves(t *testing.T) {
	m := newDayModel(modelFixture(), modelToday(t), map[string]int{"swim": 3, "course": 3}, true)
	if m.slipping(m.byID["swim"]) {
		t.Error("a recurring task slips")
	}
	m = newDayModel(modelFixture(), modelToday(t), map[string]int{"reply": 3}, true)
	if items := m.attention(false, nil, nil); items[0].text != "Reply to the landlord: moved 3 times. Split it into steps or set a new date." {
		t.Errorf("a moved task with steps %q", items[0].text)
	}
	m = newDayModel(modelFixture(), modelToday(t), map[string]int{"piano": 2, "reply": 3}, false)
	items := m.attention(false, nil, nil)
	if got := attentionKeys(items); got != "slip reply,slip report,slip site" {
		t.Errorf("attention %q", got)
	}
	if items[0].text != "Reply to the landlord: moved 3 times. Set a new date." {
		t.Errorf("a moved task without steps %q", items[0].text)
	}
	if m.byID["reply"].moves != 3 {
		t.Errorf("moves %d", m.byID["reply"].moves)
	}
}

func TestDayModelWithoutSteps(t *testing.T) {
	today := modelToday(t)
	lists := []list{
		{ID: "L1", Title: "Personal", Tasks: []task{
			{ID: "a1", Title: "Swim", Priority: "A", Due: "2026-11-21", Status: statusOpen},
			{ID: "b1", Title: "B. Old prefix", Due: "2026-11-21", Status: statusOpen},
			{ID: "c1", Title: "Plan the trip (1h)", Priority: "C", Status: statusOpen},
			{ID: "d1", Title: "Renew the passport (3h)", Priority: "B", Due: "2026-11-10", Status: statusOpen},
			{ID: "e1", Title: "A. Prefix and field", Priority: "C", Status: statusOpen},
			{ID: "z1", Title: "Water the plants", Priority: "C", Status: statusCompleted, Completed: "2026-11-21"},
		}},
		{ID: "L2", Title: "Work", Tasks: []task{{ID: "w1", Title: "Ship it", Priority: "B", Due: "2026-11-21", Status: statusOpen}}},
	}
	m := newDayModel(lists, today, nil, false)
	if m.byID["a1"].rating != "A" {
		t.Error("the priority field isn't the rating")
	}
	if m.byID["b1"].rating != "B" {
		t.Error("a rating prefix from before doesn't count")
	}
	if m.byID["e1"].rating != "C" {
		t.Error("the priority field doesn't win over a prefix")
	}
	if m.byID["c1"].estimate != 60 {
		t.Error("the estimate isn't kept in the title")
	}
	if m.byID["w1"].listID != "L2" || m.byID["z1"].listID != "L1" {
		t.Error("an item doesn't know its list")
	}
	if m.tooLarge(m.byID["d1"]) {
		t.Error("a task is too large without steps")
	}
	items := m.attention(false, map[string]string{"slip a1": "2026-11-21"}, nil)
	for _, it := range items {
		if strings.HasPrefix(it.key, "split ") || strings.Contains(it.text, "step") {
			t.Errorf("an Attention item about steps: %q", it.text)
		}
	}
	if got := itemIDs(m.sortedItems(nil)); got != "a1,b1,d1,w1,c1,e1" {
		t.Errorf("All %q", got)
	}
	if got := m.badge(false, nil); got != "4" {
		t.Errorf("badge %q, want 4 without an alert", got)
	}
	if got := m.badge(false, map[string]string{"a1": ""}); got != "4!" {
		t.Errorf("badge %q, want 4! with a report", got)
	}
	if got := m.badge(false, map[string]string{"gone": ""}); got != "4" {
		t.Errorf("badge %q, want 4 with a report that Attention doesn't show", got)
	}
	if got := m.badge(true, nil); got != "4!" {
		t.Errorf("badge %q, want 4! with the review due", got)
	}
}

func TestDayModelReports(t *testing.T) {
	m := newDayModel(modelFixture(), modelToday(t), nil, true)
	proposals := map[string]string{"site": "", "report": "sent it", "gone": "elsewhere"}
	items := m.attention(true, nil, proposals)
	if got := attentionKeys(items); got != "done report,done site,review,slip report,slip site" {
		t.Errorf("attention %q, want reports first in the order of the tasks", got)
	}
	if items[0].text != "An agent reports done: Write the report: sent it" || !items[0].proposal {
		t.Errorf("report %+v", items[0])
	}
	if items[1].text != "An agent reports done: Build the club website." {
		t.Errorf("report without a note %q", items[1].text)
	}
	if items[2].proposal || items[3].proposal {
		t.Error("only reports are proposals")
	}
	if got := attentionKeys(m.attention(false, map[string]string{"done report": "2026-11-21"}, proposals)); got != "done site,slip report,slip site" {
		t.Errorf("attention with a snoozed report %q", got)
	}
	if got := m.badge(false, nil); got != "4!" {
		t.Errorf("badge %q, want 4! for the slipping tasks", got)
	}
}

func TestDayModelComingDays(t *testing.T) {
	lists := modelFixture()
	lists[0].Tasks = append(lists[0].Tasks,
		task{ID: "in7", Title: "C. In a week", Due: "2026-11-28", Status: statusOpen},
		task{ID: "in8", Title: "In eight days", Due: "2026-11-29", Status: statusOpen},
		task{ID: "tomorrow", Title: "B. Tomorrow", Due: "2026-11-22", Status: statusOpen},
	)
	m := newDayModel(lists, modelToday(t), nil, true)
	if got := itemIDs(m.comingItems()); got != "swim,tomorrow,in7" {
		t.Errorf("next 7 days %q", got)
	}
}

func TestDayModelNextWithoutToday(t *testing.T) {
	lists := []list{{ID: "L", Tasks: []task{
		{ID: "b", Title: "B. Later", Due: "2026-11-25", Status: statusOpen},
		{ID: "a", Title: "A. Someday", Status: statusOpen},
	}}}
	m := newDayModel(lists, modelToday(t), nil, true)
	if next, _ := m.nextItem(); next == nil || next.task.ID != "a" {
		t.Errorf("Next %v, want the first A task when nothing is due today", next)
	}
	lists[0].Tasks = lists[0].Tasks[:1]
	m = newDayModel(lists, modelToday(t), nil, true)
	if next, parent := m.nextItem(); next != nil || parent != nil {
		t.Errorf("Next %v, want none without a task for today or an A task", next)
	}
}

func TestReviewStreak(t *testing.T) {
	today := modelToday(t)
	cases := []struct {
		name         string
		before       reviewRecord
		after, shown int
	}{
		{"streak grows after yesterday", reviewRecord{"2026-11-20", 4}, 5, 4},
		{"streak restarts after a gap", reviewRecord{"2026-11-18", 4}, 1, 0},
		{"a second review today keeps it", reviewRecord{"2026-11-21", 4}, 4, 4},
		{"the first review", reviewRecord{}, 1, 0},
	}
	for _, c := range cases {
		if got := c.before.finished(today); got.Last != "2026-11-21" || got.Streak != c.after {
			t.Errorf("%s: %+v, want streak %d", c.name, got, c.after)
		}
		if got := c.before.streakToday(today); got != c.shown {
			t.Errorf("%s: shown as %d, want %d", c.name, got, c.shown)
		}
	}
	if got := (reviewRecord{"2026-11-19", 4}).streakToday(today); got != 0 {
		t.Errorf("streak shown as %d after a missed day, want 0", got)
	}
	if got := (reviewRecord{"2026-11-30", 1}).finished(at(t, "2026-12-01", 9, 0)); got.Streak != 2 {
		t.Errorf("streak across a month's end %d, want 2", got.Streak)
	}
}

func TestReviewDue(t *testing.T) {
	today := modelToday(t)
	noon := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC).Unix()
	yesterday := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).Unix()
	cases := []struct {
		name             string
		review           reviewRecord
		prompted, keyDay string
		lastPromptAt     int64
		want             bool
	}{
		{"no activity", reviewRecord{}, "", "", 0, false},
		{"a key in the tab today", reviewRecord{}, "", "2026-11-21", 0, true},
		{"a key yesterday", reviewRecord{}, "", "2026-11-20", 0, false},
		{"a prompt saved today", reviewRecord{}, "2026-11-21", "", 0, true},
		{"a prompt saved yesterday", reviewRecord{}, "2026-11-20", "", 0, false},
		{"a prompt to the agent today", reviewRecord{}, "", "", noon, true},
		{"a prompt to the agent yesterday", reviewRecord{}, "", "", yesterday, false},
		{"already reviewed", reviewRecord{"2026-11-21", 3}, "2026-11-21", "2026-11-21", noon, false},
		{"reviewed yesterday", reviewRecord{"2026-11-20", 3}, "", "2026-11-21", 0, true},
	}
	for _, c := range cases {
		if got := c.review.due(today, c.prompted, c.keyDay, c.lastPromptAt); got != c.want {
			t.Errorf("%s: due %v, want %v", c.name, got, c.want)
		}
	}

	// Just after midnight in Berlin, which is still yesterday in UTC.
	early := at(t, "2026-11-21", 0, 30)
	after := time.Date(2026, 11, 20, 23, 10, 0, 0, time.UTC).Unix()
	before := time.Date(2026, 11, 20, 22, 50, 0, 0, time.UTC).Unix()
	if !(reviewRecord{}).due(early, "", "", after) {
		t.Error("a prompt at 00:10 local time isn't today's")
	}
	if (reviewRecord{}).due(early, "", "", before) {
		t.Error("a prompt at 23:50 local time the day before is today's")
	}
}
