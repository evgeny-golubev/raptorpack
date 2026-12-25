package deliver

import (
	"context"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// step is how far the doorbell's line has come.
type step int

const (
	nothing step = iota
	pasted
	sent
	queued // by codex queue, in place of the other two
)

// bell is the doorbell of one pane.
type bell struct {
	restUntil time.Time
	failed    lastFailure
}

// ring types the line of j, or what is missing of it, once the agent is idle. Codex can
// get it without typing, also where Rex Server can't type.
func (d *Delivery) ring(ctx context.Context, b *bell, pane wire.AgentPane, j *job, canType bool) {
	if d.Now().Before(b.restUntil) {
		return
	}
	session := d.queueSession(j)
	if session == "" && j.line != queued && !canType {
		return
	}
	if j.line != sent && j.line != queued {
		if pane.Focused && session == "" || !d.isIdle(ctx, pane) {
			j.idleSince = time.Time{}
			return
		}
		if j.idleSince.IsZero() {
			j.idleSince = d.Now()
		}
		wait := d.settle
		if session != "" {
			wait = 0
		}
		if routeOf(j.to.Agent.Kind, idle) == byHook {
			wait = d.patience
		}
		if j.line == nothing && d.Now().Sub(j.idleSince) < wait {
			return
		}
	}
	var err error
	if session != "" || j.line == queued {
		err = d.queueLine(ctx, pane, j, session)
	} else {
		err = d.typeLine(ctx, pane, j)
	}
	if b.failed.isNew(err) && ctx.Err() == nil {
		d.Log.Warn("doorbell not rung", "pane", pane.BlockID, "request", j.ID, "err", err)
	}
	if err != nil || j.line == sent || j.line == queued {
		b.restUntil = d.Now().Add(d.cooldown)
	}
}

// typeLine goes on where the line is. Each step is saved after it's done: a crash in
// between repeats it, while the other order could lose the request.
func (d *Delivery) typeLine(ctx context.Context, pane wire.AgentPane, j *job) error {
	if _, busy := d.Typing.LoadOrStore(pane.BlockID, true); busy {
		return nil
	}
	defer d.Typing.Delete(pane.BlockID)
	if j.line == nothing {
		if ready, err := d.ready(ctx, pane, false); !ready || err != nil {
			return err
		}
		if counted, err := d.count(ctx, j); !counted || err != nil {
			return err
		}
		if !d.Inbox.Withdraw(j.ID) {
			return nil
		}
		if err := d.input(ctx, pane, map[string]any{"paste": Doorbell(j.Request, d.Binary)}); err != nil {
			return err
		}
		j.line = pasted
	}
	if j.line == pasted {
		if err := d.savePasted(ctx, j); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(d.pause):
		}
		if ready, err := d.ready(ctx, pane, false); !ready || err != nil {
			return err
		}
		if err := d.input(ctx, pane, map[string]any{"key": "enter"}); err != nil {
			return err
		}
		j.line = sent
	}
	ctx, cancel := d.finish(ctx)
	defer cancel()
	_, err := d.Threads.MarkSent(ctx, j.ID, d.Now())
	if err == nil {
		d.Tell()
	}
	return err
}

// savePasted does nothing when it's saved already. A request that was cancelled just
// now has its line in the pane all the same, so that still gets its Enter.
func (d *Delivery) savePasted(ctx context.Context, j *job) error {
	ctx, cancel := d.finish(ctx)
	defer cancel()
	saved, err := d.Threads.MarkPasted(ctx, j.ID, j.to.Agent.PID, j.to.Agent.Started, d.Now())
	if saved {
		d.Tell()
	}
	return err
}

func (d *Delivery) input(ctx context.Context, pane wire.AgentPane, part map[string]any) error {
	ctx, cancel := d.finish(ctx)
	defer cancel()
	_, err := d.Rex().Block(ctx, pane.SessionID, pane.BlockID, "input", map[string]any{"parts": []any{part}}, nil)
	return err
}

// finish is for what must not stop halfway when the daemon does.
func (d *Delivery) finish(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), d.limit)
}

// isIdle goes by the last picture of Rex, so ready comes before anything is typed.
func (d *Delivery) isIdle(ctx context.Context, pane wire.AgentPane) bool {
	if !mayType(pane.State, agent.Idle) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, d.limit)
	defer cancel()
	return mayType(pane.State, d.ownState(ctx, pane))
}

// mayType goes by the agent's own files only when Rex doesn't know its state. But a
// question to the user that only these know counts too, or Enter would answer it.
func mayType(state string, own agent.State) bool {
	switch {
	case own == agent.Blocked:
		return false
	case state == rex.PaneUnknown:
		return own == agent.Idle
	}
	return state == rex.PaneIdle || state == rex.PaneDone
}

func (d *Delivery) ownState(ctx context.Context, pane wire.AgentPane) agent.State {
	kind := agent.Kind(pane.Agent)
	adapter := d.Adapters[kind]
	if adapter == nil {
		return agent.Unknown
	}
	found, err := adapter.Session(ctx, agent.Pane{
		Identity: agent.Identity{Kind: kind, PID: pane.PID, Started: pane.Started}, Folder: pane.Folder, Title: pane.Title,
	})
	if err != nil || found == nil {
		return agent.Unknown
	}
	return found.State
}

// ready asks Rex itself right before a step: the line runs a command when a shell gets
// it, and Enter answers a question. The slow parts come first.
func (d *Delivery) ready(ctx context.Context, pane wire.AgentPane, focusAllowed bool) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, d.limit)
	defer cancel()
	own := d.ownState(ctx, pane)
	hub, which := agent.IsHub(pane.Label), pane.PID
	if hub {
		which = 0
	}
	running, err := d.Processes(ctx, which)
	if err != nil {
		return false, err
	}
	var process rex.Process
	var status rex.ProgramStatus
	var view rex.View
	api := d.Rex()
	if _, err := api.Block(ctx, pane.SessionID, pane.BlockID, "process", nil, &process); err != nil {
		return false, err
	}
	if _, err := api.Block(ctx, pane.SessionID, pane.BlockID, "program_status", nil, &status); err != nil {
		return false, err
	}
	if _, err := api.Call(ctx, "session.view", map[string]any{"session_id": pane.SessionID}, &view); err != nil {
		return false, err
	}
	same := InFront(process, running, hub) == agent.Identity{Kind: agent.Kind(pane.Agent), PID: pane.PID, Started: pane.Started}
	return same && mayType(rex.PaneState(status.Records).State, own) && (focusAllowed || unfocused(view, pane.BlockID)), nil
}

// InFront is the agent that gets what is typed. One that the foreground program runs
// under doesn't, as while its editor is open.
func InFront(p rex.Process, running map[int]agent.Process, hub bool) agent.Identity {
	id, _ := agent.Detect(rex.Process{Foreground: p.Foreground})
	id.Started = running[id.PID].Started
	if id.Kind == "" && hub {
		id, _ = agent.DetectHub(p, running)
	}
	return id
}

// unfocused is false for a pane that isn't there.
func unfocused(view rex.View, block string) bool {
	for _, w := range view.Windows {
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				if b.BlockID == block {
					return view.ActiveWindowID != "" && view.ActiveWindowID != w.WindowID || w.FocusedBlockID != block
				}
			}
		}
	}
	return false
}
