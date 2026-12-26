package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	routineEvery = 5 * time.Second
	lateOutput   = 3 * time.Second // in which a stopped agent's output can still grow, see hub.Runs.Saved

	askAgain = time.Minute // after a question that nobody could see or answer
	runAll   = "run"       // the answers that are no routine's ID
	skipAll  = "skip"

	startCut = "the daemon ended while it started this run"

	saidLines = 10    // of an answer, in the conversation
	saidText  = 1_000 // characters
)

// routines starts the user's routines and follows their runs to the end.
type routines struct {
	hubs  *hubs
	all   *routine.Routines
	every time.Duration
	woken chan struct{}
	asks  prompter

	soon, askWait time.Duration // routineSoon and routineAskWait, but in tests

	// starting is held while a start by hand is saved and while a look lists the runs. So a
	// look that finds a run without an agent knows whether somebody is starting it.
	starting  sync.Mutex
	launching map[int64]bool // the runs by hand whose agents still start

	background sync.WaitGroup // the starts that go on after their callers left

	askAt       time.Time         // when the missed starts can be asked about again, only for askWhenMissed
	askFailures map[string]string // the logged ones, as askAt

	closing sync.Mutex
	closed  map[int64]miss // that the user closed the question about, by routine
}

// miss tells the missed starts of a routine from later ones.
type miss struct {
	first int64
	count int
}

func missOf(r routine.Routine) miss { return miss{r.Missed, r.MissedCount} }

func newRoutines(h *hubs) *routines {
	return &routines{
		hubs: h, all: routine.New(h.talk.store), every: routineEvery, woken: make(chan struct{}, 1),
		soon: routineSoon, askWait: routineAskWait,
		launching: map[int64]bool{}, askFailures: map[string]string{}, closed: map[int64]miss{},
	}
}

func (r *routines) run(ctx context.Context) {
	if r.hubs.talk.broken != nil {
		return
	}
	defer r.hubs.model.watch(r.woken)()
	var asking sync.WaitGroup
	defer asking.Wait()
	asking.Go(func() {
		for ctx.Err() == nil {
			r.askWhenMissed()
			select {
			case <-ctx.Done():
			case <-time.After(r.every):
			}
		}
	})
	failures := map[string]string{}
	for ctx.Err() == nil {
		if err := r.look(); ctx.Err() == nil {
			noteOnce(r.hubs.log, failures, "routines not up to date", err)
		}
		select {
		case <-ctx.Done():
		case <-r.woken:
		case <-time.After(r.every):
		}
	}
}

// look ends the runs that are over, and starts what is due.
func (r *routines) look() error {
	ctx := r.hubs.ctx
	r.starting.Lock()
	running, failed := r.all.Running(ctx)
	running = slices.DeleteFunc(running, func(run routine.Run) bool { return r.launching[run.ID] })
	r.starting.Unlock()
	for _, run := range running {
		if err := r.follow(run); err != nil {
			failed = errors.Join(failed, fmt.Errorf("run %d: %w", run.ID, err))
		}
	}
	// Before that, an agent or a tab that is coming back would be opened once more.
	if _, settled := r.hubs.settledPanes(); !settled {
		return failed
	}
	due, err := r.all.Due(ctx, r.hubs.talk.now())
	for _, start := range due {
		if r.begin(start) != nil { // the error can have a part of the prompt
			r.hubs.log.Warn("a routine didn't start, and its run says why", "routine", start.Routine.ID)
		}
	}
	return errors.Join(failed, err)
}

// start is for a start by hand, and waits until the agent has started or couldn't. ctx is
// that of the caller. The run is saved first, so a second start is refused at once.
func (r *routines) start(ctx context.Context, id int64) error {
	start, err := r.save(ctx, id)
	if err != nil {
		return err
	}
	return r.launchSaved(start)
}

// startSoon is start for a panel, which gets no keys while it waits: only for what fails
// quickly. The run says why it failed later.
func (r *routines) startSoon(ctx context.Context, id int64) error {
	start, err := r.save(ctx, id)
	if err != nil {
		return err
	}
	started := make(chan error, 1)
	r.background.Go(func() { started <- r.launchSaved(start) })
	select {
	case err := <-started:
		return err
	case <-time.After(r.soon):
		return nil
	}
}

func (r *routines) save(ctx context.Context, id int64) (routine.Start, error) {
	if err := ctx.Err(); err != nil {
		return routine.Start{}, err
	}
	if !r.hubs.model.status().Rex.Connected {
		return routine.Start{}, errNoRex
	}
	r.starting.Lock()
	defer r.starting.Unlock()
	start, err := r.all.Start(r.hubs.ctx, id, r.hubs.talk.now())
	if err != nil {
		return start, err
	}
	r.launching[start.Run.ID] = true
	r.hubs.talk.tell()
	return start, nil
}

func (r *routines) launchSaved(start routine.Start) error {
	defer func() {
		r.starting.Lock()
		defer r.starting.Unlock()
		delete(r.launching, start.Run.ID)
	}()
	return r.begin(start)
}

// missed gives the routines to ask about. One whose last run still goes can't start yet,
// so it's asked about later.
func (r *routines) missed() ([]routine.Routine, error) {
	all, err := r.all.List(r.hubs.ctx)
	return slices.DeleteFunc(all, func(one routine.Routine) bool {
		last, _ := lastRun(one)
		return one.MissedCount == 0 || last.State == routine.Running
	}), err
}

// askWhenMissed asks once about each missed start, when Rex has its panes back.
func (r *routines) askWhenMissed() {
	if r.hubs.talk.now().Before(r.askAt) {
		return
	}
	panes, settled := r.hubs.settledPanes()
	if !settled || len(panes) == 0 {
		return
	}
	missed, err := r.missed()
	r.closing.Lock()
	news := slices.ContainsFunc(missed, func(one routine.Routine) bool { return r.closed[one.ID] != missOf(one) })
	r.closing.Unlock()
	if err == nil && news {
		err = r.askMissed(panes[0].session)
	}
	if err != nil {
		r.askAt = r.hubs.talk.now().Add(askAgain)
	}
	if r.hubs.ctx.Err() == nil {
		noteOnce(r.hubs.log, r.askFailures, "missed routines not asked about", err)
	}
}

// askMissed asks what to do with the missed starts, until none is left or the user closes
// the question.
func (r *routines) askMissed(session string) error {
	for {
		missed, err := r.missed()
		if err != nil || len(missed) == 0 {
			return err
		}
		items := missedChoices(missed, r.hubs.talk.now())
		answer, err := r.asks.answer(r.hubs.ctx, "raptorpack_routines_missed", map[string]any{"items": items}, session)
		switch {
		case err != nil:
			return err
		case answer.Reason == "timeout":
			return errors.New("nobody answered the question")
		case answer.Choice == "":
			r.closing.Lock()
			for _, one := range missed {
				r.closed[one.ID] = missOf(one)
			}
			r.closing.Unlock()
			return nil
		}
		for _, one := range missed {
			if answer.Choice != runAll && answer.Choice != skipAll && answer.Choice != strconv.FormatInt(one.ID, 10) {
				continue
			}
			if r.settleMissed(one.ID, answer.Choice == skipAll) != nil { // the error can have a part of the prompt
				r.hubs.log.Warn("a missed routine wasn't started or skipped", "routine", one.ID)
			}
		}
	}
}

func missedChoices(missed []routine.Routine, now time.Time) []map[string]string {
	items := []map[string]string{
		{"id": runAll, "title": "Run all now", "subtitle": "One after the other"},
		{"id": skipAll, "title": "Skip all", "subtitle": "Forgets these missed starts"},
	}
	for _, one := range missed {
		items = append(items, map[string]string{
			"id": strconv.FormatInt(one.ID, 10), "title": "Run " + one.Name, "subtitle": "Missed " + missedWords(one, now),
		})
	}
	return items
}

// settleMissed does nothing for a routine that was deleted, switched off, or run while the
// question was open.
func (r *routines) settleMissed(id int64, skip bool) error {
	missed, err := r.missed()
	if err != nil || !slices.ContainsFunc(missed, func(one routine.Routine) bool { return one.ID == id }) {
		return err
	}
	if skip {
		defer r.hubs.talk.tell()
		return r.all.Skip(r.hubs.ctx, id)
	}
	return r.start(r.hubs.ctx, id)
}

// begin starts the agent of a saved run, or ends the run.
func (r *routines) begin(start routine.Start) error {
	err := r.launch(start)
	if err != nil {
		run := start.Run
		run.State, run.Error = routine.Failed, err.Error()
		err = errors.Join(err, r.all.End(r.hubs.ctx, run, r.hubs.talk.now()))
	}
	r.hubs.talk.tell()
	return err
}

// launch starts the agent of a run, or asks one that is there. The run gets the tab and its
// agent's ID first, so that the next daemon finds an agent that this one just started.
func (r *routines) launch(start routine.Start) error {
	h, one, run := r.hubs, start.Routine, start.Run
	h.mu.Lock()
	defer h.mu.Unlock()
	p := routineStart(one)
	command, err := hubCommand(p)
	if err != nil {
		return err
	}
	tab, err := h.routineTab(one)
	if err != nil {
		return err
	}
	who := talker{Caller: threads.Caller{Author: threads.Raptorpack, Tab: tab.ID, Run: run.ID}, name: one.Name}
	if one.Reuse {
		member, err := h.agentIn(tab.Tab, string(one.Agent))
		if err != nil {
			return err
		}
		if member.ID != 0 {
			run.Block = member.Block
			if err := r.all.Place(h.ctx, run, tab.RexID); err != nil {
				return err
			}
			_, err := h.talk.threads.Ask(h.ctx, who.Caller, 0, []string{member.Name}, askText(who, one.Prompt), h.talk.now())
			return err
		}
	}
	run.HubRun = hub.NewID(command.Agent)
	if err := r.all.Place(h.ctx, run, tab.RexID); err != nil {
		return err
	}
	request, note, err := h.startIn(run.HubRun, tab, who, command, p)
	if err == nil && one.Mode != hub.Oneshot && request == 0 {
		err = errors.New(note)
	}
	return err
}

func routineStart(r routine.Routine) wire.HubStart {
	return wire.HubStart{
		Agent: string(r.Agent), Task: r.Prompt, Mode: string(r.Mode), Model: r.Model, Folder: r.Folder, Timeout: r.Limit,
	}
}

// agentIn is the first idle agent of the kind in the tab, else the first, or the zero member.
func (h *hubs) agentIn(tab threads.Tab, kind string) (threads.Member, error) {
	members, err := h.talk.threads.Members(h.ctx, tab.ID)
	if err != nil {
		return threads.Member{}, err
	}
	var found []threads.Member
	var panes []wire.AgentPane
	for _, m := range members {
		for _, a := range h.model.status().Agents {
			if m.State == threads.Here && m.Agent == kind && a.BlockID == m.Block {
				found, panes = append(found, m), append(panes, a)
			}
		}
	}
	if found == nil {
		return threads.Member{}, nil
	}
	idle := slices.IndexFunc(h.adapters.withStates(h.ctx, panes), func(a wire.AgentPane) bool {
		return a.State == rex.PaneIdle || a.State == rex.PaneDone
	})
	return found[max(0, idle)], nil
}

// askText names the routine that asks, as its author is only raptorpack.
func askText(who talker, text string) string {
	if who.Author != threads.Raptorpack {
		return text
	}
	return who.name + ": " + text
}

// follow saves the end of a run, if it's over.
func (r *routines) follow(run routine.Run) error {
	var over bool
	var tab int64 // that is told of the end
	var err error
	switch {
	case run.Request != 0:
		over, err = r.requestEnd(&run)
	case run.HubRun != "":
		over, tab, err = r.hubEnd(&run)
	default:
		over, run.State, run.Error = true, routine.Failed, startCut
	}
	if err != nil || !over {
		return err
	}
	ctx, now := r.hubs.ctx, r.hubs.talk.now()
	defer r.hubs.talk.tell()
	if tab != 0 {
		list, err := r.all.List(ctx)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(list, func(one routine.Routine) bool { return one.ID == run.Routine }); i >= 0 {
			// Before the end is saved, as nothing would try it again after that.
			if _, err := r.hubs.talk.threads.Say(ctx, threads.Caller{Author: threads.Routine, Tab: tab}, 0, endText(list[i].Name, run), now); err != nil {
				return err
			}
		}
	}
	return r.all.End(ctx, run, now)
}

// endText is what the conversation gets of a oneshot.
func endText(name string, run routine.Run) string {
	text := cmp.Or(run.Answer, "ended without an answer")
	if run.State != routine.Done {
		name, text = name+" failed", run.Error
	}
	text = transcript.Mask(text) // before the cut, which can take the end that a credential is known by
	lines := strings.Split(text, "\n")
	short := []rune(strings.Join(lines[:min(len(lines), saidLines)], "\n"))
	if len(short) > saidText {
		short = short[:saidText-1]
	}
	if shown := string(short); shown != text {
		text = shown + "…"
	}
	return name + ": " + text
}

func (r *routines) requestEnd(run *routine.Run) (over bool, err error) {
	thread, err := r.hubs.talk.threads.ReadRequest(r.hubs.ctx, threads.Caller{Author: threads.User}, run.Request)
	if errors.Is(err, threads.ErrNoRequest) {
		run.State, run.Error = routine.Failed, "its request isn't there anymore"
		return true, nil
	}
	if err != nil {
		return false, err
	}
	var state threads.RequestState
	note, closed := "", false
	for _, p := range thread.Posts {
		for _, asked := range p.Requests {
			if asked.ID == run.Request {
				state, closed = asked.State, asked.Closed
			}
		}
		switch p.Kind {
		case threads.KindAnswer:
			run.Answer = p.Text
		case threads.KindNote:
			note = p.Text // the last one says why it failed or expired
		}
	}
	if run.HubRun == "" && state.Open() && closed && r.hubs.paneGone(run.Block) { // the Hub sees to its own
		// Or an agent that takes over the name would still get it.
		if err := r.hubs.talk.threads.Cancel(r.hubs.ctx, threads.Caller{Author: threads.Raptorpack}, run.Request, r.hubs.talk.now()); err != nil {
			return false, err
		}
		run.State, run.Error = routine.Failed, "its agent's pane was closed"
		return true, nil
	}
	switch state {
	case threads.Answered:
		run.State = routine.Done
	case threads.Failed, threads.Expired:
		run.State, run.Error = routine.Failed, note
	case threads.Cancelled:
		run.State, run.Error = routine.Failed, "its request was cancelled"
	}
	return !state.Open(), nil
}

// paneGone tells whether a pane was closed for good.
func (h *hubs) paneGone(block string) bool {
	panes, settled := h.settledPanes()
	return settled && !slices.ContainsFunc(panes, func(p rexPane) bool { return p.block == block })
}

// settledPanes also tells whether these are all panes. For a while after a restart, Rex can
// still bring some back.
func (h *hubs) settledPanes() (panes []rexPane, settled bool) {
	h.settling.Lock()
	defer h.settling.Unlock()
	now := h.model.allPanes()
	return now.panes, now.connected && now.instance == h.instance && !h.talk.now().Before(h.restoredBy)
}

// hubEnd also gives the tab of the ended Hub run.
func (r *routines) hubEnd(run *routine.Run) (over bool, tab int64, err error) {
	h := r.hubs
	ended, err := h.runs.Get(h.ctx, run.HubRun)
	switch {
	case errors.Is(err, hub.ErrNoRun):
		run.State, run.Error = routine.Failed, "its Hub run isn't there anymore"
		return true, 0, nil
	case err == nil && ended.Mode != hub.Oneshot: // it would have a request
		run.State, run.Error = routine.Failed, cmp.Or(ended.Error, startCut)
		return true, 0, nil
	case err != nil || ended.Status == hub.Running || ended.Status == hub.Stopped && ended.StoppedBy == "":
		return false, 0, err
	case (ended.Status == hub.Stopped || ended.Status == hub.Timeout) && h.talk.now().Sub(time.Unix(ended.Ended, 0)) < lateOutput:
		return false, 0, nil
	}
	saved := h.runs.Saved(ended)
	if ended.Status == hub.Done {
		run.State, run.Answer = routine.Done, saved
		return true, ended.Tab, nil
	}
	run.State, run.Error = routine.Failed, hubFailure(ended)
	if h.runs.AnswerFile(ended) != "" {
		run.Answer = saved
	} else if saved != "" {
		run.Error += ": " + saved
	}
	return true, ended.Tab, nil
}

func hubFailure(run hub.Run) string {
	switch {
	case run.Status == hub.Timeout:
		return "it reached its time limit"
	case run.StoppedBy == hub.ByUser:
		return "its pane was closed"
	case run.StoppedBy == hub.ByRex:
		return "Rex ended during the run"
	case run.Status == hub.Stopped:
		return "it was stopped"
	case run.Error != "":
		return run.Error
	case run.ExitCode != nil:
		return fmt.Sprintf("the agent ended with the code %d", *run.ExitCode)
	}
	return "the agent failed"
}
