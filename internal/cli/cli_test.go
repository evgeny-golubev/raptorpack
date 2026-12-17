package cli

import (
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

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
			var stdout, stderr strings.Builder
			code := Main(tt.args, strings.NewReader(""), &stdout, &stderr)
			if code != tt.code {
				t.Errorf("exit code %d, want %d", code, tt.code)
			}
			check(t, "stdout", stdout.String(), tt.stdout)
			check(t, "stderr", stderr.String(), tt.stderr)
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
	var stdout, stderr strings.Builder
	Main([]string{"help"}, strings.NewReader(""), &stdout, &stderr)
	seen := map[string]bool{}
	for _, c := range commands() {
		if seen[c.name] {
			t.Errorf("%s is in the table twice", c.name)
		}
		seen[c.name] = true
		if !strings.Contains(stdout.String(), "  "+c.name+" ") {
			t.Errorf("help doesn't list %s", c.name)
		}
	}
}
