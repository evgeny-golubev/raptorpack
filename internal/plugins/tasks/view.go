package tasks

import (
	"errors"
	"slices"
	"time"
)

// View is what `raptorpack tasks` prints: the Today view, or the problem that
// takes its place.
type View struct {
	Provider   string     `json:"provider"` // "google" or "reminders"
	Name       string     `json:"name"`
	Today      string     `json:"today"`
	Problem    string     `json:"problem"` // "", "sign_in", "sign_in_expired", "not_set_up" or "access"
	Lines      []string   `json:"lines"`
	Progress   Progress   `json:"progress"`
	TodayItems []ViewItem `json:"today_items"`
	Coming     []ViewItem `json:"coming"`
	Loading    bool       `json:"loading,omitempty"` // from `list --cached` before any view was saved
	// DefaultList is where an add goes, kept so that it needn't fetch every list.
	DefaultList string `json:"default_list,omitempty"`
}

// Progress is today's: tasks done of total, and the minutes left with the
// number of tasks without an estimate.
type Progress struct {
	Done    int `json:"done"`
	Total   int `json:"total"`
	Left    int `json:"left"`
	Unknown int `json:"unknown"`
}

// ViewItem is a row of the view: a task, or with Step a task's step.
type ViewItem struct {
	ID        string `json:"id"`
	List      string `json:"list"`
	Title     string `json:"title"`
	Rating    string `json:"rating"`
	Estimate  int    `json:"estimate"`
	DueLabel  string `json:"due_label"`
	Late      bool   `json:"late"`
	Done      bool   `json:"done"`
	Recurring bool   `json:"recurring"`
	Step      bool   `json:"step"`
}

const (
	loginLine          = "Or run raptorpack tasks login."
	remindersLoginLine = "Or run raptorpack tasks --reminders login."
)

// buildView is the view of the lists, or of err's sign-in problem. Other errors
// are the caller's to report.
func buildView(reminders bool, lists []list, saved savedState, today time.Time, err error) View {
	v := View{Provider: "google", Name: "Google Tasks", Today: today.Format(dateLayout), Lines: []string{}, TodayItems: []ViewItem{}, Coming: []ViewItem{}}
	if reminders {
		v.Provider, v.Name = "reminders", "Reminders"
	}
	switch {
	case errors.Is(err, ErrNotSetUp):
		v.Problem = "not_set_up"
		v.Lines = []string{
			`Ask Claude Code: "set up the sidecar Tasks tab". It checks what is done and walks you through the rest, one step at a time.`,
			"Or follow the Google Tasks steps in docs/raptorpack/tasks.md.",
			"",
			"L or raptorpack tasks login signs in once the client is stored · r checks again · the Reminders tab needs no setup",
		}
	case errors.Is(err, ErrSignIn) && reminders:
		v.Problem, v.Lines = "access", []string{remindersLoginLine}
	case errors.Is(err, errSignInExpired):
		v.Problem = "sign_in_expired"
		v.Lines = []string{"Google ended the last sign-in. While the app is in Testing, this happens every 7 days.", loginLine}
	case errors.Is(err, ErrSignIn):
		v.Problem, v.Lines = "sign_in", []string{loginLine}
	}
	if err != nil {
		return v
	}

	if reminders {
		lists = slices.DeleteFunc(slices.Clone(lists), func(l list) bool { return saved.HiddenLists[l.ID] })
	}
	m := newDayModel(lists, today, saved.Moves, !reminders)
	items := m.todayItems()
	v.Progress.Done, v.Progress.Total = len(m.done), len(m.done)+len(items)
	v.Progress.Left, v.Progress.Unknown = m.timeLeft(items)
	for _, it := range m.done {
		v.TodayItems = append(v.TodayItems, m.viewItem(it, today))
	}
	v.TodayItems = m.appendWithStep(v.TodayItems, items, today)
	v.Coming = m.appendWithStep(v.Coming, m.comingItems(), today)
	return v
}

// appendWithStep adds each item, followed by its first open step.
func (m *dayModel) appendWithStep(out []ViewItem, items []*item, today time.Time) []ViewItem {
	for _, it := range items {
		out = append(out, m.viewItem(it, today))
		if steps := m.steps[it.task.ID]; len(steps) > 0 {
			out = append(out, m.viewItem(steps[0], today))
		}
	}
	return out
}

// viewItem is the item as the tab drew it: a done task's label is "done".
func (m *dayModel) viewItem(it *item, today time.Time) ViewItem {
	due, late := dueLabel(it.due, today)
	if it.done {
		due, late = "done", false
	}
	return ViewItem{
		ID: it.task.ID, List: it.listID, Title: it.name, Rating: it.rating, Estimate: m.remaining(it),
		DueLabel: due, Late: late, Done: it.done, Recurring: it.recurring, Step: it.stepOf != nil,
	}
}
