package hub

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

type Status string

const (
	Running Status = "running"
	Done    Status = "done"
	Failed  Status = "failed"
	Timeout Status = "timeout"
	Stopped Status = "stopped" // see StoppedBy
)

// Who stopped a run. A pane that closes just before Rex Server ends was closed by
// that, but counts as ByUser: compare its Ended with RexSeen.
const (
	ByHub  = "hub"
	ByUser = "user"
	ByRex  = "rex"
)

const (
	keepRuns   = 7 * 24 * time.Hour
	afterwards = time.Minute // in which RexSeen goes on after a run's end
	// rexEnds is how long before Rex Server's end its panes may have closed already.
	rexEnds = 10 * time.Second
	// seenEvery is how far RexSeen may lag behind, as it's a write to the disk each time.
	seenEvery = 5 * time.Second

	maxLabel  = 36 // characters of the task
	maxAnswer = 32_000
	maxErrors = 8_000
	// maxResult is the end of an answer in which its result is searched for.
	maxResult = 1 << 20

	// Truncated starts a saved text of which only the end is shown.
	Truncated = "…(truncated)…\n"
)

// ErrNoRun is for an ID that no run has, such as that of one cleaned after 7 days.
var ErrNoRun = errors.New("there is no Hub run")

// Run is what the database has of a run. The times are in seconds since 1970.
type Run struct {
	ID          string
	Tab         int64
	Member      int64  // 0 for a oneshot
	Name        string // the member's
	Opener      int64  // the agent that opened it, or 0
	OpenerBlock string
	Agent       agent.Kind
	Mode        Mode
	Task        string
	Model       string
	Args        string
	Folder      string
	Block       string // empty until its pane is open
	DockSide    string // empty in a float
	DockShare   int
	Instance    string // of the Rex Server that has or had its pane
	RexSeen     int64  // when that server was last there
	Started     int64
	Status      Status
	StoppedBy   string // empty also while a stopped run isn't judged yet
	Ended       int64
	ExitCode    *int
	Error       string
	Resume      string // how its agent resumes, as a JSON list, or empty
	Reported    bool   // its agent was asked for a report, and somebody could read it
	Result      transcript.Report
	Session     string // Rex's, of its tab
	Window      string
}

// NoResult tells that the run was asked for a report and is done without one.
func (r Run) NoResult() bool { return r.Reported && r.Status == Done && r.Result.Kind == "" }

// End is how a run ended.
type End struct {
	Status Status
	At     int64
	Code   *int
	Why    string
	Result transcript.Report
}

// Runs are the Hub runs, with their files in a folder that hub-exec writes.
type Runs struct {
	store *store.Store
	dir   string
}

func NewRuns(s *store.Store, dir string) *Runs { return &Runs{s, dir} }

// NewID names a run and its files.
func NewID(kind agent.Kind) string {
	return string(kind) + "-" + strings.ToLower(rand.Text()[:10])
}

// Label is that of a run's pane.
func Label(kind agent.Kind, task string) string {
	label := "Hub: " + string(kind)
	short := []rune(strings.Join(strings.Fields(ui.Clean(task)), " "))
	if len(short) > maxLabel {
		short = append(short[:maxLabel-1], '…')
	}
	if len(short) > 0 {
		label += " · " + string(short)
	}
	return label
}

var quoted = strings.NewReplacer(`'`, `'\''`, `\`, `'\\'`)

// LoginCommand runs argv through a login shell, which knows the user's PATH. The shell
// becomes the program, since an agent is searched for right under the pane's own.
func LoginCommand(shell string, argv []string) []string {
	line := "exec"
	for _, arg := range argv {
		line += " '" + quoted.Replace(arg) + "'" // fish takes a backslash within quotes for an escape
	}
	return []string{shell, "-l", "-c", line}
}

// LoginShell is the user's shell when it takes a LoginCommand, else the one of macOS.
func LoginShell(shell string) string {
	if filepath.IsAbs(shell) && slices.Contains([]string{"zsh", "bash", "fish", "sh", "ksh", "dash"}, filepath.Base(shell)) {
		return shell
	}
	return "/bin/zsh"
}

// Add saves a run that is about to start.
func (r *Runs) Add(ctx context.Context, run Run) error {
	return r.change(ctx, `INSERT INTO hub_runs (id, tab_id, member_id, opener_id, opener_block, agent, mode, task, model, args,
		folder, instance_id, rex_seen_at, started_at, reported) VALUES (?, ?, nullif(?, 0), nullif(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.Tab, run.Member, run.Opener, run.OpenerBlock, run.Agent, run.Mode, run.Task, run.Model, run.Args,
		run.Folder, run.Instance, run.RexSeen, run.Started, run.Reported)
}

func (r *Runs) SetPane(ctx context.Context, id, block string) error {
	return r.change(ctx, `UPDATE hub_runs SET block_id = ? WHERE id = ?`, block, id)
}

// End is true only for the first end of a run. That one stays.
func (r *Runs) End(ctx context.Context, id string, end End) (bool, error) {
	var ended int64
	err := r.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		ended, err = changed(ctx, tx, `UPDATE hub_runs SET status = ?, ended_at = ?, exit_code = ?, error = ?
			WHERE id = ? AND status = 'running'`, end.Status, end.At, end.Code, end.Why, id)
		if err != nil || ended == 0 || end.Result.Kind == "" {
			return err
		}
		_, err = setResult(ctx, tx, id, end.Result)
		return err
	})
	return ended == 1 && err == nil, err
}

// SetResult is true when the result is another one than before.
func (r *Runs) SetResult(ctx context.Context, id string, result transcript.Report) (bool, error) {
	var set int64
	err := r.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		set, err = setResult(ctx, tx, id, result)
		return err
	})
	return set == 1 && err == nil, err
}

// NotRead saves that nobody could read whether a run gave a result, so that NoResult
// doesn't say that it gave none.
func (r *Runs) NotRead(ctx context.Context, id string) error {
	return r.change(ctx, `UPDATE hub_runs SET reported = 0 WHERE id = ? AND result = ''`, id)
}

func setResult(ctx context.Context, tx *sql.Tx, id string, result transcript.Report) (int64, error) {
	return changed(ctx, tx, `UPDATE hub_runs SET result = ?1, result_text = ?2
		WHERE id = ?3 AND (result <> ?1 OR result_text <> ?2)`, result.Kind, result.Text, id)
}

// Stop saves that `hub stop` ended a run, or that a stopped one must not come back. A
// run that ended by itself stays as it is.
func (r *Runs) Stop(ctx context.Context, id string, now time.Time) error {
	return r.change(ctx, `UPDATE hub_runs SET status = 'stopped', stopped_by = 'hub', ended_at = coalesce(ended_at, ?)
		WHERE id = ? AND status IN ('running', 'stopped')`, now.Unix(), id)
}

// Judge saves that this Rex Server is there now, or with an empty instance that none is
// known. It finds out who stopped a run, and lets the names go of agents that won't come
// back. It's true when some went, so that requests to them can fail.
func (r *Runs) Judge(ctx context.Context, instance string, now time.Time) (bool, error) {
	var gone int64
	err := r.store.Tx(ctx, func(tx *sql.Tx) (err error) {
		if instance != "" {
			if _, err := changed(ctx, tx, `UPDATE hub_runs SET rex_seen_at = ?1 WHERE instance_id = ?2 AND rex_seen_at <= ?3`,
				now.Unix(), instance, now.Add(-seenEvery).Unix()); err != nil {
				return err
			}
			if _, err := changed(ctx, tx, `UPDATE hub_runs SET stopped_by = CASE instance_id WHEN ? THEN 'user' ELSE 'rex' END
				WHERE status = 'stopped' AND stopped_by IS NULL`, instance); err != nil {
				return err
			}
		}
		gone, err = changed(ctx, tx, `UPDATE members SET state = 'gone' WHERE role <> 'plain' AND state <> 'gone' AND id IN (
			SELECT member_id FROM hub_runs WHERE status <> 'running' AND (mode <> 'partner' OR status <> 'stopped'
				OR stopped_by = 'hub' OR stopped_by = 'user' AND rex_seen_at > ended_at + ?))`, int64(rexEnds/time.Second))
		return err
	})
	return gone > 0 && err == nil, err
}

// Unsettled tells whether a run is open, ended just now, or isn't judged yet.
func (r *Runs) Unsettled(ctx context.Context, now time.Time) (bool, error) {
	found, err := r.load(ctx, `r.status = 'running' OR r.ended_at > ? OR r.status = 'stopped' AND r.stopped_by IS NULL`,
		now.Add(-afterwards).Unix())
	return len(found) > 0, err
}

func (r *Runs) Get(ctx context.Context, id string) (Run, error) {
	found, err := r.load(ctx, `r.id = ?`, id)
	if err == nil && len(found) == 0 {
		err = fmt.Errorf("%w %q. `raptorpack hub status` lists them", ErrNoRun, id)
	}
	if err != nil {
		return Run{}, err
	}
	return found[0], nil
}

// IDs gives those of all runs. It also takes a store that is open to read.
func (r *Runs) IDs(ctx context.Context) ([]string, error) {
	var ids []string
	err := r.store.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM hub_runs ORDER BY rowid`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids, err
}

// Open gives the runs that haven't ended.
func (r *Runs) Open(ctx context.Context) ([]Run, error) { return r.load(ctx, `r.status = 'running'`) }

// OpenedFrom gives all runs that were opened from a pane.
func (r *Runs) OpenedFrom(ctx context.Context, block string) ([]Run, error) {
	return r.load(ctx, `r.opener_block = ?`, block)
}

// In gives all runs in the tabs of a session of Rex.
func (r *Runs) In(ctx context.Context, session string) ([]Run, error) {
	return r.load(ctx, `t.session_id = ?`, session)
}

// Beside gives all runs in the session that has this tab, or with 0 those of all.
func (r *Runs) Beside(ctx context.Context, tab int64) ([]Run, error) {
	return r.load(ctx, `?1 = 0 OR t.session_id = (SELECT session_id FROM tabs WHERE id = ?1)`, tab)
}

// load takes a condition on runs r and their tabs t. The oldest comes first.
func (r *Runs) load(ctx context.Context, where string, args ...any) ([]Run, error) {
	var all []Run
	err := r.store.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT r.id, r.tab_id, coalesce(r.member_id, 0), coalesce(m.name, ''), coalesce(r.opener_id, 0),
				r.opener_block, r.agent, r.mode, r.task, r.model, r.args, r.folder, r.block_id, coalesce(r.dock_side, ''),
				coalesce(r.dock_share, 0), r.instance_id, r.rex_seen_at, r.started_at, r.status, coalesce(r.stopped_by, ''),
				coalesce(r.ended_at, 0), r.exit_code, r.error, coalesce(r.resume_argv, ''),
				r.reported, r.result, r.result_text, t.session_id, t.window_id
			FROM hub_runs r JOIN tabs t ON t.id = r.tab_id LEFT JOIN members m ON m.id = r.member_id
			WHERE `+where+` ORDER BY r.started_at, r.rowid`, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var o Run
			if err := rows.Scan(&o.ID, &o.Tab, &o.Member, &o.Name, &o.Opener, &o.OpenerBlock, &o.Agent, &o.Mode, &o.Task, &o.Model,
				&o.Args, &o.Folder, &o.Block, &o.DockSide, &o.DockShare, &o.Instance, &o.RexSeen, &o.Started, &o.Status, &o.StoppedBy,
				&o.Ended, &o.ExitCode, &o.Error, &o.Resume, &o.Reported, &o.Result.Kind, &o.Result.Text,
				&o.Session, &o.Window); err != nil {
				return err
			}
			all = append(all, o)
		}
		return rows.Err()
	})
	return all, err
}

func (r *Runs) change(ctx context.Context, query string, args ...any) error {
	return r.store.Tx(ctx, func(tx *sql.Tx) error {
		_, err := changed(ctx, tx, query, args...)
		return err
	})
}

func changed(ctx context.Context, tx *sql.Tx, query string, args ...any) (int64, error) {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Recorded is the end that hub-exec recorded, if it did.
func (r *Runs) Recorded(id string) (End, bool) {
	data, err := os.ReadFile(r.path(id, ".exit"))
	if err != nil {
		return End{}, false
	}
	var end End
	var code int
	if _, err := fmt.Sscanf(string(data), "%s %d %d", &end.Status, &code, &end.At); err != nil ||
		!slices.Contains([]Status{Done, Failed, Timeout, Stopped}, end.Status) {
		return End{}, false
	}
	end.Code = &code
	return end, true
}

func (r *Runs) path(id, extension string) string { return filepath.Join(r.dir, id+extension) }

// FileNames are the names that the files of a run can have.
func FileNames(id string) []string {
	return []string{id + ".md", id + ".err", id + ".exit", "." + id + ".exit.tmp"}
}

// Clean deletes the runs that ended 7 days ago, with their files.
func (r *Runs) Clean(ctx context.Context, now time.Time) error {
	old, err := r.load(ctx, `r.ended_at < ?`, now.Add(-keepRuns).Unix())
	if err != nil {
		return err
	}
	var failed error
	for _, run := range old {
		// The files first, as without the run nobody would find them.
		var kept error
		for _, name := range FileNames(run.ID) {
			if err := os.Remove(filepath.Join(r.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				kept = err
			}
		}
		if kept == nil {
			kept = r.store.Tx(ctx, func(tx *sql.Tx) error {
				// Judge goes by the run, so a partner that never came back would keep its name for good.
				if _, err := changed(ctx, tx, `UPDATE members SET state = 'gone' WHERE id = ? AND role <> 'plain'`, run.Member); err != nil {
					return err
				}
				_, err := changed(ctx, tx, `DELETE FROM hub_runs WHERE id = ?`, run.ID)
				return err
			})
		}
		failed = cmp.Or(failed, kept)
	}
	return failed
}

// AnswerFile has the whole answer of a oneshot that ended. It's empty when there is no answer.
func (r *Runs) AnswerFile(run Run) string {
	path := r.path(run.ID, ".md")
	if info, err := os.Stat(path); err != nil || info.Size() == 0 || run.Mode != Oneshot || run.Status == Running {
		return ""
	}
	return path
}

// Saved is a oneshot's answer, or why a run gave none. Both can grow for 2 seconds after
// a run was stopped or ran out of time.
func (r *Runs) Saved(run Run) string {
	text := savedText(r.path(run.ID, ".md"), maxAnswer)
	if text == "" && run.Status != Done {
		text = savedText(r.path(run.ID, ".err"), maxErrors)
	}
	return text
}

// ResultOf is the result in the answer of a oneshot that was asked for a report.
func (r *Runs) ResultOf(run Run) transcript.Report {
	if !run.Reported || run.Mode != Oneshot {
		return transcript.Report{}
	}
	text, _ := fileEnd(r.path(run.ID, ".md"), maxResult) // not Saved, whose cut can take the start of a code fence
	return transcript.ResultOf(text)
}

// savedText reads more than the limit, as escape sequences and spaces take room too.
func savedText(path string, limit int) string {
	text, cut := fileEnd(path, int64(4*limit))
	if text != "" && (cut || len(text) > limit) {
		text = Truncated + savedEnd(text, limit, cut)
	}
	return text
}

// fileEnd reads only the end of a file, which a runaway agent can make huge. cut tells
// that there is more before it.
func fileEnd(path string, window int64) (text string, cut bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return "", false
	}
	start := max(0, info.Size()-window)
	data, _ := io.ReadAll(io.NewSectionReader(file, start, window))
	return strings.TrimSpace(Plain(string(data))), start > 0
}

// savedEnd masks the text before it's cut: the rest of a credential can't be masked
// without the name before it. With midway the text may begin inside a credential too.
func savedEnd(text string, limit int, midway bool) string {
	text = transcript.Mask(text)
	if midway {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			i = strings.IndexAny(text, " \t")
		}
		if i < 0 {
			return ""
		}
		text = text[i+1:]
	}
	if len(text) <= limit {
		return text
	}
	end := text[len(text)-limit-1:]
	if i := strings.IndexByte(end, '\n'); i >= 0 && i < limit/2 {
		return end[i+1:]
	}
	return wholeStart(end[1:])
}

// wholeStart leaves out the rest of a character that was cut.
func wholeStart(text string) string {
	for text != "" && !utf8.RuneStart(text[0]) {
		text = text[1:]
	}
	return text
}

var inLine = regexp.MustCompile(`[^\n\t]+`)

// Plain is text without escape sequences and control characters, in its lines.
func Plain(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	return inLine.ReplaceAllStringFunc(text, ui.Clean)
}

// Screen is the answer to a terminal's format method. With an ID there is more, which
// blob_read gives.
type Screen struct {
	Content string          `json:"content"`
	ID      json.RawMessage `json:"id"` // only for Rex, as it is
	Total   int             `json:"total"`
}

// ScreenPart is the answer to blob_read.
type ScreenPart struct {
	Data string `json:"data"`
	EOF  bool   `json:"eof"`
}

const (
	// ScreenSize is how much of the end of a pane's text is read, and at once.
	ScreenSize  = 64 << 10
	screenReads = 64
)

// Last reads a screen to its end and gives its last lines.
func (s Screen) Last(lines int, readAt func(offset int) (ScreenPart, error)) (string, error) {
	text, cut := s.Content, false
	if len(s.ID) > 0 && string(s.ID) != "null" {
		offset := len(text)
		if skip := s.Total - ScreenSize; skip > offset {
			offset, text, cut = skip, "", true
		}
		for read := 0; ; read++ {
			if read == screenReads {
				return "", errors.New("the pane's text doesn't end")
			}
			part, err := readAt(offset)
			if err != nil {
				return "", err
			}
			text += part.Data
			offset += len(part.Data)
			if part.EOF || part.Data == "" {
				break
			}
		}
	}
	if len(text) > ScreenSize {
		text, cut = text[len(text)-ScreenSize:], true
	}
	return lastLines(Plain(wholeStart(text)), lines, cut), nil
}

// lastLines leaves out empty lines at the end, and with cut the first line, which isn't
// whole then.
func lastLines(text string, count int, cut bool) string {
	all := strings.Split(text, "\n")
	for len(all) > 0 && strings.TrimSpace(all[len(all)-1]) == "" {
		all = all[:len(all)-1]
	}
	if cut && len(all) > 1 {
		all = all[1:]
	}
	return strings.Join(all[max(0, len(all)-count):], "\n")
}
