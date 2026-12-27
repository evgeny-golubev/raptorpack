package cli

import (
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestMessage(t *testing.T) {
	testenv.Isolate(t)
	t.Setenv("REX_BLOCK", "block:1")
	from := func(text string) []string {
		return []string{"message", "--dashboard", "dash:1", "--agent", "block:9", "--", text}
	}
	talkHere("", from("x")...).want(t, "no daemon", 1, "raptorpack message: the RaptorPack daemon isn't running")

	s := newTalkStub(t, func(int, string) (any, *wire.Error, bool) { return struct{}{}, nil, false })
	talkHere("", from("-go\non `$HOME`")...).want(t, "a message", 0, "")
	s.wantBlocks(t, "a message", "dash:1")
	s.want(t, "a message", "dashboard_message {\"block_id\":\"block:9\",\"message\":\"-go\\non `$HOME`\"}")

	talkHere("", "message", "--insert", "--sidecar", "side:1", "--agent", "block:9", "--", "x").want(t, "a prompt", 0, "")
	s.wantBlocks(t, "a prompt", "side:1")
	s.want(t, "a prompt", `dashboard_message {"block_id":"block:9","message":"x","insert":true}`)

	for _, args := range [][]string{
		{"message"},
		{"message", "--dashboard", "dash:1", "--sidecar", "side:1", "--agent", "block:9", "--", "x"},
		{"message", "--dashboard", "dash:1", "--", "x"},
		{"message", "--agent", "block:9", "--", "x"},
		from("x")[:6],
		append(from("x"), "y"),
	} {
		talkHere("", args...).want(t, "usage", 2, "Usage: raptorpack message --dashboard BLOCK|--sidecar BLOCK --agent BLOCK [--insert] -- TEXT")
	}
	s.want(t, "usage")

	s.set(func(int, string) (any, *wire.Error, bool) {
		return nil, &wire.Error{Code: wire.CodeFailed, Message: "nothing was typed: the agent is working"}, false
	})
	talkHere("", from("x")...).want(t, "a refusal", 1, "raptorpack message: nothing was typed: the agent is working")
	s.want(t, "a refusal", "dashboard_message")

	s.set(func(int, string) (any, *wire.Error, bool) { return nil, nil, true })
	talkHere("", from("x")...).want(t, "a lost answer", 1, "look at the agent before you send this again")
}
