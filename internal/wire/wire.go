// Package wire holds the messages between the daemon and its clients, and the
// client.
package wire

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// MaxLine is the size limit of a line in bytes, with its newline.
const MaxLine = 4 << 20

// MethodSubscribe asks for an event's lines, with Subscription as its params.
const MethodSubscribe = "subscribe"

const (
	// MethodStatus gives a Status.
	MethodStatus = "status"
	// EventStatus says that the Status changed, without its data. Subscribe
	// first and then call MethodStatus, or a change in between is missed. A
	// hook call or a pane's title alone doesn't send it.
	EventStatus = "status_changed"
)

// The hook calls that take a HookCall belong to the pane in Hello.Block.
const (
	// MethodHookClaim takes a HookCall and gives a HookText at once, without a
	// Claim when no text waits or a MethodHookWait of the same agent process is
	// open. Each call claims one text.
	MethodHookClaim = "hook_claim"
	// MethodHookWait is MethodHookClaim, but stays open until a text comes or a
	// newer wait of the same agent process replaces it. Every error, also the
	// daemon's "stopping", means that the wait is lost and can be tried again,
	// except CodeBadParams.
	MethodHookWait = "hook_wait"
	// MethodHookConfirm takes a HookConfirm once the agent has the text. A claim
	// that isn't confirmed within 10 seconds ends, and the text is offered again.
	MethodHookConfirm = "hook_confirm"
	// MethodHookTest takes a HookTest, and fails with CodeNoAgent without one.
	MethodHookTest = "hook_test"
)

const (
	// MethodSidecarToggle takes a SidecarToggle and gives a SidecarShown. It
	// opens or closes the tab's sidecar, and fails with CodeNoAgent in a tab
	// without an agent in a split.
	MethodSidecarToggle = "sidecar_toggle"
	// MethodSidecarAutoShow takes a SidecarAutoShow, saves it, and gives the
	// setting as it is then. Open sidecars stay, and a tab that has an agent gets
	// none.
	MethodSidecarAutoShow = "sidecar_auto_show"
)

// The Session calls of a pane. The first two belong to the pane in Hello.Block
// and to this connection.
const (
	// MethodSessionFollow gives a SessionFollowed. From then on EventSessionSnapshot
	// brings a session.Snapshot after each change, to this client only and
	// without a subscription.
	MethodSessionFollow  = "session_follow"
	EventSessionSnapshot = "session_snapshot"
	// EventSessionHidden brings a SessionHidden in the same way. A hidden pane gets
	// no snapshots. Without this event the pane's tab is shown.
	EventSessionHidden = "session_hidden"
	// MethodSessionPin takes a SessionPin, after MethodSessionFollow.
	MethodSessionPin = "session_pin"
	// MethodSessionFold takes a SessionFold and saves it. EventFolds brings every
	// subscriber the new Folds, which all panes share.
	MethodSessionFold = "session_fold"
	EventFolds        = "folds_changed"
)

// The plugins of a sidecar. All of it belongs to this connection, which has its
// own process of each plugin, and comes after MethodSessionFollow.
const (
	// MethodPluginShow takes a PluginShow: when another tab is shown, and when the
	// shown plugin's size changes. The plugin starts with its first one. The other
	// calls are for the plugin shown last, and do nothing while that is Session.
	MethodPluginShow = "plugin_show"
	// MethodPluginKey takes a PluginKey. EventPluginUnused brings back a key that
	// the plugin has no use for, or can't get as it doesn't run.
	MethodPluginKey   = "plugin_key"
	MethodPluginClick = "plugin_click" // takes a PluginClick
	MethodPluginInput = "plugin_input" // takes a PluginInput, also for a cancelled one

	// These events come without a subscription. When one of a plugin would follow
	// another of the same name at once, only the last is sent.

	// EventPluginTabs brings the PluginTabs after each change. A plugin that isn't
	// in it any more was turned off, and Session is shown instead.
	EventPluginTabs   = "plugin_tabs"
	EventPluginRender = "plugin_render" // a PluginRender, also of a tab behind
	EventPluginUnused = "plugin_unused" // a PluginUnused
	EventPluginAsk    = "plugin_ask"    // a PluginAsk
	EventPluginNotice = "plugin_notice" // a PluginNotice
)

// These open a float of ours. Both take a FloatOver, also none from the pane that
// the float goes over, and fail with CodeNoAgent without a connection to Rex.
const (
	MethodSettingsOpen = "settings_open" // the settings screen
	MethodLeafInstall  = "leaf_install"  // the question whether to install leaf
)

// Installing leaf, which the floats with files and diffs ask about.
const (
	// MethodLeafOffer gives a LeafOffer for the float in Hello.Block. With Ask, it
	// counts as asked in the float's tab from then on.
	MethodLeafOffer = "leaf_offer"
	// MethodLeafNever takes a LeafNever and saves it, for all tabs.
	MethodLeafNever = "leaf_never"
)

// Codes of an Error.
const (
	CodeBadParams = "bad_params"
	CodeNoAgent   = "no_agent"
	CodeFailed    = "failed" // the message says why
)

var (
	ErrTooLong    = errors.New("message over the size limit")
	ErrBadLine    = errors.New("broken message")
	ErrNotRunning = errors.New("the raptorpack daemon isn't running")
	ErrGone       = errors.New("lost the connection to the raptorpack daemon")
)

// Message is one line. Which fields are set says what it is: Hello, Welcome,
// ID with Method (a request), ID alone (its answer) or Event.
type Message struct {
	Hello   *Hello          `json:"hello,omitempty"`
	Welcome *Welcome        `json:"welcome,omitempty"`
	ID      uint64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
	Event   string          `json:"event,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type Hello struct {
	Version string `json:"version"`
	Role    string `json:"role"`
	Block   string `json:"block,omitempty"`
}

type Welcome struct {
	Version string `json:"version"`
}

type Subscription struct {
	Event string `json:"event"`
}

// Status is the daemon's view of Rex. Without a connection Agents is the last
// one it had.
type Status struct {
	Version string      `json:"version"`
	Rex     RexStatus   `json:"rex"`
	Agents  []AgentPane `json:"agents"`
}

type RexStatus struct {
	Connected  bool   `json:"connected"`
	Error      string `json:"error,omitempty"` // why not
	Version    string `json:"version,omitempty"`
	Revision   int    `json:"api_revision,omitempty"`
	InstanceID string `json:"instance_id,omitempty"` // another one after Rex Server restarts
}

// AgentPane is a pane that runs an agent. A field that isn't there is unknown.
type AgentPane struct {
	SessionID string `json:"session_id"`
	Session   string `json:"session,omitempty"`
	TabID     string `json:"tab_id"`
	Tab       string `json:"tab,omitempty"`
	BlockID   string `json:"block_id"`
	Label     string `json:"label,omitempty"`
	Title     string `json:"title,omitempty"`
	Agent     string `json:"agent"` // an agent.Kind
	PID       int    `json:"pid,omitempty"`
	Started   int64  `json:"started,omitempty"` // seconds since 1970
	Folder    string `json:"folder,omitempty"`
	Focused   bool   `json:"focused"` // in its session, so in the active tab
	State     string `json:"state"`   // a rex.Pane… state, also "unknown"
	HookEvent string `json:"hook_event,omitempty"`
	HookAt    int64  `json:"hook_at,omitempty"` // its last hook call, in seconds since 1970
}

// HookCall says which agent process called a hook: the nearest agent above the
// hook, as agent.Detect finds it. All fields are needed.
type HookCall struct {
	Agent   string `json:"agent"` // an agent.Kind
	PID     int    `json:"pid"`
	Started int64  `json:"started"`
	Event   string `json:"event"`
}

type HookText struct {
	Claim    string `json:"claim,omitempty"`
	Text     string `json:"text,omitempty"`
	Replaced bool   `json:"replaced,omitempty"` // by a newer wait, so don't try again
}

type HookConfirm struct {
	Claim string `json:"claim"`
}

type HookTest struct {
	Block string `json:"block"`
	Text  string `json:"text"`
}

// SidecarToggle names a tab: by its ID, else by a pane in it, else as the one
// that the session shows. A pane that Rex no longer has counts as left out.
type SidecarToggle struct {
	Tab     string `json:"tab_id,omitempty"`
	Block   string `json:"block_id,omitempty"`
	Session string `json:"session_id,omitempty"`
	// Started says that the caller started the daemon for this. A sidecar that the
	// daemon opened by itself since then stays, or the toggle would hide it.
	Started bool `json:"started,omitempty"`
}

type SidecarShown struct {
	Shown bool `json:"shown"`
}

type SidecarAutoShow struct {
	On *bool `json:"on,omitempty"` // nil only asks
}

// SessionPin shows one member of the tab whichever pane has focus, until it
// leaves the tab. An empty Block follows the focus again.
type SessionPin struct {
	Block string `json:"block"`
}

// SessionHidden says whether the pane's tab is behind another one.
type SessionHidden struct {
	Hidden bool `json:"hidden"`
}

type SessionFold struct {
	Box    string `json:"box"` // a ui.Box's Name
	Folded bool   `json:"folded"`
}

// Folds are the names of the folded boxes.
type Folds struct {
	Folded []string `json:"folded"`
}

// SessionFollowed is how it is when a pane starts to follow. An event is never
// older than that.
type SessionFollowed struct {
	Folds
	PluginTabs
}

// PluginTabs are the plugins that are on, in the order of their tabs.
type PluginTabs struct {
	Plugins []PluginTab `json:"plugins"`
}

type PluginTab struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Badge string `json:"badge,omitempty"`
	// Error is why the plugin can't be loaded, has ended, or can't be shown. It
	// stands in for the rows, until there are new ones.
	Error string `json:"error,omitempty"`
	// Stopped says that the plugin only starts again when another tab has been
	// shown and then this one.
	Stopped bool `json:"stopped,omitempty"`
}

type PluginShow struct {
	Plugin string `json:"plugin"` // a PluginTab's Name, or empty for Session
	// What the tab has for rows: the columns without the last one, which stays
	// empty, and the rows without the tab bar.
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

type PluginKey struct {
	Key string `json:"key"`
}

type PluginClick struct {
	ID string `json:"id"` // of a plugin.Span
}

type PluginInput struct {
	ID   string  `json:"id"`             // of the PluginQuestion
	Text *string `json:"text,omitempty"` // nil when cancelled
}

type PluginRender struct {
	Plugin string          `json:"plugin"`
	Render json.RawMessage `json:"render"` // a plugin.Render
}

type PluginUnused struct {
	Plugin string   `json:"plugin"`
	Keys   []string `json:"keys"` // in the order they were pressed
}

// PluginAsk opens a one-line input in the plugin's tab.
type PluginAsk struct {
	Plugin   string          `json:"plugin"`
	Question *PluginQuestion `json:"question"` // nil closes the open one, as its plugin has ended
}

type PluginQuestion struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Value string `json:"value,omitempty"` // to start with
}

type PluginNotice struct {
	Plugin string `json:"plugin"`
	Text   string `json:"text"`
}

// FloatOver names the tab that a float goes over: by a pane in it, which gets the
// focus back, else as the one that the session shows. Without both it's the tab of
// the pane in Hello.Block.
type FloatOver struct {
	Block   string `json:"block_id,omitempty"`
	Session string `json:"session_id,omitempty"`
}

type LeafOffer struct {
	Ask bool `json:"ask"`
}

// LeafNever says whether leaf is never offered again.
type LeafNever struct {
	On bool `json:"on"`
}

// Error is the daemon's answer to a request that failed.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

type VersionError struct {
	Client, Daemon string
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("this is raptorpack %s, but the daemon is %s", e.Client, e.Daemon)
}

// Encode returns m as a line with its newline, or ErrTooLong.
func Encode(m Message) ([]byte, error) {
	line, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	line = append(line, '\n')
	if len(line) > MaxLine {
		return nil, fmt.Errorf("%w: %d bytes", ErrTooLong, len(line))
	}
	return line, nil
}

type Reader struct {
	lines *bufio.Scanner
}

func NewReader(r io.Reader) *Reader {
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, MaxLine)
	lines.Split(wholeLines)
	return &Reader{lines}
}

// Read returns the next line's message. After ErrBadLine the next line can
// still be read; every other error, such as io.EOF or ErrTooLong, is final.
func (r *Reader) Read() (Message, error) {
	if !r.lines.Scan() {
		err := r.lines.Err()
		switch {
		case err == nil:
			err = io.EOF
		case errors.Is(err, bufio.ErrTooLong):
			err = ErrTooLong
		}
		return Message{}, err
	}
	var m Message
	if err := json.Unmarshal(r.lines.Bytes(), &m); err != nil {
		return Message{}, fmt.Errorf("%w: %w", ErrBadLine, err)
	}
	return m, nil
}

// wholeLines is bufio.ScanLines, except that a line cut off by the end is an
// error and not a line.
func wholeLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return 0, nil, io.ErrUnexpectedEOF
	}
	return 0, nil, nil
}
