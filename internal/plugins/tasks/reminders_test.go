package tasks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// stubOsascript makes osascript a script that keeps its arguments and standard
// input, prints stdout and stderr, and exits with code. It gives a function for
// the arguments after "-l JavaScript -", which also checks the standard input.
func stubOsascript(t *testing.T, stdout, stderr string, code int) func() []string {
	t.Helper()
	testenv.Isolate(t)
	dir := t.TempDir()
	for name, text := range map[string]string{"stdout": stdout, "stderr": stderr} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// PATH has only the test's own folder, so the stub names cat by its path.
	script := fmt.Sprintf(`#!/bin/sh
d='%s'
printf '%%s\0' "$@" > "$d/args"
/bin/cat > "$d/stdin"
/bin/cat "$d/stdout"
/bin/cat "$d/stderr" >&2
exit %d
`, dir, code)
	path := filepath.Join(dir, "osascript")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old := osascript
	osascript = path
	t.Cleanup(func() { osascript = old })

	return func() []string {
		t.Helper()
		stdin, err := os.ReadFile(filepath.Join(dir, "stdin"))
		if err != nil {
			t.Fatal(err)
		}
		if string(stdin) != remindersScript {
			t.Error("the standard input isn't the embedded script")
		}
		raw, err := os.ReadFile(filepath.Join(dir, "args"))
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
		if len(args) < 3 || !reflect.DeepEqual(args[:3], []string{"-l", "JavaScript", "-"}) {
			t.Fatalf("arguments %q", args)
		}
		return args[3:]
	}
}

func ptr(s string) *string { return &s }

func TestRemindersTasks(t *testing.T) {
	answer := `[{"id":"L1","title":"Home","tasks":[
		{"id":"T1","title":"Water the plants","due":"2026-12-20","notes":"n","parent":null,"status":"needsAction","completed":null,"recurring":true,"priority":"A"},
		{"id":"T2","title":"Taxes","due":"","notes":"","parent":null,"status":"completed","completed":"2026-12-17","recurring":false,"priority":null}]},
		{"id":"L2","title":"Work","tasks":[]}]`
	args := stubOsascript(t, answer, "", 0)
	got, err := reminders{}.Tasks(t.Context(), "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if a := args(); !reflect.DeepEqual(a, []string{"tasks", "--completed-since", "2026-12-01"}) {
		t.Errorf("arguments %q", a)
	}
	want := []list{
		{ID: "L1", Title: "Home", Tasks: []task{
			{ID: "T1", Title: "Water the plants", Due: "2026-12-20", Notes: "n", Status: statusOpen, Recurring: true, Priority: "A"},
			{ID: "T2", Title: "Taxes", Status: statusCompleted, Completed: "2026-12-17"},
		}},
		{ID: "L2", Title: "Work", Tasks: []task{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}

	args = stubOsascript(t, "[]", "", 0)
	if _, err := (reminders{}).Tasks(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if a := args(); !reflect.DeepEqual(a, []string{"tasks"}) {
		t.Errorf("without a day: arguments %q", a)
	}
}

func TestRemindersCommands(t *testing.T) {
	r := reminders{}
	for _, c := range []struct {
		name, stdout string
		run          func(t *testing.T) (string, error)
		want         []string
		id           string
	}{
		{
			name: "add", stdout: `{"id":"new"}` + "\n",
			run: func(t *testing.T) (string, error) {
				return r.Add(t.Context(), "L1", task{Title: "Call Ann (20m)", Due: "2026-12-20", Notes: "n", Priority: "B"}, "T1")
			},
			want: []string{"add", "L1", "--due", "2026-12-20", "--notes", "n", "--previous", "T1", "--priority", "B", "Call Ann (20m)"},
			id:   "new",
		},
		{
			name: "add with only a title", stdout: `{"id":"new"}`,
			run: func(t *testing.T) (string, error) {
				return r.Add(t.Context(), "L1", task{Title: "Call Ann"}, "")
			},
			want: []string{"add", "L1", "Call Ann"},
			id:   "new",
		},
		{
			name: "update", stdout: "updated\n",
			run: func(t *testing.T) (string, error) {
				return "", r.Update(t.Context(), "L1", "T1", change{Title: ptr("Call Bob"), Due: ptr(""), Notes: ptr("n"), Status: ptr(statusCompleted), Priority: ptr("")})
			},
			want: []string{"update", "L1", "T1", "--title", "Call Bob", "--due", "", "--notes", "n", "--status", "completed", "--priority", "none"},
		},
		{
			name: "update one field", stdout: "updated\n",
			run: func(t *testing.T) (string, error) {
				return "", r.Update(t.Context(), "L1", "T1", change{Priority: ptr("A")})
			},
			want: []string{"update", "L1", "T1", "--priority", "A"},
		},
		{
			name: "move", stdout: `{"id":"copy"}`,
			run: func(t *testing.T) (string, error) {
				return r.Move(t.Context(), "L1", "T1", "L2")
			},
			want: []string{"move", "L1", "T1", "L2"},
			id:   "copy",
		},
		{
			name: "delete", stdout: "deleted\n",
			run: func(t *testing.T) (string, error) {
				return "", r.Delete(t.Context(), "L1", "T1")
			},
			want: []string{"delete", "L1", "T1"},
		},
		{
			name: "login", stdout: "signed in\n",
			run: func(t *testing.T) (string, error) {
				return "", r.Login(t.Context())
			},
			want: []string{"login"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := stubOsascript(t, c.stdout, "", 0)
			id, err := c.run(t)
			if err != nil {
				t.Fatal(err)
			}
			if id != c.id {
				t.Errorf("id %q, want %q", id, c.id)
			}
			if a := args(); !reflect.DeepEqual(a, c.want) {
				t.Errorf("arguments %q\nwant %q", a, c.want)
			}
		})
	}
}

func TestRemindersNoAccess(t *testing.T) {
	stubOsascript(t, `{"error":"auth_required"}`+"\n", "", 3)
	if _, err := (reminders{}).Tasks(t.Context(), ""); !errors.Is(err, ErrSignIn) {
		t.Errorf("tasks: %v", err)
	}
	if _, err := (reminders{}).Add(t.Context(), "L1", task{Title: "x"}, ""); !errors.Is(err, ErrSignIn) {
		t.Errorf("add: %v", err)
	}

	stubOsascript(t, "", "", 3)
	if err := (reminders{}).Delete(t.Context(), "L1", "T1"); !errors.Is(err, ErrSignIn) {
		t.Errorf("exit code 3 alone: %v", err)
	}
}

func TestRemindersFailures(t *testing.T) {
	stubOsascript(t, "not json", "", 0)
	if _, err := (reminders{}).Tasks(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "unreadable answer") {
		t.Errorf("broken list: %v", err)
	}

	for _, answer := range []string{"{}", "added", `{"id":""}`} {
		stubOsascript(t, answer, "", 0)
		if _, err := (reminders{}).Move(t.Context(), "L1", "T1", "L2"); err == nil {
			t.Errorf("no ID in %q: no error", answer)
		}
	}

	stubOsascript(t, "", "\nNo such list: L9\nmore\n", 1)
	_, err := reminders{}.Add(t.Context(), "L9", task{Title: "x"}, "")
	if err == nil || err.Error() != "No such list: L9" || !errors.As(err, new(refused)) {
		t.Errorf("the script's message: %v", err)
	}
	stubOsascript(t, "", "killed\n", 2)
	if _, err := (reminders{}).Add(t.Context(), "L1", task{Title: "x"}, ""); err == nil || err.Error() != "killed" || errors.As(err, new(refused)) {
		t.Errorf("another exit code: %v", err)
	}

	stubOsascript(t, "", "", 1)
	if err := (reminders{}).Delete(t.Context(), "L1", "T1"); err == nil || !strings.Contains(err.Error(), "exit status 1") {
		t.Errorf("no message: %v", err)
	}

	stubOsascript(t, "", "", 0)
	osascript = filepath.Join(t.TempDir(), "missing")
	if err := (reminders{}).Login(t.Context()); err == nil {
		t.Error("no osascript: no error")
	}
}

func TestRemindersTitleWithQuotes(t *testing.T) {
	title := `He said "hi" & 'bye' $(touch x) \n` + "`ls`\nline"
	args := stubOsascript(t, `{"id":"new"}`, "", 0)
	if _, err := (reminders{}).Add(t.Context(), "L1", task{Title: title}, ""); err != nil {
		t.Fatal(err)
	}
	if a := args(); !reflect.DeepEqual(a, []string{"add", "L1", title}) {
		t.Errorf("arguments %q", a)
	}

	args = stubOsascript(t, "updated", "", 0)
	if err := (reminders{}).Update(t.Context(), "L1", "T1", change{Title: &title, Notes: &title}); err != nil {
		t.Fatal(err)
	}
	if a := args(); !reflect.DeepEqual(a, []string{"update", "L1", "T1", "--title", title, "--notes", title}) {
		t.Errorf("update: arguments %q", a)
	}
}
