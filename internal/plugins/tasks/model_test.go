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

// found is the model's item with the ID.
func found(t *testing.T, m *dayModel, id string) *item {
	t.Helper()
	all := slices.Concat(m.open, m.done)
	for _, steps := range m.steps {
		all = append(all, steps...)
	}
	for _, it := range all {
		if it.task.ID == id {
			return it
		}
	}
	t.Fatalf("no item %s", id)
	return nil
}

func TestDayModelFixture(t *testing.T) {
	m := newDayModel(modelFixture(), modelToday(t))
	if !found(t, m, "swim").recurring {
		t.Error("completed once and open again is recurring")
	}
	if !found(t, m, "piano").recurring {
		t.Error("completed twice is recurring")
	}
	if found(t, m, "reply").recurring {
		t.Error("a one-off task is recurring")
	}
	if got := itemIDs(m.done); got != "dentist" {
		t.Errorf("done today %q, want only dentist, without the dropped task", got)
	}
	today := m.todayItems()
	if got := itemIDs(today); got != "piano,reply,report,site" {
		t.Errorf("due by today %q", got)
	}
	if got := itemIDs(m.sortedItems(func(*item) bool { return true })); got != "swim,piano,reply,report,site,photos,course,move,refund" {
		t.Errorf("All %q, want A, B, C, each in the provider's order", got)
	}
	if minutes, unknown := m.timeLeft(today); minutes != 0 || unknown != 4 {
		t.Errorf("time left %d, %d unknown; want 0 and 4", minutes, unknown)
	}
}

func TestDayModelRecurring(t *testing.T) {
	lists := modelFixture()
	lists[0].Tasks = slices.DeleteFunc(lists[0].Tasks, func(t task) bool { return t.ID == "j1" || t.ID == "j2" })
	m := newDayModel(lists, modelToday(t))
	if !found(t, m, "swim").recurring {
		t.Error("Swim, completed once and open again, isn't recurring")
	}
	if found(t, m, "piano").recurring {
		t.Error("Piano practice, never completed, is recurring")
	}

	lists = modelFixture()
	fixtureTask(t, lists, "photos").Recurring = true
	if !found(t, newDayModel(lists, modelToday(t)), "photos").recurring {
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
	m = newDayModel(lists, modelToday(t))
	if !found(t, m, "w1").recurring {
		t.Error("a task done today and completed twice isn't recurring")
	}
	if found(t, m, "n1").recurring || found(t, m, "x2").recurring {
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
	m := newDayModel(lists, modelToday(t))
	if got := m.remaining(found(t, m, "site")); got != 160 {
		t.Errorf("remaining %d, want 160 from the steps' estimates", got)
	}
	if found(t, m, "s1").stepOf != found(t, m, "site") {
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
	m = newDayModel(lists, modelToday(t))
	if got := itemIDs(m.open); got != "b,c,f" {
		t.Errorf("open tasks %q: a step of a done task is left out, other steps without a task are tasks", got)
	}
	if len(m.done) != 0 {
		t.Errorf("a step done today is among the done tasks: %s", itemIDs(m.done))
	}
	if got := itemIDs(m.steps["f"]); got != "e" {
		t.Errorf("steps of f %q, want a step listed before its task", got)
	}
	if got := m.remaining(found(t, m, "f")); got != 60 {
		t.Errorf("remaining %d, want the task's own 60 when no step has an estimate", got)
	}
}

func TestDayModelPriorities(t *testing.T) {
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
	m := newDayModel(lists, modelToday(t))
	if found(t, m, "a1").rating != "A" {
		t.Error("the priority field isn't the rating")
	}
	if found(t, m, "b1").rating != "B" {
		t.Error("a rating prefix from before doesn't count")
	}
	if found(t, m, "e1").rating != "C" {
		t.Error("the priority field doesn't win over a prefix")
	}
	if found(t, m, "c1").estimate != 60 {
		t.Error("the estimate isn't kept in the title")
	}
	if found(t, m, "w1").listID != "L2" || found(t, m, "z1").listID != "L1" {
		t.Error("an item doesn't know its list")
	}
	if got := itemIDs(m.sortedItems(func(*item) bool { return true })); got != "a1,b1,d1,w1,c1,e1" {
		t.Errorf("All %q", got)
	}
}

func TestDayModelComingDays(t *testing.T) {
	lists := modelFixture()
	lists[0].Tasks = append(lists[0].Tasks,
		task{ID: "in7", Title: "C. In a week", Due: "2026-11-28", Status: statusOpen},
		task{ID: "in8", Title: "In eight days", Due: "2026-11-29", Status: statusOpen},
		task{ID: "tomorrow", Title: "B. Tomorrow", Due: "2026-11-22", Status: statusOpen},
	)
	m := newDayModel(lists, modelToday(t))
	if got := itemIDs(m.comingItems()); got != "swim,tomorrow,in7" {
		t.Errorf("next 7 days %q", got)
	}
}
