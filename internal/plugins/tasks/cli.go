package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

const cliUsage = "usage: raptorpack tasks [--reminders] list [--cached [--refresh]] | add TEXT | done --list ID TASK | login [--detach] | import-client FILE"

// cliHistoryDays of completed tasks are fetched, for Done today and recurring tasks.
const cliHistoryDays = 60

// cliWriteLimit bounds an add or done, below the tab's 10 s, so a slow
// provider gives an error rather than a call the tab kills.
const cliWriteLimit = 8 * time.Second

// listPasses caps the lists one refresh runs.
const listPasses = 3

// errUsage is a call that doesn't fit cliUsage.
var errUsage = errors.New(cliUsage)

// SplitReminders strips the leading --reminders that picks Reminders over
// Google Tasks.
func SplitReminders(args []string) (reminders bool, rest []string) {
	if len(args) > 0 && args[0] == "--reminders" {
		return true, args[1:]
	}
	return false, args
}

// Run is `raptorpack tasks`: it prints one JSON object, and exits 0, 1 on a
// failure (on errOut), or 2 on a usage error. dataDir gives the folder of the
// "tasks" or "reminders" state. A sign-in or setup problem exits 0 with the
// view's problem set. A printed view is saved for `list --cached`, but not a
// list's that ends after another call saved one. Add and done print the saved
// view with their change, or a loading view, and leave the full list to a
// refresh.
func Run(args []string, out, errOut io.Writer, dataDir func(name string) string) int {
	forReminders, args := SplitReminders(args)
	c := cliCall{reminders: forReminders, provider: providerFor(forReminders), viewFolder: stateFolder(forReminders, dataDir)}
	c.stateFile = filepath.Join(c.viewFolder, GoogleStateFile)
	if forReminders {
		c.stateFile = filepath.Join(c.viewFolder, RemindersStateFile)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	if verb == "add" || verb == "done" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cliWriteLimit)
		defer cancel()
	}
	result, before, err := c.result(ctx, args)
	if errors.Is(err, errUsage) {
		_, _ = fmt.Fprintln(errOut, cliUsage)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "raptorpack tasks: %s\n", err)
		return 1
	}
	data, err := json.Marshal(result)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "raptorpack tasks: %s\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(out, "%s\n", data)
	if v, ok := result.(View); ok && !v.Loading && (verb != "list" || !viewChanged(c.viewFolder, before)) {
		if err := saveView(c.viewFolder, data); err != nil {
			_, _ = fmt.Fprintf(errOut, "raptorpack tasks: the view isn't saved: %s\n", err)
		}
	}
	return 0
}

type cliCall struct {
	reminders  bool
	provider   Provider
	stateFile  string
	viewFolder string
}

// result runs args, and gives the saved view as it was before. A list runs
// again while an add or done, which couldn't start a refresh as this one ran,
// marked it dirty, up to listPasses times; a mark left then starts the next
// refresh.
func (c cliCall) result(ctx context.Context, args []string) (any, os.FileInfo, error) {
	for pass := 1; ; pass++ {
		before, _ := os.Stat(filepath.Join(c.viewFolder, viewFile))
		result, err := c.run(ctx, args)
		if err != nil || args[0] != "list" || pass == listPasses || os.Remove(filepath.Join(c.viewFolder, refreshDirty)) != nil {
			return result, before, err
		}
	}
}

func (c cliCall) run(ctx context.Context, args []string) (any, error) {
	if len(args) == 0 {
		return nil, errUsage
	}
	switch verb, rest := args[0], args[1:]; {
	case verb == "list" && len(rest) == 0:
		return c.list(ctx)
	case verb == "add" && len(rest) == 1 && rest[0] != "":
		return c.add(ctx, rest[0])
	case verb == "done":
		return c.done(ctx, rest)
	case verb == "login" && len(rest) == 0:
		if err := c.provider.Login(ctx); err != nil {
			return c.problem(err)
		}
		return c.list(ctx)
	case verb == "import-client" && len(rest) == 1 && rest[0] != "":
		if err := storeClient(ctx, rest[0]); err != nil {
			return nil, err
		}
		return map[string]string{"message": fmt.Sprintf("Stored the client. Delete %s now, and sign in with `raptorpack tasks login`.", rest[0])}, nil
	}
	return nil, errUsage
}

// list fetches every list, notes the due-day moves in the state file, and
// gives the view.
func (c cliCall) list(ctx context.Context) (any, error) {
	today := day(time.Now())
	lists, err := c.provider.Tasks(ctx, addDays(today.Format(dateLayout), -cliHistoryDays))
	if err != nil {
		return c.problem(err)
	}
	if err := os.MkdirAll(filepath.Dir(c.stateFile), 0o700); err != nil {
		return nil, err
	}
	saved, err := changeState(c.stateFile, func(s *savedState) { s.noteMoves(lists, today) })
	if err != nil {
		return nil, err
	}
	v := buildView(c.reminders, lists, saved, today, nil)
	v.DefaultList = c.defaultList(lists)
	return v, nil
}

// problem is the view of a sign-in or setup problem, or err for any other.
func (c cliCall) problem(err error) (any, error) {
	v := buildView(c.reminders, nil, savedState{}, day(time.Now()), err)
	if v.Problem == "" {
		return nil, err
	}
	return v, nil
}

// add adds a typed task to the default list, due today unless a date was typed.
// It fetches the lists only when no saved view names the default one.
func (c cliCall) add(ctx context.Context, text string) (any, error) {
	today := day(time.Now())
	title, due := parseEntry(text, today)
	p := parseTitle(title)
	if p.name == "" {
		return nil, errors.New("a task needs a name")
	}
	if due == "" {
		due = today.Format(dateLayout)
	}
	listID := c.savedView().DefaultList
	if listID == "" {
		lists, err := c.provider.Tasks(ctx, today.Format(dateLayout))
		if err != nil {
			return c.problem(err)
		}
		if listID = c.defaultList(lists); listID == "" {
			return nil, errors.New("there is no list to add the task to")
		}
	}
	t := task{Title: title, Due: due}
	if c.reminders {
		t = task{Title: composeTitle("", p.name, p.estimate), Due: due, Priority: p.rating}
	}
	id, err := c.provider.Add(ctx, listID, t, "")
	if err != nil {
		return c.problem(err)
	}
	it := ViewItem{ID: id, List: listID, Title: p.name, Rating: p.rating, Estimate: p.estimate}
	it.DueLabel, it.Late = dueLabel(due, today)
	return c.patched(func(v *View) {
		switch day := today.Format(dateLayout); {
		case due <= day:
			v.TodayItems = append(v.TodayItems, it)
			v.Progress.Total++
			addLeft(&v.Progress, it.Estimate, 1)
		case due <= addDays(day, comingDays):
			v.Coming = append(v.Coming, it)
		}
	}), nil
}

// patched is the saved view with a change the provider took, till the refresh
// started after it saves the full view, or a loading view without a saved view
// of today.
func (c cliCall) patched(change func(v *View)) View {
	v := c.savedView()
	if v.Problem != "" || v.Loading || v.Today != day(time.Now()).Format(dateLayout) {
		return loadingView(c.reminders)
	}
	change(&v)
	return v
}

// savedView is the view the last call saved, or a loading view.
func (c cliCall) savedView() View {
	var v View
	data, err := os.ReadFile(filepath.Join(c.viewFolder, viewFile))
	if err != nil || json.Unmarshal(data, &v) != nil {
		return loadingView(c.reminders)
	}
	return v
}

// addLeft counts a task's estimate, or the task as unknown, n times (-1 takes it off).
func addLeft(p *Progress, estimate, n int) {
	if estimate > 0 {
		p.Left = max(p.Left+n*estimate, 0)
	} else {
		p.Unknown = max(p.Unknown+n, 0)
	}
}

// markDone moves the task from its row to the end of the done ones, and drops
// its step row; a step's row just goes.
func markDone(v *View, listID, id string) {
	for _, today := range []bool{true, false} {
		rows := &v.Coming
		if today {
			rows = &v.TodayItems
		}
		i := slices.IndexFunc(*rows, func(it ViewItem) bool { return it.ID == id && it.List == listID && !it.Done })
		if i < 0 {
			continue
		}
		it := (*rows)[i]
		end := i + 1
		for !it.Step && end < len(*rows) && (*rows)[end].Step {
			end++
		}
		*rows = slices.Delete(*rows, i, end)
		if it.Step {
			return
		}
		if today {
			addLeft(&v.Progress, it.Estimate, -1)
		} else {
			v.Progress.Total++
		}
		v.Progress.Done++
		it.Done, it.DueLabel, it.Late = true, "done", false
		at := 0
		for at < len(v.TodayItems) && v.TodayItems[at].Done {
			at++
		}
		v.TodayItems = slices.Insert(v.TodayItems, at, it)
		return
	}
}

// defaultList is the state's default list while it is there, else the first
// one shown: the Reminders tab hides some.
func (c cliCall) defaultList(lists []list) string {
	saved := readState(c.stateFile)
	if c.reminders {
		lists = slices.DeleteFunc(slices.Clone(lists), func(l list) bool { return saved.HiddenLists[l.ID] })
	}
	def := saved.DefaultList
	if slices.ContainsFunc(lists, func(l list) bool { return l.ID == def }) {
		return def
	}
	if len(lists) > 0 {
		return lists[0].ID
	}
	return ""
}

func (c cliCall) done(ctx context.Context, args []string) (any, error) {
	flags := flag.NewFlagSet("done", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	listID := flags.String("list", "", "")
	if err := flags.Parse(args); err != nil || *listID == "" || flags.NArg() != 1 || flags.Arg(0) == "" {
		return nil, errUsage
	}
	if err := c.provider.Update(ctx, *listID, flags.Arg(0), change{Status: new(statusCompleted)}); err != nil {
		return c.problem(err)
	}
	return c.patched(func(v *View) { markDone(v, *listID, flags.Arg(0)) }), nil
}
