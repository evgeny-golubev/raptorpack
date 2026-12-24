package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func focus(args ...string) (code int, stdout, stderr string) {
	var out, failed strings.Builder
	code = Main(append([]string{"focus"}, args...), strings.NewReader(""), &out, &failed)
	return code, out.String(), failed.String()
}

func TestFocusUsage(t *testing.T) {
	testenv.Isolate(t)
	for _, args := range [][]string{nil, {"--agent", ""}, {"--agent", "b1", "more"}, {"--nope"}, {"--dashboard", "dash:1"}} {
		if code, _, stderr := focus(args...); code != 2 || !strings.Contains(stderr, "Usage: raptorpack focus") {
			t.Errorf("%q: %d, %q", args, code, stderr)
		}
	}
}

func TestFocus(t *testing.T) {
	testenv.Isolate(t)
	if code, _, stderr := focus("--agent", "b1"); code != 1 || stderr != "raptorpack focus: the RaptorPack daemon isn't running\n" {
		t.Errorf("without a daemon: %d, %q", code, stderr)
	}

	calls := make(chan wire.Message, 2)
	fakeDaemon(t, func(m wire.Message) wire.Message {
		calls <- m
		var jump wire.DashboardJump
		if json.Unmarshal(m.Params, &jump) == nil && jump.Block == "gone" {
			return wire.Message{Error: &wire.Error{Code: wire.CodeFailed, Message: "no agent gone"}}
		}
		return wire.Message{Result: []byte(`{}`)}
	})

	if code, stdout, stderr := focus("--agent", "b1"); code != 0 || stdout != "" || stderr != "" {
		t.Errorf("focus: %d, %q, %q", code, stdout, stderr)
	}
	m := <-calls
	var jump wire.DashboardJump
	if err := json.Unmarshal(m.Params, &jump); err != nil || m.Method != wire.MethodDashboardJump || jump.Block != "b1" {
		t.Errorf("sent %s %s (%v)", m.Method, m.Params, err)
	}

	if code, _, stderr := focus("--agent", "b1", "--dashboard", "dash:1"); code != 0 || stderr != "" {
		t.Errorf("focus from a Dashboard: %d, %q", code, stderr)
	}
	m = <-calls
	jump = wire.DashboardJump{}
	if err := json.Unmarshal(m.Params, &jump); err != nil || jump.Block != "b1" || jump.Dashboard != "dash:1" {
		t.Errorf("sent %s %s (%v)", m.Method, m.Params, err)
	}

	if code, _, stderr := focus("--agent", "gone"); code != 1 || stderr != "raptorpack focus: no agent gone\n" {
		t.Errorf("a refusal: %d, %q", code, stderr)
	}
}

func TestFocusOtherVersion(t *testing.T) {
	testenv.Isolate(t)
	oldVersion := version
	t.Cleanup(func() { version = oldVersion })
	fakeDaemon(t, func(m wire.Message) wire.Message {
		t.Errorf("called %s", m.Method)
		return wire.Message{Result: []byte(`{}`)}
	})
	version = "9.9.9"
	if code, _, stderr := focus("--agent", "b1"); code != 1 || !strings.Contains(stderr, "the daemon is") || !strings.Contains(stderr, "daemon --replace") {
		t.Errorf("a daemon of another version: %d, %q", code, stderr)
	}
}
