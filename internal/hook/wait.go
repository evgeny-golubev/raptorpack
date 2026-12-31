package hook

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// wake is the exit code with which an asyncRewake hook wakes Claude.
const wake = 2

// wait stays until a text comes.
func (h *Hook) wait(ctx context.Context, block string) int {
	return h.hold(ctx, block, "wait", h.waitOn)
}

// hold calls on with a connection until it's done, also while the daemon restarts,
// and ends with its Claude. Without a daemon at the start it ends, or each turn
// would leave one more waiter.
func (h *Hook) hold(
	ctx context.Context, block, event string,
	on func(context.Context, *wire.Client, wire.HookCall) (code int, done bool),
) int {
	ctx, cancel := context.WithTimeout(ctx, h.waitLimit)
	defer cancel()
	call, err := h.caller(ctx, agent.Claude, event)
	if err != nil {
		return 0
	}
	args, err := h.args(ctx, call.PID)
	if err != nil || printsOnly(strings.Fields(args)) {
		return 0
	}
	go func() {
		for ctx.Err() == nil {
			if errors.Is(syscall.Kill(call.PID, 0), syscall.ESRCH) {
				cancel()
			}
			pause(ctx, h.aliveCheck)
		}
	}()

	start, connected := time.Now(), false
	for ctx.Err() == nil {
		dialing, cancel := context.WithTimeout(ctx, h.limit)
		c, err := h.dial(dialing, block)
		cancel()
		if err == nil {
			connected = true
			code, done := on(ctx, c, call)
			c.Close()
			if done {
				return code
			}
		}
		if _, other := errors.AsType[*wire.VersionError](err); other || !connected && time.Since(start) >= h.limit {
			return 0
		}
		pause(ctx, h.retry)
	}
	return 0
}

// waitOn is done unless the connection was lost.
func (h *Hook) waitOn(ctx context.Context, c *wire.Client, call wire.HookCall) (code int, done bool) {
	var got wire.HookText
	if err := c.Call(ctx, wire.MethodHookWait, call, &got); err != nil {
		return 0, notTaken(err)
	}
	if got.Claim == "" {
		return 0, got.Replaced
	}

	// Everything that waits goes along, since Claude stops waking after some
	// wake-ups in a row.
	limited, cancel := context.WithTimeout(ctx, h.limit)
	defer cancel()
	out, claims := got.Text, []string{got.Claim}
	for len(out)+wire.MaxHookText <= maxWait {
		var next wire.HookText
		if c.Call(limited, wire.MethodHookClaim, call, &next) != nil || next.Claim == "" {
			break
		}
		out += next.Text
		claims = append(claims, next.Claim)
	}
	if ctx.Err() != nil {
		return 0, true
	}
	if _, err := io.WriteString(h.stderr, out); err != nil {
		return 0, true
	}
	confirming, cancel := context.WithTimeout(ctx, h.limit)
	defer cancel()
	for _, claim := range claims {
		_ = c.Call(confirming, wire.MethodHookConfirm, wire.HookConfirm{Claim: claim}, nil)
	}
	return wake, true
}

// notTaken tells whether the daemon would refuse the same call again.
func notTaken(err error) bool {
	refused, ok := errors.AsType[*wire.Error](err)
	return ok && refused.Code == wire.CodeBadParams
}

// printsOnly tells whether Claude runs as `claude -p`, which ends after its
// answer and would wait for the waiter. ps doesn't quote, so a prompt with a -p
// in it counts too: that one has no waiter and is woken in another way.
func printsOnly(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		return arg == "-p" || arg == "--print" || arg == "-cp" || arg == "-pc"
	})
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
