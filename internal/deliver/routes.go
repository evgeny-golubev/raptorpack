package deliver

import "github.com/evgeny-golubev/raptorpack/internal/agent"

type when string

const (
	busy when = "busy"
	idle when = "idle"
)

type route string

const (
	byHook     route = "hook"
	byQueue    route = "queue"    // `codex queue`, or byDoorbell when the session isn't known
	byDoorbell route = "doorbell" // which waits for a busy agent
)

type agentWhen struct {
	agent agent.Kind
	when  when
}

// routes are the hook routes that passed in docs/raptorpack/hook-checks.md, and Codex's
// queue, which rests on the notes there for Codex 0.178.0. All others are byDoorbell.
var routes = map[agentWhen]route{
	{agent.Claude, busy}: byHook,
	{agent.Claude, idle}: byHook,
	{agent.Agy, busy}:    byHook, // an idle agy runs no hook
	{agent.Grok, busy}:   byHook, // nor does an idle Grok
	{agent.Pi, busy}:     byHook,
	{agent.Pi, idle}:     byHook,
	{agent.Codex, idle}:  byQueue,
}

func routeOf(kind agent.Kind, when when) route {
	if r := routes[agentWhen{kind, when}]; r != "" {
		return r
	}
	return byDoorbell
}

// hasHooks tells whether its hooks may ever take a request.
func hasHooks(kind agent.Kind) bool {
	return routeOf(kind, busy) == byHook || routeOf(kind, idle) == byHook
}
