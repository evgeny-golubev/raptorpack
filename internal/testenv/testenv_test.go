package testenv

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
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

func TestIsolateReplacesTheShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")
	Isolate(t)
	shell := os.Getenv("SHELL")
	if shell == "/bin/zsh" {
		t.Fatal("SHELL is still the real one")
	}
	out, err := exec.Command(shell, "-l", "-c", "exit 1").Output()
	if err != nil || string(out) != os.Getenv("PATH")+"\n" {
		t.Errorf("the stub printed %q, %v", out, err)
	}
}

func TestHome(t *testing.T) {
	for _, name := range []string{"RAPTORPACK_HOME", "REX_SERVER", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(name, "/real")
	}
	Home(t)
	for _, name := range []string{"RAPTORPACK_HOME", "REX_SERVER", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR"} {
		if value, set := os.LookupEnv(name); set {
			t.Errorf("%s is still %q", name, value)
		}
	}
	p, err := paths.New()
	if err != nil || p.Moved() || p.Home != os.Getenv("HOME") {
		t.Errorf("paths %+v, %v", p, err)
	}
	socket, err := rex.Endpoint(os.Getenv, p.Home)
	if err != nil || !strings.HasPrefix(socket, p.Home+"/") || len(socket) >= 104 {
		t.Errorf("Rex's socket is %q, %v", socket, err)
	}
}

func TestCheckHome(t *testing.T) {
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{account.HomeDir, "", "/tmp", "/tmp/raptorpack-1/../../" + account.HomeDir} {
		if checkHome(home) == nil {
			t.Errorf("%q is allowed", home)
		}
	}
	if err := checkHome("/tmp/raptorpack-1/home"); err != nil {
		t.Error(err)
	}
}

func TestStub(t *testing.T) {
	stubs = t.TempDir()
	t.Cleanup(func() { stubs = "" })
	one, two := filepath.Join(t.TempDir(), "claude"), filepath.Join(t.TempDir(), "claude")
	prints := func(path, want string) {
		t.Helper()
		if out, err := exec.Command(path).Output(); err != nil || string(out) != want+"\n" {
			t.Errorf("%s printed %q, %v, want %q", path, out, err, want)
		}
	}
	Stub(t, one, "#!/bin/sh\necho a\n")
	Stub(t, two, "#!/bin/sh\necho a\n")
	if err := os.WriteFile(one, []byte("#!/bin/sh\necho b\n"), 0o700); err == nil {
		t.Error("a test can change the shared copy")
	}
	Stub(t, one, "#!/bin/sh\necho b\n")
	prints(one, "b")
	prints(two, "a")
}
