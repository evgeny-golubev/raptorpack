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
	"regexp"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// MaxLine is the size limit of a line in bytes, with its newline.
const MaxLine = 4 << 20

// MethodStatus takes a StatusAsk and gives a Status.
const MethodStatus = "status"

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
	// MethodHookQuestion takes a HookQuestion and stays open until it gives a
	// HookAnswers. Its errors are like those of MethodHookWait: the hook calls again
	// with the same ID, except after CodeBadParams.
	MethodHookQuestion = "hook_question"
	// MethodHookQuestionDone takes a HookQuestionDone once Claude has the answers.
	MethodHookQuestionDone = "hook_question_done"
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
	// MethodSettingsChanged takes no params and gives an empty reply. It says
	// that the settings file changed, so the daemon reads it again.
	MethodSettingsChanged = "settings_changed"
	// MethodSidecarSelect takes a SidecarSelect and gives an empty reply. The
	// sidecar shows that agent's details without moving the focus, until the agent
	// leaves the tab or the tab's focus moves. It fails with CodeNoAgent when the
	// daemon feeds no such sidecar.
	MethodSidecarSelect = "sidecar_select"
	// MethodSidecarDiff takes a SidecarDiff and gives an empty reply. It opens the
	// diff of a file that the sidecar's Changes tab shows in a split on the
	// sidecar's left, in place of the sidecar's last one. It fails with
	// CodeNoAgent when the daemon feeds no such sidecar, and with CodeFailed when
	// the file isn't in the scope.
	MethodSidecarDiff = "sidecar_diff"
)

// MethodPondToggle takes a SidecarToggle and gives a SidecarShown. It opens or closes the
// tab's crab pond, and one opened in a tab without an agent stays until it's toggled
// again. It fails with CodeFailed in the Dashboard's tab and in one with another program's
// pond, and with CodeNoAgent without a connection to Rex.
const MethodPondToggle = "pond_toggle"

const (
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
	// MethodDashboardClose takes a DashboardClose and closes that Dashboard, only one
	// of ours.
	MethodDashboardClose = "dashboard_close"
	// MethodDashboardMessage takes a DashboardMessage and gives an empty reply. It types
	// the message into the pane of an idle agent, only for the program of the Dashboard or
	// the sidecar in Hello.Block, one that the daemon opened.
	MethodDashboardMessage = "dashboard_message"
)

type DashboardJump struct {
	Block     string `json:"block_id"`
	Dashboard string `json:"dashboard,omitempty"` // closed after the jump when it is our Dashboard float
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

type DashboardClose struct {
	Block string `json:"block_id"`
}

type DashboardMessage struct {
	Block   string `json:"block_id"`         // the agent's
	Message string `json:"message"`          // sent without escape sequences and control characters
	Insert  bool   `json:"insert,omitempty"` // without Enter, and also while the agent works
}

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
	// MethodTalkWait takes a TalkWait and gives a TalkWaited, which can take hours.
	// After a lost connection the same call goes on with it.
	MethodTalkWait = "talk_wait"
	MethodTalkWho  = "talk_who" // takes a TalkWho and gives TalkMembers

	// How the user decides about a held request. Both fail when it isn't held any more,
	// and for everyone but the program of a sidecar that the daemon opened.
	MethodHeldAnswer = "held_answer" // takes a TalkReply and gives a TalkPosted
	MethodHeldCancel = "held_cancel" // takes a TalkCancel
)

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

// The routines. The daemon finds out who calls as for the conversation, and refuses an
// agent all but MethodRoutineList, MethodRoutineShow, MethodRoutineForm, MethodRoutineOff
// and an add without On. That only guards against mistakes: a caller that doesn't run under its agent isn't known.
const (
	MethodRoutineList = "routine_list" // gives Routines
	MethodRoutineShow = "routine_show" // takes a RoutineShow and gives a Routine
	MethodRoutineAdd  = "routine_add"  // takes a RoutineEdit and gives a Routine
	MethodRoutineEdit = "routine_edit" // the same, for one that is there

	// These take a RoutineName and give the Routine as it is then, or as it was before the
	// delete. MethodRoutineRun takes a RoutineStart, and is answered once the agent has
	// started or couldn't.
	MethodRoutineOn     = "routine_on"
	MethodRoutineOff    = "routine_off"
	MethodRoutineRun    = "routine_run"
	MethodRoutineSkip   = "routine_skip" // forgets the missed starts
	MethodRoutineDelete = "routine_delete"

	// MethodRoutineOpen takes a RoutineOpen. It goes to the agent of a run that goes on, and
	// closes the Dashboard float that asked. The answer of an ended run, or why it failed,
	// opens in a float. It fails with CodeFailed when there is nothing to show.
	MethodRoutineOpen = "routine_open"

	// MethodRoutineAsk takes a RoutineAsk, and opens a float of the plugin that asks the user.
	// It only asks about on and run for a routine that an agent added and that never ran. The
	// plugin's MethodRoutineOn and MethodRoutineRun for such a one need a Seen.
	MethodRoutineAsk = "routine_ask"

	// MethodRoutineForm takes a RoutineAsk and gives the RoutineForm for its float.
	MethodRoutineForm = "routine_form"
)

// Claude's question that its hook holds, by its ID, and Autopilot. All but MethodQuestionShow
// are refused for an agent, as for the routines.
const (
	MethodQuestionShow = "question_show" // takes a QuestionName and gives a QuestionShown
	// MethodQuestionAnswer takes a QuestionAnswer and gives an empty reply once Claude has
	// the answer. That goes on when the client leaves.
	MethodQuestionAnswer = "question_answer"
	// MethodQuestionAsk takes a QuestionAsk, and opens the plugin's float for the answer, or
	// goes to the one that is open for this question.
	MethodQuestionAsk = "question_ask"
	// MethodQuestionAutopilot takes a QuestionAutopilot and gives an empty reply.
	MethodQuestionAutopilot = "question_autopilot"
	// MethodAutopilotAllowed takes no params and gives an empty reply when the caller may
	// change Autopilot's settings, which it then does itself.
	MethodAutopilotAllowed = "autopilot_allowed"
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
	ErrNotRunning = errors.New("the RaptorPack daemon isn't running")
	ErrGone       = errors.New("lost the connection to the RaptorPack daemon")
)

// Message is one line. Which fields are set says what it is: Hello, Welcome,
// ID with Method (a request) or ID alone (its answer).
type Message struct {
	Hello   *Hello          `json:"hello,omitempty"`
	Welcome *Welcome        `json:"welcome,omitempty"`
	ID      uint64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type Hello struct {
	Version string `json:"version"`
	Role    string `json:"role"`
	Block   string `json:"block,omitempty"`
}

type Welcome struct {
	Version string `json:"version"`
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
	// looks.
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
// hook, as agent.Detect finds it. Only the SessionID and the Tool may be left out.
type HookCall struct {
	Agent   string `json:"agent"` // an agent.Kind
	PID     int    `json:"pid"`
	Started int64  `json:"started"`
	Event   string `json:"event"`
	// SessionID is only for MethodHookSession.
	SessionID string `json:"session_id,omitempty"`
	// Tool is the tool that ran, only from Claude's "post-tool".
	Tool string `json:"tool,omitempty"`
}

// HookQuestion is an AskUserQuestion call of Claude, with a random ID from its hook.
type HookQuestion struct {
	HookCall
	ID        string     `json:"id"`
	Questions []Question `json:"questions"`
}

// Question has the field names of Claude's own AskUserQuestion.
type Question struct {
	Header      string           `json:"header"`
	Text        string           `json:"question"`
	MultiSelect bool             `json:"multiSelect"`
	Options     []QuestionOption `json:"options"`
}

type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

type HookAnswers struct {
	Answers map[string]string `json:"answers,omitempty"` // by the question's Text
	Over    bool              `json:"over,omitempty"`    // it ended without an answer from here
}

type HookQuestionDone struct {
	ID string `json:"id"`
}

type QuestionName struct {
	ID string `json:"id"`
}

// The states of a question.
const (
	QuestionOpen     = "open"
	QuestionAnswered = "answered" // through MethodQuestionAnswer
	QuestionOver     = "over"     // in any other way, also for an ID that nobody knows
)

type QuestionShown struct {
	ID        string     `json:"id"`
	State     string     `json:"state"`
	Questions []Question `json:"questions,omitempty"` // cleaned, in Claude's order
}

type QuestionAnswer struct {
	QuestionName
	Answers []QuestionPick `json:"answers"` // one for each question, in their order
}

type QuestionAsk struct {
	QuestionName
	// Block is a pane of the tab to ask in, or empty for the one in Hello.Block.
	Block string `json:"block_id,omitempty"`
}

type QuestionAutopilot struct {
	Agent string `json:"agent"`        // the pane of a Claude
	On    *bool  `json:"on,omitempty"` // or the other way round than now without it
}

// QuestionPick has either Options or a Text.
type QuestionPick struct {
	Options []int  `json:"options,omitempty"` // their places, from 1. Only one without MultiSelect
	Text    string `json:"text,omitempty"`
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

// SidecarToggle names a tab, for its sidecar or its pond: by its ID, else by a pane in
// it, else as the one that the session shows. A pane that Rex no longer has counts as
// left out.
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

// SidecarSelect names a sidecar block and an agent block in its tab.
type SidecarSelect struct {
	Sidecar string `json:"sidecar"`
	Agent   string `json:"agent"`
}

// SidecarDiff names a sidecar block, a scope of its changes (turn, uncommitted,
// branch or pr) and a file's path in it.
type SidecarDiff struct {
	Sidecar string `json:"sidecar"`
	Scope   string `json:"scope"`
	Path    string `json:"path"`
}

// TalkTab is part of all params of the conversation.
type TalkTab struct {
	// Tab is the address of the caller's tab, for a caller whose pane doesn't tell it.
	// An agent that the daemon knows can only name its own.
	Tab string `json:"tab,omitempty"`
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
	ReadOnly bool   `json:"readonly,omitempty"` // only for a Grok oneshot
	// Folder is a full path, or empty for the one that Parent works in.
	Folder  string `json:"cwd,omitempty"`
	Timeout int64  `json:"timeout,omitempty"` // of a oneshot in seconds, or 0 for 10 minutes
	// Announce false keeps the task of an agent that joins the conversation out of it.
	Announce *bool `json:"announce,omitempty"`
	NoReport bool  `json:"no_report,omitempty"` // doesn't ask the agent for its stages and its result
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
	// Result is what the agent itself says of its work, masked. Status doesn't follow it.
	Result   transcript.Report `json:"result,omitzero"`
	NoResult bool              `json:"no_result,omitempty"` // done without one, though it was asked for a report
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

// RoutineName has the name in any case.
type RoutineName struct {
	Name string `json:"name"`
	// Seen is that of the RoutineForm in which the user agreed to an agent's new routine.
	Seen string `json:"seen,omitempty"`
}

type RoutineStart struct {
	RoutineName
	// NoWait answers within a second. A start that fails later is only saved as failed.
	NoWait bool `json:"no_wait,omitempty"`
}

type RoutineShow struct {
	RoutineName
	Run int64 `json:"run,omitempty"` // the ID of the only one to give, with its whole answer
}

type RoutineOpen struct {
	RoutineName
	Run int64 `json:"run,omitempty"` // or 0 for the one that goes on, else the newest
	// Block is the pane over whose tab an answer opens, or empty for the one in Hello.Block.
	Block string `json:"block_id,omitempty"`
}

type RoutineAsk struct {
	RoutineName        // empty for add and missed, or to have the user pick one, but not for on
	Action      string `json:"action"` // add, edit, delete, on, run or missed. add-prompt and edit-prompt are about a prompt
	// Title is only for edit-prompt, whose Name is the prompt's ID.
	Title string `json:"title,omitempty"`
	// Block is a pane of the tab to ask in, or empty for the one in Hello.Block.
	Block string `json:"block_id,omitempty"`
}

type RoutineForm struct {
	Folders  []string  `json:"folders"`            // of the open panes, the nearest first
	Routines []Routine `json:"routines,omitempty"` // the named one, the missed ones, or all, without their prompts
	Missed   []string  `json:"missed,omitempty"`   // what each one missed

	// Only for an agent's new routine: what it does, as pairs of a name and a value.
	Facts [][2]string `json:"facts,omitempty"`
	Seen  string      `json:"seen,omitempty"`
}

// RoutineEdit has a nil for what stays as it is. In a new routine that is the caller's
// session, and nothing for the others.
type RoutineEdit struct {
	RoutineName
	RoutineOptions
	On    bool `json:"on,omitempty"`    // also switches it on
	Check bool `json:"check,omitempty"` // only tells whether it could be added
}

type RoutineOptions struct {
	Prompt   *string `json:"prompt,omitempty"`
	Folder   *string `json:"folder,omitempty"` // a full path
	Session  *string `json:"session,omitempty"`
	Tab      *string `json:"tab_name,omitempty"` // "tab" is that of TalkTab
	Agent    *string `json:"agent,omitempty"`
	Model    *string `json:"model,omitempty"`
	Mode     *string `json:"mode,omitempty"`
	Existing *bool   `json:"existing,omitempty"`
	Schedule *string `json:"schedule,omitempty"` // empty for a start only by hand
	Limit    *int64  `json:"limit,omitempty"`    // in seconds, or 0 for the usual one
}

type Routines struct {
	Routines []Routine `json:"routines"` // by their names
}

// Routine has its times in seconds since 1970, or 0 for none.
type Routine struct {
	Name        string       `json:"name"`
	Enabled     bool         `json:"enabled"`
	Agent       string       `json:"agent"` // an agent.Kind
	Model       string       `json:"model"`
	Mode        string       `json:"mode"`     // a hub.Mode, but no partner
	Existing    bool         `json:"existing"` // asks an agent that is there already
	Folder      string       `json:"folder"`
	Session     string       `json:"session"`
	Tab         string       `json:"tab_name"`
	Schedule    string       `json:"schedule"`
	Limit       int64        `json:"limit"`    // of a oneshot in seconds, or 0 for the usual one
	AddedBy     string       `json:"added_by"` // an agent, or empty for the user
	Next        int64        `json:"next"`
	Missed      int64        `json:"missed"` // the first start that was missed
	MissedCount int          `json:"missed_count"`
	Prompt      string       `json:"prompt,omitempty"` // not in Routines
	Runs        []RoutineRun `json:"runs"`             // the last ones, the newest first
}

type RoutineRun struct {
	ID      int64  `json:"id"`
	State   string `json:"state"` // a routine.State
	ByHand  bool   `json:"by_hand"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
	// Error is why it failed. It can have an agent's words, as Answer.
	Error  string `json:"error"`            // only its start, unless RoutineShow asked for this run
	Answer string `json:"answer,omitempty"` // only then

	Result   transcript.Report `json:"result,omitzero"` // as in HubRun
	NoResult bool              `json:"no_result,omitempty"`
}

// RoutineCommand is a line for a shell. A name can have anything, as an agent may have
// chosen it.
func RoutineCommand(program, action, name string) string {
	name = ui.Clean(name)
	if !plainName.MatchString(name) {
		name = "'" + strings.ReplaceAll(name, "'", `'\''`) + "'"
	}
	return fmt.Sprintf("%s routine %s %s", program, action, name)
}

var plainName = regexp.MustCompile(`^[\w.][\w.-]*$`)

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
	return fmt.Sprintf("this is RaptorPack %s, but the daemon is %s", e.Client, e.Daemon)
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
