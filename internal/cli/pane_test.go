package cli

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestPaneErrors(t *testing.T) {
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()

	const usage, terminal = "Usage: raptorpack pane session\n", "raptorpack pane: this needs a terminal\n"
	for _, c := range []struct {
		name, block string
		args        []string
		code        int
		stderr      string
	}{
		{"no kind", "b", nil, 2, usage},
		{"unknown kind", "b", []string{"nope"}, 2, usage},
		{"too many", "b", []string{"session", "more"}, 2, usage},
		{"no block", "", []string{"session"}, 1, "raptorpack pane: $REX_BLOCK isn't set, run this in a Rex pane\n"},
		{"no terminal", "b", []string{"session"}, 1, terminal},
	} {
		t.Setenv("REX_BLOCK", c.block)
		var stdout, stderr strings.Builder
		code := Main(append([]string{"pane"}, c.args...), null, &stdout, &stderr)
		if code != c.code || stdout.String() != "" || stderr.String() != c.stderr {
			t.Errorf("%s: %d, %q, %q", c.name, code, stdout.String(), stderr.String())
		}
	}
	if err := drawSession(null, null); err == nil || err.Error() != "this needs a terminal" {
		t.Errorf("with %s: %v", os.DevNull, err)
	}
	if _, err := os.Stat(p.State); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a pane that can't run started a daemon: %v", err)
	}
}
