package daemon

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/deliver"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// inbox holds the texts that wait for an agent's hooks. They are private, so
// they never go into a log or an error.
type inbox struct {
	limit time.Duration // of a claim that isn't confirmed
	files agentFiles    // for the status. Nil in some tests
	// toolRan is told each tool that a Claude has run. Nil in some tests.
	toolRan func(who process, tool string)

	mu    sync.Mutex
	boxes map[process]*box
}

// process is an agent in its pane. Agents run by that agent have the same
// block, and a later agent in the pane too, but never the same identity.
type process = deliver.Process

type box struct {
	texts     []*text
	waiter    chan struct{} // of the open wait, with room for one wake-up
	hookEvent string
	hookAt    time.Time
	session   string // the last one that a hook told
}

type text struct {
	request int64 // or 0 for a hook-test
	text    string
	claim   string    // the newest one, also after it ended
	until   time.Time // when the claim ends
	// taken is a confirmed request. It stays until Offer leaves it out, or an Offer from
	// before the confirmation would bring it back.
	taken bool
}

func newInbox() *inbox {
	return &inbox{limit: 10 * time.Second, boxes: map[process]*box{}}
}

// handle adds the methods for hooks, and the status with their last calls. delivered
// saves that an agent has its request.
func (in *inbox) handle(s *server, status func() wire.Status, delivered func(context.Context, int64) error) {
	s.handle(wire.MethodStatus, func(ctx context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.StatusAsk
		if len(params) > 0 && json.Unmarshal(params, &p) != nil {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "own_states must be true or false"}
		}
		now := in.withHooks(status())
		if p.OwnStates {
			now.Agents = in.files.withStates(ctx, now.Agents)
		}
		return now, nil
	})
	s.handle(wire.MethodHookClaim, func(_ context.Context, hello wire.Hello, params json.RawMessage) (any, *wire.Error) {
		who, event, failed := hookCall(hello, params)
		if failed != nil {
			return nil, failed
		}
		var p wire.HookCall
		if json.Unmarshal(params, &p) == nil && p.Tool != "" && in.toolRan != nil {
			in.toolRan(who, p.Tool)
		}
		return in.claim(who, event), nil
	})
	s.handle(wire.MethodHookWait, func(ctx context.Context, hello wire.Hello, params json.RawMessage) (any, *wire.Error) {
		who, event, failed := hookCall(hello, params)
		if failed != nil {
			return nil, failed
		}
		got, err := in.wait(ctx, who, event)
		if err != nil {
			return nil, &wire.Error{Code: "stopping", Message: "the daemon is stopping"}
		}
		return got, nil
	})
	s.handle(wire.MethodHookSession, func(_ context.Context, hello wire.Hello, params json.RawMessage) (any, *wire.Error) {
		who, event, failed := hookCall(hello, params)
		if failed != nil {
			return nil, failed
		}
		var p wire.HookCall
		if json.Unmarshal(params, &p) != nil || p.SessionID != "" && !agent.ValidID(p.SessionID) {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "that isn't a session's ID"}
		}
		in.tellSession(who, event, p.SessionID)
		return nil, nil
	})
	s.handle(wire.MethodHookConfirm, func(ctx context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.HookConfirm
		if json.Unmarshal(params, &p) != nil || p.Claim == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a confirmation needs a claim"}
		}
		if request := in.confirm(p.Claim); request != 0 {
			_ = delivered(ctx, request) // the next Offer gives it again
		}
		return nil, nil
	})
	s.handle(wire.MethodHookTest, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.HookTest
		if json.Unmarshal(params, &p) != nil || p.Block == "" || p.Text == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a pane and a text are needed"}
		}
		return nil, in.test(status(), p)
	})
}

func (in *inbox) test(now wire.Status, p wire.HookTest) *wire.Error {
	if !now.Rex.Connected { // the agent may have ended since
		return &wire.Error{Code: wire.CodeNoAgent, Message: "the daemon isn't connected to Rex"}
	}
	i := slices.IndexFunc(now.Agents, func(a wire.AgentPane) bool { return a.BlockID == p.Block })
	if i < 0 {
		return &wire.Error{Code: wire.CodeNoAgent, Message: "no agent runs in pane " + p.Block}
	}
	if now.Agents[i].Agent == string(agent.Codex) {
		return &wire.Error{Code: wire.CodeFailed, Message: "Codex's hooks take no text, they only tell its session. Try `raptorpack ask` instead"}
	}
	if now.Agents[i].Started == 0 {
		return &wire.Error{Code: wire.CodeNoAgent, Message: "the start time of the agent in pane " + p.Block + " isn't known yet, try again"}
	}
	in.add(processIn(now.Agents[i]), deliver.TestText(p.Text))
	return nil
}

func hookCall(hello wire.Hello, params json.RawMessage) (process, string, *wire.Error) {
	var p wire.HookCall
	if json.Unmarshal(params, &p) != nil || hello.Block == "" || p.Agent == "" || p.PID <= 0 || p.Started == 0 || p.Event == "" {
		return process{}, "", &wire.Error{
			Code: wire.CodeBadParams, Message: "a hook call needs its block, its event and its agent with PID and start time",
		}
	}
	return process{Block: hello.Block, Agent: agent.Identity{Kind: agent.Kind(p.Agent), PID: p.PID, Started: p.Started}}, p.Event, nil
}

func processIn(a wire.AgentPane) process {
	return process{Block: a.BlockID, Agent: agent.Identity{Kind: agent.Kind(a.Agent), PID: a.PID, Started: a.Started}}
}

func (in *inbox) withHooks(s wire.Status) wire.Status {
	s.Agents = slices.Clone(s.Agents) // the model still has the old one
	in.mu.Lock()
	defer in.mu.Unlock()
	for i := range s.Agents {
		if b := in.boxes[processIn(s.Agents[i])]; b != nil && b.hookEvent != "" {
			s.Agents[i].HookEvent, s.Agents[i].HookAt = b.hookEvent, b.hookAt.Unix()
		}
	}
	return s
}

func (in *inbox) add(who process, content string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.put(who, &text{text: content})
}

func (in *inbox) put(who process, t *text) {
	b := in.box(who)
	b.texts = append(b.texts, t)
	wake(b.waiter)
}

// Offer keeps the text and the claim of a request that is there already.
func (in *inbox) Offer(offers []deliver.Offer) (taken []int64) {
	in.mu.Lock()
	defer in.mu.Unlock()
	there := map[int64]bool{}
	for who, b := range in.boxes {
		b.texts = slices.DeleteFunc(b.texts, func(t *text) bool {
			there[t.request] = t.request == 0 || slices.ContainsFunc(offers, func(o deliver.Offer) bool {
				return o.Request == t.request && o.To == who
			})
			if t.taken && there[t.request] {
				taken = append(taken, t.request)
			}
			return !there[t.request]
		})
	}
	for _, o := range offers {
		if !there[o.Request] {
			in.put(o.To, &text{request: o.Request, text: o.Text})
		}
	}
	return taken
}

// Withdraw also works after a claim that wasn't confirmed has ended.
func (in *inbox) Withdraw(request int64) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	held := false
	for _, b := range in.boxes {
		b.texts = slices.DeleteFunc(b.texts, func(t *text) bool {
			if t.request != request {
				return false
			}
			held = t.taken || time.Now().Before(t.until)
			return !held
		})
	}
	return !held
}

// claim gives the oldest free text, or no claim without one. While a wait is
// open the texts are for that one.
func (in *inbox) claim(who process, event string) wire.HookText {
	in.mu.Lock()
	defer in.mu.Unlock()
	b := in.called(who, event)
	if b.waiter != nil {
		return wire.HookText{}
	}
	got, _ := b.claim(in.limit)
	return got
}

// wait is claim, but stays until there is a text, a newer wait of the same
// process replaces it, or ctx ends.
func (in *inbox) wait(ctx context.Context, who process, event string) (wire.HookText, error) {
	in.mu.Lock()
	b, me := in.called(who, event), make(chan struct{}, 1)
	wake(b.waiter)
	b.waiter = me
	in.mu.Unlock()
	defer func() {
		in.mu.Lock()
		defer in.mu.Unlock()
		if b.waiter == me {
			b.waiter = nil
		}
	}()
	for {
		got, next, err := in.tryWait(ctx, b, me)
		if err != nil || got.Claim != "" || got.Replaced {
			return got, err
		}
		var free <-chan time.Time
		if !next.IsZero() {
			free = time.After(time.Until(next))
		}
		select {
		case <-ctx.Done():
		case <-me:
		case <-free:
		}
	}
}

func (in *inbox) tryWait(ctx context.Context, b *box, me chan struct{}) (wire.HookText, time.Time, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return wire.HookText{}, time.Time{}, err
	}
	if b.waiter != me {
		return wire.HookText{Replaced: true}, time.Time{}, nil
	}
	got, next := b.claim(in.limit)
	return got, next, nil
}

// confirm keeps the claim's text from the next hook, and gives its request. That also
// works after the claim ended, as long as nobody else has claimed the text since.
func (in *inbox) confirm(claim string) (request int64) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for _, b := range in.boxes {
		b.texts = slices.DeleteFunc(b.texts, func(t *text) bool {
			if t.claim != claim {
				return false
			}
			t.taken, request = true, t.request
			return request == 0
		})
	}
	return request
}

func (in *inbox) tellSession(who process, event, session string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if b := in.called(who, event); session != "" {
		b.session = session
	}
}

func (in *inbox) Session(of process) string {
	in.mu.Lock()
	defer in.mu.Unlock()
	if b := in.boxes[of]; b != nil {
		return b.session
	}
	return ""
}

// box also drops the boxes of agents that ended, when it makes a new one.
func (in *inbox) box(who process) *box {
	b := in.boxes[who]
	if b == nil {
		maps.DeleteFunc(in.boxes, func(p process, _ *box) bool {
			return errors.Is(syscall.Kill(p.Agent.PID, 0), syscall.ESRCH)
		})
		b = &box{}
		in.boxes[who] = b
	}
	return b
}

func (in *inbox) called(who process, event string) *box {
	b := in.box(who)
	b.hookEvent, b.hookAt = event, time.Now()
	return b
}

// claim also gives, without a free text, when the next claim ends.
func (b *box) claim(limit time.Duration) (got wire.HookText, next time.Time) {
	now := time.Now()
	for _, t := range b.texts {
		if t.taken {
			continue
		}
		if !now.Before(t.until) {
			// Random, so one from before a restart can't confirm another text.
			t.claim, t.until = rand.Text(), now.Add(limit)
			return wire.HookText{Claim: t.claim, Text: t.text}, time.Time{}
		}
		if next.IsZero() || t.until.Before(next) {
			next = t.until
		}
	}
	return wire.HookText{}, next
}

func wake(waiter chan struct{}) {
	select {
	case waiter <- struct{}{}:
	default:
	}
}
