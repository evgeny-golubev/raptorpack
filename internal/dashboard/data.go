// Package dashboard builds the Dashboard: every agent in Rex, the ones that need
// the user first.
package dashboard

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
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
)

// States are the states of an Agent, in the order that the Dashboard shows them:
// the ones that wait for the user, then working, done and idle.
var States = []string{rex.PaneBlocked, rex.PaneError, rex.PaneWorking, rex.PaneDone, rex.PaneIdle}

var labels = map[string]string{
	rex.PaneBlocked: "needs you", rex.PaneError: "failed", rex.PaneWorking: "working",
	rex.PaneDone: "done", rex.PaneIdle: "idle",
}

// Label is how the Dashboard names a state.
func Label(state string) string { return labels[state] }

func rank(state string) int {
	if i := slices.Index(States, state); i >= 0 {
		return i
	}
	return len(States) - 1
}

// Snapshot is all that the daemon sends a Dashboard. Its titles, tasks,
// messages, prompts and chats are masked and on one line; clean the other texts
// before they're shown.
type Snapshot struct {
	Agents []Agent `json:"agents"` // in the order of Sort
	// RunsRead says that every transcript has been read to its end, so an agent
	// without Runs has none in the last hour.
	RunsRead bool `json:"runs_read"`
	// RunsCut says that the snapshot was too large with the runs, so it has none.
	RunsCut bool `json:"runs_cut,omitempty"`
	// Chats has the CHAT of each tab that the conversation knows, by Rex's ID of the
	// tab. It's left out when the snapshot is too large without the runs too.
	Chats    map[string]session.Talk `json:"chats,omitempty"`
	StartTab string                  `json:"start_tab,omitempty"` // the Rex tab the Dashboard was opened for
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
func Clip(s string) string {
	if runes := []rune(s); len(runes) > textLimit {
		return string(runes[:textLimit-1]) + "…"
	}
	return s
}

// ClipMasked is Clip of a text on one line without credentials. It masks before it
// cuts, since a cut can leave a secret without the end that the mask knows it by.
func ClipMasked(s string) string { return Clip(maskedText(s)) }

// cleanText is a raw text on one line, without escapes and extra spaces.
func cleanText(s string) string { return strings.Join(strings.Fields(ui.Clean(s)), " ") }

// maskedText is cleanText without credentials.
func maskedText(s string) string { return transcript.Mask(cleanText(s)) }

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

// Newest is the index of the agent that reported last, or 0.
func Newest(agents []Agent) int {
	best := 0
	for i, a := range agents {
		if a.Updated > agents[best].Updated {
			best = i
		}
	}
	return best
}

// Count is how many agents are in a state.
type Count struct {
	State string
	N     int
}

func (c Count) String() string { return fmt.Sprintf("%d %s", c.N, Label(c.State)) }

// Counts has the states that agents are in, in the order of States.
func Counts(agents []Agent) []Count {
	in := map[string]int{}
	for _, a := range agents {
		in[a.State]++
	}
	var counts []Count
	for _, state := range States {
		if in[state] > 0 {
			counts = append(counts, Count{state, in[state]})
		}
	}
	return counts
}

// Space is a tab with agents.
type Space struct {
	ID        string // the session's and the tab's ID
	SessionID string
	Session   string // its label
	TabID     string
	Tab       string
	Chat      string // as in Agent
	State     string // of its most urgent agent
	Agents    []int  // their indexes, in the order of the agents given

	rank, order int
}

// Spaces groups sorted agents by tab. They come by session, the one with the
// most urgent agent first, and in a session in the same way; ties keep Rex's
// order.
func Spaces(agents []Agent) []Space {
	type place struct{ rank, order int }
	var spaces []Space
	at := map[string]int{}
	sessions := map[string]place{}
	for i, a := range agents {
		id := a.SessionID + "/" + a.TabID
		k, found := at[id]
		if !found {
			k, at[id] = len(spaces), len(spaces)
			spaces = append(spaces, Space{
				ID: id, SessionID: a.SessionID, Session: a.Session, TabID: a.TabID, Tab: a.Tab, Chat: a.Chat,
				rank: len(States) - 1, order: math.MaxInt,
			})
		}
		s := &spaces[k]
		s.Agents = append(s.Agents, i)
		s.rank, s.order = min(s.rank, rank(a.State)), min(s.order, a.Order)
		best, found := sessions[a.SessionID]
		if !found {
			best = place{len(States) - 1, math.MaxInt}
		}
		sessions[a.SessionID] = place{min(best.rank, s.rank), min(best.order, s.order)}
	}
	slices.SortStableFunc(spaces, func(a, b Space) int {
		x, y := place{a.rank, a.order}, place{b.rank, b.order}
		if a.SessionID != b.SessionID {
			x, y = sessions[a.SessionID], sessions[b.SessionID]
		}
		return cmp.Or(cmp.Compare(x.rank, y.rank), cmp.Compare(x.order, y.order))
	})
	for i := range spaces {
		spaces[i].State = States[spaces[i].rank]
	}
	return spaces
}
