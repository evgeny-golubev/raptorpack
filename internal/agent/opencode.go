package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	opencodeTTL       = 3 * time.Second
	opencodeWindowTTL = time.Hour
)

func init() {
	adapters[OpenCode] = func(h *host) Adapter {
		return &opencodeAdapter{
			host:     h,
			sessions: cache[opencodeKey, *Session]{ttl: opencodeTTL},
			windows:  cache[string, int64]{ttl: opencodeWindowTTL},
			copies:   copies{folder: h.paths.Transcripts(string(OpenCode))},
			copied:   map[string]int64{},
		}
	}
}

// opencodeAdapter reads the database of OpenCode 2.x. OpenCode's background
// service writes it and a TUI is only its client, so nothing links a process to
// a session.
type opencodeAdapter struct {
	host     *host
	sessions cache[opencodeKey, *Session]
	windows  cache[string, int64] // by the model's path in the list of models
	copies   copies
	copied   map[string]int64 // each session's time_updated when it was copied
}

type opencodeKey struct {
	Identity
	folder string
}

func (o *opencodeAdapter) db() string {
	data := envPath("XDG_DATA_HOME", filepath.Join(o.host.paths.Home, ".local", "share"))
	return envPath("OPENCODE_DB", filepath.Join(data, "opencode", "opencode.db"))
}

func (o *opencodeAdapter) Session(ctx context.Context, p Pane) (*Session, error) {
	return o.sessions.get(opencodeKey{p.Identity, p.Folder}, func() (*Session, error) { return o.read(ctx, p) })
}

var opencodeSessionArg = regexp.MustCompile(`\s(?:--session|-s)[= ]+(ses_[A-Za-z0-9]+)`)

// opencodeSessionID is the one named on a command line, or empty.
func opencodeSessionID(args string) string {
	if m := opencodeSessionArg.FindStringSubmatch(args); m != nil {
		return m[1]
	}
	return ""
}

// read finds the session named on the command line, else the folder's newest
// one that changed since the program started.
func (o *opencodeAdapter) read(ctx context.Context, p Pane) (*Session, error) {
	args, _ := o.host.args(ctx, p.PID)
	id := opencodeSessionID(args)
	where, value := "directory = ? and parent_id is null and time_archived is null", p.Folder
	if id != "" {
		where, value = "id = ?", id
	}
	rows, err := queryDB(ctx, o.db(), `select id, directory, title, model, time_updated, time_busy, time_idle
		from session_v2 where `+where+" order by time_updated desc limit 1", value)
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(rows) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := rows[0]
	if id == "" && r.number("time_updated")/1000 < p.Started-2 {
		return nil, nil
	}
	if err := o.copy(ctx, r); err != nil {
		return nil, err
	}

	var model struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
		Variant    string `json:"variant"`
	}
	_ = json.Unmarshal([]byte(r.text("model")), &model) // what can't be read stays empty
	return &Session{
		ID:         r.text("id"),
		Transcript: o.copies.path(r.text("id")),
		Folder:     cmp.Or(r.text("directory"), p.Folder),
		Title:      r.text("title"),
		Started:    p.Started,
		Model:      model.ID,
		ModelLabel: model.ID,
		Effort:     model.Variant,
		State:      opencodeState(r),
		Status:     transcript.Status{Window: o.window(ctx, model.ProviderID, model.ID)},
	}, nil
}

// opencodeState is idle once the session went idle after its last busy spell.
func opencodeState(r row) State {
	busy, idle := r.number("time_busy"), r.number("time_idle")
	switch {
	case busy > idle:
		return Working
	case idle > 0:
		return Idle
	}
	return Unknown
}

// window is a model's context window from OpenCode's cached models.dev list, or
// 0. The list is megabytes of JSON, so SQLite picks the one number out.
func (o *opencodeAdapter) window(ctx context.Context, provider, model string) int64 {
	if provider == "" || model == "" {
		return 0
	}
	unquoted := strings.NewReplacer(`"`, "")
	path := fmt.Sprintf(`$."%s".models."%s".limit.context`, unquoted.Replace(provider), unquoted.Replace(model))
	window, _ := o.windows.get(path, func() (int64, error) {
		rows, err := queryDB(ctx, o.db(), `select json_extract(json_extract(value, '$.body'), ?) as context
			from kv where key like 'models-dev:%:catalog' order by key desc limit 1`, path)
		if err != nil || len(rows) == 0 {
			return 0, err
		}
		return rows[0].number("context"), nil
	})
	return window
}

// copy adds a session_v2 row's new final messages to its session's copy, and the
// question that it waits on. Without a change since the last time it does
// nothing.
func (o *opencodeAdapter) copy(ctx context.Context, session row) error {
	id, updated := session.text("id"), session.number("time_updated")
	if !validID(id) {
		return fmt.Errorf("%q isn't a session's ID", id)
	}
	if at, ok := o.copied[id]; ok && at == updated && updated != 0 {
		return nil
	}
	old, err := os.ReadFile(o.copies.path(id))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return briefly(o.copies.path(id), err)
	}
	old, last := opencodeCopied(old)

	const since = "session_message where session_id = ? and seq > ?"
	messages, err := queryDB(ctx, o.db(), "select id, type, seq, data from "+since+" order by seq", id, last.Seq)
	if err != nil {
		return err
	}
	// After the messages, so that a final one has all its parts.
	rows, err := queryDB(ctx, o.db(), `select message_id, type, data from session_part
		where message_id in (select id from `+since+") order by message_id, ordinal", id, last.Seq)
	if err != nil {
		return err
	}
	parts := map[string][]string{}
	for _, r := range rows {
		message := r.text("message_id")
		parts[message] = append(parts[message], opencodePart(r))
	}
	if folder := session.text("directory"); len(old) == 0 && folder != "" {
		old = fmt.Appendf(nil, `{"type":"session","seq":0,"id":%s,"data":{"directory":%s}}`+"\n",
			opencodeString(id), opencodeString(folder))
	}
	if err := o.copies.write(id, append(old, opencodeLines(last, messages, parts)...)); err != nil {
		return err
	}
	o.copied[id] = updated
	return nil
}

// opencodeLine is what a line of the copy starts with.
type opencodeLine struct {
	Type string `json:"type"`
	Seq  int64  `json:"seq"`
	ID   string `json:"id"`
}

// opencodeCopied is a copy without what a crash left of a line, and its last
// line. One that can't be read is started again.
func opencodeCopied(data []byte) ([]byte, opencodeLine) {
	data = data[:bytes.LastIndexByte(data, '\n')+1]
	lines := bytes.TrimSuffix(data, []byte("\n"))
	var last opencodeLine
	if json.Unmarshal(lines[bytes.LastIndexByte(lines, '\n')+1:], &last) != nil {
		return nil, opencodeLine{}
	}
	return data, last
}

// opencodeLines are what transcript's OpenCode parser reads. They end before the
// first message that isn't final. Its open question comes instead, unless that
// is the copy's last line already.
func opencodeLines(last opencodeLine, messages []row, parts map[string][]string) []byte {
	var out bytes.Buffer
	seq := last.Seq
	for _, m := range messages {
		id, data := m.text("id"), opencodeObject(m.text("data"))
		if m.text("type") == "assistant" && !opencodeFinal(data) {
			question, data := opencodeQuestion(parts[id])
			asked := out.Len() == 0 && last.Type == "question" && last.ID == question
			if data != "" && !asked {
				fmt.Fprintf(&out, `{"type":"question","seq":%d,"id":%s,"data":%s}`+"\n", seq, opencodeString(question), data)
			}
			break
		}
		seq = m.number("seq")
		fmt.Fprintf(&out, `{"type":%s,"seq":%d,"id":%s,"data":%s,"parts":[%s]}`+"\n",
			opencodeString(m.text("type")), seq, opencodeString(id), data, strings.Join(parts[id], ","))
	}
	return out.Bytes()
}

// opencodeFinal tells whether an assistant's message completed or failed.
func opencodeFinal(data string) bool {
	var message struct {
		Time struct {
			Completed any `json:"completed"`
		} `json:"time"`
		Error any `json:"error"`
	}
	_ = json.Unmarshal([]byte(data), &message)
	return message.Time.Completed != nil || message.Error != nil
}

// opencodeQuestion is the first of these parts that waits for an answer.
func opencodeQuestion(parts []string) (id, data string) {
	for _, data := range parts {
		var part struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			State struct {
				Status string `json:"status"`
			} `json:"state"`
		}
		_ = json.Unmarshal([]byte(data), &part)
		if part.Name == "question" && part.State.Status != "completed" && part.State.Status != "error" {
			return part.ID, data
		}
	}
	return "", ""
}

// opencodePart is a part's JSON. Its type is a column of its own, and may be
// left out of its data.
func opencodePart(r row) string {
	data, kind := opencodeObject(r.text("data")), r.text("type")
	if kind == "" || strings.HasPrefix(data, `{"type":`) {
		return data
	}
	typed := `{"type":` + opencodeString(kind)
	if data == "{}" {
		return typed + "}"
	}
	return typed + "," + data[1:]
}

// opencodeObject is a JSON object on one line, empty when text isn't one.
func opencodeObject(text string) string {
	var line bytes.Buffer
	if json.Compact(&line, []byte(text)) != nil || !strings.HasPrefix(line.String(), "{") {
		return "{}"
	}
	return line.String()
}

func opencodeString(s string) string {
	text, _ := json.Marshal(s) // a string never fails
	return string(text)
}

// Subagents are the session's child sessions.
func (o *opencodeAdapter) Subagents(ctx context.Context, s *Session, done map[string]bool) ([]Subagent, error) {
	rows, err := queryDB(ctx, o.db(), `select id, title, agent, time_created, time_updated, time_busy, time_idle
		from session_v2 where parent_id = ? order by time_created`, s.ID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []Subagent
	for _, r := range rows {
		id := r.text("id")
		if !validID(id) {
			continue
		}
		if !done[id] {
			if err := o.copy(ctx, r); err != nil {
				return nil, err
			}
		}
		finished := done[id] || opencodeState(r) == Idle
		all = append(all, Subagent{
			ID:          id,
			Transcript:  o.copies.path(id),
			Type:        r.text("agent"),
			Description: r.text("title"),
			Started:     r.number("time_created") / 1000,
			Updated:     r.number("time_updated") / 1000,
			Finished:    finished,
			Running:     !finished,
		})
	}
	return all, nil
}

func (o *opencodeAdapter) ResumeArgv(s *Session) []string {
	if !validID(s.ID) {
		return nil
	}
	return []string{"opencode", "--session", s.ID}
}
