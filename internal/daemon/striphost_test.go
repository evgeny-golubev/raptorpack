package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// stripPlayer makes the plugin crabs the test's player, as a pane plugin that
// needs the tab.
func stripPlayer(t *testing.T, p paths.Paths) {
	t.Helper()
	manifest := "name = \"crabs\"\nprotocol = 1\ntitle = \"Crabs\"\ncommand = [\"player\"]\nplace = \"pane\"\nneeds = [\"tab\"]\n"
	uiMust(t, os.MkdirAll(p.Plugin("crabs"), 0o700), os.WriteFile(filepath.Join(p.Plugin("crabs"), "plugin.toml"), []byte(manifest), 0o600))
}

// stripHostTrial is a strip trial in the tab "editor" with the panes a and b,
// whose strips run the player.
type stripHostTrial struct {
	*stripTrial
	s                  *rextest.Server
	session, tab, a, b string
}

func startStripHosts(t *testing.T) *stripHostTrial {
	t.Helper()
	p := pluginIsolate(t)
	s := rextest.New(t)
	session := s.AddSession("work")
	tab, a := s.AddTab(session, "editor")
	b := s.AddSplit(a)
	d := startStrips(t, s, p)
	stripPlayer(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	d.hosts.daemon = ctx
	t.Cleanup(func() {
		cancel()
		if !waitFor(d.hosts.running, 10*time.Second) {
			t.Error("a plugin still runs")
		}
	})
	return &stripHostTrial{stripTrial: d, s: s, session: session, tab: tab, a: a, b: b}
}

// withStrip gives the agent in a its strip.
func (d *stripHostTrial) withStrip() string {
	d.side.t.Helper()
	d.s.SetProcess(d.a, stripAgent(7))
	d.look(d.a)
	strip := d.own(d.tab)
	if strip == "" || !d.hosts.has(strip) {
		d.side.t.Fatalf("strip %q runs no plugin", strip)
	}
	return strip
}

func (d *stripHostTrial) host(block string) *stripHost {
	d.hosts.mu.Lock()
	defer d.hosts.mu.Unlock()
	return d.hosts.hosts[block]
}

// stripPaneTrial is what a strip's pane knows from its events.
type stripPaneTrial struct {
	t      *testing.T
	came   <-chan wire.Event
	events int
	rows   wire.StripRows
	render plugin.Render

	// Only for a pane without a socket.
	hosts *stripHosts
	c     *client
	end   func()
}

// attach connects the strip's pane without a socket.
func (d *stripHostTrial) attach(block string, cols, rows int) *stripPaneTrial {
	t := d.side.t
	c := &client{hello: wire.Hello{Block: block}, log: d.log, queue: make(chan []byte, 1000)}
	ctx, cancel := context.WithCancel(context.Background())
	came := make(chan wire.Event, 1000)
	converted := make(chan struct{})
	go func() {
		defer close(converted)
		for {
			select {
			case <-ctx.Done():
				return
			case line := <-c.queue:
				var m wire.Message
				if json.Unmarshal(line, &m) != nil || m.Event == "" {
					t.Errorf("not an event: %s", line)
					continue
				}
				came <- wire.Event{Name: m.Event, Data: m.Data}
			}
		}
	}()
	pane := &stripPaneTrial{t: t, came: came, hosts: d.hosts, c: c, end: func() { cancel(); c.calls.Wait(); <-converted }}
	t.Cleanup(pane.end)
	if !d.hosts.attach(ctx, c, "crabs", plugin.Resize{Cols: cols, Rows: rows}) {
		t.Fatalf("pane %s not attached", block)
	}
	return pane
}

func (p *stripPaneTrial) send(m plugin.Message) bool { return p.hosts.toPlugin(p.c, m) }

func (p *stripPaneTrial) take(e wire.Event) {
	p.t.Helper()
	if e.Name != wire.EventStripRows {
		p.t.Fatalf("event %s", e.Name)
	}
	p.events++
	p.rows, p.render = wire.StripRows{}, plugin.Render{}
	uiMust(p.t, json.Unmarshal(e.Data, &p.rows))
	if len(p.rows.Render) > 0 {
		uiMust(p.t, json.Unmarshal(p.rows.Render, &p.render))
	}
}

func (p *stripPaneTrial) until(what string, ok func() bool) {
	p.t.Helper()
	for late := time.After(20 * time.Second); !ok(); {
		select {
		case e, open := <-p.came:
			if !open {
				p.t.Fatalf("the connection ended before: %s", what)
			}
			p.take(e)
		case <-late:
			p.t.Fatalf("not in time: %s; rows %+v, %s", what, p.rows, p.render.Rows)
		}
	}
}

// lines are those that the plugin got, of one type.
func (p *stripPaneTrial) lines(kind string) []string {
	var found []string
	for _, row := range p.render.Rows {
		if strings.HasPrefix(row[0].Text, `{"type":"`+kind+`"`) {
			found = append(found, row[0].Text)
		}
	}
	return found
}

func (p *stripPaneTrial) gets(line string) {
	p.t.Helper()
	p.until("it gets "+line, func() bool {
		return slices.ContainsFunc(p.render.Rows, func(r plugin.Row) bool { return r[0].Text == line })
	})
}

// shownPID is the plugin's process in the rows, or 0.
func (p *stripPaneTrial) shownPID() int {
	if len(p.render.Footer) != 1 {
		return 0
	}
	pid, _ := strconv.Atoi(p.render.Footer[0].Text)
	return pid
}

func (p *stripPaneTrial) pid() int {
	p.t.Helper()
	p.until("rows", func() bool { return p.shownPID() != 0 })
	return p.shownPID()
}

// drain takes the events that came, without waiting.
func (p *stripPaneTrial) drain() {
	p.t.Helper()
	for {
		select {
		case e := <-p.came:
			p.take(e)
		default:
			return
		}
	}
}

func lastOf(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

func TestStripHostLifetime(t *testing.T) {
	d := startStripHosts(t)
	d.look()
	if d.hosts.has(d.a) || d.hosts.has(d.b) {
		t.Error("a plugin runs without a strip")
	}
	d.s.SetProcess(d.b, stripAgent(7))
	d.look(d.b)
	strip := d.own(d.tab)
	if !d.hosts.has(strip) {
		t.Fatal("the strip's plugin doesn't run")
	}
	pane := d.attach(strip, 80, 4)
	pane.gets(`{"type":"resize","cols":80,"rows":4}`)
	pane.gets(`{"type":"visible","visible":true}`)
	pane.until("its tab", func() bool { return strings.Contains(lastOf(pane.lines("tab")), `"block":"`+d.b+`","agent":"claude"`) })
	if tab := lastOf(pane.lines("tab")); strings.Contains(tab, strip) {
		t.Errorf("the strip is in its tab: %s", tab)
	}
	pid := pane.pid()

	sidecarShell(d.s, d.b)
	d.look()
	if d.hosts.has(strip) {
		t.Error("the plugin runs after its strip closed")
	}
	pluginGone(t, pid)
	pane.until("no rows", func() bool { return pane.rows.Render == nil })
}

func TestStripHostWithoutTheTabNeed(t *testing.T) {
	d := startStripHosts(t)
	manifest := "name = \"crabs\"\nprotocol = 1\ntitle = \"Crabs\"\ncommand = [\"player\"]\nplace = \"pane\"\n"
	uiMust(t, os.WriteFile(filepath.Join(d.side.p.Plugin("crabs"), "plugin.toml"), []byte(manifest), 0o600))
	strip := d.withStrip()
	d.s.Focus(d.a)
	pane := d.attach(strip, 80, 4)
	pane.gets(`{"type":"visible","visible":true}`)
	info := d.host(strip).info
	info.mu.Lock()
	defer info.mu.Unlock()
	if len(info.agents) != 0 {
		t.Errorf("the agents' sessions read: %v", info.agents)
	}
}

func TestStripHostOfAPluginTurnedOffWhileItsStripStays(t *testing.T) {
	d := startStripHosts(t)
	strip := d.withStrip()
	d.s.Refuse("block.close", strip, rex.CodeConflict)
	d.side.config("[sidecar]\nauto_show = false\n")
	d.look(d.a)
	if d.own(d.tab) != strip || d.hosts.has(strip) {
		t.Errorf("strip %q, its plugin runs: %v", d.own(d.tab), d.hosts.has(strip))
	}
}

func TestStripHostClosedByTheUser(t *testing.T) {
	d := startStripHosts(t)
	strip := d.withStrip()
	pid := d.attach(strip, 80, 4).pid()
	d.s.ClosePane(strip)
	d.look(d.a)
	if d.hosts.has(strip) {
		t.Error("the plugin runs after the user closed its strip")
	}
	pluginGone(t, pid)
}

func TestStripHostFollowsTheActiveTab(t *testing.T) {
	d := startStripHosts(t)
	_, other := d.s.AddTab(d.session, "other")
	strip := d.withStrip()
	pane := d.attach(strip, 80, 4)
	pane.gets(`{"type":"resize","cols":80,"rows":4}`)
	hidden, shown := `{"type":"visible","visible":false}`, `{"type":"visible","visible":true}`
	if got := pane.lines("visible"); !slices.Equal(got, []string{hidden}) || len(pane.lines("tab")) != 0 {
		t.Errorf("shown behind another tab: %s", pane.render.Rows)
	}
	visible := func(what string, want ...string) {
		t.Helper()
		pane.until(what, func() bool { return slices.Equal(pane.lines("visible"), want) })
	}
	d.s.Focus(d.a)
	visible("shown", hidden, shown)
	pane.until("its tab", func() bool { return len(pane.lines("tab")) == 1 })
	d.s.Focus(other)
	visible("hidden", hidden, shown, hidden)
	d.s.Focus(d.b)
	visible("shown again", hidden, shown, hidden, shown)
}

func TestStripHostFocusesInItsTabOnly(t *testing.T) {
	d := startStripHosts(t)
	_, elsewhere := d.s.AddTab(d.session, "other")
	d.s.Focus(d.a)
	strip := d.withStrip()
	h := d.host(strip)
	d.hosts.received(h, plugin.Focus{Block: d.b})
	eventually(t, "the focus", func() bool { return len(d.s.Calls("session.focus_block")) == 1 })
	if got := d.s.Calls("session.focus_block")[0]; got.BlockID != d.b || got.SessionID != d.session {
		t.Errorf("focused %+v", got)
	}
	d.hosts.received(h, plugin.Focus{Block: elsewhere})
	eventually(t, "the refusal", func() bool { return strings.Contains(d.side.logs.String(), errNotInTab.Error()) })
	if got := d.s.Calls("session.focus_block"); len(got) != 1 {
		t.Errorf("focused %+v", got)
	}
}

func TestStripHostFocusesOnceAtATime(t *testing.T) {
	d := startStripHosts(t)
	d.s.Focus(d.a)
	strip := d.withStrip()
	h := d.host(strip)
	asked, answer := make(chan struct{}), make(chan struct{})
	d.s.BeforeAnswer("session.focus_block", func() { close(asked); <-answer })
	d.hosts.received(h, plugin.Focus{Block: d.b})
	<-asked
	for _, block := range []string{d.a, d.b, d.a} {
		d.hosts.received(h, plugin.Focus{Block: block})
	}
	close(answer)
	eventually(t, "the focuses", func() bool {
		d.hosts.mu.Lock()
		defer d.hosts.mu.Unlock()
		return h.focusTo == nil
	})
	if got := d.s.Calls("session.focus_block"); len(got) != 2 || got[1].BlockID != d.a {
		t.Errorf("focused %+v", got)
	}

	asked, answer = make(chan struct{}), make(chan struct{})
	d.s.BeforeAnswer("session.focus_block", func() { close(asked); <-answer })
	defer close(answer)
	d.hosts.received(h, plugin.Focus{Block: d.b})
	<-asked
	d.hosts.stop(strip)
	if !waitFor(d.hosts.running, 2*time.Second) { // less than a call to Rex may take
		t.Error("the focus goes on after its plugin ended")
	}
}

func TestStripHostCrash(t *testing.T) {
	d := startStripHosts(t)
	strip := d.withStrip()
	pane := d.attach(strip, 80, 4)
	pane.until("its tab", func() bool { return len(pane.lines("tab")) == 1 })
	pid := pane.pid()
	pane.send(plugin.Key{Key: "c"})
	pane.until("the error", func() bool { return pane.rows.Error == "it broke" && !pane.rows.Stopped })
	pane.until("the next one's rows", func() bool {
		return pane.rows.Error == "" && pane.shownPID() != pid && len(pane.lines("tab")) == 1
	})
	if init := pane.lines("init"); len(init) != 1 || !strings.Contains(init[0], `"cols":80,"rows":4`) {
		t.Errorf("started again with %s", init)
	}
	pluginGone(t, pid)

	d.hosts.crashed(d.host(strip), "for good", true)
	pane.until("stopped", func() bool { return pane.rows.Error == "for good" && pane.rows.Stopped })
	_, other := d.s.AddTab(d.session, "other")
	pane.gets(`{"type":"visible","visible":false}`)
	d.s.Focus(other)
	d.s.Focus(d.a)
	pane.until("started again", func() bool { return pane.rows.Error == "" && !pane.rows.Stopped })
}

func TestStripHostTooMuchToShow(t *testing.T) {
	d := startStripHosts(t)
	strip := d.withStrip()
	pane := d.attach(strip, 80, 4)
	pid := pane.pid()
	pane.send(plugin.Key{Key: "h"})
	pane.until("the error", func() bool { return pane.rows.Error == "this plugin has too much to show" })
	if pane.rows.Stopped || pane.shownPID() != pid {
		t.Errorf("stopped %v, rows of %d instead of the last ones", pane.rows.Stopped, pane.shownPID())
	}
	pane.send(plugin.Key{Key: "j"})
	pane.until("rows again", func() bool { return pane.rows.Error == "" && len(pane.lines("key")) > 0 })
}

func TestStripHostPluginNotFound(t *testing.T) {
	d := startStripHosts(t)
	d.hosts.find = func(string) (plugin.Plugin, error) { return plugin.Plugin{}, errors.New("no plugin crabs") }
	strip := d.withStrip()
	pane := d.attach(strip, 80, 4)
	pane.until("the error", func() bool { return pane.rows.Error == "no plugin crabs" })
	if pane.rows.Stopped || pane.rows.Render != nil || d.host(strip).host != nil {
		t.Errorf("rows %+v, a host %v", pane.rows, d.host(strip).host != nil)
	}
	if !pane.send(plugin.Key{Key: "k"}) || !pane.send(plugin.Resize{Cols: 81, Rows: 2}) {
		t.Error("the pane can't send without a plugin")
	}
}

func TestStripPaneAttachAndReconnect(t *testing.T) {
	d := startStripHosts(t)
	strip := d.withStrip()
	d.hosts.stop(strip) // as for a strip that the strips haven't found yet
	first := d.attach(strip, 80, 4)
	first.until("rows", func() bool { return first.events == 1 })
	if !reflect.DeepEqual(first.rows, wire.StripRows{}) || !d.hosts.attachedAs(strip, "crabs") {
		t.Errorf("before its plugin runs: %+v", first.rows)
	}
	d.look(d.a)
	pid := first.pid()
	if init := first.lines("init"); len(init) != 1 || !strings.Contains(init[0], `"cols":80,"rows":4`) {
		t.Errorf("started with %s", init)
	}
	if !first.send(plugin.Key{Key: "one"}) {
		t.Error("a key refused")
	}
	first.gets(`{"type":"key","key":"one"}`)

	second := d.attach(strip, 80, 4)
	second.until("the last rows at once", func() bool { return len(second.lines("key")) == 1 })
	if second.shownPID() != pid {
		t.Errorf("rows of %d", second.shownPID())
	}
	if first.send(plugin.Key{Key: "old"}) {
		t.Error("the old connection still sends")
	}
	oldSender := make(chan struct{})
	go func() { first.c.calls.Wait(); close(oldSender) }()
	select {
	case <-oldSender:
	case <-time.After(10 * time.Second):
		t.Error("the old connection's sender still runs")
	}
	if !second.send(plugin.Click{ID: "row"}) || !second.send(plugin.Resize{Cols: 81, Rows: 4}) {
		t.Error("the new connection can't send")
	}
	second.gets(`{"type":"click","id":"row"}`)
	second.gets(`{"type":"resize","cols":81,"rows":4}`)
	second.send(plugin.Resize{Cols: 1 << 30, Rows: -1})
	second.gets(`{"type":"resize","cols":1000,"rows":0}`)
	other := &client{hello: wire.Hello{Block: strip}, log: d.log, queue: make(chan []byte, 1)}
	if d.hosts.attach(testContext(t), other, "other", plugin.Resize{Cols: 80, Rows: 4}) {
		t.Error("attached as another plugin's pane")
	}
	first.end()
	if !d.hosts.attachedAs(strip, "crabs") || !second.send(plugin.Key{Key: "two"}) {
		t.Error("the old connection's end took the new one's place")
	}
	second.gets(`{"type":"key","key":"two"}`)
	if first.drain(); len(first.lines("click")) != 0 {
		t.Errorf("the old connection got %s", first.render.Rows)
	}
	second.end()
	if d.hosts.attachedAs(strip, "crabs") {
		t.Error("still attached")
	}
}

func TestStripKeepsThreeRows(t *testing.T) {
	d := startStripHosts(t)
	strip := d.withStrip()
	eventually(t, "the first share", func() bool { return len(d.s.Calls("session.resize_pane")) == 1 })
	pane := d.attach(strip, 80, 2)
	d.update(testContext(t))
	eventually(t, "a larger share", func() bool { return len(d.s.Calls("session.resize_pane")) == 2 })
	var got map[string]any
	uiMust(t, json.Unmarshal(d.s.Calls("session.resize_pane")[1].Payload, &got))
	want := stripShareFor(2)
	if got["ratio"] != want || got["after_block_id"] != strip || got["before_block_id"] != d.a {
		t.Errorf("resized %v, want the share %v", got, want)
	}
	pane.send(plugin.Resize{Cols: 80, Rows: 3})
	d.update(testContext(t))
	pane.send(plugin.Resize{Cols: 80, Rows: 2}) // as when the user dragged it smaller
	d.update(testContext(t))
	sharesSettled(t)
	if n := len(d.s.Calls("session.resize_pane")); n != 2 {
		t.Errorf("%d resizes", n)
	}
	if d.hosts.share(strip) != want {
		t.Errorf("the share is %v", d.hosts.share(strip))
	}
}

func TestStripKeepsThreeRowsFromItsFirstShare(t *testing.T) {
	d := startStripHosts(t)
	d.s.BeforeAnswer("session.disown_block", func() {
		for block, p := range d.ui.panes(d.instance) {
			if p.Plugin == "crabs" {
				d.attach(block, 80, 2)
			}
		}
	})
	d.withStrip()
	sharesSettled(t)
	resizes := d.s.Calls("session.resize_pane")
	if len(resizes) == 0 {
		t.Fatal("no share set")
	}
	for _, call := range resizes {
		var got map[string]any
		uiMust(t, json.Unmarshal(call.Payload, &got))
		if got["ratio"] != stripShareFor(2) {
			t.Errorf("resized %v, want the share %v", got, stripShareFor(2))
		}
	}
}

func TestStripFoundThroughItsPane(t *testing.T) {
	d := startStripHosts(t)
	d.connected = d.hosts.attachedAs
	d.look()
	d.s.SetProcess(d.a, stripAgent(7))
	eventually(t, "the agent", func() bool { return len(d.model.status().Agents) == 1 })
	d.s.BeforeAnswer("session.new_split", d.s.DropConnections)
	d.update(testContext(t))
	eventually(t, "the reconnect", func() bool {
		return len(d.s.Calls("session.bootstrap")) == 2 && d.model.status().Rex.Connected
	})
	d.look(d.a)
	strip := ""
	for _, b := range sidecarWindow(t, d.s, d.a).Layers[0].Blocks {
		if b.Label == "Crabs" {
			strip = b.BlockID
		}
	}
	if strip == "" || d.hosts.has(strip) {
		t.Fatalf("strip %q before its pane attached", strip)
	}
	ctx, cancel := context.WithCancel(testContext(t))
	other := &client{hello: wire.Hello{Block: strip}, log: d.log, queue: make(chan []byte, 100)}
	t.Cleanup(func() { cancel(); other.calls.Wait() })
	if !d.hosts.attach(ctx, other, "other", plugin.Resize{Cols: 80, Rows: 4}) {
		t.Fatal("a pane that runs no plugin yet refused")
	}
	d.look(d.a)
	if d.own(d.tab) != "" || d.hosts.has(strip) {
		t.Errorf("taken as the strip of another plugin: ui.json has %+v", d.ui.data)
	}
	pane := d.attach(strip, 80, 4)
	d.look(d.a)
	if d.own(d.tab) != strip || !d.hosts.has(strip) {
		t.Errorf("not found: ui.json has %+v", d.ui.data)
	}
	pane.pid()
}

// stripShareFor is the share for a strip of these rows, reckoned as the daemon
// does, since a constant expression would be exact.
func stripShareFor(rows int) float64 { return 1 - (1-stripAbove)*minStripRows/float64(rows) }

func TestStripShare(t *testing.T) {
	above := stripAbove
	for _, c := range []struct {
		share float64
		rows  int
		want  float64
	}{
		{above, 0, above},
		{above, 3, above},
		{above, 1, stripShareFor(1)},
		{above, 2, stripShareFor(2)},
		{stripShareFor(1), 2, stripShareFor(1)}, // already larger
	} {
		s := &stripHosts{woken: make(chan struct{}, 1)}
		h := &stripHost{share: c.share}
		if s.resized(h, plugin.Resize{Cols: 80, Rows: c.rows}); h.share != c.want || h.shareDue != (c.want != c.share) {
			t.Errorf("%v with %d rows: %v, due %v", c.share, c.rows, h.share, h.shareDue)
		}
	}
}

func TestSidecarWithoutPanePlugins(t *testing.T) {
	d := newPluginTrial(t)
	stripPlayer(t, d.paths)
	d.plugins.enable([]string{"echo", "crabs"})
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	if got := d.side.list().Plugins; !reflect.DeepEqual(got, []wire.PluginTab{{Name: "echo", Title: "The echo"}}) {
		t.Errorf("tabs %+v", got)
	}
}

func TestSidecarWithAPanePluginInstalledLater(t *testing.T) {
	d := newPluginTrial(t)
	d.plugins.enable([]string{"echo", "crabs"})
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	stripPlayer(t, d.paths)
	d.side.show(wire.PluginShow{Plugin: "crabs", Cols: 40, Rows: 5})
	if got := d.side.list().Plugins; d.side.used() || !reflect.DeepEqual(got, []wire.PluginTab{{Name: "echo", Title: "The echo"}}) {
		t.Errorf("tabs %+v, a plugin runs: %v", got, d.side.used())
	}
}

func TestStripPaneInTheDaemon(t *testing.T) {
	p := pluginIsolate(t)
	s := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	_, a := s.AddTab(s.AddSession("work"), "editor")
	s.SetProcess(a, program(os.Getpid(), "claude", "/src"))
	uiMust(t, os.MkdirAll(p.Config, 0o700), os.WriteFile(p.Settings(), []byte(stripConfig), 0o600))
	stripPlayer(t, p)
	ended := start(t, p, "1", false)
	strip := ""
	eventually(t, "a strip", func() bool {
		for block, pane := range sidecarPanes(t, p) {
			if pane.Plugin == "crabs" {
				strip = block
			}
		}
		return strip != ""
	})

	ctx := testContext(t)
	refused := func(c *wire.Client, method string, params any) {
		t.Helper()
		if failed, ok := errors.AsType[*wire.Error](c.Call(ctx, method, params, nil)); !ok || failed.Code != wire.CodeBadParams {
			t.Errorf("%s %+v: %v", method, params, failed)
		}
	}
	refused(dial(t, p.Socket(), "pane"), wire.MethodStripAttach, wire.StripAttach{Plugin: "crabs"})
	first := hook(t, p.Socket(), strip)
	refused(first, wire.MethodStripKey, plugin.Key{Key: "k"})
	refused(first, wire.MethodStripAttach, wire.StripAttach{Cols: 80, Rows: 4})
	uiMust(t, first.Call(ctx, wire.MethodStripAttach, wire.StripAttach{Plugin: "crabs", Cols: 80, Rows: 4}, nil))
	pane := &stripPaneTrial{t: t, came: first.Events()}
	pid := pane.pid()
	uiMust(t,
		first.Call(ctx, wire.MethodStripKey, plugin.Key{Key: "k"}, nil),
		first.Call(ctx, wire.MethodStripClick, plugin.Click{ID: "row"}, nil),
		first.Call(ctx, wire.MethodStripResize, plugin.Resize{Cols: 81, Rows: 4}, nil),
	)
	pane.gets(`{"type":"key","key":"k"}`)
	pane.gets(`{"type":"click","id":"row"}`)
	pane.gets(`{"type":"resize","cols":81,"rows":4}`)

	first.Close()
	second := hook(t, p.Socket(), strip)
	uiMust(t, second.Call(ctx, wire.MethodStripAttach, wire.StripAttach{Plugin: "crabs", Cols: 81, Rows: 4}, nil))
	again := &stripPaneTrial{t: t, came: second.Events()}
	again.until("the last rows", func() bool { return len(again.lines("click")) == 1 })
	if again.shownPID() != pid {
		t.Errorf("rows of %d after a reconnect, want %d", again.shownPID(), pid)
	}
	uiMust(t, second.Call(ctx, methodStop, nil, nil), result(t, "the daemon's end", ended))
	pluginGone(t, pid)
}
