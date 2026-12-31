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

func TestHookStaysSilent(t *testing.T) {
	testenv.Isolate(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range []string{"", "b"} {
		t.Setenv("REX_BLOCK", block)
		for _, args := range []string{
			"", "--help", "claude", "claude post-tool", "claude question", "codex stop", "agy stop", "pi", "opencode done x", "grok stop", "nope",
		} {
			var stdout, stderr strings.Builder
			code := Main(append([]string{"hook"}, strings.Fields(args)...), strings.NewReader(`{"a":1}`), &stdout, &stderr)
			if code != 0 || stdout.Len()+stderr.Len() > 0 {
				t.Errorf("hook %s in pane %q: %d, %q, %q", args, block, code, stdout.String(), stderr.String())
			}
		}
	}
	if _, err := os.Stat(p.State); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a hook made a state folder: %v", err)
	}

	in := strings.NewReader(strings.Repeat(" ", 1<<20) + "{}")
	Main([]string{"hook", "claude", "post-tool"}, in, &strings.Builder{}, &strings.Builder{})
	if in.Len() > 0 {
		t.Errorf("%d bytes of the input are left", in.Len())
	}
}
