// Package agent knows the coding agents, finds them in Rex's panes and reads
// their sessions.
package agent

import (
	"context"
	"sync"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

type Kind string

const (
	Claude   Kind = "claude"
	Codex    Kind = "codex"
	Agy      Kind = "agy"
	Pi       Kind = "pi"
	OpenCode Kind = "opencode"
	Cursor   Kind = "cursor"
)

func (k Kind) Name() string {
	switch k {
	case Claude:
		return "Claude"
	case Codex:
		return "Codex"
	case Agy:
		return "Antigravity"
	case Pi:
		return "Pi"
	case OpenCode:
		return "OpenCode"
	case Cursor:
		return "Cursor"
	}
	return string(k)
}

// Theme has an agent's colours as "#rrggbb".
type Theme struct {
	Accent, Agent, Clock string
	Gradient             []string // at least two
}

// Theme is the agent's, or Claude's for an unknown one.
func (k Kind) Theme() Theme {
	switch k {
	case Codex:
		return Theme{"#4B7BFF", "#93A8FF", "#60A5FA", []string{"#3B82F6", "#6366F1"}}
	case Agy:
		return Theme{"#4285F4", "#8AB4F8", "#4285F4", []string{"#4285F4", "#EA4335", "#FBBC05", "#34A853"}}
	case Pi:
		return Theme{"#E06C9F", "#EE9BC0", "#F472B6", []string{"#E06C9F", "#F472B6", "#C084FC"}}
	case OpenCode:
		return Theme{"#C9D1D9", "#E4E8EC", "#94A3B8", []string{"#94A3B8", "#C9D1D9", "#E4E8EC"}}
	case Cursor:
		return Theme{"#2DD4BF", "#99F6E4", "#14B8A6", []string{"#0D9488", "#2DD4BF", "#99F6E4"}}
	}
	return Theme{"#D97757", "#E89A7F", "#6A9BCC", []string{"#C96442", "#D97757", "#E89A7F"}}
}

// Identity is one run of an agent. A reused PID has another start time, so two
// identities are the same run only when they are equal. The zero value is no
// agent.
type Identity struct {
	Kind    Kind
	PID     int
	Started int64 // seconds since 1970, or 0 when unknown
}

// Pane is where an agent runs.
type Pane struct {
	Identity
	Folder string
	Title  string // the terminal's
}

// Adapter reads what one kind of agent keeps in its files. What it returns may
// be shared, so callers don't change it. An error says in a few words why the
// agent's files can't be read.
type Adapter interface {
	// Session is the pane's session, or nil when the agent has none yet.
	Session(context.Context, Pane) (*Session, error)
	// Subagents are the session's, oldest first. The files of those in done,
	// which the caller knows finished, may be left unread.
	Subagents(ctx context.Context, s *Session, done map[string]bool) ([]Subagent, error)
	// ResumeArgv is the command that resumes the session, or nil.
	ResumeArgv(*Session) []string
}

// Session has zero values for what isn't known.
type Session struct {
	ID         string
	Transcript string // a JSONL file, or empty
	Folder     string
	Title      string
	Started    int64 // when the program did, in seconds since 1970
	Model      string
	ModelLabel string
	Effort     string
	Mode       string
	State      State
	Used       *float64 // percent of the context window, nil when unknown
	Status     transcript.Status
}

// State is whether the agent's last turn has ended, as its own files tell it.
type State string

const (
	Unknown State = "" // never counts as idle
	Working State = "working"
	Blocked State = "blocked" // on a question to the user, so not idle: typed text would answer it
	Idle    State = "idle"
)

type Subagent struct {
	ID          string
	Transcript  string
	Type        string
	Description string
	Teammate    string // its name, when it's a member of a Claude team
	Model       string
	Started     int64 // seconds since 1970, 0 when unknown
	Updated     int64
	Finished    bool
	Running     bool // not simply the opposite: a crashed one is neither
}

// adapters has each agent's constructor. Each adapter's file adds its own, in
// an init.
var adapters = map[Kind]func(*host) Adapter{}

// Adapters are safe for use from several goroutines. They keep what they read
// for a few seconds, so there should be one set of them.
func Adapters(p paths.Paths) map[Kind]Adapter {
	h := &host{paths: p, processes: Processes, args: Args}
	all := map[Kind]Adapter{}
	for kind, create := range adapters {
		all[kind] = &oneAtATime{Adapter: create(h)}
	}
	return all
}

// oneAtATime lets an adapter do without locks of its own.
type oneAtATime struct {
	mu sync.Mutex
	Adapter
}

func (o *oneAtATime) Session(ctx context.Context, p Pane) (*Session, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.Adapter.Session(ctx, p)
}

func (o *oneAtATime) Subagents(ctx context.Context, s *Session, done map[string]bool) ([]Subagent, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.Adapter.Subagents(ctx, s, done)
}
