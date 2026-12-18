package tasks

import (
	"strings"
)

// commit acts on the text typed into an input, and gives the reason when it
// is refused. Steps ask for the next one until Esc.
func (t *tab) commit(m *dayModel, s screen, e *entry, typed string) string {
	text := strings.TrimSpace(typed)
	now := t.now()
	if e.kind == entryAdd {
		return t.add(m, s, text)
	}
	it := m.byID[t.sync.Resolve(e.id)]
	if it == nil {
		return ""
	}
	switch e.kind {
	case entryEdit:
		title, due := parseEntry(text, now)
		p := parseTitle(title)
		if p.name == "" {
			return "A task needs a name."
		}
		c := t.titleChange(p.rating, p.name, p.estimate)
		if due != "" {
			c.Due = &due
		}
		t.sync.Update(it.listID, it.task.ID, c)
	case entryDate:
		due, ok := parseDate(text, now)
		if !ok {
			return "Not a date: " + text + "."
		}
		t.sync.Update(it.listID, it.task.ID, change{Due: &due})
	case entryEstimate:
		minutes := parseEstimate(text)
		if text != "" && minutes == 0 {
			return "Not an estimate: " + text + "."
		}
		t.sync.Update(it.listID, it.task.ID, t.titleChange(it.rating, it.name, minutes))
	case entrySteps:
		if text != "" {
			title, due := parseEntry(text, now)
			if parseTitle(title).name == "" {
				return "A step needs a name."
			}
			previous := ""
			if steps := m.steps[it.task.ID]; len(steps) > 0 {
				previous = steps[len(steps)-1].task.ID
			}
			t.sync.Add(it.listID, task{Title: title, Due: due, Parent: it.task.ID}, previous)
			e.added = true
		}
		t.ask(e, "", "")
		return ""
	}
	if e.after != nil {
		e.after()
	}
	return ""
}

// add adds a typed task, due today unless a date was typed or the All view
// is shown, and selects it.
func (t *tab) add(m *dayModel, s screen, text string) string {
	if text == "" {
		return ""
	}
	title, due := parseEntry(text, t.now())
	p := parseTitle(title)
	if p.name == "" {
		return "A task needs a name."
	}
	listID := t.listForNew(m, s)
	if listID == "" {
		return ""
	}
	if due == "" && t.view != viewAll {
		due = m.today
	}
	nt := newTask(title, p, t.reminders)
	nt.Due = due
	t.selected = t.sync.Add(listID, nt, "")
	return ""
}

// listForNew is the default list while it is there and shown, else the
// selected task's list, else the first list shown.
func (t *tab) listForNew(m *dayModel, s screen) string {
	shown := shownLists(s.lists, s.saved, t.reminders)
	def := s.saved.DefaultList
	for _, l := range shown {
		if t.reminders && l.ID == def {
			return def
		}
	}
	if it := m.byID[t.selected]; it != nil {
		return it.listID
	}
	if len(shown) > 0 {
		return shown[0].ID
	}
	return ""
}

// titleChange sets a task's rating, name and estimate. Reminders keeps the
// rating in its priority field, so its title has none; "" clears it.
func (t *tab) titleChange(rating, name string, estimate int) change {
	if t.reminders {
		return change{Title: new(composeTitle("", name, estimate)), Priority: &rating}
	}
	return change{Title: new(composeTitle(rating, name, estimate))}
}

// complete marks a task done with its open steps, as not every provider
// does it. A dropped task gets dropNote in its notes, so it doesn't count as
// done. Settled is for a report that y took out already.
func (t *tab) complete(m *dayModel, it *item, drop, settled bool) {
	c := change{Status: new(statusCompleted)}
	if drop {
		notes := dropNote
		if it.task.Notes != "" {
			notes = it.task.Notes + "\n" + dropNote
		}
		c.Notes = &notes
	}
	if settled {
		t.sync.UpdateSettled(it.listID, it.task.ID, c)
	} else {
		t.sync.Update(it.listID, it.task.ID, c)
	}
	for _, step := range m.steps[it.task.ID] {
		t.sync.Update(step.listID, step.task.ID, change{Status: new(statusCompleted)})
	}
}

func (t *tab) reopen(it *item) {
	t.sync.Update(it.listID, it.task.ID, change{Status: new(statusOpen)})
}

// remove deletes a task after its steps, the completed ones too.
func (t *tab) remove(lists []list, it *item) {
	for _, l := range lists {
		for _, x := range l.Tasks {
			if l.ID == it.listID && x.Parent == it.task.ID {
				t.sync.Delete(l.ID, x.ID)
			}
		}
	}
	t.sync.Delete(it.listID, it.task.ID)
}

// pick acts on the picker's list at: moves the task there, makes it the
// default for new tasks, or shows or hides it.
func (t *tab) pick(m *dayModel, s screen, at int, makeDefault bool) {
	if at < 0 || at >= len(s.lists) {
		return
	}
	id := s.lists[at].ID
	t.picker.at = at
	switch {
	case t.picker.move != "":
		if it := m.byID[t.picker.move]; it != nil && it.listID != id {
			t.sync.Move(it.listID, it.task.ID, id)
		}
		t.picker = nil
	case makeDefault:
		// A new task has to land where it can be seen.
		t.changeState(func(st *savedState) {
			st.DefaultList = id
			delete(st.HiddenLists, id)
		})
	default:
		// Under the lock, as another sidecar may have hidden a list meanwhile.
		t.changeState(func(st *savedState) {
			if st.HiddenLists[id] {
				delete(st.HiddenLists, id)
				return
			}
			if len(shownLists(s.lists, *st, t.reminders)) <= 1 {
				t.notice = "At least one list stays shown."
				return
			}
			if st.HiddenLists == nil {
				st.HiddenLists = map[string]bool{}
			}
			st.HiddenLists[id] = true
		})
	}
}

func (t *tab) changeState(update func(*savedState)) {
	if err := t.sync.ChangeState(update); err != nil {
		t.notice = stateNotice(err)
	}
}
