package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/setup"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestDoctor(t *testing.T) {
	testenv.Isolate(t)
	doctor := func(code int, stdin string, args ...string) (string, *strings.Reader) {
		t.Helper()
		in := strings.NewReader(stdin)
		var stdout, stderr strings.Builder
		if got := Main(append([]string{"doctor"}, args...), in, &stdout, &stderr); got != code {
			t.Errorf("%v: exit code %d, want %d: %s%s", args, got, code, stdout.String(), stderr.String())
		}
		return stdout.String(), in
	}
	contains := func(out string, parts ...string) {
		t.Helper()
		for _, want := range parts {
			if !strings.Contains(out, want) {
				t.Errorf("%q is missing in:\n%s", want, out)
			}
		}
	}

	t.Setenv("REX_SERVER", "unix:///tmp/raptorpack-none/rex.sock")
	out, _ := doctor(1, "")
	contains(out, "Daemon      not running\n", "Rex         not connected\n", "\nProblem: Rex can't be reached", "\n    Fix: Open Rex")
	out, _ = doctor(1, "", "--json")
	var report setup.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Problems) != 1 || len(report.Items) == 0 {
		t.Errorf("%v in %s", err, out)
	}

	t.Setenv("REX_SERVER", "unix://"+rextest.New(t).Socket)
	out, in := doctor(0, "\n")
	contains(out, "Rex         0.0.0-fake connected, API revision 37\n", "Claude Code hooks   not installed  claude isn't installed\n", "Nothing is broken.\n")
	if in.Len() != 1 || strings.Contains(out, "Enter") {
		t.Error("it waits without --wait")
	}
	out, in = doctor(0, "\n", "--wait")
	if in.Len() != 0 || !strings.HasSuffix(out, "Press Enter to close") {
		t.Errorf("--wait left %d bytes: %s", in.Len(), out)
	}
	doctor(2, "", "more")
}
