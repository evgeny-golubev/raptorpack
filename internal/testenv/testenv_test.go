package testenv

import (
	"os"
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
}
