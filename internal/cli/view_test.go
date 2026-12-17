package cli

import (
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestViewArguments(t *testing.T) {
	testenv.Isolate(t)
	const (
		view, diff = "Usage: raptorpack view <file> [line]", "Usage: raptorpack diff staged|"
		runs       = "this needs a terminal"
	)
	for _, c := range []struct {
		args string // with | between them
		code int
		want string
	}{
		{"view", 2, view}, {"view|", 2, view}, {"view|a|1|b", 2, view}, {"view|a|0", 2, view}, {"view|a|x", 2, view},
		{"view|a", 1, runs}, {"view|a|7", 1, runs}, {"view|-a", 1, runs}, {"view|--install-leaf", 1, runs},
		{"diff", 2, diff}, {"diff|nope|a", 2, diff}, {"diff|base|a", 2, diff},
		{"diff|head|a", 1, runs}, {"diff|staged|-a", 1, runs}, {"diff|base|a|main", 1, runs}, {"diff|patch|/a", 1, runs},
	} {
		var out, failed strings.Builder
		if code := Main(strings.Split(c.args, "|"), strings.NewReader(""), &out, &failed); code != c.code {
			t.Errorf("%s: exit code %d, want %d", c.args, code, c.code)
		}
		check(t, "stdout", out.String(), "")
		check(t, "stderr", failed.String(), c.want)
	}
}
