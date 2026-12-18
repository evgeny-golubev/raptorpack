package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// actionLimit ends an action before the daemon stops waiting for its result,
// so that a task it adds is rarely there after the agent saw it fail.
const actionLimit = wire.ActionLimit - 5*time.Second

// actions are what agents call with `raptorpack plugin call`, as the tasks_*
// actions of 1.x. They see the lists that the tab shows, and ask the provider
// themselves, as a process for actions alone is never shown and never fetches.
type actions struct {
	src       source
	statePath string
}

type actionList struct {
	ID    string       `json:"id"`
	Title string       `json:"title"`
	Tasks []actionTask `json:"tasks"`
}

type actionTask struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Due    string `json:"due,omitempty"`
	Parent string `json:"parent,omitempty"`
	Rating string `json:"rating,omitempty"`
}

func (a actions) call(ctx context.Context, c plugin.Call) plugin.Result {
	ctx, cancel := context.WithTimeout(ctx, actionLimit)
	defer cancel()
	var result any
	var err error
	switch c.Action {
	case "list":
		result, err = a.list(ctx)
	case "add":
		result, err = a.add(ctx, c.Args)
	case "report_done":
		result, err = a.reportDone(ctx, c.Args)
	default:
		err = fmt.Errorf("there is no action %q", c.Action)
	}
	r := plugin.Result{ID: c.ID}
	if err == nil {
		r.Result, err = json.Marshal(result)
	}
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

// lists are the provider's lists with their open tasks, without the lists
// hidden in the tab.
func (a actions) lists(ctx context.Context) ([]list, savedState, error) {
	lists, err := a.src.provider.Tasks(ctx, "")
	if err != nil {
		return nil, savedState{}, a.providerError(err)
	}
	saved := readState(a.statePath)
	if a.src.reminders {
		lists = slices.DeleteFunc(lists, func(l list) bool { return saved.HiddenLists[l.ID] })
	}
	for i := range lists {
		lists[i].Tasks = slices.DeleteFunc(lists[i].Tasks, func(t task) bool { return t.Status == statusCompleted })
	}
	return lists, saved, nil
}

func (a actions) providerError(err error) error {
	switch {
	case errors.Is(err, ErrSignIn) && a.src.reminders:
		return fmt.Errorf("access to Reminders needed: press L in the %s tab", a.src.tabTitle())
	case errors.Is(err, ErrSignIn):
		return fmt.Errorf("sign-in needed: press L in the %s tab, or run `raptorpack plugin-run tasks login`", a.src.tabTitle())
	case errors.Is(err, ErrNotSetUp):
		return fmt.Errorf("%s is not set up: see the %s tab", a.src.name(), a.src.tabTitle())
	}
	return fmt.Errorf("%s failed: %s", a.src.name(), errLine(err))
}

func (a actions) list(ctx context.Context) ([]actionList, error) {
	lists, _, err := a.lists(ctx)
	if err != nil {
		return nil, err
	}
	out := []actionList{}
	for _, l := range lists {
		al := actionList{ID: l.ID, Title: l.Title, Tasks: []actionTask{}}
		for _, t := range l.Tasks {
			al.Tasks = append(al.Tasks, actionTask{
				ID: t.ID, Title: t.Title, Due: t.Due, Parent: t.Parent, Rating: ratingOf(t, parseTitle(t.Title)),
			})
		}
		out = append(out, al)
	}
	return out, nil
}

// add adds a task, or a step of the task parent, to a list that the tab shows:
// list, else the parent's list, else the default list of Reminders, else the
// first one.
func (a actions) add(ctx context.Context, args map[string]string) (map[string]string, error) {
	title, parent := strings.TrimSpace(args["title"]), args["parent"]
	p := parseTitle(title)
	switch {
	case p.name == "":
		return nil, errors.New("a title is required")
	case args["due"] == "":
		return nil, errors.New("a due date is required: today, tomorrow or YYYY-MM-DD")
	case parent == "" && p.rating == "":
		return nil, errors.New(`the title must start with a rating: "A. ", "B. " or "C. "`)
	}
	due, ok := parseActionDate(args["due"], time.Now())
	if !ok {
		return nil, fmt.Errorf("a due date is today, tomorrow or YYYY-MM-DD, not %q", args["due"])
	}

	lists, saved, err := a.lists(ctx)
	if err != nil {
		return nil, err
	}
	listID := args["list"]
	if listID != "" && !slices.ContainsFunc(lists, func(l list) bool { return l.ID == listID }) {
		return nil, fmt.Errorf("no list with ID %q. The lists are %s", listID, listNames(lists))
	}
	if parent != "" {
		l, _ := locateTask(lists, "", parent)
		switch {
		case l == nil:
			return nil, fmt.Errorf("no open task with ID %q", parent)
		case listID != "" && listID != l.ID:
			return nil, fmt.Errorf("the task %q is in the list %q", parent, l.ID)
		}
		listID = l.ID
	}
	if listID == "" && a.src.reminders && slices.ContainsFunc(lists, func(l list) bool { return l.ID == saved.DefaultList }) {
		listID = saved.DefaultList
	}
	if listID == "" {
		if len(lists) == 0 {
			return nil, fmt.Errorf("%s has no lists", a.src.name())
		}
		listID = lists[0].ID
	}

	t := task{Title: title, Due: due, Notes: args["notes"], Parent: parent}
	if a.src.reminders {
		// Reminders keeps the rating in its priority field.
		t.Title, t.Priority = composeTitle("", p.name, p.estimate), p.rating
	}
	id, err := a.src.provider.Add(ctx, listID, t, "")
	if err != nil {
		// Only a definite refusal added nothing: after any other error an agent
		// that adds the task again may add it twice.
		if errors.Is(err, ErrSignIn) || errors.Is(err, ErrNotSetUp) || errors.As(err, new(refused)) {
			return nil, a.providerError(err)
		}
		return nil, fmt.Errorf("%w. %s", a.providerError(err), plugin.MayBeDone)
	}
	// The task is there, so a state file that can't be written only delays the
	// tabs until their next fetch.
	_, _ = changeState(a.statePath, func(st *savedState) { st.markChanged(time.Now()) })
	return map[string]string{"id": id, "list": listID, "title": title}, nil
}

// parseActionDate reads today, tomorrow or YYYY-MM-DD.
func parseActionDate(text string, today time.Time) (string, bool) {
	d := today.Format(dateLayout)
	switch text {
	case "today":
		return d, true
	case "tomorrow":
		return addDays(d, 1), true
	}
	_, ok := parseDay(text)
	return text, ok
}

func listNames(lists []list) string {
	if len(lists) == 0 {
		return "none"
	}
	names := make([]string, len(lists))
	for i, l := range lists {
		names[i] = fmt.Sprintf("%s (%s)", l.ID, l.Title)
	}
	return strings.Join(names, ", ")
}

// reportDone keeps an agent's report that a task is done until the user
// confirms or rejects it in the tab. It never completes the task.
func (a actions) reportDone(ctx context.Context, args map[string]string) (map[string]string, error) {
	id := args["id"]
	if id == "" {
		return nil, errors.New("the ID of a task is required")
	}
	lists, _, err := a.lists(ctx)
	if err != nil {
		return nil, err
	}
	l, i := locateTask(lists, "", id)
	if l == nil {
		return nil, fmt.Errorf("no open task with ID %q", id)
	}
	// Attention shows reports of top-level tasks only.
	if parent := l.Tasks[i].Parent; parent != "" {
		return nil, fmt.Errorf("%q is a step of the task %q: report that task done once its steps are done", id, parent)
	}
	// changed_at makes the open tabs read the report at once.
	if _, err := changeState(a.statePath, func(st *savedState) {
		st.Proposals[id] = args["note"]
		st.markChanged(time.Now())
	}); err != nil {
		return nil, err
	}
	return map[string]string{"reported": id, "title": l.Tasks[i].Title}, nil
}
