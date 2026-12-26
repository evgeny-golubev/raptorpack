package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	routineShownError = 200         // columns, in a list of runs
	routineAskWait    = time.Second // Rex says by then that it can't ask, and a panel's call has 5
	routineSoon       = 700 * time.Millisecond

	askPromptRows  = 10 // of an agent's prompt, in the question about it
	askPromptWidth = 70 // columns

	agreed   = "yes" // the answers that aren't a fact's
	declined = "no"
)

func (r *routines) handle(to *server) {
	r.hubs.talk.serve(to, map[string]talkMethod{
		wire.MethodRoutineList: taking(r.list), wire.MethodRoutineShow: taking(r.show),
		wire.MethodRoutineAdd: taking(r.add), wire.MethodRoutineEdit: taking(r.edit),
		wire.MethodRoutineOn: r.named("on", r.on),
		wire.MethodRoutineOff: r.named("off", func(ctx context.Context, id int64) error {
			return r.all.Switch(ctx, id, false, r.hubs.talk.now())
		}),
		wire.MethodRoutineRun: taking(func(ctx context.Context, who talker, p wire.RoutineStart) (any, error) {
			start := r.start
			if p.NoWait {
				start = r.startSoon
			}
			return r.change(ctx, who, "run", p.Name, start)
		}),
		wire.MethodRoutineSkip:   r.named("skip", r.all.Skip),
		wire.MethodRoutineDelete: r.named("delete", r.all.Delete),
		wire.MethodRoutineAsk:    taking(r.ask), wire.MethodRoutineFolders: taking(r.folders),
	})
}

func (r *routines) on(ctx context.Context, id int64) error {
	return r.all.Switch(ctx, id, true, r.hubs.talk.now())
}

// named is a call that does one thing with a routine.
func (r *routines) named(action string, do func(ctx context.Context, id int64) error) talkMethod {
	return taking(func(ctx context.Context, who talker, p wire.RoutineName) (any, error) {
		return r.change(ctx, who, action, p.Name, do)
	})
}

func (r *routines) change(ctx context.Context, who talker, action, name string, do func(ctx context.Context, id int64) error) (any, error) {
	if action != "off" {
		if err := r.userOnly(ctx, who, action, name); err != nil {
			return nil, err
		}
	}
	found, err := r.all.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if (action == "on" || action == "run") && isNew(found) {
		// A panel shows little of it. A terminal gets it printed.
		if panel, err := r.hubs.talk.byPlugin(ctx, who.pid); err != nil {
			return nil, fmt.Errorf("can't tell who runs this, so nothing was changed. Try again: %w", err)
		} else if panel {
			return nil, fmt.Errorf("%s added %s, and you haven't agreed to it yet. Read it with `%s`, and then run `%s`", ui.Clean(found.AddedBy), found.Name,
				wire.RoutineCommand("raptorpack", "show", found.Name), wire.RoutineCommand("raptorpack", action, found.Name))
		}
	}
	defer r.hubs.talk.tell()
	if err := do(ctx, found.ID); err != nil {
		return nil, err
	}
	if action == "delete" {
		return wireRoutine(found), nil
	}
	return r.saved(ctx, found.Name)
}

// asAgent is the name of an agent that calls, or empty for everyone else. It looks at what
// the caller runs under, as the pane is only what it says. The conversation doesn't know a
// oneshot of the Hub.
func (r *routines) asAgent(ctx context.Context, who talker) (string, error) {
	if who.Author == threads.Agent || who.Author == threads.User {
		return who.name, nil
	}
	running, err := r.hubs.talk.processes(ctx, 0)
	if _, known := running[who.pid]; err == nil && !known {
		err = fmt.Errorf("the process %d isn't there", who.pid)
	}
	if err != nil {
		return "", fmt.Errorf("can't tell whether you or an agent runs this, so nothing was changed. Try again: %w", err)
	}
	above := agentAbove(who.pid, running)
	if above.Kind != "" {
		for _, a := range r.hubs.model.status().Agents {
			if identity(a) != above {
				continue
			}
			if m, err := r.hubs.talk.threads.MemberIn(ctx, a.BlockID); err != nil || m.ID != 0 {
				return m.Name, err
			}
		}
	}
	open, err := r.hubs.runs.Open(ctx)
	if err != nil {
		return "", err
	}
	from := []string{who.pane} // and the panes whose program the caller runs under
	programs := ancestors(who.pid, running)
	for _, p := range r.hubs.model.allPanes().panes {
		if slices.ContainsFunc(programs, func(a rex.Proc) bool { return a.PID == p.pid }) {
			from = append(from, p.block)
		}
	}
	if i := slices.IndexFunc(open, func(run hub.Run) bool { return run.Block != "" && slices.Contains(from, run.Block) }); i >= 0 {
		return cmp.Or(open[i].Name, open[i].ID), nil
	}
	return string(above.Kind), nil
}

func (r *routines) userOnly(ctx context.Context, who talker, action, name string) error {
	by, err := r.asAgent(ctx, who)
	if err != nil || by == "" {
		return err
	}
	return fmt.Errorf("only the user may do this, so nothing was changed. Ask the user to run `%s`",
		wire.RoutineCommand("raptorpack", action, name))
}

func (r *routines) list(ctx context.Context, _ talker, _ struct{}) (any, error) {
	all, err := r.all.List(ctx)
	if err != nil {
		return nil, err
	}
	shown := wire.Routines{Routines: []wire.Routine{}}
	for _, one := range all {
		one.Prompt = "" // all of them can be too long for one answer
		shown.Routines = append(shown.Routines, wireRoutine(one))
	}
	return shown, nil
}

func (r *routines) show(ctx context.Context, _ talker, p wire.RoutineShow) (any, error) {
	found, err := r.all.Get(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	shown := wireRoutine(found)
	if p.Run == 0 {
		return shown, nil
	}
	i, err := runIndex(found, p.Run)
	if err != nil {
		return nil, err
	}
	run := shown.Runs[i]
	run.Error, run.Answer = found.Runs[i].Error, found.Runs[i].Answer
	shown.Runs = []wire.RoutineRun{run}
	return shown, nil
}

func runIndex(r routine.Routine, id int64) (int, error) {
	i := slices.IndexFunc(r.Runs, func(run routine.Run) bool { return run.ID == id })
	if i < 0 {
		return 0, fmt.Errorf("%s has no run %d. `%s` lists the last ones", r.Name, id, wire.RoutineCommand("raptorpack", "show", r.Name))
	}
	return i, nil
}

func (r *routines) add(ctx context.Context, who talker, p wire.RoutineEdit) (any, error) {
	by, err := r.asAgent(ctx, who)
	if err != nil {
		return nil, err
	}
	if by != "" && p.On {
		return nil, fmt.Errorf("only the user may switch a routine on, so nothing was added. Add it without --on, "+
			"and ask the user to run `%s`", wire.RoutineCommand("raptorpack", "on", p.Name))
	}
	added := routine.Routine{Name: p.Name, Session: who.tab.Session, AddedBy: by, Enabled: p.On}
	if err := setOptions(&added, p.RoutineOptions); err != nil {
		return nil, err
	}
	if p.Check {
		return wireRoutine(added), r.all.CanAdd(ctx, added, r.hubs.talk.now())
	}
	if err := r.all.Add(ctx, added, r.hubs.talk.now()); err != nil {
		return nil, err
	}
	defer r.hubs.talk.tell()
	return r.saved(ctx, added.Name)
}

func (r *routines) edit(ctx context.Context, who talker, p wire.RoutineEdit) (any, error) {
	if err := r.userOnly(ctx, who, "edit", p.Name); err != nil {
		return nil, err
	}
	found, err := r.all.Get(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	if err := setOptions(&found, p.RoutineOptions); err != nil {
		return nil, err
	}
	now := r.hubs.talk.now()
	if err := r.all.Change(ctx, found, now); err != nil {
		return nil, err
	}
	defer r.hubs.talk.tell()
	if p.On {
		if err := r.all.Switch(ctx, found.ID, true, now); err != nil {
			return nil, fmt.Errorf("the changes are saved, but it isn't on: %w", err)
		}
	}
	return r.saved(ctx, found.Name)
}

// ask has the plugin's palette action ask, which changes the routine itself, or asks about
// the missed starts or an agent's new routine. Any other routine is switched on or started
// at once. What fails once the question is there, the question shows.
func (r *routines) ask(ctx context.Context, who talker, p wire.RoutineAsk) (any, error) {
	if !slices.Contains([]string{"add", "edit", "delete", "on", "run", "missed"}, p.Action) {
		return nil, errBadTalk
	}
	action, name := p.Action, cmp.Or(p.Name, "NAME")
	if p.Action == "missed" {
		action, name = "ask", p.Action
	}
	if err := r.userOnly(ctx, who, action, name); err != nil {
		return nil, err
	}
	args := map[string]string{}
	var found routine.Routine
	switch p.Action {
	case "missed":
		missed, err := r.missed()
		if err != nil {
			return nil, err
		}
		if len(missed) == 0 {
			return nil, errors.New("no routine has a missed start to run now")
		}
	case "edit", "delete", "on", "run":
		var err error
		if found, err = r.all.Get(ctx, p.Name); err != nil {
			return nil, err
		}
		args["name"] = found.Name
		switch {
		case isNew(found):
		case p.Action == "on":
			return r.change(ctx, who, p.Action, found.Name, r.on)
		case p.Action == "run":
			return r.change(ctx, who, p.Action, found.Name, r.start)
		}
	}
	panes := r.hubs.model.allPanes().panes
	i := slices.IndexFunc(panes, func(pane rexPane) bool { return pane.block == cmp.Or(p.Block, who.pane) })
	if i < 0 {
		return nil, errors.New("the pane to ask for isn't in Rex: name one with --block")
	}
	done := make(chan error, 1)
	go func() {
		var err error
		switch p.Action {
		case "missed":
			err = r.askMissed(panes[i].session)
		case "on", "run":
			err = r.askNew(panes[i].session, found, p.Action == "run")
		default:
			_, err = r.asks.answer(r.hubs.ctx, "raptorpack_routine_"+p.Action, args, panes[i].session)
		}
		if err != nil && r.hubs.ctx.Err() == nil {
			r.hubs.log.Warn("a routine's question failed", "action", p.Action, "err", err)
		}
		done <- err
	}()
	select {
	case err := <-done:
		return nil, err
	case <-time.After(routineAskWait):
		return nil, nil
	}
}

// askNew switches on or starts an agent's new routine, if the user agrees to what it does.
// It asks again after a change, and when the user picked one of the facts.
func (r *routines) askNew(session string, shown routine.Routine, run bool) error {
	ctx, why := r.hubs.ctx, ""
	for {
		answer, err := r.asks.answer(ctx, "raptorpack_routine_run", newQuestion(shown, run, why), session)
		if err != nil || answer.Choice == "" || answer.Choice == declined {
			return err
		}
		now, err := r.all.Get(ctx, shown.Name)
		if err != nil {
			return err
		}
		switch {
		case answer.Choice != agreed:
			why = ""
		case !reflect.DeepEqual(now, shown):
			why = "It was changed, so read it again"
		case run:
			if r.start(ctx, now.ID) != nil { // the error can have a part of the prompt
				r.hubs.log.Warn("a new routine wasn't started", "routine", now.ID)
			}
			return nil
		default:
			if err = r.on(ctx, now.ID); err == nil {
				r.hubs.talk.tell()
				return nil
			}
			why = err.Error()
		}
		shown = now
	}
}

// newQuestion has the choices first and then what the routine does. An agent's words are
// only in subtitles, or they could pass for a choice.
func newQuestion(r routine.Routine, run bool, why string) map[string]any {
	title, yes, effect := "Switch it on?", "Switch on", "It then starts by its schedule"
	switch {
	case run:
		title, yes, effect = "Run it now?", "Run now", "Starts it once. Its schedule stays off"
	case r.Schedule == "":
		effect = "It has no schedule, so it still only starts by hand"
	}
	items := []map[string]string{
		{"id": agreed, "title": yes, "subtitle": effect},
		{"id": declined, "title": "Leave it off", "subtitle": "Changes nothing"},
	}
	fact := func(name, value, icon string) {
		items = append(items, map[string]string{
			"id": "fact " + strconv.Itoa(len(items)), "title": name, "subtitle": value, "icon": icon,
		})
	}
	how := string(r.Agent) + ", " + string(r.Mode)
	switch {
	case r.Reuse:
		how += ", with an agent that is there already"
	case r.Mode == hub.Interactive:
		how += ", with a new agent each time"
	}
	fact("Agent", how, "person")
	set := func(name, value, icon string) {
		if value != "" {
			fact(name, ui.Clean(value), icon)
		}
	}
	set("Model", r.Model, "person")
	if r.Limit != 0 {
		limit := fmt.Sprintf("%d seconds", r.Limit)
		if r.Mode == hub.Interactive {
			limit += ", but only a oneshot has one"
		}
		fact("Limit", limit, "clock")
	}
	set("Folder", r.Folder, "folder")
	session, tab := r.Session, r.Tab
	if r.Reuse {
		session, tab = routine.Existing(r.Session, r.Tab, r.Folder)
	}
	set("Session", session, "folder")
	set("Tab", tab, "folder")
	when := "by hand"
	if schedule, err := routine.Parse(r.Schedule); err == nil {
		when = schedule.Words()
	}
	fact("Schedule", when, "clock")
	rows, hidden := promptRows(r.Prompt)
	if hidden {
		fact("Parts of the prompt are hidden", "They run too. In a terminal, read all with `"+
			wire.RoutineCommand("raptorpack", "show", r.Name)+"`", "document")
	}
	for _, row := range rows {
		fact("Prompt", row, "document")
	}
	title = fmt.Sprintf("%s added %q. %s %s", ui.Clean(r.AddedBy), r.Name, title, ui.Clean(why))
	return map[string]any{"title": strings.TrimSpace(title), "items": items}
}

// promptRows is the start of a prompt in rows for a question, masked, and whether the
// agent gets more than they show.
func promptRows(prompt string) (rows []string, hidden bool) {
	start := transcript.Start(prompt, routineRead)
	text := dashboard.ClipPrompt(start)
	masked := strings.TrimSpace(transcript.Mask(hub.Plain(start)))
	hidden = len(prompt) > len(start) || strings.HasSuffix(text, "…") || masked != strings.TrimSpace(ui.Visible(start))
	for line := range strings.Lines(text) {
		line = strings.Join(strings.Fields(ui.Clean(line)), " ")
		for line != "" {
			if len(rows) == askPromptRows {
				return rows, true
			}
			row := ui.Clip(line, askPromptWidth)
			if i := strings.LastIndexByte(row, ' '); i > 0 && len(row) < len(line) {
				row = row[:i]
			}
			rows = append(rows, row)
			line = strings.TrimSpace(line[len(row):])
		}
	}
	return rows, hidden
}

func (r *routines) folders(_ context.Context, _ talker, p wire.RoutineFolders) (any, error) {
	panes := slices.Clone(r.hubs.model.allPanes().panes)
	var from rexPane
	if i := slices.IndexFunc(panes, func(pane rexPane) bool { return pane.block == p.Block }); i >= 0 {
		from = panes[i]
	}
	far := func(pane rexPane) int {
		switch {
		case pane.block == from.block:
			return 0
		case pane.window == from.window:
			return 1
		case pane.session == from.session:
			return 2
		}
		return 3
	}
	slices.SortStableFunc(panes, func(a, b rexPane) int { return far(a) - far(b) })
	p.Folders = []string{}
	for _, pane := range panes {
		if pane.cwd != "" && !slices.Contains(p.Folders, pane.cwd) {
			p.Folders = append(p.Folders, pane.cwd)
		}
	}
	return p, nil
}

// setOptions also refuses what only the start of a run would find out.
func setOptions(r *routine.Routine, p wire.RoutineOptions) error {
	set(&r.Prompt, p.Prompt)
	set(&r.Folder, p.Folder)
	set(&r.Session, p.Session)
	set(&r.Tab, p.Tab)
	set(&r.Agent, (*agent.Kind)(p.Agent))
	set(&r.Model, p.Model)
	set(&r.Mode, (*hub.Mode)(p.Mode))
	set(&r.Reuse, p.Existing)
	set(&r.Schedule, p.Schedule)
	set(&r.Limit, p.Limit)
	if r.Prompt == "" {
		return errors.New("a routine needs a prompt")
	}
	start := routineStart(*r)
	start.Task = askText(talker{Caller: threads.Caller{Author: threads.Raptorpack}, name: r.Name}, r.Prompt)
	_, err := hubCommand(start)
	return err
}

func set[T any](value, option *T) {
	if option != nil {
		*value = *option
	}
}

// saved is the routine as it is now.
func (r *routines) saved(ctx context.Context, name string) (any, error) {
	found, err := r.all.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	return wireRoutine(found), nil
}

// wireRoutine leaves out the runs' answers.
func wireRoutine(r routine.Routine) wire.Routine {
	shown := wire.Routine{
		Name: r.Name, Enabled: r.Enabled, Agent: string(r.Agent), Model: r.Model, Mode: string(r.Mode), Existing: r.Reuse,
		Folder: r.Folder, Session: r.Session, Tab: r.Tab, Schedule: r.Schedule, Limit: r.Limit, AddedBy: r.AddedBy,
		Next: r.Next, Missed: r.Missed, MissedCount: r.MissedCount, Prompt: r.Prompt, Runs: []wire.RoutineRun{},
	}
	for _, run := range r.Runs {
		why := ui.Clean(run.Error)
		if ui.Width(why) > routineShownError {
			why = ui.Clip(why, routineShownError-1) + "…"
		}
		shown.Runs = append(shown.Runs, wire.RoutineRun{
			ID: run.ID, State: string(run.State), ByHand: run.ByHand, Started: run.Started, Ended: run.Ended, Error: why,
		})
	}
	return shown
}
