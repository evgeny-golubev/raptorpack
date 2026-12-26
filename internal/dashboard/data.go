// Package dashboard builds the Dashboard: every agent in Rex, the ones that need
// the user first.
package dashboard

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	// Hour is how far back the runs go, in seconds.
	Hour = 3600
	// textLimit is the most runes of a text that the data keeps: more than a line
	// shows, and a prompt can be very long.
	textLimit = 200
	// promptLimit is the same for a routine's prompt.
	promptLimit = 1_000
)

// States are the states of an Agent, in the order that the Dashboard shows them:
// the ones that wait for the user, then working, done and idle.
var States = []string{rex.PaneBlocked, rex.PaneError, rex.PaneWorking, rex.PaneDone, rex.PaneIdle}

func rank(state string) int {
	if i := slices.Index(States, state); i >= 0 {
		return i
	}
	return len(States) - 1
}

// Snapshot is all that the daemon sends a Dashboard. Its titles, tasks,
// messages, prompts, chats and texts of routines are masked and on one line, but a
// routine's prompt has its lines; clean the other texts before they're shown.
type Snapshot struct {
	Agents []Agent `json:"agents"` // in the order of Sort
	// RunsRead says that every transcript has been read to its end, so an agent
	// without Runs has none in the last hour.
	RunsRead bool `json:"runs_read"`
	// RunsCut says that the snapshot was too large with the runs, so it has none.
	RunsCut bool `json:"runs_cut,omitempty"`
	// Chats has the CHAT of each tab that the conversation knows, by Rex's ID of the
	// tab. It's left out when the snapshot is too large without the runs too.
	Chats map[string]session.Talk `json:"chats,omitempty"`
	// Routines are all of them, by name. When the snapshot is too large, first their prompts
	// are cut to one line, and then their runs have no answers.
	Routines []Routine     `json:"routines,omitempty"`
	StartTab string        `json:"start_tab,omitempty"` // the Rex tab the Dashboard was opened for
	Settings []config.Item `json:"settings,omitempty"`  // the settings page's
}

// Agent is one agent pane. A field that isn't there is unknown.
type Agent struct {
	SessionID string     `json:"session_id"`
	Session   string     `json:"session,omitempty"` // its label
	TabID     string     `json:"tab_id"`
	Tab       string     `json:"tab,omitempty"`
	BlockID   string     `json:"block_id"`
	Agent     agent.Kind `json:"agent"`
	Hub       bool       `json:"hub,omitempty"`  // a Hub run's pane
	Name      string     `json:"name,omitempty"` // in the conversation, such as claude-1
	// Chat is the address of the tab in the conversation, or empty while that
	// doesn't know the tab.
	Chat    string   `json:"chat,omitempty"`
	Title   string   `json:"title,omitempty"` // of its session, as ClipMasked has it
	Task    string   `json:"task,omitempty"`  // of its Hub run, as ClipMasked has it
	State   string   `json:"state"`           // one of States
	Msg     string   `json:"msg,omitempty"`   // what it reports to Rex that it does or needs, as ClipMasked has it
	Updated int64    `json:"updated,omitempty"`
	Model   string   `json:"model,omitempty"`
	Effort  string   `json:"effort,omitempty"`
	Used    *float64 `json:"used,omitempty"` // percent of the context window
	Folder  string   `json:"folder,omitempty"`
	Asks    bool     `json:"asks,omitempty"` // its last turn ended with a question
	Runs    []Run    `json:"runs,omitempty"` // the oldest first
	Order   int      `json:"order"`          // in Rex: by session, tab and pane
}

// Run is a prompt and its turn. The times are in seconds since 1970.
type Run struct {
	At   int64  `json:"at"`
	Text string `json:"text"`
	MS   *int64 `json:"ms,omitempty"`   // how long it took, nil while it runs and when that's unknown
	Last bool   `json:"last,omitempty"` // the agent's latest
}

// Routine also has what only the Dashboard shows of one.
type Routine struct {
	session.Routine
	Prompt   string       `json:"prompt"` // as ClipPrompt has it, and the runs' texts as ClipMasked
	Folder   string       `json:"folder"`
	Agent    agent.Kind   `json:"agent"`
	Schedule string       `json:"schedule,omitempty"` // in words, or empty without one
	Missed   string       `json:"missed,omitempty"`   // the missed starts, such as "2 since yesterday 09:00"
	Runs     []RoutineRun `json:"runs,omitempty"`     // the last ones, the newest first
}

// RoutineRun is one start of a routine.
type RoutineRun struct {
	ID      int64         `json:"id"`
	State   routine.State `json:"state"`
	When    string        `json:"when"`    // the start in words, as Next
	Started int64         `json:"started"` // both in seconds since 1970, to count how long it took
	Ended   int64         `json:"ended,omitempty"`
	ByHand  bool          `json:"by_hand,omitempty"`
	Error   string        `json:"error,omitempty"`
	Answer  string        `json:"answer,omitempty"`
}

// Record is a program_status record of a pane, with the time of its report.
type Record struct {
	rex.StatusRecord
	UpdatedAt string `json:"updated_at,omitempty"`
}

// NewAgent is the entry of an agent pane, from the records of its programs and
// its session, which can be nil. A blocked record, else one in error, else the
// root one is its state. Without any, the session says whether it works. A
// question to the user that only the session tells also counts as blocked.
func NewAgent(p wire.AgentPane, records []Record, s *agent.Session) Agent {
	plain := make([]rex.StatusRecord, len(records))
	for i, r := range records {
		plain[i] = r.StatusRecord
	}
	status := rex.PaneState(plain)
	a := Agent{
		SessionID: p.SessionID, Session: p.Session, TabID: p.TabID, Tab: p.Tab, BlockID: p.BlockID,
		Agent: agent.Kind(p.Agent), Hub: agent.IsHub(p.Label), Folder: p.Folder,
		State: status.State, Msg: ClipMasked(status.Msg),
	}
	if status.State != rex.PaneUnknown {
		// The record that is the state: a root one wins over a child's that says the same.
		chosen := func(r Record) bool { return rex.PaneState([]rex.StatusRecord{r.StatusRecord}) == status }
		i := slices.IndexFunc(records, func(r Record) bool { return r.ID == "" && chosen(r) })
		if i < 0 {
			i = slices.IndexFunc(records, chosen)
		}
		if i >= 0 {
			a.Updated = epoch(records[i].UpdatedAt)
		}
	}
	if s != nil {
		a.Title, a.Effort, a.Used = ClipMasked(s.Title), s.Effort, s.Used
		a.Model = ui.ModelName(cmp.Or(s.ModelLabel, s.Model))
		a.Folder = cmp.Or(s.Folder, a.Folder)
	}
	switch {
	case s != nil && s.State == agent.Blocked && a.State != rex.PaneBlocked:
		a.State, a.Msg = rex.PaneBlocked, ""
	case a.State != rex.PaneUnknown:
	case s != nil && s.State == agent.Working:
		a.State = rex.PaneWorking
	default:
		a.State = rex.PaneIdle
	}
	return a
}

// epoch is an RFC 3339 time in seconds since 1970, or 0.
func epoch(text string) int64 {
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return 0
	}
	return at.Unix()
}

// Clip cuts a text to the length that the data keeps.
func Clip(s string) string { return clipTo(s, textLimit) }

func clipTo(s string, limit int) string {
	if runes := []rune(s); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return s
}

// ClipPrompt is a routine's prompt in its lines, masked and then cut as in ClipMasked.
func ClipPrompt(s string) string {
	return clipTo(transcript.Mask(strings.Trim(hub.Plain(s), "\n")), promptLimit)
}

// ClipMasked is Clip of a text on one line without credentials. It masks before it
// cuts, since a cut can leave a secret without the end that the mask knows it by.
func ClipMasked(s string) string { return Clip(maskedText(s)) }

// cleanText is a raw text on one line, without escapes and extra spaces.
func cleanText(s string) string { return strings.Join(strings.Fields(ui.Clean(s)), " ") }

// maskedText is cleanText without credentials.
func maskedText(s string) string { return transcript.Mask(cleanText(s)) }

// Asks says that an agent in this state waits for the answer to a question that
// ended its last turn. A state that isn't known counts as idle.
func Asks(t *transcript.State, state string) bool {
	return t.Asks() && (state == rex.PaneDone || state == rex.PaneIdle || state == rex.PaneUnknown)
}

// Runs are those of a transcript's runs that began in the hour before now, and
// the latest one when it still goes on, whenever it began: the agent's state
// says that, as work can go on after its turn ended.
func Runs(all []transcript.Run, state string, now int64) []Run {
	var runs []Run
	for i, r := range all {
		last := i == len(all)-1
		if shownRun(r.At, last, state, now) {
			runs = append(runs, Run{At: r.At, Text: ClipMasked(r.Text), MS: r.MS, Last: last})
		}
	}
	return runs
}

// shownRun tells whether a run that began at at counts: one of the last hour, or
// the agent's last one while that still goes on.
func shownRun(at int64, last bool, state string, now int64) bool {
	current := last && (state == rex.PaneWorking || state == rex.PaneBlocked)
	return at != 0 && (at >= now-Hour || current)
}

// Sort orders agents by state, in the order of States; in a state the latest
// report first, then in Rex's order.
func Sort(agents []Agent) {
	slices.SortStableFunc(agents, func(a, b Agent) int {
		return cmp.Or(cmp.Compare(rank(a.State), rank(b.State)), cmp.Compare(b.Updated, a.Updated), cmp.Compare(a.Order, b.Order))
	})
}
