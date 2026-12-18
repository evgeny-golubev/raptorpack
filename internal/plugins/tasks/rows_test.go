package tasks

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

var updateGolden = flag.Bool("update", false, "write the golden files anew")

// rowsFixture is modelFixture with estimates, two steps of the club website,
// and a task added today that is still being sent.
func rowsFixture(t *testing.T) []list {
	lists := modelFixture()
	fixtureTask(t, lists, "reply").Title = "A. Reply to the landlord (5h)"
	fixtureTask(t, lists, "report").Title = "A. Write the report (2h)"
	tasks := lists[0].Tasks
	tasks = slices.Insert(tasks, 8,
		task{ID: "s1", Title: "Run the build (40m)", Parent: "site", Status: statusOpen},
		task{ID: "s2", Title: "Fix login crash (2h)", Parent: "site", Status: statusOpen},
		task{ID: "new", Title: "B. Call the bank", Due: "2026-11-21", Status: statusOpen, Pending: true},
	)
	lists[0].Tasks = tasks
	return lists
}

func rowsModel(t *testing.T, lists []list) *dayModel {
	return newDayModel(lists, modelToday(t), nil, true)
}

func rowIDs(rows []taskRow) string {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = strings.Repeat(">", r.depth) + r.item.task.ID
	}
	return strings.Join(ids, ",")
}

// drawnRows are the rows' lines as the app gets them, through the protocol.
func drawnRows(t *testing.T, m *dayModel, rows []taskRow, cols int, selected string) []plugin.Row {
	t.Helper()
	var sent plugin.Render
	for _, r := range rows {
		for _, line := range m.rowLines(r, cols, r.item.task.ID == selected) {
			sent.Rows = append(sent.Rows, plugin.RowOf(line))
		}
	}
	line, err := plugin.Encode(sent)
	if err != nil {
		t.Fatal(err)
	}
	got, err := plugin.NewReader(bytes.NewReader(line)).Read()
	if err != nil {
		t.Fatal(err)
	}
	out := got.(plugin.Render).Rows
	if len(out) != len(sent.Rows) {
		t.Errorf("%d of %d rows arrived", len(out), len(sent.Rows))
	}
	for _, row := range out {
		if w := uiRow(row).Width(); w > cols {
			t.Errorf("%d columns in %d: %q", w, cols, uiRow(row))
		}
	}
	return out
}

func uiRow(r plugin.Row) ui.Row { return r.UI(ui.ThemeOf(agent.Claude)) }

func plainRows(rows []plugin.Row) string {
	var out []ui.Row
	for _, r := range rows {
		out = append(out, uiRow(r))
	}
	return ui.Plain(out)
}

// golden compares the rows at 40 and 80 columns with
// testdata/<name>.<columns>.txt.
func golden(t *testing.T, name string, m *dayModel, rows []taskRow, selected string) {
	t.Helper()
	for _, cols := range []int{40, 80} {
		file := filepath.Join("testdata", fmt.Sprintf("%s.%d.txt", name, cols))
		got := plainRows(drawnRows(t, m, rows, cols, selected))
		compareGolden(t, file, got)
	}
}

// compareGolden compares got with the file, or writes it there with -update.
func compareGolden(t *testing.T, file, got string) {
	t.Helper()
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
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

func TestRowsTodayGolden(t *testing.T) {
	m := rowsModel(t, rowsFixture(t))
	golden(t, "today", m, slices.Concat(m.todayRows(), m.comingRows()), "")
}

func TestRowsAllGolden(t *testing.T) {
	m := rowsModel(t, rowsFixture(t))
	golden(t, "all", m, m.allRows(), "piano")
}

func TestRowsLongNameGolden(t *testing.T) {
	lists := rowsFixture(t)
	fixtureTask(t, lists, "reply").Title = "A. Reply to the landlord about the broken boiler and the heating bill zebra (5h)"
	m := rowsModel(t, lists)
	golden(t, "long_cut", m, m.allRows(), "piano")
	golden(t, "long_selected", m, m.allRows(), "reply")
}

func TestRowsRemindersGolden(t *testing.T) {
	open := func(id, title, priority, due string) task {
		return task{ID: id, Title: title, Priority: priority, Due: due, Status: statusOpen}
	}
	lists := []list{
		{ID: "L1", Title: "Personal", Tasks: []task{
			open("a1", "Swim", "A", "2026-11-21"),
			open("b1", "B. Old prefix", "", "2026-11-21"),
			open("c1", "Plan the trip (1h)", "C", ""),
			open("d1", "Renew the passport (3h)", "B", "2026-11-10"),
			{ID: "z1", Title: "Water the plants", Priority: "C", Status: statusCompleted, Completed: "2026-11-21"},
		}},
		{ID: "L2", Title: "Work", Tasks: []task{open("w1", "Ship it", "B", "2026-11-21")}},
	}
	m := newDayModel(lists, modelToday(t), nil, false)
	undated := rowsWhere(m.allRows(), func(it *item) bool { return it.due == "" })
	golden(t, "reminders", m, slices.Concat(m.todayRows(), undated), "")
}

func TestRowLists(t *testing.T) {
	m := rowsModel(t, rowsFixture(t))
	for _, c := range []struct {
		name string
		rows []taskRow
		want string
	}{
		{"today", m.todayRows(), "dentist,piano,reply,report,site,>s1,new"},
		{"coming", m.comingRows(), "swim"},
		{"all", m.allRows(), "swim,piano,reply,report,site,>s1,>s2,photos,course,new,move,refund"},
		{"A tasks of all", rowsWhere(m.allRows(), func(it *item) bool { return it.rating == "A" }), "swim,piano,reply,report,site,>s1,>s2"},
	} {
		if got := rowIDs(c.rows); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// styleOf is the style of the first span with the text.
func styleOf(t *testing.T, rows []plugin.Row, text string) string {
	t.Helper()
	for _, row := range rows {
		for _, s := range row {
			if strings.TrimSpace(s.Text) == text {
				return s.Style
			}
		}
	}
	t.Fatalf("no span %q", text)
	return ""
}

func TestRowStyles(t *testing.T) {
	lists := rowsFixture(t)
	fixtureTask(t, lists, "course").Title = "C. Sign up for a course"
	fixtureTask(t, lists, "swim").Pending = true
	m := rowsModel(t, lists)
	rows := drawnRows(t, m, slices.Concat(m.todayRows(), m.allRows()), 80, "piano")
	for text, want := range map[string]string{
		"›": "accent", "✓": "add", "○": "dim", "A": "warn bold", "B": "warn", "C": "dim",
		"Go to the dentist": "dim", "done": "dim", "Piano practice ↻": "accent", "today": "dim",
		"Reply to the landlord": "", "5h": "dim", "2d past": "warn",
		"Call the bank": "dim", "Swim ↻": "accent dim",
	} {
		if got := styleOf(t, rows, text); got != want {
			t.Errorf("%s is %q, want %q", text, got, want)
		}
	}
}

func TestRowClicks(t *testing.T) {
	lists := rowsFixture(t)
	fixtureTask(t, lists, "reply").Title = "A. Reply to the landlord about the broken boiler and the heating bill zebra"
	m := rowsModel(t, lists)
	for _, cols := range []int{30, 80} {
		for _, r := range slices.Concat(m.todayRows(), m.allRows()) {
			id := r.item.task.ID
			lines := m.rowLines(r, cols, true)
			if id == "reply" && len(lines) < 2 {
				t.Errorf("%d columns: the selected long name isn't wrapped", cols)
			}
			for i, line := range lines {
				var marks int
				for _, s := range plugin.RowOf(line) {
					switch {
					case s.ID == markPrefix+id && i == 0 && (s.Text == "○" || s.Text == "✓"):
						marks++
					case s.ID != rowPrefix+id:
						t.Errorf("%d columns, %s line %d: %q has the ID %q", cols, id, i, s.Text, s.ID)
					}
				}
				if i == 0 && marks != 1 {
					t.Errorf("%d columns, %s: %d marks", cols, id, marks)
				}
			}
		}
	}
}

func TestRowEstimateWidth(t *testing.T) {
	m := rowsModel(t, rowsFixture(t))
	report := taskRow{item: m.byID["report"]}
	for cols, want := range map[int]bool{estimateCols - 1: false, estimateCols: true} {
		text := m.rowLines(report, cols, false)[0].String()
		if got := strings.Contains(text, "2h  9d past"); got != want {
			t.Errorf("%d columns: %q", cols, text)
		}
	}
}

func TestRowsAnyWidth(t *testing.T) {
	lists := rowsFixture(t)
	fixtureTask(t, lists, "reply").Title = "A. " + strings.Repeat("日本語", 30) + " (5h)"
	fixtureTask(t, lists, "report").Title = "A. \x1b[31mred\x1b[0m " + strings.Repeat("word ", 30)
	fixtureTask(t, lists, "swim").Title = "A. " + strings.Repeat("Swimming", 20)
	m := rowsModel(t, lists)
	for cols := range 90 {
		for _, selected := range []string{"", "reply", "report", "swim"} {
			drawnRows(t, m, m.allRows(), cols, selected)
		}
	}
	text := plainRows(drawnRows(t, m, m.allRows(), 40, "report"))
	if strings.Contains(text, "\x1b") || !strings.Contains(text, "red word") {
		t.Errorf("escape codes aren't removed:\n%s", text)
	}
}

func TestFollowSelection(t *testing.T) {
	today := rowsModel(t, rowsFixture(t)).todayRows()
	// dentist,piano,reply,report,site,>s1,new
	completed := func(ids ...string) []taskRow {
		changed := rowsFixture(t)
		for _, id := range ids {
			tk := fixtureTask(t, changed, id)
			tk.Status, tk.Completed = statusCompleted, "2026-11-21"
		}
		return rowsModel(t, changed).todayRows()
	}
	without := func(id string) []taskRow {
		return slices.DeleteFunc(slices.Clone(today), func(r taskRow) bool { return r.item.task.ID == id })
	}
	rekeyed := rowsFixture(t)
	fixtureTask(t, rekeyed, "new").ID = "real"
	for _, c := range []struct {
		name                string
		after               []taskRow
		selected, preferred string
		want                string
	}{
		{"still there", today, "report", "piano", "report"},
		{"done: the next row", completed("reply"), "reply", "", "report"},
		{"the last done: the row before", completed("new"), "new", "", "s1"},
		{"a step done: the next step", completed("s1"), "s1", "", "s2"},
		{"done elsewhere is gone", without("report"), "report", "", "site"},
		{"a new ID", rowsModel(t, rekeyed).todayRows(), "new", "", "real"},
		{"none selected: the preferred", today, "", "reply", "reply"},
		{"none selected: the first", today, "", "", "dentist"},
		{"a done one stays", today, "dentist", "", "dentist"},
		{"unknown: the first", today, "gone", "", "dentist"},
		{"no rows", nil, "reply", "piano", ""},
	} {
		if got := followSelection(today, c.after, c.selected, c.preferred); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
