package plugin

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"slices"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// MaxLine is the size limit of a line in bytes, with its newline.
const MaxLine = 1 << 20

// Grace is how long a plugin has to end by itself after shutdown, before TERM.
const Grace = 2 * time.Second

// MayBeDone ends the error of a call that didn't get its answer.
const MayBeDone = "The action may have been done all the same"

var (
	ErrTooLong = errors.New("message over the size limit")
	ErrBadLine = errors.New("broken message")
)

// Message is one JSON line to or from a plugin: one of the structs below, as a
// value.
type Message interface {
	kind() string // its "type"
}

// The messages to a plugin.
type (
	Init struct {
		Protocol int    `json:"protocol"`
		Theme    string `json:"theme"` // an agent.Kind
		Cols     int    `json:"cols"`
		Rows     int    `json:"rows"`
		DataDir  string `json:"data_dir"`
	}
	// Context is about the selected agent. What is unknown is empty or 0.
	Context struct {
		Agent        string     `json:"agent"` // an agent.Kind
		Cwd          string     `json:"cwd"`
		Repo         string     `json:"repo"`
		TurnFiles    []TurnFile `json:"turn_files"`
		LastPromptAt int64      `json:"last_prompt_at"` // seconds since 1970
		SessionID    string     `json:"session_id"`
		WindowID     string     `json:"window_id"`
		TurnUnknown  bool       `json:"turn_unknown,omitempty"` // so TurnFiles says nothing
	}
	TurnFile struct {
		Path    string `json:"path"`
		Status  string `json:"status"` // as in git: "A", "M" or "D"
		Added   int    `json:"added"`
		Removed int    `json:"removed"`
		Patch   string `json:"patch"`
		Cut     bool   `json:"cut,omitempty"` // some or all of the patch is missing
	}
	Resize struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	Visible struct {
		Visible bool `json:"visible"`
	}
	// Tab is about the plugin's tab: its agents and its other panes, without the
	// plugin's own pane, sidecars and helper panes. Times are seconds since 1970.
	Tab struct {
		Agents []TabAgent `json:"agents"`
		Panes  []TabPane  `json:"panes"`
	}
	TabAgent struct {
		Block      string        `json:"block"` // its pane
		Agent      string        `json:"agent"` // an agent.Kind
		Name       string        `json:"name"`
		Model      string        `json:"model"`
		Effort     string        `json:"effort"`
		State      string        `json:"state"`
		Started    int64         `json:"started"`
		Pid        int           `json:"pid"`
		Transcript string        `json:"transcript"`
		Cwd        string        `json:"cwd"`
		Focused    bool          `json:"focused"`
		Subagents  []TabSubagent `json:"subagents"`
	}
	TabSubagent struct {
		Type        string `json:"type"`
		Description string `json:"description"`
		Started     int64  `json:"started"`
	}
	TabPane struct {
		Block   string `json:"block"`
		Label   string `json:"label"`
		Program string `json:"program"`
		Pid     int    `json:"pid"`
		Started int64  `json:"started"`
		Cwd     string `json:"cwd"`
		Exit    *int   `json:"exit"` // the shell's last exit code, nil when unknown
		Port    int    `json:"port"` // it listens on, 0 for none
		Focused bool   `json:"focused"`
	}
	Key struct {
		Key string `json:"key"`
	}
	Click struct {
		ID string `json:"id"` // of a Span
	}
	Input struct {
		ID   string  `json:"id"`             // of the AskInput
		Text *string `json:"text,omitempty"` // nil when cancelled
	}
	Call struct {
		ID     string            `json:"id"`
		Action string            `json:"action"`
		Args   map[string]string `json:"args,omitempty"`
	}
	Shutdown struct{}
)

// The messages from a plugin. Render is in rows.go.
type (
	Unused struct {
		Key string `json:"key"`
	}
	Badge struct {
		Text string `json:"text"` // empty for none
	}
	Open struct {
		Kind string `json:"kind"`           // "file", "diff" or "patch"
		Path string `json:"path"`           // for "patch" in Init.DataDir
		Line int    `json:"line,omitempty"` // of a "file", from 1
		Mode string `json:"mode,omitempty"` // of a "diff": "staged", "unstaged", "head", "base" or "untracked"
		Base string `json:"base,omitempty"` // for the mode "base"
	}
	AskInput struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Value string `json:"value,omitempty"`
	}
	Result struct {
		ID     string          `json:"id"` // of the Call
		Result json.RawMessage `json:"result,omitempty"`
		Error  string          `json:"error,omitempty"`
	}
	Notify struct {
		Text string `json:"text"`
	}
	Log struct {
		Text string `json:"text"`
	}
	// Focus asks for a pane of the plugin's tab to be focused.
	Focus struct {
		Block string `json:"block"`
	}
)

// Unknown has a type that this version doesn't know. Ignore it.
type Unknown struct {
	Type string `json:"-"`
}

func (Init) kind() string      { return "init" }
func (Context) kind() string   { return "context" }
func (Resize) kind() string    { return "resize" }
func (Visible) kind() string   { return "visible" }
func (Tab) kind() string       { return "tab" }
func (Key) kind() string       { return "key" }
func (Click) kind() string     { return "click" }
func (Input) kind() string     { return "input" }
func (Call) kind() string      { return "call" }
func (Shutdown) kind() string  { return "shutdown" }
func (Render) kind() string    { return "render" }
func (Unused) kind() string    { return "unused" }
func (Badge) kind() string     { return "badge" }
func (Open) kind() string      { return "open" }
func (AskInput) kind() string  { return "ask_input" }
func (Result) kind() string    { return "result" }
func (Notify) kind() string    { return "notify" }
func (Log) kind() string       { return "log" }
func (Focus) kind() string     { return "focus" }
func (u Unknown) kind() string { return u.Type }

var decoders = map[string]func(line []byte) (Message, error){
	"init":      decode[Init],
	"context":   decode[Context],
	"resize":    decode[Resize],
	"visible":   decode[Visible],
	"tab":       decode[Tab],
	"key":       decode[Key],
	"click":     decode[Click],
	"input":     decode[Input],
	"call":      decode[Call],
	"shutdown":  decode[Shutdown],
	"render":    decode[Render],
	"unused":    decode[Unused],
	"badge":     decode[Badge],
	"open":      decode[Open],
	"ask_input": decode[AskInput],
	"result":    decode[Result],
	"notify":    decode[Notify],
	"log":       decode[Log],
	"focus":     decode[Focus],
}

func decode[M Message](line []byte) (Message, error) {
	var m M
	err := json.Unmarshal(line, &m)
	return m, err
}

// Encode returns m as a line with its newline, or ErrTooLong. A Tab's lists are
// never null in the JSON; one that doesn't fit loses its agents' last subagents,
// then its last panes, and then its last agents. A Context loses
// its largest patches until it fits, and then its last files. A Render loses its
// last rows. A Result that doesn't fit becomes its error, as the host would end
// the plugin for it.
func Encode(m Message) ([]byte, error) {
	switch long := m.(type) {
	case Context:
		m = long.fit()
	case Render:
		m = long.fit()
	case Tab:
		m = long.fit()
	}
	line, err := encode(m)
	if r, ok := m.(Result); ok && err == nil && len(line) > MaxLine {
		line, err = encode(Result{ID: r.ID, Error: fmt.Sprintf("the answer is too big: %d bytes, over the limit of %d", len(line), MaxLine)})
	}
	if err == nil && len(line) > MaxLine {
		return nil, fmt.Errorf("%w: %d bytes", ErrTooLong, len(line))
	}
	return line, err
}

// Send writes m in a single Write, so several goroutines can send to one
// os.File.
func Send(w io.Writer, m Message) error {
	line, err := Encode(m)
	if err == nil {
		_, err = w.Write(line)
	}
	return err
}

func encode(m Message) ([]byte, error) {
	fields, err := marshal(m)
	if err != nil {
		return nil, err
	}
	line := fmt.Appendf(nil, `{"type":%q`, m.kind())
	if len(fields) > len("{}\n") {
		line = append(line, ',')
	}
	return append(line, fields[1:]...), nil
}

// marshal gives a line of JSON. It leaves <, > and & alone, which json.Marshal
// makes six bytes each.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return b.Bytes(), err
}

// size is for values that always encode.
func size(v any) int {
	line, _ := marshal(v)
	return len(line)
}

// room is how many bytes m's line has left.
func room(m Message) int {
	line, _ := encode(m)
	return MaxLine - len(line)
}

func (c Context) fit() Context {
	if c.TurnFiles == nil {
		c.TurnFiles = []TurnFile{} // never null in the JSON
	}
	if room(c) >= 0 {
		return c
	}
	whole := c.TurnFiles
	c.TurnFiles = slices.Clone(whole)
	var patched []int
	for i, f := range whole {
		if f.Patch != "" {
			patched = append(patched, i)
			c.TurnFiles[i].Patch, c.TurnFiles[i].Cut = "", true
		}
	}
	for room(c) < 0 && len(c.TurnFiles) > 0 {
		c.TurnFiles = c.TurnFiles[:len(c.TurnFiles)*9/10]
	}
	left := room(c)
	slices.SortStableFunc(patched, func(a, b int) int {
		return cmp.Compare(len(whole[a].Patch), len(whole[b].Patch))
	})
	for _, i := range patched {
		if i >= len(c.TurnFiles) {
			continue
		}
		if left -= size(whole[i].Patch); left < 0 {
			break
		}
		c.TurnFiles[i] = whole[i]
	}
	return c
}

func (t Tab) fit() Tab {
	t = t.filled()
	if room(t) >= 0 {
		return t
	}
	t.Agents = slices.Clone(t.Agents) // the caller's are left alone
	for cut := true; cut && room(t) < 0; {
		cut = false
		for i, a := range t.Agents {
			if n := len(a.Subagents); n > 0 {
				t.Agents[i].Subagents, cut = a.Subagents[:n*9/10], true
			}
		}
	}
	for room(t) < 0 && len(t.Panes) > 0 {
		t.Panes = t.Panes[:len(t.Panes)*9/10]
	}
	for room(t) < 0 && len(t.Agents) > 0 {
		t.Agents = t.Agents[:len(t.Agents)*9/10]
	}
	return t
}

func (t Tab) filled() Tab {
	if t.Agents == nil {
		t.Agents = []TabAgent{}
	}
	if t.Panes == nil {
		t.Panes = []TabPane{}
	}
	if slices.ContainsFunc(t.Agents, func(a TabAgent) bool { return a.Subagents == nil }) {
		t.Agents = slices.Clone(t.Agents)
		for i := range t.Agents {
			if t.Agents[i].Subagents == nil {
				t.Agents[i].Subagents = []TabSubagent{}
			}
		}
	}
	return t
}

type Reader struct {
	lines *bufio.Scanner
}

func NewReader(r io.Reader) *Reader {
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, MaxLine)
	return &Reader{lines}
}

// Read returns the next line's message, checked and with its text cleaned. After
// ErrBadLine the next line can still be read; every other error, such as io.EOF
// or ErrTooLong, is final.
func (r *Reader) Read() (Message, error) {
	if !r.lines.Scan() {
		err := r.lines.Err()
		switch {
		case err == nil:
			err = io.EOF
		case errors.Is(err, bufio.ErrTooLong):
			err = ErrTooLong
		}
		return nil, err
	}
	m, err := parseLine(r.lines.Bytes())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadLine, err)
	}
	return m, nil
}

// Received is a message that Messages read, or the error that ended the reading.
type Received struct {
	Message
	Err error
}

// Messages reads in for a plugin's program, without the broken lines, until in
// ends or ctx is done. The last one it sends has an error, such as io.EOF.
func Messages(ctx context.Context, in io.Reader) <-chan Received {
	out := make(chan Received)
	go func() {
		for r := NewReader(in); ; {
			m, err := r.Read()
			if errors.Is(err, ErrBadLine) {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case out <- Received{m, err}:
			}
			if err != nil {
				return
			}
		}
	}()
	return out
}

// Recovered, deferred by a plugin's program, makes a panic an error, as the app
// shows the last line of standard error. The trace before it is for the log.
func Recovered(err *error) {
	if p := recover(); p != nil {
		debug.PrintStack()
		*err = fmt.Errorf("it broke: %v", p)
	}
}

func parseLine(line []byte) (Message, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return nil, err
	}
	if head.Type == "" {
		return nil, errors.New("type is missing")
	}
	decode := decoders[head.Type]
	if decode == nil {
		return Unknown{Type: head.Type}, nil
	}
	m, err := decode(line)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", head.Type, err)
	}
	switch m := m.(type) {
	case Open:
		return m, m.check()
	case Render:
		return m.clean(), nil
	case Badge:
		m.Text = ui.Clean(m.Text)
		return m, nil
	case AskInput:
		m.Title, m.Value = ui.Clean(m.Title), ui.Clean(m.Value)
		return m, nil
	case Result:
		m.Error = ui.Clean(m.Error)
		return m, nil
	case Notify:
		m.Text = ui.Clean(m.Text)
		return m, nil
	case Log:
		m.Text = ui.Clean(m.Text)
		return m, nil
	}
	return m, nil
}

func (o Open) check() error {
	switch o.Kind {
	case "file", "patch":
	case "diff":
		if !slices.Contains([]string{"staged", "unstaged", "head", "base", "untracked"}, o.Mode) {
			return fmt.Errorf("open: mode must be staged, unstaged, head, base or untracked, not %q", o.Mode)
		}
		if o.Mode == "base" && o.Base == "" {
			return errors.New("open: base is missing")
		}
	default:
		return fmt.Errorf("open: kind must be file, diff or patch, not %q", o.Kind)
	}
	if o.Path == "" {
		return errors.New("open: path is missing")
	}
	if o.Line < 0 {
		return fmt.Errorf("open: line must be 1 or more, not %d", o.Line)
	}
	return nil
}
