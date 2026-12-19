package pane

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// sidecar is a pane with plugins, whose calls stay in a list.
type sidecar struct {
	*pane
	t   *testing.T
	tab *sessionTab
}

func newSidecar(t *testing.T, width, height int, plugins ...wire.PluginTab) *sidecar {
	t.Helper()
	tab := newSessionTab()
	s := &sidecar{&pane{content: tab, client: &wire.Client{}, calling: true}, t, tab}
	s.Update(tea.WindowSizeMsg{Width: width, Height: height})
	s.Update(snapshot(t, full()))
	s.plugins(plugins...)
	return s
}

func (s *sidecar) event(name string, data any) {
	s.t.Helper()
	s.Update(wire.Event{Name: name, Data: encode(s.t, data)})
}

func (s *sidecar) plugins(list ...wire.PluginTab) {
	s.t.Helper()
	s.event(wire.EventPluginTabs, wire.PluginTabs{Plugins: list})
}

func (s *sidecar) render(name string, r plugin.Render) {
	s.t.Helper()
	s.event(wire.EventPluginRender, wire.PluginRender{Plugin: name, Render: encode(s.t, r)})
}

func (s *sidecar) ask(name string, q *wire.PluginQuestion) {
	s.t.Helper()
	s.event(wire.EventPluginAsk, wire.PluginAsk{Plugin: name, Question: q})
}

// called compares the calls since the last time.
func (s *sidecar) called(want ...string) {
	s.t.Helper()
	var got []string
	for _, c := range s.calls {
		got = append(got, c.method+" "+string(encode(s.t, c.params)))
	}
	s.calls = nil
	if !slices.Equal(got, want) {
		s.t.Errorf("called\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// shows compares the first rows of the screen.
func (s *sidecar) shows(want ...string) {
	s.t.Helper()
	if got := screen(s.t, s.pane); !slices.Equal(got[:min(len(got), len(want))], want) {
		s.t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func numbered(count int) []plugin.Row {
	var rows []plugin.Row
	for i := range count {
		rows = append(rows, plugin.Row{{Text: fmt.Sprintf("row %d", i), ID: fmt.Sprintf("id %d", i)}})
	}
	return rows
}

var (
	changes = wire.PluginTab{Name: "changes", Title: "Changes"}
	tasks   = wire.PluginTab{Name: "tasks", Title: "Tasks", Badge: "12"}
)

func TestTabBar(t *testing.T) {
	s := newSidecar(t, 41, 20)
	// Session starts with its clock, under the bar.
	starts := func() {
		t.Helper()
		if got := screen(t, s.pane); !strings.HasPrefix(got[2], "◷ ") {
			t.Errorf("Session doesn't start under the bar:\n%s", strings.Join(got, "\n"))
		}
	}
	// Without a plugin the bar has only the ⚙: no tab of Session, nor the place.
	s.shows(strings.Repeat(" ", 38)+"⚙", "")
	starts()
	keys(s.pane, "tab", "right", "left", "2")
	starts()
	if s.tab.tabs.shown != "" {
		t.Errorf("a key shows %q without plugins", s.tab.tabs.shown)
	}
	press(s.pane, 38, 0)
	s.called("settings_open null")

	s.plugins(changes, tasks)
	s.shows(" Session   Changes   Tasks 12         ⚙", "")
	starts()
	if !strings.Contains(s.picture, "\x1b[7m Session \x1b[m \x1b[2m Changes \x1b[m") {
		t.Errorf("the shown tab isn't reversed: %q", strings.Split(s.picture, "\n")[0])
	}
	for _, c := range []struct{ key, shown string }{
		{"tab", "changes"}, {"right", "tasks"}, {"tab", ""}, {"left", "tasks"}, {"left", "changes"}, {"left", ""},
		{"3", "tasks"}, {"9", "tasks"}, {"2", "changes"}, {"1", ""},
	} {
		if keys(s.pane, c.key); s.tab.tabs.shown != c.shown {
			t.Errorf("after %s: %q", c.key, s.tab.tabs.shown)
		}
	}
	for _, c := range []struct {
		x     int
		shown string
	}{{10, "changes"}, {9, "changes"}, {29, "tasks"}, {36, "tasks"}, {0, ""}} {
		if press(s.pane, c.x, 0); s.tab.tabs.shown != c.shown {
			t.Errorf("after a click at %d: %q", c.x, s.tab.tabs.shown)
		}
	}
	s.called(
		`plugin_show {"plugin":"changes","cols":40,"rows":18}`, `plugin_show {"plugin":"tasks","cols":40,"rows":18}`,
		`plugin_show {"plugin":"","cols":0,"rows":0}`, `plugin_show {"plugin":"tasks","cols":40,"rows":18}`,
		`plugin_show {"plugin":"changes","cols":40,"rows":18}`, `plugin_show {"plugin":"","cols":0,"rows":0}`,
		`plugin_show {"plugin":"tasks","cols":40,"rows":18}`, `plugin_show {"plugin":"changes","cols":40,"rows":18}`,
		`plugin_show {"plugin":"","cols":0,"rows":0}`, `plugin_show {"plugin":"changes","cols":40,"rows":18}`,
		`plugin_show {"plugin":"tasks","cols":40,"rows":18}`, `plugin_show {"plugin":"","cols":0,"rows":0}`,
	)

	press(s.pane, 38, 0)
	s.called("settings_open null")
	keys(s.pane, "3")
	press(s.pane, 38, 0)
	s.called(`plugin_show {"plugin":"tasks","cols":40,"rows":18}`, "settings_open null")
	if s.tab.tabs.shown != "tasks" {
		t.Error("the gear shows another tab")
	}
	s.plugins(changes)
	if s.tab.tabs.shown != "" {
		t.Error("a plugin that was turned off is still shown")
	}
	s.shows(" Session   Changes         1–18 of 30 ⚙", "")
	starts()
	s.plugins()
	s.shows(strings.Repeat(" ", 38)+"⚙", "")
	starts()

	// The keys and clicks of Session are the same under the bar.
	s.plugins(changes)
	s.Update(tea.WindowSizeMsg{Width: 61, Height: 62})
	clickID(t, s.pane, "fold:Gate")
	has(t, s.pane, "▸ GATE")
	keys(s.pane, "n")
	if s.tab.state.Focus != "Members" {
		t.Errorf("n highlights %q", s.tab.state.Focus)
	}
}

func TestTabsWithoutRoom(t *testing.T) {
	s := newSidecar(t, 25, 20, changes, tasks, wire.PluginTab{Name: "notes", Title: "Notes"})
	s.shows(" Session   Changes    ⚙")
	keys(s.pane, "2")
	s.shows(" Session   Changes    ⚙")
	keys(s.pane, "3")
	s.shows("…  Tasks 12   Notes   ⚙")
	if press(s.pane, 15, 0); s.tab.tabs.shown != "notes" {
		t.Errorf("a click shows %q", s.tab.tabs.shown)
	}
	s.shows("…  Notes              ⚙")
	keys(s.pane, "1")
	s.shows(" Session   Changes    ⚙")
}

func TestPluginRows(t *testing.T) {
	s := newSidecar(t, 45, 8, changes, tasks)
	keys(s.pane, "2")
	s.shows(" Session   Changes   Tasks 12             ⚙", "", "Starting Changes…")
	s.render("tasks", plugin.Render{Rows: numbered(1)})
	has(t, s.pane, "Starting Changes…")
	s.called(`plugin_show {"plugin":"changes","cols":44,"rows":6}`)

	s.render("changes", plugin.Render{
		Rows: append([]plugin.Row{{{Text: "head", Style: "accent", ID: "fold:Gate"}}, {}}, numbered(5)...),
		// Pinned rows keep their clicks, and no ID is taken for one of the pane's.
		Pinned: 2, Footer: plugin.Row{{Text: "foot", ID: "tab:tasks"}},
	})
	s.shows(" Session   Changes   Tasks 12    1–3 of 5 ⚙", "", "head", "", "row 0", "row 1", "row 2", "foot")
	if !strings.Contains(s.picture, "\x1b[38;2;217;119;87mhead") {
		t.Errorf("no accent of Claude in %q", s.picture)
	}
	wheel(s.pane, tea.MouseWheelDown)
	s.shows(" Session   Changes   Tasks 12    3–5 of 5 ⚙", "", "head", "", "row 2", "row 3", "row 4", "foot")
	press(s.pane, 1, 5)
	press(s.pane, 30, 5) // beside the text
	press(s.pane, 1, 2)
	press(s.pane, 1, 7)
	press(s.pane, 1, 3)
	s.called(
		`plugin_show {"plugin":"changes","cols":44,"rows":5}`,
		`plugin_click {"id":"id 3"}`, `plugin_click {"id":"id 3"}`, `plugin_click {"id":"fold:Gate"}`, `plugin_click {"id":"tab:tasks"}`,
	)
	if s.tab.state.Folded["Gate"] || s.tab.tabs.shown != "changes" {
		t.Error("a plugin's ID did something in the pane")
	}

	// Each tab keeps its place, and shows what came while it was behind.
	keys(s.pane, "3")
	s.shows(" Session   Changes   Tasks 12             ⚙", "", "row 0", "")
	keys(s.pane, "2")
	has(t, s.pane, "3–5 of 5")

	other := full()
	other.Agent = agent.Codex
	s.Update(snapshot(t, other))
	if !strings.Contains(s.picture, "\x1b[38;2;75;123;255mhead") {
		t.Errorf("no accent of Codex in %q", s.picture)
	}
	s.called(`plugin_show {"plugin":"tasks","cols":44,"rows":6}`, `plugin_show {"plugin":"changes","cols":44,"rows":5}`)
}

func TestSelectedRowsStayInView(t *testing.T) {
	s := newSidecar(t, 41, 8, changes) // 6 rows for the plugin, one of them pinned
	keys(s.pane, "2")
	list := func(first, last int) {
		t.Helper()
		s.render("changes", plugin.Render{Rows: numbered(31), Pinned: 1, Selected: &[2]int{first, last}})
	}
	from := func(want int) {
		t.Helper()
		if got := screen(t, s.pane); got[2] != "row 0" || got[3] != fmt.Sprintf("row %d", want) {
			t.Errorf("got\n%s\nwant it from row %d", strings.Join(got, "\n"), want)
		}
	}
	list(10, 11)
	from(7)
	list(9, 9)
	from(7)
	keys(s.pane, "k")
	list(3, 4)
	from(3)
	list(0, 0) // a pinned row
	from(3)
	list(4, 20) // too many, so the last ones show
	from(16)

	// After a scroll the plugin's own refresh leaves the rows where they are.
	list(3, 3)
	from(3)
	for range 4 {
		wheel(s.pane, tea.MouseWheelDown)
	}
	from(15)
	list(4, 4)
	from(15)
	keys(s.pane, "space")
	list(4, 4) // while the key is on its way
	s.event(wire.EventPluginUnused, wire.PluginUnused{Plugin: "changes", Keys: []string{"space"}})
	list(5, 5)
	from(19)
	keys(s.pane, "x")
	list(5, 5)
	from(19)
	list(6, 6)
	from(6)

	// The rows also make room for a message.
	list(10, 10)
	from(6)
	s.event(wire.EventPluginNotice, wire.PluginNotice{Plugin: "changes", Text: "Saved"})
	from(7)
	s.Update(tea.WindowSizeMsg{Width: 41, Height: 40})
	from(1)
}

func TestPluginKeys(t *testing.T) {
	s := newSidecar(t, 41, 8, changes, tasks)
	s.tab.pinned = "a"
	keys(s.pane, "2")
	s.render("changes", plugin.Render{Rows: numbered(30)})
	keys(s.pane, "j", "space", "f", "esc", "enter", ",", "5")
	s.shows(" Session   Changes   Tasks 12         ⚙", "", "row 0")
	s.called(
		`plugin_show {"plugin":"changes","cols":40,"rows":6}`, `plugin_key {"key":"j"}`, `plugin_key {"key":"space"}`,
		`plugin_key {"key":"f"}`, `plugin_key {"key":"esc"}`, `plugin_key {"key":"enter"}`,
		`plugin_key {"key":","}`,
	)
	unused := func(name string, names ...string) {
		s.event(wire.EventPluginUnused, wire.PluginUnused{Plugin: name, Keys: names})
	}
	for _, c := range []struct {
		key string
		top int
	}{{"j", 1}, {"down", 2}, {"k", 1}, {"space", 6}, {"pgdown", 11}, {"b", 6}, {"pgup", 1}, {"g", 0}, {"n", 0}, {"f", 0}, {"2", 0}} {
		unused("changes", c.key)
		if got := screen(t, s.pane)[2]; got != fmt.Sprintf("row %d", c.top) {
			t.Errorf("after %s: %s", c.key, got)
		}
	}
	unused("changes", "j", "j", "j")
	unused("tasks", "j")
	has(t, s.pane, "row 3")
	hasnt(t, s.pane, "row 2")
	if s.tab.state.Open["gate:file"] || s.tab.state.Focus != "" || s.tab.pinned != "a" {
		t.Error("a key of Session worked on a plugin")
	}
	unused("changes", "esc")
	unused("changes", ",")
	unused("tasks", ",") // too late, its tab is behind
	s.called(`session_pin {"block":""}`, "settings_open null")

	// Without a daemon the keys do what they can.
	s.Update(lostMsg{wire.ErrGone})
	keys(s.pane, "g", "j", "j", ",")
	s.shows(" Session   Changes   Tasks 12         ⚙", "", "row 2")
	s.called()
}

func TestPluginError(t *testing.T) {
	s := newSidecar(t, 25, 12, changes)
	keys(s.pane, "2")
	s.render("changes", plugin.Render{Rows: numbered(30), Pinned: 3, Footer: plugin.Row{{Text: "foot"}}})
	broken := changes
	broken.Error = "no such \x1b[2Jfile or directory"
	s.plugins(broken)
	s.shows(" Session   Changes    ⚙", "", "no such file or", "directory", "")
	if !strings.Contains(s.picture, "\x1b[31mno such file or") {
		t.Errorf("it isn't red: %q", s.picture)
	}
	hasnt(t, s.pane, "foot")
	hasnt(t, s.pane, "again")
	broken.Stopped = true
	s.plugins(broken)
	s.shows(" Session   Changes    ⚙", "", "no such file or", "directory", "", "To start it again, show", "another tab and then", "this one.", "")
	s.plugins(changes)
	has(t, s.pane, "foot")
}

func TestQuestion(t *testing.T) {
	s := newSidecar(t, 41, 8, changes, tasks)
	keys(s.pane, "2")
	s.render("changes", plugin.Render{Rows: numbered(30), Footer: plugin.Row{{Text: "foot"}}})
	s.called(`plugin_show {"plugin":"changes","cols":40,"rows":6}`, `plugin_show {"plugin":"changes","cols":40,"rows":5}`)
	asked := &wire.PluginQuestion{ID: "q", Title: "New name", Value: "ab"}
	s.ask("changes", asked)
	s.shows(" Session   Changes   Tasks 12         ⚙", "", "row 0", "row 1", "row 2", "row 3",
		"New name  Enter accepts · Esc cancels", "› ab▏")
	keys(s.pane, "j", "2", "space", "tab", "left", "g")
	has(t, s.pane, "› abj2 g▏")
	keys(s.pane, "backspace", "backspace")
	s.Update(tea.PasteMsg{Content: "x\x1b[2J\ty\nz\r\n"})
	has(t, s.pane, "› abj2x y z▏")
	keys(s.pane, "enter")
	s.shows(" Session   Changes   Tasks 12         ⚙", "", "row 0")
	has(t, s.pane, "foot")
	s.called(
		`plugin_show {"plugin":"changes","cols":40,"rows":4}`, `plugin_input {"id":"q","text":"abj2x y z"}`,
		`plugin_show {"plugin":"changes","cols":40,"rows":5}`,
	)
	s.Update(tea.PasteMsg{Content: "lost"})

	s.ask("changes", asked)
	keys(s.pane, "backspace", "backspace", "backspace", "enter")
	s.ask("changes", asked)
	keys(s.pane, "esc")
	s.ask("changes", asked)
	press(s.pane, 0, 0)
	s.called(
		`plugin_show {"plugin":"changes","cols":40,"rows":4}`, `plugin_input {"id":"q","text":""}`,
		`plugin_show {"plugin":"changes","cols":40,"rows":5}`, `plugin_show {"plugin":"changes","cols":40,"rows":4}`,
		`plugin_input {"id":"q"}`, `plugin_show {"plugin":"changes","cols":40,"rows":5}`,
		`plugin_show {"plugin":"changes","cols":40,"rows":4}`, `plugin_input {"id":"q"}`,
		`plugin_show {"plugin":"","cols":0,"rows":0}`,
	)

	// One from a tab behind waits there, until its plugin ends.
	s.ask("tasks", asked)
	keys(s.pane, "f")
	hasnt(t, s.pane, "New name")
	keys(s.pane, "3")
	has(t, s.pane, "› ab▏")
	s.ask("tasks", nil)
	hasnt(t, s.pane, "› ab▏")
	s.called(`plugin_show {"plugin":"tasks","cols":40,"rows":4}`, `plugin_show {"plugin":"tasks","cols":40,"rows":6}`)
}

func TestLongText(t *testing.T) {
	s := newSidecar(t, 11, 8, changes)
	keys(s.pane, "2")
	s.ask("changes", &wire.PluginQuestion{ID: "q", Title: "A long title"})
	typed := func(text, want string) {
		t.Helper()
		s.Update(tea.PasteMsg{Content: text})
		got := screen(t, s.pane)
		if line := got[len(got)-1]; line != want || ui.Width(line) > 10 {
			t.Errorf("after %q: %q, want %q", text, line, want)
		}
	}
	typed("1234567", "› 1234567▏")
	typed("8", "› 2345678▏")
	typed("漢字", "› 678漢字▏")
	typed("👨‍👩‍👧é", "› 漢字👨‍👩‍👧é▏")
	keys(s.pane, "backspace")
	typed("", "› 8漢字👨‍👩‍👧▏")
	keys(s.pane, "backspace")
	typed("", "› 678漢字▏")
	typed(strings.Repeat("é", maxTyped), "› ééééééé▏")
	if text := s.tab.tabs.plugin().question.text; len(text) > maxTyped || strings.Contains(text, "�") {
		t.Errorf("%d bytes", len(text))
	}
}

func TestMessageFromAPlugin(t *testing.T) {
	s := newSidecar(t, 41, 8, changes)
	s.due = time.Time{}
	s.event(wire.EventPluginNotice, wire.PluginNotice{Plugin: "changes", Text: "Sa\x1b[2Jved"})
	keys(s.pane, "j")
	has(t, s.pane, "Saved")
	if left := time.Until(s.saidEnd); left > sayTime || left < sayTime-time.Second || s.due.After(s.saidEnd) {
		t.Errorf("it shows for %v, and the next picture comes in %v", left, time.Until(s.due))
	}
	s.Update(answerMsg{client: s.client, err: &wire.Error{Message: "no"}})
	has(t, s.pane, "The daemon says: no")
	keys(s.pane, "j")
	has(t, s.pane, "Saved")
	s.saidEnd = time.Now()
	s.Update(tickMsg(s.due))
	hasnt(t, s.pane, "Saved")
}

func TestTinyPane(t *testing.T) {
	s := newSidecar(t, 41, 20, changes)
	keys(s.pane, "2")
	s.render("changes", plugin.Render{
		Rows: numbered(30), Pinned: 4, Selected: &[2]int{20, 21}, Footer: plugin.Row{{Text: "foot"}},
	})
	s.event(wire.EventPluginNotice, wire.PluginNotice{Plugin: "changes", Text: "Saved"})
	for range 2 {
		for height := 1; height < 12; height++ {
			for _, width := range []int{1, 2, 3, 4, 10, 41} {
				s.Update(tea.WindowSizeMsg{Width: width, Height: height})
				if got := len(screen(t, s.pane)); got != height {
					t.Errorf("%d rows in a height of %d", got, height)
				}
			}
			if height > 4 {
				has(t, s.pane, "row 21")
			}
		}
		s.ask("changes", &wire.PluginQuestion{ID: "q", Title: "Name", Value: "ab"})
	}
	has(t, s.pane, "› ab▏")
}

func TestPluginsOfANewConnection(t *testing.T) {
	testenv.Isolate(t)
	results := map[string]string{
		wire.MethodSessionFollow: `{"folded":null,"plugins":[{"name":"changes","title":"Changes"}]}`, wire.MethodStatus: rexUp,
	}
	const (
		subscribed = `subscribe {"event":"folds_changed"}`
		status     = `subscribe {"event":"status_changed"}`
		show       = `plugin_show {"plugin":"changes","cols":60,"rows":58}`
	)
	fake := startFake(t, "1", results)
	d := drive(t, newSessionTab(), wire.EventFolds)
	conn := <-fake.conns
	d.until("Changes")
	d.idle()
	fake.called(subscribed, "session_follow", status, "status")
	d.update(tea.KeyPressMsg{Code: '2', Text: "2"})
	d.update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	d.idle()
	fake.called(show, `plugin_key {"key":"j"}`)
	send(conn, wire.Message{Event: wire.EventPluginRender, Data: encode(t, wire.PluginRender{
		Plugin: "changes", Render: encode(t, plugin.Render{Rows: numbered(3)}),
	})})
	d.until("row 2")
	send(conn, wire.Message{Event: wire.EventPluginAsk, Data: encode(t, wire.PluginAsk{
		Plugin: "changes", Question: &wire.PluginQuestion{ID: "q", Title: "Name"},
	})})
	d.until("Enter accepts")
	d.idle()
	fake.called(`plugin_show {"plugin":"changes","cols":60,"rows":56}`)

	// The plugin is a new process then, which knows nothing of the question.
	fake.stop(conn)
	d.until("reconnecting…")
	has(t, d.p, "row 2")
	fake = startFake(t, "1", results)
	conn = <-fake.conns
	d.untilTrue("connected", func() bool { return d.p.client != nil })
	d.idle()
	hasnt(t, d.p, "Enter accepts")
	fake.called(subscribed, "session_follow", status, "status", show)

	// It was turned off while there was no connection.
	fake.stop(conn)
	d.until("reconnecting…")
	fake = startFake(t, "1", map[string]string{
		wire.MethodSessionFollow: `{"folded":null,"plugins":[]}`, wire.MethodStatus: rexUp,
	})
	<-fake.conns
	d.until("Reading the session…")
	hasnt(t, d.p, "Changes")
}
