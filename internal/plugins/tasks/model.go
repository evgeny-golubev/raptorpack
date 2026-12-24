package tasks

import (
	"sort"
	"strings"
	"time"
)

const (
	// comingDays after today are the Coming up box's.
	comingDays = 7
	// dropNote is the note that 2.0's review completed a dropped task with.
	dropNote = "Dropped in review"
)

var ratingRank = map[string]int{"A": 1, "B": 2, "C": 3}

// item is a task as the views show it: an open task, a step, or a task done
// today. Estimate 0 means none.
type item struct {
	task      task
	listID    string
	order     int
	rating    string
	name      string
	estimate  int
	due       string
	recurring bool
	done      bool
	stepOf    *item
}

// dayModel is the day's work from the shown lists.
type dayModel struct {
	today string
	open  []*item            // open top-level tasks, in the provider's order
	steps map[string][]*item // a task's ID to its open steps, in order
	done  []*item            // top-level tasks completed today and not dropped
	byID  map[string]*item
}

func dropped(t task) bool {
	return strings.Contains(t.Notes, dropNote)
}

// ratingOf is the priority field when set, else the title's prefix.
func ratingOf(t task, p title) string {
	if ratingRank[t.Priority] > 0 {
		return t.Priority
	}
	return p.rating
}

// newDayModel builds the model. A task is recurring when its normal title was
// completed twice, or once while a task with that title is open; dropped tasks
// don't count.
func newDayModel(lists []list, today time.Time) *dayModel {
	m := &dayModel{today: today.Format(dateLayout), steps: map[string][]*item{}, byID: map[string]*item{}}
	type openTask struct {
		t      task
		listID string
	}
	var open []openTask
	var completed []openTask
	completedIDs := map[string]bool{}
	for _, l := range lists {
		for _, t := range l.Tasks {
			if t.Status == statusCompleted {
				completed = append(completed, openTask{t, l.ID})
				completedIDs[t.ID] = true
			} else {
				open = append(open, openTask{t, l.ID})
			}
		}
	}

	count := map[string]int{}
	for _, c := range completed {
		if !dropped(c.t) {
			count[normalTitle(c.t.Title)]++
		}
	}
	isRecurring := func(t task, openToo bool) bool {
		n := count[normalTitle(t.Title)]
		return n >= 2 || (openToo && n == 1)
	}
	openTitles := map[string]bool{}
	for _, o := range open {
		openTitles[normalTitle(o.t.Title)] = true
	}

	items := make([]*item, 0, len(open))
	for i, o := range open {
		p := parseTitle(o.t.Title)
		it := &item{
			task: o.t, listID: o.listID, order: i + 1, rating: ratingOf(o.t, p), name: p.name,
			estimate: p.estimate, due: o.t.Due, recurring: o.t.Recurring || isRecurring(o.t, true),
		}
		items = append(items, it)
		m.byID[it.task.ID] = it
	}
	for _, it := range items {
		parent := m.byID[it.task.Parent]
		switch {
		case it.task.Parent != "" && parent != nil && parent.task.Parent == "":
			m.steps[parent.task.ID] = append(m.steps[parent.task.ID], it)
			it.stepOf = parent
		case it.task.Parent != "" && completedIDs[it.task.Parent]:
		default:
			m.open = append(m.open, it)
		}
	}
	for _, c := range completed {
		t := c.t
		if t.Completed != m.today || dropped(t) || t.Parent != "" {
			continue
		}
		p := parseTitle(t.Title)
		it := &item{
			task: t, listID: c.listID, rating: ratingOf(t, p), name: p.name, estimate: p.estimate, done: true,
			recurring: isRecurring(t, openTitles[normalTitle(t.Title)]),
		}
		m.done = append(m.done, it)
		if m.byID[t.ID] == nil {
			m.byID[t.ID] = it
		}
	}
	return m
}

// sortedItems are the open tasks that keep passes, or all with keep nil: A
// before B before C before unrated, then in the provider's order.
func (m *dayModel) sortedItems(keep func(*item) bool) []*item {
	var out []*item
	for _, it := range m.open {
		if keep == nil || keep(it) {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := ratingRank[out[i].rating], ratingRank[out[j].rating]
		if ri == 0 {
			ri = 4
		}
		if rj == 0 {
			rj = 4
		}
		if ri != rj {
			return ri < rj
		}
		return out[i].order < out[j].order
	})
	return out
}

// todayItems are the open tasks due today or earlier.
func (m *dayModel) todayItems() []*item {
	return m.sortedItems(func(it *item) bool { return it.due != "" && it.due <= m.today })
}

// comingItems are the open tasks due in the next comingDays, after today.
func (m *dayModel) comingItems() []*item {
	end := addDays(m.today, comingDays)
	return m.sortedItems(func(it *item) bool { return it.due > m.today && it.due <= end })
}

// remaining is the minutes of work left in a task: its open steps' estimates
// when any step has one, else its own estimate; 0 when unknown.
func (m *dayModel) remaining(it *item) int {
	total := 0
	for _, s := range m.steps[it.task.ID] {
		total += s.estimate
	}
	if total > 0 {
		return total
	}
	return it.estimate
}

// timeLeft is the estimated minutes left in items, and how many have none.
func (m *dayModel) timeLeft(items []*item) (minutes, unknown int) {
	for _, it := range items {
		if n := m.remaining(it); n > 0 {
			minutes += n
		} else {
			unknown++
		}
	}
	return minutes, unknown
}
