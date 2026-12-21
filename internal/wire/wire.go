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
	"time"
)

// MaxLine is the size limit of a line in bytes, with its newline.
const MaxLine = 4 << 20

// MethodSubscribe asks for an event's lines, with Subscription as its params.
const MethodSubscribe = "subscribe"

const (
	// MethodStatus takes a StatusAsk and gives a Status.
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
	// MethodHookSession takes a HookCall of an agent whose hooks take no text. Its
	// SessionID replaces the one before it, and without one that stays.
	MethodHookSession = "hook_session"
	// MethodHookTest takes a HookTest, and fails with CodeNoAgent without an agent, or
	// with CodeFailed when its hooks take no text.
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

const (
	// MethodStripToggle takes a StripToggle and gives a SidecarShown. It opens or
	// closes the strip of a pane plugin in the tab, also in a tab without an agent,
	// where the strip then stays after agents came and went. It fails with
	// CodeNoAgent while the daemon isn't connected to Rex, and with CodeFailed for
	// a plugin that is off or has no strip, in the Dashboard's tab, and in a tab
	// with another program's pane of the strip's label.
	MethodStripToggle = "strip_toggle"
	// MethodPondAutoShow takes a SidecarAutoShow, saves it as pond.auto_show, and
	// gives the setting as it is then. Open strips stay, and a tab that has an
	// agent gets none.
	MethodPondAutoShow = "pond_auto_show"
)

// The calls of a strip's pane, `raptorpack pane plugin <name>`. They belong to
// the pane in Hello.Block and to this connection. The daemon runs the strip's
// plugin whether or not its pane is connected.
const (
	// MethodStripAttach takes a StripAttach. From then on EventStripRows brings
	// the pane's StripRows after each change, the first at once, to this client
	// only and without a subscription. A pane that connects again attaches
	// again, and its older connection then gets nothing more. A pane that the
	// daemon doesn't run a plugin for yet gets empty StripRows until it does.
	MethodStripAttach = "strip_attach"
	EventStripRows    = "strip_rows"
	// These need MethodStripAttach first, and fail with CodeBadParams before.
	MethodStripKey    = "strip_key"    // takes a plugin.Key
	MethodStripClick  = "strip_click"  // takes a plugin.Click
	MethodStripResize = "strip_resize" // takes a plugin.Resize: the pane's size, as for StripAttach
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

// MethodDashboardFollow takes nothing. From then on EventDashboardSnapshot brings a
// dashboard.Snapshot of every agent in Rex every 3 seconds, when it has changed, to
// this client only and without a subscription. Nothing is read for it while no
// client follows.
const (
	MethodDashboardFollow  = "dashboard_follow"
	EventDashboardSnapshot = "dashboard_snapshot"
	// MethodDashboardJump takes a DashboardJump and goes to that agent's pane: it brings
	// back its minimized float, gives it the focus, and has each Rex.app show its session
	// and tab. It fails with CodeFailed when Rex has no such agent, and with CodeNoAgent
	// without a connection to Rex.
	MethodDashboardJump = "dashboard_jump"
	// MethodDashboardOpen takes a DashboardOpen. It focuses our open Dashboard wherever
	// it is, and has each Rex.app show it, or else opens one. One that has to select
	// another tab first is closed and opened again by the pane. It fails with
	// CodeNoAgent without a connection to Rex.
	MethodDashboardOpen = "dashboard_open"
)

type DashboardJump struct {
	Block string `json:"block_id"`
}

// Where a Dashboard opens.
const (
	DashboardFloat = "float" // over the pane's tab
	DashboardTab   = "tab"   // in a tab of its own, in the pane's session
)

// DashboardOpen needs Block or For.
type DashboardOpen struct {
	Block string `json:"block_id,omitempty"` // it opens by this pane
	For   string `json:"for,omitempty"`      // or by this one, and selects its tab first
	Place string `json:"place,omitempty"`    // DashboardFloat, DashboardTab, or empty for the default
}

// The plugins of a sidecar. All of it belongs to this connection, which has its
// own process of each plugin, and comes after MethodSessionFollow.
const (
	// MethodPluginShow takes a PluginShow: when another tab is shown, and when the
	// shown plugin's size changes. The plugin starts with its first one. The other
	// calls are for the plugin shown last, and do nothing while that is Session.
	MethodPluginShow = "plugin_show"
	// MethodPluginKey takes a plugin.Key. EventPluginUnused brings back a key that
	// the plugin has no use for, or can't get as it doesn't run.
	MethodPluginKey   = "plugin_key"
	MethodPluginClick = "plugin_click" // takes a plugin.Click
	MethodPluginInput = "plugin_input" // takes a plugin.Input, also for a cancelled one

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

// MethodPluginCall takes a PluginCall, and gives the action's result: any JSON. It
// needs no sidecar, and refuses a plugin that is off. A CodeFailed says why, also
// in the plugin's own words.
const MethodPluginCall = "plugin_call"

// ActionLimit is how long the daemon waits for an action's result. The Rex plugin
// gives a command 25 seconds.
const ActionLimit = 20 * time.Second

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

// The agents' conversation. The daemon finds out by itself who calls: from the process
// at the other end of the connection and the pane in Hello.Block. The message of a
// CodeFailed is written for an agent to act on. The error "stopping" means that nothing
// was saved, but a connection that was lost during a call leaves that open.
const (
	MethodTalkAsk    = "talk_ask"    // takes a TalkAsk and gives a TalkPosted
	MethodTalkSay    = "talk_say"    // takes a TalkSay and gives a TalkPosted
	MethodTalkAnswer = "talk_answer" // takes a TalkReply and gives a TalkPosted
	MethodTalkHold   = "talk_hold"   // the same, with why as the text
	MethodTalkCancel = "talk_cancel" // takes a TalkCancel
	MethodTalkRead   = "talk_read"   // takes a TalkRead and gives TalkPosts
	// MethodTalkChat takes a TalkTab and gives the tab's CHAT as Session has it, which
	// always fits in an answer. For the Dashboard.
	MethodTalkChat = "talk_chat"
	// MethodTalkWait takes a TalkWait and gives a TalkWaited, which can take hours.
	// After a lost connection the same call goes on with it.
	MethodTalkWait = "talk_wait"
	MethodTalkWho  = "talk_who" // takes a TalkWho and gives TalkMembers

	// How the user decides about a held request. Both fail when it isn't held any more,
	// and for everyone but the program of a sidecar that the daemon opened.
	MethodHeldAnswer = "held_answer" // takes a TalkReply and gives a TalkPosted
	MethodHeldCancel = "held_cancel" // takes a TalkCancel
)

// MethodViewOpen takes a ViewOpen, and shows that in a float over the tab of the pane in
// Hello.Block, which gets the focus back.
const MethodViewOpen = "view_open"

// The Hub runs. A CodeFailed says why. Every change goes on when the client leaves, so
// after a lost connection look at the runs before trying again.
const (
	MethodHubStart  = "hub_start"  // takes a HubStart and gives a HubStarted
	MethodHubRead   = "hub_read"   // takes a HubRead and gives a HubOutput
	MethodHubStatus = "hub_status" // takes a HubStatus and gives HubRuns. Call it again to wait for a run
	MethodHubStop   = "hub_stop"   // takes a HubStop and gives a HubRun
	MethodHubSend   = "hub_send"   // takes a HubSend and gives a HubSent
	MethodHubToggle = "hub_toggle" // takes a HubToggle and gives a HubRun
	MethodHubDock   = "hub_dock"   // takes a HubDock and gives a HubDocked
	MethodHubFloat  = "hub_float"  // takes a HubFloat and gives a HubRun, minimized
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

// StatusAsk can be left out.
type StatusAsk struct {
	// OwnStates also reads the agents' own files, for the states that Rex doesn't know
	// and for a question to the user that only the files tell. It's for a person who
	// looks, and not for a pane that asks after each change.
	OwnStates bool `json:"own_states,omitempty"`
}

type RexStatus struct {
	Connected  bool   `json:"connected"`
	Error      string `json:"error,omitempty"` // why not
	Version    string `json:"version,omitempty"`
	Revision   int    `json:"api_revision,omitempty"`
	InstanceID string `json:"instance_id,omitempty"` // another one after Rex Server restarts
	NoInput    bool   `json:"no_input,omitempty"`    // Rex Server can't type into panes, as 1.0.1 can't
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
// hook, as agent.Detect finds it. Only the SessionID may be left out.
type HookCall struct {
	Agent   string `json:"agent"` // an agent.Kind
	PID     int    `json:"pid"`
	Started int64  `json:"started"`
	Event   string `json:"event"`
	// SessionID is only for MethodHookSession.
	SessionID string `json:"session_id,omitempty"`
}

// MaxHookText is the size limit of a HookText's Text in bytes.
const MaxHookText = 9000

type HookText struct {
	Claim string `json:"claim,omitempty"`
	// Text is all that the agent is told. It says by itself that another agent wrote it,
	// so a hook passes it on as it is.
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

// StripToggle names a tab as SidecarToggle does, and the pane plugin whose strip
// opens or closes there.
type StripToggle struct {
	Plugin  string `json:"plugin"`
	Tab     string `json:"tab_id,omitempty"`
	Block   string `json:"block_id,omitempty"`
	Session string `json:"session_id,omitempty"`
	Started bool   `json:"started,omitempty"` // as in SidecarToggle
}

// StripAttach names the pane plugin that the pane is the strip of, and the
// pane's size: all of it is the plugin's rows.
type StripAttach struct {
	Plugin string `json:"plugin"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
}

// StripRows is what a strip's pane shows.
type StripRows struct {
	Render json.RawMessage `json:"render,omitempty"` // the plugin's last plugin.Render, none before its first
	// Error is why the plugin can't be loaded, has ended, or can't be shown. It
	// stands in for the rows, until there are new ones.
	Error string `json:"error,omitempty"`
	// Stopped says that the plugin only starts again when another tab has been
	// shown and then the strip's.
	Stopped bool `json:"stopped,omitempty"`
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

type PluginCall struct {
	Plugin string            `json:"plugin"`
	Action string            `json:"action"`
	Args   map[string]string `json:"args,omitempty"`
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

// ViewOpen names one thing to show.
type ViewOpen struct {
	Post    int64  `json:"post,omitempty"`    // of a thread of the pane's tab
	Request int64  `json:"request,omitempty"` // its question, and what was said about it
	Run     string `json:"run,omitempty"`     // the ID of a Hub run, for its saved answer
}

type LeafOffer struct {
	Ask bool `json:"ask"`
}

// LeafNever says whether leaf is never offered again.
type LeafNever struct {
	On bool `json:"on"`
}

// TalkTab is part of all params of the conversation.
type TalkTab struct {
	// Tab is the address of the caller's tab, for a caller whose pane doesn't tell it.
	// An agent that the daemon knows can only name its own.
	Tab string `json:"tab,omitempty"`
	// TabID is Rex's ID of the tab, which Tab can't name when two tabs have its
	// address. It wins over Tab.
	TabID string `json:"tab_id,omitempty"`
}

type TalkAsk struct {
	TalkTab
	Thread int64  `json:"thread,omitempty"` // 0 starts a new one
	Agents string `json:"agents"`           // such as "codex-1, backend/agy-1"
	Text   string `json:"text"`
}

type TalkSay struct {
	TalkTab
	Thread int64  `json:"thread,omitempty"` // 0 starts a new one
	Text   string `json:"text"`
}

type TalkReply struct {
	TalkTab
	Request int64  `json:"request"`
	Text    string `json:"text"`
}

type TalkCancel struct {
	TalkTab
	Request int64 `json:"request"`
}

// TalkRead names a thread or a request, or neither for the newest threads of the tab.
type TalkRead struct {
	TalkTab
	Thread  int64 `json:"thread,omitempty"`
	Request int64 `json:"request,omitempty"`
	Since   int64 `json:"since,omitempty"` // only posts after this one, but not with Request
	JSON    bool  `json:"json,omitempty"`  // as in TalkPosts
}

// TalkWait names requests or a thread. A thread's are those of its last ask, which is
// the caller's own if it has one there, and all that are still open, but none to the
// caller itself.
type TalkWait struct {
	TalkTab
	Requests []int64 `json:"requests,omitempty"`
	Thread   int64   `json:"thread,omitempty"`
	Seconds  int64   `json:"seconds,omitempty"` // 0 waits without a limit
	JSON     bool    `json:"json,omitempty"`    // as in TalkPosts
}

type TalkWho struct {
	TalkTab // here an agent can also name another tab
}

type TalkPosted struct {
	Thread   int64         `json:"thread"`
	Post     int64         `json:"post"`
	Requests []TalkRequest `json:"requests,omitempty"` // of an ask, one for each agent asked
}

// TalkPosts has the posts as a text that can be printed as it is, and says in it what
// comes from other agents. With JSON in the params it has Threads instead. Both are
// empty without posts.
type TalkPosts struct {
	Text    string       `json:"text,omitempty"`
	Threads []TalkThread `json:"threads,omitempty"`
}

type TalkThread struct {
	ID    int64      `json:"id"`
	Posts []TalkPost `json:"posts"` // the oldest first
}

type TalkPost struct {
	ID       int64         `json:"id"`
	From     TalkSpeaker   `json:"from"`
	Kind     string        `json:"kind"`              // a threads.PostKind
	Request  int64         `json:"request,omitempty"` // what an answer, a hold or a note is about
	At       int64         `json:"at"`                // in seconds since 1970
	Requests []TalkRequest `json:"requests,omitempty"`
	// Text is what From wrote, so unless that is the user or raptorpack it's another
	// agent's and not the user's word. It can have control characters.
	Text string `json:"text"`
}

// TalkSpeaker has a Name only when it's an agent. The name of one in another tab starts
// with that tab's label, which anyone can write, so clean it before it's shown.
type TalkSpeaker struct {
	Author string `json:"author"` // a threads.Author
	Name   string `json:"name,omitempty"`
}

type TalkRequest struct {
	ID     int64       `json:"id"`
	Thread int64       `json:"thread"`
	From   TalkSpeaker `json:"from"`
	To     string      `json:"to"`    // a name, as in TalkSpeaker
	State  string      `json:"state"` // a threads.RequestState
	// Both only of an open request. Blocked is only in TalkWaited and TalkMembers.
	Closed  bool  `json:"closed,omitempty"`  // the agent asked isn't running
	Blocked bool  `json:"blocked,omitempty"` // it waits for the user
	Changed int64 `json:"changed"`           // when it got its State, in seconds since 1970
	Expires int64 `json:"expires"`
}

// Why a wait ended.
const (
	TalkAnswered = "answered" // all of them
	TalkStopped  = "stopped"  // one can't be answered now: its agent is blocked or closed, or it's held or over
	TalkTimeUp   = "time_up"
)

type TalkWaited struct {
	Ended     string        `json:"ended"`
	Requests  []TalkRequest `json:"requests"`
	TalkPosts               // the answers, and raptorpack's and the agents' notes about the requests
}

type TalkMembers struct {
	You     string       `json:"you,omitempty"` // the caller's name, if the daemon knows it as an agent
	Tab     string       `json:"tab"`           // its address, which anyone can write, so clean it before it's shown
	Members []TalkMember `json:"members"`
}

type TalkMember struct {
	Name     string        `json:"name"`
	Agent    string        `json:"agent"`              // an agent.Kind
	State    string        `json:"state"`              // a rex.Pane… state, or "away" while it doesn't run
	Requests []TalkRequest `json:"requests,omitempty"` // to it, those that are open
}

type HubStart struct {
	Agent    string `json:"agent"`              // an agent.Kind, in any case
	Mode     string `json:"mode,omitempty"`     // a hub.Mode, or empty for a oneshot
	Task     string `json:"task,omitempty"`     // only a oneshot needs one
	Model    string `json:"model,omitempty"`    // the agent's own name for it
	Args     string `json:"args,omitempty"`     // more of the agent's options, split on spaces
	ReadOnly bool   `json:"readonly,omitempty"` // only for a Cursor oneshot
	// Folder is a full path, or empty for the one that Parent works in.
	Folder  string `json:"cwd,omitempty"`
	Timeout int64  `json:"timeout,omitempty"` // of a oneshot in seconds, or 0 for 10 minutes
	// Announce false keeps the task of an agent that joins the conversation out of it.
	Announce *bool `json:"announce,omitempty"`
	// Parent is the pane that the run belongs to, or empty for the one in Hello.Block. The
	// run opens in its tab, or if Session is set and doesn't have it, in the tab shown there.
	Parent  string `json:"parent,omitempty"`
	Session string `json:"session,omitempty"`
}

type HubRead struct {
	ID    string `json:"id"`
	Lines int    `json:"lines,omitempty"` // of the pane's text, or 0 for 120
}

// HubStatus names a run, else a pane that opened runs, else a session. Without any it's
// the session of the pane in Hello.Block, or every session when that isn't known.
type HubStatus struct {
	ID      string `json:"id,omitempty"`
	Parent  string `json:"parent,omitempty"`
	Session string `json:"session,omitempty"`
}

type HubStop struct {
	ID string `json:"id"`
}

// HubSend types a message into the pane of an interactive agent or a partner, also one
// that works or has the focus. It isn't marked as another agent's, so the agent takes it
// for the user's. It's refused while the agent asks the user something.
type HubSend struct {
	ID      string `json:"id"`
	Message string `json:"message"` // sent without escape sequences and control characters
}

type HubSent struct {
	HubRun
	Sent bool `json:"sent"` // always true
}

// HubToggle shows a minimized float with the focus, and minimizes a shown one. A docked
// pane only gets the focus.
type HubToggle struct {
	// ID is empty for the newest open run in the session, as HubStatus finds that.
	ID      string `json:"id,omitempty"`
	Session string `json:"session,omitempty"`
	Open    bool   `json:"open,omitempty"` // never minimizes
}

// HubDock moves a float into a split beside the pane that opened it, or beside the tab's
// first one when that isn't in a split there. It takes half a second.
type HubDock struct {
	ID    string `json:"id"`
	Side  string `json:"side,omitempty"`  // right, left, top or bottom, or empty for right
	Share int    `json:"ratio,omitempty"` // the run's, from 1 to 99 percent, or 0 for 40
}

type HubDocked struct {
	HubRun
	Anchor string `json:"anchor_block_id"` // the pane beside it
}

type HubFloat struct {
	ID string `json:"id"`
}

type HubRuns struct {
	Runs []HubRun `json:"runs"` // the oldest first
}

type HubRun struct {
	ID        string `json:"id"`
	Agent     string `json:"agent"`          // an agent.Kind
	Mode      string `json:"mode"`           // a hub.Mode
	Task      string `json:"task,omitempty"` // in HubRuns only its start
	Model     string `json:"model,omitempty"`
	Args      string `json:"args,omitempty"`
	Folder    string `json:"cwd"`
	Name      string `json:"chat_name,omitempty"` // in the conversation
	SessionID string `json:"session_id"`
	TabID     string `json:"window_id"`
	Parent    string `json:"parent_block_id,omitempty"`
	BlockID   string `json:"block_id,omitempty"`
	LayerID   string `json:"layer_id,omitempty"`
	// Layer is minimized, normal, docked or closed, or empty while Rex can't tell.
	Layer string `json:"layer_state,omitempty"`
	// Where hub_dock put it, until hub_float. After a restart of Rex a partner goes there.
	DockSide  string `json:"dock_side,omitempty"`
	DockShare int    `json:"dock_ratio,omitempty"` // in percent
	Status    string `json:"status"`               // a hub.Status
	StoppedBy string `json:"stopped_by,omitempty"` // hub, user or rex, or empty until that is known
	Error     string `json:"error,omitempty"`      // why it couldn't be opened
	ExitCode  *int   `json:"exit_code,omitempty"`  // 127 when the agent isn't installed
	Started   int64  `json:"started"`              // in seconds since 1970, as Finished
	Finished  int64  `json:"finished,omitempty"`
	// ResultFile has the whole answer of a oneshot that ended.
	ResultFile string `json:"result_file,omitempty"`
	// What the pane's programs report, while it's open. It's a rex.PaneStatus, but State can
	// come from the agent's own files, and is empty when neither knows it.
	State string `json:"agent_state,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Msg   string `json:"msg,omitempty"`
}

// The values of HubRun.Layer.
const (
	LayerMinimized = "minimized"
	LayerNormal    = "normal"
	LayerDocked    = "docked"
	LayerClosed    = "closed"
)

type HubStarted struct {
	HubRun
	// Note says that the task isn't in the conversation, and why. The run goes on.
	Note string `json:"note,omitempty"`
}

// HubOutput has a finished oneshot's answer, or the end of the pane's text. It's what an
// agent wrote and not the user's word. It can grow for 2 seconds after Finished.
type HubOutput struct {
	HubRun
	Output string `json:"output"`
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
