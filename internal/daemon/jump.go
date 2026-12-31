package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var (
	errNoRex       = errors.New("the daemon isn't connected to Rex")
	errNoAgentPane = errors.New("the agent isn't in Rex: it may have closed")
)

// rexFailure is the answer to a call that needs Rex, or nil when it worked.
func rexFailure(err error) *wire.Error {
	switch {
	case errors.Is(err, errNoRex):
		return &wire.Error{Code: wire.CodeNoAgent, Message: err.Error()}
	case err != nil:
		return &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
	}
	return nil
}

// handleJump is for `raptorpack focus`, which the Lua sidecar and Dashboard run to go
// to an agent. After a jump from our Dashboard float, it closes that float. visited is
// told of the pane before the jump.
func (h *hubs) handleJump(to *server, dash *dashOpener, visited func(block string)) {
	to.handle(wire.MethodDashboardJump, func(ctx context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.DashboardJump
		if json.Unmarshal(params, &p) != nil || p.Block == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a pane is needed"}
		}
		visited(p.Block)
		err := h.jump(ctx, p.Block)
		if err == nil && p.Dashboard != "" {
			err = dash.closeOne(ctx, p.Dashboard, true)
		}
		return nil, rexFailure(err)
	})
}

// jump brings back the agent's minimized float, gives its pane the focus, and has each
// Rex.app show its session and tab. Rex is asked where the pane is, since the
// Dashboard's snapshot can be 3 seconds old.
func (h *hubs) jump(ctx context.Context, block string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	server := h.model.status()
	if !server.Rex.Connected {
		return errNoRex
	}
	i := slices.IndexFunc(server.Agents, func(a wire.AgentPane) bool { return a.BlockID == block })
	if i < 0 {
		return errNoAgentPane
	}
	at, err := h.look()(hub.Run{Block: block, Session: server.Agents[i].SessionID, Instance: server.Rex.InstanceID})
	switch {
	case err != nil:
		return err
	case !at.open():
		return errNoAgentPane
	}
	minimized := at.state() == wire.LayerMinimized
	err = h.show(at, block, "the agent")
	if minimized {
		h.talk.tell()
	}
	if gone(err) {
		return errNoAgentPane
	}
	return err
}

// show brings back the pane's minimized float, gives the pane the focus, and has
// each Rex.app show its session and tab. name is the pane's, for an error.
func (h *hubs) show(at hubPlace, block, name string) error {
	if at.state() == wire.LayerMinimized {
		if err := h.setFloat(at, at.layer.LayerID, "normal", true); err != nil {
			return fmt.Errorf("%s's float didn't come back: %w", name, err)
		}
	}
	if err := h.call("session.focus_block", map[string]any{"session_id": at.session, "block_id": block}, nil); err != nil {
		return fmt.Errorf("%s didn't get the focus: %w", name, err)
	}
	if err := h.perform("session.select", map[string]any{"session_id": at.session, "window_id": at.tab.WindowID}, true); err != nil {
		return fmt.Errorf("%s isn't shown in Rex.app: %v", name, err) // not %w: Rex.app's refusal isn't about the pane
	}
	return nil
}
