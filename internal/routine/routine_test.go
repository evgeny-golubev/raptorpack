package routine

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

// trial has the routines of a new database, and a clock that starts at 08:00 in Berlin.
type trial struct {
	*Routines
	t      *testing.T
	ctx    context.Context
	folder string
	now    time.Time
}

func newTrial(t *testing.T) *trial {
	t.Helper()
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	d := &trial{New(s), t, t.Context(), t.TempDir(), time.Time{}}
	d.at("2026-06-01 08:00:00")
	return d
}

func (d *trial) at(text string) {
	d.t.Helper()
	now, err := time.ParseInLocation(time.DateTime, text, zone(d.t, "Europe/Berlin"))
	d.must(err)
	d.now = now
}

func (d *trial) must(err error) {
	d.t.Helper()
	if err != nil {
		d.t.Fatal(err)
	}
}

func (d *trial) fails(err error, want string) {
	d.t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		d.t.Errorf("got the error %v, want %q", err, want)
	}
}

func (d *trial) routine(name, schedule string) Routine {
	return Routine{Name: name, Prompt: "run the tests", Folder: d.folder, Agent: agent.Claude, Schedule: schedule, Enabled: true}
}

// add gives the saved routine.
func (d *trial) add(name, schedule string) Routine {
	d.t.Helper()
	d.must(d.Add(d.ctx, d.routine(name, schedule), d.now))
	return d.get(name)
}

func (d *trial) get(name string) Routine {
	d.t.Helper()
	r, err := d.Get(d.ctx, name)
	d.must(err)
	return r
}

// due gives the names of the routines to start.
func (d *trial) due() string {
	d.t.Helper()
	starts, err := d.Due(d.ctx, d.now)
	d.must(err)
	var names []string
	for _, s := range starts {
		if s.Run.Routine != s.Routine.ID || s.Run.State != Running || s.Run.ByHand || s.Run.Started != d.now.Unix() {
			d.t.Errorf("got the start %+v", s)
		}
		names = append(names, s.Routine.Name)
	}
	return strings.Join(names, " ")
}

// end ends the newest run of a routine.
func (d *trial) end(name string, state State) {
	d.t.Helper()
	run := d.get(name).Runs[0]
	run.State = state
	d.must(d.End(d.ctx, run, d.now))
}

// want compares a routine as "on next 01T09:00 missed - 0", with its runs' states.
func (d *trial) want(name, want string) {
	d.t.Helper()
	r := d.get(name)
	clock := func(at int64) string {
		if at == 0 {
			return "-"
		}
		return time.Unix(at, 0).In(d.now.Location()).Format("02T15:04")
	}
	got := "off"
	if r.Enabled {
		got = "on"
	}
	got += fmt.Sprintf(" next %s missed %s %d", clock(r.Next), clock(r.Missed), r.MissedCount)
	for _, run := range r.Runs {
		got += " " + string(run.State)
	}
	if got != want {
		d.t.Errorf("%s is %q, want %q", name, got, want)
	}
}

func (d *trial) sql(query string, args ...any) {
	d.t.Helper()
	d.must(d.store.Tx(d.ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(query, args...)
		return err
	}))
}

func (d *trial) count(table string) int {
	d.t.Helper()
	var n int
	d.must(d.store.Tx(d.ctx, func(tx *sql.Tx) error { return tx.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n) }))
	return n
}

func TestAdd(t *testing.T) {
	d := newTrial(t)
	r := Routine{
		Name: " Nightly Übung ", Prompt: "- tests\n", Folder: d.folder + "/", Session: "work", Tab: "back\nend", Agent: "Codex", Model: "m",
		Mode: hub.Interactive, Reuse: true, Schedule: " 0  9 * * * ", Limit: 90, AddedBy: "claude-1",
	}
	d.must(d.Add(d.ctx, r, d.now))
	d.must(d.Add(d.ctx, d.routine("by hand", ""), d.now))

	got := d.get("nightly übung")
	want := Routine{
		ID: 1, Name: "Nightly Übung", Prompt: "- tests\n", Folder: d.folder, Session: "work", Tab: "back end", Agent: agent.Codex, Model: "m",
		Mode: hub.Interactive, Reuse: true, Schedule: "0 9 * * *", Limit: 90, AddedBy: "claude-1", zone: "Europe/Berlin",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	d.want("by hand", "on next - missed - 0")
	if mode := d.get("by hand").Mode; mode != hub.Oneshot {
		t.Errorf("the mode is %q", mode)
	}
	all, err := d.List(d.ctx)
	d.must(err)
	if len(all) != 2 || all[0].Name != "by hand" {
		t.Errorf("got %+v", all)
	}
	_, err = d.Get(d.ctx, "other")
	d.fails(err, `there is no routine "other"`)
}

func TestWrongRoutines(t *testing.T) {
	d := newTrial(t)
	d.add("Über", "")
	file := filepath.Join(d.folder, "file")
	d.must(os.WriteFile(file, nil, 0o600))
	for want, change := range map[string]func(*Routine){
		"needs a name":                       func(r *Routine) { r.Name = " " },
		"one line":                           func(r *Routine) { r.Name = "a\nb" },
		"doesn't start with -":               func(r *Routine) { r.Name = "--on" },
		"60 characters":                      func(r *Routine) { r.Name = strings.Repeat("é", 61) },
		`there is a routine "Über" already`:  func(r *Routine) { r.Name = "üBER" },
		"needs a prompt":                     func(r *Routine) { r.Prompt = "\n" },
		`folder "src" isn't an absolute`:     func(r *Routine) { r.Folder = "src" },
		"no such file":                       func(r *Routine) { r.Folder = filepath.Join(d.folder, "gone") },
		"isn't a folder":                     func(r *Routine) { r.Folder = file },
		"unsupported agent: vim":             func(r *Routine) { r.Agent = "vim" },
		`can't have the mode "partner"`:      func(r *Routine) { r.Mode = hub.Partner },
		"only an interactive routine":        func(r *Routine) { r.Reuse = true },
		"opencode takes no model":            func(r *Routine) { r.Agent, r.Mode, r.Model = agent.OpenCode, hub.Interactive, "m" },
		"limit is a number of seconds":       func(r *Routine) { r.Limit = -1 },
		"isn't a schedule":                   func(r *Routine) { r.Schedule = "daily" },
		`"2026-06-01 08:00" has no start in`: func(r *Routine) { r.Schedule = "2026-06-01 08:00" },
		`"0 0 30 2 *" has no start in`:       func(r *Routine) { r.Schedule = "0 0 30 2 *" },
	} {
		r := d.routine("new", "")
		change(&r)
		d.fails(d.CanAdd(d.ctx, r, d.now), want)
		d.fails(d.Add(d.ctx, r, d.now), want)
	}
	d.must(d.CanAdd(d.ctx, d.routine("new", ""), d.now))
	if n := d.count("routines"); n != 1 {
		t.Errorf("there are %d routines", n)
	}
}

func TestSwitch(t *testing.T) {
	d := newTrial(t)
	r := d.routine("a", "2026-05-31 09:00")
	r.Enabled = false
	d.must(d.Add(d.ctx, r, d.now)) // a date that is over is fine while it's off
	r = d.get("a")
	d.fails(d.Switch(d.ctx, r.ID, true, d.now), "no start in the future")
	d.want("a", "off next - missed - 0")

	r.Schedule = "0 9 * * *"
	d.must(d.Change(d.ctx, r, d.now))
	d.want("a", "off next - missed - 0")
	d.must(d.Switch(d.ctx, r.ID, true, d.now))
	d.want("a", "on next 01T09:00 missed - 0")
	d.at("2026-06-01 09:01:00")
	d.must(d.Switch(d.ctx, r.ID, true, d.now)) // is on already, so its start stays due
	d.want("a", "on next 01T09:00 missed - 0")
	d.at("2026-06-01 10:00:00")
	d.due()
	d.want("a", "on next 02T09:00 missed 01T09:00 1")
	d.must(d.Switch(d.ctx, r.ID, false, d.now))
	d.want("a", "off next - missed - 0")
	d.fails(d.Switch(d.ctx, 9, true, d.now), "isn't there anymore")
}

func TestChange(t *testing.T) {
	d := newTrial(t)
	r := d.add("a", "0 9 * * *")
	d.add("b", "")
	d.at("2026-06-01 09:01:00")
	r.Name, r.Prompt, r.Agent, r.Enabled, r.AddedBy = "A", "more", agent.Pi, false, "pi-1"
	d.must(d.Change(d.ctx, r, d.now))
	if got := d.get("a"); got.Name != "A" || got.Prompt != "more" || got.Agent != agent.Pi || got.AddedBy != "" {
		t.Errorf("got %+v", got)
	}
	d.want("a", "on next 01T09:00 missed - 0") // still due

	d.at("2026-06-01 10:00:00")
	d.due()
	r.Prompt = "again"
	d.must(d.Change(d.ctx, r, d.now))
	d.want("a", "on next 02T09:00 missed 01T09:00 1")
	r.Schedule = "2026-06-01 07:00"
	d.fails(d.Change(d.ctx, r, d.now), "no start in the future")
	r.Schedule = "2026-06-03 07:00"
	d.must(d.Change(d.ctx, r, d.now))
	d.want("a", "on next 03T07:00 missed - 0")
	r.Schedule = ""
	d.must(d.Change(d.ctx, r, d.now))
	d.want("a", "on next - missed - 0")

	r.Name = "B"
	d.fails(d.Change(d.ctx, r, d.now), `there is a routine "b" already`)
	r.Name = ""
	d.fails(d.Change(d.ctx, r, d.now), "needs a name")
	r.Name, r.ID = "c", 9
	d.fails(d.Change(d.ctx, r, d.now), "isn't there anymore")
}

func TestDelete(t *testing.T) {
	d := newTrial(t)
	r := d.add("a", "")
	start, err := d.Start(d.ctx, r.ID, d.now)
	d.must(err)
	d.must(d.Delete(d.ctx, r.ID))
	if n := d.count("routine_runs"); n != 0 {
		t.Errorf("%d runs are left", n)
	}
	// Its agent goes on, and its end finds nothing.
	d.must(d.Place(d.ctx, start.Run, "w1"))
	start.Run.State = Done
	d.must(d.End(d.ctx, start.Run, d.now))
	d.fails(d.Delete(d.ctx, r.ID), "isn't there anymore")
	d.fails(d.Skip(d.ctx, r.ID), "isn't there anymore")
	_, err = d.Start(d.ctx, r.ID, d.now)
	d.fails(err, "isn't there anymore")
	if again := d.add("a", ""); again.ID == r.ID {
		t.Error("a new routine got the number of the deleted one")
	}
}

func TestDue(t *testing.T) {
	for _, c := range []struct{ at, due, want string }{
		{"2026-06-01 08:59:59", "", "on next 01T09:00 missed - 0"},
		{"2026-06-01 09:00:00", "a", "on next 02T09:00 missed - 0 running"},
		{"2026-06-01 09:04:59", "a", "on next 02T09:00 missed - 0 running"},
		{"2026-06-01 09:05:00", "", "on next 02T09:00 missed 01T09:00 1"},
		{"2026-06-04 08:00:00", "", "on next 04T09:00 missed 01T09:00 3"},
	} {
		d := newTrial(t)
		d.add("a", "0 9 * * *")
		d.add("by hand", "")
		d.at(c.at)
		if got := d.due(); got != c.due {
			t.Errorf("at %s %q starts, want %q", c.at, got, c.due)
		}
		d.want("a", c.want)
		if got := d.due(); got != "" {
			t.Errorf("at %s %q starts again", c.at, got)
		}
		d.want("a", c.want)
	}
}

func TestDueSkipsWhileRunning(t *testing.T) {
	d := newTrial(t)
	d.add("a", "0 * * * *")
	d.add("b", "0 9 * * *")
	d.at("2026-06-01 09:00:03")
	if got := d.due(); got != "a b" {
		t.Errorf("%q starts", got)
	}
	d.at("2026-06-01 10:00:03")
	if got := d.due(); got != "" {
		t.Errorf("%q starts", got)
	}
	d.want("a", "on next 01T11:00 missed - 0 skipped running")
	if run := d.get("a").Runs[0]; run.Started != d.now.Unix()-3 || run.Ended != d.now.Unix() {
		t.Errorf("got %+v", run)
	}
	running, err := d.Running(d.ctx)
	d.must(err)
	if len(running) != 2 {
		t.Errorf("got %+v", running)
	}
	d.must(d.End(d.ctx, Run{ID: running[1].ID, Routine: running[1].Routine, State: Done}, d.now))
	d.at("2026-06-01 11:00:00")
	if got := d.due(); got != "a" {
		t.Errorf("%q starts", got)
	}
}

func TestMissed(t *testing.T) {
	d := newTrial(t)
	r := d.add("a", "0 9 * * *")
	d.fails(d.Skip(d.ctx, r.ID), "a has no missed start")
	d.at("2026-06-02 10:00:00")
	d.due()
	d.at("2026-06-03 10:00:00")
	d.due()
	d.want("a", "on next 04T09:00 missed 01T09:00 3")
	d.must(d.Skip(d.ctx, r.ID))
	d.want("a", "on next 04T09:00 missed - 0")

	d.at("2026-06-04 10:00:00")
	d.due()
	start, err := d.Start(d.ctx, r.ID, d.now)
	d.must(err)
	if start.Routine.Name != "a" || start.Routine.Missed != 0 || start.Run.State != Running || !start.Run.ByHand {
		t.Errorf("got %+v", start)
	}
	d.want("a", "on next 05T09:00 missed - 0 running")
	_, err = d.Start(d.ctx, r.ID, d.now)
	d.fails(err, "the last run of a is still going")
	d.end("a", Done)

	d.at("2026-06-05 10:00:00")
	d.due()
	d.at("2026-06-06 09:00:00")
	d.due()
	d.want("a", "on next 07T09:00 missed - 0 running done")
}

func TestMissedEachMinute(t *testing.T) {
	d := newTrial(t)
	d.add("a", "* * * * *")
	d.at("2026-07-01 08:00:00")
	d.due()
	if r := d.get("a"); r.MissedCount != maxCount || r.Next != d.now.Unix()+60 {
		t.Errorf("got %+v", r)
	}
}

func TestOnce(t *testing.T) {
	d := newTrial(t)
	d.add("skipped", "2026-06-01 09:00")
	d.add("late", "2026-06-01 09:00")
	d.add("runs", "2026-06-01 09:10")
	d.at("2026-06-01 09:10:00")
	if got := d.due(); got != "runs" {
		t.Errorf("%q starts", got)
	}
	d.want("runs", "on next - missed - 0 running")
	d.end("runs", Failed)
	d.want("runs", "off next - missed - 0 failed")

	d.want("late", "on next - missed 01T09:00 1")
	d.must(d.Skip(d.ctx, d.get("skipped").ID))
	d.want("skipped", "off next - missed - 0")
	_, err := d.Start(d.ctx, d.get("late").ID, d.now)
	d.must(err)
	d.want("late", "on next - missed - 0 running")
	d.end("late", Done)
	d.want("late", "off next - missed - 0 done")

	// By hand before its time, it stays on.
	d.add("early", "2026-06-02 09:00")
	_, err = d.Start(d.ctx, d.get("early").ID, d.now)
	d.must(err)
	d.end("early", Done)
	d.want("early", "on next 02T09:00 missed - 0 done")
}

func TestRuns(t *testing.T) {
	d := newTrial(t)
	r := d.add("a", "")
	d.add("b", "")
	first, err := d.Start(d.ctx, r.ID, d.now)
	d.must(err)
	first.Run.HubRun, first.Run.Block, first.Run.Reported = "pi-1", "b1", true
	d.must(d.Place(d.ctx, first.Run, "w1"))
	first.Run.State, first.Run.Answer, first.Run.Error = Failed, "half", "too late"
	first.Run.Result = transcript.Report{Kind: "good", Text: "Fixed."}
	d.must(d.End(d.ctx, first.Run, d.now.Add(time.Minute)))
	d.must(d.End(d.ctx, Run{ID: first.Run.ID, Routine: r.ID, State: Done}, d.now.Add(time.Hour))) // only the first end counts
	want := first.Run
	want.Ended = d.now.Unix() + 60
	if got := d.get("a"); len(got.Runs) != 1 || got.Runs[0] != want || got.LastWindow != "w1" || !got.Enabled {
		t.Errorf("got %+v, want the run %+v", got, want)
	}

	_, err = d.Start(d.ctx, d.get("b").ID, d.now)
	d.must(err)
	for range keepRuns {
		_, err := d.Start(d.ctx, r.ID, d.now)
		d.must(err)
		d.end("a", Done)
	}
	runs := d.get("a").Runs
	if len(runs) != keepRuns || runs[keepRuns-1].State != Done {
		t.Errorf("got %+v", runs)
	}
	all, err := d.List(d.ctx)
	d.must(err)
	if len(all[0].Runs) != keepRuns || all[0].Runs[0] != runs[0] || len(all[1].Runs) != 1 {
		t.Errorf("got %+v", all)
	}
}

func TestLongRunIsKept(t *testing.T) {
	d := newTrial(t)
	d.add("a", "* * * * *")
	for range keepRuns + 5 {
		d.now = d.now.Add(time.Minute)
		d.due()
	}
	runs := d.get("a").Runs
	if len(runs) != 2 || runs[0].State != Skipped || runs[0].Started != d.now.Unix() || runs[1].State != Running {
		t.Errorf("got %+v", runs)
	}
}

func TestSkippedStartsLeaveAnswers(t *testing.T) {
	d := newTrial(t)
	d.add("a", "* * * * *")
	for range keepRuns - 2 {
		d.now = d.now.Add(time.Minute)
		d.due()
		d.end("a", Done)
	}
	for range 60 {
		d.now = d.now.Add(time.Minute)
		d.due()
	}
	if runs := d.get("a").Runs; len(runs) != keepRuns || runs[2].State != Done || runs[keepRuns-1].State != Done {
		t.Errorf("got %+v", runs)
	}
}

// The Mac's clocks change to another zone while the routines wait.
func TestDueInAnotherZone(t *testing.T) {
	const reading = "2006-01-02 15:04"
	for _, c := range []struct{ name, schedule, zone, moved, next string }{
		{"west", "0 9 * * *", "America/New_York", "", "2026-06-01 09:00"},
		{"east", "0 9 * * *", "Asia/Tokyo", "", "2026-06-02 09:00"},
		{"each hour", "0 * * * *", "America/New_York", "", "2026-06-01 03:00"},
		{"once, west", "2026-06-01 09:00", "America/New_York", "", "2026-06-01 09:00"},
		{"asleep meanwhile", "0 9 * * *", "America/New_York", "2026-06-01 04:00", "2026-06-01 09:00"},
		{"once, asleep meanwhile", "2026-06-01 09:00", "America/New_York", "2026-06-01 04:00", "2026-06-01 09:00"},
	} {
		d := newTrial(t)
		d.add("a", c.schedule)
		d.now = d.now.In(zone(t, c.zone)) // 08:00 in Berlin
		if c.moved != "" {
			now, err := time.ParseInLocation(reading, c.moved, d.now.Location())
			d.must(err)
			d.now = now
		}
		if got := d.due(); got != "" {
			t.Errorf("%s: %q starts", c.name, got)
		}
		r := d.get("a")
		if got := time.Unix(r.Next, 0).In(d.now.Location()).Format(reading); got != c.next {
			t.Errorf("%s: the next start is %s, want %s", c.name, got, c.next)
		}
		d.now = time.Unix(r.Next, 0).In(d.now.Location())
		if got := d.due(); got != "a" {
			t.Errorf("%s: %q starts at its time", c.name, got)
		}
		d.end("a", Done)
		if d.get("a").Enabled == strings.HasPrefix(c.name, "once") {
			t.Errorf("%s: after its run it is %+v", c.name, d.get("a"))
		}
	}

	// A time that the new clocks have passed already was missed.
	d := newTrial(t)
	d.add("a", "2026-06-01 09:00")
	d.now = d.now.In(zone(t, "Asia/Tokyo"))
	d.due()
	d.want("a", "on next - missed 01T09:00 1")
}

// The starts that the new clocks have before the saved one aren't lost, and one that has
// run doesn't come again when the clock goes back a little.
func TestDueWithEarlierStartsInTheNewZone(t *testing.T) {
	d := newTrial(t)
	berlin := d.now // 08:00
	d.now = berlin.In(zone(t, "America/New_York"))
	d.add("a", "0 9-17 * * *")
	d.want("a", "on next 01T09:00 missed - 0")
	d.must(d.Change(d.ctx, d.get("a"), berlin)) // of the same schedule
	d.now = berlin
	if got := d.due(); got != "" {
		t.Errorf("%q starts", got)
	}
	d.want("a", "on next 01T09:00 missed - 0")
	for _, c := range []struct{ now, starts, want string }{
		{"2026-06-01 09:00:00", "a", "on next 01T10:00 missed - 0 done"},
		{"2026-06-01 08:59:50", "", "on next 01T10:00 missed - 0 done"},
		{"2026-06-01 10:00:00", "a", "on next 01T11:00 missed - 0 done done"},
	} {
		d.at(c.now)
		if got := d.due(); got != c.starts {
			t.Errorf("%s: %q starts, want %q", c.now, got, c.starts)
		} else if got != "" {
			d.end("a", Done)
		}
		d.want("a", c.want)
	}
}

// Nothing is saved when a start can't be, so it's due again.
func TestDueIsOneTransaction(t *testing.T) {
	d := newTrial(t)
	d.add("a", "0 9 * * *")
	d.add("b", "0 9 * * *")
	d.sql(`CREATE TRIGGER full BEFORE INSERT ON routine_runs WHEN new.routine_id = 2 BEGIN SELECT raise(ABORT, 'disk full'); END`)
	d.at("2026-06-01 09:00:00")
	starts, err := d.Due(d.ctx, d.now)
	d.fails(err, "routine b: ")
	if len(starts) != 0 {
		t.Errorf("got %+v", starts)
	}
	d.want("a", "on next 01T09:00 missed - 0")
	d.sql(`DROP TRIGGER full`)
	if got := d.due(); got != "a b" {
		t.Errorf("%q starts", got)
	}
}

func TestCleaningLeavesRuns(t *testing.T) {
	d := newTrial(t)
	d.sql(`INSERT INTO tabs (id, instance_id, session_id, session_label, window_id, label, position, ended_at)
		VALUES (1, 'i1', 's1', '', 'w1', '', 0, 2)`)
	d.sql(`INSERT INTO members (id, tab_id, agent, number, state) VALUES (1, 1, 'pi', 1, 'gone')`)
	d.sql(`INSERT INTO threads (id, tab_id) VALUES (1, 1)`)
	d.sql(`INSERT INTO posts (id, thread_id, author, kind, text, created_at) VALUES (1, 1, 'raptorpack', 'ask', 'x', 1)`)
	d.sql(`INSERT INTO requests (id, post_id, member_id, state, changed_at, hops, expires_at) VALUES (7, 1, 1, 'answered', 1, 1, 1)`)
	d.sql(`INSERT INTO hub_runs (id, tab_id, member_id, agent, mode, folder, instance_id, rex_seen_at, started_at, ended_at, status)
		VALUES ('pi-1', 1, 1, 'pi', 'interactive', '/x', 'i1', 1, 1, 2, 'done')`)
	start, err := d.Start(d.ctx, d.add("a", "").ID, d.now)
	d.must(err)
	d.sql(`UPDATE routine_runs SET request_id = 7`) // as Ask does
	start.Run.HubRun = "pi-1"
	d.must(d.Place(d.ctx, start.Run, "w1"))
	start.Run.State, start.Run.Answer = Done, "all pass"
	d.must(d.End(d.ctx, start.Run, d.now))

	d.must(hub.NewRuns(d.store, t.TempDir()).Clean(d.ctx, d.now))
	d.must(d.store.Clean(d.ctx, d.now))
	for _, table := range []string{"hub_runs", "requests", "threads", "tabs"} {
		if n := d.count(table); n != 0 {
			t.Errorf("%d %s are left", n, table)
		}
	}
	if run := d.get("a").Runs[0]; run.HubRun != "pi-1" || run.Request != 7 || run.Answer != "all pass" {
		t.Errorf("got %+v", run)
	}
}
