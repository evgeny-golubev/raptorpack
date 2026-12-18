package daemon

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// filesAdapter finds a session with the state that read gives.
type filesAdapter struct {
	agent.Adapter
	read func(agent.Pane) agent.State
}

func (a filesAdapter) Session(_ context.Context, p agent.Pane) (*agent.Session, error) {
	state := a.read(p)
	if state == "fails" {
		return nil, errors.New("not read")
	}
	return &agent.Session{State: state}, nil
}

func says(state agent.State) filesAdapter {
	return filesAdapter{read: func(agent.Pane) agent.State { return state }}
}

func paneStates(panes []wire.AgentPane) (all []string) {
	for _, a := range panes {
		all = append(all, a.State)
	}
	return all
}

func TestStatesFromTheAgentsFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		free := make(chan struct{})
		defer close(free)
		files := agentFiles{
			agent.Cursor: says(agent.Idle), agent.Agy: says(agent.Blocked), agent.Pi: says(agent.Unknown), agent.Codex: says("fails"),
			agent.Claude: filesAdapter{read: func(agent.Pane) agent.State { <-free; return agent.Idle }}, // another reader has it
		}
		panes := []wire.AgentPane{
			{Agent: "cursor", State: "unknown"}, {Agent: "cursor", State: "working"}, {Agent: "agy", State: "unknown"},
			{Agent: "pi", State: "unknown"}, {Agent: "codex", State: "unknown"}, {Agent: "opencode", State: "unknown"},
			{Agent: "agy", State: "idle"}, {Agent: "claude", State: "blocked"},
		}
		want := []string{"idle", "working", "blocked", "unknown", "unknown", "unknown", "blocked", "blocked"}
		began := time.Now()
		if got := paneStates(files.withStates(t.Context(), panes)); !slices.Equal(got, want) || time.Since(began) != 0 {
			t.Errorf("after %s: %q, want %q", time.Since(began), got, want)
		}
		if panes[0].State != "unknown" {
			t.Error("changed the model's own list")
		}
		got := paneStates(files.withStates(t.Context(), append(panes, wire.AgentPane{Agent: "claude", State: "unknown"})))
		if !slices.Equal(got, append(want, "unknown")) || time.Since(began) != agentFilesLimit {
			t.Errorf("with one that gives no answer, after %s: %q", time.Since(began), got)
		}
	})
}

// Every sidecar asks for the status after each change, and that must read no files.
func TestStatusReadsFilesOnlyWhenAsked(t *testing.T) {
	reads := 0
	in := newInbox()
	in.files = agentFiles{agent.Cursor: filesAdapter{read: func(agent.Pane) agent.State { reads++; return agent.Idle }}}
	status := wire.Status{Agents: []wire.AgentPane{{BlockID: "b", Agent: "cursor", State: "unknown"}}}
	_, socket := serve(t, io.Discard, func(s *server) { in.handle(s, func() wire.Status { return status }, nil) })
	c := hook(t, socket, "")
	for _, p := range []struct {
		ask   any
		state string
		reads int
	}{{nil, "unknown", 0}, {wire.StatusAsk{}, "unknown", 0}, {wire.StatusAsk{OwnStates: true}, "idle", 1}} {
		var got wire.Status
		uiMust(t, c.Call(testContext(t), wire.MethodStatus, p.ask, &got))
		if got.Agents[0].State != p.state || reads != p.reads {
			t.Errorf("%+v gives %q after %d reads", p.ask, got.Agents[0].State, reads)
		}
	}
	wantRefused(t, "a wrong call", c.Call(testContext(t), wire.MethodStatus, map[string]int{"own_states": 1}, nil), wire.CodeBadParams, "own_states")
}
