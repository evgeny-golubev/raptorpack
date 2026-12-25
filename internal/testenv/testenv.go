// Package testenv keeps tests away from the real Rex, home folder and agents.
package testenv

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// Main runs the tests so that one that forgets Isolate finds no home folder, Rex,
// program, shell or web server of the user's.
func Main(m *testing.M) {
	var err error
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); isCleared(name) {
			err = errors.Join(err, os.Unsetenv(name))
		}
	}
	for _, name := range []string{"RAPTORPACK_HOME", "NO_PROXY", "no_proxy"} {
		err = errors.Join(err, os.Unsetenv(name))
	}
	const nothing = "http://127.0.0.1:1" // nothing listens there
	for name, value := range map[string]string{
		"HOME": "/nonexistent", "PATH": "/nonexistent", "SHELL": "/nonexistent/shell", "HTTP_PROXY": nothing, "HTTPS_PROXY": nothing,
	} {
		err = errors.Join(err, os.Setenv(name, value))
	}
	if err == nil {
		stubs, err = os.MkdirTemp("/tmp", "raptorpack-stubs-")
	}
	if err != nil {
		panic(err)
	}
	code := m.Run()
	if err := os.RemoveAll(stubs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = max(code, 1)
	}
	os.Exit(code)
}

var stubs string // the scripts of Stub, until Main ends

// Stub puts a script at path, in the place of what is there. The tests that Main runs
// share one copy of each text behind links, since macOS takes about 70 ms to start a
// script for the first time. That copy is read-only, so that no test can write through
// its link.
func Stub(t *testing.T, path, script string) {
	t.Helper()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if stubs == "" {
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return
	}
	shared := filepath.Join(stubs, fmt.Sprintf("%x", sha256.Sum256([]byte(script))))
	if _, err := os.Stat(shared); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(shared, []byte(script), 0o500); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(shared, path); err != nil {
		t.Fatal(err)
	}
}

func isCleared(name string) bool {
	return slices.ContainsFunc(cleared, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

// Isolate gives the test an empty HOME, RAPTORPACK_HOME and PATH, and clears
// the variables of Rex, the agents and git. PATH is one folder, for the test's stubs.
// SHELL is a stub that prints that PATH, as a login shell would read the user's profile.
// The tasks commands use the fake provider, kept in RAPTORPACK_TASKS_FAKE.
func Isolate(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); isCleared(name) {
			unset(t, name)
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
	t.Setenv("RAPTORPACK_TASKS_FAKE", filepath.Join(own, "tasks-fake.json")) // missing until a test writes it
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	shell := filepath.Join(t.TempDir(), "shell")
	Stub(t, shell, "#!/bin/sh\necho \"$PATH\"\n")
	t.Setenv("SHELL", shell)
}

// Home is Isolate for a normal install: without RAPTORPACK_HOME, and with a HOME
// that is short enough for the sockets below it.
func Home(t *testing.T) {
	t.Helper()
	Isolate(t)
	home := filepath.Join(os.Getenv("RAPTORPACK_HOME"), "home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	unset(t, "RAPTORPACK_HOME")
	if err := checkHome(os.Getenv("HOME")); err != nil {
		t.Fatal(err)
	}
}

func checkHome(home string) error {
	if !strings.HasPrefix(filepath.Clean(home), "/tmp/raptorpack-") {
		return fmt.Errorf("HOME is %q, not a test's folder", home)
	}
	return nil
}

var git, gitErr = exec.LookPath("git") // before Isolate takes PATH away

// Git puts the real git on the PATH that Isolate made, without the user's settings.
// The test is skipped when git isn't installed.
func Git(t *testing.T) {
	t.Helper()
	if gitErr != nil {
		t.Skip("git isn't installed")
	}
	for name, value := range map[string]string{
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.DevNull,
		"GIT_AUTHOR_NAME": "a", "GIT_AUTHOR_EMAIL": "a@example.com",
		"GIT_COMMITTER_NAME": "a", "GIT_COMMITTER_EMAIL": "a@example.com",
	} {
		t.Setenv(name, value)
	}
	if err := os.Symlink(git, filepath.Join(os.Getenv("PATH"), "git")); err != nil {
		t.Fatal(err)
	}
}

func unset(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "") // so the old value comes back after the test
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

// Guides returns the paragraphs of the README and the guides of the repository at repo,
// by path.
func Guides(t *testing.T, repo string) map[string][]string {
	t.Helper()
	guides := map[string][]string{}
	for _, pattern := range []string{"README.md", "docs/raptorpack/*.md", "agents/README.md", "plugins/*/README.md"} {
		files, err := filepath.Glob(filepath.Join(repo, pattern))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v, %v", pattern, files, err)
		}
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			guides[file] = strings.Split(string(data), "\n\n")
		}
	}
	return guides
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
