// Package agent knows the coding agents, finds them in Rex's panes and reads
// their sessions.
package agent

import (
	"context"
	"strings"
	"sync"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

type Kind string

// ParseKind takes the name of an agent as the user or saved data has it. Grok's
// program took over from Cursor's in 2.8.
func ParseKind(name string) Kind {
	name = strings.ToLower(name)
	if name == "cursor" {
		return Grok
	}
	return Kind(name)
}

const (
	Claude   Kind = "claude"
	Codex    Kind = "codex"
	Agy      Kind = "agy"
	Pi       Kind = "pi"
	OpenCode Kind = "opencode"
	Grok     Kind = "grok"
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
	case Grok:
		return "Grok"
	}
	return string(k)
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
	// Session is the pane's session, or nil when none is known, which can pass. One
	// without an ID says that the session from before is another pane's now.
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
	Finished    bool   // also false for one that crashed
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
