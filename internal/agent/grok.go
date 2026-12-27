package agent

import (
	"bytes"
	"cmp"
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
	pending      string // the message whose tools run, which isn't among the others yet
	turns        []grokTurn
}

// grokTurn has the times in ms. A turn that runs has no end.
type grokTurn struct{ start, end uint64 }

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
	Type   string   `json:"type"`
	Text   string   `json:"text"`
	CallID string   `json:"toolCallId"`
	Args   grokTask `json:"args"`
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

// grokReadRoot reads a root blob, which is protobuf: 1 is a message's ID, 4 the
// message whose tools run, 5 the context's use and size, 38 names the call that started a subagent, and 52 is a turn.
func grokReadRoot(data []byte) (ids []string, root grokRoot, ok bool) {
	ok = grokFields(data, func(field, _ uint64, value []byte) {
		switch field {
		case 1:
			ids = append(ids, hex.EncodeToString(value))
		case 4:
			root.pending = string(value)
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
		case 52:
			var turn grokTurn
			grokFields(value, func(field, number uint64, _ []byte) {
				switch field {
				case 3:
					turn.start = number
				case 4:
					turn.end = number
				}
			})
			root.turns = append(root.turns, turn)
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

// root reads a session's root blob. Without IDs it isn't in the database yet.
func (g *grokAdapter) root(ctx context.Context, id, rootID string) ([]string, grokRoot, error) {
	db := g.db(id)
	rows, err := queryDB(ctx, db, "SELECT value FROM cursorDiskKV WHERE key = ?", grokBlob+rootID)
	if err != nil || len(rows) == 0 || rows[0].text("value") == "" {
		return nil, grokRoot{}, err
	}
	ids, root, ok := grokReadRoot([]byte(rows[0].text("value")))
	if !ok {
		return nil, grokRoot{}, grokUnknown(db)
	}
	root.id = rootID
	return ids, root, nil
}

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
	ids, root, err := g.root(ctx, id, rootID)
	if err != nil {
		return "", err
	}
	if ids == nil {
		return kept, nil
	}
	lines := map[string][]byte{}
	for line := range bytes.Lines(old) {
		if m := grokLineID.FindSubmatch(line); m != nil && bytes.HasSuffix(line, []byte("\n")) {
			lines[string(m[1])] = line
		}
	}
	seen := int64(0)
	if len(lines) > 0 {
		seen = time.Now().Unix()
	}
	var missing []string
	for _, id := range ids {
		if lines[id] == nil {
			missing = append(missing, grokBlob+id)
		}
	}
	if len(missing) > 0 {
		texts := map[string]string{}
		list, err := json.Marshal(missing)
		if err != nil {
			return "", err
		}
		rows, err := queryDB(ctx, db, "SELECT key, value FROM cursorDiskKV WHERE key IN (SELECT value FROM json_each(?))", string(list))
		if err != nil {
			return "", err
		}
		for _, r := range rows {
			texts[strings.TrimPrefix(r.text("key"), grokBlob)] = r.text("value")
		}
		times := grokTimes(ids, root.turns, func(id string) string { return cmp.Or(texts[id], string(lines[id])) })
		for id, text := range texts {
			stamp := ""
			if at := cmp.Or(times[id], seen); at != 0 {
				stamp = fmt.Sprintf(`"rexAt":%d,`, at)
			}
			lines[id] = grokLine(id, stamp, text)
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
// grokTimes has the times that are known, in seconds: a turn's start for its prompt,
// and its end for its last message. Grok keeps none with a message, so any other gets
// the time at which a copy first saw it, or none in the first copy. When it has
// another number of prompts than of turns, as after a summary, nothing is known.
func grokTimes(ids []string, turns []grokTurn, text func(id string) string) map[string]int64 {
	var prompts []int
	for i, id := range ids {
		var m grokMessage
		if t := text(id); strings.Contains(t, "<user_query>") && transcript.Decode([]byte(t), &m) == nil && m.Role == "user" {
			prompts = append(prompts, i)
		}
	}
	if len(prompts) != len(turns) {
		return nil
	}
	times := map[string]int64{}
	for i, turn := range turns {
		last := len(ids) - 1
		if i+1 < len(prompts) {
			last = prompts[i+1] - 1
		}
		if last > prompts[i] {
			times[ids[last]] = int64(turn.end / 1000)
		}
		times[ids[prompts[i]]] = int64(turn.start / 1000)
	}
	return times
}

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

// grokTask are a subagent call's arguments. The tool is behind CallDynamicTool, or
// called by itself.
type grokTask struct {
	Type        string    `json:"subagent_type"`
	Description string    `json:"description"`
	Arguments   *grokTask `json:"arguments"`
}

// grokCalls adds the calls and results of a message to tasks and ended, by call ID.
func grokCalls(message []byte, tasks map[string]grokTask, ended map[string]bool) {
	var m grokMessage
	_ = transcript.Decode(message, &m)
	for _, part := range grokParts(m.Content) {
		switch {
		case part.Type == "tool-result":
			ended[part.CallID] = true
		case part.Type != "tool-call":
		case part.Args.Arguments != nil:
			tasks[part.CallID] = *part.Args.Arguments
		default:
			tasks[part.CallID] = part.Args
		}
	}
}

// started are the sessions that these calls started, but for the known ones. Grok
// can take until a subagent's end to give it a folder.
func (g *grokAdapter) started(ctx context.Context, s *Session, calls map[string]grokTask, known []string) (ids []string, err error) {
	entries, err := readDir(filepath.Dir(filepath.Dir(g.db(s.ID))))
	if err != nil {
		return nil, err
	}
	for _, id := range grokSince(entries, s.Started) {
		if id == s.ID || slices.Contains(known, id) {
			continue
		}
		meta, err := g.meta(ctx, id)
		if err != nil {
			continue
		}
		if _, root, err := g.root(ctx, id, meta.Manifest.Root); err == nil && root.call != "" && calls[root.call] != (grokTask{}) {
			ids = append(ids, id)
		}
	}
	return ids, ctx.Err()
}

// grokSince are the sessions with a folder that changed since then.
func grokSince(entries []fs.DirEntry, started int64) (ids []string) {
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && e.IsDir() && ValidID(e.Name()) && info.ModTime().Unix() >= started-startSlack {
			ids = append(ids, e.Name())
		}
	}
	return ids
}

// Subagents are sessions too. One is finished once its copy ends with an answer or
// the parent has the call's result.
func (g *grokAdapter) Subagents(ctx context.Context, s *Session, done map[string]bool) ([]Subagent, error) {
	if !ValidID(s.ID) {
		return nil, nil
	}
	return g.subagents.get(grokParent{s.ID, s.Started}, func() ([]Subagent, error) {
		var children []string
		folders, err := filepath.Glob(filepath.Join(g.home(), "agent-host", "projects", "*", "agent-transcripts", s.ID, "subagents"))
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			entries, err := readDir(folder)
			if err != nil {
				return nil, err
			}
			children = append(children, grokSince(entries, s.Started)...)
		}

		tasks, ended := map[string]grokTask{}, map[string]bool{}
		if root := g.copied[s.ID]; root.pending != "" {
			grokCalls([]byte(root.pending), tasks, ended)
			started, err := g.started(ctx, s, tasks, children)
			if err != nil {
				return nil, err
			}
			children = append(children, started...)
		}
		if len(children) == 0 {
			return nil, nil
		}
		copied, _ := os.ReadFile(s.Transcript)
		for line := range bytes.Lines(copied) {
			if bytes.Contains(line, []byte(`"toolCallId"`)) {
				grokCalls(line, tasks, ended)
			}
		}

		var all []Subagent
		for _, id := range children {
			path := g.copies.path(id)
			if _, err := fileInfo(path); !done[id] || err != nil || g.copied[id].id == "" {
				// One that can't be read is listed without a transcript.
				path = ""
				if meta, err := g.meta(ctx, id); err == nil {
					path, _ = g.sync(ctx, id, meta.Manifest.Root)
				}
			}
			call := g.copied[id].call
			all = append(all, Subagent{
				ID:          id,
				Transcript:  path,
				Type:        tasks[call].Type,
				Description: tasks[call].Description,
				Finished:    done[id] || ended[call] || grokState(path) == Idle,
			})
		}
		started := func(s Subagent) uint64 {
			if turns := g.copied[s.ID].turns; len(turns) > 0 {
				return turns[0].start
			}
			return math.MaxUint64
		}
		slices.SortStableFunc(all, func(a, b Subagent) int { return cmp.Compare(started(a), started(b)) })
		return all, ctx.Err()
	})
}

func (g *grokAdapter) ResumeArgv(s *Session) []string {
	if !ValidID(s.ID) {
		return nil
	}
	return []string{"grok", "--resume", s.ID}
}
