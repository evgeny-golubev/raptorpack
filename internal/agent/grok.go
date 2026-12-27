package agent

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	grokTTL   = 3 * time.Second
	grokSpace = " \t\n\v\f\r"
)

func init() {
	adapters[Grok] = func(h *host) Adapter {
		// Nothing else deletes the copies of Cursor's chats, which 2.7 made.
		cursor := copies{folder: h.paths.Transcripts("cursor")}
		cursor.prune()
		return &grokAdapter{
			host:      h,
			openFiles: openFiles,
			copies:    copies{folder: h.paths.Transcripts(string(Grok))},
			copied:    map[string]grokRoot{},
			sessions:  cache[paneKey, *Session]{ttl: grokTTL},
			subagents: cache[grokParent, []Subagent]{ttl: grokTTL},
		}
	}
}

// grokAdapter reads sessions, each a database of its own:
// ~/.grok/agent-host/sessions/<session>/session.sqlite. It has the ID of the
// session's root blob, which lists the IDs of the message blobs in order. Grok's
// own JSONL logs have no tool results.
type grokAdapter struct {
	host      *host
	openFiles func(context.Context, int) (string, error)
	copies    copies
	copied    map[string]grokRoot // as each session was last copied
	sessions  cache[paneKey, *Session]
	subagents cache[grokParent, []Subagent]
}

type grokParent struct {
	id      string
	started int64
}

// grokRoot is what a root blob has beside the messages.
type grokRoot struct {
	id           string
	used, window uint64 // tokens
	call         string // of the parent's tool that started this subagent
}

type grokMeta struct {
	Manifest struct {
		Root string `json:"latestRootBlobIdHex"`
	}
	Listing struct {
		Title string `json:"title"`
	}
	Model struct {
		ID         string `json:"modelId"`
		Parameters []struct {
			ID    string `json:"id"`
			Value string `json:"value"`
		} `json:"parameters"`
	}
}

type grokMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type grokPart struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	CallID string `json:"toolCallId"`
}

func (g *grokAdapter) home() string {
	return envPath("GROK_HOME", filepath.Join(g.host.paths.Home, ".grok"))
}

func (g *grokAdapter) db(id string) string {
	return filepath.Join(g.home(), "agent-host", "sessions", id, "session.sqlite")
}

// Session may keep State too, as that only changes with the copy.
func (g *grokAdapter) Session(ctx context.Context, p Pane) (*Session, error) {
	return g.sessions.get(paneKey{p.Identity, p.Folder}, func() (*Session, error) { return g.read(ctx, p) })
}

func (g *grokAdapter) read(ctx context.Context, p Pane) (*Session, error) {
	id, err := g.find(ctx, p)
	if id == "" || err != nil {
		return nil, err
	}
	meta, err := g.meta(ctx, id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	path, err := g.sync(ctx, id, meta.Manifest.Root)
	if err != nil {
		return nil, err
	}
	s := &Session{
		ID:         id,
		Transcript: path,
		Folder:     p.Folder,
		Title:      meta.Listing.Title,
		Started:    p.Started,
		Model:      meta.Model.ID,
		ModelLabel: meta.Model.ID,
		State:      grokState(path),
	}
	for _, parameter := range meta.Model.Parameters {
		if parameter.ID == "reasoning_effort" {
			s.Effort = parameter.Value
		}
	}
	if root := g.copied[id]; root.window > 0 && root.window <= math.MaxInt64 {
		used := min(100, float64(root.used)/float64(root.window)*100)
		s.Used, s.Status.Window = &used, int64(root.window)
	}
	return s, nil
}

var grokLease = regexp.MustCompile(`(?m)^n.*/session-leases/([A-Za-z0-9-]+)\.lock$`)

// find is the session that Grok lists for the process, or empty. It doesn't list
// one of `grok -p`, which still holds the session's lock.
func (g *grokAdapter) find(ctx context.Context, p Pane) (string, error) {
	var active []struct {
		ID      string `json:"session_id"`
		PID     int    `json:"pid"`
		Started int64  `json:"pid_start"` // µs
		Opened  string `json:"opened_at"`
	}
	err := readJSON(filepath.Join(g.home(), "active_sessions.json"), &active)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	id, opened := "", ""
	for _, a := range active {
		// A crash leaves its line behind, and another Grok can get the PID.
		another := p.Started != 0 && a.Started != 0 && a.Started/1e6 < p.Started-startSlack
		if a.PID == p.PID && !another && ValidID(a.ID) && a.Opened >= opened {
			id, opened = a.ID, a.Opened
		}
	}
	if id != "" {
		return id, nil
	}
	files, err := g.openFiles(ctx, p.PID)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if lease := grokLease.FindStringSubmatch(files); err == nil && lease != nil && ValidID(lease[1]) {
		return lease[1], nil
	}
	return "", nil
}

func grokUnknown(db string) error { return files.Briefly(db, errors.New("unknown format")) }

// meta has no root for a session without a message.
func (g *grokAdapter) meta(ctx context.Context, id string) (meta grokMeta, err error) {
	db := g.db(id)
	rows, err := queryDB(ctx, db, "SELECT key, value FROM ItemTable WHERE key IN "+
		"('agentHost:sessionManifest', 'agentHost:listingProjection', 'agentHost:turnModel')")
	if err != nil {
		return meta, err
	}
	for _, r := range rows {
		var into any
		switch r.text("key") {
		case "agentHost:sessionManifest":
			into = &meta.Manifest
		case "agentHost:listingProjection":
			into = &meta.Listing
		default:
			into = &meta.Model
		}
		if transcript.Decode([]byte(r.text("value")), into) != nil {
			return grokMeta{}, grokUnknown(db)
		}
	}
	return meta, nil
}

const grokBlob = "agentKv:blob:" // before a blob's ID in its key

const grokCallPrefix = "subagent-task-"

// grokReadRoot reads a root blob, which is protobuf: 1 is a message's ID, 5 the
// context's use and size, and 38 names the call that started a subagent.
func grokReadRoot(data []byte) (ids []string, root grokRoot, ok bool) {
	ok = grokFields(data, func(field, _ uint64, value []byte) {
		switch field {
		case 1:
			ids = append(ids, hex.EncodeToString(value))
		case 5:
			grokFields(value, func(field, number uint64, _ []byte) {
				switch field {
				case 1:
					root.used = number
				case 2:
					root.window = number
				}
			})
		case 38:
			root.call, _ = strings.CutPrefix(string(value), grokCallPrefix)
			if root.call == string(value) {
				root.call = ""
			}
		}
	})
	bad := slices.ContainsFunc(ids, func(id string) bool { return len(id) != 64 })
	return ids, root, ok && !bad && len(ids) > 0
}

// grokFields calls each with the fields of a protobuf message: number is for a
// varint, value for bytes. It is false when the data isn't such a message.
func grokFields(data []byte, each func(field, number uint64, value []byte)) bool {
	for len(data) > 0 {
		tag, n := binary.Uvarint(data)
		if n <= 0 || tag>>3 == 0 {
			return false
		}
		data = data[n:]
		size := uint64(0)
		switch tag & 7 {
		case 0:
			number, n := binary.Uvarint(data)
			if n <= 0 {
				return false
			}
			each(tag>>3, number, nil)
			data = data[n:]
			continue
		case 1:
			size = 8
		case 2:
			if size, n = binary.Uvarint(data); n <= 0 {
				return false
			}
			data = data[n:]
		case 5:
			size = 4
		default:
			return false
		}
		if size > uint64(len(data)) {
			return false
		}
		if tag&7 == 2 {
			each(tag>>3, 0, data[:size])
		}
		data = data[size:]
	}
	return true
}

var grokLineID = regexp.MustCompile(`^\{"rexId":"([0-9a-f]+)",`)

// sync copies the session's messages when its root changed, and returns the
// copy's path. While a blob isn't in the database yet, that is the last full copy,
// or empty without one. Blob IDs are hashes of the content, so the same root has
// the same messages, and a line that was copied before stays right.
func (g *grokAdapter) sync(ctx context.Context, id, rootID string) (string, error) {
	path, db := g.copies.path(id), g.db(id)
	if _, err := fileInfo(path); err == nil && rootID != "" && g.copied[id].id == rootID {
		return path, nil
	}
	old, err := os.ReadFile(path)
	kept := path
	if errors.Is(err, fs.ErrNotExist) {
		kept = ""
	} else if err != nil {
		return "", files.Briefly(path, err)
	}
	if rootID == "" {
		return kept, nil
	}
	rows, err := queryDB(ctx, db, "SELECT value FROM cursorDiskKV WHERE key = ?", grokBlob+rootID)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 || rows[0].text("value") == "" {
		return kept, nil
	}
	ids, root, ok := grokReadRoot([]byte(rows[0].text("value")))
	if !ok {
		return "", grokUnknown(db)
	}
	root.id = rootID

	lines := map[string][]byte{}
	for line := range bytes.Lines(old) {
		if m := grokLineID.FindSubmatch(line); m != nil && bytes.HasSuffix(line, []byte("\n")) {
			lines[string(m[1])] = line
		}
	}
	// Grok keeps no times, so a message that came after the first copy gets
	// the time at which a copy first saw it.
	stamp := ""
	if len(lines) > 0 {
		stamp = fmt.Sprintf(`"rexAt":%d,`, time.Now().Unix())
	}
	var missing []string
	for _, id := range ids {
		if lines[id] == nil {
			missing = append(missing, grokBlob+id)
		}
	}
	if len(missing) > 0 {
		list, err := json.Marshal(missing)
		if err != nil {
			return "", err
		}
		rows, err := queryDB(ctx, db, "SELECT key, value FROM cursorDiskKV WHERE key IN (SELECT value FROM json_each(?))", string(list))
		if err != nil {
			return "", err
		}
		for _, r := range rows {
			id := strings.TrimPrefix(r.text("key"), grokBlob)
			lines[id] = grokLine(id, stamp, r.text("value"))
		}
	}

	var data bytes.Buffer
	for _, id := range ids {
		line, ok := lines[id]
		if !ok {
			return kept, nil
		}
		data.Write(line)
	}
	if err := g.copies.write(id, data.Bytes()); err != nil {
		return "", err
	}
	g.copied[id] = root
	return path, nil
}

// grokLine is empty for a blob that isn't a message.
func grokLine(id, stamp, text string) []byte {
	body, ok := strings.CutPrefix(strings.TrimLeft(text, grokSpace), "{")
	body = strings.TrimLeft(body, grokSpace)
	if !ok || strings.HasPrefix(body, "}") {
		return nil
	}
	// Raw newlines in JSON can only be whitespace between tokens.
	body = strings.NewReplacer("\r", " ", "\n", " ").Replace(body)
	return []byte(`{"rexId":"` + id + `",` + stamp + body + "\n")
}

// grokParts is empty for a plain text.
func grokParts(content json.RawMessage) []grokPart {
	var parts []grokPart
	_ = transcript.Decode(content, &parts)
	return parts
}

// grokState comes from a copy's last message: an answer that calls no tools
// ends the turn.
func grokState(path string) State {
	var line []byte
	// One message can be very long, so it reads more until it has a whole one.
	for size := int64(64 << 10); ; size *= 8 {
		text, err := tail(path, size)
		if err != nil {
			return Unknown
		}
		line = bytes.TrimRight(text, grokSpace)
		start := bytes.LastIndexByte(line, '\n') + 1
		line = line[start:]
		if start > 0 || int64(len(text)) < size {
			break
		}
	}
	var last grokMessage
	if transcript.Decode(line, &last) != nil {
		return Unknown
	}
	if last.Role != "assistant" {
		return Working
	}
	var answer string
	_ = transcript.Decode(last.Content, &answer)
	for _, part := range grokParts(last.Content) {
		switch part.Type {
		case "tool-call":
			return Working
		case "text":
			answer += part.Text
		}
	}
	if strings.Trim(answer, grokSpace) == "" {
		return Working
	}
	return Idle
}

// grokTask has the names under which Grok's log keeps the call of a subagent. The
// tool is behind CallDynamicTool, or called by itself.
type grokTask struct {
	Type        string    `json:"subagent_type"`
	Description string    `json:"description"`
	Arguments   *grokTask `json:"arguments"`
}

// grokTasks are the calls in a session's own log, by ID. It has them as soon as they
// start, and the database once they end.
func grokTasks(log string) map[string]grokTask {
	tasks := map[string]grokTask{}
	data, _ := os.ReadFile(log)
	for line := range bytes.Lines(data) {
		if !bytes.Contains(line, []byte(`"subagent_type"`)) {
			continue
		}
		var m struct {
			Message struct {
				Content []struct {
					ID    string   `json:"id"`
					Input grokTask `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		_ = transcript.Decode(line, &m)
		for _, call := range m.Message.Content {
			if call.Input.Arguments != nil {
				call.Input = *call.Input.Arguments
			}
			tasks[call.ID] = call.Input
		}
	}
	return tasks
}

// grokEnded has the calls whose results are in a copy.
func grokEnded(copied string) map[string]bool {
	ended := map[string]bool{}
	data, _ := os.ReadFile(copied)
	for line := range bytes.Lines(data) {
		if !bytes.Contains(line, []byte(`"tool-result"`)) {
			continue
		}
		var m grokMessage
		_ = transcript.Decode(line, &m)
		for _, part := range grokParts(m.Content) {
			if part.Type == "tool-result" {
				ended[part.CallID] = true
			}
		}
	}
	return ended
}

// Subagents have a folder each beside the session's own log. One is finished once
// its copy ends with an answer or the parent has the call's result.
func (g *grokAdapter) Subagents(ctx context.Context, s *Session, done map[string]bool) ([]Subagent, error) {
	if !ValidID(s.ID) {
		return nil, nil
	}
	return g.subagents.get(grokParent{s.ID, s.Started}, func() ([]Subagent, error) {
		logs, err := filepath.Glob(filepath.Join(g.home(), "agent-host", "projects", "*", "agent-transcripts", s.ID))
		if err != nil || len(logs) == 0 {
			return nil, err
		}
		entries, err := readDir(filepath.Join(logs[0], "subagents"))
		if err != nil {
			return nil, err
		}
		type child struct {
			id string
			at time.Time
		}
		var children []child
		for _, e := range entries {
			info, err := e.Info()
			if err == nil && e.IsDir() && ValidID(e.Name()) && info.ModTime().Unix() >= s.Started-startSlack {
				children = append(children, child{e.Name(), info.ModTime()})
			}
		}
		if len(children) == 0 {
			return nil, nil
		}
		slices.SortStableFunc(children, func(a, b child) int { return a.at.Compare(b.at) })

		tasks, ended := grokTasks(filepath.Join(logs[0], s.ID+".jsonl")), grokEnded(s.Transcript)
		var all []Subagent
		for _, c := range children {
			path := g.copies.path(c.id)
			if _, err := fileInfo(path); !done[c.id] || err != nil || g.copied[c.id].id == "" {
				// One that can't be read is listed without a transcript.
				path = ""
				if meta, err := g.meta(ctx, c.id); err == nil {
					path, _ = g.sync(ctx, c.id, meta.Manifest.Root)
				}
			}
			call := g.copied[c.id].call
			all = append(all, Subagent{
				ID:          c.id,
				Transcript:  path,
				Type:        tasks[call].Type,
				Description: tasks[call].Description,
				Finished:    done[c.id] || ended[call] || grokState(path) == Idle,
			})
		}
		return all, ctx.Err()
	})
}

func (g *grokAdapter) ResumeArgv(s *Session) []string {
	if !ValidID(s.ID) {
		return nil
	}
	return []string{"grok", "--resume", s.ID}
}
