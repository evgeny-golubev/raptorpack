package pane

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// newStrip is a pond's strip without a daemon, whose calls stay in pane.calls.
func newStrip(t *testing.T, width, height int) *pane {
	t.Helper()
	p := &pane{content: &pluginStrip{name: "pond"}, client: &wire.Client{}, calling: true}
	p.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return p
}

func stripRows(t *testing.T, rows wire.StripRows) wire.Event {
	t.Helper()
	return wire.Event{Name: wire.EventStripRows, Data: encode(t, rows)}
}

func rendered(t *testing.T, rows ...plugin.Row) wire.StripRows {
	t.Helper()
	return wire.StripRows{Render: encode(t, plugin.Render{Rows: rows})}
}

func stripCalled(t *testing.T, p *pane, want ...string) {
	t.Helper()
	var got []string
	for _, c := range p.calls {
		got = append(got, c.method+" "+string(encode(t, c.params)))
	}
	p.calls = nil
	if !slices.Equal(got, want) {
		t.Errorf("called\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPluginStripRows(t *testing.T) {
	p := newStrip(t, 21, 3)
	stripCalled(t, p, `strip_attach {"plugin":"pond","cols":20,"rows":3}`)
	if got := screen(t, p); !slices.Equal(got, []string{"", "", ""}) {
		t.Errorf("before the first rows: %q", got)
	}

	p.Update(stripRows(t, rendered(t,
		plugin.Row{{Text: "sky", Fg: "#010203", Bg: "#0405ff"}, {Text: " sand", Style: "error"}},
		plugin.Row{{Text: "two"}}, plugin.Row{{Text: "three"}}, plugin.Row{{Text: "four, cut"}},
	)))
	if got := screen(t, p); !slices.Equal(got, []string{"sky sand", "two", "three"}) {
		t.Errorf("rows %q", got)
	}
	if picture := p.View().Content; !strings.Contains(picture, "\x1b[38;2;1;2;3;48;2;4;5;255msky\x1b[m\x1b[31m sand\x1b[m") {
		t.Errorf("colours %q", picture)
	}
	wheel(p, tea.MouseWheelDown)
	has(t, p, "sky")

	p.Update(tea.WindowSizeMsg{Width: 21, Height: 3})
	stripCalled(t, p)
	p.Update(tea.WindowSizeMsg{Width: 31, Height: 4})
	stripCalled(t, p, `strip_resize {"cols":30,"rows":4}`)
	has(t, p, "four, cut")

	// A notice covers the bottom rows, and the daemon is still told all of them.
	p.Update(answerMsg{client: p.client, call: call{method: wire.MethodStripKey}, err: &wire.Error{Code: wire.CodeBadParams, Message: "no"}})
	p.calling = true
	has(t, p, "The daemon says: no")
	has(t, p, "sky sand")
	stripCalled(t, p)

	p.Update(stripRows(t, wire.StripRows{}))
	hasnt(t, p, "sky")
	if p.notice != "The daemon says: no" {
		t.Errorf("empty rows gave the notice %q", p.notice)
	}
}

func TestPluginStripError(t *testing.T) {
	p := newStrip(t, 41, 4)
	p.Update(stripRows(t, rendered(t, plugin.Row{{Text: "crabs"}})))
	failed := rendered(t, plugin.Row{{Text: "crabs"}})
	failed.Error = "pond: ended with exit status 2"
	p.Update(stripRows(t, failed))
	if got := screen(t, p); !slices.Equal(got, []string{"pond: ended with exit status 2", "", "", ""}) {
		t.Errorf("error %q", got)
	}
	if !strings.Contains(p.View().Content, "\x1b[31mpond: ended") {
		t.Errorf("not red: %q", p.View().Content)
	}

	failed.Stopped = true
	p.Update(stripRows(t, failed))
	want := []string{"pond: ended with exit status 2", "", "To start it again, show another tab and", "then this one."}
	if got := screen(t, p); !slices.Equal(got, want) {
		t.Errorf("stopped %q", got)
	}

	p.Update(stripRows(t, rendered(t, plugin.Row{{Text: "crabs again"}})))
	has(t, p, "crabs again")
	hasnt(t, p, "exit status")
}

func TestPluginStripClicksAndKeys(t *testing.T) {
	p := newStrip(t, 21, 3)
	p.calls = nil
	p.Update(stripRows(t, rendered(t,
		plugin.Row{{Text: "  "}, {Text: "crab", ID: "b1"}, {Text: " "}, {Text: "job", ID: "b2"}},
	)))
	press(p, 3, 0)
	press(p, 7, 0)
	press(p, 8, 0)
	press(p, 0, 0)  // no ID
	press(p, 3, 1)  // no row
	press(p, 20, 0) // the empty last column
	p.Update(tea.MouseClickMsg{X: 3, Y: 0, Button: tea.MouseRight})
	keys(p, "j", "tab", "enter")
	stripCalled(t, p,
		`strip_click {"id":"b1"}`, `strip_click {"id":"b2"}`, `strip_click {"id":"b2"}`,
		`strip_key {"key":"j"}`, `strip_key {"key":"tab"}`, `strip_key {"key":"enter"}`)
}

// TestPluginStripConnection keeps the last picture while the daemon is gone,
// and attaches again on the next connection.
func TestPluginStripConnection(t *testing.T) {
	testenv.Isolate(t)
	fake := startFake(t, "1", map[string]string{})
	d := drive(t, &pluginStrip{name: "pond"}, wire.EventStatus)
	conn := <-fake.conns
	fake.called(`subscribe {"event":"status_changed"}`)
	d.untilTrue("connected", func() bool { return d.p.client != nil })
	d.idle()
	fake.called(`strip_attach {"plugin":"pond","cols":60,"rows":60}`)

	send(conn, wire.Message{Event: wire.EventStripRows, Data: encode(t, rendered(t, plugin.Row{{Text: "crab", ID: "b1"}}))})
	d.until("crab")
	d.update(tea.MouseClickMsg{X: 1, Y: 0, Button: tea.MouseLeft})
	d.idle()
	fake.called(`strip_click {"id":"b1"}`)

	fake.stop(conn)
	d.until("reconnecting…")
	has(t, d.p, "crab")
	fake = startFake(t, "1", map[string]string{})
	<-fake.conns
	d.untilTrue("connected again", func() bool { return d.p.client != nil })
	d.idle()
	fake.called(`subscribe {"event":"status_changed"}`, `strip_attach {"plugin":"pond","cols":60,"rows":60}`)
	has(t, d.p, "crab")
}
