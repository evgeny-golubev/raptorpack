package testenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsolate(t *testing.T) {
	for _, name := range []string{"GIT_DIR", "GIT_INDEX_FILE", "REX_SERVER", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(name, "/real")
	}
	Isolate(t)
	for _, name := range []string{"GIT_DIR", "GIT_INDEX_FILE", "REX_SERVER", "CLAUDE_CONFIG_DIR"} {
		if value, set := os.LookupEnv(name); set {
			t.Errorf("%s is still %q", name, value)
		}
	}
	fake := os.Getenv("RAPTORPACK_TASKS_FAKE")
	if filepath.Dir(fake) != os.Getenv("RAPTORPACK_HOME") {
		t.Errorf("RAPTORPACK_TASKS_FAKE is %q, outside the test's folder", fake)
	}
	if _, err := os.Stat(fake); !os.IsNotExist(err) {
		t.Errorf("RAPTORPACK_TASKS_FAKE exists: %v", err)
	}
}
