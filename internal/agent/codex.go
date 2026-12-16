package agent

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	codexTTL       = 5 * time.Second
	codexLimitsTTL = 30 * time.Second
	codexTail      = 256 << 10
	// A subagent whose thread moved this recently is running.
	codexRunningWindow = 5 * time.Minute
)

func init() {
	adapters[Codex] = func(h *host) Adapter {
		return &codexAdapter{
			host:      h,
			sessions:  cache[codexKey, *Session]{ttl: codexTTL},
			subagents: cache[string, []Subagent]{ttl: codexTTL},
			limits:    cache[string, []transcript.Limit]{ttl: codexLimitsTTL},
		}
	}
}

// codexAdapter finds a pane's thread in Codex's state database, since no file
// tells which thread a Codex window shows.
type codexAdapter struct {
	host      *host
	sessions  cache[codexKey, *Session]
	subagents cache[string, []Subagent]
	limits    cache[string, []transcript.Limit] // by database
}

// codexKey has the thread's name and not the title, whose spinner moves while
// Codex works.
type codexKey struct {
	Identity
	folder, name string
	cut          bool
}

func (c *codexAdapter) Session(ctx context.Context, p Pane) (*Session, error) {
	name, cut := codexTitleName(p.Title)
	found, err := c.sessions.get(codexKey{p.Identity, p.Folder, name, cut}, func() (*Session, error) {
		return c.read(ctx, p, name, cut)
	})
	if err != nil || found == nil {
		return nil, err
	}
	s := *found
	s.State = codexState(s.Transcript)
	return &s, nil
}

func (c *codexAdapter) read(ctx context.Context, p Pane, name string, cut bool) (*Session, error) {
	db, err := c.db()
	if err != nil || db == "" {
		return nil, err
	}
	thread, err := c.findThread(ctx, db, p, name, cut)
	if err != nil || thread == nil {
		return nil, err
	}
	if !validID(thread.text("id")) {
		return nil, fmt.Errorf("%.40q isn't a thread's ID", thread.text("id"))
	}
	limits, _ := c.limits.get(db, func() ([]transcript.Limit, error) { return codexLatestLimits(ctx, db) })
	return &Session{
		ID:         thread.text("id"),
		Transcript: thread.text("rollout_path"),
		Folder:     thread.text("cwd"),
		Title:      thread.text("name"),
		Started:    cmp.Or(p.Started, thread.number("created_at")), // a resumed thread is older than the program
		Model:      thread.text("model"),
		ModelLabel: thread.text("model"),
		Effort:     thread.text("reasoning_effort"),
		Status:     transcript.Status{Limits: limits},
	}, nil
}

var codexDBName = regexp.MustCompile(`^state_(\d+)\.sqlite$`)

// db is the state database with the highest number, or empty without one.
func (c *codexAdapter) db() (string, error) {
	home := envPath("CODEX_HOME", filepath.Join(c.host.paths.Home, ".codex"))
	entries, err := os.ReadDir(home)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", briefly(home, err)
	}
	newest, path := -1, ""
	for _, e := range entries {
		if m := codexDBName.FindStringSubmatch(e.Name()); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n > newest {
				newest, path = n, filepath.Join(home, e.Name())
			}
		}
	}
	return path, nil
}

var codexTitleFolder = regexp.MustCompile(`\s+\|\s+[^|]*$`)

// codexTitleName is the thread's name in a title such as "⠴ <name> | <folder>",
// or empty. When Codex cut the name short with "...", it's only the start of it.
func codexTitleName(title string) (name string, cut bool) {
	name = strings.TrimFunc(codexTitleFolder.ReplaceAllString(title, ""), unicode.IsSpace)
	name = strings.TrimLeftFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || r >= 0x2800 && r <= 0x28FF // braille, the spinner
	})
	for _, ellipsis := range []string{"...", "…"} {
		if start, ok := strings.CutSuffix(name, ellipsis); ok {
			name, cut = strings.TrimRightFunc(start, unicode.IsSpace), true
			break
		}
	}
	if name == "" || strings.EqualFold(name, "codex") {
		return "", false
	}
	return name, cut
}

var codexResume = regexp.MustCompile(`\sresume\s+([0-9A-Fa-f]+(?:-[0-9A-Fa-f]+){4})`)

// codexResumeID is the thread in a `codex resume <id>` command line, or empty.
func codexResumeID(args string) string {
	if m := codexResume.FindStringSubmatch(args); m != nil {
		return m[1]
	}
	return ""
}

// A pane shows only interactive threads: subagent and reviewer threads have a
// JSON source, and `codex exec` runs an exec one.
const codexThreads = `select id, rollout_path, cwd, name, model, reasoning_effort, created_at from threads
	where archived = 0 and source not like '{%' and source <> 'exec' and coalesce(originator, '') <> 'codex_exec' and `

// findThread is the thread named in the pane's title, else the one it resumed,
// else the folder's only one since the program started.
func (c *codexAdapter) findThread(ctx context.Context, db string, p Pane, name string, cut bool) (row, error) {
	first := func(where string, args ...any) (row, error) {
		rows, err := queryDB(ctx, db, codexThreads+where+" order by updated_at desc limit 1", args...)
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	}
	if name != "" {
		named := "name = ?"
		if cut {
			named = "instr(name, ?) = 1"
		}
		thread, err := first(named+" and cwd = ?", name, p.Folder)
		// A whole name is rare enough to find anywhere, as after /cd; the start
		// of one could be another project's.
		if err == nil && thread == nil && !cut {
			thread, err = first(named, name)
		}
		if err != nil || thread != nil {
			return thread, err
		}
	}
	args, _ := c.host.args(ctx, p.PID)
	if ctx.Err() != nil {
		return nil, ctx.Err() // or the cache would keep that there is none
	}
	if id := codexResumeID(args); id != "" {
		if thread, err := first("id = ?", id); err != nil || thread != nil {
			return thread, err
		}
	}
	if p.Started == 0 || p.Folder == "" {
		return nil, nil
	}
	// Two threads could be this pane's or another's that started in the same
	// folder; no guess then, until Codex names the thread.
	rows, err := queryDB(ctx, db, codexThreads+"cwd = ? and created_at >= ? limit 2", p.Folder, p.Started-5)
	if err != nil || len(rows) != 1 {
		return nil, err
	}
	return rows[0], nil
}

var codexEvent = regexp.MustCompile(`"type":"(task_started|task_complete|turn_aborted)"`)

// codexState comes from the last task event at the end of a rollout.
func codexState(rollout string) State {
	text, _ := tail(rollout, codexTail)
	events := codexEvent.FindAllSubmatch(text, -1)
	if len(events) == 0 {
		return Unknown
	}
	if string(events[len(events)-1][1]) == "task_started" {
		return Working
	}
	return Idle
}

// codexLatestLimits are the account's, so they come from the thread that
// changed last, whichever it is: an idle pane's own rollout has old ones.
func codexLatestLimits(ctx context.Context, db string) ([]transcript.Limit, error) {
	rows, err := queryDB(ctx, db, "select rollout_path from threads order by updated_at desc limit 1")
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	text, err := tail(rows[0].text("rollout_path"), codexTail)
	if err != nil {
		return nil, err
	}
	return codexLimits(text), nil
}

// codexLimits are those in the last token_count event of a rollout's end.
func codexLimits(text []byte) []transcript.Limit {
	at := bytes.LastIndex(text, []byte(`"type":"token_count"`))
	if at < 0 {
		return nil
	}
	line, _, _ := bytes.Cut(text[bytes.LastIndexByte(text[:at], '\n')+1:], []byte("\n"))
	return transcript.CodexLimits(line)
}

// Subagents are the threads this one spawned. Codex leaves their spawn edges
// open, so one runs while its thread keeps changing; only the parent's rollout
// says when it finished.
func (c *codexAdapter) Subagents(ctx context.Context, s *Session, _ map[string]bool) ([]Subagent, error) {
	return c.subagents.get(s.ID, func() ([]Subagent, error) {
		db, err := c.db()
		if err != nil || db == "" {
			return nil, err
		}
		rows, err := queryDB(ctx, db, `select t.id, t.rollout_path, t.agent_path, t.agent_nickname, t.agent_role, t.model,
			t.created_at, t.updated_at from thread_spawn_edges e join threads t on t.id = e.child_thread_id
			where e.parent_thread_id = ? order by t.created_at`, s.ID)
		if err != nil {
			return nil, err
		}
		var all []Subagent
		for _, r := range rows {
			if !validID(r.text("id")) {
				continue
			}
			path, nickname, updated := r.text("agent_path"), r.text("agent_nickname"), r.number("updated_at")
			task := strings.ReplaceAll(path[strings.LastIndex(path, "/")+1:], "_", " ")
			all = append(all, Subagent{
				ID:          r.text("id"),
				Transcript:  r.text("rollout_path"),
				Type:        cmp.Or(r.text("agent_role"), nickname),
				Description: cmp.Or(task, nickname),
				Model:       r.text("model"),
				Started:     r.number("created_at"),
				Updated:     updated,
				Running:     time.Now().Unix()-updated <= int64(codexRunningWindow/time.Second),
			})
		}
		return all, nil
	})
}

func (c *codexAdapter) ResumeArgv(s *Session) []string {
	if !validID(s.ID) {
		return nil
	}
	return []string{"codex", "resume", s.ID}
}
