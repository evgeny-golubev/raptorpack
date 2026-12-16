package agent

import (
	"bytes"
	"cmp"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	cursorTTL = 3 * time.Second
	// A chat may seem this many seconds older than the program that created it.
	cursorStartSlack = 2
	cursorSpace      = " \t\n\v\f\r"
)

func init() {
	adapters[Cursor] = func(h *host) Adapter {
		return &cursorAdapter{
			host:      h,
			copies:    copies{folder: h.paths.Transcripts(string(Cursor))},
			copied:    map[string]string{},
			holds:     map[int]cursorHold{},
			sessions:  cache[cursorPane, *Session]{ttl: cursorTTL},
			subagents: cache[cursorParent, []Subagent]{ttl: cursorTTL},
		}
	}
}

// cursorAdapter reads chats, each a database of its own:
// ~/.cursor/chats/<md5 of the folder>/<chat>/store.db. Its `meta` has the
// chat's name and root blob, which lists the IDs of the message blobs in order.
type cursorAdapter struct {
	host      *host
	copies    copies
	copied    map[string]string // the root blob each chat was last copied at
	holds     map[int]cursorHold
	sessions  cache[cursorPane, *Session]
	subagents cache[cursorParent, []Subagent]
}

type cursorPane struct {
	Identity
	folder string
}

type cursorParent struct {
	id, folder string
	started    int64
}

// cursorHold is the chat a process shows. choices counts the new chats it could
// pick from, and is 0 when its command line names the chat.
type cursorHold struct {
	Identity
	chat    string
	choices int
}

type cursorMeta struct {
	Root     string  `json:"latestRootBlobId"`
	Name     string  `json:"name"`
	Created  float64 `json:"createdAt"` // ms
	Model    string  `json:"lastUsedModel"`
	Subagent *struct {
		Parent string `json:"parentAgentId"`
		Call   string `json:"toolCallId"`
		Type   string `json:"typeName"`
	} `json:"subagentInfo"`
}

type cursorChat struct {
	id, db string
	meta   cursorMeta
	err    error // why meta can't be read
}

type cursorMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type cursorPart struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	CallID string `json:"toolCallId"`
	Args   struct {
		Description string `json:"description"`
	} `json:"args"`
}

func (c *cursorAdapter) folder(workspace string) string {
	sum := md5.Sum([]byte(workspace))
	return filepath.Join(c.host.paths.Home, ".cursor", "chats", hex.EncodeToString(sum[:]))
}

// Session may keep State too, as that only changes with the copy.
func (c *cursorAdapter) Session(ctx context.Context, p Pane) (*Session, error) {
	if p.Folder == "" {
		return nil, nil
	}
	return c.sessions.get(cursorPane{p.Identity, p.Folder}, func() (*Session, error) { return c.read(ctx, p) })
}

func (c *cursorAdapter) read(ctx context.Context, p Pane) (*Session, error) {
	chat, err := c.find(ctx, p)
	if chat == nil || err != nil {
		return nil, err
	}
	path, err := c.sync(ctx, chat)
	if path == "" || err != nil {
		return nil, err
	}
	label := chat.meta.Model
	if strings.HasPrefix(label, "auto") {
		label = "Auto"
	}
	return &Session{
		ID:         chat.id,
		Transcript: path,
		Folder:     p.Folder,
		Title:      chat.meta.Name,
		Started:    p.Started,
		Model:      chat.meta.Model,
		ModelLabel: label,
		State:      cursorState(path),
	}, nil
}

var cursorResume = regexp.MustCompile(`\s--resume[= ]+([A-Za-z0-9][A-Za-z0-9-]*)`)

// cursorResumeID is the chat given with --resume on a command line, or empty.
func cursorResumeID(args string) string {
	if m := cursorResume.FindStringSubmatch(args); m != nil && validID(m[1]) {
		return m[1]
	}
	return ""
}

// find is the chat named on the pane's command line, else the folder's newest
// one since the program started that isn't a subagent's and is free.
func (c *cursorAdapter) find(ctx context.Context, p Pane) (*cursorChat, error) {
	// Without the command line a resumed chat could be missed for a guess.
	args, err := c.host.args(ctx, p.PID)
	if err != nil {
		return nil, err
	}
	if id := cursorResumeID(args); id != "" {
		chat := cursorChat{id: id, db: filepath.Join(c.folder(p.Folder), id, "store.db")}
		if chat.meta, err = cursorReadMeta(ctx, chat.db); errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		c.hold(p.Identity, id, 0)
		return &chat, err
	}
	if p.Started == 0 {
		return nil, nil
	}

	since := p.Started - cursorStartSlack
	chats, err := c.recent(ctx, p.Folder, since)
	if err != nil {
		return nil, err
	}
	var best *cursorChat
	var failed error
	choices := 0
	for _, chat := range chats {
		if chat.err != nil {
			if held := c.holds[p.PID]; held.Identity == p.Identity && held.chat == chat.id {
				return nil, chat.err // or the pane would change to another chat
			}
			failed = cmp.Or(failed, chat.err)
			continue
		}
		if chat.meta.Subagent != nil || chat.meta.Created/1000 < float64(since) {
			continue
		}
		choices++
		if best == nil && c.free(ctx, chat.id, p.Identity) {
			best = &chat
		}
	}
	if best == nil {
		return nil, failed
	}
	c.hold(p.Identity, best.id, choices)
	return best, nil
}

// free tells whether a process may guess that a chat is its own: no other live
// one holds it, or the holder guessed too, started earlier and has another chat
// to fall back on. A later process is the closer match for a chat that both
// could have started.
func (c *cursorAdapter) free(ctx context.Context, chat string, id Identity) bool {
	for pid, h := range c.holds {
		if pid == id.PID || h.chat != chat || h.Started < id.Started && h.choices > 1 {
			continue
		}
		if c.host.running(ctx, h.Identity) {
			return false
		}
		delete(c.holds, pid)
	}
	return true
}

// hold takes the chat from those that only guessed it. They look again rather
// than keep a cached session.
func (c *cursorAdapter) hold(id Identity, chat string, choices int) {
	for pid, h := range c.holds {
		if pid != id.PID && h.chat == chat && h.choices > 0 {
			delete(c.holds, pid)
			maps.DeleteFunc(c.sessions.hits, func(p cursorPane, _ cached[*Session]) bool { return p.PID == pid })
		}
	}
	c.holds[id.PID] = cursorHold{id, chat, choices}
}

// recent are the chats of a workspace that changed since then, newest first.
func (c *cursorAdapter) recent(ctx context.Context, workspace string, since int64) ([]cursorChat, error) {
	folder := c.folder(workspace)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, briefly(folder, err)
	}
	var chats []cursorChat
	for _, e := range entries {
		db := filepath.Join(folder, e.Name(), "store.db")
		if !e.IsDir() || !validID(e.Name()) || !cursorChanged(db, since) && !cursorChanged(db+"-wal", since) {
			continue
		}
		chat := cursorChat{id: e.Name(), db: db}
		if chat.meta, chat.err = cursorReadMeta(ctx, db); !errors.Is(chat.err, fs.ErrNotExist) {
			chats = append(chats, chat)
		}
	}
	slices.SortStableFunc(chats, func(a, b cursorChat) int { return cmp.Compare(b.meta.Created, a.meta.Created) })
	return chats, ctx.Err()
}

func cursorChanged(path string, since int64) bool {
	info, err := os.Stat(path)
	return err == nil && info.ModTime().Unix() >= since
}

func cursorUnknown(db string) error { return briefly(db, errors.New("unknown format")) }

// cursorReadMeta is empty for a chat that Cursor has only begun to create.
func cursorReadMeta(ctx context.Context, db string) (meta cursorMeta, err error) {
	rows, err := queryDB(ctx, db, "SELECT value FROM meta WHERE key = '0'")
	if err != nil || len(rows) == 0 {
		return meta, err
	}
	data, err := hex.DecodeString(rows[0].text("value"))
	if err != nil || !cursorDecode(data, &meta) {
		return cursorMeta{}, cursorUnknown(db)
	}
	return meta, nil
}

// cursorDecode leaves out values of an unexpected type. It's false for what
// isn't JSON.
func cursorDecode(data []byte, v any) bool {
	err := json.Unmarshal(data, v)
	_, wrongType := errors.AsType[*json.UnmarshalTypeError](err)
	return err == nil || wrongType
}

// cursorMessageIDs are those a root blob starts with: protobuf field 1, 32 bytes
// each. The fields after them are other chat state.
func cursorMessageIDs(root []byte) ([]string, bool) {
	var ids []string
	for bytes.HasPrefix(root, []byte{0x0a, 32}) {
		if len(root) < 34 {
			return nil, false
		}
		ids = append(ids, hex.EncodeToString(root[2:34]))
		root = root[34:]
	}
	return ids, len(ids) > 0
}

var cursorLineID = regexp.MustCompile(`^\{"rexId":"([0-9a-f]+)",`)

// sync copies the chat's messages when its root changed, and returns the copy's
// path. While a blob isn't in the database yet, that is the last full copy, or
// empty without one. Blob IDs are hashes of the content, so the same root has
// the same messages, and a line that was copied before stays right.
func (c *cursorAdapter) sync(ctx context.Context, chat *cursorChat) (string, error) {
	path, root := c.copies.path(chat.id), chat.meta.Root
	if _, err := fileInfo(path); err == nil && root != "" && c.copied[chat.id] == root {
		return path, nil
	}
	old, err := os.ReadFile(path)
	kept := path
	if errors.Is(err, fs.ErrNotExist) {
		kept = ""
	} else if err != nil {
		return "", briefly(path, err)
	}
	rows, err := queryDB(ctx, chat.db, "SELECT data FROM blobs WHERE id = ?", root)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 || rows[0].text("data") == "" {
		return kept, nil
	}
	ids, ok := cursorMessageIDs([]byte(rows[0].text("data")))
	if !ok {
		return "", cursorUnknown(chat.db)
	}

	lines := map[string][]byte{}
	for line := range bytes.Lines(old) {
		if m := cursorLineID.FindSubmatch(line); m != nil && bytes.HasSuffix(line, []byte("\n")) {
			lines[string(m[1])] = line
		}
	}
	// Cursor keeps no times, so a message that came after the first copy gets
	// the time at which a copy first saw it.
	stamp := ""
	if len(lines) > 0 {
		stamp = fmt.Sprintf(`"rexAt":%d,`, time.Now().Unix())
	}
	var missing []string
	for _, id := range ids {
		if lines[id] == nil {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		list, err := json.Marshal(missing)
		if err != nil {
			return "", err
		}
		rows, err := queryDB(ctx, chat.db, "SELECT id, data FROM blobs WHERE id IN (SELECT value FROM json_each(?))", string(list))
		if err != nil {
			return "", err
		}
		for _, r := range rows {
			lines[r.text("id")] = cursorLine(r.text("id"), stamp, r.text("data"))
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
	if err := c.copies.write(chat.id, data.Bytes()); err != nil {
		return "", err
	}
	c.copied[chat.id] = root
	return path, nil
}

// cursorLine is empty for a blob that isn't a message.
func cursorLine(id, stamp, text string) []byte {
	body, ok := strings.CutPrefix(strings.TrimLeft(text, cursorSpace), "{")
	body = strings.TrimLeft(body, cursorSpace)
	if !ok || strings.HasPrefix(body, "}") {
		return nil
	}
	// Raw newlines in JSON can only be whitespace between tokens.
	body = strings.NewReplacer("\r", " ", "\n", " ").Replace(body)
	return []byte(`{"rexId":"` + id + `",` + stamp + body + "\n")
}

// cursorParts is empty for a plain text.
func cursorParts(content json.RawMessage) []cursorPart {
	var parts []cursorPart
	cursorDecode(content, &parts)
	return parts
}

// cursorState comes from a copy's last message: an answer that calls no tools
// ends the turn.
func cursorState(path string) State {
	var line []byte
	// One message can be very long, so it reads more until it has a whole one.
	for size := int64(64 << 10); ; size *= 8 {
		text, err := tail(path, size)
		if err != nil {
			return Unknown
		}
		line = bytes.TrimRight(text, cursorSpace)
		start := bytes.LastIndexByte(line, '\n') + 1
		line = line[start:]
		if start > 0 || int64(len(text)) < size {
			break
		}
	}
	var last cursorMessage
	if !cursorDecode(line, &last) {
		return Unknown
	}
	if last.Role != "assistant" {
		return Working
	}
	var answer string
	cursorDecode(last.Content, &answer)
	for _, part := range cursorParts(last.Content) {
		switch part.Type {
		case "tool-call":
			return Working
		case "text":
			answer += part.Text
		}
	}
	if strings.Trim(answer, cursorSpace) == "" {
		return Working
	}
	return Idle
}

// cursorTask is the description of a Task call in the parent's copy, and whether
// its result is there.
func cursorTask(parent []byte, call string) (description string, done bool) {
	if call == "" {
		return "", false
	}
	for line := range bytes.Lines(parent) {
		if !bytes.Contains(line, []byte(call)) {
			continue
		}
		var m cursorMessage
		cursorDecode(line, &m)
		for _, part := range cursorParts(m.Content) {
			if part.CallID != call {
				continue
			}
			switch part.Type {
			case "tool-call":
				description = part.Args.Description
			case "tool-result":
				done = true
			}
		}
	}
	return description, done
}

// Subagents are the chats in the folder that name this one as their parent. One
// is finished once its copy ends with an answer or the parent has the Task
// call's result. Cursor saves the parent's call only then, so the description
// comes late. It may remove a finished subagent's chat.
func (c *cursorAdapter) Subagents(ctx context.Context, s *Session, done map[string]bool) ([]Subagent, error) {
	if s.Folder == "" {
		return nil, nil
	}
	return c.subagents.get(cursorParent{s.ID, s.Folder, s.Started}, func() ([]Subagent, error) {
		chats, err := c.recent(ctx, s.Folder, cmp.Or(s.Started, time.Now().Unix())-cursorStartSlack)
		if err != nil || len(chats) == 0 {
			return nil, err
		}
		parent, err := os.ReadFile(s.Transcript)
		if err != nil {
			return nil, briefly(s.Transcript, err)
		}
		var all []Subagent
		for _, chat := range slices.Backward(chats) {
			info := chat.meta.Subagent
			if chat.err != nil || info == nil || info.Parent != s.ID {
				continue
			}
			path := c.copies.path(chat.id)
			if _, err := fileInfo(path); !done[chat.id] || err != nil {
				// One that can't be read is listed without a transcript.
				path, _ = c.sync(ctx, &chat)
			}
			description, finished := cursorTask(parent, info.Call)
			finished = finished || done[chat.id] || cursorState(path) == Idle
			all = append(all, Subagent{
				ID:          chat.id,
				Transcript:  path,
				Type:        info.Type,
				Description: description,
				Started:     int64(chat.meta.Created / 1000),
				Finished:    finished,
				Running:     !finished,
			})
		}
		return all, ctx.Err()
	})
}

func (c *cursorAdapter) ResumeArgv(s *Session) []string {
	if !validID(s.ID) {
		return nil
	}
	return []string{"cursor-agent", "--resume", s.ID}
}
