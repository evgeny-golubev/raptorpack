package tasks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// fakeProvider keeps lists in memory and records its calls. A call whose kind
// has a hold waits for a value from it; a failing kind fails every call.
type fakeProvider struct {
	mu       sync.Mutex
	lists    []list
	calls    []string
	fails    map[string]error
	holds    map[string]chan struct{}
	newIDs   int
	loginErr error
	onMove   func() // runs under the lock once a move is done
}

func newFakeProvider(lists ...list) *fakeProvider {
	return &fakeProvider{lists: lists, fails: map[string]error{}, holds: map[string]chan struct{}{}}
}

func (f *fakeProvider) hold(kind string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holds[kind] = make(chan struct{})
	return f.holds[kind]
}

func (f *fakeProvider) fail(kind string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.fails, kind)
	} else {
		f.fails[kind] = err
	}
}

func (f *fakeProvider) edit(edit func(lists []list)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit(f.lists)
}

func (f *fakeProvider) takeCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls
	f.calls = nil
	return calls
}

// call records a call, waits while its kind is held, and then runs it under the
// lock unless its kind fails.
func (f *fakeProvider) call(ctx context.Context, kind, text string, run func()) error {
	f.mu.Lock()
	f.calls = append(f.calls, strings.TrimSpace(kind+" "+text))
	hold := f.holds[kind]
	f.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fails[kind]; err != nil {
		return err
	}
	run()
	return nil
}

func (f *fakeProvider) find(id string) (*list, int) {
	return locateTask(f.lists, "", id)
}

func (f *fakeProvider) newID(prefix string) string {
	f.newIDs++
	return prefix + "-" + strconv.Itoa(f.newIDs)
}

func (f *fakeProvider) Tasks(ctx context.Context, since string) ([]list, error) {
	var lists []list
	err := f.call(ctx, "tasks", "", func() {
		for _, l := range f.lists {
			l.Tasks = slices.Clone(l.Tasks)
			lists = append(lists, l)
		}
	})
	return lists, err
}

func (f *fakeProvider) Add(ctx context.Context, listID string, t task, previous string) (string, error) {
	var id string
	err := f.call(ctx, "add", fmt.Sprintf("%s %s parent=%s previous=%s", listID, t.Title, t.Parent, previous), func() {
		l, _ := locateTask(f.lists, listID, "")
		after := previous
		if after == "" {
			after = t.Parent
		}
		at := 0
		if _, i := f.find(after); after != "" && i >= 0 {
			at = i + 1
		}
		id = f.newID("real")
		t.ID, t.Status = id, statusOpen
		l.Tasks = slices.Insert(l.Tasks, at, t)
	})
	return id, err
}

func (f *fakeProvider) Update(ctx context.Context, listID, id string, c change) error {
	return f.call(ctx, "update", listID+" "+id, func() {
		if l, i := f.find(id); l != nil {
			l.Tasks[i].applyChange(c, "today")
		}
	})
}

func (f *fakeProvider) Move(ctx context.Context, listID, id, toListID string) (string, error) {
	var newID string
	err := f.call(ctx, "move", listID+" "+id+" "+toListID, func() {
		from, i := f.find(id)
		to, _ := locateTask(f.lists, toListID, "")
		t := from.Tasks[i]
		from.Tasks = slices.Delete(from.Tasks, i, i+1)
		newID = f.newID("moved")
		t.ID = newID
		to.Tasks = append(to.Tasks, t)
		if f.onMove != nil {
			f.onMove()
		}
	})
	return newID, err
}

func (f *fakeProvider) Delete(ctx context.Context, listID, id string) error {
	return f.call(ctx, "delete", listID+" "+id, func() {
		if l, i := f.find(id); l != nil {
			l.Tasks = slices.Delete(l.Tasks, i, i+1)
		}
	})
}

func (f *fakeProvider) Login(ctx context.Context) error {
	err := f.call(ctx, "login", "", func() {})
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		err = f.loginErr
	}
	if err == nil {
		delete(f.fails, "tasks")
	}
	return err
}

// shownTasks writes lists as "list: task, task; list: …", with * after a
// pending task and x after a completed one.
func shownTasks(lists []list) string {
	var parts []string
	for _, l := range lists {
		var names []string
		for _, t := range l.Tasks {
			name := t.ID + " " + t.Title
			if t.Pending {
				name += "*"
			}
			if t.Status == statusCompleted {
				name += " x"
			}
			names = append(names, name)
		}
		parts = append(parts, l.ID+": "+strings.Join(names, ", "))
	}
	return strings.Join(parts, "; ")
}

func syncLists() []list {
	return []list{
		{ID: "l1", Title: "Inbox", Tasks: []task{
			{ID: "t1", Title: "Write", Status: statusOpen},
			{ID: "t2", Title: "Read", Status: statusOpen},
		}},
		{ID: "l2", Title: "Work"},
	}
}

// syncTest runs test in a bubble of fake time, with a syncer that the first
// fetch has shown.
func syncTest(t *testing.T, test func(t *testing.T, f *fakeProvider, s *syncer, path string)) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), RemindersStateFile)
	synctest.Test(t, func(t *testing.T) {
		f := newFakeProvider(syncLists()...)
		s := newSyncer(f, path)
		defer s.Close()
		s.SetVisible(true)
		synctest.Wait()
		if calls := f.takeCalls(); !slices.Equal(calls, []string{"tasks"}) {
			t.Fatalf("calls at the start: %q", calls)
		}
		test(t, f, s, path)
	})
}

func expectShown(t *testing.T, s *syncer, want string) {
	t.Helper()
	if got := shownTasks(s.View().Lists); got != want {
		t.Errorf("shown:\n%s\nwant:\n%s", got, want)
	}
}

func expectCalls(t *testing.T, f *fakeProvider, want ...string) {
	t.Helper()
	if got := f.takeCalls(); !slices.Equal(got, want) {
		t.Errorf("calls:\n%q\nwant:\n%q", got, want)
	}
}

func TestSyncSendsInOrder(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		expectShown(t, s, "l1: t1 Write, t2 Read; l2: ")
		release := f.hold("add")
		id := s.Add("l1", task{Title: "Plan"}, "")
		s.Update("l1", id, change{Title: ptr("Plan it")})
		step := s.Add("l1", task{Title: "Step", Parent: id}, "")
		s.Move("l1", "t1", "l2")
		s.Delete("l1", "t2")
		s.Update("l2", "t1", change{Status: ptr(statusCompleted)})
		expectShown(t, s, "l1: pending 1 Plan it*, pending 2 Step*; l2: t1 Write* x")
		synctest.Wait()
		expectCalls(t, f, "add l1 Plan parent= previous=")
		if got := s.Resolve(id); got != id {
			t.Errorf("the ID while adding: %q", got)
		}

		close(release)
		synctest.Wait()
		expectCalls(t, f,
			"update l1 real-1",
			"add l1 Step parent=real-1 previous=",
			"move l1 t1 l2",
			"delete l1 t2",
			"update l2 moved-3",
			"tasks")
		expectShown(t, s, "l1: real-1 Plan it, real-2 Step; l2: moved-3 Write x")
		if got := s.Resolve(id) + " " + s.Resolve(step) + " " + s.Resolve("t1"); got != "real-1 real-2 moved-3" {
			t.Errorf("new IDs: %q", got)
		}
		if v := s.View(); v.Notice != "" || v.Err != nil {
			t.Errorf("notice %q, error %v", v.Notice, v.Err)
		}
		select {
		case <-s.Changed():
		default:
			t.Error("not told to draw again")
		}
	})
}

func TestSyncFailedChangeIsUndone(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		// Offline, so no fetch restores the view.
		f.fail("tasks", errors.New("no network"))
		f.fail("update", errors.New("HTTP 500\n<html>"))
		s.Update("l1", "t1", change{Title: ptr("Written")})
		synctest.Wait()
		expectCalls(t, f, "update l1 t1", "tasks")
		expectShown(t, s, "l1: t1 Write, t2 Read; l2: ")
		v := s.View()
		if v.Notice != "Changing the task failed: HTTP 500" || v.Err == nil || v.Err.Error() != "no network" {
			t.Errorf("notice %q, error %v", v.Notice, v.Err)
		}

		// A step of a task that wasn't added fails without a call.
		f.fail("add", errors.New("list is gone"))
		id := s.Add("l1", task{Title: "Plan"}, "t1")
		s.Add("l1", task{Title: "Step", Parent: id}, "")
		s.Update("l1", id, change{Status: ptr(statusCompleted)})
		expectShown(t, s, "l1: t1 Write, pending 1 Plan* x, pending 2 Step*, t2 Read; l2: ")
		synctest.Wait()
		expectCalls(t, f, "add l1 Plan parent= previous=t1", "tasks")
		expectShown(t, s, "l1: t1 Write, t2 Read; l2: ")
		if v := s.View(); v.Notice != "Adding the task failed: list is gone" {
			t.Errorf("notice %q", v.Notice)
		}

		f.fail("update", nil)
		s.Update("l1", "t2", change{Due: ptr("2000-01-05")})
		synctest.Wait()
		expectCalls(t, f, "update l1 t2", "tasks")
		if v := s.View(); v.Notice != "" || v.Lists[0].Tasks[1].Due != "2000-01-05" || v.Lists[0].Tasks[1].Pending {
			t.Errorf("notice %q, lists %+v", v.Notice, v.Lists)
		}
	})
}

func TestSyncFetchDuringChange(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		// A fetch asked for while a change is sent waits for it.
		release := f.hold("update")
		s.Update("l1", "t1", change{Title: ptr("Written")})
		synctest.Wait()
		s.Refresh()
		time.Sleep(fetchEvery)
		synctest.Wait()
		expectCalls(t, f, "update l1 t1")
		expectShown(t, s, "l1: t1 Written*, t2 Read; l2: ")
		release <- struct{}{}
		synctest.Wait()
		expectCalls(t, f, "tasks")
		expectShown(t, s, "l1: t1 Written, t2 Read; l2: ")

		// A change made during a fetch stays on top of what it brings.
		fetching := f.hold("tasks")
		s.Refresh()
		synctest.Wait()
		f.edit(func(lists []list) { lists[1].Tasks = []task{{ID: "t3", Title: "Elsewhere", Status: statusOpen}} })
		s.Update("l1", "t2", change{Title: ptr("Read again")})
		synctest.Wait()
		expectShown(t, s, "l1: t1 Written, t2 Read again*; l2: ")
		fetching <- struct{}{}
		synctest.Wait()
		expectShown(t, s, "l1: t1 Written, t2 Read again*; l2: t3 Elsewhere")
		release <- struct{}{}
		fetching <- struct{}{}
		synctest.Wait()
		expectCalls(t, f, "tasks", "update l1 t2", "tasks")
		expectShown(t, s, "l1: t1 Written, t2 Read again; l2: t3 Elsewhere")
	})
}

func TestSyncFetchKeepsNewReport(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		// An agent adds a task and reports it done while a fetch that lacks it runs.
		fetching := f.hold("tasks")
		s.Refresh()
		synctest.Wait()
		if _, err := changeState(path, func(st *savedState) {
			st.Proposals["t3"] = "shipped"
			st.markChanged(time.Now())
		}); err != nil {
			t.Fatal(err)
		}
		fetching <- struct{}{}
		synctest.Wait()
		if got := readState(path).Proposals; got["t3"] != "shipped" {
			t.Errorf("the fetch dropped the report: %v", got)
		}
		f.edit(func(lists []list) { lists[1].Tasks = []task{{ID: "t3", Title: "New", Status: statusOpen}} })
		fetching <- struct{}{}
		synctest.Wait()
		expectCalls(t, f, "tasks", "tasks")
		expectShown(t, s, "l1: t1 Write, t2 Read; l2: t3 New")
		if got := readState(path); got.Proposals["t3"] != "shipped" || got.Dues["t3"] != "" || len(got.Dues) != 3 {
			t.Errorf("state after the next fetch %+v", got)
		}
	})
}

func TestSyncCompletionDropsReport(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		// A recurring reminder may stay open once completed, so the report goes
		// with the completion, before any fetch.
		if err := s.ChangeState(func(st *savedState) { st.Proposals["t1"], st.Proposals["t2"] = "done", "read" }); err != nil {
			t.Fatal(err)
		}
		fetched := f.hold("tasks")
		s.Update("l1", "t1", change{Status: ptr(statusCompleted)})
		s.Update("l1", "t2", change{Title: ptr("Read more")})
		synctest.Wait()
		expectCalls(t, f, "update l1 t1", "update l1 t2", "tasks")
		if got := readState(path).Proposals; len(got) != 1 || got["t2"] != "read" {
			t.Errorf("reports after the completion %v", got)
		}

		close(fetched)
		synctest.Wait()
		expectCalls(t, f)

		// But not one that came while the completion was sent.
		release := f.hold("update")
		s.Update("l1", "t2", change{Status: ptr(statusCompleted)})
		synctest.Wait()
		if _, err := changeState(path, func(st *savedState) { st.Proposals["t2"] = "read again" }); err != nil {
			t.Fatal(err)
		}
		f.hold("tasks")
		close(release)
		synctest.Wait()
		expectCalls(t, f, "update l1 t2", "tasks")
		if got := readState(path).Proposals; got["t2"] != "read again" {
			t.Errorf("the completion dropped the newer report: %v", got)
		}
	})
}

func TestSyncSettledCompletionKeepsReport(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		// y took the report out, and an agent's new one is read before the
		// completion is queued: only y's report was confirmed.
		if _, err := changeState(path, func(st *savedState) { st.Proposals["t1"] = "again" }); err != nil {
			t.Fatal(err)
		}
		time.Sleep(pollEvery)
		synctest.Wait()
		f.takeCalls()
		f.hold("tasks")
		s.UpdateSettled("l1", "t1", change{Status: ptr(statusCompleted)})
		synctest.Wait()
		expectCalls(t, f, "update l1 t1", "tasks")
		if got := readState(path).Proposals; got["t1"] != "again" {
			t.Errorf("the completion dropped the report that came after y: %v", got)
		}
	})
}

func TestSyncNewIDKeepsRecords(t *testing.T) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), RemindersStateFile)
	synctest.Test(t, func(t *testing.T) {
		today := day(time.Now()).Format(dateLayout)
		lists := syncLists()
		lists[0].Tasks[0].Due = "2000-02-01"
		if _, err := changeState(path, func(st *savedState) {
			st.Dues["t1"], st.Moves["t1"], st.Proposals["t1"] = "1999-12-01", 3, "shipped"
			st.Snoozed["slip t1"], st.Snoozed["review"] = today, today
		}); err != nil {
			t.Fatal(err)
		}
		f := newFakeProvider(lists...)
		s := newSyncer(f, path)
		defer s.Close()
		s.SetVisible(true)
		synctest.Wait()
		// Another sidecar fetches after the move, before the tab saves the new ID.
		f.onMove = func() {
			if _, err := changeState(path, func(st *savedState) { st.noteMoves(f.lists, time.Now()) }); err != nil {
				t.Error(err)
			}
		}
		s.Move("l1", "t1", "l2")
		synctest.Wait()
		expectCalls(t, f, "tasks", "move l1 t1 l2", "tasks")
		expectShown(t, s, "l1: t2 Read; l2: moved-1 Write")
		st := readState(path)
		want := savedState{
			Dues: map[string]string{"t2": "", "moved-1": "2000-02-01"}, Moves: map[string]int{"moved-1": 4},
			Proposals: map[string]string{"moved-1": "shipped"},
			Snoozed:   map[string]string{"slip moved-1": today, "review": today},
		}
		if !maps.Equal(st.Dues, want.Dues) || !maps.Equal(st.Moves, want.Moves) ||
			!maps.Equal(st.Proposals, want.Proposals) || !maps.Equal(st.Snoozed, want.Snoozed) || len(st.Moving) > 0 {
			t.Errorf("state %+v, want %+v", st, want)
		}
		if got := s.View().Saved.Proposals["moved-1"]; got != "shipped" {
			t.Errorf("shown report %q", got)
		}

		// A task added before the provider answers takes its ID when it does.
		release := f.hold("add")
		id := s.Add("l2", task{Title: "Plan"}, "moved-1")
		s.Add("l2", task{Title: "After"}, id)
		synctest.Wait()
		expectShown(t, s, "l1: t2 Read; l2: moved-1 Write, pending 1 Plan*, pending 2 After*")
		release <- struct{}{}
		synctest.Wait()
		expectShown(t, s, "l1: t2 Read; l2: moved-1 Write, real-2 Plan, pending 2 After*")
		release <- struct{}{}
		synctest.Wait()
		expectCalls(t, f, "add l2 Plan parent= previous=moved-1", "add l2 After parent= previous=real-2", "tasks")
		expectShown(t, s, "l1: t2 Read; l2: moved-1 Write, real-2 Plan, real-3 After")

		// A completion by the ID that the tab had before the move drops the report.
		f.hold("tasks")
		s.Update("l2", "t1", change{Status: ptr(statusCompleted)})
		synctest.Wait()
		expectCalls(t, f, "update l2 moved-1", "tasks")
		if got := readState(path).Proposals; len(got) > 0 {
			t.Errorf("reports after the completion %v", got)
		}
	})
}

func TestSyncSignIn(t *testing.T) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), GoogleStateFile)
	synctest.Test(t, func(t *testing.T) {
		f := newFakeProvider(syncLists()...)
		f.fail("tasks", errSignInExpired)
		f.loginErr = errors.New("sign-in failed: access denied")
		s := newSyncer(f, path)
		defer s.Close()
		s.SetVisible(true)
		synctest.Wait()
		if v := s.View(); !errors.Is(v.Err, ErrSignIn) || v.Lists != nil {
			t.Fatalf("error %v, lists %+v", v.Err, v.Lists)
		}

		s.Login()
		synctest.Wait()
		v := s.View()
		if v.Notice != "Sign-in failed: access denied" || v.LoggingIn || !errors.Is(v.Err, ErrSignIn) {
			t.Errorf("notice %q, signing in %v, error %v", v.Notice, v.LoggingIn, v.Err)
		}
		expectCalls(t, f, "tasks", "login", "tasks")

		f.mu.Lock()
		f.loginErr = nil
		f.mu.Unlock()
		release := f.hold("login")
		s.Login()
		s.Login()
		synctest.Wait()
		if v := s.View(); !v.LoggingIn || v.Notice != "" {
			t.Errorf("signing in %v, notice %q", v.LoggingIn, v.Notice)
		}
		close(release)
		synctest.Wait()
		expectCalls(t, f, "login", "tasks")
		if v := s.View(); v.Err != nil || v.LoggingIn || v.Notice != "" {
			t.Errorf("error %v, signing in %v, notice %q", v.Err, v.LoggingIn, v.Notice)
		}
		expectShown(t, s, "l1: t1 Write, t2 Read; l2: ")

		// A change that needs sign-in is undone, and the fetch after it says so.
		f.fail("tasks", ErrSignIn)
		f.fail("delete", ErrSignIn)
		s.Delete("l1", "t1")
		synctest.Wait()
		expectShown(t, s, "l1: t1 Write, t2 Read; l2: ")
		if v := s.View(); v.Notice != "Deleting the task failed: sign-in needed" || !errors.Is(v.Err, ErrSignIn) {
			t.Errorf("notice %q, error %v", v.Notice, v.Err)
		}
	})
}

// A hidden tab fetches once for a report of a task that its last fetch lacks,
// such as one an agent added, so its badge counts it, and never again for the
// same changed_at once a fetch worked, also when the task is gone. A failed fetch
// is tried again once a minute.
func TestSyncHiddenReport(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		s.SetVisible(false)
		report := func(id string) {
			t.Helper()
			if _, err := changeState(path, func(st *savedState) {
				st.Proposals[id] = "done"
				st.ChangedAt++
			}); err != nil {
				t.Fatal(err)
			}
		}

		f.edit(func(lists []list) {
			lists[0].Tasks = append(lists[0].Tasks, task{ID: "t3", Title: "Plan", Status: statusOpen})
		})
		report("t3")
		time.Sleep(pollEvery)
		synctest.Wait()
		expectCalls(t, f, "tasks")
		expectShown(t, s, "l1: t1 Write, t2 Read, t3 Plan; l2: ")
		time.Sleep(3 * fetchEvery)
		synctest.Wait()
		expectCalls(t, f)

		f.fail("tasks", errors.New("offline"))
		f.edit(func(lists []list) {
			lists[0].Tasks = append(lists[0].Tasks, task{ID: "t4", Title: "Call", Status: statusOpen})
		})
		report("t4")
		time.Sleep(pollEvery)
		synctest.Wait()
		expectCalls(t, f, "tasks")
		time.Sleep(fetchEvery - pollEvery)
		synctest.Wait()
		expectCalls(t, f)
		time.Sleep(pollEvery)
		synctest.Wait()
		expectCalls(t, f, "tasks")

		f.fail("tasks", nil)
		time.Sleep(fetchEvery)
		synctest.Wait()
		expectCalls(t, f, "tasks")
		expectShown(t, s, "l1: t1 Write, t2 Read, t3 Plan, t4 Call; l2: ")
		time.Sleep(3 * fetchEvery)
		synctest.Wait()
		expectCalls(t, f)

		report("gone")
		time.Sleep(pollEvery)
		synctest.Wait()
		expectCalls(t, f, "tasks")
		if _, ok := s.View().Saved.Proposals["gone"]; ok {
			t.Error("the report of a task that is gone stays")
		}
		time.Sleep(3 * fetchEvery)
		synctest.Wait()
		expectCalls(t, f)

		// A good fetch that can't drop the report doesn't fetch again either.
		report("gone")
		folder := filepath.Dir(path)
		if err := os.Chmod(folder, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
		time.Sleep(pollEvery)
		synctest.Wait()
		expectCalls(t, f, "tasks")
		time.Sleep(3 * fetchEvery)
		synctest.Wait()
		expectCalls(t, f)
		if _, ok := s.View().Saved.Proposals["gone"]; !ok {
			t.Error("the report was dropped without a state file")
		}
	})
}

// A syncer never shown, as in a process for actions alone, doesn't fetch for a
// report.
func TestSyncNeverShownReport(t *testing.T) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), RemindersStateFile)
	synctest.Test(t, func(t *testing.T) {
		f := newFakeProvider(syncLists()...)
		s := newSyncer(f, path)
		defer s.Close()
		if _, err := changeState(path, func(st *savedState) {
			st.Proposals["t1"] = "done"
			st.ChangedAt++
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * pollEvery)
		synctest.Wait()
		expectCalls(t, f)
		if got := s.View().Saved.Proposals["t1"]; got != "done" {
			t.Errorf("report %q", got)
		}
	})
}

func TestSyncPolling(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		time.Sleep(fetchEvery - time.Second)
		synctest.Wait()
		expectCalls(t, f)
		time.Sleep(time.Second)
		synctest.Wait()
		expectCalls(t, f, "tasks")

		// An agent's report, written by another process, shows at the next read
		// of the state file.
		f.edit(func(lists []list) { lists[0].Tasks[0].Title = "Write more" })
		if _, err := changeState(path, func(st *savedState) {
			st.Proposals["t1"] = "done in the PR"
			st.ChangedAt = 1_000_000
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(pollEvery)
		synctest.Wait()
		expectCalls(t, f, "tasks")
		expectShown(t, s, "l1: t1 Write more, t2 Read; l2: ")
		if got := s.View().Saved.Proposals["t1"]; got != "done in the PR" {
			t.Errorf("report %q", got)
		}

		// A change of the state alone, such as another sidecar's snooze, is
		// drawn without a fetch.
		select {
		case <-s.Changed():
		default:
		}
		if _, err := changeState(path, func(st *savedState) { st.Snoozed["review"] = "2000-01-01" }); err != nil {
			t.Fatal(err)
		}
		time.Sleep(pollEvery)
		synctest.Wait()
		expectCalls(t, f)
		select {
		case <-s.Changed():
		default:
			t.Error("not told to draw the new state")
		}
		if got := s.View().Saved.Snoozed["review"]; got != "2000-01-01" {
			t.Errorf("snoozed %q", got)
		}

		// Hidden, it doesn't fetch, but reads an agent's report for the badge,
		// and still sends a change and tells the other sidecars about it.
		s.SetVisible(false)
		if _, err := changeState(path, func(st *savedState) {
			st.Proposals["t2"] = "read it"
			st.ChangedAt = 2_000_000
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * fetchEvery)
		synctest.Wait()
		expectCalls(t, f)
		select {
		case <-s.Changed():
		default:
			t.Error("not told to draw the report while hidden")
		}
		if got := s.View().Saved.Proposals["t2"]; got != "read it" {
			t.Errorf("report while hidden %q", got)
		}
		s.Update("l1", "t2", change{Title: ptr("Read it")})
		synctest.Wait()
		expectCalls(t, f, "update l1 t2", "tasks")
		if got := readState(path).ChangedAt; got <= 2_000_000 {
			t.Errorf("changed_at %d after a change", got)
		}

		// Shown again, its own change doesn't fetch once more.
		s.SetVisible(true)
		synctest.Wait()
		expectCalls(t, f)
		time.Sleep(fetchEvery)
		synctest.Wait()
		expectCalls(t, f, "tasks")

		// Another process's change read while hidden fetches once shown.
		s.SetVisible(false)
		if _, err := changeState(path, func(st *savedState) { st.ChangedAt++ }); err != nil {
			t.Fatal(err)
		}
		time.Sleep(pollEvery)
		synctest.Wait()
		expectCalls(t, f)
		s.SetVisible(true)
		synctest.Wait()
		expectCalls(t, f, "tasks")
	})
}

func TestSyncDrainSendsQueued(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		if err := s.ChangeState(func(st *savedState) { st.Proposals["t1"] = "done" }); err != nil {
			t.Fatal(err)
		}
		before := readState(path).ChangedAt
		release := f.hold("update")
		time.AfterFunc(time.Second, func() { close(release) })
		s.Update("l1", "t1", change{Status: ptr(statusCompleted)})
		s.Update("l1", "t2", change{Title: ptr("Read more")})
		synctest.Wait()
		start := time.Now()
		var log strings.Builder
		s.Drain(drainLimit, &log)
		if waited := time.Since(start); waited != time.Second {
			t.Errorf("drained in %v", waited)
		}
		expectCalls(t, f, "update l1 t1", "update l1 t2")
		if st := readState(path); len(st.Proposals) > 0 || st.ChangedAt <= before {
			t.Errorf("state after the drain %+v", st)
		}
		if log.Len() > 0 {
			t.Errorf("log %q", log.String())
		}
	})
}

func TestSyncDrainCutsOff(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		f.hold("update")
		s.Update("l1", "t1", change{Status: ptr(statusCompleted)})
		s.Add("l1", task{Title: "Secret plan", Notes: "secret notes"}, "")
		s.Delete("l1", "t2")
		synctest.Wait()
		start := time.Now()
		var log strings.Builder
		s.Drain(drainLimit, &log)
		if waited := time.Since(start); waited != drainLimit {
			t.Errorf("drained in %v", waited)
		}
		expectCalls(t, f, "update l1 t1")
		want := "The plugin ended, and a change was cut off, and may have been done all the same: Marking the task done, the task t1 in the list l1\n" +
			"The plugin ended, and a change wasn't sent: Adding the task, a new task in the list l1\n" +
			"The plugin ended, and a change wasn't sent: Deleting the task, the task t2 in the list l1\n"
		if log.String() != want {
			t.Errorf("log:\n%s\nwant:\n%s", log.String(), want)
		}
	})
}

func TestSyncDrainLogsFailed(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		release := f.hold("add")
		f.fail("add", errors.New("google tasks: 503"))
		time.AfterFunc(time.Second, func() { close(release) })
		id := s.Add("l1", task{Title: "Secret plan"}, "")
		s.Update("l1", id, change{Title: ptr("Secret plan B")})
		synctest.Wait()
		var log strings.Builder
		s.Drain(drainLimit, &log)
		want := "The plugin ended, and a change failed: Adding the task, a new task in the list l1\n" +
			"The plugin ended, and a change failed: Changing the task, a new task in the list l1\n"
		if log.String() != want {
			t.Errorf("log:\n%s\nwant:\n%s", log.String(), want)
		}
	})
}

func TestSyncDrainEndsFetch(t *testing.T) {
	syncTest(t, func(t *testing.T, f *fakeProvider, s *syncer, path string) {
		f.hold("tasks")
		s.Refresh()
		synctest.Wait()
		s.Update("l1", "t1", change{Title: ptr("Write more")})
		start := time.Now()
		var log strings.Builder
		s.Drain(drainLimit, &log)
		if waited := time.Since(start); waited != 0 || log.Len() > 0 {
			t.Errorf("drained in %v, log %q", waited, log.String())
		}
		expectCalls(t, f, "tasks", "update l1 t1")
	})
}

func TestSyncDrainNeverShown(t *testing.T) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), RemindersStateFile)
	synctest.Test(t, func(t *testing.T) {
		f := newFakeProvider(syncLists()...)
		s := newSyncer(f, path)
		defer s.Close()
		synctest.Wait()
		start := time.Now()
		var log strings.Builder
		s.Drain(drainLimit, &log)
		if waited := time.Since(start); waited != 0 || log.Len() > 0 {
			t.Errorf("drained in %v, log %q", waited, log.String())
		}
		expectCalls(t, f)
	})
}

// deafProvider's updates and moves don't end with their context.
type deafProvider struct {
	*fakeProvider
	release chan struct{}
}

func (d deafProvider) Update(_ context.Context, listID, id string, c change) error {
	<-d.release
	return d.fakeProvider.Update(context.Background(), listID, id, c)
}

func (d deafProvider) Move(_ context.Context, listID, id, toListID string) (string, error) {
	<-d.release
	return d.fakeProvider.Move(context.Background(), listID, id, toListID)
}

func TestSyncDrainSavesLateChange(t *testing.T) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), RemindersStateFile)
	if _, err := changeState(path, func(st *savedState) { st.Proposals["t1"] = "shipped" }); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		d := deafProvider{newFakeProvider(syncLists()...), make(chan struct{})}
		s := newSyncer(d, path)
		s.Move("l1", "t1", "l2")
		synctest.Wait()
		start := time.Now()
		var log strings.Builder
		s.Drain(drainLimit, &log)
		if waited := time.Since(start); waited != drainLimit || !strings.Contains(log.String(), "cut off") {
			t.Errorf("drained in %v, log %q", waited, log.String())
		}
		// The move is done as the context ends, so its records follow the task.
		close(d.release)
		s.Close()
		if st := readState(path); st.Proposals["moved-1"] != "shipped" || len(st.Moving) > 0 {
			t.Errorf("state %+v", st)
		}
	})
}
