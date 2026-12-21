//go:build pictures

package pane

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// The README's pictures are drawn at this time, in UTC, with made-up data.
var pictureNow = time.Date(2026, 12, 16, 14, 32, 0, 0, time.UTC)

func pictureAgo(seconds int64) int64 { return pictureNow.Unix() - seconds }

// TestPictures writes the README's pictures to PICTURES_OUT: each pane's whole
// frame as <name>.ans, with its escape sequences, and the pane's columns and rows
// as <name>.size. Its lines leave the last column empty, as the panes do. The
// plugins' own TestPictures write their tabs' renders there first, so the folder
// has to be absolute:
//
//	export PICTURES_OUT=/an/empty/folder
//	go test -count=1 -tags pictures -run TestPictures ./internal/plugins/changes ./internal/plugins/tasks ./internal/plugins/pond
//	go test -count=1 -tags pictures -run TestPictures ./internal/pane
func TestPictures(t *testing.T) {
	out := os.Getenv("PICTURES_OUT")
	if out == "" {
		t.Skip("PICTURES_OUT isn't set")
	}
	testenv.Isolate(t)
	t.Setenv("HOME", "/home/dev")

	for _, c := range []struct{ name, tab string }{
		{"sidecar-session", ""}, {"sidecar-changes", "changes"}, {"reminders", "reminders"},
	} {
		writePicture(t, out, c.name, pictureSidecar(t, out, c.tab))
	}
	writePicture(t, out, "dashboard", pictureDashboard(t))
	writePicture(t, out, "pond", pictureStrip(t, out))
}

// clockAt draws its content at a fixed time instead of the clock's.
type clockAt struct {
	content
	now time.Time
}

func (c clockAt) layout(p *pane, cols, height int, _ time.Time) layout {
	return c.content.layout(p, cols, height, c.now)
}

func picturePane(t *testing.T, c content, width, height int) *pane {
	t.Helper()
	p := &pane{content: clockAt{c, pictureNow}}
	p.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return p
}

func pictureEvent(t *testing.T, p *pane, name string, data any) {
	t.Helper()
	p.Update(wire.Event{Name: name, Data: encode(t, data)})
}

// writePicture checks that the frame fills the pane without scrolling, and
// writes it without a newline at the end.
func writePicture(t *testing.T, out, name string, p *pane) {
	t.Helper()
	if len(p.drawn) > p.page {
		t.Errorf("%s: %d rows that scroll, room for %d", name, len(p.drawn), p.page)
	}
	lines := screen(t, p)
	if len(lines) != p.height {
		t.Errorf("%s: %d lines, want %d", name, len(lines), p.height)
	}
	for i, line := range p.lines {
		if w := line.Pad(p.cols()).Width(); w != p.cols() {
			t.Errorf("%s: line %d has %d columns, want %d", name, i, w, p.cols())
		}
	}
	files := map[string]string{
		name + ".ans":  p.picture,
		name + ".size": fmt.Sprintf("%d %d\n", p.width, p.height),
	}
	for file, data := range files {
		if err := os.WriteFile(filepath.Join(out, file), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// pluginMessages are what a plugin's TestPictures wrote.
func pluginMessages(t *testing.T, out, name string) (plugin.Render, string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(out, "renders", name))
	if err != nil {
		t.Fatalf("%v: run the plugins' TestPictures first", err)
	}
	var render plugin.Render
	badge := ""
	for r := plugin.NewReader(bytes.NewReader(data)); ; {
		m, err := r.Read()
		if errors.Is(err, io.EOF) {
			return render, badge
		} else if err != nil {
			t.Fatal(err)
		}
		switch m := m.(type) {
		case plugin.Render:
			render = m
		case plugin.Badge:
			badge = m.Text
		}
	}
}

// pictureThreads are the tab's conversation: claude-1 asks codex-1 and agy-1,
// and agy-1 holds a request for the user.
func pictureThreads() ([]threads.Thread, threads.Request, []threads.Post) {
	speaker := func(name string) threads.Speaker { return threads.Speaker{Author: threads.Agent, Name: name} }
	claude := speaker("claude-1")
	ask := func(id int64, at int64, text string, requests ...threads.Request) threads.Post {
		for i := range requests {
			r := &requests[i]
			r.ID, r.Post, r.From, r.Changed = 10*id+int64(i), id, claude, at
		}
		return threads.Post{ID: id, From: claude, Kind: threads.KindAsk, Text: text, At: at, Requests: requests}
	}
	about := func(id int64, from string, kind threads.PostKind, request, at int64, text string) threads.Post {
		return threads.Post{ID: id, From: speaker(from), Kind: kind, Request: request, Text: text, At: at}
	}
	stacking := []threads.Post{
		ask(1, pictureAgo(840), "Can VIP20 stack with WELCOME10, or does the best code win?",
			threads.Request{Name: "codex-1", State: threads.Answered}, threads.Request{Name: "agy-1", State: threads.Answered}),
		about(2, "codex-1", threads.KindAnswer, 10, pictureAgo(720), "Best single code wins: stacking breaks the 20% cap."),
		about(3, "agy-1", threads.KindAnswer, 11, pictureAgo(660), "Agreed. Show the winning code in the summary."),
	}
	shipping := []threads.Post{
		ask(4, pictureAgo(300), "Swap the shipping mock for the real rates API?",
			threads.Request{Name: "agy-1", State: threads.Held}),
		about(5, "agy-1", threads.KindHold, 40, pictureAgo(180),
			"The rates API needs a live key. Shall I keep the mock until you add one?"),
		{ID: 6, From: claude, Kind: threads.KindSay, Text: "I go on with the summary totals meanwhile", At: pictureAgo(120)},
	}
	found := []threads.Thread{{ID: 2, Posts: shipping}, {ID: 1, Posts: stacking}} // the newest first
	return found, shipping[0].Requests[0], shipping
}

func pictureSession() session.Snapshot {
	found, held, posts := pictureThreads()
	var talk session.Talk
	talk.SetChat(found)
	talk.Held = []session.Held{session.NewHeld(held, posts)}
	used := func(percent float64) *float64 { return &percent }
	ms := func(ms int64) *int64 { return &ms }

	gate := transcript.Gate{
		Total:    64,
		Verdicts: map[string]int{"allowed": 41, "classifier": 15, "you": 6, "denied": 2},
		Families: map[string]int{"file": 38, "shell": 20, "other": 6},
	}
	for i := range 64 {
		c := transcript.Check{Verdict: "allowed", Family: "file", Tool: "Edit", Target: "src/checkout/discounts.ts"}
		switch i % 10 {
		case 2, 5, 8:
			c.Family, c.Tool, c.Target, c.Verdict = "shell", "Bash", "npm test -- checkout", "classifier"
		case 7:
			c.Family, c.Tool, c.Target, c.Verdict = "other", "WebFetch", "docs.example.com", "you"
		}
		if i == 23 || i == 51 {
			c.Verdict = "denied"
		}
		gate.Checks = append(gate.Checks, c)
	}

	log := []transcript.LogEntry{
		{Who: "main", Text: "› Make VIP20 and WELCOME10 not stack", At: pictureAgo(1500)},
		{Who: "agent", Text: "started · Find the cart totals", At: pictureAgo(1490)},
		{Who: "main", Text: "read src/checkout/cart.ts", Kind: "explore", At: pictureAgo(1450)},
		{Who: "main", Text: "Edit → src/checkout/discounts.ts", At: pictureAgo(1300)},
		{Who: "main", Text: "Edit → src/checkout/discounts.ts", At: pictureAgo(1290)},
		{Who: "main", Text: "Write → src/checkout/discounts.test.ts", At: pictureAgo(1250)},
		{Who: "main", Text: "npm test -- checkout", Kind: "test_ok", At: pictureAgo(1200)},
		{Who: "main", Text: "› Show the winning code in the summary", At: pictureAgo(400)},
		{Who: "main", Text: "Edit → src/checkout/summary.tsx", At: pictureAgo(330)},
		{Who: "gate", Text: "✗ Bash: rm -rf node_modules", At: pictureAgo(310)},
		{Who: "main", Text: "npm test -- checkout", Kind: "test_ok", At: pictureAgo(200)},
		{Who: "main", Text: "Ask codex-1 and agy-1", Kind: "cmd", Detail: "raptorpack talk ask", At: pictureAgo(150)},
	}
	for i := range log {
		log[i].ID = i + 1
	}

	return session.Snapshot{
		Tab: "checkout", Selected: "b1", Talk: talk,
		Members: []session.Member{
			{Block: "b1", Agent: agent.Claude, Name: "claude-1", Model: "Opus 5.5", State: rex.PaneIdle, Title: "Checkout discounts", Used: used(41)},
			{Block: "b2", Agent: agent.Codex, Name: "codex-1", Model: "GPT-5.5", State: rex.PaneWorking, Title: "Shipping rates", Used: used(61)},
			{Block: "b3", Agent: agent.Agy, Name: "agy-1", Model: "Gemini 4 Neon", State: rex.PaneBlocked, Title: "Shipping mock", Used: used(22), Asked: 1},
		},
		Agent: agent.Claude, Session: "s1",
		Title: "Checkout discounts", Model: "Opus 5.5", Effort: "high", Mode: "auto",
		Branch: "feature/checkout", Repo: "shop", Requests: 23, WorkedMS: 4_320_000,
		Context: 412_000, Window: 1_000_000, Compactions: 1,
		Limits: []transcript.Limit{
			{Label: "5h", Used: 46, ResetsAt: pictureAgo(-7800)},
			{Label: "7d", Used: 63, ResetsAt: pictureAgo(-270_000)},
		},
		Gate: gate,
		Agents: []*transcript.Agent{
			{ID: "a1", Type: "Explore", Description: "Find the cart totals", Finished: true, Start: pictureAgo(1490), Last: pictureAgo(1380), Steps: 9},
			{ID: "a2", Type: "general-purpose", Description: "Write discount tests", Finished: true, Start: pictureAgo(1280), Last: pictureAgo(1210), Steps: 6},
		},
		Runs: []session.Run{
			{ID: "r1", External: true, Agent: agent.Codex, Kind: hub.Oneshot, State: hub.Running, Task: "Review the VIP20 diff", Start: pictureAgo(140)},
		},
		Turn:        session.Turn{At: pictureAgo(400), MS: ms(252_000), Agents: 1, Edits: 3},
		TestsPassed: 2, Tests: []transcript.TestRun{{Command: "npm test -- checkout", OK: true}, {Command: "npm test -- checkout", OK: true}},
		Log: log,
	}
}

// pictureSidecar is the sidecar with the Changes and Reminders tabs, showing
// Session or one of them.
func pictureSidecar(t *testing.T, out, shown string) *pane {
	t.Helper()
	tab := newSessionTab()
	p := picturePane(t, tab, 52, 62)
	pictureEvent(t, p, wire.EventSessionSnapshot, pictureSession())
	changes, changesBadge := pluginMessages(t, out, "changes")
	reminders, remindersBadge := pluginMessages(t, out, "reminders")
	pictureEvent(t, p, wire.EventPluginTabs, wire.PluginTabs{Plugins: []wire.PluginTab{
		{Name: "changes", Title: "Changes", Badge: changesBadge},
		{Name: "reminders", Title: "Reminders", Badge: remindersBadge},
	}})
	pictureEvent(t, p, wire.EventPluginRender, wire.PluginRender{Plugin: "changes", Render: encode(t, changes)})
	pictureEvent(t, p, wire.EventPluginRender, wire.PluginRender{Plugin: "reminders", Render: encode(t, reminders)})
	switch shown {
	case "changes":
		keys(p, "2")
	case "reminders":
		keys(p, "3")
	}
	if tab.tabs.shown != shown {
		t.Errorf("the sidecar shows %q, want %q", tab.tabs.shown, shown)
	}
	return p
}

// pictureDashboard is the Dashboard float over the checkout tab, with agents in
// three tabs of two sessions.
func pictureDashboard(t *testing.T) *pane {
	t.Helper()
	used := func(percent float64) *float64 { return &percent }
	ms := func(ms int64) *int64 { return &ms }
	folder := "/home/dev/src/shop"
	shop := func(a dashboard.Agent) dashboard.Agent {
		a.SessionID, a.Session, a.Folder = "s1", "shop", folder
		if a.TabID == "" {
			a.TabID, a.Tab, a.Chat = "t1", "checkout", "shop/checkout"
		}
		return a
	}
	agents := []dashboard.Agent{
		shop(dashboard.Agent{BlockID: "b1", Agent: agent.Claude, Name: "claude-1", Title: "Checkout discounts", State: rex.PaneIdle,
			Updated: pictureAgo(150), Model: "Opus 5.5", Effort: "high", Used: used(41), Order: 0, Runs: []dashboard.Run{
				{At: pictureAgo(1500), Text: "Make VIP20 and WELCOME10 not stack", MS: ms(372_000)},
				{At: pictureAgo(400), Text: "Show the winning code in the summary", MS: ms(252_000), Last: true},
			}}),
		shop(dashboard.Agent{BlockID: "b2", Agent: agent.Codex, Name: "codex-1", Title: "Shipping rates", State: rex.PaneWorking,
			Msg: "Running npm test -- shipping", Updated: pictureAgo(20), Model: "gpt-5.5", Effort: "xhigh", Used: used(61), Order: 1,
			Runs: []dashboard.Run{{At: pictureAgo(960), Text: "Cache the rates per zone", Last: true}}}),
		shop(dashboard.Agent{BlockID: "b3", Agent: agent.Agy, Name: "agy-1", Title: "Shipping mock", State: rex.PaneBlocked,
			Msg: "Holds a question from claude-1", Updated: pictureAgo(180), Model: "Gemini 4 Neon", Used: used(22), Order: 2,
			Runs: []dashboard.Run{{At: pictureAgo(1080), Text: "Mock the carrier API", MS: ms(410_000)}}}),
		shop(dashboard.Agent{BlockID: "b4", TabID: "t2", Tab: "api", Chat: "shop/api", Agent: agent.Pi, Name: "pi-1",
			Title: "Orders endpoint", State: rex.PaneWorking, Updated: pictureAgo(40), Model: "claude-sonnet-5", Effort: "medium", Used: used(47), Order: 3,
			Runs: []dashboard.Run{{At: pictureAgo(600), Text: "Page the orders list", Last: true}}}),
		shop(dashboard.Agent{BlockID: "b5", TabID: "t2", Tab: "api", Chat: "shop/api", Agent: agent.OpenCode, Name: "opencode-1",
			Title: "API docs", State: rex.PaneDone, Msg: "Finished: 4 files changed", Updated: pictureAgo(900), Model: "kimi-k3", Used: used(55), Order: 4}),
		{SessionID: "s2", Session: "blog", TabID: "t3", Tab: "posts", Chat: "blog/posts", BlockID: "b6", Agent: agent.Claude, Name: "claude-2",
			Title: "Holiday post", State: rex.PaneIdle, Updated: pictureAgo(2400), Model: "Sonnet 5", Folder: "/home/dev/src/blog", Order: 5},
		{SessionID: "s2", Session: "blog", TabID: "t3", Tab: "posts", Chat: "blog/posts", BlockID: "b7", Agent: agent.Cursor, Name: "cursor-1",
			Title: "Image sizes", State: rex.PaneWorking, Msg: "Running npm run build", Updated: pictureAgo(30), Model: "composer-2", Used: used(12),
			Folder: "/home/dev/src/blog", Order: 6},
	}
	dashboard.Sort(agents)

	view := newDashboardView(DashboardPlace{Float: true, Session: "s1", Tab: "t1"}, func() {})
	p := picturePane(t, view, 150, 42)
	pictureEvent(t, p, wire.EventDashboardSnapshot, dashboard.Snapshot{Agents: agents, RunsRead: true})
	found, _, _ := pictureThreads()
	var talk session.Talk
	talk.SetChat(found)
	view.chat.SetTalk(talk) // which the daemon's talk_chat would give
	p.Update(tea.WindowSizeMsg{Width: p.width, Height: p.height})
	return p
}

// pictureStrip is the Crabs strip across a tab of 200 columns.
func pictureStrip(t *testing.T, out string) *pane {
	t.Helper()
	p := picturePane(t, &pluginStrip{name: "pond"}, 200, 3)
	render, _ := pluginMessages(t, out, "pond")
	pictureEvent(t, p, wire.EventStripRows, wire.StripRows{Render: encode(t, render)})
	if got := strings.Join(screen(t, p), "\n"); !strings.Contains(got, "zzz") {
		t.Errorf("no shell crab in:\n%s", got)
	}
	return p
}
