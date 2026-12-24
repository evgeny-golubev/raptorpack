package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestDashboardArguments(t *testing.T) {
	testenv.Isolate(t)
	starts := sidecarStub(t, func() { t.Error("started") })
	t.Setenv("REX_BLOCK", "")
	const usage = "Usage: raptorpack dashboard [--float|--tab] [--for BLOCK] [--sidecar BLOCK]\n       raptorpack dashboard close --block BLOCK\n"
	for _, c := range []struct {
		args   string
		code   int
		stderr string
	}{
		{"--help", 0, usage},
		{"--tab --float", 2, usage},
		{"--nope", 2, usage},
		{"more", 2, usage},
		{"", 1, "$REX_BLOCK isn't set"},
		{"close", 2, usage},
		{"close --block", 2, ""},
		{"close --block b1 more", 2, usage},
		{"close --help", 0, usage},
	} {
		code, stdout, stderr := runMain(append([]string{"dashboard"}, strings.Fields(c.args)...)...)
		if code != c.code || stdout != "" {
			t.Errorf("%q: %d, %q", c.args, code, stdout)
		}
		if c.stderr != "" {
			check(t, c.args, stderr, c.stderr)
		}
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
		{"--sidecar side:1 --for block:2", `dashboard_open {"block_id":"side:1","for":"block:2"}`},
		{"close --block dash:1", `dashboard_close {"block_id":"dash:1"}`},
	} {
		code, stdout, stderr := runMain(append([]string{"dashboard"}, strings.Fields(c.args)...)...)
		if code != 0 || stdout != "" || stderr != "" {
			t.Errorf("%q: %d, %q, %q", c.args, code, stdout, stderr)
		}
		stub.want(t, c.args, c.call)
	}
}

func TestDashboardRefused(t *testing.T) {
	testenv.Isolate(t)
	newTalkStub(t, func(int, string) (any, *wire.Error, bool) {
		return nil, &wire.Error{Code: wire.CodeFailed, Message: "dash:1 isn't a RaptorPack Dashboard"}, false
	})
	code, _, stderr := runMain("dashboard", "close", "--block", "dash:1")
	if code != 1 || stderr != "raptorpack dashboard: dash:1 isn't a RaptorPack Dashboard\n" {
		t.Errorf("a refusal: %d, %q", code, stderr)
	}
}

// The sidecar's CHAT link and the Dashboard's own keys never start a daemon, and
// fail at once without one, since their block can't draw while they wait.
func TestDashboardFromABlockWithoutADaemon(t *testing.T) {
	testenv.Isolate(t)
	starts := sidecarStub(t, func() { t.Error("started") })
	for _, args := range [][]string{{"--sidecar", "side:1", "--for", "block:2"}, {"close", "--block", "dash:1"}} {
		began := time.Now()
		code, _, stderr := runMain(append([]string{"dashboard"}, args...)...)
		if took := time.Since(began); took > 200*time.Millisecond {
			t.Errorf("%q took %s", args, took)
		}
		if code != 1 || stderr != "raptorpack dashboard: the RaptorPack daemon isn't running\n" {
			t.Errorf("%q: %d, %q", args, code, stderr)
		}
	}
	if *starts != 0 {
		t.Errorf("%d starts", *starts)
	}
}
