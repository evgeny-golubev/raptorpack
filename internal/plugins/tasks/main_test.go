package tasks

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points the fake provider at a missing file, so a test that builds
// a provider without its own stub gets the fake's "not set up".
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "raptorpack-tasks-")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("RAPTORPACK_TASKS_FAKE", filepath.Join(dir, "tasks-fake.json")); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
