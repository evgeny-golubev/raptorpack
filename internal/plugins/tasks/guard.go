package tasks

import (
	"fmt"
	"testing"
)

// realInTest refuses inside a Go test binary, so a test that forgets a stub
// fails instead of reaching Google, the Keychain, Reminders or the browser.
func realInTest(what string) error {
	if testing.Testing() {
		return fmt.Errorf("%s would reach the real service in a test; set its stub", what)
	}
	return nil
}
