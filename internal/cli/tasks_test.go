package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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

// stubTasksBinary makes the detached runs a script that notes its args, and
// "lock" when it has fd 3. got waits for n notes.
func stubTasksBinary(t *testing.T) (got func(n int) []string) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	stub := filepath.Join(dir, "raptorpack")
	script := "#!/bin/sh\nlock=\nif [ -e /dev/fd/3 ]; then lock=' lock'; fi\necho \"$*$lock\" >>" + ran + "\n"
	if err := os.WriteFile(stub, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	saved := tasksBinary
	t.Cleanup(func() { tasksBinary = saved })
	tasksBinary = func() (string, error) { return stub, nil }
	return func(n int) []string {
		var lines []string
		for range 100 {
			data, _ := os.ReadFile(ran)
			if lines = strings.Fields(strings.ReplaceAll(string(data), " ", "_")); len(lines) >= n {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		slices.Sort(lines)
		return lines
	}
}

func TestTasksLoginDetach(t *testing.T) {
	testenv.Isolate(t)
	got := stubTasksBinary(t)
	code, stdout, stderr := runMain("tasks", "--reminders", "login", "--detach")
	if code != 0 || !strings.Contains(stdout, `"provider":"reminders"`) || !strings.Contains(stdout, `"loading":true`) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	// No view is saved yet, so a refresh runs too.
	if lines := got(2); !slices.Equal(lines, []string{"tasks_--reminders_list_lock", "tasks_--reminders_login"}) {
		t.Errorf("the detached runs got %q", lines)
	}
	if code, _, _ := runMain("tasks", "login", "--detach", "x"); code != 2 {
		t.Errorf("extra args: exit %d", code)
	}
}

func TestTasksListCached(t *testing.T) {
	testenv.Isolate(t)
	got := stubTasksBinary(t)
	fake := `{"lists":[{"id":"L","title":"My Tasks","tasks":[{"id":"t1","title":"Buy milk","status":"needsAction"}]}]}`
	if err := os.WriteFile(os.Getenv("RAPTORPACK_TASKS_FAKE"), []byte(fake), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runMain("tasks", "list", "--cached")
	if code != 0 || !strings.Contains(stdout, `"loading":true`) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if lines := got(1); !slices.Equal(lines, []string{"tasks_list_lock"}) {
		t.Errorf("the refresh got %q", lines)
	}
	code, listed, _ := runMain("tasks", "list")
	if code != 0 {
		t.Fatalf("list: exit %d", code)
	}
	code, stdout, _ = runMain("tasks", "list", "--cached")
	if code != 0 || stdout != listed {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
	if code, _, _ := runMain("tasks", "list", "--cached", "--refresh"); code != 0 {
		t.Errorf("--refresh: exit %d", code)
	}
	if lines := got(2); len(lines) != 2 {
		t.Errorf("--refresh started no refresh: %q", lines)
	}
	if code, _, _ := runMain("tasks", "list", "--refresh"); code != 2 {
		t.Errorf("--refresh alone: exit %d", code)
	}
}

func TestTasksAddAndDoneRefresh(t *testing.T) {
	testenv.Isolate(t)
	got := stubTasksBinary(t)
	fake := `{"lists":[{"id":"L","title":"My Tasks","tasks":[{"id":"t1","title":"Buy milk","status":"needsAction"}]}]}`
	if err := os.WriteFile(os.Getenv("RAPTORPACK_TASKS_FAKE"), []byte(fake), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runMain("tasks", "add", "Call the bank"); code != 0 {
		t.Fatalf("add: exit %d, %s", code, stderr)
	}
	if lines := got(1); !slices.Equal(lines, []string{"tasks_list_lock"}) {
		t.Errorf("add started %q", lines)
	}
	if code, _, stderr := runMain("tasks", "--reminders", "done", "--list", "L", "t1"); code != 0 {
		t.Fatalf("done: exit %d, %s", code, stderr)
	}
	if lines := got(2); !slices.Equal(lines, []string{"tasks_--reminders_list_lock", "tasks_list_lock"}) {
		t.Errorf("done started %q", lines)
	}
}
