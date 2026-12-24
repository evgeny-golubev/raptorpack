package setup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func shellStub(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shell")
	editPut(t, path, "#!/bin/sh\n"+script+"\n", 0o700)
	return path
}

func TestLoginPath(t *testing.T) {
	h := newItemHome(t)
	if got, known := NewEnv(h.Paths, rexBinary).LoginPath(); !known || got != os.Getenv("PATH") {
		t.Errorf("login PATH %q, %v", got, known)
	}
}

func TestLoginPathIsReadOnce(t *testing.T) {
	h := newItemHome(t)
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("SHELL", shellStub(t, `echo "$*" >> '`+calls+`'; echo /a:/b`))
	env := NewEnv(h.Paths, rexBinary)
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Errorf("the shell ran before it was needed: %v", err)
	}
	for range 2 {
		if got, known := env.LoginPath(); !known || got != "/a:/b" {
			t.Errorf("login PATH %q, %v", got, known)
		}
	}
	editWant(t, calls, "-l -c /usr/bin/printenv PATH\n", 0o644)
}

func TestLoginPathUnknown(t *testing.T) {
	newItemHome(t)
	for name, shell := range map[string]string{
		"no shell":      "",
		"missing shell": "/nonexistent/shell",
		"other lines":   shellStub(t, "echo /welcome; echo /a:/b"),
		"no output":     shellStub(t, ""),
		"no path":       shellStub(t, "echo welcome"),
		"fails":         shellStub(t, "echo /a:/b; exit 1"),
	} {
		t.Run(name, func(t *testing.T) {
			if got, known := loginPath(shell, loginPathLimit); known || got != "" {
				t.Errorf("login PATH %q, %v", got, known)
			}
		})
	}
}

func TestLoginPathLimit(t *testing.T) {
	newItemHome(t)
	for name, script := range map[string]string{
		"the shell hangs":            "echo /a:/b; exec /bin/sleep 20",
		"a program holds its output": "/bin/sleep 20 & echo /a:/b",
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			if got, known := loginPath(shellStub(t, script), 200*time.Millisecond); known || got != "" {
				t.Errorf("login PATH %q, %v", got, known)
			}
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("it took %v", took)
			}
		})
	}
}
