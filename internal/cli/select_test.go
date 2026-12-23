package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func selectCmd(args ...string) (code int, stdout, stderr string) {
	var out, failed strings.Builder
	code = Main(append([]string{"select"}, args...), strings.NewReader(""), &out, &failed)
	return code, out.String(), failed.String()
}

func TestSelectUsage(t *testing.T) {
	testenv.Isolate(t)
	for _, args := range [][]string{nil, {"--sidecar", "s"}, {"--agent", "a"}, {"--sidecar", "", "--agent", "a"}, {"--sidecar", "s", "--agent", "a", "more"}, {"--nope"}} {
		if code, _, stderr := selectCmd(args...); code != 2 || !strings.Contains(stderr, "Usage: raptorpack select") {
			t.Errorf("%q: %d, %q", args, code, stderr)
		}
	}
}

func TestSelect(t *testing.T) {
	testenv.Isolate(t)
	if code, _, stderr := selectCmd("--sidecar", "s", "--agent", "a"); code != 1 || stderr != "raptorpack select: the RaptorPack daemon isn't running\n" {
		t.Errorf("without a daemon: %d, %q", code, stderr)
	}

	calls := make(chan wire.Message, 2)
	fakeDaemon(t, func(m wire.Message) wire.Message {
		calls <- m
		var p wire.SidecarSelect
		if json.Unmarshal(m.Params, &p) == nil && p.Sidecar == "gone" {
			return wire.Message{Error: &wire.Error{Code: wire.CodeNoAgent, Message: "no sidecar gone"}}
		}
		return wire.Message{Result: []byte(`{}`)}
	})

	if code, stdout, stderr := selectCmd("--sidecar", "s", "--agent", "a"); code != 0 || stdout != "" || stderr != "" {
		t.Errorf("select: %d, %q, %q", code, stdout, stderr)
	}
	m := <-calls
	var p wire.SidecarSelect
	if err := json.Unmarshal(m.Params, &p); err != nil || m.Method != wire.MethodSidecarSelect || p != (wire.SidecarSelect{Sidecar: "s", Agent: "a"}) {
		t.Errorf("sent %s %s (%v)", m.Method, m.Params, err)
	}

	if code, _, stderr := selectCmd("--sidecar", "gone", "--agent", "a"); code != 1 || stderr != "raptorpack select: no sidecar gone\n" {
		t.Errorf("a refusal: %d, %q", code, stderr)
	}
}

func TestSelectOtherVersion(t *testing.T) {
	testenv.Isolate(t)
	oldVersion := version
	t.Cleanup(func() { version = oldVersion })
	fakeDaemon(t, func(m wire.Message) wire.Message {
		t.Errorf("called %s", m.Method)
		return wire.Message{Result: []byte(`{}`)}
	})
	version = "9.9.9"
	if code, _, stderr := selectCmd("--sidecar", "s", "--agent", "a"); code != 1 || !strings.Contains(stderr, "the daemon is") || !strings.Contains(stderr, "daemon --replace") {
		t.Errorf("a daemon of another version: %d, %q", code, stderr)
	}
}
