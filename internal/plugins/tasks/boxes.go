package tasks

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// The views.
const (
	viewNow   = "now"
	viewToday = "today"
	viewAll   = "all"
)

var allViews = []string{viewNow, viewToday, viewAll}

// clampIndex is i within the indexes of n things, n > 0.
func clampIndex(i, n int) int { return min(max(i, 0), n-1) }

// Click IDs: a view's name in the header, before the view, and a list in the
// picker, before the list's ID.
const (
	viewPrefix = "view:"
	pickPrefix = "pick:"
)

var (
	boldStyle = ui.Style{Bold: true}
	warnStyle = ui.Style{Colour: plugin.InkWarn}
)

// picker is the open list picker: the lists shown and the default one, or the
// list to move a task to.
type picker struct {
	move string // the ID of the task to move, or "" to choose the lists shown
	at   int    // the selected list in screen.lists, from 0
}

// screen is what the tab shows besides the day's model.
type screen struct {
	reminders bool   // lists to choose and move between, and access to allow instead of a sign-in
	view      string // viewNow, viewToday or viewAll
	selected  string // a task's ID
	attention int    // the Attention item shown, from 0
	help      bool
	picker    *picker
	lists     []list // every list, the hidden ones too
	saved     savedState
	reviewDue bool
	problem   error  // ErrSignIn or ErrNotSetUp take the place of the tasks; other errors don't
	notice    string // the last failed change or sign-in, pinned under the header or the problem
}

// render is the tab's content; m is nil until the first fetch.
func (s screen) render(m *dayModel, cols int) plugin.Render {
	if signInProblem(s.problem) {
		return s.problemRender(cols)
	}
	var notice []ui.Row
	if s.notice != "" {
		notice = []ui.Row{rowText(fitText(ui.Clean(s.notice), cols), warnStyle)}
	}
	if m == nil {
		return protocolRender(append(notice, rowText("Loading tasks…", dimStyle)), len(notice), nil, nil, cols)
	}
	p := &page{cols: cols, rows: slices.Concat([]ui.Row{s.header(m, cols)}, notice, []ui.Row{nil})}
	pinned := len(p.rows)
	n, _ := ui.BoxInner(cols, 0)
	if s.help {
		p.box(keysBox(s.keyGroups(m), n))
	}
	switch {
	case s.picker != nil:
		p.box(s.pickerBox(m, n))
	case s.view == viewToday:
		p.box(s.todayBox(m, n))
		p.box(s.comingBox(m, n))
	case s.view == viewAll:
		for _, rating := range []string{"A", "B", "C", ""} {
			if box, body := s.ratingBox(m, rating, n); box.Title != "" {
				p.box(box, body)
			}
		}
	default:
		p.box(s.nextBox(m, n))
		p.box(s.todayBox(m, n))
		if box, body := s.attentionBox(m, n); box.Title != "" {
			p.box(box, body)
		}
	}
	var footer ui.Row
	if s.help {
		p.selected = &[2]int{pinned, pinned}
	} else if s.picker == nil {
		footer = s.footer(m, cols)
	}
	return protocolRender(p.rows, pinned, p.selected, footer, cols)
}

// rows are the view's tasks that can be selected, from top to bottom.
func (s screen) rows(m *dayModel) []taskRow {
	switch s.view {
	case viewToday:
		return slices.Concat(m.todayRows(), m.comingRows())
	case viewAll:
		return m.allRows()
	}
	return m.todayRows()
}

// attentionItems are the Attention items, of which the Now view shows one.
func (s screen) attentionItems(m *dayModel) []attentionItem {
	return m.attention(s.reviewDue, s.saved.Snoozed, s.saved.Proposals)
}

// lines are a box's body, and the selected rows in it.
type lines struct {
	rows     []ui.Row
	selected *[2]int
}

func (l *lines) add(rows ...ui.Row) { l.rows = append(l.rows, rows...) }

func (l *lines) addSelected(rows ...ui.Row) {
	l.selected = &[2]int{len(l.rows), len(l.rows) + len(rows) - 1}
	l.add(rows...)
}

// tasks adds the rows, the selected one wrapped.
func (s screen) tasks(l *lines, m *dayModel, rows []taskRow, n int) {
	for _, r := range rows {
		selected := r.item.task.ID == s.selected
		drawn := m.rowLines(r, n, selected)
		if selected {
			l.addSelected(drawn...)
		} else {
			l.add(drawn...)
		}
	}
}

// page is a render's rows, the boxes with a blank row between them.
type page struct {
	cols     int
	rows     []ui.Row
	boxes    int
	selected *[2]int
}

// box adds a box whose body was drawn for the columns of ui.BoxInner.
func (p *page) box(b ui.Box, body lines) {
	if p.boxes > 0 {
		p.rows = append(p.rows, nil)
	}
	p.boxes++
	// The body's rows follow the box's top row one for one.
	top := len(p.rows)
	p.rows = append(p.rows, b.Rows(p.cols, func(int) []ui.Row { return body.rows })...)
	if at := body.selected; at != nil {
		p.selected = &[2]int{top + 1 + at[0], top + 1 + at[1]}
	}
}

func protocolRender(rows []ui.Row, pinned int, selected *[2]int, footer ui.Row, cols int) plugin.Render {
	out := plugin.Render{Pinned: pinned, Selected: selected}
	for _, r := range rows {
		out.Rows = append(out.Rows, plugin.RowOf(r.Clip(cols)))
	}
	if len(footer) > 0 {
		out.Footer = plugin.RowOf(footer.Clip(cols))
	}
	return out
}

// header has the views, each a click, and the day with the review's streak
// when they fit.
func (s screen) header(m *dayModel, cols int) ui.Row {
	var left ui.Row
	for _, v := range []struct{ id, name string }{{viewNow, "Now"}, {viewToday, "Today"}, {viewAll, "All"}} {
		label, style := v.name, dimStyle
		if v.id == s.view {
			label, style = strings.ToUpper(v.name), ui.Style{Colour: plugin.InkAccent, Bold: true}
		}
		left = append(left, rowText(" "+label+" ", style).WithID(viewPrefix+v.id)...)
	}
	today, _ := parseDay(m.today)
	right := rowText(fmt.Sprintf("%s · streak %d", dayText(m.today, false), s.saved.Review.streakToday(today)), dimStyle)
	if left.Width()+1+right.Width() > cols {
		return left
	}
	return slices.Concat(left.Pad(cols-right.Width()), right)
}

func (s screen) nextBox(m *dayModel, n int) (ui.Box, lines) {
	box := ui.Box{Title: "Next", Ink: ui.Ink{Colour: plugin.InkAdd}}
	var l lines
	it, parent := m.nextItem()
	if it == nil {
		l.add(ui.Wrap("No task for today and no A task.", n, dimStyle)...)
		return box, l
	}
	box.Right = rowText("no est", dimStyle)
	if est := m.remaining(it); est > 0 {
		box.Right = rowText(formatMinutes(est), dimStyle)
	}
	top := it
	if parent != nil {
		top = parent
	}

	name, style := ui.Clean(it.name), boldStyle
	if it.recurring {
		name, style = name+" ↻", ui.Style{Colour: plugin.InkAccent}
	}
	mark := ratingMark(top.rating)
	for _, line := range ui.Wrap(name, max(1, n-mark.Width()), style) {
		l.add(slices.Concat(mark, line))
		mark = rowText("  ", ui.Style{})
	}

	today, _ := parseDay(m.today)
	due, late := dueLabel(top.due, today)
	info := "no date"
	switch {
	case parent != nil:
		info = "step of " + ui.Clean(parent.name)
		if due != "" {
			info += " · " + due
		}
	case late:
		info = due
	case due != "":
		info = "due " + due
	}
	if top.moves > 0 {
		info += fmt.Sprintf(" · moved %d×", top.moves)
	}
	infoStyle := dimStyle
	if late && parent == nil {
		infoStyle = warnStyle
	}
	l.add(rowText(fitText(info, n), infoStyle))
	if m.tooLarge(it) {
		l.add(rowText(fitText(splitReason(it), n), warnStyle))
	}
	for i := range l.rows {
		l.rows[i] = l.rows[i].WithID(rowPrefix + it.task.ID)
	}
	return box, l
}

// ratingMark is the rating and a space, or two spaces without one.
func ratingMark(rating string) ui.Row {
	if style, ok := ratingStyles[rating]; ok {
		return ui.Row{ui.Text(rating, style), ui.Text(" ", ui.Style{})}
	}
	return rowText("  ", ui.Style{})
}

func (s screen) todayBox(m *dayModel, n int) (ui.Box, lines) {
	items := m.todayItems()
	done, total := len(m.done), len(m.done)+len(items)
	box := ui.Box{Title: "Today", Ink: ui.Ink{Colour: plugin.InkAccent}, Right: rowText(fmt.Sprintf("%d/%d", done, total), dimStyle)}
	var l lines
	l.add(m.progress(items, n))
	s.tasks(&l, m, m.todayRows(), n)
	if total == 0 {
		l.add(ui.Wrap("Nothing planned for today. a adds a task; t plans the selected one.", n, dimStyle)...)
	}
	return box, l
}

// progress is "N of M done", the time left and the tasks without an estimate,
// after a bar where it fits.
func (m *dayModel) progress(items []*item, n int) ui.Row {
	done, total := len(m.done), len(m.done)+len(items)
	left, unknown := m.timeLeft(items)
	text := fmt.Sprintf("%d of %d done", done, total)
	if left > 0 {
		text += " · " + formatMinutes(left) + " left"
	}
	if unknown > 0 {
		text += fmt.Sprintf(" · %d no est", unknown)
	}
	bar := n - ui.Width(text) - 1
	if bar < 6 {
		return rowText(fitText(text, n), ui.Style{})
	}
	fraction := 0.0
	if total > 0 {
		fraction = float64(done) / float64(total)
	}
	return slices.Concat(ui.Ink{Colour: plugin.InkAdd}.Gauge(fraction, bar, "█", "░"), rowText(" "+text, ui.Style{}))
}

// attentionBox is the Attention item shown, with its keys; no box without
// items.
func (s screen) attentionBox(m *dayModel, n int) (ui.Box, lines) {
	items := s.attentionItems(m)
	var l lines
	if len(items) == 0 {
		return ui.Box{}, l
	}
	at := clampIndex(s.attention, len(items))
	it := items[at]
	box := ui.Box{Title: "Attention", Ink: ui.Ink{Colour: plugin.InkWarn}, Right: rowText(fmt.Sprintf("%d of %d", at+1, len(items)), dimStyle)}
	for _, line := range ui.Wrap(it.text, n, ui.Style{}) {
		if it.id != "" {
			line = line.WithID(rowPrefix + it.id)
		}
		l.add(line)
	}
	var keys []string
	if it.proposal {
		keys = append(keys, "y mark done", "n keep open")
	}
	keys = append(keys, "z hide until tomorrow")
	if len(items) > 1 {
		keys = append(keys, "] next")
	}
	if it.id != "" {
		keys = append(keys, "Enter go to task")
	}
	l.add(hintRows(keys, n)...)
	return box, l
}

func (s screen) comingBox(m *dayModel, n int) (ui.Box, lines) {
	box := ui.Box{Title: "Coming up", Right: rowText(fmt.Sprintf("%d days", comingDays), dimStyle)}
	var l lines
	rows := m.comingRows()
	s.tasks(&l, m, rows, n)
	if len(rows) == 0 {
		l.add(ui.Wrap(fmt.Sprintf("Nothing due in the next %d days.", comingDays), n, dimStyle)...)
	}
	return box, l
}

// ratingBox has the open tasks with the rating, "" for none, and the count of
// rows. Without tasks there is no box for "", and "None." in the others.
func (s screen) ratingBox(m *dayModel, rating string, n int) (ui.Box, lines) {
	var l lines
	rows := rowsWhere(m.allRows(), func(it *item) bool { return it.rating == rating })
	if len(rows) == 0 && rating == "" {
		return ui.Box{}, l
	}
	box := ui.Box{Title: cmp.Or(rating, "Unrated")}
	right := strconv.Itoa(len(rows))
	if rating == "A" {
		box.Ink = ui.Ink{Colour: plugin.InkWarn}
		if m.aOverDay() {
			right += " · over a day"
		}
	}
	box.Right = rowText(right, dimStyle)
	s.tasks(&l, m, rows, n)
	if len(rows) == 0 {
		l.add(rowText("None.", dimStyle))
	}
	return box, l
}

// pickerBox has every list. Choosing the lists shown marks those shown with ✓
// and the default for new tasks with ★; moving marks the task's own list.
func (s screen) pickerBox(m *dayModel, n int) (ui.Box, lines) {
	p := s.picker
	box := ui.Box{Title: "Lists", Ink: ui.Ink{Colour: plugin.InkAccent}}
	current := ""
	if p.move != "" {
		box.Title = "Move to list"
		if it := m.byID[p.move]; it != nil {
			box.Title += " · " + ui.Clean(it.name)
			current = it.listID
		}
	}
	var l lines
	for i, li := range s.lists {
		mark := rowText("  ", ui.Style{})
		if i == p.at {
			mark = rowText("› ", ui.Style{Colour: plugin.InkAccent})
		}
		var note ui.Row
		switch {
		case p.move != "":
			if li.ID == current {
				note = rowText("  now here", dimStyle)
			}
		case s.saved.HiddenLists[li.ID]:
			mark = append(mark, ui.Text("○ ", dimStyle))
		default:
			mark = append(mark, ui.Text("✓ ", ui.Style{Colour: plugin.InkAdd}))
			if li.ID == s.saved.DefaultList {
				note = rowText(" ★", warnStyle)
			}
		}
		name := rowText(fitText(ui.Clean(li.Title), n-mark.Width()-note.Width()), ui.Style{})
		row := slices.Concat(mark, name, note).WithID(pickPrefix + li.ID)
		if i == p.at {
			l.addSelected(row)
		} else {
			l.add(row)
		}
	}
	l.add(nil)
	keys := []string{"Space show or hide", "d default for new tasks ★", "Esc done"}
	if p.move != "" {
		keys = []string{"Enter move here", "Esc cancel"}
	}
	l.add(hintRows(keys, n)...)
	return box, l
}

type keyHelp struct{ key, what string }

type keyGroup struct {
	title string
	keys  []keyHelp
}

// keyGroups are the keys that work on the screen shown.
func (s screen) keyGroups(m *dayModel) []keyGroup {
	task := append(taskKeys(m, s.reminders, m.byID[s.selected]), keyHelp{"a", "add a new task"})
	if len(s.rows(m)) > 1 {
		task = append(task, keyHelp{"j k", "select another task"})
	}
	groups := []keyGroup{{"Task", task}}

	if items := s.attentionItems(m); s.view == viewNow && len(items) > 0 {
		it := items[clampIndex(s.attention, len(items))]
		var keys []keyHelp
		if it.proposal {
			keys = append(keys, keyHelp{"y", "mark the reported task done"}, keyHelp{"n", "keep the reported task open"})
		}
		keys = append(keys, keyHelp{"z", "hide this warning until tomorrow"})
		if len(items) > 1 {
			keys = append(keys, keyHelp{"]", "show the next warning"})
		}
		if it.id != "" {
			keys = append(keys, keyHelp{"Enter", "go to the task it is about"})
		}
		groups = append(groups, keyGroup{"Warnings", keys})
	}

	views := append([]keyHelp{{"V", "switch between Now, Today and All"}, {"v", "start the daily review"}}, viewKeys(s.reminders)...)
	return append(groups, keyGroup{"Views", views})
}

// taskKeys are the keys that act on it, none for no task or one being added.
func taskKeys(m *dayModel, reminders bool, it *item) []keyHelp {
	if it == nil || it.task.Pending {
		return nil
	}
	keys := []keyHelp{
		{"x", "mark the task done"}, {"t", "plan it for today"}, {"d", "give it a new date"},
		{"e", "estimate how long it takes"}, {"E", "edit its title, rating, estimate or date"},
		{"D", "delete it, after y to confirm"}, {"A B C", "rate it A, B or C"},
	}
	if m.hasSteps {
		keys = append(keys, keyHelp{"s", "split it into steps"})
	}
	if reminders {
		keys = append(keys, keyHelp{"m", "move it to another list"})
	}
	return keys
}

// viewKeys end the Views group, in the review too.
func viewKeys(reminders bool) []keyHelp {
	var keys []keyHelp
	if reminders {
		keys = append(keys, keyHelp{"l", "choose the lists shown and the list for new tasks"})
	}
	return append(keys, keyHelp{"r", "fetch the tasks now"}, keyHelp{"?", "close this list"})
}

// keysBox draws key groups, each key with what it does.
func keysBox(groups []keyGroup, n int) (ui.Box, lines) {
	box := ui.Box{Title: "Keys", Right: rowText("? closes", dimStyle)}
	var l lines
	for i, g := range groups {
		if i > 0 {
			l.add(nil)
		}
		l.add(rowText(g.title, boldStyle))
		for _, k := range g.keys {
			key := ui.Row{ui.Text("  ", ui.Style{}), ui.Text(k.key, boldStyle), ui.Text(strings.Repeat(" ", max(1, 7-ui.Width(k.key))), ui.Style{})}
			for _, line := range ui.Wrap(k.what, max(1, n-9), ui.Style{}) {
				l.add(slices.Concat(key, line))
				key = rowText(strings.Repeat(" ", 9), ui.Style{})
			}
		}
	}
	return box, l
}

// hintRows are keys in dim rows of n columns, with " · " between them.
func hintRows(keys []string, n int) []ui.Row {
	var out []ui.Row
	line := ""
	for _, k := range keys {
		switch {
		case line == "":
			line = k
		case ui.Width(line+" · "+k) > n:
			out = append(out, rowText(line, dimStyle))
			line = k
		default:
			line += " · " + k
		}
	}
	if line != "" {
		out = append(out, rowText(line, dimStyle))
	}
	return out
}

// footerNameCols is the most a task's name takes in the footer.
const footerNameCols = 24

// footer is one row: the selected task's name and the keys that suit it, then
// the key that lists all keys. Where they don't fit the name goes first, then
// the last keys of the task.
func (s screen) footer(m *dayModel, cols int) ui.Row {
	space := ui.Text("  ", ui.Style{})
	all := rowText("? keys", dimStyle)
	it := m.byID[s.selected]
	if it == nil || it.task.Pending {
		return all
	}
	var keys []ui.Row
	for _, a := range m.actionsFor(it) {
		keys = append(keys, ui.Row{ui.Text(a.key, boldStyle), ui.Text(" "+a.label, dimStyle)})
	}
	joined := func() ui.Row {
		var out ui.Row
		for _, k := range keys {
			out = slices.Concat(out, k, ui.Row{space})
		}
		return append(out, all...)
	}
	for len(keys) > 0 && joined().Width() > cols {
		keys = keys[:len(keys)-1]
	}
	out := joined()
	if room := min(footerNameCols, cols-out.Width()-3); room >= 4 {
		name := rowText(fitText(ui.Clean(it.name), room)+":", ui.Style{})
		out = slices.Concat(name, ui.Row{space}, out)
	}
	return out
}

// problemRender says what the provider needs before it gives tasks.
func (s screen) problemRender(cols int) plugin.Render {
	var heading string
	var text []string
	switch {
	case errors.Is(s.problem, ErrNotSetUp):
		heading = "Google Tasks is not set up"
		text = []string{
			`Ask Claude Code: "set up the sidecar Tasks tab". It checks what is done and walks you through the rest, one step at a time.`,
			"Or follow the Google Tasks steps in docs/raptorpack/tasks.md.",
			"",
			"L signs in once the client is stored · r checks again · the Reminders tab needs no setup",
		}
	case s.reminders:
		heading = "Access to Reminders needed · press L to allow it"
	default:
		heading = "Sign-in needed · press L to sign in"
		if errors.Is(s.problem, errSignInExpired) {
			text = []string{"Google ended the last sign-in. While the app is in Testing, this happens every 7 days."}
		}
	}
	rows := []ui.Row{rowText(heading, warnStyle)}
	for _, paragraph := range text {
		if paragraph == "" {
			rows = append(rows, nil)
		} else {
			rows = append(rows, ui.Wrap(paragraph, cols, dimStyle)...)
		}
	}
	if s.notice != "" {
		if len(text) > 0 {
			rows = append(rows, nil)
		}
		rows = append(rows, ui.Wrap(s.notice, cols, warnStyle)...)
	}
	return protocolRender(rows, 1, nil, nil, cols)
}
