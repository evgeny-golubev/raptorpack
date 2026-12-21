//go:build pictures

package tasks

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

// TestPictures writes the Reminders tab of the README's sidecar picture, with
// made-up reminders, for the pane's TestPictures. See
// internal/pane/pictures_test.go.
func TestPictures(t *testing.T) {
	out := os.Getenv("PICTURES_OUT")
	if out == "" {
		t.Skip("PICTURES_OUT isn't set")
	}
	open := func(id, title, priority, due string) task {
		return task{ID: id, Title: title, Priority: priority, Due: due, Status: statusOpen}
	}
	done := func(id, title, priority, day string) task {
		return task{ID: id, Title: title, Priority: priority, Due: day, Status: statusCompleted, Completed: day}
	}
	lists := []list{
		{ID: "work", Title: "Work", Tasks: []task{
			done("standup", "Standup notes (10m)", "B", "2026-12-16"),
			open("vip", "Ship the VIP20 discount (2h)", "A", "2026-12-16"),
			open("shipping", "Replace the shipping mock (1h)", "A", "2026-12-16"),
			open("review", "Review the checkout PR (30m)", "B", "2026-12-16"),
			open("welcome", "Retire WELCOME10 codes", "A", "2026-12-09"),
			open("rates", "Ask finance about tax rates", "C", "2026-12-18"),
		}},
		{ID: "home", Title: "Home", Tasks: []task{
			open("gym", "Gym (1h)", "B", "2026-12-16"),
			done("gym0", "Gym", "B", "2026-12-14"),
			done("gym1", "Gym", "B", "2026-12-12"),
			open("gifts", "Order the gifts", "C", "2026-12-19"),
		}},
	}
	s := screen{
		reminders: true, view: viewNow, lists: lists, reviewDue: true,
		saved: savedState{
			Review:    reviewRecord{Last: "2026-12-15", Streak: 6},
			Proposals: map[string]string{"review": "claude-1 approved it, two small notes"},
		},
	}
	today := time.Date(2026, 12, 16, 14, 32, 0, 0, time.UTC)
	m := newDayModel(lists, today, nil, false)
	if next, _ := m.nextItem(); next != nil {
		s.selected = next.task.ID
	}
	r := s.render(m, 51) // the sidecar's 52 columns, without the last one
	writeMessages(t, filepath.Join(out, "renders", "reminders"), r,
		plugin.Badge{Text: m.badge(s.reviewDue, s.saved.Proposals)})
}

// writeMessages writes the messages as the plugin sends them.
func writeMessages(t *testing.T, file string, messages ...plugin.Message) {
	t.Helper()
	var data []byte
	for _, m := range messages {
		line, err := plugin.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, line...)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
