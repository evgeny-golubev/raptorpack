package routine

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

const (
	maxName  = 60 // characters
	maxLimit = 1_000_000_000
)

var errGone = errors.New("this routine isn't there anymore")

// Routine is a saved prompt. The times are in seconds since 1970, or 0 for none.
type Routine struct {
	ID       int64
	Name     string
	Prompt   string
	Folder   string
	Session  string // the label
	Tab      string // the name, which can be empty
	Agent    agent.Kind
	Model    string
	Mode     hub.Mode // Oneshot, also when empty, or Interactive
	Reuse    bool     // asks an agent that is there already
	Schedule string   // for Parse, or empty when it only starts by hand
	Limit    int64    // of a oneshot in seconds, or 0 for the Hub's own
	Enabled  bool
	AddedBy  string // the agent's name, or empty for the user

	// Add and Change leave these out.
	Next        int64
	Missed      int64 // the first start that was missed
	MissedCount int
	LastWindow  string // Rex's ID of the tab of its last run
	Runs        []Run  // the newest first, only from List and Get
	zone        string // whose clocks Next is by
}

type Routines struct {
	store *store.Store
}

func New(s *store.Store) *Routines { return &Routines{s} }

// Existing says where a routine looks for an agent that is there already.
func Existing(session, tab, folder string) (sessions, tabs string) {
	return cmp.Or(session, "one with the folder open, or else the first"),
		cmp.Or(tab, filepath.Base(folder)) + ", or else one with an agent in the folder"
}

// ModeWords also says whom an interactive routine asks.
func ModeWords(mode hub.Mode, reuse bool) string {
	switch {
	case reuse:
		return string(mode) + ", with an agent that is there already"
	case mode == hub.Interactive:
		return string(mode) + ", with a new agent each time"
	}
	return string(mode)
}

// Add saves a new routine. The clocks for its schedule are those of now's zone.
func (s *Routines) Add(ctx context.Context, r Routine, now time.Time) error {
	if err := r.checkNew(now); err != nil {
		return err
	}
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		if err := checkFree(ctx, tx, r); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO routines (name, prompt, folder, session_label, tab_name, agent, model, mode, reuse,
			schedule, limit_seconds, enabled, added_by, next_at, next_zone) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, nullif(?, 0), ?)`,
			r.Name, r.Prompt, r.Folder, r.Session, r.Tab, r.Agent, r.Model, r.Mode, r.Reuse,
			r.Schedule, r.Limit, r.Enabled, r.AddedBy, r.Next, now.Location().String())
		return err
	})
}

// CanAdd tells why Add would refuse the routine, and saves nothing.
func (s *Routines) CanAdd(ctx context.Context, r Routine, now time.Time) error {
	if err := r.checkNew(now); err != nil {
		return err
	}
	return s.store.Tx(ctx, func(tx *sql.Tx) error { return checkFree(ctx, tx, r) })
}

// Change saves all that a user can edit of the routine with r's ID. It stays on or off,
// and AddedBy stays. A new schedule drops the starts missed by the old one.
func (s *Routines) Change(ctx context.Context, r Routine, now time.Time) error {
	if err := r.check(); err != nil {
		return err
	}
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		old, err := byID(ctx, tx, r.ID)
		if err != nil {
			return err
		}
		if err := checkFree(ctx, tx, r); err != nil {
			return err
		}
		if r.Schedule != old.Schedule {
			old.Next, old.Missed, old.MissedCount, old.zone = 0, 0, 0, now.Location().String()
			if old.Enabled {
				if old.Next, err = firstStart(r.Schedule, now); err != nil {
					return err
				}
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE routines SET name = ?, prompt = ?, folder = ?, session_label = ?, tab_name = ?, agent = ?,
			model = ?, mode = ?, reuse = ?, schedule = ?, limit_seconds = ?, next_at = nullif(?, 0), next_zone = ?,
			missed_at = nullif(?, 0), missed_count = ? WHERE id = ?`, r.Name, r.Prompt, r.Folder, r.Session, r.Tab, r.Agent,
			r.Model, r.Mode, r.Reuse, r.Schedule, r.Limit, old.Next, old.zone, old.Missed, old.MissedCount, r.ID)
		return err
	})
}

// Switch turns a routine on or off. Off also drops its missed starts.
func (s *Routines) Switch(ctx context.Context, id int64, on bool, now time.Time) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		r, err := byID(ctx, tx, id)
		if err != nil || r.Enabled == on {
			return err
		}
		var next int64
		if on {
			if next, err = firstStart(r.Schedule, now); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE routines SET enabled = ?, next_at = nullif(?, 0), next_zone = ?, missed_at = NULL,
			missed_count = 0 WHERE id = ?`, on, next, now.Location().String(), id)
		return err
	})
}

// Delete also deletes the routine's runs, but doesn't stop an agent.
func (s *Routines) Delete(ctx context.Context, id int64) error {
	return s.store.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := byID(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM routines WHERE id = ?`, id)
		return err
	})
}

// List gives all routines by their names.
func (s *Routines) List(ctx context.Context) ([]Routine, error) {
	var all []Routine
	err := s.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		if all, err = load(ctx, tx, `true`); err != nil {
			return err
		}
		runs, err := loadRuns(ctx, tx, `true`)
		byRoutine := map[int64][]Run{}
		for _, run := range runs {
			byRoutine[run.Routine] = append(byRoutine[run.Routine], run)
		}
		for i := range all {
			all[i].Runs = byRoutine[all[i].ID]
		}
		return err
	})
	return all, err
}

// Get finds a routine by its name in any case.
func (s *Routines) Get(ctx context.Context, name string) (Routine, error) {
	var found Routine
	err := s.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		if found, err = byName(ctx, tx, name); err != nil {
			return err
		}
		if found.ID == 0 {
			return fmt.Errorf("there is no routine %q. `raptorpack routine list` lists them", name)
		}
		found.Runs, err = loadRuns(ctx, tx, `routine_id = ?`, found.ID)
		return err
	})
	return found, err
}

// checkNew is check that also sets the first start.
func (r *Routine) checkNew(now time.Time) error {
	err := r.check()
	if err == nil && r.Enabled {
		r.Next, err = firstStart(r.Schedule, now)
	}
	return err
}

// check also puts the values into the form in which they are saved.
func (r *Routine) check() error {
	r.Name = strings.TrimSpace(r.Name)
	r.Session, r.Tab = strings.TrimSpace(ui.Clean(r.Session)), strings.TrimSpace(ui.Clean(r.Tab))
	r.Agent = agent.Kind(strings.ToLower(string(r.Agent)))
	r.Mode = cmp.Or(r.Mode, hub.Oneshot)
	switch {
	case r.Name == "":
		return errors.New("a routine needs a name")
	case r.Name != ui.Clean(r.Name) || strings.HasPrefix(r.Name, "-"):
		return fmt.Errorf("a routine can't have the name %q: give one line that doesn't start with -", r.Name)
	case len([]rune(r.Name)) > maxName:
		return fmt.Errorf("a routine's name can have %d characters at most", maxName)
	case strings.TrimSpace(r.Prompt) == "":
		return errors.New("a routine needs a prompt")
	case r.Mode != hub.Oneshot && r.Mode != hub.Interactive:
		return fmt.Errorf("a routine can't have the mode %q (expected %s or %s)", r.Mode, hub.Oneshot, hub.Interactive)
	case r.Reuse && r.Mode != hub.Interactive:
		return fmt.Errorf("only an %s routine can ask an existing agent", hub.Interactive)
	case r.Limit < 0 || r.Limit > maxLimit:
		return fmt.Errorf("a routine's limit is a number of seconds up to %d, or 0 for the usual one", maxLimit)
	case !filepath.IsAbs(r.Folder):
		return fmt.Errorf("the folder %q isn't an absolute path", r.Folder)
	}
	r.Folder = filepath.Clean(r.Folder)
	if info, err := os.Stat(r.Folder); err != nil {
		return fmt.Errorf("the folder can't be used: %w", err)
	} else if !info.IsDir() {
		return fmt.Errorf("%s isn't a folder", r.Folder)
	}
	if _, _, err := (hub.Command{Agent: r.Agent, Mode: r.Mode, Task: r.Prompt, Model: r.Model}).Argv(); err != nil {
		return err
	}
	r.Schedule = strings.Join(strings.Fields(r.Schedule), " ")
	if r.Schedule == "" {
		return nil
	}
	_, err := Parse(r.Schedule)
	return err
}

// firstStart is 0 for a routine without a schedule.
func firstStart(schedule string, now time.Time) (int64, error) {
	if schedule == "" {
		return 0, nil
	}
	parsed, err := Parse(schedule)
	if err != nil {
		return 0, err
	}
	next := parsed.Next(now, now.Location())
	if next.IsZero() {
		return 0, fmt.Errorf("the schedule %q has no start in the future, so the routine can't be on with it", schedule)
	}
	return next.Unix(), nil
}

// checkFree fails when another routine has r's name.
func checkFree(ctx context.Context, tx *sql.Tx, r Routine) error {
	other, err := byName(ctx, tx, r.Name)
	if err == nil && other.ID != 0 && other.ID != r.ID {
		err = fmt.Errorf("there is a routine %q already", other.Name)
	}
	return err
}

// byName gives no routine when there is none. SQLite ignores the case of ASCII only.
func byName(ctx context.Context, tx *sql.Tx, name string) (Routine, error) {
	all, err := load(ctx, tx, `true`)
	for _, r := range all {
		if strings.EqualFold(r.Name, strings.TrimSpace(name)) {
			return r, err
		}
	}
	return Routine{}, err
}

func byID(ctx context.Context, tx *sql.Tx, id int64) (Routine, error) {
	found, err := load(ctx, tx, `id = ?`, id)
	if err == nil && len(found) == 0 {
		err = errGone
	}
	if err != nil {
		return Routine{}, err
	}
	return found[0], nil
}

func load(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]Routine, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, name, prompt, folder, session_label, tab_name, agent, model, mode, reuse, schedule,
			limit_seconds, enabled, added_by, coalesce(next_at, 0), next_zone, coalesce(missed_at, 0), missed_count, last_window
		FROM routines WHERE `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []Routine
	for rows.Next() {
		var r Routine
		if err := rows.Scan(&r.ID, &r.Name, &r.Prompt, &r.Folder, &r.Session, &r.Tab, &r.Agent, &r.Model, &r.Mode, &r.Reuse, &r.Schedule,
			&r.Limit, &r.Enabled, &r.AddedBy, &r.Next, &r.zone, &r.Missed, &r.MissedCount, &r.LastWindow); err != nil {
			return nil, err
		}
		all = append(all, r)
	}
	return all, rows.Err()
}
