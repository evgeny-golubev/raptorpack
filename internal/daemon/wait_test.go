package daemon

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

type talkEnd struct {
	wire.TalkWaited
	err error
}

// waits starts a wait, and returns once the daemon knows who waits.
func (d *talkTrial) waits(from talkPane, p wire.TalkWait) <-chan talkEnd {
	d.t.Helper()
	d.calling.Lock()
	defer d.calling.Unlock()
	d.mu.Lock()
	d.above = from.above
	before := d.looked
	d.mu.Unlock()
	c, ctx := hook(d.t, d.p.Socket(), from.block), testContext(d.t)
	p.JSON = true
	ended := make(chan talkEnd, 1)
	go func() {
		var e talkEnd
		e.err = c.Call(ctx, wire.MethodTalkWait, p, &e.TalkWaited)
		ended <- e
	}()
	eventually(d.t, "the wait", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.looked > before
	})
	return ended
}

// wantEnd wants how a wait ended, with a line such as "stopped: codex-1 held, pi-1 pending".
func wantEnd(t *testing.T, what string, ended <-chan talkEnd, want string, posts ...string) {
	t.Helper()
	got := result(t, what, ended)
	if got.err != nil {
		t.Errorf("%s: %v", what, got.err)
		return
	}
	var states []string
	for _, r := range got.Requests {
		state := r.To + " " + r.State
		if r.Blocked {
			state += " blocked"
		}
		if r.Closed {
			state += " closed"
		}
		states = append(states, state)
	}
	if line := got.Ended + ": " + strings.Join(states, ", "); line != want {
		t.Errorf("%s: got %q, want %q", what, line, want)
	}
	if text := talkLines(got.TalkPosts); text != strings.Join(posts, "\n") {
		t.Errorf("%s: the posts are\n%s", what, text)
	}
}

func wantWaiting(t *testing.T, what string, ended <-chan talkEnd) {
	t.Helper()
	select {
	case got := <-ended:
		t.Fatalf("%s: the wait ended with %+v", what, got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestWaitForAnswers(t *testing.T) {
	d := newTalkTrial(t)
	asked := d.ask(d.claude, 0, "codex-1,pi-1")
	one, two := asked.Requests[0].ID, asked.Requests[1].ID
	byNumber := d.waits(d.claude, wire.TalkWait{Requests: []int64{one, two}})
	byThread := d.waits(d.claude, wire.TalkWait{Thread: asked.Thread})
	d.answers(d.codex, one, "yes")
	wantWaiting(t, "one answer is missing", byNumber)
	d.answers(d.pi, two, "no")
	for _, ended := range []<-chan talkEnd{byNumber, byThread} {
		wantEnd(t, "all answered", ended, "answered: codex-1 answered, pi-1 answered", "agent codex-1 answer: yes", "agent pi-1 answer: no")
	}

	// A question back in the same thread is for the caller, so it doesn't wait for it.
	back := d.ask(d.codex, asked.Thread, "claude-1")
	wantEnd(t, "after the end", d.waits(d.claude, wire.TalkWait{Thread: asked.Thread}), "answered: codex-1 answered, pi-1 answered",
		"agent codex-1 answer: yes", "agent pi-1 answer: no")
	wantRefused(t, "its own request", (<-d.waits(d.claude, wire.TalkWait{Requests: []int64{back.Requests[0].ID}})).err, "failed", "is for you")
	wantEnd(t, "the time is up", d.waits(d.codex, wire.TalkWait{Thread: asked.Thread, Seconds: 1}), "time_up: claude-1 pending")
	for _, bad := range []wire.TalkWait{{}, {Thread: 1, Requests: []int64{1}}, {Thread: 1, Seconds: -1}} {
		wantRefused(t, fmt.Sprintf("%+v", bad), (<-d.waits(d.claude, bad)).err, "bad_params", "")
	}
	var said wire.TalkPosted
	uiMust(t, d.call(d.claude, wire.MethodTalkSay, wire.TalkSay{Text: "hi"}, &said))
	wantRefused(t, "nobody asked", (<-d.waits(d.claude, wire.TalkWait{Thread: said.Thread})).err, "failed", "nothing to wait for")
}

func TestWaitEndsEarly(t *testing.T) {
	d := newTalkTrial(t)
	asked := d.ask(d.claude, 0, "codex-1,pi-1")
	thread, one, two := asked.Thread, asked.Requests[0].ID, asked.Requests[1].ID
	wait := func() <-chan talkEnd { return d.waits(d.claude, wire.TalkWait{Thread: thread}) }

	ended := wait()
	wantWaiting(t, "nothing happened", ended)
	d.rex.SetStatus(d.codex.block, rex.StatusRecord{ID: "tool", State: "blocked", Kind: "permission"})
	wantEnd(t, "blocked", ended, "stopped: codex-1 pending blocked, pi-1 pending")
	wantEnd(t, "still blocked", wait(), "stopped: codex-1 pending blocked, pi-1 pending")
	d.rex.SetStatus(d.codex.block, rex.StatusRecord{State: "working"})
	eventually(t, "it works again", func() bool {
		agents := d.model.status().Agents
		return slices.ContainsFunc(agents, func(a wire.AgentPane) bool { return a.BlockID == d.codex.block && a.State != rex.PaneBlocked })
	})

	ended = wait()
	uiMust(t, d.call(d.codex, wire.MethodTalkHold, wire.TalkReply{Request: one, Text: "costs money"}, nil))
	wantEnd(t, "held", ended, "stopped: codex-1 held, pi-1 pending", "agent codex-1 hold: costs money")
	d.answers(d.codex, one, "fine")

	ended = wait()
	d.rex.ClosePane(d.pi.block)
	const note = "raptorpack note: pi-1 isn't running. Request 2 stays open until it expires, in case it comes back."
	wantEnd(t, "closed", ended, "stopped: codex-1 answered, pi-1 pending closed", "agent codex-1 hold: costs money", "agent codex-1 answer: fine", note)
	uiMust(t, d.call(d.claude, wire.MethodTalkCancel, wire.TalkCancel{Request: two}, nil))

	// What was over before the wait doesn't end it, but what ends during it does.
	again := d.ask(d.claude, thread, "codex-1").Requests[0].ID
	ended = d.waits(d.claude, wire.TalkWait{Requests: []int64{two, again}})
	wantWaiting(t, "one was cancelled before", ended)
	d.mu.Lock()
	d.late = 25 * time.Hour
	d.mu.Unlock()
	wantEnd(t, "expired", ended, "stopped: pi-1 cancelled, codex-1 expired", note, fmt.Sprintf("raptorpack note: Request %d to codex-1 expired without an answer.", again))
}

// Some agents tell a question to the user only in their own files.
func TestWaitEndsWhenTheFilesSayBlocked(t *testing.T) {
	for _, byRex := range []string{"", "idle"} {
		t.Run("Rex says "+cmp.Or(byRex, "nothing"), func(t *testing.T) {
			d := newTalkTrial(t)
			if byRex != "" {
				d.rex.SetStatus(d.pi.block, rex.StatusRecord{State: byRex})
			}
			var state atomic.Value
			state.Store(agent.Idle)
			d.files = agentFiles{agent.Pi: filesAdapter{read: func(agent.Pane) agent.State { return state.Load().(agent.State) }}}
			asked := d.ask(d.claude, 0, "codex-1,pi-1")
			ended := d.waits(d.claude, wire.TalkWait{Thread: asked.Thread})
			wantWaiting(t, "pi-1 is idle", ended)
			state.Store(agent.Blocked)
			wantEnd(t, "blocked", ended, "stopped: codex-1 pending, pi-1 pending blocked")
		})
	}
}

func TestWaitGoesOnAfterARestart(t *testing.T) {
	d := newTalkTrial(t)
	asked := d.ask(d.claude, 0, "codex-1,pi-1")
	same := wire.TalkWait{Requests: []int64{asked.Requests[0].ID, asked.Requests[1].ID}}
	ended := d.waits(d.claude, same)
	d.stop()
	if got := result(t, "the end of the daemon", ended); got.err == nil {
		t.Errorf("the daemon stopped, but the wait gave %+v", got)
	}
	d.start()
	d.answers(d.codex, asked.Requests[0].ID, "yes")
	ended = d.waits(d.claude, same)
	wantWaiting(t, "the same call again", ended)
	d.answers(d.pi, asked.Requests[1].ID, "no")
	wantEnd(t, "all answered", ended, "answered: codex-1 answered, pi-1 answered", "agent codex-1 answer: yes", "agent pi-1 answer: no")
}
