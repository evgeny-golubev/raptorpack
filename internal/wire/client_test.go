package wire

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func wantSandboxed(t *testing.T, what string, err, cause error) {
	t.Helper()
	if !errors.Is(err, ErrSandboxed) || !errors.Is(err, cause) || errors.Is(err, ErrNotRunning) {
		t.Errorf("%s: %v", what, err)
	} else if strings.Count(err.Error(), ErrSandboxed.Error()) != 1 {
		t.Errorf("%s: the message isn't there once: %v", what, err)
	}
}

// deny takes the rights on path away until the end of the test.
func deny(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root may do everything")
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

func TestExplainDenied(t *testing.T) {
	for _, cause := range []error{syscall.EPERM, syscall.EACCES} {
		wantSandboxed(t, cause.Error(), explainDenied(&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", cause)}), cause)
	}
	for _, other := range []error{nil, syscall.ECONNRESET} {
		if err := explainDenied(other); err != other {
			t.Errorf("%v became %v", other, err)
		}
	}
}

func TestDialDenied(t *testing.T) {
	testenv.Isolate(t)
	socket := serve(t, func(peer) {})
	deny(t, socket, 0)
	_, err := Dial(testContext(t), socket, Hello{})
	wantSandboxed(t, "Dial", err, syscall.EACCES)
}

func TestStartDenied(t *testing.T) {
	testenv.Isolate(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WIRE_TEST_STUB", "exit 3")
	home := os.Getenv("RAPTORPACK_HOME")
	deny(t, home, 0o500)
	wantSandboxed(t, "no writing in the folder", Start(testContext(t), bin, socketPath()), syscall.EACCES)
	wantSandboxed(t, "no making the folder", Start(testContext(t), bin, filepath.Join(home, "state", "d.sock")), syscall.EACCES)
}

// A daemon that something else is starting can't be reached either.
func TestStartBesideADeniedDaemon(t *testing.T) {
	testenv.Isolate(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	socket := serve(t, func(peer) {})
	deny(t, socket, 0)
	t.Setenv("WIRE_TEST_STUB", "exit 0")
	wantSandboxed(t, "Start", Start(testContext(t), bin, socket), syscall.EACCES)
}

func TestTryToListenLeavesNothing(t *testing.T) {
	testenv.Isolate(t)
	home := os.Getenv("RAPTORPACK_HOME")
	if err := tryToListen(home); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(home); err != nil || len(left) > 0 {
		t.Errorf("left %v, %v", left, err)
	}
}
