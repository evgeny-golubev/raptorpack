// Package testenv keeps tests away from the real Rex, home folder and agents.
package testenv

import (
	"os"
	"strings"
	"testing"
)

var cleared = []string{
	"REX_", "XDG_",
	"CLAUDE", "CODEX_", "PI_", "OPENCODE", "CURSOR_", "GEMINI_", "ANTIGRAVITY_", "AI_AGENT",
	"OSC7577_TOKEN",
}

// Isolate gives the test an empty HOME, RAPTORPACK_HOME and PATH, and clears
// the variables of Rex and the agents. PATH is one folder, for the test's stubs.
func Isolate(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		for _, prefix := range cleared {
			if strings.HasPrefix(name, prefix) {
				unset(t, name)
				break
			}
		}
	}

	// A Unix socket path is limited to 104 bytes, and t.TempDir is too long.
	own, err := os.MkdirTemp("/tmp", "raptorpack-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(own); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("RAPTORPACK_HOME", own)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
}

func unset(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "") // so the old value comes back after the test
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}
