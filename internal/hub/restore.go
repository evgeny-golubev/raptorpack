package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"
)

// notHeard stays with a partner until its new pane is known, so also when the daemon ends
// before that.
const notHeard = "it was opened again after Rex restarted, but whether that worked isn't known, so look for its float"

// SetResume saves the command that resumes the session of a run's agent, or with none that
// there is nothing to resume.
func (r *Runs) SetResume(ctx context.Context, id string, argv []string) error {
	var saved any
	if len(argv) > 0 {
		data, err := json.Marshal(argv)
		if err != nil {
			return err
		}
		saved = string(data)
	}
	return r.change(ctx, `UPDATE hub_runs SET resume_argv = ?1 WHERE id = ?2 AND resume_argv IS NOT ?1`, saved, id)
}

// ArgvAgain is the agent's command line for a partner that is opened again. Only one without
// a saved session gets its task once more, as its new agent knows nothing of it.
func (run Run) ArgvAgain(binary string) ([]string, error) {
	if run.Resume == "" {
		fresh := Command{Agent: run.Agent, Mode: run.Mode, Task: FirstPrompt(run.Task, run.Name, binary), Model: run.Model, Args: run.Args}
		argv, _, err := fresh.Argv()
		return argv, err
	}
	var argv []string
	if err := json.Unmarshal([]byte(run.Resume), &argv); err != nil {
		return nil, err
	}
	args, err := splitArgs(run.Args)
	return append(argv, args...), err
}

// Follow keeps the open runs with their agents. One whose pane was moved to another tab is
// another member there, and an opener can be back in another pane.
func (r *Runs) Follow(ctx context.Context) error {
	if err := r.change(ctx, `UPDATE hub_runs SET (tab_id, member_id) = (m.tab_id, m.id) FROM members m
		WHERE hub_runs.status = 'running' AND m.state = 'here' AND m.role <> 'plain'
		AND m.block_id = hub_runs.block_id AND m.id <> hub_runs.member_id`); err != nil {
		return err
	}
	return r.change(ctx, `UPDATE hub_runs SET opener_block = m.block_id FROM members m
		WHERE hub_runs.status = 'running' AND m.state = 'here' AND m.id = hub_runs.opener_id AND m.block_id <> hub_runs.opener_block`)
}

// Wanted gives the partners that went down with an earlier Rex Server, and whose tab is back
// in this one. A pane that closed just before that server ended was closed by it.
func (r *Runs) Wanted(ctx context.Context, instance string) ([]Run, error) {
	return r.load(ctx, `r.mode = 'partner' AND r.status = 'stopped' AND r.instance_id <> ?1
		AND (r.stopped_by = 'rex' OR r.stopped_by = 'user' AND r.rex_seen_at <= r.ended_at + ?2)
		AND t.instance_id = ?1 AND t.ended_at IS NULL`, instance, int64(rexEnds/time.Second))
}

// Claim comes before a partner's new pane. From then on it isn't wanted in this Rex Server
// any more, whatever happens to that pane, so that it never runs twice. It stays stopped
// until Reopened, and so comes back in the next one.
func (r *Runs) Claim(ctx context.Context, id, instance string, now time.Time) error {
	// hub-exec never replaces a record.
	for _, name := range []string{r.path(id, ".exit"), r.path("."+id, ".exit.tmp")} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return r.change(ctx, `UPDATE hub_runs SET stopped_by = 'rex', instance_id = ?, rex_seen_at = ?, block_id = '', error = ?
		WHERE id = ? AND status = 'stopped'`, instance, now.Unix(), notHeard, id)
}

// Reopened has a claimed partner running in its new pane.
func (r *Runs) Reopened(ctx context.Context, id, block string) error {
	return r.change(ctx, `UPDATE hub_runs SET status = 'running', stopped_by = NULL, ended_at = NULL, exit_code = NULL, error = '',
		block_id = ? WHERE id = ? AND status = 'stopped'`, block, id)
}
