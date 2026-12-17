package deliver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const maxFailure = 200 // bytes of what a failed codex printed, for the log

// queueSession is the session of Codex that can take j's line from `codex queue`. It's
// empty when the line has to be typed.
func (d *Delivery) queueSession(j *job) string {
	if j.line != nothing || j.queueFailed || routeOf(j.to.Agent.Kind, idle) != byQueue {
		return ""
	}
	return d.Inbox.Session(j.to)
}

// queueLine is typeLine for a session of Codex, also while its pane has the focus. After
// a failure the line is typed, even when a timeout leaves open whether Codex has it:
// twice is better than never.
func (d *Delivery) queueLine(ctx context.Context, pane wire.AgentPane, j *job, session string) error {
	if j.line == nothing {
		if ready, err := d.ready(ctx, pane, true); !ready || err != nil {
			return err
		}
		if counted, err := d.count(ctx, j); !counted || err != nil {
			return err
		}
		if err := d.queue(ctx, session, Doorbell(j.Request, d.Binary)); err != nil {
			j.queueFailed = true
			return err
		}
		j.line = queued
	}
	ctx, cancel := d.finish(ctx)
	defer cancel()
	return d.Delivered(ctx, j.ID)
}

// queue finds codex in PATH, which the daemon has made long enough.
func (d *Delivery) queue(ctx context.Context, session, line string) error {
	ctx, cancel := d.finish(ctx)
	defer cancel()
	var failure bytes.Buffer
	cmd := exec.CommandContext(ctx, "codex", "queue", "--thread", session, "--message", line)
	cmd.Stderr = &failure
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) } // a wrapper passes it on
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) { // it worked, but a child holds its output open
		return nil
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	err = fmt.Errorf("codex queue: %w", err)
	if printed := failure.Bytes(); len(printed) > 0 {
		err = fmt.Errorf("%w: %s", err, ui.Clean(string(printed[:min(len(printed), maxFailure)])))
	}
	return err
}
