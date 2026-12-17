// Package testenv keeps tests away from the real Rex, home folder and agents.
package testenv

import (
	"os"
	"strings"
	"testing"
	"time"
)

var cleared = []string{
	"REX_", "XDG_",
	"CLAUDE", "CODEX_", "PI_", "OPENCODE", "CURSOR_", "GEMINI_", "ANTIGRAVITY_", "AI_AGENT",
	"OSC7577_TOKEN",
	"GIT_", // a git hook sets some, which lead to the repository of this code
}

// Isolate gives the test an empty HOME, RAPTORPACK_HOME and PATH, and clears
// the variables of Rex, the agents and git. PATH is one folder, for the test's stubs.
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

// Eventually waits until ok, for up to 10 seconds. Call it from the test's own
// goroutine.
func Eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not in time: %s", what)
		}
	}
}
