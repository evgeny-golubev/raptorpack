package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	piTTL  = 5 * time.Second
	piHead = 32 << 10
	piTail = 256 << 10
	// An unfinished subagent whose transcript moved this recently is running.
	piRunningWindow = 10 * time.Minute
)

func init() {
	adapters[Pi] = func(h *host) Adapter {
		return &piAdapter{host: h, sessions: cache[piKey, *Session]{ttl: piTTL}}
	}
}

// piAdapter finds a pane's session without Pi's command line, which Pi hides
// by naming its process "pi".
type piAdapter struct {
	host     *host
	sessions cache[piKey, *Session]
}

type piKey struct {
	Identity
	folder string
}

// piStatus is what our Pi extension writes for each running Pi, in
// state/rex/<pid>.json.
type piStatus struct {
	SessionFile string `json:"sessionFile"`
	Cwd         string `json:"cwd"`
	Model       struct {
		ID            string  `json:"id"`
		Name          string  `json:"name"`
		ContextWindow float64 `json:"contextWindow"`
	} `json:"model"`
	ThinkingLevel string `json:"thinkingLevel"`
	Working       any    `json:"working"` // a *bool would be false after a value of another type
}

type piRecord struct {
	Type          string `json:"type"`
	ID            string `json:"id"`            // of session
	Cwd           string `json:"cwd"`           // of session
	ModelID       string `json:"modelId"`       // of model_change
	ThinkingLevel string `json:"thinkingLevel"` // of thinking_level_change
	Message       struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		Model      string          `json:"model"`
		StopReason string          `json:"stopReason"`
	} `json:"message"`
}

// piDecode leaves a record empty that isn't JSON, such as one cut in two.
func piDecode(line []byte) piRecord {
	var r piRecord
	_ = json.Unmarshal(line, &r)
	return r
}

func (a *piAdapter) Session(_ context.Context, p Pane) (*Session, error) {
	found, err := a.sessions.get(piKey{p.Identity, p.Folder}, func() (*Session, error) { return a.read(p) })
	if err != nil || found == nil {
		return nil, err
	}
	s := *found
	if s.State == Unknown {
		s.State = piLatest(s.Transcript).state
	}
	return &s, nil
}

func (a *piAdapter) read(p Pane) (*Session, error) {
	home := envPath("PI_CODING_AGENT_DIR", filepath.Join(a.host.paths.Home, ".pi", "agent"))
	var status piStatus
	// Not every user has the extension, and the folder's newest session does
	// without it. A file from before the start is of a Pi that crashed and had the
	// same PID.
	recorded := filepath.Join(home, "state", "rex", strconv.Itoa(p.PID)+".json")
	if info, err := fileInfo(recorded); err == nil && info.ModTime().Unix() >= p.Started-2 {
		_ = readJSON(recorded, &status)
	}

	path := status.SessionFile
	if path == "" && p.Folder != "" {
		var err error
		if path, err = piNewest(piSessions(home, p.Folder), p.Started); err != nil {
			return nil, err
		}
	}
	if path == "" {
		return nil, nil
	}
	text, err := piStart(path)
	saved := path
	if errors.Is(err, fs.ErrNotExist) {
		saved = "" // Pi names the file before it saves the first message
	} else if err != nil {
		return nil, err
	}
	line, _, _ := bytes.Cut(text, []byte("\n"))
	header, latest := piDecode(line), piLatest(path)
	if !validID(header.ID) {
		header.ID = strings.TrimSuffix(filepath.Base(path), ".jsonl")
		if saved == "" { // <time>_<ID>
			header.ID = header.ID[strings.LastIndex(header.ID, "_")+1:]
		}
	}
	s := &Session{
		ID:         header.ID,
		Transcript: saved,
		Folder:     cmp.Or(status.Cwd, header.Cwd, p.Folder),
		Started:    p.Started,
		Model:      cmp.Or(status.Model.ID, latest.model),
		ModelLabel: cmp.Or(status.Model.Name, status.Model.ID, latest.model),
		Effort:     cmp.Or(status.ThinkingLevel, latest.effort),
		Status:     transcript.Status{Window: int64(status.Model.ContextWindow)},
	}
	switch status.Working {
	case true:
		s.State = Working
	case false:
		s.State = Idle
	}
	return s, nil
}

var piSeparators = strings.NewReplacer("/", "-", `\`, "-", ":", "-")

// piSessions is the folder where Pi keeps a directory's sessions.
func piSessions(home, cwd string) string {
	return filepath.Join(home, "sessions", "--"+piSeparators.Replace(strings.TrimPrefix(cwd, "/"))+"--")
}

// piNewest is the transcript in folder that changed last, or empty when that
// was before this Pi started.
func piNewest(folder string, started int64) (string, error) {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", briefly(folder, err)
	}
	newest, changed := "", time.Time{}
	for _, e := range entries {
		path := filepath.Join(folder, e.Name())
		if filepath.Ext(path) != ".jsonl" {
			continue
		}
		if info, err := fileInfo(path); err == nil && info.ModTime().After(changed) {
			newest, changed = path, info.ModTime()
		}
	}
	if changed.Unix() < started-2 {
		return "", nil
	}
	return newest, nil
}

// piStart is the start of a file, which may end within a line.
func piStart(path string) ([]byte, error) {
	f, err := openFile(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	text, err := io.ReadAll(io.LimitReader(f, piHead))
	if err != nil {
		return nil, briefly(path, err)
	}
	return text, nil
}

type piLast struct {
	model, effort string
	state         State
}

// piLatest is what the last records of a transcript tell. A turn has ended
// when the last message is an answer that called no tools.
func piLatest(path string) piLast {
	var last piLast
	text, _ := tail(path, piTail)
	for line := range bytes.SplitSeq(text, []byte("\n")) {
		r := piDecode(line)
		switch r.Type {
		case "model_change":
			last.model = cmp.Or(r.ModelID, last.model)
		case "thinking_level_change":
			last.effort = cmp.Or(r.ThinkingLevel, last.effort)
		case "message":
			m := r.Message
			if m.Role == "" {
				continue
			}
			last.state = Working
			if m.Role == "assistant" {
				last.model = cmp.Or(m.Model, last.model)
				if m.StopReason != "" && m.StopReason != "toolUse" {
					last.state = Idle
				}
			}
		}
	}
	return last
}

var piRun = regexp.MustCompile(`^([A-Za-z0-9-]+)/run-(\d+)/`)

// Subagents are those of the pi-subagents package. Each of its runs is a
// session of its own, in the folder named after this one's transcript.
func (a *piAdapter) Subagents(_ context.Context, s *Session, done map[string]bool) ([]Subagent, error) {
	if s.Transcript == "" {
		return nil, nil
	}
	folder := strings.TrimSuffix(s.Transcript, ".jsonl")
	names, err := fs.Glob(os.DirFS(folder), "*/run-*/*.jsonl")
	if err != nil {
		return nil, briefly(folder, err)
	}
	var all []Subagent
	for _, name := range names {
		run := piRun.FindStringSubmatch(name)
		if run == nil {
			continue
		}
		id := run[1] + "-" + run[2]
		if !validID(id) {
			continue
		}
		path := filepath.Join(folder, name)
		info, err := fileInfo(path)
		if err != nil {
			continue
		}
		finished, description := done[id], ""
		if !finished {
			finished, description = piFinished(path), cmp.Or(piTask(path), "run "+run[2])
		}
		all = append(all, Subagent{
			ID:          id,
			Transcript:  path,
			Type:        "subagent",
			Description: description,
			Updated:     info.ModTime().Unix(),
			Finished:    finished,
			Running:     !finished && time.Since(info.ModTime()) < piRunningWindow,
		})
	}
	slices.SortStableFunc(all, func(a, b Subagent) int { return cmp.Compare(a.Updated, b.Updated) })
	return all, nil
}

var piStopReason = regexp.MustCompile(`"stopReason":"([A-Za-z]+)"`)

// piFinished tells whether a subagent's transcript has the model's last answer.
func piFinished(path string) bool {
	text, _ := tail(path, piTail)
	reasons := piStopReason.FindAllSubmatch(text, -1)
	return len(reasons) > 0 && string(reasons[len(reasons)-1][1]) != "toolUse"
}

// pi-subagents puts notes such as "[Read from: /plan.md]" before the task.
var piTaskNote = regexp.MustCompile(`\[[A-Za-z]+ [A-Za-z]+: [^\]]*\]`)

// piTask is the start of a subagent's first prompt, or empty.
func piTask(path string) string {
	text, _ := piStart(path)
	for line := range bytes.SplitSeq(text, []byte("\n")) {
		m := piDecode(line).Message
		if m.Role != "user" {
			continue
		}
		var parts []struct{ Type, Text string }
		_ = json.Unmarshal(m.Content, &parts)
		for _, part := range parts {
			if part.Type != "text" || part.Text == "" {
				continue
			}
			task := piTaskNote.ReplaceAllString(strings.ReplaceAll(part.Text, "\n", " "), "")
			task = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(task), "Task:"))
			return strings.ToValidUTF8(task[:min(len(task), 60)], "") // a character cut in two goes
		}
	}
	return ""
}

func (a *piAdapter) ResumeArgv(s *Session) []string {
	if !filepath.IsAbs(s.Transcript) {
		return nil
	}
	return []string{"pi", "--session", s.Transcript}
}
