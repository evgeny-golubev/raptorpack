package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

func init() { adapters[Claude] = func(h *host) Adapter { return &claudeAdapter{host: h} } }

type claudeAdapter struct{ *host }

// claudeSession is what Claude Code writes for each running Claude, in
// sessions/<pid>.json.
type claudeSession struct {
	ID        string  `json:"sessionId"`
	Cwd       string  `json:"cwd"`
	Name      string  `json:"name"`
	Status    string  `json:"status"`
	StartedAt float64 `json:"startedAt"`   // milliseconds
	Job       string  `json:"jobId"`       // on a background process
	Parked    string  `json:"parkedJobId"` // the job that goes on with this one's conversation
}

// claudeStatusline is the input of the status line, as `raptorpack statusline` or
// the user's own script saves it.
type claudeStatusline struct {
	SessionName string `json:"session_name"`
	Model       struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"model"`
	Effort struct {
		Level string `json:"level"`
	} `json:"effort"`
	ContextWindow struct {
		Size float64 `json:"context_window_size"`
		Used any     `json:"used_percentage"`
	} `json:"context_window"`
	RateLimits struct {
		FiveHour claudeLimit `json:"five_hour"`
		SevenDay claudeLimit `json:"seven_day"`
	} `json:"rate_limits"`
}

// Used is any, since a *float64 is 0 instead of nil after a value of another type.
type claudeLimit struct {
	Used     any     `json:"used_percentage"`
	ResetsAt float64 `json:"resets_at"`
}

func (c *claudeAdapter) Session(_ context.Context, p Pane) (*Session, error) {
	var failed error
	for _, dir := range claudeDirs(c.paths.Home) {
		name := strconv.Itoa(p.PID) + ".json"
		var s claudeSession
		err := readJSON(filepath.Join(dir, "sessions", name), &s)
		if err == nil && !ValidID(s.ID) {
			err = fmt.Errorf("%s: no session ID", name)
		}
		if err == nil {
			if job, ok := claudeJob(dir, s.Parked); ok {
				s = job
			}
			return claudeRead(dir, s), nil
		}
		if failed == nil && !errors.Is(err, fs.ErrNotExist) {
			failed = err
		}
	}
	return nil, failed
}

func claudeDirs(home string) []string {
	own := filepath.Join(home, ".claude")
	return slices.Compact([]string{envPath("CLAUDE_CONFIG_DIR", own), own})
}

// claudeSessions are those that running Claudes wrote, by PID.
func claudeSessions(dir string) map[int]claudeSession {
	all := map[int]claudeSession{}
	files, _ := os.ReadDir(filepath.Join(dir, "sessions"))
	for _, file := range files {
		name, isJSON := strings.CutSuffix(file.Name(), ".json")
		pid, err := strconv.Atoi(name)
		var s claudeSession
		if isJSON && err == nil && readJSON(filepath.Join(dir, "sessions", file.Name()), &s) == nil {
			all[pid] = s
		}
	}
	return all
}

// claudeJob is the session of a background job. It has a transcript of its own, and the one
// in the pane stops in the middle of its turn.
func claudeJob(dir, job string) (claudeSession, bool) {
	var found claudeSession
	if !ValidID(job) {
		return found, false
	}
	for _, s := range claudeSessions(dir) {
		if s.Job == job && ValidID(s.ID) && s.StartedAt >= found.StartedAt {
			found = s
		}
	}
	if found.ID == "" { // its process ended
		_ = readJSON(filepath.Join(dir, "jobs", job, "state.json"), &found)
	}
	return found, ValidID(found.ID)
}

// ClaudeInPane is the Claude whose conversation the background process pid goes on with, or 0.
func ClaudeInPane(home string, pid int) int {
	for _, dir := range claudeDirs(home) {
		var own claudeSession
		if readJSON(filepath.Join(dir, "sessions", strconv.Itoa(pid)+".json"), &own) != nil || own.Job == "" {
			continue
		}
		for pane, s := range claudeSessions(dir) {
			if s.Parked == own.Job {
				return pane
			}
		}
	}
	return 0
}

func claudeRead(dir string, s claudeSession) *Session {
	var line claudeStatusline
	// Not every user saves it, and the session is of use without it.
	_ = readJSON(filepath.Join(dir, "state", "statusline", s.ID+".json"), &line)

	session := &Session{
		ID:         s.ID,
		Transcript: claudeTranscript(filepath.Join(dir, "projects"), s),
		Folder:     s.Cwd,
		Title:      cmp.Or(line.SessionName, s.Name),
		Started:    int64(s.StartedAt / 1000),
		Model:      cmp.Or(line.Model.ID, line.Model.DisplayName),
		ModelLabel: line.Model.DisplayName,
		Effort:     line.Effort.Level,
		Status:     transcript.Status{Window: int64(line.ContextWindow.Size)},
	}
	switch s.Status {
	case "busy":
		session.State = Working
	case "idle":
		session.State = Idle
	}
	if used, ok := line.ContextWindow.Used.(float64); ok {
		session.Used = &used
	}
	for _, window := range []struct {
		label string
		limit claudeLimit
	}{{"5h", line.RateLimits.FiveHour}, {"7d", line.RateLimits.SevenDay}} {
		if used, ok := window.limit.Used.(float64); ok {
			session.Status.Limits = append(session.Status.Limits,
				transcript.Limit{Label: window.label, Used: used, ResetsAt: int64(window.limit.ResetsAt)})
		}
	}
	return session
}

var claudeNotInProject = regexp.MustCompile(`[^A-Za-z0-9]`)

// claudeTranscript is the session's, or empty before its first message. /cd
// changes the directory in the session file, and moves the transcript with it.
// Its project's folder is named after the directory; if that one has no such
// file, all are searched.
func claudeTranscript(projects string, s claudeSession) string {
	path := filepath.Join(projects, claudeNotInProject.ReplaceAllString(s.Cwd, "-"), s.ID+".jsonl")
	if _, err := fileInfo(path); err == nil {
		return path
	}
	folders, _ := os.ReadDir(projects)
	for _, folder := range folders {
		path := filepath.Join(projects, folder.Name(), s.ID+".jsonl")
		if _, err := fileInfo(path); err == nil {
			return path
		}
	}
	return ""
}

// Subagents reads the folder beside the session's transcript.
func (c *claudeAdapter) Subagents(_ context.Context, s *Session, done map[string]bool) ([]Subagent, error) {
	if s.Transcript == "" {
		return nil, nil
	}
	folder := filepath.Join(strings.TrimSuffix(s.Transcript, ".jsonl"), "subagents")
	entries, err := readDir(folder)
	if err != nil {
		return nil, err
	}
	var all []Subagent
	created := map[string]int64{}
	for _, e := range entries {
		id, isAgent := strings.CutPrefix(e.Name(), "agent-")
		id, isTranscript := strings.CutSuffix(id, ".jsonl")
		if !isAgent || !isTranscript || !ValidID(id) {
			continue
		}
		path := filepath.Join(folder, e.Name())
		info, err := fileInfo(path)
		if err != nil {
			continue
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			created[id] = stat.Birthtimespec.Nano()
		}
		sub := Subagent{ID: id, Transcript: path, Finished: done[id]}
		if !done[id] {
			var meta struct {
				AgentType   string `json:"agentType"`
				Description string `json:"description"`
				TaskKind    string `json:"taskKind"`
				Name        string `json:"name"`
				Finished    bool   `json:"finished"`
			}
			_ = readJSON(filepath.Join(folder, "agent-"+id+".meta.json"), &meta)
			sub.Type, sub.Description, sub.Finished = meta.AgentType, meta.Description, meta.Finished
			if meta.TaskKind == "in_process_teammate" {
				sub.Teammate = meta.Name
			}
		}
		all = append(all, sub)
	}
	slices.SortStableFunc(all, func(a, b Subagent) int { return cmp.Compare(created[a.ID], created[b.ID]) })
	return all, nil
}

func (c *claudeAdapter) ResumeArgv(s *Session) []string {
	if !ValidID(s.ID) {
		return nil
	}
	return []string{"claude", "--resume", s.ID}
}
