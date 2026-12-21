package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/deliver"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// claude is an agent in pane b whose process runs, as boxes of others are dropped.
func claude(started int64) process {
	return process{Block: "b", Agent: agent.Identity{Kind: agent.Claude, PID: os.Getpid(), Started: started}}
}

func expectText(t *testing.T, what string, got wire.HookText, want string) {
	t.Helper()
	if got.Text != want || (got.Claim != "") != (want != "") || got.Replaced {
		t.Errorf("%s: got %+v, want text %q", what, got, want)
	}
}

// waiting starts a wait, and returns once it blocks or has ended.
func waiting(ctx context.Context, in *inbox, who process) <-chan wire.HookText {
	got := make(chan wire.HookText, 1)
	go func() {
		if text, err := in.wait(ctx, who, "wait"); err == nil {
			got <- text
		}
		close(got)
	}()
	synctest.Wait()
	return got
}

func stillWaits(t *testing.T, what string, waiter <-chan wire.HookText) {
	t.Helper()
	synctest.Wait()
	select {
	case got := <-waiter:
		t.Fatalf("%s: the wait ended with %+v", what, got)
	default:
	}
}

func TestClaims(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, who := newInbox(), claude(1)
		claim := func() wire.HookText { return in.claim(who, "post-tool") }
		expectText(t, "an empty inbox", claim(), "")
		in.add(who, "one")
		in.add(who, "two")

		first, second := claim(), claim()
		expectText(t, "the first hook", first, "one")
		expectText(t, "another hook at once", second, "two")
		expectText(t, "a third hook", claim(), "")
		in.confirm(second.Claim)

		time.Sleep(10*time.Second - time.Nanosecond)
		expectText(t, "just before the claim ends", claim(), "")
		time.Sleep(time.Nanosecond)
		again := claim()
		expectText(t, "never confirmed", again, "one")
		in.confirm(first.Claim)
		time.Sleep(10 * time.Second)
		last := claim()
		expectText(t, "confirmed by an older claim", last, "one")

		time.Sleep(time.Minute)
		in.confirm(last.Claim)
		in.confirm(last.Claim)
		expectText(t, "confirmed late, but claimed by nobody since", claim(), "")
	})
}

func TestHooksAtOnce(t *testing.T) {
	in, who := newInbox(), claude(1)
	in.add(who, "one")
	got := make(chan wire.HookText)
	for range 20 {
		go func() { got <- in.claim(who, "post-tool") }()
	}
	claims := 0
	for range 20 {
		if (<-got).Claim != "" {
			claims++
		}
	}
	if claims != 1 {
		t.Errorf("%d hooks got the text", claims)
	}
}

func TestWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, who := newInbox(), claude(1)
		old := waiting(t.Context(), in, who)
		waiter := waiting(t.Context(), in, who)
		if got, ok := <-old; !ok || got != (wire.HookText{Replaced: true}) {
			t.Errorf("the replaced waiter: %+v", got)
		}
		other := waiting(t.Context(), in, claude(2))
		stillWaits(t, "another process waits too", waiter)

		in.add(who, "one")
		expectText(t, "another hook before the waiter", in.claim(who, "post-tool"), "")
		if got := in.boxes[who].hookEvent; got != "post-tool" {
			t.Errorf("the last hook call is %q", got)
		}
		expectText(t, "a text came", <-waiter, "one")
		in.add(who, "two")
		second := in.claim(who, "wait")
		expectText(t, "once the wait is over", second, "two")
		in.confirm(second.Claim)
		stillWaits(t, "the text of another process", other)

		waiter = waiting(t.Context(), in, who)
		time.Sleep(10*time.Second - time.Nanosecond)
		stillWaits(t, "the text is claimed", waiter)
		start := time.Now()
		expectText(t, "the claim ended", <-waiter, "one")
		if waited := time.Since(start); waited != time.Nanosecond {
			t.Errorf("it came %v late", waited)
		}

		ctx, cancel := context.WithCancel(t.Context())
		left := waiting(ctx, in, claude(2))
		cancel()
		if got, ok := <-left; ok {
			t.Errorf("after its caller left: %+v", got)
		}
		in.add(claude(2), "two")
		expectText(t, "nobody took it", in.claim(claude(2), "post-tool"), "two")
	})
}

func TestNewAgentInThePane(t *testing.T) {
	in := newInbox()
	in.add(claude(1), "old")
	expectText(t, "a new run", in.claim(claude(2), "start"), "")
	codex := claude(1)
	codex.Agent.Kind = agent.Codex
	expectText(t, "another agent", in.claim(codex, "start"), "")
	expectText(t, "the old one", in.claim(claude(1), "stop"), "old")
}

func TestEndedAgentsAreDropped(t *testing.T) {
	in, ended := newInbox(), claude(1)
	ended.Agent.PID = 1 << 30 // over the highest PID
	in.add(ended, "old")
	in.add(claude(1), "new")
	if len(in.boxes) != 1 || in.boxes[claude(1)] == nil {
		t.Errorf("%d boxes", len(in.boxes))
	}
}

func TestOffers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, who := newInbox(), claude(1)
		offer := func(request int64, text string) deliver.Offer {
			return deliver.Offer{Request: request, To: who, Text: text}
		}
		claim := func() wire.HookText { return in.claim(who, "post-tool") }
		waiter := waiting(t.Context(), in, who)
		in.add(who, "test")
		expectText(t, "a hook-test", <-waiter, "test")
		waiter = waiting(t.Context(), in, who)
		in.Offer([]deliver.Offer{offer(1, "one"), offer(2, "two")})
		first := <-waiter
		expectText(t, "the waiter", first, "one")
		in.Offer([]deliver.Offer{offer(1, "one again"), offer(2, "two again")})
		second := claim()
		expectText(t, "only what is free, with its first text", second, "two")
		expectText(t, "all are claimed", claim(), "")

		// Each confirmation is for one request. An Offer from before it brings nothing back.
		if got := in.confirm(second.Claim); got != 2 {
			t.Errorf("confirmed request %d", got)
		}
		if taken := in.Offer([]deliver.Offer{offer(1, "one"), offer(2, "two")}); !slices.Equal(taken, []int64{2}) {
			t.Errorf("taken are %v", taken)
		}
		time.Sleep(10 * time.Second)
		expectText(t, "the hook-test again", claim(), "test")
		expectText(t, "the claim of the first ended", claim(), "one")
		expectText(t, "the second is taken", claim(), "")
		if taken := in.Offer(nil); taken != nil {
			t.Errorf("none is left, but taken are %v", taken)
		}
		time.Sleep(10 * time.Second)
		expectText(t, "only the hook-test is left", claim(), "test")
		expectText(t, "nothing else", claim(), "")

		in.Offer([]deliver.Offer{offer(3, "three")})
		newer := claude(2)
		in.Offer([]deliver.Offer{{Request: 3, To: newer, Text: "three"}})
		expectText(t, "the old process", claim(), "")
		expectText(t, "the new one", in.claim(newer, "post-tool"), "three")
	})
}

func TestWithdraw(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, who := newInbox(), claude(1)
		offer := []deliver.Offer{{Request: 1, To: who, Text: "one"}}
		withdraw := func(what string, want bool) {
			t.Helper()
			if got := in.Withdraw(1); got != want {
				t.Errorf("%s: withdrawn is %v", what, got)
			}
		}
		withdraw("not there", true)
		in.Offer(offer)
		withdraw("free", true)
		expectText(t, "withdrawn", in.claim(who, "post-tool"), "")
		in.Offer(offer)
		in.claim(who, "post-tool")
		withdraw("claimed", false)
		time.Sleep(10 * time.Second)
		late := in.claim(who, "post-tool")
		in.confirm(late.Claim)
		time.Sleep(time.Minute)
		withdraw("taken", false)
	})
}

func TestHookAndDoorbellAtOnce(t *testing.T) {
	for range 200 {
		in, who := newInbox(), claude(1)
		in.Offer([]deliver.Offer{{Request: 1, To: who, Text: "one"}})
		claimed := make(chan bool)
		go func() { claimed <- in.claim(who, "post-tool").Claim != "" }()
		if rings := in.Withdraw(1); rings == <-claimed {
			t.Fatalf("the doorbell rings: %v, and the hook has the same", rings)
		}
	}
}

func hook(t *testing.T, socket, block string) *wire.Client {
	t.Helper()
	c, err := wire.Dial(testContext(t), socket, wire.Hello{Version: "1", Role: "hook", Block: block})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestHookMethods(t *testing.T) {
	var log bytes.Buffer
	status := wire.Status{Rex: wire.RexStatus{Connected: true}, Agents: []wire.AgentPane{
		{BlockID: "b", Agent: "claude", PID: os.Getpid(), Started: 5},
		{BlockID: "new", Agent: "claude", PID: os.Getpid()},
	}}
	in := newInbox()
	saved := make(chan int64, 1)
	_, socket := serve(t, &log, func(s *server) {
		in.handle(s, func() wire.Status { return status }, func(_ context.Context, request int64) error {
			saved <- request
			return errors.New("not saved")
		})
	})
	ctx, c := testContext(t), hook(t, socket, "b")
	call := wire.HookCall{Agent: "claude", PID: os.Getpid(), Started: 5, Event: "post-tool"}

	noBlock := hook(t, socket, "")
	for what, failing := range map[string]struct {
		c      *wire.Client
		method string
		params any
		code   string
	}{
		"no block":           {noBlock, wire.MethodHookClaim, call, "bad_params"},
		"no process":         {c, wire.MethodHookWait, wire.HookCall{Agent: "claude", Event: "wait"}, "bad_params"},
		"no claim":           {c, wire.MethodHookConfirm, nil, "bad_params"},
		"no text":            {c, wire.MethodHookTest, wire.HookTest{Block: "b"}, "bad_params"},
		"a broken text":      {c, wire.MethodHookTest, map[string]any{"block": 1, "text": "secret"}, "bad_params"},
		"no agent":           {c, wire.MethodHookTest, wire.HookTest{Block: "c", Text: "secret"}, "no_agent"},
		"unknown start time": {c, wire.MethodHookTest, wire.HookTest{Block: "new", Text: "secret"}, "no_agent"},
	} {
		err, ok := errors.AsType[*wire.Error](failing.c.Call(ctx, failing.method, failing.params, nil))
		if !ok || err.Code != failing.code || strings.Contains(err.Message, "secret") {
			t.Errorf("%s: %v", what, err)
		}
	}

	waiter, who := hook(t, socket, "b"), process{Block: "b", Agent: agent.Identity{Kind: "claude", PID: os.Getpid(), Started: 5}}
	go func() { _ = waiter.Call(ctx, wire.MethodHookWait, call, nil) }()
	open := func() bool {
		in.mu.Lock()
		defer in.mu.Unlock()
		return in.boxes[who] != nil && in.boxes[who].waiter != nil
	}
	eventually(t, "the wait", open)
	waiter.Close()
	eventually(t, "the end of the wait", func() bool { return !open() })

	if err := c.Call(ctx, wire.MethodHookTest, wire.HookTest{Block: "b", Text: "secret"}, nil); err != nil {
		t.Fatal(err)
	}
	var got wire.HookText
	if err := c.Call(ctx, wire.MethodHookClaim, call, &got); err != nil {
		t.Fatal(err)
	}
	if got.Claim == "" || !strings.Contains(got.Text, "not from the user") || !strings.Contains(got.Text, "\n  secret\n") {
		t.Errorf("claimed after a waiter's connection dropped: %+v", got)
	}
	if err := c.Call(ctx, wire.MethodHookConfirm, wire.HookConfirm{Claim: got.Claim}, nil); err != nil {
		t.Fatal(err)
	}
	in.mu.Lock()
	if left := len(in.boxes[who].texts); left != 0 {
		t.Errorf("%d texts are left", left)
	}
	in.mu.Unlock()

	offer := []deliver.Offer{{Request: 7, To: who, Text: "a request"}}
	in.Offer(offer)
	got = wire.HookText{}
	if err := c.Call(ctx, wire.MethodHookClaim, call, &got); err != nil {
		t.Fatal(err)
	}
	expectText(t, "a request", got, "a request")
	if err := c.Call(ctx, wire.MethodHookConfirm, wire.HookConfirm{Claim: got.Claim}, nil); err != nil {
		t.Fatal(err)
	}
	if request := result(t, "the confirmed request", saved); request != 7 {
		t.Errorf("confirmed request %d", request)
	}
	if taken := in.Offer(offer); !slices.Equal(taken, []int64{7}) {
		t.Errorf("it wasn't saved, but taken are %v", taken)
	}

	var shown json.RawMessage
	if err := c.Call(ctx, wire.MethodStatus, nil, &shown); err != nil {
		t.Fatal(err)
	}
	var s wire.Status
	if err := json.Unmarshal(shown, &s); err != nil {
		t.Fatal(err)
	}
	if a := s.Agents[0]; a.HookEvent != "post-tool" || time.Since(time.Unix(a.HookAt, 0)) > time.Minute {
		t.Errorf("the last hook call: %+v", a)
	}
	if s.Agents[1].HookEvent != "" || status.Agents[0].HookEvent != "" {
		t.Error("a hook call is shown where it doesn't belong")
	}
	if strings.Contains(string(shown)+log.String(), "secret") {
		t.Error("the text is in the status or the log")
	}
}

func TestCodexSession(t *testing.T) {
	status := wire.Status{Rex: wire.RexStatus{Connected: true}, Agents: []wire.AgentPane{
		{BlockID: "b", Agent: "codex", PID: os.Getpid(), Started: 5},
	}}
	in := newInbox()
	_, socket := serve(t, io.Discard, func(s *server) { in.handle(s, func() wire.Status { return status }, nil) })
	ctx, c := testContext(t), hook(t, socket, "b")
	tell := func(started int64, session string) error {
		return c.Call(ctx, wire.MethodHookSession, wire.HookCall{
			Agent: "codex", PID: os.Getpid(), Started: started, Event: "stop", SessionID: session,
		}, nil)
	}
	want := func(what string, started int64, session string) {
		t.Helper()
		if got := in.Session(process{Block: "b", Agent: agent.Identity{Kind: agent.Codex, PID: os.Getpid(), Started: started}}); got != session {
			t.Errorf("%s: the session is %q, want %q", what, got, session)
		}
	}
	want("before its first hook", 5, "")
	uiMust(t, tell(5, "one"), tell(5, "two"), tell(5, ""))
	want("the last one", 5, "two")
	for _, bad := range []string{"--help", "a b", "a\n", strings.Repeat("a", 200)} {
		wantRefused(t, bad, tell(5, bad), wire.CodeBadParams, "isn't a session's ID")
	}
	want("after a bad one", 5, "two")
	want("a new Codex in the pane", 6, "")
	uiMust(t, tell(6, "three"))
	want("its own", 6, "three")
	want("the old one's", 5, "two")

	if got := in.withHooks(status).Agents[0].HookEvent; got != "stop" {
		t.Errorf("the last hook call is %q", got)
	}
	err := c.Call(ctx, wire.MethodHookTest, wire.HookTest{Block: "b", Text: "secret"}, nil)
	wantRefused(t, "a hook-test", err, wire.CodeFailed, "Codex's hooks take no text")
}

// TestQueueInTheDaemon has a Codex that is this process.
func TestQueueInTheDaemon(t *testing.T) {
	p := isolate(t)
	calls := filepath.Join(os.Getenv("PATH"), "codex.calls")
	uiMust(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), "codex"), []byte("#!/bin/sh\necho \"$@\" >>\"$0.calls\"\n"), 0o755))
	fake := rextest.New(t)
	_, shell := fake.AddTab(fake.AddSession("work"), "api")
	codex := fake.AddSplit(shell)
	fake.SetProcess(codex, program(os.Getpid(), "codex", "/src"))
	fake.SetStatus(codex, rex.StatusRecord{State: "working"})
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	start(t, p, "1", false)
	me, err := agent.Processes(testContext(t), os.Getpid())
	uiMust(t, err)
	uiMust(t, hook(t, p.Socket(), codex).Call(testContext(t), wire.MethodHookSession, wire.HookCall{
		Agent: "codex", PID: os.Getpid(), Started: me[os.Getpid()].Started, Event: "stop", SessionID: "0199-aa",
	}, nil))
	eventually(t, "the ask", func() bool {
		return hook(t, p.Socket(), shell).Call(testContext(t), wire.MethodTalkAsk, wire.TalkAsk{Agents: "codex-1", Text: "why?"}, nil) == nil
	})
	fake.SetStatus(codex, rex.StatusRecord{State: "idle"})
	eventually(t, "the delivery", func() bool {
		var found wire.TalkPosts
		uiMust(t, hook(t, p.Socket(), shell).Call(testContext(t), wire.MethodTalkRead, wire.TalkRead{JSON: true}, &found))
		return talkLines(found) == "unknown ask: why? [codex-1 delivered]"
	})
	got, err := os.ReadFile(calls)
	uiMust(t, err)
	if line := string(got); !strings.HasPrefix(line, "queue --thread 0199-aa --message RaptorPack: a request from ") ||
		strings.Count(line, "\n") != 1 || strings.Contains(line, "why?") || len(fake.Calls("input")) != 0 {
		t.Errorf("codex was called with %s, and %d inputs were typed", line, len(fake.Calls("input")))
	}
}

func TestHooksInTheDaemon(t *testing.T) {
	p := isolate(t)
	fake := rextest.New(t)
	_, pane := fake.AddTab(fake.AddSession("work"), "editor")
	fake.SetProcess(pane, program(os.Getpid(), "claude", "/src"))
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	start(t, p, "1", false)
	c, ctx := hook(t, p.Socket(), pane), testContext(t)
	shown := func() wire.AgentPane {
		var s wire.Status
		if err := c.Call(ctx, wire.MethodStatus, nil, &s); err != nil {
			t.Fatal(err)
		}
		if len(s.Agents) == 0 {
			return wire.AgentPane{}
		}
		return s.Agents[0]
	}
	eventually(t, "the agent", func() bool { return shown().Started != 0 })
	me, err := agent.Processes(ctx, os.Getpid()) // as a hook finds it
	if err != nil {
		t.Fatal(err)
	}
	started := me[os.Getpid()].Started

	type answer struct {
		text wire.HookText
		err  error
	}
	answers := make(chan answer, 1)
	wait := func(event string) {
		call := wire.HookCall{Agent: "claude", PID: os.Getpid(), Started: started, Event: event}
		go func() {
			var a answer
			a.err = c.Call(ctx, wire.MethodHookWait, call, &a.text)
			answers <- a
		}()
		eventually(t, "the wait", func() bool { return shown().HookEvent == event })
	}
	wait("first")
	if err := c.Call(ctx, wire.MethodHookTest, wire.HookTest{Block: pane, Text: "secret"}, nil); err != nil {
		t.Fatal(err)
	}
	got := result(t, "the text", answers)
	if got.err != nil {
		t.Fatal(got.err)
	}
	if !strings.Contains(got.text.Text, "\n  secret\n") {
		t.Errorf("the waiter: %+v", got.text)
	}
	if err := c.Call(ctx, wire.MethodHookConfirm, wire.HookConfirm{Claim: got.text.Claim}, nil); err != nil {
		t.Fatal(err)
	}

	wait("second")
	if _, err := Stop(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := result(t, "the end of the wait", answers); got.err == nil {
		t.Errorf("the daemon stopped, but the wait gave %+v", got.text)
	}
	if strings.Contains(readLog(t, p), "secret") {
		t.Error("the text is in the log")
	}
}

func TestHookTestWithoutRex(t *testing.T) {
	in := newInbox()
	status := wire.Status{Agents: []wire.AgentPane{{BlockID: "b", Agent: "claude", PID: os.Getpid(), Started: 5}}}
	_, socket := serve(t, io.Discard, func(s *server) { in.handle(s, func() wire.Status { return status }, nil) })
	err := hook(t, socket, "b").Call(testContext(t), wire.MethodHookTest, wire.HookTest{Block: "b", Text: "text"}, nil)
	if failed, ok := errors.AsType[*wire.Error](err); !ok || failed.Code != "no_agent" {
		t.Errorf("got %v", err)
	}
}
