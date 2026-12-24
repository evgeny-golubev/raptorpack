package cli

import (
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestPondArguments(t *testing.T) {
	testenv.Isolate(t)
	starts := sidecarStub(t, func() { t.Error("started") })
	t.Setenv("REX_SESSION", "")
	t.Setenv("REX_BLOCK", "")
	const usage = "Usage: raptorpack pond toggle [--session id] [--block id]\n"
	for _, c := range []struct {
		args   string
		code   int
		stderr string
	}{
		{"", 2, usage},
		{"--help", 0, usage},
		{"toggle --help", 0, usage},
		{"nope", 2, usage},
		{"--block block:1", 2, usage},
		{"toggle on", 2, usage},
		{"toggle --nope", 2, usage},
		{"toggle", 2, "raptorpack pond: $REX_BLOCK isn't set, run this in a Rex pane or pass --block\n" + usage},
	} {
		code, stdout, stderr := runMain(append([]string{"pond"}, strings.Fields(c.args)...)...)
		if code != c.code || stdout != "" {
			t.Errorf("%q: %d, %q", c.args, code, stdout)
		}
		check(t, c.args, stderr, c.stderr)
	}
	if *starts != 0 {
		t.Errorf("%d starts", *starts)
	}
	_, stdout, _ := runMain("help")
	check(t, "help", stdout, "  pond ")
}

func TestPondToggle(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	shown := false
	stub := newTalkStub(t, func(int, string) (any, *wire.Error, bool) {
		shown = !shown
		return wire.SidecarShown{Shown: shown}, nil, false
	})
	t.Setenv("REX_SESSION", "session:1")
	t.Setenv("REX_BLOCK", "block:1")
	for _, c := range []struct{ args, call, stdout string }{
		{"toggle", `pond_toggle {"block_id":"block:1","session_id":"session:1"}`, "shown\n"},
		{"toggle --block block:2", `pond_toggle {"block_id":"block:2"}`, "hidden\n"},
		{"toggle --session session:2", `pond_toggle {"session_id":"session:2"}`, "shown\n"},
	} {
		code, stdout, stderr := runMain(append([]string{"pond"}, strings.Fields(c.args)...)...)
		if code != 0 || stdout != c.stdout || stderr != "" {
			t.Errorf("%q: %d, %q, %q, want %q", c.args, code, stdout, stderr, c.stdout)
		}
		stub.want(t, c.args, c.call)
	}
}

func TestPondRefused(t *testing.T) {
	testenv.Isolate(t)
	newTalkStub(t, func(int, string) (any, *wire.Error, bool) {
		return nil, &wire.Error{Code: wire.CodeFailed, Message: "the Agent Dashboard's tab has no pond"}, false
	})
	code, stdout, stderr := runMain("pond", "toggle", "--block", "block:1")
	if code != 1 || stdout != "" || stderr != "raptorpack pond: the Agent Dashboard's tab has no pond\n" {
		t.Errorf("a refusal: %d, %q, %q", code, stdout, stderr)
	}
}
