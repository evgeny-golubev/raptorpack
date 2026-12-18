package tasks

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// fakeKeychain is a stub security. It logs each call's arguments, keeps what
// it gets on standard input, and answers reads from one file per account.
type fakeKeychain struct {
	t   *testing.T
	dir string
}

func stubSecurity(t *testing.T) *fakeKeychain {
	t.Helper()
	testenv.Isolate(t)
	dir := t.TempDir()
	// PATH has only the test's own folder, so the stub names cat by its path.
	script := fmt.Sprintf(`#!/bin/sh
d='%s'
{ printf '%%s\0' "$@"; printf '\n'; } >> "$d/calls"
if [ "$1" = find-generic-password ]; then
	[ -f "$d/item-$5" ] || exit 44
	exec /bin/cat "$d/item-$5"
fi
/bin/cat >> "$d/stdin"
if [ -f "$d/fail" ]; then
	/bin/cat "$d/stdin" >&2
	exit 1
fi
`, dir)
	path := filepath.Join(dir, "security")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old := security
	security = path
	t.Cleanup(func() { security = old })
	return &fakeKeychain{t, dir}
}

func (k *fakeKeychain) write(name, text string) {
	k.t.Helper()
	if err := os.WriteFile(filepath.Join(k.dir, name), []byte(text), 0o600); err != nil {
		k.t.Fatal(err)
	}
}

func (k *fakeKeychain) store(account, value string) { k.write("item-"+account, value) }

// fail makes every write fail, with what it got on standard error.
func (k *fakeKeychain) fail() { k.write("fail", "") }

func (k *fakeKeychain) read(name string) string {
	k.t.Helper()
	text, err := os.ReadFile(filepath.Join(k.dir, name))
	if err != nil && !os.IsNotExist(err) {
		k.t.Fatal(err)
	}
	return string(text)
}

// calls gives the arguments of each call.
func (k *fakeKeychain) calls() [][]string {
	var calls [][]string
	for line := range strings.Lines(k.read("calls")) {
		calls = append(calls, strings.Split(strings.TrimSuffix(line, "\x00\n"), "\x00"))
	}
	return calls
}

// input is what the writes got on standard input.
func (k *fakeKeychain) input() string { return k.read("stdin") }

func addLine(account, escaped string) string {
	return "add-generic-password -U -s google-tasks-client -a " + account + ` -w "` + escaped + "\"\n"
}

func TestKeychainWrite(t *testing.T) {
	k := stubSecurity(t)
	if err := keychainWrite(t.Context(), keychainRefreshToken, `a"b\c 'd' $e -a x; delete-keychain`); err != nil {
		t.Fatal(err)
	}
	if got, want := k.input(), addLine("refresh_token", `a\"b\\c 'd' $e -a x; delete-keychain`); got != want {
		t.Errorf("standard input %q, want %q", got, want)
	}
	if got := k.calls(); !reflect.DeepEqual(got, [][]string{{"-i"}}) {
		t.Errorf("arguments %q", got)
	}
}

func TestKeychainWriteRefuses(t *testing.T) {
	fixed := len(addLine("refresh_token", ""))
	for name, value := range map[string]string{
		"line feed":       "secret\n-a x",
		"carriage return": "secret\r-a x",
		"too long":        "secret" + strings.Repeat("x", 4001-fixed-6),
		"quotes count":    "secret" + strings.Repeat(`"`, (4000-fixed)/2),
	} {
		t.Run(name, func(t *testing.T) {
			k := stubSecurity(t)
			err := keychainWrite(t.Context(), keychainRefreshToken, value)
			if err == nil {
				t.Fatal("the value was stored")
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("the error %q holds the value", err)
			}
			if calls := k.calls(); calls != nil {
				t.Errorf("security ran: %q", calls)
			}
		})
	}
}

func TestKeychainWriteLongest(t *testing.T) {
	k := stubSecurity(t)
	value := strings.Repeat("x", 4000-len(addLine("refresh_token", "")))
	if err := keychainWrite(t.Context(), keychainRefreshToken, value); err != nil {
		t.Fatal(err)
	}
	if got := len(k.input()); got != 4000 {
		t.Errorf("a line of %d bytes", got)
	}
}

func TestKeychainWriteFails(t *testing.T) {
	k := stubSecurity(t)
	k.fail()
	err := keychainWrite(t.Context(), keychainRefreshToken, "s3cret")
	if err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("the error %q holds the value", err)
	}
}

func TestKeychainRead(t *testing.T) {
	k := stubSecurity(t)
	k.store("client", "value with spaces \n")
	if got := keychainRead(t.Context(), keychainClient); got != "value with spaces" {
		t.Errorf("read %q", got)
	}
	if got := keychainRead(t.Context(), keychainRefreshToken); got != "" {
		t.Errorf("a missing entry read as %q", got)
	}
	want := [][]string{
		{"find-generic-password", "-s", "google-tasks-client", "-a", "client", "-w"},
		{"find-generic-password", "-s", "google-tasks-client", "-a", "refresh_token", "-w"},
	}
	if got := k.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("arguments %q", got)
	}
}
