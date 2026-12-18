package tasks

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// googleScreen is a Google Tasks screen with the review due and a streak of 4.
func googleScreen(view string) screen {
	return screen{view: view, reviewDue: true, saved: savedState{Review: reviewRecord{Last: "2026-11-20", Streak: 4}}}
}

// withNextSelected selects as the tab does at first: the Next task when the
// view has it, else the first row.
func withNextSelected(s screen, m *dayModel) screen {
	preferred := ""
	if next, _ := m.nextItem(); next != nil {
		preferred = next.task.ID
	}
	s.selected = followSelection(nil, s.rows(m), "", preferred)
	return s
}

func remindersLists() []list {
	open := func(id, title, priority, due string) task {
		return task{ID: id, Title: title, Priority: priority, Due: due, Status: statusOpen}
	}
	return []list{
		{ID: "L1", Title: "Personal", Tasks: []task{
			open("a1", "Swim", "A", "2026-11-21"),
			open("b1", "B. Old prefix", "", "2026-11-21"),
			open("c1", "Plan the trip (1h)", "C", ""),
			open("d1", "Renew the passport (3h)", "B", "2026-11-10"),
			{ID: "z1", Title: "Water the plants", Priority: "C", Status: statusCompleted, Completed: "2026-11-21"},
		}},
		{ID: "L2", Title: "Work", Tasks: []task{open("w1", "Ship it", "B", "2026-11-21")}},
	}
}

func remindersScreen(t *testing.T, view string) (screen, *dayModel) {
	lists := remindersLists()
	s := screen{reminders: true, view: view, lists: lists}
	return s, newDayModel(lists, modelToday(t), nil, false)
}

// sent is the render as the app gets it, through the protocol, with every row
// checked to fit.
func sent(t *testing.T, r plugin.Render, cols int) plugin.Render {
	t.Helper()
	line, err := plugin.Encode(r)
	if err != nil {
		t.Fatal(err)
	}
	got, err := plugin.NewReader(bytes.NewReader(line)).Read()
	if err != nil {
		t.Fatal(err)
	}
	out := got.(plugin.Render)
	if len(out.Rows) != len(r.Rows) || out.Pinned != r.Pinned || (out.Selected == nil) != (r.Selected == nil) {
		t.Errorf("%d columns: %d of %d rows, pinned %d of %d, selected %v of %v arrived",
			cols, len(out.Rows), len(r.Rows), out.Pinned, r.Pinned, out.Selected, r.Selected)
	}
	for _, row := range append(out.Rows, out.Footer) {
		if w := uiRow(row).Width(); w > cols {
			t.Errorf("%d columns in %d: %q", w, cols, uiRow(row))
		}
	}
	return out
}

// screenText is the rows, and the footer after a line.
func screenText(r plugin.Render) string {
	text := plainRows(r.Rows)
	if len(r.Footer) > 0 {
		text += "─── footer\n" + uiRow(r.Footer).String() + "\n"
	}
	return text
}

func drawnText(t *testing.T, s screen, m *dayModel, cols int) string {
	t.Helper()
	return screenText(sent(t, s.render(m, cols), cols))
}

// selectedText is the selected rows' text.
func selectedText(t *testing.T, r plugin.Render) string {
	t.Helper()
	if r.Selected == nil {
		t.Fatal("nothing selected")
	}
	return plainRows(r.Rows[r.Selected[0] : r.Selected[1]+1])
}

// boxesGolden compares the screen at 40 and 80 columns with
// testdata/boxes_<name>.<columns>.txt.
func boxesGolden(t *testing.T, name string, s screen, m *dayModel) {
	t.Helper()
	for _, cols := range []int{40, 80} {
		file := filepath.Join("testdata", fmt.Sprintf("boxes_%s.%d.txt", name, cols))
		got := drawnText(t, s, m, cols)
		if *updateGolden {
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("no %s: run go test ./internal/plugins/tasks -run '^%s$' -update, and check the file", file, t.Name())
		} else if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s:\n%s\nwant:\n%s", file, got, want)
		}
	}
}

func has(t *testing.T, text, part, what string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Errorf("%s: no %q in\n%s", what, part, text)
	}
}

func hasnt(t *testing.T, text, part, what string) {
	t.Helper()
	if strings.Contains(text, part) {
		t.Errorf("%s: %q in\n%s", what, part, text)
	}
}

func TestBoxesNowGolden(t *testing.T) {
	m := rowsModel(t, modelFixture())
	s := withNextSelected(googleScreen(viewNow), m)
	if s.selected != "piano" {
		t.Errorf("Now selects %q, want the Next task", s.selected)
	}
	boxesGolden(t, "now", s, m)
	r := sent(t, s.render(m, 80), 80)
	text := screenText(r)
	has(t, text, "Piano practice ↻", "recurring mark")
	has(t, text, "Daily review due · press v", "review prompt")
	has(t, text, "1 of 5 done", "progress counts done today")
	has(t, text, "z hide until tomorrow · ] next", "the review prompt's keys")
	has(t, uiRow(r.Footer).String(), "Piano practice:  x done  ? keys", "footer")
	hasnt(t, text, "A B C rate", "no list of every key")
	if r.Pinned != 2 {
		t.Errorf("%d pinned rows, want the header and a blank one", r.Pinned)
	}
	has(t, selectedText(t, r), "› ○ A Piano practice ↻", "the selected row in Today")
}

func TestBoxesNowSteps(t *testing.T) {
	lists := rowsFixture(t)
	for _, id := range []string{"piano", "reply", "report"} {
		fixtureTask(t, lists, id).Due = "2026-11-22"
	}
	m := rowsModel(t, lists)
	text := drawnText(t, withNextSelected(googleScreen(viewNow), m), m, 80)
	has(t, text, "│ A Run the build ", "Next is the first step, with its task's rating")
	has(t, text, "step of Build the club website · 11d past", "the step's task and its due day")
	has(t, text, "─ 40m ╮", "the step's estimate")
}

func TestBoxesNextInfo(t *testing.T) {
	lists := modelFixture()
	fixtureTask(t, lists, "piano").Due = ""
	fixtureTask(t, lists, "reply").Due = ""
	fixtureTask(t, lists, "report").Due = ""
	fixtureTask(t, lists, "site").Due = ""
	fixtureTask(t, lists, "swim").Title = "A. Swimming lessons (3h)"
	m := newDayModel(lists, modelToday(t), map[string]int{"swim": 2}, true)
	text := drawnText(t, googleScreen(viewNow), m, 80)
	has(t, text, "due Mon 23 · moved 2×", "a due day ahead, and the moves")
	has(t, text, "More than 2h: split it into steps", "too large")

	fixtureTask(t, lists, "swim").Due = ""
	m = rowsModel(t, lists)
	has(t, drawnText(t, googleScreen(viewNow), m, 80), "no date", "no due day")
}

func TestBoxesReportGolden(t *testing.T) {
	m := rowsModel(t, modelFixture())
	s := withNextSelected(googleScreen(viewNow), m)
	s.saved.Proposals = map[string]string{"reply": "replied"}
	boxesGolden(t, "report", s, m)
	text := drawnText(t, s, m, 80)
	has(t, text, "An agent reports done: Reply to the landlord: replied", "report shown first")
	has(t, text, "y mark done · n keep open · z hide until tomorrow · ] next", "y and n offered")
	has(t, text, "Enter go to task", "the reported task can be gone to")

	s.attention = 2
	has(t, drawnText(t, s, m, 80), "Write the report: 9d past. Split it into steps.", "the third item")
	has(t, drawnText(t, s, m, 80), "3 of 4", "its place")
	s.attention = 9
	has(t, drawnText(t, s, m, 80), "4 of 4", "an index past the end shows the last")
}

func TestBoxesTodayGolden(t *testing.T) {
	m := rowsModel(t, rowsFixture(t))
	s := googleScreen(viewToday)
	s.selected = "s1"
	boxesGolden(t, "today", s, m)
	r := sent(t, s.render(m, 80), 80)
	has(t, selectedText(t, r), "Run the build", "the step selected")
	has(t, uiRow(r.Footer).String(), "Run the build:  x done", "a step's footer")
}

func TestBoxesAllGolden(t *testing.T) {
	lists := rowsFixture(t)
	fixtureTask(t, lists, "reply").Title = "A. Reply to the landlord about the broken boiler and the heating bill zebra"
	m := rowsModel(t, lists)
	s := googleScreen(viewAll)
	s.selected = "piano"
	cut := sent(t, s.render(m, 40), 40)
	hasnt(t, screenText(cut), "zebra", "an unselected long name is cut")
	has(t, screenText(cut), "…", "the cut name ends with an ellipsis")
	if cut.Selected[0] != cut.Selected[1] {
		t.Errorf("a short name selected takes rows %v", cut.Selected)
	}
	has(t, screenText(cut), "─ 7 · over a day ╮", "A work over a day")

	s.selected = "reply"
	boxesGolden(t, "all_long", s, m)
	whole := sent(t, s.render(m, 40), 40)
	if whole.Selected[1] <= whole.Selected[0] {
		t.Errorf("the selected long name takes rows %v", whole.Selected)
	}
	has(t, selectedText(t, whole), "zebra", "the selected name is shown whole")
	for _, row := range whole.Rows[whole.Selected[0] : whole.Selected[1]+1] {
		if !rowCarries(row, rowPrefix+"reply") {
			t.Errorf("%q isn't a click on the task", uiRow(row))
		}
	}
	hasnt(t, screenText(whole), "Unrated", "no Unrated box without unrated tasks")
}

func rowCarries(row plugin.Row, id string) bool {
	for _, s := range row {
		if s.ID == id {
			return true
		}
	}
	return false
}

func TestBoxesHelpGolden(t *testing.T) {
	m := rowsModel(t, modelFixture())
	s := withNextSelected(googleScreen(viewNow), m)
	s.help, s.attention = true, 1
	boxesGolden(t, "help", s, m)
	r := sent(t, s.render(m, 80), 80)
	text := screenText(r)
	for _, part := range []string{
		"Task", "x      mark the task done", "s      split it into steps", "Warnings",
		"z      hide this warning until tomorrow", "Enter  go to the task it is about", "Views",
		"V      switch between Now, Today and All",
	} {
		has(t, text, part, "the key list in the Now view")
	}
	hasnt(t, text, "move it to another list", "no lists in Google Tasks")
	hasnt(t, text, "skip to the next task", "no review keys outside the review")
	if r.Selected == nil || r.Selected[0] != 2 || r.Selected[1] != 2 {
		t.Errorf("selected %v, want the key list's top", r.Selected)
	}
	if len(r.Footer) > 0 {
		t.Errorf("a footer under the key list: %q", uiRow(r.Footer))
	}

	s.view = viewAll
	hasnt(t, drawnText(t, s, m, 80), "Warnings", "no warning keys where no warning shows")
	s.selected = "gone"
	text = drawnText(t, s, m, 80)
	hasnt(t, text, "mark the task done", "no task keys without a task")
	has(t, text, "a      add a new task", "adding works without one")
}

func TestBoxesReminders(t *testing.T) {
	s, m := remindersScreen(t, viewAll)
	text := drawnText(t, s, m, 60)
	has(t, text, "C Plan the trip", "the rating shown as a letter")
	hasnt(t, text, "split", "no split warning")

	s.view = viewNow
	text = drawnText(t, s, m, 60)
	hasnt(t, text, "split", "no split warning in Now")
	hasnt(t, text, "steps", "no steps in Now")

	s.view, s.selected, s.help = viewAll, "b1", true
	text = drawnText(t, s, m, 60)
	hasnt(t, text, "split it into steps", "no steps in the keys")
	has(t, text, "move it to another list", "m in the keys")
	has(t, text, "choose the lists shown", "l in the keys")

	s.help, s.selected, s.view = false, "z1", viewNow
	r := sent(t, s.render(m, 60), 60)
	has(t, uiRow(r.Footer).String(), "x not done", "the footer offers it")
}

func TestBoxesListsGolden(t *testing.T) {
	s, m := remindersScreen(t, viewAll)
	s.picker = &picker{at: 1}
	s.saved.HiddenLists = map[string]bool{"L2": true}
	s.saved.DefaultList = "L1"
	boxesGolden(t, "lists", s, m)
	r := sent(t, s.render(m, 60), 60)
	text := screenText(r)
	has(t, text, "✓ Personal ★", "shown, and the default")
	has(t, text, "○ Work", "hidden")
	has(t, selectedText(t, r), "› ○ Work", "the picker's list selected")
	if len(r.Footer) > 0 {
		t.Errorf("a footer under the picker: %q", uiRow(r.Footer))
	}
	if !rowCarries(r.Rows[r.Selected[0]], pickPrefix+"L2") {
		t.Errorf("%q isn't a click on the list", uiRow(r.Rows[r.Selected[0]]))
	}

	s.saved.HiddenLists = nil
	s.saved.DefaultList = "L2"
	text = drawnText(t, s, m, 60)
	has(t, text, "✓ Work ★", "every list shown, Work the default")
	hasnt(t, text, "Personal ★", "one default")

	s.saved.HiddenLists = map[string]bool{"L2": true}
	hasnt(t, drawnText(t, s, m, 60), "Work ★", "a hidden default isn't marked")
}

func TestBoxesMoveGolden(t *testing.T) {
	s, m := remindersScreen(t, viewAll)
	s.selected = "a1"
	s.picker = &picker{move: "a1"}
	boxesGolden(t, "move", s, m)
	text := drawnText(t, s, m, 60)
	has(t, text, "Move to list · Swim", "the task in the title")
	has(t, text, "Personal  now here", "its list marked")
	has(t, text, "Enter move here · Esc cancel", "the keys")
}

func TestBoxesEmptyGolden(t *testing.T) {
	m := rowsModel(t, []list{{ID: "L", Title: "To Do"}})
	s := withNextSelected(googleScreen(viewNow), m)
	s.reviewDue = false
	boxesGolden(t, "empty", s, m)
	text := drawnText(t, s, m, 80)
	has(t, text, "No task for today and no A task.", "no Next")
	has(t, text, "Nothing planned for today.", "no Today")
	has(t, text, "0 of 0 done", "progress")
	hasnt(t, text, "Attention", "no Attention box without items")
	has(t, text, "─── footer\n? keys\n", "only the key list in the footer")

	s.view = viewToday
	has(t, drawnText(t, s, m, 80), "Nothing due in the next 7 days.", "no coming days")
	s.view = viewAll
	text = drawnText(t, s, m, 80)
	if strings.Count(text, "None.") != 3 || strings.Contains(text, "Unrated") {
		t.Errorf("All without tasks:\n%s", text)
	}

	loading := sent(t, s.render(nil, 40), 40)
	if got := screenText(loading); got != "Loading tasks…\n" {
		t.Errorf("before the first fetch: %q", got)
	}
}

func TestBoxesNotSetUpGolden(t *testing.T) {
	s := screen{problem: ErrNotSetUp, notice: "Google Tasks is not set up yet: no OAuth client is stored. Ask Claude Code to set it up."}
	boxesGolden(t, "not_set_up", s, nil)
	for _, cols := range []int{34, 47, 80} {
		r := sent(t, s.render(nil, cols), cols)
		text := strings.ReplaceAll(screenText(r), "\n", " ")
		has(t, text, "Google Tasks is not set up", "the tab names the missing setup")
		has(t, text, "set up the sidecar Tasks tab", "the tab names what to ask Claude Code")
		has(t, text, "the Reminders tab needs no setup", "the tab points to Reminders")
		has(t, text, "no OAuth client is stored", "the failed sign-in's error")
		if r.Pinned != 1 || len(r.Footer) > 0 || r.Selected != nil {
			t.Errorf("%d columns: pinned %d, footer %q, selected %v", cols, r.Pinned, uiRow(r.Footer), r.Selected)
		}
	}
	m := rowsModel(t, modelFixture())
	hasnt(t, drawnText(t, s, m, 80), "Piano", "no tasks while not set up")
	s.problem = errors.New("offline")
	s.notice = "Couldn't add Call the bank: offline"
	r := sent(t, s.render(m, 80), 80)
	has(t, screenText(r), "Piano", "another error leaves the tasks")
	if got := uiRow(r.Rows[1]).String(); got != s.notice || r.Pinned != 3 {
		t.Errorf("the notice %q, %d pinned rows", got, r.Pinned)
	}
	loading := sent(t, s.render(nil, 80), 80)
	if got := screenText(loading); got != s.notice+"\nLoading tasks…\n" || loading.Pinned != 1 {
		t.Errorf("the notice before the first fetch: %q, %d pinned rows", got, loading.Pinned)
	}
}

func TestBoxesSignInGolden(t *testing.T) {
	s := screen{problem: fmt.Errorf("%w: sign-in expired", ErrSignIn), notice: "Sign-in failed: access denied. Add your Google account under Test users."}
	boxesGolden(t, "sign_in", s, nil)
	text := strings.ReplaceAll(drawnText(t, s, nil, 34), "\n", " ")
	has(t, text, "Sign-in needed · press L", "the key to sign in")
	has(t, text, "every 7 days", "an ended sign-in names the 7-day limit")
	has(t, text, "Sign-in failed: access denied. Add your Google account", "the failure is shown whole, wrapped")

	s = screen{problem: ErrSignIn}
	hasnt(t, drawnText(t, s, nil, 80), "7 days", "no 7-day note before the first sign-in")
	s.reminders = true
	has(t, drawnText(t, s, nil, 80), "Access to Reminders needed · press L to allow it", "Reminders asks for access")
}

func TestBoxesClicks(t *testing.T) {
	m := rowsModel(t, modelFixture())
	s := withNextSelected(googleScreen(viewToday), m)
	r := sent(t, s.render(m, 80), 80)
	for _, want := range []struct{ text, id string }{{" Now ", "view:now"}, {" TODAY ", "view:today"}, {" All ", "view:all"}} {
		if got := spanID(t, r.Rows[0], want.text); got != want.id {
			t.Errorf("%q has the ID %q, want %q", want.text, got, want.id)
		}
	}
	has(t, uiRow(r.Rows[0]).String(), "Sat 21 · streak 4", "the day and the streak")
	if len(r.Rows[1]) > 0 {
		t.Errorf("no blank row under the header: %q", uiRow(r.Rows[1]))
	}

	s.view = viewNow
	r = sent(t, s.render(m, 80), 80)
	var next, attention int
	for _, row := range r.Rows {
		text := uiRow(row).String()
		switch {
		case strings.Contains(text, "A Piano practice ↻") && !strings.Contains(text, "○"):
			next++
			if !rowCarries(row, rowPrefix+"piano") {
				t.Errorf("Next %q isn't a click on its task", text)
			}
		case strings.Contains(text, "Daily review due"):
			attention++
			if rowCarries(row, rowPrefix+"") {
				t.Errorf("the review prompt %q is a click on a task", text)
			}
		}
	}
	if next != 1 || attention != 1 {
		t.Errorf("%d Next rows, %d review rows", next, attention)
	}
	s.attention = 1
	r = sent(t, s.render(m, 80), 80)
	for _, row := range r.Rows {
		if strings.Contains(uiRow(row).String(), "Reply to the landlord: 2d past") && !rowCarries(row, rowPrefix+"reply") {
			t.Errorf("a warning about a task isn't a click on it")
		}
	}
}

func spanID(t *testing.T, row plugin.Row, text string) string {
	t.Helper()
	for _, s := range row {
		if s.Text == text {
			return s.ID
		}
	}
	t.Fatalf("no %q in %q", text, uiRow(row))
	return ""
}

func TestBoxesFooter(t *testing.T) {
	lists := rowsFixture(t)
	fixtureTask(t, lists, "course").Due = "2026-11-21"
	m := rowsModel(t, lists)
	s := googleScreen(viewToday)
	for _, c := range []struct {
		selected string
		cols     int
		want     string
	}{
		{"reply", 80, "Reply to the landlord:  s split into steps  d new date  x done  ? keys"},
		{"report", 40, "t do today  d new date  x done  ? keys"},
		{"report", 30, "t do today  d new date  ? keys"},
		{"report", 10, "? keys"},
		{"course", 80, "Sign up for a course:  e estimate  x done  ? keys"},
		{"site", 80, "Build the club website:  t do today  d new date  x done  ? keys"},
		{"dentist", 80, "Go to the dentist:  x not done  ? keys"},
		{"new", 80, "? keys"},
		{"", 80, "? keys"},
	} {
		s.selected = c.selected
		if got := uiRow(sent(t, s.render(m, c.cols), c.cols).Footer).String(); got != c.want {
			t.Errorf("%s at %d columns: %q, want %q", c.selected, c.cols, got, c.want)
		}
	}
	s.selected = "reply"
	fixtureTask(t, lists, "reply").Title = "A. Reply to the landlord about the boiler (5h)"
	m = rowsModel(t, lists)
	if got := uiRow(s.render(m, 80).Footer).String(); !strings.HasPrefix(got, "Reply to the landlord a…:  s") {
		t.Errorf("a long name: %q", got)
	}
}

func TestBoxesRows(t *testing.T) {
	m := rowsModel(t, rowsFixture(t))
	for view, want := range map[string]string{
		viewNow:   "dentist,piano,reply,report,site,>s1,new",
		viewToday: "dentist,piano,reply,report,site,>s1,new,swim",
		viewAll:   "swim,piano,reply,report,site,>s1,>s2,photos,course,new,move,refund",
	} {
		if got := rowIDs(googleScreen(view).rows(m)); got != want {
			t.Errorf("%s: %s, want %s", view, got, want)
		}
	}
}

func TestBoxesAnyWidth(t *testing.T) {
	lists := rowsFixture(t)
	fixtureTask(t, lists, "reply").Title = "A. " + strings.Repeat("日本語", 30) + " (5h)"
	fixtureTask(t, lists, "piano").Title = "A. " + strings.Repeat("Piano", 30)
	m := rowsModel(t, lists)
	rem, rm := remindersScreen(t, viewNow)
	for cols := range 91 {
		for _, view := range []string{viewNow, viewToday, viewAll} {
			for _, selected := range []string{"", "reply", "piano", "s1"} {
				s := googleScreen(view)
				s.selected = selected
				sent(t, s.render(m, cols), cols)
				s.help = true
				sent(t, s.render(m, cols), cols)
			}
		}
		rem.picker = &picker{at: 1}
		sent(t, rem.render(rm, cols), cols)
		rem.picker = &picker{move: "a1"}
		sent(t, rem.render(rm, cols), cols)
		for _, s := range []screen{{problem: ErrNotSetUp, notice: "no client"}, {problem: ErrSignIn, reminders: true}} {
			sent(t, s.render(nil, cols), cols)
		}
	}
	// Below ui.BoxMin the boxes are headings with their rows under them.
	text := drawnText(t, googleScreen(viewNow), m, ui.BoxMin-1)
	hasnt(t, text, "╭", "no frames below BoxMin")
	has(t, text, "Next", "the box's title")
}
