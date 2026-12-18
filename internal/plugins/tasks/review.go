package tasks

import (
	"fmt"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// The daily review's stages: the late tasks one at a time, the A tasks when A
// work is more than a day, and today's list.
const (
	stageLate = iota
	stageLimit
	stageToday
)

// reviewShadowed are keys that the tab would use on the screen behind the
// review, so the review takes them even when they do nothing in it.
var reviewShadowed = map[string]bool{
	"V": true, "j": true, "down": true, "k": true, "up": true,
	"y": true, "n": true, "z": true, "]": true, "enter": true,
}

// dailyReview is the tab's reviewer: the daily review, and the y and n that
// confirm or reject an agent's report.
type dailyReview struct {
	run *reviewRun // nil while no review runs
}

// reviewRun is a review in progress.
type reviewRun struct {
	stage    int
	ids      []string  // the late tasks at the start, in order
	at       int       // the late task shown, in ids
	confirm  bool      // - asked whether to drop the late task shown
	selected string    // the selected row after the late tasks
	rows     []taskRow // the rows last shown after the late tasks
}

func (r *dailyReview) key(t *tab, m *dayModel, s screen, k string) bool {
	run := r.run
	switch {
	case k == "v":
		r.run = &reviewRun{ids: m.reviewQueue()}
		return true
	case run == nil:
		return settleReport(t, m, s, k)
	case k == "?" || k == "l" || k == "a" || k == "esc" && t.help:
		run.confirm = false
		return false
	case k == "esc":
		r.leave(t)
		return true
	}
	it := run.target(t, m)
	// A key the review refuses goes on to the tab, whose task keys act on the
	// selected task: the review's, not the one of the screen behind it.
	t.selected = ""
	if it != nil {
		t.selected = it.task.ID
	}
	var used bool
	if run.stage == stageLate {
		used = r.lateKey(t, m, s, it, k)
	} else {
		used = r.listKey(t, m, s, it, k)
	}
	return used || reviewShadowed[k]
}

// lateKey: - drops the task after y, ] skips it, and a task key that decides
// it moves on: at once, or for a new date or steps once they are saved.
func (r *dailyReview) lateKey(t *tab, m *dayModel, s screen, it *item, k string) bool {
	run := r.run
	if run.confirm {
		run.confirm = false
		if k == "y" {
			t.complete(m, it, true, false)
		}
		return true
	}
	switch {
	case k == "-":
		run.confirm = true
	case k == "]":
		run.next(run.at)
	case !t.taskKey(m, s, it, k):
		return false
	case k == "d" || k == "s":
		at := run.at
		t.input.after = func() { run.next(at) }
	case k == "x" || k == "t" || k == "A" || k == "B" || k == "C":
		run.next(run.at)
	}
	return true
}

// listKey: Enter goes on to today's list, and there finishes the review; the
// other keys act on the selected row.
func (r *dailyReview) listKey(t *tab, m *dayModel, s screen, it *item, k string) bool {
	run := r.run
	switch {
	case k == "enter" || k == "]":
		if run.stage == stageLimit {
			run.stage, run.selected, run.rows = stageToday, "", nil
		} else {
			r.finish(t)
		}
	case k == "j" || k == "down" || k == "k" || k == "up":
		if id, ok := stepRow(run.rows, run.selected, k); ok {
			run.selected = id
		}
	case it == nil:
		return false
	default:
		return t.taskKey(m, s, it, k)
	}
	return true
}

// next moves on from the late task at, unless the review already did.
func (run *reviewRun) next(at int) {
	if run.at == at {
		run.at++
		run.confirm = false
	}
}

// target is the task that keys act on: the late task shown, else the selected
// row. It skips the late tasks closed meanwhile, here or elsewhere, and after
// the last one goes on to the A tasks or today's list.
func (run *reviewRun) target(t *tab, m *dayModel) *item {
	for run.stage == stageLate {
		if run.at >= len(run.ids) {
			run.stage = stageToday
			if m.aOverDay() {
				run.stage = stageLimit
			}
			break
		}
		if it := m.byID[t.sync.Resolve(run.ids[run.at])]; it != nil && !it.done {
			return it
		}
		run.at++
		run.confirm = false
	}
	var rows []taskRow
	if run.stage == stageToday {
		rows = m.todayRows()
	} else {
		for _, it := range m.aItems() {
			rows = append(rows, taskRow{item: it})
		}
	}
	preferred := ""
	if open := openRows(rows); len(open) > 0 {
		preferred = open[0].item.task.ID
	}
	run.selected = followSelection(run.rows, rows, t.sync.Resolve(run.selected), preferred)
	run.rows = rows
	return m.byID[run.selected]
}

// finish saves today's review, which keeps the streak going.
func (r *dailyReview) finish(t *tab) {
	now := t.now()
	t.changeState(func(st *savedState) { st.Review = st.Review.finished(now) })
	r.leave(t)
}

func (r *dailyReview) leave(t *tab) {
	r.run = nil
	t.view, t.rows, t.selected = viewNow, nil, ""
}

// settleReport confirms with y, or rejects with n, the agent's report that the
// Now view showed last, and not one that came since, also for the same task.
// Either takes the report out first, so only one sidecar completes the task:
// a recurring reminder completes one more time with each completion. A failed
// completion doesn't put it back, as the completion may have been done anyway.
func settleReport(t *tab, m *dayModel, s screen, k string) bool {
	it, _, ok := t.shownAttention(m, s)
	if !ok || !it.proposal || it.key != t.report || k != "y" && k != "n" {
		return false
	}
	x := m.byID[it.id]
	confirm := k == "y" && x != nil && !x.done
	// Under the lock, as an agent may have replaced the report meanwhile.
	var note string
	var found bool
	err := t.sync.ChangeState(func(st *savedState) {
		note, found = st.Proposals[it.id]
		if found && note == t.shownNote {
			delete(st.Proposals, it.id)
		}
	})
	switch {
	case err != nil:
		t.notice = stateNotice(err)
	case !found:
		t.notice = "The agent's report is gone."
	case note != t.shownNote:
		t.notice = "The agent's report changed: read it again."
	case confirm:
		t.complete(m, x, false, true)
	}
	return true
}

// click: a view's name leaves the review for that view, and a row selects it.
// The tab takes the rest, such as a mark, which completes its task.
func (r *dailyReview) click(t *tab, m *dayModel, s screen, id string) bool {
	run := r.run
	if run == nil || s.picker != nil {
		return false
	}
	if strings.HasPrefix(id, viewPrefix) {
		r.leave(t)
		return false
	}
	x, ok := strings.CutPrefix(id, rowPrefix)
	if ok && slices.ContainsFunc(run.rows, func(row taskRow) bool { return row.item.task.ID == x }) {
		run.selected = x
	}
	return ok
}

// render draws the review's stage, but leaves the list picker and a sign-in to
// the tab.
func (r *dailyReview) render(t *tab, m *dayModel, s screen) (plugin.Render, bool) {
	run := r.run
	if run == nil || s.picker != nil || signInProblem(s.problem) {
		return plugin.Render{}, false
	}
	it := run.target(t, m)
	cols := t.cols
	head := s
	head.view = ""
	var notice []ui.Row
	if s.notice != "" {
		notice = []ui.Row{rowText(fitText(ui.Clean(s.notice), cols), warnStyle)}
	}
	p := &page{cols: cols, rows: slices.Concat([]ui.Row{head.header(m, cols)}, notice, []ui.Row{nil})}
	pinned := len(p.rows)
	n, _ := ui.BoxInner(cols, 0)
	if s.help {
		p.box(keysBox(run.keyGroups(m, s, it), n))
	}
	s.selected = run.selected
	switch run.stage {
	case stageLate:
		p.box(run.lateBox(m, it, n))
	case stageLimit:
		p.box(run.limitBox(m, s, n))
	default:
		p.box(run.todayBox(m, s, n))
	}
	var footer ui.Row
	if s.help {
		p.selected = &[2]int{pinned, pinned}
	} else {
		footer = rowText("Esc leave review · ? keys", dimStyle)
	}
	return protocolRender(p.rows, pinned, p.selected, footer, cols), true
}

func reviewBox(title, right string) ui.Box {
	return ui.Box{Title: "Daily review · " + title, Ink: ui.Ink{Colour: plugin.InkAccent}, Right: rowText(right, dimStyle)}
}

// lateBox is the late task shown, with the keys that suit it, or the question
// whether to drop it.
func (run *reviewRun) lateBox(m *dayModel, it *item, n int) (ui.Box, lines) {
	box := reviewBox("past due", fmt.Sprintf("%d of %d", run.at+1, len(run.ids)))
	var l lines
	mark := ratingMark(it.rating)
	for _, line := range ui.Wrap(ui.Clean(it.name), max(1, n-mark.Width()), boldStyle) {
		l.add(slices.Concat(mark, line))
		mark = rowText("  ", ui.Style{})
	}
	info := fmt.Sprintf("Due %s · %dd past", dayText(it.due, true), it.late)
	if it.moves > 0 {
		info += fmt.Sprintf(" · moved %d×", it.moves)
	}
	l.add(rowText(fitText(info, n), ui.Style{}))
	estimate := "no estimate"
	if est := m.remaining(it); est > 0 {
		estimate = "estimate " + formatMinutes(est)
	}
	if m.hasSteps {
		steps := "No steps"
		switch c := len(m.steps[it.task.ID]); {
		case c == 1:
			steps = "1 open step"
		case c > 1:
			steps = fmt.Sprintf("%d open steps", c)
		}
		estimate = steps + " · " + estimate
	}
	l.add(rowText(fitText(estimate, n), dimStyle))
	if m.tooLarge(it) {
		l.add(rowText(fitText(splitReason(it), n), warnStyle))
	}
	l.add(nil)
	if run.confirm {
		l.add(ui.Wrap(`Drop this task? It is completed with the note "`+dropNote+`". y drops it; any other key keeps it.`, n, warnStyle)...)
		return box, l
	}
	for _, a := range m.actionsFor(it) {
		l.add(ui.Row{ui.Text(a.key, boldStyle), ui.Text("  "+a.label, ui.Style{})})
	}
	l.add(hintRows([]string{"- drop", "] skip", "? more choices"}, n)...)
	return box, l
}

func (run *reviewRun) limitBox(m *dayModel, s screen, n int) (ui.Box, lines) {
	box := reviewBox("A work", formatMinutes(m.load(m.aItems(), aLimit))+" of "+formatMinutes(capacityMinutes))
	var l lines
	l.add(ui.Wrap("A work is more than one day. Rate some tasks B or C.", n, dimStyle)...)
	s.tasks(&l, m, run.rows, n)
	l.add(hintRows([]string{"B rate B", "C rate C", "Enter continue"}, n)...)
	return box, l
}

func (run *reviewRun) todayBox(m *dayModel, s screen, n int) (ui.Box, lines) {
	items := m.todayItems()
	load := m.load(items, todayLimit)
	box := reviewBox("today", formatMinutes(load)+" of "+formatMinutes(capacityMinutes))
	var l lines
	if load > capacityMinutes {
		l.add(ui.Wrap("More than a day of work. Move some to a later day (d).", n, warnStyle)...)
	}
	if _, unknown := m.timeLeft(items); unknown > 0 {
		l.add(ui.Wrap(fmt.Sprintf("%d without an estimate: e sets one.", unknown), n, dimStyle)...)
	}
	s.tasks(&l, m, run.rows, n)
	if len(items) == 0 {
		l.add(ui.Wrap("Nothing planned for today.", n, dimStyle)...)
	}
	l.add(hintRows([]string{"Enter finish"}, n)...)
	return box, l
}

// keyGroups are the keys that work in the review's stage; it is the task they
// act on.
func (run *reviewRun) keyGroups(m *dayModel, s screen, it *item) []keyGroup {
	task := taskKeys(m, s.reminders, it)
	var groups []keyGroup
	if run.stage == stageLate {
		task = append(task, keyHelp{"-", "drop it: complete it with a note"})
		groups = []keyGroup{
			{"This task", task},
			{"Review", []keyHelp{{"]", "skip to the next task"}, {"Esc", "leave the review"}}},
		}
	} else {
		task = append(task, keyHelp{"a", "add a new task"})
		if len(run.rows) > 1 {
			task = append(task, keyHelp{"j k", "select another task"})
		}
		next := "finish the review"
		if run.stage == stageLimit {
			next = "go on to today's list"
		}
		groups = []keyGroup{
			{"Task", task},
			{"Review", []keyHelp{{"Enter", next}, {"Esc", "leave the review"}}},
		}
	}
	return append(groups, keyGroup{"Views", viewKeys(s.reminders)})
}
