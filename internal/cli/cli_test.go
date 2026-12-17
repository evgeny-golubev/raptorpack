package cli

import (
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func runMain(args ...string) (code int, stdout, stderr string) {
	var out, failed strings.Builder
	code = Main(args, strings.NewReader(""), &out, &failed)
	return code, out.String(), failed.String()
}

func TestMainCommands(t *testing.T) {
	testenv.Isolate(t)
	tests := []struct {
		name           string
		args           []string
		code           int
		stdout, stderr string
	}{
		{"no command", nil, 0, "Usage: raptorpack", ""},
		{"help", []string{"help"}, 0, "Usage: raptorpack", ""},
		{"help flag", []string{"--help"}, 0, "Usage: raptorpack", ""},
		{"version", []string{"version"}, 0, "raptorpack " + version + "\n", ""},
		{"unknown", []string{"nope"}, 2, "", `unknown command "nope"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runMain(tt.args...)
			if code != tt.code {
				t.Errorf("exit code %d, want %d", code, tt.code)
			}
			check(t, "stdout", stdout, tt.stdout)
			check(t, "stderr", stderr, tt.stderr)
		})
	}
}

func check(t *testing.T, name, got, want string) {
	t.Helper()
	if want == "" && got != "" || !strings.Contains(got, want) {
		t.Errorf("%s is %q, want %q", name, got, want)
	}
}

func TestHelpListsEveryCommand(t *testing.T) {
	testenv.Isolate(t)
	_, stdout, _ := runMain("help")
	seen := map[string]bool{}
	for _, c := range commands() {
		if seen[c.name] {
			t.Errorf("%s is in the table twice", c.name)
		}
		seen[c.name] = true
		if !strings.Contains(stdout, "  "+c.name+" ") {
			t.Errorf("help doesn't list %s", c.name)
		}
	}
}
