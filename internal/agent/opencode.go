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
	opencodeBatch     = 100 // messages read at once
)

func init() {
	adapters[OpenCode] = func(h *host) Adapter {
		return &opencodeAdapter{
			host:     h,
			sessions: cache[opencodeKey, *Session]{ttl: opencodeTTL},
			windows:  cache[string, int64]{ttl: opencodeWindowTTL},
			copies:   copies{folder: h.paths.Transcripts(string(OpenCode))},
			copied:   map[string]int64{},
			copyTime: time.Second,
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
	copyTime time.Duration    // of one call of copy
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
	if _, err := o.copy(ctx, r); err != nil {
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
// nothing. A very long session takes several calls, as the panes of all others
// wait meanwhile: whole says that nothing is left.
func (o *opencodeAdapter) copy(ctx context.Context, session row) (whole bool, err error) {
	id, updated := session.text("id"), session.number("time_updated")
	path := o.copies.path(id)
	if at, ok := o.copied[id]; ok && at == updated && updated != 0 {
		if _, err := fileInfo(path); err == nil {
			return true, nil
		}
	}
	// Before the copy is read: the cleanup may delete it, and it starts again then.
	if err := o.copies.prepare(id); err != nil {
		return false, err
	}
	line, last, err := opencodeCopied(path)
	if err != nil {
		return false, briefly(path, err)
	}
	// Before the messages, or an answer that ends meanwhile could seem cut off.
	rows, err := queryDB(ctx, o.db(), "select max(seq) as seq from session_message where session_id = ? and type = 'assistant'", id)
	if err != nil {
		return false, err
	}
	var latest int64
	if len(rows) > 0 {
		latest = rows[0].number("seq")
	}

	var lines []byte
	if folder := session.text("directory"); last.Type == "" && folder != "" {
		lines = fmt.Appendf(nil, `{"type":"session","seq":0,"id":%s,"data":{"directory":%s}}`+"\n",
			opencodeString(id), opencodeString(folder))
	}
	for start, seq := time.Now(), last.Seq; ; lines = nil {
		messages, parts, err := o.messages(ctx, id, seq)
		if err != nil {
			return false, err
		}
		final, upTo, open, ended := opencodeLines(messages, parts, seq, latest)
		seq, lines = upTo, append(lines, final...)
		if len(lines) > 0 {
			line = nil
		}
		ended = ended || len(messages) < opencodeBatch
		if ended {
			asked := opencodeQuestion(seq, nil)
			if line != nil && last.Type == "question" {
				asked = string(line)
			}
			if question := opencodeQuestion(seq, open); question != asked {
				lines = append(lines, question+"\n"...)
			}
		}
		if err := appendFile(path, lines); err != nil {
			return false, briefly(path, err)
		}
		if ended {
			o.copied[id] = updated
			return true, nil
		}
		if time.Since(start) >= o.copyTime {
			return false, nil
		}
	}
}

// messages are the session's next ones after seq, with the parts of each.
func (o *opencodeAdapter) messages(ctx context.Context, id string, seq int64) ([]row, map[string][]string, error) {
	messages, err := queryDB(ctx, o.db(), "select id, type, seq, data from session_message where session_id = ? and seq > ? order by seq limit ?",
		id, seq, opencodeBatch)
	if err != nil || len(messages) == 0 {
		return nil, nil, err
	}
	if messages[0].number("seq") <= seq { // a text, and the copy would never end
		return nil, nil, fmt.Errorf("%s: unknown format", filepath.Base(o.db()))
	}
	// After the messages, so that a final one has all its parts.
	rows, err := queryDB(ctx, o.db(), `select message_id, type, data from session_part where message_id in
		(select id from session_message where session_id = ? and seq > ? and seq <= ?) order by message_id, ordinal`,
		id, seq, messages[len(messages)-1].number("seq"))
	if err != nil {
		return nil, nil, err
	}
	parts := map[string][]string{}
	for _, r := range rows {
		message := r.text("message_id")
		parts[message] = append(parts[message], opencodePart(r))
	}
	return messages, parts, nil
}

// opencodeLine is what a line of the copy starts with.
type opencodeLine struct {
	Type string `json:"type"`
	Seq  int64  `json:"seq"`
	ID   string `json:"id"`
}

// opencodeCopied is a copy's last line, read from the file's end until it's whole.
// It cuts off what a crash left of another one. A copy that can't be read is
// deleted, to start again.
func opencodeCopied(path string) (line []byte, last opencodeLine, err error) {
	for size := int64(64 << 10); ; size *= 8 {
		text, err := tail(path, size)
		if errors.Is(err, fs.ErrNotExist) || err == nil && len(text) == 0 {
			return nil, last, nil
		}
		if err != nil {
			return nil, last, err
		}
		whole := text[:bytes.LastIndexByte(text, '\n')+1]
		line = bytes.TrimSuffix(whole, []byte("\n"))
		start := bytes.LastIndexByte(line, '\n') + 1
		if start == 0 && int64(len(text)) == size {
			continue
		}
		line = line[start:]
		if json.Unmarshal(line, &last) != nil || last.Type == "" {
			return nil, opencodeLine{}, os.Remove(path)
		}
		if rest := len(text) - len(whole); rest > 0 {
			info, err := os.Stat(path)
			if err != nil {
				return nil, last, err
			}
			return line, last, os.Truncate(path, info.Size()-int64(rest))
		}
		return line, last, nil
	}
}

// opencodeLines are what transcript's OpenCode parser reads of these messages,
// which come after seq. They end before the first answer that isn't final: upTo is
// the message before it, and open its parts. One with a later answer, up to latest,
// never becomes final, since OpenCode was killed meanwhile, and is left out.
func opencodeLines(messages []row, parts map[string][]string, seq, latest int64) (lines []byte, upTo int64, open []string, ended bool) {
	var out bytes.Buffer
	for _, m := range messages {
		id, data := m.text("id"), opencodeObject(m.text("data"))
		if m.text("type") == "assistant" && !opencodeFinal(data) {
			if m.number("seq") >= latest {
				return out.Bytes(), seq, parts[id], true
			}
			seq = m.number("seq")
			continue
		}
		seq = m.number("seq")
		fmt.Fprintf(&out, `{"type":%s,"seq":%d,"id":%s,"data":%s,"parts":[%s]}`+"\n",
			opencodeString(m.text("type")), seq, opencodeString(id), data, strings.Join(parts[id], ","))
	}
	return out.Bytes(), seq, nil, false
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

// opencodeQuestion is the line for the first of these parts that waits for an
// answer. Without one it has no ID, which ends the question before it.
func opencodeQuestion(seq int64, parts []string) string {
	id, question := "", "{}"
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
			id, question = part.ID, data
			break
		}
	}
	return fmt.Sprintf(`{"type":"question","seq":%d,"id":%s,"data":%s}`, seq, opencodeString(id), question)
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
		finished := done[id]
		if !finished {
			whole, err := o.copy(ctx, r)
			if err != nil {
				return nil, err
			}
			finished = whole && opencodeState(r) == Idle // a finished one isn't copied again
		}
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
