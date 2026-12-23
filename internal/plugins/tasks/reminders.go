package tasks

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

//go:embed reminders.js
var remindersScript string

// osascript runs remindersScript. Tests point it at a stub.
var osascript = realOsascript

const realOsascript = "/usr/bin/osascript"

const (
	remindersLimit = 30 * time.Second
	// The script waits up to 120 seconds for the user to answer macOS.
	remindersLoginLimit = 150 * time.Second
	// The script's exit codes without access to Reminders and after its own
	// error, as reminders.js sets them.
	remindersExitAuth, remindersExitRefused = 3, 1
)

// reminders is Apple Reminders, through EventKit in remindersScript.
type reminders struct{}

var _ Provider = reminders{}

func (reminders) Tasks(ctx context.Context, since string) ([]list, error) {
	args := []string{"tasks"}
	if since != "" {
		args = append(args, "--completed-since", since)
	}
	out, err := runReminders(ctx, remindersLimit, args...)
	if err != nil {
		return nil, err
	}
	var lists []list
	if err := json.Unmarshal(out, &lists); err != nil {
		return nil, fmt.Errorf("reminders: unreadable answer: %w", err)
	}
	return lists, nil
}

func (reminders) Add(ctx context.Context, listID string, t task, previous string) (string, error) {
	args := []string{"add", listID}
	for _, option := range [][2]string{
		{"--due", t.Due}, {"--notes", t.Notes}, {"--parent", t.Parent},
		{"--previous", previous}, {"--priority", t.Priority},
	} {
		if option[1] != "" {
			args = append(args, option[:]...)
		}
	}
	out, err := runReminders(ctx, remindersLimit, append(args, t.Title)...)
	if err != nil {
		return "", err
	}
	return remindersID(out)
}

func (reminders) Update(ctx context.Context, listID, id string, c change) error {
	priority := c.Priority
	if priority != nil && *priority == "" {
		none := "none"
		priority = &none
	}
	args := []string{"update", listID, id}
	for _, field := range []struct {
		name  string
		value *string
	}{
		{"--title", c.Title}, {"--due", c.Due}, {"--notes", c.Notes},
		{"--status", c.Status}, {"--priority", priority},
	} {
		if field.value != nil {
			args = append(args, field.name, *field.value)
		}
	}
	_, err := runReminders(ctx, remindersLimit, args...)
	return err
}

func (reminders) Move(ctx context.Context, listID, id, toListID string) (string, error) {
	out, err := runReminders(ctx, remindersLimit, "move", listID, id, toListID)
	if err != nil {
		return "", err
	}
	return remindersID(out)
}

func (reminders) Delete(ctx context.Context, listID, id string) error {
	_, err := runReminders(ctx, remindersLimit, "delete", listID, id)
	return err
}

func (reminders) Login(ctx context.Context) error {
	_, err := runReminders(ctx, remindersLoginLimit, "login")
	return err
}

// runReminders gives the script's output. The script comes on standard input
// and the values as arguments, so no title is ever read as code.
func runReminders(ctx context.Context, limit time.Duration, args ...string) ([]byte, error) {
	if osascript == realOsascript {
		if err := realInTest("Reminders"); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, osascript, append([]string{"-l", "JavaScript", "-"}, args...)...)
	cmd.Stdin = strings.NewReader(remindersScript)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	failed, exited := errors.AsType[*exec.ExitError](err)
	var answer struct {
		Error string `json:"error"`
	}
	if (exited && failed.ExitCode() == remindersExitAuth) || json.Unmarshal(out, &answer) == nil && answer.Error == "auth_required" {
		return nil, ErrSignIn
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("reminders: %w", ctx.Err())
	}
	if err != nil {
		if exited {
			if line := firstLine(failed.Stderr, out); line != "" {
				// The script ends with code 1 after its own error, but a signal
				// may stop osascript at any point.
				if failed.ExitCode() == remindersExitRefused {
					return nil, refused{errors.New(line)}
				}
				return nil, errors.New(line)
			}
		}
		return nil, fmt.Errorf("reminders: %w", err)
	}
	return out, nil
}

// firstLine is the first line of the first text that has one.
func firstLine(texts ...[]byte) string {
	for _, text := range texts {
		for line := range bytes.Lines(text) {
			if line := strings.TrimSpace(string(line)); line != "" {
				return line
			}
		}
	}
	return ""
}

// errLine is the first line of err's text.
func errLine(err error) string { return firstLine([]byte(err.Error())) }

func remindersID(out []byte) (string, error) {
	var answer struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(out, &answer) != nil || answer.ID == "" {
		return "", errors.New("reminders: the answer has no task ID")
	}
	return answer.ID, nil
}
