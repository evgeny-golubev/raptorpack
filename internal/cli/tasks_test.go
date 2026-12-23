package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

func TestTasksListsTheFake(t *testing.T) {
	testenv.Isolate(t)
	fake := `{"lists":[{"id":"L","title":"My Tasks","tasks":[{"id":"t1","title":"Buy milk","status":"needsAction"}]}]}`
	if err := os.WriteFile(os.Getenv("RAPTORPACK_TASKS_FAKE"), []byte(fake), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runMain("tasks", "list")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	var view struct {
		Provider string
		Problem  string
	}
	if err := json.Unmarshal([]byte(stdout), &view); err != nil || view.Provider != "google" || view.Problem != "" {
		t.Errorf("stdout %q: %v", stdout, err)
	}
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.PluginData("tasks"), "tasks_state.json")); err != nil {
		t.Errorf("no state file: %v", err)
	}
}

func TestTasksNotSetUpAndUsage(t *testing.T) {
	testenv.Isolate(t)
	code, stdout, _ := runMain("tasks", "--reminders", "list")
	if code != 0 || !strings.Contains(stdout, `"problem":"not_set_up"`) || !strings.Contains(stdout, `"provider":"reminders"`) {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
	if code, _, stderr := runMain("tasks"); code != 2 || !strings.Contains(stderr, "usage: raptorpack tasks") {
		t.Errorf("no verb: exit %d, stderr %q", code, stderr)
	}
}

func TestTasksLoginDetach(t *testing.T) {
	testenv.Isolate(t)
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	stub := filepath.Join(dir, "raptorpack")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho \"$*\" >"+ran+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	saved := tasksBinary
	t.Cleanup(func() { tasksBinary = saved })
	tasksBinary = func() (string, error) { return stub, nil }

	code, stdout, stderr := runMain("tasks", "--reminders", "login", "--detach")
	if code != 0 || !strings.Contains(stdout, `"provider":"reminders"`) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	var got []byte
	for range 100 {
		if got, _ = os.ReadFile(ran); len(got) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if string(got) != "tasks --reminders login\n" {
		t.Errorf("the detached run got %q", got)
	}
	if code, _, _ := runMain("tasks", "login", "--detach", "x"); code != 2 {
		t.Errorf("extra args: exit %d", code)
	}
}
