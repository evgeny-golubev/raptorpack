// Package agent knows the coding agents and finds them in Rex's panes.
package agent

type Kind string

const (
	Claude   Kind = "claude"
	Codex    Kind = "codex"
	Agy      Kind = "agy"
	Pi       Kind = "pi"
	OpenCode Kind = "opencode"
	Cursor   Kind = "cursor"
)

// Name is the name to show.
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

// Identity is one run of an agent. A reused PID has another start time, so two
// identities are the same run only when they are equal. The zero value is no
// agent.
type Identity struct {
	Kind    Kind
	PID     int
	Started int64 // seconds since 1970, or 0 when unknown
}
