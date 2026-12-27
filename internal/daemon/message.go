package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var errWorking = errors.New("the agent is working")

// handleMessage is for `raptorpack message`, which our Dashboard runs with what the user
// wrote to an agent, and our sidecar with a prompt.
func (h *hubs) handleMessage(to *server) {
	to.handleClient(wire.MethodDashboardMessage, func(ctx context.Context, c *client, params json.RawMessage) (any, *wire.Error) {
		var p wire.DashboardMessage
		if json.Unmarshal(params, &p) != nil || p.Block == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a pane is needed"}
		}
		return nil, rexFailure(h.message(ctx, c, p))
	})
}

func (h *hubs) message(ctx context.Context, c *client, p wire.DashboardMessage) error {
	if h.talk.broken != nil {
		return h.talk.broken
	}
	user, err := h.talk.isUser(ctx, c, dashboardFlavor)
	if err == nil && !user {
		user, err = h.talk.isUser(ctx, c, sidecarFlavor)
	}
	switch {
	case err != nil:
		return fmt.Errorf("can't tell who calls, so try again: %w", err)
	case !user:
		return errors.New("only a Dashboard or a sidecar that RaptorPack opened can send this, so nothing was typed")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	server := h.model.status()
	if !server.Rex.Connected {
		return errNoRex
	}
	i := slices.IndexFunc(server.Agents, func(a wire.AgentPane) bool { return a.BlockID == p.Block })
	if i < 0 {
		return errNoAgentPane
	}
	to := server.Agents[i]
	open, err := h.runs.Open(h.ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(open, func(r hub.Run) bool {
		return r.Mode == hub.Oneshot && r.Block == to.BlockID && r.Instance == server.Rex.InstanceID
	}) {
		return errors.New("a oneshot takes no messages")
	}
	return h.typeMessage(to.SessionID, to.BlockID, p.Message, !p.Insert, func() error {
		err := h.idle(to)
		if p.Insert && errors.Is(err, errWorking) {
			return nil // its input takes a draft meanwhile
		}
		return err
	})
}

// idle fails unless the same agent is still in front and waits for its next task. Rex
// and the agent's own files must not disagree, as one of them can be late.
func (h *hubs) idle(a wire.AgentPane) error {
	own := h.ownState(a.BlockID, identity(a)) // before the rest, as it can take seconds
	inFront, err := h.inFront(a.SessionID, a.BlockID, agent.IsHub(a.Label))
	switch {
	case gone(err):
		return errNoAgentPane
	case err != nil:
		return err
	case inFront != identity(a):
		return errors.New("the agent isn't in front in its pane any more: it has ended, or runs another program there")
	}
	state, err := h.stateNow(a.SessionID, a.BlockID)
	switch {
	case gone(err):
		return errNoAgentPane
	case err != nil:
		return err
	case state == rex.PaneBlocked || own == agent.Blocked:
		return errors.New("the agent waits for you, and a message would answer its question. Open its pane for that")
	case state == rex.PaneError:
		return errors.New("the agent has failed. Open its pane")
	case state == rex.PaneWorking || own == agent.Working:
		return errWorking
	case state == rex.PaneUnknown && own == agent.Unknown:
		return errors.New("can't tell whether the agent is idle, as when it has just started: try again, or open its pane")
	}
	return nil
}
