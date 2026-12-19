package cli

import (
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func strip(args ...string) (code int, stdout, stderr string) {
	return runMain(append([]string{"strip"}, args...)...)
}

func TestStripArguments(t *testing.T) {
	testenv.Isolate(t)
	starts := sidecarStub(t, func() { t.Error("started") })
	const usage = "Usage: raptorpack strip toggle [<plugin>]"
	for _, c := range []struct {
		args   string
		code   int
		stderr string
	}{
		{"", 2, usage},
		{"--help", 0, usage},
		{"nope", 2, usage},
		{"toggle pond on", 2, usage},
		{"toggle ../pond", 2, usage},
		{"toggle --nope", 2, usage},
		{"toggle --block b pond", 2, usage},
		{"auto-show maybe", 2, usage},
		{"auto-show on off", 2, usage},
		{"toggle", 1, "$REX_BLOCK isn't set"},
		{"toggle pond", 1, "$REX_BLOCK isn't set"},
	} {
		code, stdout, stderr := strip(strings.Fields(c.args)...)
		if code != c.code || stdout != "" {
			t.Errorf("%q: %d, %q", c.args, code, stdout)
		}
		check(t, c.args, stderr, c.stderr)
	}
	if *starts != 0 {
		t.Errorf("%d starts", *starts)
	}
}

func TestStrip(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	shown := false
	auto := true
	s := newTalkStub(t, func(_ int, method string) (any, *wire.Error, bool) {
		switch method {
		case wire.MethodStripToggle:
			shown = !shown
			return wire.SidecarShown{Shown: shown}, nil, false
		case wire.MethodPondAutoShow:
			return wire.SidecarAutoShow{On: &auto}, nil, false
		}
		return nil, &wire.Error{Code: wire.CodeFailed, Message: "unknown method"}, false
	})
	expect := func(want string, args ...string) {
		t.Helper()
		code, stdout, stderr := strip(args...)
		if code != 0 || stdout != want+"\n" || stderr != "" {
			t.Errorf("%v: %d, %q, %q, want %s", args, code, stdout, stderr, want)
		}
	}

	expect("shown", "toggle", "--session", "s1", "--block", "b1")
	expect("hidden", "toggle", "other", "--block", "b1")
	t.Setenv("REX_SESSION", "s2")
	t.Setenv("REX_BLOCK", "b2")
	expect("shown", "toggle")
	expect("hidden", "toggle", "--session", "s1")
	s.want(t, "toggles",
		`strip_toggle {"plugin":"pond","block_id":"b1","session_id":"s1"}`,
		`strip_toggle {"plugin":"other","block_id":"b1"}`,
		`strip_toggle {"plugin":"pond","block_id":"b2","session_id":"s2"}`,
		`strip_toggle {"plugin":"pond","session_id":"s1"}`)

	expect("on", "auto-show")
	auto = false
	expect("off", "auto-show", "off")
	auto = true
	expect("on", "auto-show", "on", "--block", "b1")
	s.want(t, "auto-show",
		`pond_auto_show {}`,
		`pond_auto_show {"on":false}`,
		`pond_auto_show {"on":true}`)

	s.set(func(int, string) (any, *wire.Error, bool) {
		return nil, &wire.Error{Code: wire.CodeFailed, Message: "pond is off"}, false
	})
	code, stdout, stderr := strip("toggle")
	if code != 1 || stdout != "" || stderr != "raptorpack strip: pond is off\n" {
		t.Errorf("a refusal: %d, %q, %q", code, stdout, stderr)
	}
}
