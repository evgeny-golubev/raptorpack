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

// errUsage is a call that doesn't fit cliUsage.
var errUsage = errors.New(cliUsage)

// Run is `raptorpack tasks`: it prints one JSON object, and exits 0, 1 on a
// failure (on errOut), or 2 on a usage error. dataDir gives the folder of the
// "tasks" or "reminders" state. A sign-in or setup problem exits 0 with the
// view's problem set. A printed view is saved for `list --cached`.
func Run(args []string, out, errOut io.Writer, dataDir func(name string) string) int {
	forReminders := len(args) > 0 && args[0] == "--reminders"
	if forReminders {
		args = args[1:]
	}
	c := cliCall{reminders: forReminders, provider: providerFor(forReminders)}
	c.stateFile = filepath.Join(dataDir("tasks"), GoogleStateFile)
	if forReminders {
		c.stateFile = filepath.Join(dataDir("reminders"), RemindersStateFile)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	result, err := c.run(ctx, args)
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
	if _, ok := result.(View); ok {
		if err := saveView(stateFolder(forReminders, dataDir), data); err != nil {
			_, _ = fmt.Fprintf(errOut, "raptorpack tasks: the view isn't saved: %s\n", err)
		}
	}
	return 0
}

type cliCall struct {
	reminders bool
	provider  Provider
	stateFile string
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
	return buildView(c.reminders, lists, saved, today, nil), nil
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
	lists, err := c.provider.Tasks(ctx, today.Format(dateLayout))
	if err != nil {
		return c.problem(err)
	}
	listID := c.defaultList(lists)
	if listID == "" {
		return nil, errors.New("there is no list to add the task to")
	}
	t := task{Title: title, Due: due}
	if c.reminders {
		t = task{Title: composeTitle("", p.name, p.estimate), Due: due, Priority: p.rating}
	}
	if _, err := c.provider.Add(ctx, listID, t, ""); err != nil {
		return c.problem(err)
	}
	return c.list(ctx)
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
	return c.list(ctx)
}
