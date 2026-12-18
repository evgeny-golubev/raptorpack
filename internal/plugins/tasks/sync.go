package tasks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// fetchEvery is how often a shown tab fetches when nothing changed elsewhere.
	fetchEvery = 60 * time.Second
	// pollEvery is how often a tab reads the state file, for changed_at while shown.
	pollEvery = 5 * time.Second
	// historyDays of completed tasks are fetched, for Done today and recurring tasks.
	historyDays = 60
	// pendingPrefix starts the ID of a task that is shown but not yet added.
	pendingPrefix = "pending "
)

var errNotAdded = errors.New("the task wasn't added")

type opKind int

const (
	opAdd opKind = iota
	opUpdate
	opMove
	opDelete
)

// op is a change. It is shown on top of the fetched lists from the start, and
// stays there after it is sent until a fetch has it; a failed one is dropped,
// which undoes it in the view.
type op struct {
	kind                 opKind
	listID, id, toListID string // id is the pending ID of an added task
	t                    task   // the added task
	previous             string
	c                    change
	sent                 bool
	// The report of the task that the tab had read when it queued a completion.
	report    string
	hasReport bool
}

func (o *op) label() string {
	switch {
	case o.kind == opAdd:
		return "Adding the task"
	case o.kind == opMove:
		return "Moving the task"
	case o.kind == opDelete:
		return "Deleting the task"
	case o.c.Status != nil && *o.c.Status == statusCompleted:
		return "Marking the task done"
	case o.c.Status != nil:
		return "Marking the task not done"
	}
	return "Changing the task"
}

// syncView is what a tab shows from a syncer. Lists are the caller's own; the
// maps of Saved are shared and must not be changed.
type syncView struct {
	Lists     []list // nil before the first good fetch; a task not yet saved is Pending
	Err       error  // the last fetch's error, which may be ErrSignIn or ErrNotSetUp
	Notice    string // the last failed change or sign-in, with its reason, until the next change
	LoggingIn bool
	Saved     savedState // the state file as last read or written
}

// syncer keeps a provider's lists for one tab. It fetches them every
// fetchEvery while shown, at once when the state file's changed_at changes,
// and after its own changes, which it shows at once and sends in order. While
// hidden, it fetches only after its changes and for an agent's report. One
// goroutine does all provider calls but Login, so a fetch never overlaps a
// change. Its methods are safe from any goroutine.
type syncer struct {
	provider  Provider
	statePath string
	ctx       context.Context // of the changes
	cancel    context.CancelFunc
	quit      context.Context // of the fetches and sign-ins, which Drain ends at once
	stop      context.CancelFunc
	done      sync.WaitGroup
	ran       chan struct{} // closed when run returns
	wake      chan struct{}
	changed   chan struct{}

	mu        sync.Mutex
	base      []list            // the last good fetch
	ops       []*op             // the changes that base may lack, in order
	sending   *op               // the change being sent
	lost      []*op             // the changes that failed once Drain began
	ids       map[string]string // a task's earlier ID → its next one
	pending   int               // pending IDs given so far
	err       error
	notice    string
	saved     savedState
	seen      int64 // the changed_at last seen or written
	asked     int64 // the changed_at as the last good fetch started
	fetchedAt time.Time
	wantFetch bool
	visible   bool
	loggingIn bool
}

// newSyncer starts a syncer for a provider and its state file. It fetches once
// it is shown; Drain and Close end it.
func newSyncer(p Provider, statePath string) *syncer {
	ctx, cancel := context.WithCancel(context.Background())
	quit, stop := context.WithCancel(ctx)
	s := &syncer{
		provider: p, statePath: statePath, ctx: ctx, cancel: cancel, quit: quit, stop: stop,
		ran: make(chan struct{}), wake: make(chan struct{}, 1), changed: make(chan struct{}, 1),
		ids: map[string]string{}, saved: readState(statePath),
	}
	s.seen, s.asked = s.saved.ChangedAt, s.saved.ChangedAt
	s.done.Go(s.run)
	return s
}

// Drain ends a fetch or sign-in at once, and sends the changes still queued,
// with their state writes, until none is left or limit passes. Then it cuts
// off the one being sent, and writes to log each change it didn't send.
func (s *syncer) Drain(limit time.Duration, log io.Writer) {
	s.stop()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-s.ran:
	case <-timer.C:
		s.cancel()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.lost {
		s.logLost(log, o, "failed")
	}
	for _, o := range s.ops {
		switch {
		case o.sent:
		case o == s.sending:
			s.logLost(log, o, "was cut off, and may have been done all the same")
		default:
			s.logLost(log, o, "wasn't sent")
		}
	}
}

// logLost names a change by its IDs alone, as the log is no place for a task.
func (s *syncer) logLost(log io.Writer, o *op, what string) {
	task := "a new task"
	if id := s.resolve(o.id); !pendingID(id) {
		task = "the task " + id
	}
	_, _ = fmt.Fprintf(log, "The plugin ended, and a change %s: %s, %s in the list %s\n", what, o.label(), task, o.listID)
}

// Close stops the syncer and waits for its provider calls to end. Changes not
// yet sent are lost, so Drain comes first.
func (s *syncer) Close() {
	s.cancel()
	s.done.Wait()
}

// Changed gives a value when the view changed outside the syncer's methods,
// after a fetch, a sent or failed change, or a sign-in.
func (s *syncer) Changed() <-chan struct{} { return s.changed }

func (s *syncer) View() syncView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return syncView{Lists: s.shown(), Err: s.err, Notice: s.notice, LoggingIn: s.loggingIn, Saved: s.saved}
}

// SetVisible starts or stops the fetches every fetchEvery and on changed_at.
// Changes are sent, and the state file read, either way.
func (s *syncer) SetVisible(visible bool) {
	s.mu.Lock()
	s.visible = visible
	s.mu.Unlock()
	s.poke()
}

// Refresh fetches the lists as soon as the changes before are sent.
func (s *syncer) Refresh() {
	s.mu.Lock()
	s.wantFetch = true
	s.mu.Unlock()
	s.poke()
}

// Login asks the user to sign in, in the background, and fetches afterwards.
func (s *syncer) Login() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loggingIn {
		return
	}
	s.loggingIn, s.notice = true, ""
	s.done.Go(func() {
		err := s.provider.Login(s.quit)
		if s.quit.Err() != nil {
			return
		}
		s.mu.Lock()
		s.loggingIn, s.wantFetch = false, true
		if err != nil {
			s.notice = upperFirst(errLine(err))
		}
		s.mu.Unlock()
		s.poke()
		s.signal()
	})
}

// ChangeState changes the state file with changeState, and shows the result.
func (s *syncer) ChangeState(update func(*savedState)) error {
	st, err := changeState(s.statePath, update)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.saved = st
	s.mu.Unlock()
	return nil
}

// Resolve gives a task's current ID for an ID it had, such as a pending one.
func (s *syncer) Resolve(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolve(id)
}

// Add shows t in a list at once, after the task previous, else after its
// parent, else first, and sends it. t.Parent and previous may be pending IDs.
// It gives t's pending ID, which Resolve turns into the real one once added.
func (s *syncer) Add(listID string, t task, previous string) string {
	s.mu.Lock()
	s.pending++
	id := pendingPrefix + strconv.Itoa(s.pending)
	s.mu.Unlock()
	s.enqueue(&op{kind: opAdd, listID: listID, id: id, t: t, previous: previous})
	return id
}

// Update, Move and Delete show the change at once and send it. The task is in
// the list listID as the view shows it, and its ID may be a pending one. A
// completion drops the task's report that the tab has now, once it is sent.
func (s *syncer) Update(listID, id string, c change) {
	o := &op{kind: opUpdate, listID: listID, id: id, c: c}
	if c.Status != nil && *c.Status == statusCompleted {
		s.mu.Lock()
		o.report, o.hasReport = s.saved.Proposals[s.resolve(id)]
		s.mu.Unlock()
	}
	s.enqueue(o)
}

// UpdateSettled is Update for the completion of a report that y took out
// already. It drops no report, as one the tab has now came since.
func (s *syncer) UpdateSettled(listID, id string, c change) {
	s.enqueue(&op{kind: opUpdate, listID: listID, id: id, c: c})
}

func (s *syncer) Move(listID, id, toListID string) {
	s.enqueue(&op{kind: opMove, listID: listID, id: id, toListID: toListID})
}

func (s *syncer) Delete(listID, id string) {
	s.enqueue(&op{kind: opDelete, listID: listID, id: id})
}

func (s *syncer) enqueue(o *op) {
	s.mu.Lock()
	s.ops, s.notice = append(s.ops, o), ""
	s.mu.Unlock()
	s.poke()
}

func (s *syncer) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *syncer) signal() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *syncer) run() {
	defer close(s.ran)
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for s.quit.Err() == nil {
		s.poll()
		for s.ctx.Err() == nil && s.sendNext() {
		}
		if s.quit.Err() == nil && s.takeFetch() {
			s.fetch()
			continue
		}
		select {
		case <-s.quit.Done():
		case <-tick.C:
		case <-s.wake:
		}
	}
	for s.ctx.Err() == nil && s.sendNext() {
	}
}

// poll reads the state file, also while hidden for an agent's report on the
// badge. While shown, it asks for a fetch when another process changed tasks or
// fetchEvery passed. While hidden, once it has fetched, it asks for one only for
// a report of a task that the last fetch lacks, such as one an agent just added.
// It stops at the first good fetch since that changed_at, so a report of a task
// that is gone doesn't fetch every time, and after a failed fetch it tries again
// once fetchEvery passed. A process for actions alone is never shown, so it
// never fetches.
func (s *syncer) poll() {
	st := readState(s.statePath)
	s.mu.Lock()
	news := !reflect.DeepEqual(st, s.saved)
	s.saved = st
	// seen stays while hidden, so a change read then fetches once shown.
	if s.visible && (st.ChangedAt != s.seen || time.Since(s.fetchedAt) >= fetchEvery) {
		s.seen, s.wantFetch = st.ChangedAt, true
	} else if !s.visible && !s.fetchedAt.IsZero() && st.ChangedAt != s.asked && s.lacksReported(st) &&
		(s.err == nil || time.Since(s.fetchedAt) >= fetchEvery) {
		s.wantFetch = true
	}
	s.mu.Unlock()
	if news {
		s.signal()
	}
}

// lacksReported tells whether st has a report of a task that isn't open in the
// last fetch.
func (s *syncer) lacksReported(st savedState) bool {
	open := map[string]bool{}
	for _, l := range s.base {
		for _, t := range l.Tasks {
			open[t.ID] = t.Status != statusCompleted
		}
	}
	for id := range st.Proposals {
		if !open[id] {
			return true
		}
	}
	return false
}

func (s *syncer) takeFetch() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := s.wantFetch
	s.wantFetch = false
	return want
}

// fetch takes the provider's lists. The changes sent before it are in them, as
// the same goroutine sent them, so only the ones not yet sent stay on top.
func (s *syncer) fetch() {
	now := time.Now()
	s.mu.Lock()
	s.fetchedAt = now
	s.mu.Unlock()
	before := readState(s.statePath).ChangedAt
	lists, err := s.provider.Tasks(s.quit, addDays(day(now).Format(dateLayout), -historyDays))
	if s.quit.Err() != nil {
		return
	}
	var st savedState
	var stateErr error
	stale := false
	if err == nil {
		st, stateErr = changeState(s.statePath, func(st *savedState) {
			// A task added and reported meanwhile may be missing from lists,
			// which would drop its report, so the next fetch notes them instead.
			if stale = st.ChangedAt != before; !stale {
				st.noteMoves(lists, now)
			}
		})
	}
	s.mu.Lock()
	s.err = err
	s.wantFetch = s.wantFetch || stale
	if err == nil {
		s.asked = before
		s.base = lists
		s.ops = slices.DeleteFunc(s.ops, func(o *op) bool { return o.sent })
		s.noteState(st, stateErr)
	}
	s.mu.Unlock()
	s.signal()
}

// sendNext sends the first change not yet sent, and tells whether there was one.
func (s *syncer) sendNext() bool {
	s.mu.Lock()
	i := slices.IndexFunc(s.ops, func(o *op) bool { return !o.sent })
	if i < 0 {
		s.mu.Unlock()
		return false
	}
	o := s.ops[i]
	s.sending = o
	id, previous, t := s.resolve(o.id), s.resolve(o.previous), o.t
	t.Parent = s.resolve(t.Parent)
	s.mu.Unlock()

	var newID string
	var err error
	switch {
	case o.kind != opAdd && pendingID(id), pendingID(t.Parent):
		err = errNotAdded
	case o.kind == opAdd:
		if pendingID(previous) {
			previous = ""
		}
		newID, err = s.provider.Add(s.ctx, o.listID, t, previous)
	case o.kind == opUpdate:
		err = s.provider.Update(s.ctx, o.listID, id, o.c)
	case o.kind == opMove:
		// Under the lock before the move, as another sidecar may fetch while
		// the task is under neither ID.
		if _, err = changeState(s.statePath, func(st *savedState) { st.Moving[id] = time.Now().Unix() }); err == nil {
			newID, err = s.provider.Move(s.ctx, o.listID, id, o.toListID)
		}
	default:
		err = s.provider.Delete(s.ctx, o.listID, id)
	}
	// A change done as the context ended is saved all the same.
	if err != nil && s.ctx.Err() != nil {
		return false
	}
	if newID == id {
		newID = ""
	}

	// changed_at tells the other sidecars to fetch. The task's records follow
	// it to its new ID before the next fetch's noteMoves would drop them.
	var st savedState
	var stateErr error
	if err == nil {
		st, stateErr = changeState(s.statePath, func(st *savedState) {
			if newID != "" {
				st.rekey(id, newID)
			}
			delete(st.Moving, id)
			// A recurring reminder may stay open with its ID once completed. A
			// report that came since the completion was queued stays.
			if note, ok := st.Proposals[id]; ok && o.hasReport && note == o.report {
				delete(st.Proposals, id)
			}
			st.markChanged(time.Now())
		})
	}
	s.mu.Lock()
	s.sending = nil
	if err != nil {
		s.ops = slices.DeleteFunc(s.ops, func(x *op) bool { return x == o })
		if s.quit.Err() != nil {
			s.lost = append(s.lost, o)
		}
		// The failed add before it has the notice that says why.
		if !errors.Is(err, errNotAdded) {
			s.notice = o.label() + " failed: " + errLine(err)
		}
	} else {
		o.sent = true
		if newID != "" {
			delete(s.ids, newID)
			s.ids[id] = newID
		}
		s.noteState(st, stateErr)
		if stateErr == nil {
			s.seen = st.ChangedAt
		}
	}
	s.wantFetch = true
	s.mu.Unlock()
	s.signal()
	return true
}

// noteState keeps the state file as written, or says why it wasn't.
func (s *syncer) noteState(st savedState, err error) {
	if err != nil {
		s.notice = stateNotice(err)
		return
	}
	s.saved = st
}

func stateNotice(err error) string { return "Saving the state failed: " + errLine(err) }

// resolve follows id to the task's current ID. ids has no cycle, as recording
// an ID removes the one going out of the new ID.
func (s *syncer) resolve(id string) string {
	for {
		next, ok := s.ids[id]
		if !ok {
			return id
		}
		id = next
	}
}

func pendingID(id string) bool { return strings.HasPrefix(id, pendingPrefix) }

// shown is the fetched lists with the changes on top.
func (s *syncer) shown() []list {
	if s.base == nil {
		return nil
	}
	lists := make([]list, len(s.base))
	for i, l := range s.base {
		l.Tasks = slices.Clone(l.Tasks)
		for j := range l.Tasks {
			l.Tasks[j].ID, l.Tasks[j].Parent = s.resolve(l.Tasks[j].ID), s.resolve(l.Tasks[j].Parent)
		}
		lists[i] = l
	}
	today := day(time.Now()).Format(dateLayout)
	for _, o := range s.ops {
		s.apply(lists, o, today)
	}
	return lists
}

func (s *syncer) apply(lists []list, o *op, today string) {
	id := s.resolve(o.id)
	switch o.kind {
	case opAdd:
		l, _ := locateTask(lists, o.listID, "")
		if l == nil {
			return
		}
		t := o.t
		t.ID, t.Parent, t.Status, t.Pending = id, s.resolve(t.Parent), statusOpen, !o.sent
		after := s.resolve(o.previous)
		if after == "" {
			after = t.Parent
		}
		at := 0
		if i := slices.IndexFunc(l.Tasks, func(x task) bool { return x.ID == after }); after != "" && i >= 0 {
			at = i + 1
		}
		l.Tasks = slices.Insert(l.Tasks, at, t)
	case opUpdate:
		if l, i := locateTask(lists, "", id); l != nil {
			t := &l.Tasks[i]
			t.applyChange(o.c, today)
			t.Pending = t.Pending || !o.sent
		}
	case opMove:
		from, i := locateTask(lists, "", id)
		to, _ := locateTask(lists, o.toListID, "")
		if from == nil || to == nil {
			return
		}
		t := from.Tasks[i]
		t.Pending = t.Pending || !o.sent
		from.Tasks = slices.Delete(from.Tasks, i, i+1)
		to.Tasks = append(to.Tasks, t)
	case opDelete:
		if l, i := locateTask(lists, "", id); l != nil {
			l.Tasks = slices.Delete(l.Tasks, i, i+1)
		}
	}
}

// locateTask finds the list with listID, or else the list and index of the task
// with id.
func locateTask(lists []list, listID, id string) (*list, int) {
	for i := range lists {
		if listID != "" && lists[i].ID == listID {
			return &lists[i], -1
		}
		if id == "" {
			continue
		}
		if j := slices.IndexFunc(lists[i].Tasks, func(t task) bool { return t.ID == id }); j >= 0 {
			return &lists[i], j
		}
	}
	return nil, -1
}

func (t *task) applyChange(c change, today string) {
	if c.Title != nil {
		t.Title = *c.Title
	}
	if c.Due != nil {
		t.Due = *c.Due
	}
	if c.Notes != nil {
		t.Notes = *c.Notes
	}
	if c.Priority != nil {
		t.Priority = *c.Priority
	}
	if c.Status != nil {
		t.Status, t.Completed = *c.Status, ""
		if t.Status == statusCompleted {
			t.Completed = today
		}
	}
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
