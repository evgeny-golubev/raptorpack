package cli

import (
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestDashboardArguments(t *testing.T) {
	testenv.Isolate(t)
	starts := sidecarStub(t, func() { t.Error("started") })
	t.Setenv("REX_BLOCK", "")
	const usage = "Usage: raptorpack dashboard [--tab|--float] [--for block]"
	for _, c := range []struct {
		args   string
		code   int
		stderr string
	}{
		{"--help", 0, usage},
		{"--tab --float", 2, usage},
		{"--nope", 2, usage},
		{"", 1, "$REX_BLOCK isn't set"},
	} {
		code, stdout, stderr := runMain(append([]string{"dashboard"}, strings.Fields(c.args)...)...)
		if code != c.code || stdout != "" {
			t.Errorf("%q: %d, %q", c.args, code, stdout)
		}
		check(t, c.args, stderr, c.stderr)
	}
	if *starts != 0 {
		t.Errorf("%d starts", *starts)
	}
}

func TestDashboardOpens(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	stub := newTalkStub(t, func(int, string) (any, *wire.Error, bool) { return nil, nil, false })
	t.Setenv("REX_BLOCK", "block:1")
	for _, c := range []struct{ args, call string }{
		{"", `dashboard_open {"block_id":"block:1"}`},
		{"--float", `dashboard_open {"block_id":"block:1","place":"float"}`},
		{"--tab --for block:2", `dashboard_open {"for":"block:2","place":"tab"}`},
	} {
		code, stdout, stderr := runMain(append([]string{"dashboard"}, strings.Fields(c.args)...)...)
		if code != 0 || stdout != "" || stderr != "" {
			t.Errorf("%q: %d, %q, %q", c.args, code, stdout, stderr)
		}
		stub.want(t, c.args, c.call)
	}
}
