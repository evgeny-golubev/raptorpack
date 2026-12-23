package tasks

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

// Every call gets a canceled context and, where it can, input it refuses, so
// even a broken guard starts no process and sends no request.
func TestRealServicesRefuseInTests(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	missing := filepath.Join(t.TempDir(), "missing")
	calls := map[string]func() error{
		"the Keychain": func() error {
			if got := keychainRead(canceled, keychainClient); got != "" {
				t.Errorf("keychainRead = %q", got)
			}
			return keychainWrite(canceled, keychainClient, "a\nb")
		},
		"Reminders": func() error {
			_, err := runReminders(canceled, remindersLimit, "lists")
			return err
		},
		"the Google Tasks API": func() error {
			return googleCall(canceled, "token", "GET", "/users/@me/lists", nil, nil, nil)
		},
		"Google's token endpoint": func() error {
			_, _, err := postToken(canceled, url.Values{})
			return err
		},
		"Google's sign-in page": func() error { return googleLogin(canceled) },
		"the browser":           func() error { return openInBrowser(canceled, "https://example.invalid") },
	}
	stubs := func() {
		security, osascript = missing, missing
		googleAPI, googleTokenURL, googleAuthURL = "http://127.0.0.1:1", "http://127.0.0.1:1", "http://127.0.0.1:1"
	}
	reals := func() {
		security, osascript = realSecurity, realOsascript
		googleAPI, googleTokenURL, googleAuthURL = realGoogleAPI, realGoogleTokenURL, realGoogleAuthURL
	}
	old := []string{security, osascript, googleAPI, googleTokenURL, googleAuthURL}
	t.Cleanup(func() {
		security, osascript, googleAPI, googleTokenURL, googleAuthURL = old[0], old[1], old[2], old[3], old[4]
	})

	for what, call := range calls {
		reals()
		if what == "Google's sign-in page" {
			security = missing // googleLogin reads the client first
		}
		want := what + " would reach the real service in a test; set its stub"
		if err := call(); err == nil || err.Error() != want {
			t.Errorf("%s with the real value: %v, want %q", what, err, want)
		}
		if what == "the browser" {
			continue // openInBrowser has no stub of its own; tests replace openBrowser
		}
		stubs()
		if err := call(); err != nil && strings.Contains(err.Error(), "real service") {
			t.Errorf("%s with a stub: %v", what, err)
		}
	}
	reals()
	if keychainGuard() == nil {
		t.Error("keychainGuard lets the real security run")
	}
}
