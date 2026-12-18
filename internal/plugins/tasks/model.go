package tasks

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// capacityMinutes of planned work fit in one day.
	capacityMinutes = 360
	// A one-off task without an estimate counts as capacityMinutes / todayLimit
	// in the day's load and capacityMinutes / aLimit in the A load, so without
	// any estimates the warnings start above 5 tasks today and 3 A tasks.
	todayLimit, aLimit = 5, 3
	// recurringMinutes count for a recurring task without an estimate.
	recurringMinutes = 15
	// A task estimated above splitMinutes is to be split into steps, and so is
	// one without estimate or steps splitDays past due.
	splitMinutes, splitDays = 120, 7
	// An A task slips slipDays past due, or after slipMoves due-day changes.
	slipDays, slipMoves = 3, 3
	// comingDays after today are the Coming up box's.
	comingDays = 7
	// dropNote is the note a task dropped in the review is completed with.
	dropNote = "Dropped in review"
)

var ratingRank = map[string]int{"A": 1, "B": 2, "C": 3}

// item is a task as the views show it: an open task, a step, or a task done
// today. Estimate 0 means none, and Late is the number of days past due.
type item struct {
	task      task
	listID    string
	order     int
	rating    string
	name      string
	estimate  int
	due       string
	recurring bool
	late      int
	moves     int
	done      bool
	stepOf    *item
}

// dayModel is the day's work from the shown lists.
type dayModel struct {
	today    string
	hasSteps bool               // the provider has steps
	open     []*item            // open top-level tasks, in the provider's order
	steps    map[string][]*item // a task's ID to its open steps, in order
	done     []*item            // top-level tasks completed today and not dropped
	byID     map[string]*item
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

// newDayModel builds the model; moves maps a task's ID to its due-day changes.
// A task is recurring when its normal title was completed twice, or once while
// a task with that title is open; dropped tasks don't count.
func newDayModel(lists []list, today time.Time, moves map[string]int, hasSteps bool) *dayModel {
	m := &dayModel{today: today.Format(dateLayout), hasSteps: hasSteps, steps: map[string][]*item{}, byID: map[string]*item{}}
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
			moves: moves[o.t.ID],
		}
		if it.due != "" && it.due < m.today {
			it.late = daysBetween(it.due, m.today)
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

// aItems are the open one-off A tasks.
func (m *dayModel) aItems() []*item {
	return m.sortedItems(func(it *item) bool { return it.rating == "A" && !it.recurring })
}

// lateItems are the one-off tasks past due: the daily review's first stage.
func (m *dayModel) lateItems() []*item {
	return m.sortedItems(func(it *item) bool { return it.late > 0 && !it.recurring })
}

// reviewQueue is the IDs of lateItems: a review keeps IDs, since the model is
// built again on every fetch, and skips those no longer in byID.
func (m *dayModel) reviewQueue() []string {
	var ids []string
	for _, it := range m.lateItems() {
		ids = append(ids, it.task.ID)
	}
	return ids
}

// nextItem is the one next action: the first of today's tasks, else the first
// A task, or that task's first open step with parent the task.
func (m *dayModel) nextItem() (next, parent *item) {
	var first *item
	if today := m.todayItems(); len(today) > 0 {
		first = today[0]
	} else if a := m.sortedItems(func(it *item) bool { return it.rating == "A" }); len(a) > 0 {
		first = a[0]
	}
	if first == nil {
		return nil, nil
	}
	if steps := m.steps[first.task.ID]; len(steps) > 0 {
		return steps[0], first
	}
	return first, nil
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

// load is the planned minutes in items, a task without an estimate counted as
// recurringMinutes when recurring and capacityMinutes / limit otherwise.
func (m *dayModel) load(items []*item, limit int) int {
	total := 0
	for _, it := range items {
		switch n := m.remaining(it); {
		case n > 0:
			total += n
		case it.recurring:
			total += recurringMinutes
		default:
			total += capacityMinutes / limit
		}
	}
	return total
}

// aOverDay is true when the A work is more than one day's.
func (m *dayModel) aOverDay() bool {
	return m.load(m.aItems(), aLimit) > capacityMinutes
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

// tooLarge is true for a one-off task without steps that is too large for a
// day: estimated above splitMinutes, or without estimate splitDays past due.
func (m *dayModel) tooLarge(it *item) bool {
	if !m.hasSteps || it.recurring || it.stepOf != nil || len(m.steps[it.task.ID]) > 0 {
		return false
	}
	if it.estimate > 0 {
		return it.estimate > splitMinutes
	}
	return it.late >= splitDays
}

// splitReason says why a tooLarge task is to be split.
func splitReason(it *item) string {
	if it.estimate > 0 {
		return "More than " + formatMinutes(splitMinutes) + ": split it into steps"
	}
	return strconv.Itoa(it.late) + "d past, no estimate: split it into steps"
}

// slipping is true for a one-off A task without steps that is slipDays past
// due or was moved slipMoves times. Adding steps clears it.
func (m *dayModel) slipping(it *item) bool {
	if it.rating != "A" || it.recurring || len(m.steps[it.task.ID]) > 0 {
		return false
	}
	return it.late >= slipDays || it.moves >= slipMoves
}

// taskAction is a key that suits a task, with its label.
type taskAction struct{ key, label string }

// actionsFor are the keys that suit a task, most useful first: at most two
// that fit its state, then done.
func (m *dayModel) actionsFor(it *item) []taskAction {
	if it.done {
		return []taskAction{{"x", "not done"}}
	}
	var out []taskAction
	switch {
	case m.tooLarge(it):
		out = append(out, taskAction{"s", "split into steps"}, taskAction{"d", "new date"})
	case it.late > 0 && it.stepOf == nil:
		out = append(out, taskAction{"t", "do today"}, taskAction{"d", "new date"})
	case m.remaining(it) == 0 && !it.recurring:
		out = append(out, taskAction{"e", "estimate"})
	}
	return append(out, taskAction{"x", "done"})
}

// attentionItem is a warning; key names it for snoozing, and id is the task
// it is about, or "". A proposal is an agent's report, to confirm or reject.
type attentionItem struct {
	key, text, id string
	proposal      bool
}

// attention is the Attention items, most important first: agents' reports,
// the review when due, slipping A tasks, too much work today or in A, and
// tasks to split. snoozed maps a key to the day it was hidden; proposals map a
// task's ID to the note of a report that it is done.
func (m *dayModel) attention(reviewDue bool, snoozed, proposals map[string]string) []attentionItem {
	var items []attentionItem
	add := func(key, text, id string, proposal bool) {
		if snoozed[key] != m.today {
			items = append(items, attentionItem{key, text, id, proposal})
		}
	}
	open := m.sortedItems(nil)
	for _, it := range open {
		if note, ok := proposals[it.task.ID]; ok {
			text := "An agent reports done: " + it.name + "."
			if note != "" {
				text = "An agent reports done: " + it.name + ": " + note
			}
			add("done "+it.task.ID, text, it.task.ID, true)
		}
	}
	if reviewDue {
		add("review", "Daily review due · press v", "", false)
	}
	for _, it := range open {
		if !m.slipping(it) {
			continue
		}
		why := fmt.Sprintf("moved %d times", it.moves)
		if it.late >= slipDays {
			why = fmt.Sprintf("%dd past", it.late)
		}
		ask := "Split it into steps or set a new date."
		switch {
		case !m.hasSteps:
			ask = "Set a new date."
		case m.tooLarge(it):
			ask = "Split it into steps."
		}
		add("slip "+it.task.ID, it.name+": "+why+". "+ask, it.task.ID, false)
	}
	if n := m.load(m.todayItems(), todayLimit); n > capacityMinutes {
		add("today load", "Today holds "+formatMinutes(n)+" of work, more than "+
			formatMinutes(capacityMinutes)+". Move some to a later day.", "", false)
	}
	if n := m.load(m.aItems(), aLimit); n > capacityMinutes {
		add("A load", "A work totals "+formatMinutes(n)+", more than one day ("+
			formatMinutes(capacityMinutes)+"). Rate some B.", "", false)
	}
	for _, it := range open {
		if !m.tooLarge(it) || m.slipping(it) {
			continue
		}
		why := fmt.Sprintf("%dd past, no estimate", it.late)
		if it.estimate > 0 {
			why = "estimated " + formatMinutes(it.estimate)
		}
		add("split "+it.task.ID, it.name+": "+why+". Split it into steps of at most "+formatMinutes(splitMinutes)+".", it.task.ID, false)
	}
	return items
}

// badge is the tab's badge: the number of tasks due by today, with "!" when
// the review is due, an agent reported an open top-level task done, or an A
// task slips, even when Attention hides it until tomorrow.
func (m *dayModel) badge(reviewDue bool, proposals map[string]string) string {
	alert := reviewDue
	for _, it := range m.open {
		_, reported := proposals[it.task.ID]
		alert = alert || reported || m.slipping(it)
	}
	s := strconv.Itoa(len(m.todayItems()))
	if alert {
		s += "!"
	}
	return s
}

// reviewRecord is the saved daily review: the last day and the streak.
type reviewRecord struct {
	Last   string `json:"last"`
	Streak int    `json:"streak"`
}

// finished is the record after a review today: the streak grows when the last
// review was yesterday, and starts again at 1 otherwise.
func (r reviewRecord) finished(today time.Time) reviewRecord {
	d := today.Format(dateLayout)
	if r.Last == d {
		return r
	}
	if r.Last == addDays(d, -1) {
		return reviewRecord{Last: d, Streak: r.Streak + 1}
	}
	return reviewRecord{Last: d, Streak: 1}
}

// streakToday is the streak as it stands today: 0 once a day passed without a
// review.
func (r reviewRecord) streakToday(today time.Time) int {
	d := today.Format(dateLayout)
	if r.Last == d || r.Last == addDays(d, -1) {
		return r.Streak
	}
	return 0
}

// due is true when today's review isn't done and the user was active today: a
// key in the tab (keyDay), a prompt to the agent (lastPromptAt, in seconds
// since 1970, or 0), or a prompt that a sidecar saw and saved (prompted).
func (r reviewRecord) due(today time.Time, prompted, keyDay string, lastPromptAt int64) bool {
	d := today.Format(dateLayout)
	if r.Last == d {
		return false
	}
	if prompted == d || keyDay == d {
		return true
	}
	return lastPromptAt != 0 && time.Unix(lastPromptAt, 0).In(today.Location()).Format(dateLayout) == d
}
