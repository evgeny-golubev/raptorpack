package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

func init() {
	adapters[Agy] = func(h *host) Adapter {
		return &agyAdapter{host: h, openFiles: agyOpenFiles, sessions: cache[agyPane, *Session]{ttl: 5 * time.Second}}
	}
}

type agyAdapter struct {
	*host
	openFiles func(context.Context, int) (string, error)
	sessions  cache[agyPane, *Session]
}

type agyPane struct {
	Identity
	folder string
}

// agyStatusline is the input of agy's status line command, as
// agy-statusline.sh saves it. Used and Remaining are any, since a pointer is
// 0 instead of nil after a value of another type.
type agyStatusline struct {
	Title string `json:"conversation_title"`
	Mode  string `json:"cycle_mode"`
	Model struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
		Effort      string `json:"effort"`
	} `json:"model"`
	ContextWindow struct {
		Size float64 `json:"context_window_size"`
		Used any     `json:"used_percentage"`
	} `json:"context_window"`
	Quota map[string]struct {
		Remaining any    `json:"remaining_fraction"`
		ResetTime string `json:"reset_time"`
	} `json:"quota"`
}

const agyLsofTimeout = 5 * time.Second

// agyOpenFiles has a line "n<path>" for each file a process has open.
func agyOpenFiles(ctx context.Context, pid int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, agyLsofTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-p", strconv.Itoa(pid), "-n", "-P", "-Fn")
	// lsof has a child of its own, which could keep the output open.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("lsof: %w", err)
	}
	return string(out), nil
}

func (a *agyAdapter) home() string {
	return filepath.Join(a.paths.Home, ".gemini", "antigravity-cli")
}

func (a *agyAdapter) transcript(id string) string {
	return filepath.Join(a.home(), "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
}

// Session has a new State at every call: an old "idle" would look like the end
// of a turn that has only begun.
func (a *agyAdapter) Session(ctx context.Context, p Pane) (*Session, error) {
	found, err := a.sessions.get(agyPane{p.Identity, p.Folder}, func() (*Session, error) { return a.read(ctx, p) })
	if found == nil || err != nil {
		return nil, err
	}
	s := *found
	_, s.State = agyLastSteps(s.Transcript)
	return &s, nil
}

func (a *agyAdapter) read(ctx context.Context, p Pane) (*Session, error) {
	id, err := a.conversation(ctx, p)
	if id == "" || err != nil {
		return nil, err
	}
	path := a.transcript(id)
	if _, err := fileInfo(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	var line agyStatusline
	// Not every user saves it, and the session is of use without it.
	_ = readJSON(filepath.Join(a.paths.AgyStatusline(), id+".json"), &line)
	model := line.Model.ID
	if model == "" {
		model, _ = agyLastSteps(path)
	}
	s := &Session{
		ID:         id,
		Transcript: path,
		Folder:     p.Folder,
		Title:      line.Title,
		Started:    p.Started,
		Model:      model,
		ModelLabel: cmp.Or(line.Model.DisplayName, model),
		Effort:     cmp.Or(line.Model.Effort, agyEffort(model)),
		Mode:       line.Mode,
		Status:     agyStatus(line, cmp.Or(line.Model.ID, line.Model.DisplayName, model)),
	}
	if strings.TrimSpace(s.Title) == "" {
		s.Title = a.title(ctx, id)
	}
	if used, ok := line.ContextWindow.Used.(float64); ok {
		s.Used = &used
	}
	return s, nil
}

var agyLock = regexp.MustCompile(`(?m)^n.*/presence/([A-Za-z0-9-]+)\.lock$`)

// conversation is the one whose lock the process holds, else the folder's last
// one, or empty.
func (a *agyAdapter) conversation(ctx context.Context, p Pane) (string, error) {
	files, err := a.openFiles(ctx, p.PID)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if lock := agyLock.FindStringSubmatch(files); err == nil && lock != nil && validID(lock[1]) {
		return lock[1], nil
	}

	var last map[string]string
	path := filepath.Join(a.home(), "cache", "last_conversations.json")
	if err := readJSON(path, &last); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	if last == nil {
		return "", fmt.Errorf("%s: unknown format", filepath.Base(path))
	}
	id := last[p.Folder]
	if !validID(id) || p.Started == 0 {
		return "", nil
	}
	// A new agy has no conversation until its first prompt, and the folder's last
	// one is then from an earlier run.
	info, err := fileInfo(a.transcript(id))
	if err != nil || info.ModTime().Unix() < p.Started-2 {
		return "", nil
	}
	return id, nil
}

// agyLastSteps is the model of the last model step near a transcript's end, and
// whether the last turn has ended: the last step is then a model reply that
// calls no tools. A question to the user is a call in flight, as typed input
// would answer it.
func agyLastSteps(path string) (model string, state State) {
	text, err := tail(path, 64<<10)
	if err != nil {
		return "", Unknown
	}
	for line := range bytes.Lines(text) {
		var step struct {
			Type      string            `json:"type"`
			Model     string            `json:"model"`
			ToolCalls []json.RawMessage `json:"tool_calls"`
		}
		// The first line may be cut. Values of another type are left out.
		_ = json.Unmarshal(line, &step)
		switch step.Type {
		case "USER_INPUT", "GENERIC":
			state = Working
		case "PLANNER_RESPONSE":
			model = cmp.Or(step.Model, model)
			state = Idle
			if len(step.ToolCalls) > 0 {
				state = Working
			}
		}
	}
	return model, state
}

// agyEffort is the effort at the end of a model ID, as in gemini-4-neon-high.
func agyEffort(model string) string {
	dash := strings.LastIndex(model, "-")
	if dash < 0 {
		return ""
	}
	switch suffix := strings.ToLower(model[dash+1:]); suffix {
	case "low", "medium", "high", "xhigh", "max":
		return suffix
	}
	return ""
}

// agyStatus is the context window and the quota used. Gemini models draw on the
// gemini buckets, others on the 3p ones.
func agyStatus(line agyStatusline, model string) transcript.Status {
	status := transcript.Status{Window: int64(line.ContextWindow.Size)}
	family := "3p"
	if strings.Contains(strings.ToLower(model), "gemini") {
		family = "gemini"
		status.Window = cmp.Or(status.Window, 1<<20)
	}
	for _, bucket := range []struct{ label, name string }{{"5h", family + "-5h"}, {"7d", family + "-weekly"}} {
		quota := line.Quota[bucket.name]
		remaining, ok := quota.Remaining.(float64)
		if !ok {
			continue
		}
		limit := transcript.Limit{Label: bucket.label, Used: (1 - remaining) * 100}
		if resets, err := time.Parse(time.RFC3339, quota.ResetTime); err == nil {
			limit.ResetsAt = resets.Unix()
		}
		status.Limits = append(status.Limits, limit)
	}
	return status
}

func (a *agyAdapter) summaries(ctx context.Context, query, id string) ([]row, error) {
	rows, err := queryDB(ctx, filepath.Join(a.home(), "conversation_summaries.db"), query, id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return rows, err
}

// title is empty when the database can't be read: the session is of use
// without it.
func (a *agyAdapter) title(ctx context.Context, id string) string {
	rows, err := a.summaries(ctx, "SELECT title FROM conversation_summaries WHERE conversation_id = ? LIMIT 1", id)
	if err != nil || len(rows) == 0 || strings.TrimSpace(rows[0].text("title")) == "" {
		return ""
	}
	return rows[0].text("title")
}

// Subagents are the conversations that name this one as their parent.
func (a *agyAdapter) Subagents(ctx context.Context, s *Session, _ map[string]bool) ([]Subagent, error) {
	rows, err := a.summaries(ctx, `SELECT conversation_id, agent_name, status, title FROM conversation_summaries
		WHERE parent_conversation_id = ? ORDER BY last_modified_time`, s.ID)
	if err != nil {
		return nil, err
	}
	var all []Subagent
	for _, r := range rows {
		id := r.text("conversation_id")
		if !validID(id) {
			continue
		}
		path := a.transcript(id)
		if _, err := fileInfo(path); err != nil {
			continue
		}
		running := r.text("status") == "CASCADE_RUN_STATUS_RUNNING"
		all = append(all, Subagent{
			ID:          id,
			Transcript:  path,
			Type:        cmp.Or(r.text("agent_name"), "subagent"),
			Description: r.text("title"),
			Finished:    !running,
			Running:     running,
		})
	}
	return all, nil
}

func (a *agyAdapter) ResumeArgv(s *Session) []string {
	if !validID(s.ID) {
		return nil
	}
	return []string{"agy", "--conversation", s.ID}
}
