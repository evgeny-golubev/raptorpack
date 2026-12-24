package cli

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// TestMain keeps a test that forgets testenv away from the real home folder and Rex.
func TestMain(m *testing.M) {
	if os.Getenv("TALK_TEST_AGENT") != "" { // started by newTalkAgent, with its test's variables
		os.Exit(m.Run())
	}
	err := errors.Join(os.Setenv("HOME", "/nonexistent"), os.Unsetenv("RAPTORPACK_HOME"))
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "REX_") {
			err = errors.Join(err, os.Unsetenv(name))
		}
	}
	if err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
