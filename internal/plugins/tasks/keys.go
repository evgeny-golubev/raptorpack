package tasks

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

// The kinds of input, each the ID of its ask_input.
const (
	entryAdd      = "add"
	entryEdit     = "edit"
	entryDate     = "date"
	entryEstimate = "estimate"
	entrySteps    = "steps"
)

var entryTitles = map[string]string{
	entryAdd:      "New task: A. Title (20m) fri",
	entryEdit:     "Edit: A. Title (20m), a date last moves it",
	entryDate:     "New date: mon, +3, 2026-12-01; empty clears",
	entryEstimate: "Estimate: 15m, 1h, 1h30; empty clears",
	entrySteps:    "Next step: Title (30m) · Esc finishes",
}

// entry is the open input.
type entry struct {
	kind  string // entryAdd and the others
	id    string // the task it is about; for steps, the task they belong to
	added bool   // a step was added
	// after runs once the input changed the task; for steps, when it ends
	// after a step was added. The daily review moves on with it.
	after func()
}

// reviewer is the daily review, which review.go adds. A tab without one
// leaves v, and y and n on a report, unused.
type reviewer interface {
	// key gets every key first, once the tasks are shown, and tells whether
	// it used it.
	key(t *tab, m *dayModel, s screen, k string) bool
	// click gets every click first in the same way.
	click(t *tab, m *dayModel, s screen, id string) bool
	// render draws the tab in place of the screen while it gives true.
	render(t *tab, m *dayModel, s screen) (plugin.Render, bool)
}

// tab is one task tab: what it shows besides the tasks, and what keys,
// clicks and answers to its inputs do. Each of key, click and answer gives
// the messages to send.
type tab struct {
	sync         *syncer
	reminders    bool
	now          func() time.Time
	cols         int
	lastPromptAt int64 // from the context, in seconds since 1970
	review       reviewer

	view      string
	selected  string
	attention int
	help      bool
	picker    *picker
	input     *entry
	asking    *plugin.AskInput // to send after the next render
	deleting  string           // the task that y deletes
	notice    string           // until the next key or click
	keyDay    string           // the day of the last key, for the review
	rows      []taskRow        // the selectable rows last shown
	report    string           // the key of the report that Attention showed last
	shownNote string           // and its note
}

func newTab(s *syncer, reminders bool) *tab {
	return &tab{sync: s, reminders: reminders, now: time.Now, view: viewNow}
}

// render is the tab's content now.
func (t *tab) render() plugin.Render {
	m, s := t.current()
	t.report, t.shownNote = "", ""
	if t.review != nil && m != nil {
		if r, ok := t.review.render(t, m, s); ok {
			return r
		}
	}
	if m != nil {
		if it, _, ok := t.shownAttention(m, s); ok && it.proposal {
			t.report, t.shownNote = it.key, s.saved.Proposals[it.id]
		}
	}
	return s.render(m, t.cols)
}

// current is the day's model, nil before the first fetch, and the screen.
// The selection follows the rows from the last time.
func (t *tab) current() (*dayModel, screen) {
	v := t.sync.View()
	now := t.now()
	if t.picker != nil {
		t.picker.move = t.sync.Resolve(t.picker.move)
	}
	s := screen{
		reminders: t.reminders, view: t.view, attention: t.attention, help: t.help, picker: t.picker,
		lists: v.Lists, saved: v.Saved, problem: v.Err,
		reviewDue: v.Saved.Review.due(now, v.Saved.Prompted, t.keyDay, t.lastPromptAt),
	}
	var loggingIn, fetchErr string
	if v.LoggingIn {
		loggingIn = "Signing in through the browser…"
		if t.reminders {
			loggingIn = "Asking macOS for access to Reminders…"
		}
	}
	if v.Err != nil && !signInProblem(v.Err) {
		fetchErr = "Fetching the tasks failed: " + errLine(v.Err)
	}
	s.notice = cmp.Or(t.notice, loggingIn, v.Notice, fetchErr)
	if v.Lists == nil {
		t.rows = nil
		return nil, s
	}

	m := newDayModel(shownLists(v.Lists, v.Saved, t.reminders), now, v.Saved.Moves, !t.reminders)
	preferred := ""
	if next, _ := m.nextItem(); next != nil && t.view == viewNow {
		preferred = next.task.ID
	}
	rows := s.rows(m)
	t.selected = followSelection(t.rows, rows, t.sync.Resolve(t.selected), preferred)
	t.rows, s.selected = rows, t.selected
	if it := m.byID[t.sync.Resolve(t.deleting)]; it != nil {
		s.notice = "Delete? y deletes, other keys keep: " + it.name
	}
	return m, s
}

// notePrompt saves that the review is due today, so that the other sidecars
// and a plugin started again offer it too.
func (t *tab) notePrompt() {
	v, now := t.sync.View(), t.now()
	day := now.Format(dateLayout)
	if v.Saved.Prompted != day && v.Saved.Review.due(now, v.Saved.Prompted, t.keyDay, t.lastPromptAt) {
		t.changeState(func(st *savedState) { st.Prompted = day })
	}
}

func signInProblem(err error) bool {
	return errors.Is(err, ErrSignIn) || errors.Is(err, ErrNotSetUp)
}

// shownLists leave out the lists hidden in the picker, which only Reminders has.
func shownLists(lists []list, saved savedState, reminders bool) []list {
	if !reminders {
		return lists
	}
	return slices.DeleteFunc(slices.Clone(lists), func(l list) bool { return saved.HiddenLists[l.ID] })
}

// newTask is a task to add with the title text. Reminders keeps the rating in
// its priority field.
func newTask(text string, p title, reminders bool) task {
	if reminders {
		return task{Title: composeTitle("", p.name, p.estimate), Priority: p.rating}
	}
	return task{Title: text}
}

// out is the render, and the input to open.
func (t *tab) out() []plugin.Message {
	out := []plugin.Message{t.render()}
	if t.asking != nil {
		out = append(out, *t.asking)
		t.asking = nil
	}
	return out
}

// ask opens an input; a reason says why the typed value was refused.
func (t *tab) ask(e *entry, value, reason string) {
	t.input = e
	title := entryTitles[e.kind]
	if reason != "" {
		title = reason + " " + title
	}
	t.asking = &plugin.AskInput{ID: e.kind, Title: title, Value: value}
}

func (t *tab) key(k string) []plugin.Message {
	t.notice = ""
	t.keyDay = t.now().Format(dateLayout)
	t.notePrompt()
	m, s := t.current()
	if !t.handleKey(m, s, k) {
		return []plugin.Message{t.render(), plugin.Unused{Key: k}}
	}
	return t.out()
}

func (t *tab) handleKey(m *dayModel, s screen, k string) bool {
	if t.deleting != "" {
		id := t.sync.Resolve(t.deleting)
		t.deleting = ""
		if k == "y" && m != nil && m.byID[id] != nil {
			t.remove(s.lists, m.byID[id])
		}
		return true
	}
	switch {
	case k == "r":
		t.sync.Refresh()
		return true
	case signInProblem(s.problem):
		if k == "L" {
			t.sync.Login()
		}
		return k == "L"
	case m == nil:
		return false
	case t.picker != nil:
		return t.pickerKey(m, s, k)
	case t.review != nil && t.review.key(t, m, s, k):
		return true
	}
	switch k {
	case "?":
		t.help = !t.help
		return true
	case "esc":
		used := t.help
		t.help = false
		return used
	case "l":
		if t.reminders {
			t.picker = &picker{}
		}
		return t.reminders
	case "V":
		t.view, t.rows = allViews[(slices.Index(allViews, t.view)+1)%len(allViews)], nil
		return true
	case "j", "down", "k", "up":
		id, ok := stepRow(s.rows(m), t.selected, k)
		if ok {
			t.selected = id
		}
		return ok
	case "a":
		t.ask(&entry{kind: entryAdd}, "", "")
		return true
	case "y", "n", "z", "]", "enter":
		return t.attentionKey(m, s, k)
	}
	it := m.byID[t.selected]
	return it != nil && t.taskKey(m, s, it, k)
}

// stepRow is the ID of the row after the selected one, or before it for k or
// up, kept within the rows; false when no row is selected.
func stepRow(rows []taskRow, selected, key string) (string, bool) {
	at := slices.IndexFunc(rows, func(r taskRow) bool { return r.item.task.ID == selected })
	if at < 0 {
		return "", false
	}
	step := 1
	if key == "k" || key == "up" {
		step = -1
	}
	return rows[clampIndex(at+step, len(rows))].item.task.ID, true
}

// shownAttention is the Attention item that the Now view shows.
func (t *tab) shownAttention(m *dayModel, s screen) (attentionItem, int, bool) {
	items := s.attentionItems(m)
	if t.view != viewNow || len(items) == 0 {
		return attentionItem{}, 0, false
	}
	return items[clampIndex(t.attention, len(items))], len(items), true
}

// attentionKey hides the shown item until tomorrow, shows the next one, or
// selects its task. The y and n of a report are the reviewer's.
func (t *tab) attentionKey(m *dayModel, s screen, k string) bool {
	it, count, ok := t.shownAttention(m, s)
	switch {
	case !ok:
		return false
	case k == "z":
		t.changeState(func(st *savedState) { st.Snoozed[it.key] = m.today })
	case k == "]" && count > 1:
		t.attention = (clampIndex(t.attention, count) + 1) % count
	case k == "enter" && it.id != "":
		t.selectTask(m, s, it.id)
	default:
		return false
	}
	return true
}

// selectTask selects a task, in the All view when the view lacks it: a report,
// or Next, can be about a task that the Now view doesn't list.
func (t *tab) selectTask(m *dayModel, s screen, id string) {
	t.selected = id
	if !slices.ContainsFunc(s.rows(m), func(r taskRow) bool { return r.item.task.ID == id }) {
		t.view = viewAll
	}
}

// taskKey acts on a task; a task done today only takes x. The review calls
// it for the task it shows.
func (t *tab) taskKey(m *dayModel, s screen, it *item, k string) bool {
	if it.done {
		if k == "x" {
			t.reopen(it)
		}
		return k == "x"
	}
	id := it.task.ID
	switch {
	case k == "x":
		t.complete(m, it, false, false)
	case k == "A" || k == "B" || k == "C":
		t.sync.Update(it.listID, id, t.titleChange(k, it.name, it.estimate))
	case k == "t":
		t.sync.Update(it.listID, id, change{Due: new(m.today)})
	case k == "d":
		t.ask(&entry{kind: entryDate, id: id}, "", "")
	case k == "e":
		t.ask(&entry{kind: entryEstimate, id: id}, "", "")
	case k == "E":
		t.ask(&entry{kind: entryEdit, id: id}, composeTitle(it.rating, it.name, it.estimate), "")
	case k == "D":
		t.deleting = id
	case k == "s" && !t.reminders:
		if it.stepOf != nil {
			id = it.stepOf.task.ID
		}
		t.ask(&entry{kind: entrySteps, id: id}, "", "")
	case k == "m" && t.reminders:
		t.picker = &picker{move: id, at: max(0, slices.IndexFunc(s.lists, func(l list) bool { return l.ID == it.listID }))}
	default:
		return false
	}
	return true
}

// pickerKey: j and k select a list. Choosing the lists shown, Space shows or
// hides it, d makes it the default, and Enter, l or Esc closes. Moving, Enter
// moves the task there and Esc cancels.
func (t *tab) pickerKey(m *dayModel, s screen, k string) bool {
	p := t.picker
	switch {
	case k == "esc" || p.move == "" && (k == "enter" || k == "l"):
		t.picker = nil
	case k == "j" || k == "down":
		p.at = max(0, min(len(s.lists)-1, p.at+1))
	case k == "k" || k == "up":
		p.at = max(0, p.at-1)
	case p.move == "" && (k == "space" || k == "d"), p.move != "" && k == "enter":
		t.pick(m, s, p.at, k == "d")
	default:
		return false
	}
	return true
}

func (t *tab) click(id string) []plugin.Message {
	t.notice, t.deleting = "", ""
	m, s := t.current()
	if m == nil || signInProblem(s.problem) || t.review != nil && t.review.click(t, m, s, id) {
		return t.out()
	}
	if v, ok := strings.CutPrefix(id, viewPrefix); ok && slices.Contains(allViews, v) {
		t.view, t.picker, t.rows = v, nil, nil
	} else if x, ok := strings.CutPrefix(id, rowPrefix); ok && m.byID[x] != nil {
		t.selectTask(m, s, x)
	} else if x, ok := strings.CutPrefix(id, markPrefix); ok && m.byID[x] != nil {
		if it := m.byID[x]; it.done {
			t.reopen(it)
		} else {
			t.complete(m, it, false, false)
		}
	} else if x, ok := strings.CutPrefix(id, pickPrefix); ok && t.picker != nil {
		t.pick(m, s, slices.IndexFunc(s.lists, func(l list) bool { return l.ID == x }), false)
	}
	return t.out()
}

// answer takes the text typed into the open input; an answer to an input
// that another replaced is dropped.
func (t *tab) answer(in plugin.Input) []plugin.Message {
	e := t.input
	if e == nil || in.ID != e.kind {
		return nil
	}
	t.input, t.notice = nil, ""
	m, s := t.current()
	switch {
	case in.Text == nil:
		if e.added && e.after != nil {
			e.after()
		}
	case m != nil:
		if reason := t.commit(m, s, e, *in.Text); reason != "" {
			t.ask(e, *in.Text, reason)
		}
	}
	return t.out()
}
