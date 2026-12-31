package routine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

type State string

const (
	Running State = "running"
	Done    State = "done"
	Failed  State = "failed"
	Skipped State = "skipped" // it was due while the last run was still going
)

const (
	onTime   = 5 * time.Minute // a start that is later than this was missed
	keepRuns = 10              // of each routine
	// maxCount keeps a line for each minute from holding up the database after weeks asleep.
	maxCount = 1000
)

// Run is one start of a routine. The times are in seconds since 1970.
type Run struct {
	ID      int64
	Routine int64
	HubRun  string // empty when an existing agent was asked
	Request int64  // to an interactive agent, else 0
	Block   string // the agent's pane
	Started int64  // of a skipped one, when it was due
	Ended   int64  // 0 while it runs
	State   State
	ByHand  bool
	Error   string
	Answer  string

	Reported bool // its agent was asked for a report
	Result   transcript.Report
}

// NoResult tells that the run was asked for a report and is done without one.
func (r Run) NoResult() bool { return r.Reported && r.State == Done && r.Result.Kind == "" }

// Start is a run that is saved as running, and whose agent the caller has to start now.
type Start struct {
	Routine Routine
	Run     Run
}

// Due gives the runs to start now, and saves them together with each next start. Starts
// that are too late are saved as missed instead.
func (s *Routines) Due(ctx context.Context, now time.Time) ([]Start, error) {
	var starts []Start
	err := s.store.Tx(ctx, func(tx *sql.Tx) error {
		scheduled, err := load(ctx, tx, `next_at IS NOT NULL`)
		if err != nil {
			return err
		}
		for _, r := range scheduled {
			start, err := takeDue(ctx, tx, r, now)
			if err != nil {
				return fmt.Errorf("routine %s: %w", r.Name, err)
			}
			if start != nil {
				starts = append(starts, *start)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return starts, nil
}

// takeDue gives nil for a routine that doesn't start now.
func takeDue(ctx context.Context, tx *sql.Tx, r Routine, now time.Time) (*Start, error) {
	schedule, err := Parse(r.Schedule)
	if err != nil {
		return nil, err
	}
	dueAt := schedule.moved(time.Unix(r.Next, 0), r.zone, now)
	zone := now.Location().String()
	if dueAt.After(now) {
		if dueAt.Unix() == r.Next && zone == r.zone {
			return nil, nil
		}
		return nil, setNext(ctx, tx, r.ID, dueAt.Unix(), zone)
	}
	r.Next = 0
	if next := schedule.Next(now, now.Location()); !next.IsZero() {
		r.Next = next.Unix()
	}
	if err := setNext(ctx, tx, r.ID, r.Next, zone); err != nil {
		return nil, err
	}

	if now.Sub(dueAt) >= onTime {
		count := 0
		for at := dueAt; !at.IsZero() && !at.After(now) && count < maxCount; at = schedule.Next(at, now.Location()) {
			count++
		}
		_, err := tx.ExecContext(ctx, `UPDATE routines SET missed_at = coalesce(missed_at, ?), missed_count = missed_count + ?
			WHERE id = ?`, dueAt.Unix(), count, r.ID)
		return nil, err
	}

	running, err := isRunning(ctx, tx, r.ID)
	if err != nil {
		return nil, err
	}
	if running {
		// Only the last one is kept, or they would push out the runs with answers.
		if _, err := tx.ExecContext(ctx, `DELETE FROM routine_runs WHERE routine_id = ? AND state = 'skipped'`, r.ID); err != nil {
			return nil, err
		}
		_, err := addRun(ctx, tx, Run{Routine: r.ID, Started: dueAt.Unix(), Ended: now.Unix(), State: Skipped})
		return nil, err
	}
	start, err := startRun(ctx, tx, r, false, now)
	return &start, err
}

func setNext(ctx context.Context, tx *sql.Tx, routine, next int64, zone string) error {
	_, err := tx.ExecContext(ctx, `UPDATE routines SET next_at = nullif(?, 0), next_zone = ? WHERE id = ?`, next, zone, routine)
	return err
}

// Start is for a start by hand, also of a routine that is off or that missed a start.
func (s *Routines) Start(ctx context.Context, id int64, now time.Time) (Start, error) {
	var start Start
	err := s.store.Tx(ctx, func(tx *sql.Tx) error {
		r, err := byID(ctx, tx, id)
		if err != nil {
			return err
		}
		running, err := isRunning(ctx, tx, id)
		if err != nil {
			return err
		}
		if running {
			return fmt.Errorf("the last run of %s is still going", r.Name)
		}
		start, err = startRun(ctx, tx, r, true, now)
		return err
	})
	return start, err
}

// Skip forgets the missed starts of a routine.
func (s *Routines) Skip(ctx context.Context, id int64) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		r, err := byID(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.Missed == 0 {
			return errors.New(r.Name + " has no missed start")
		}
		if err := clearMissed(ctx, tx, id); err != nil {
			return err
		}
		return offWhenOver(ctx, tx, id)
	})
}

// Place saves the HubRun, or the Block of an agent that was there already, whether it is
// asked for a report, and the tab.
func (s *Routines) Place(ctx context.Context, run Run, window string) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE routine_runs SET hub_run = ?, block_id = ?, reported = ? WHERE id = ?`,
			run.HubRun, run.Block, run.Reported, run.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE routines SET last_window = ? WHERE id = ?`, window, run.Routine)
		return err
	})
}

// End saves the State, Error, Answer and Result of a run that is over. Only its first end counts.
// A routine whose schedule has no start left is switched off.
func (s *Routines) End(ctx context.Context, run Run, now time.Time) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE routine_runs SET state = ?, error = ?, answer = ?, result = ?, result_text = ?, ended_at = ?
			WHERE id = ? AND state = 'running'`, run.State, run.Error, run.Answer, run.Result.Kind, run.Result.Text, now.Unix(), run.ID); err != nil {
			return err
		}
		return offWhenOver(ctx, tx, run.Routine)
	})
}

// Running gives the runs that are still going.
func (s *Routines) Running(ctx context.Context) ([]Run, error) {
	var runs []Run
	err := s.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		runs, err = loadRuns(ctx, tx, `state = 'running'`)
		return err
	})
	return runs, err
}

func isRunning(ctx context.Context, tx *sql.Tx, routine int64) (bool, error) {
	runs, err := loadRuns(ctx, tx, `routine_id = ? AND state = 'running'`, routine)
	return len(runs) > 0, err
}

func startRun(ctx context.Context, tx *sql.Tx, r Routine, byHand bool, now time.Time) (Start, error) {
	run, err := addRun(ctx, tx, Run{Routine: r.ID, Started: now.Unix(), State: Running, ByHand: byHand})
	if err != nil {
		return Start{}, err
	}
	r.Missed, r.MissedCount = 0, 0
	return Start{r, run}, clearMissed(ctx, tx, r.ID)
}

// addRun also deletes the runs that are too many.
func addRun(ctx context.Context, tx *sql.Tx, run Run) (Run, error) {
	result, err := tx.ExecContext(ctx, `INSERT INTO routine_runs (routine_id, started_at, ended_at, state, by_hand)
		VALUES (?, ?, nullif(?, 0), ?, ?)`, run.Routine, run.Started, run.Ended, run.State, run.ByHand)
	if err != nil {
		return Run{}, err
	}
	if run.ID, err = result.LastInsertId(); err != nil {
		return Run{}, err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM routine_runs WHERE routine_id = ?1 AND state <> 'running'
		AND id NOT IN (SELECT id FROM routine_runs WHERE routine_id = ?1 ORDER BY state = 'running' DESC, id DESC LIMIT ?2)`,
		run.Routine, keepRuns)
	return run, err
}

func clearMissed(ctx context.Context, tx *sql.Tx, routine int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE routines SET missed_at = NULL, missed_count = 0 WHERE id = ?`, routine)
	return err
}

func offWhenOver(ctx context.Context, tx *sql.Tx, routine int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE routines SET enabled = 0
		WHERE id = ? AND schedule <> '' AND next_at IS NULL AND missed_at IS NULL`, routine)
	return err
}

func loadRuns(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]Run, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, routine_id, hub_run, coalesce(request_id, 0),
			coalesce(nullif(block_id, ''), (SELECT h.block_id FROM hub_runs h WHERE h.id = hub_run), ''), started_at,
			coalesce(ended_at, 0), state, by_hand, error, answer, reported, result, result_text
		FROM routine_runs WHERE `+where+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var runs []Run
	for rows.Next() {
		var r Run
		if err := rows.Scan(&r.ID, &r.Routine, &r.HubRun, &r.Request, &r.Block, &r.Started,
			&r.Ended, &r.State, &r.ByHand, &r.Error, &r.Answer, &r.Reported, &r.Result.Kind, &r.Result.Text); err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}
