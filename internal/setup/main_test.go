package setup

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// TestMain keeps a test that forgets testenv away from the real home folder, Rex and GitHub.
func TestMain(m *testing.M) {
	err := errors.Join(os.Setenv("HOME", "/nonexistent"), os.Unsetenv("RAPTORPACK_HOME"))
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "REX_") {
			err = errors.Join(err, os.Unsetenv(name))
		}
	}
	if err != nil {
		panic(err)
	}
	releases = "http://127.0.0.1:1" // nothing listens there
	os.Exit(m.Run())
}
