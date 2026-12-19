package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// stripConfig turns the pane plugin crabs on, and the sidecars' auto-show off.
const stripConfig = "plugins = [\"crabs\"]\n[sidecar]\nauto_show = false\n"

// stripTrial is a daemon's strips beside its sidecars on a fake Rex, without their
// own loops: look has both catch up.
type stripTrial struct {
	*strips
	side *sidecarTrial
}

func startStrips(t *testing.T, s *rextest.Server, p paths.Paths) *stripTrial {
	t.Helper()
	side := startSidecars(t, s, p)
	stripInstall(t, p, "crabs", "Crabs", "pane")
	if _, err := os.Stat(p.Settings()); err != nil {
		side.config(stripConfig)
	}
	strip := newStrips(side.sidecars, "/bin/raptorpack", p, make(chan struct{}, 1))
	strip.opener.settle = time.Millisecond
	strip.connected = func(block, _ string) bool { return side.programs[block] }
	return &stripTrial{strips: strip, side: side}
}

func stripInstall(t *testing.T, p paths.Paths, name, title, place string) {
	t.Helper()
	folder := p.Plugin(name)
	manifest := fmt.Sprintf("name = %q\nprotocol = 1\ntitle = %q\ncommand = [\"./run\"]\nplace = %q\n", name, title, place)
	uiMust(t, os.MkdirAll(folder, 0o700),
		os.WriteFile(filepath.Join(folder, "plugin.toml"), []byte(manifest), 0o600),
		os.WriteFile(filepath.Join(folder, "run"), []byte("#!/bin/sh\n"), 0o700))
}

// look waits until the model has these agents, and then updates the sidecars and
// the strips twice, since the second time must change nothing.
func (d *stripTrial) look(agents ...string) {
	d.side.t.Helper()
	d.side.look(agents...)
	d.update(testContext(d.side.t))
	d.update(testContext(d.side.t))
}

// own is the strip that ui.json has for the tab, when Rex still has it too.
func (d *stripTrial) own(tab string) string { return d.recorded(tab, true) }

func (d *stripTrial) sidecar(tab string) string { return d.recorded(tab, false) }

func (d *stripTrial) recorded(tab string, strip bool) string {
	d.side.t.Helper()
	found := ""
	for block, p := range sidecarPanes(d.side.t, d.side.p) {
		if p.Tab == tab && (p.Plugin != "") == strip && sidecarWindow(d.side.t, d.side.rex, block).WindowID != "" {
			found = block
		}
	}
	return found
}

func (d *stripTrial) expectCalls(what string, opened, closed int) {
	d.side.t.Helper()
	d.side.expectCalls(what, opened, closed)
}

func (d *stripTrial) refused(q wire.StripToggle, code, message string) {
	d.side.t.Helper()
	if _, failed := d.toggle(testContext(d.side.t), q); failed == nil || failed.Code != code || !strings.Contains(failed.Message, message) {
		d.side.t.Errorf("toggle %+v: %v, want %s with %q", q, failed, code, message)
	}
}

// sharesSettled waits until no pane's share is still being set. An update
// starts those goroutines before it returns, so this covers all it decided on.
func sharesSettled(t *testing.T) {
	t.Helper()
	eventually(t, "the shares set", func() bool {
		for buf := make([]byte, 1<<16); ; buf = make([]byte, 2*len(buf)) {
			if n := runtime.Stack(buf, true); n < len(buf) {
				return !bytes.Contains(buf[:n], []byte(").settleShare("))
			}
		}
	})
}

// stripDrag sets a share as the user, or Rex.app evening out a tab, does.
func stripDrag(t *testing.T, s *rextest.Server, session, before, after string, share float64) {
	t.Helper()
	ctx := testContext(t)
	c, err := rex.Dial(ctx, s.Socket)
	uiMust(t, err)
	defer c.Close()
	_, err = c.Call(ctx, "session.attach", map[string]any{"session_id": session}, nil)
	uiMust(t, err)
	_, err = c.Call(ctx, "session.resize_pane", map[string]any{
		"session_id": session, "direction": "vertical", "before_block_id": before, "after_block_id": after, "ratio": share,
	}, nil)
	uiMust(t, err)
}

func stripAgent(pid int) rex.Process { return program(pid, "claude", "/src") }

func TestStripComesAndGoesWithTheAgents(t *testing.T) {
	s, p, session, tab, a, b := sidecarTab1(t)
	d := startStrips(t, s, p)
	d.look()
	d.expectCalls("without an agent", 0, 0)
	top := sidecarWindow(t, s, a).Top()

	s.SetProcess(b, stripAgent(7))
	d.look(b)
	d.expectCalls("an agent", 1, 0)
	strip := d.own(tab)
	split := openPayload(t, s, "session.new_split")
	block := split["layout"].(map[string]any)["block"].(map[string]any)
	options := block["options"].(map[string]any)
	command := options["command"].([]any)
	if split["session_id"] != session || split["anchor_id"] != top || split["direction"] != "vertical" || split["side"] != "after" ||
		split["ratio"] != stripAbove || split["focus"] != false || block["label"] != "Crabs" || options["cwd"] != p.Home ||
		!slices.Equal(command[len(command)-3:], []any{"pane", "plugin", "crabs"}) {
		t.Errorf("split %v", split)
	}
	if got := sidecarPanes(t, p)[strip]; got != (uiPane{Session: session, Tab: tab, Label: "Crabs", Plugin: "crabs"}) {
		t.Errorf("recorded %+v", got)
	}
	if root := sidecarWindow(t, s, strip).Layers[0].Layout.Split; root.Direction != rex.SplitVertical || root.After.BlockID != strip {
		t.Errorf("layout %+v", root)
	}
	eventually(t, "the share", func() bool { return len(s.Calls("session.resize_pane")) == 1 })
	if got := openPayload(t, s, "session.resize_pane"); got["direction"] != "vertical" || got["before_block_id"] != a ||
		got["after_block_id"] != strip || got["ratio"] != stripAbove {
		t.Errorf("resize %v", got)
	}

	s.SetProcess(a, stripAgent(8))
	d.look(a, b)
	sidecarShell(s, b)
	d.look(a)
	d.expectCalls("another agent", 1, 0)
	s.ClosePane(a)
	d.look()
	d.expectCalls("the last agent's pane closed", 1, 1)
	if d.own(tab) != "" || len(sidecarPanes(t, p)) != 0 {
		t.Error("the strip is still there")
	}
}

// Each strip spans the tab, also when they open in one update.
func TestStripsOfTwoPanePlugins(t *testing.T) {
	s, p, _, _, a, b := sidecarTab1(t)
	d := startStrips(t, s, p)
	stripInstall(t, p, "fish", "Fish", "pane")
	d.side.config("plugins = [\"crabs\", \"fish\"]\n[sidecar]\nauto_show = false\n")
	s.SetProcess(b, stripAgent(7))
	d.look(b)
	d.expectCalls("two strips", 2, 0)
	var bottom []string
	for n := sidecarWindow(t, s, a).Layers[0].Layout; n.Split != nil && n.Split.Direction == rex.SplitVertical; n = n.Split.Before {
		bottom = append(bottom, n.Split.After.BlockID)
	}
	recorded := sidecarPanes(t, p)
	if len(bottom) != 2 || recorded[bottom[0]].Plugin == "" || recorded[bottom[1]].Plugin == "" {
		t.Errorf("below the tab's panes: %v, recorded %+v", bottom, recorded)
	}
}

func TestStripOnlyOfAnEnabledPanePlugin(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	stripInstall(t, p, "tabbed", "Tabbed", "tab")
	d.side.config("plugins = [\"tabbed\", \"missing\"]\n[sidecar]\nauto_show = false\n")
	d.look(a)
	d.expectCalls("no pane plugin on", 0, 0)
	for _, name := range []string{"crabs", "tabbed", "missing", "../crabs"} {
		d.refused(wire.StripToggle{Plugin: name, Tab: tab}, wire.CodeFailed, "is off or has no strip")
	}

	d.side.config(stripConfig)
	d.look(a)
	d.expectCalls("turned on", 1, 0)
	d.side.config("[sidecar]\nauto_show = false\n")
	d.look(a)
	d.expectCalls("turned off", 1, 1)
	if len(sidecarPanes(t, p)) != 0 {
		t.Errorf("ui.json has %v", sidecarPanes(t, p))
	}

	// The tab's last agent leaves while the plugin is off, so the next one is its first.
	sidecarShell(s, a)
	d.look()
	d.side.config(stripConfig)
	s.SetProcess(a, stripAgent(8))
	d.look(a)
	d.expectCalls("turned on again before a new agent", 2, 1)
}

func TestStripAutoShow(t *testing.T) {
	s, p, session, _, a, _ := sidecarTab1(t)
	two, b := s.AddTab(session, "two")
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.side.config(stripConfig + "[pond]\nauto_show = false\n")
	d.look(a)
	d.expectCalls("without auto-show", 0, 0)
	d.side.config(stripConfig)
	d.look(a)
	d.expectCalls("turned on beside an open agent", 0, 0)
	s.SetProcess(b, stripAgent(8))
	d.look(a, b)
	d.expectCalls("a new agent", 1, 0)
	if d.own(two) == "" {
		t.Error("no strip beside the new agent")
	}
}

func TestStripThatTheUserClosed(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.look(a)
	s.ClosePane(d.own(tab))
	d.look(a)
	if !d.ui.stripClosed(d.instance, stripKey("crabs", tab)) {
		t.Error("not closed by the user")
	}
	s.SetProcess(b, stripAgent(8))
	d.look(a, b)
	d.expectCalls("closed by the user", 1, 0)

	d.side.stop()
	d = startStrips(t, s, p)
	d.look(a, b)
	d.expectCalls("after a restart", 1, 0)
	sidecarShell(s, a)
	sidecarShell(s, b)
	d.look()
	if len(sidecarPanes(t, p)) != 0 || d.ui.stripClosed(d.instance, stripKey("crabs", tab)) {
		t.Errorf("without agents ui.json has %+v", d.ui.data)
	}
	s.SetProcess(a, stripAgent(9))
	d.look(a)
	if d.own(tab) == "" {
		t.Error("the next agent has no strip")
	}
}

func TestStripToggle(t *testing.T) {
	s, p, session, one, a, _ := sidecarTab1(t)
	two, b := s.AddTab(session, "two")
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.side.config(stripConfig + "[pond]\nauto_show = false\n")
	d.look(a)
	toggle := func(want bool, q wire.StripToggle, tab string) {
		t.Helper()
		q.Plugin = "crabs"
		if shown, failed := d.toggle(testContext(t), q); failed != nil || shown != want {
			t.Errorf("%+v: shown %v, %v", q, shown, failed)
		}
		if got := d.own(tab) != ""; got != want {
			t.Errorf("%+v: there is %v", q, got)
		}
	}
	toggle(true, wire.StripToggle{Block: a}, one)
	toggle(false, wire.StripToggle{Block: d.own(one)}, one)
	if !d.ui.stripClosed(d.instance, stripKey("crabs", one)) || len(sidecarPanes(t, p)) != 0 {
		t.Errorf("ui.json has %+v", d.ui.data)
	}
	toggle(true, wire.StripToggle{Tab: one}, one)
	d.look(a)

	// In a tab without an agent it stays after one came and went.
	toggle(true, wire.StripToggle{Session: session, Block: "block:gone"}, two)
	if got := sidecarPanes(t, p)[d.own(two)]; !got.Stays {
		t.Errorf("recorded %+v", got)
	}
	d.look(a)
	s.SetProcess(b, stripAgent(8))
	d.look(a, b)
	sidecarShell(s, b)
	d.look(a)
	if d.own(two) == "" {
		t.Error("the strip of a tab without an agent closed")
	}
	toggle(false, wire.StripToggle{Block: b}, two)

	dashboards, dashboard := s.AddTab(session, dashboardLabel)
	s.LabelPane(dashboard, dashboardLabel)
	for q, message := range map[wire.StripToggle]string{
		{Tab: dashboards}: "Agent Dashboard's tab has no strip", {Tab: "window:9"}: "no such tab", {Block: "block:9"}: "no such tab",
	} {
		q.Plugin = "crabs"
		d.refused(q, wire.CodeFailed, message)
	}
	sidecarShell(s, a)
	d.look()
	if d.own(one) != "" || len(sidecarPanes(t, p)) != 0 {
		t.Error("a strip from a toggle in an agent's tab stays without an agent")
	}
}

func TestStripToggleThatStartedTheDaemon(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.look(a)
	own := d.own(tab)
	toggle := func(what string, started, want bool) {
		t.Helper()
		shown, failed := d.toggle(testContext(t), wire.StripToggle{Plugin: "crabs", Block: a, Started: started})
		if failed != nil || shown != want || (d.own(tab) != "") != want {
			t.Errorf("%s: shown %v, %v, pane %q", what, shown, failed, d.own(tab))
		}
	}
	toggle("the daemon was faster", true, true)
	if d.own(tab) != own {
		t.Error("opened a second one")
	}
	toggle("the next one", false, false)
	toggle("shown again", false, true)

	d.side.stop()
	d = startStrips(t, s, p)
	d.look(a)
	toggle("one from an earlier daemon", true, false)
}

// A pane of 1.x's crab pond: there are never two ponds.
func TestStripBesideAForeignPane(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	s.LabelPane(b, "Crabs")
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.look(a)
	d.expectCalls("beside 1.x's", 0, 0)
	d.refused(wire.StripToggle{Plugin: "crabs", Tab: tab}, wire.CodeFailed, `another program's "Crabs" pane`)

	// A 1.x pane stays until the user closes it, and the strip comes then.
	s.ClosePane(b)
	d.look(a)
	if d.own(tab) == "" {
		t.Error("no strip once 1.x's pane closed")
	}
	d.expectCalls("once 1.x's closed", 1, 0)
}

// Without Rex's tabs a toggle can't tell where it goes.
func TestStripToggleWithoutRex(t *testing.T) {
	s, p, session, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.look(a)
	s.Refuse("session.view", session, rex.CodeBadRequest)
	d.refused(wire.StripToggle{Plugin: "crabs", Tab: tab}, wire.CodeFailed, "Rex didn't show its tabs")
	s.Refuse("session.view", session, "")
	s.BeforeAnswer("session.bootstrap", s.DropConnections)
	s.DropConnections()
	eventually(t, "the lost connection", func() bool { return !d.model.status().Rex.Connected })
	d.refused(wire.StripToggle{Plugin: "crabs", Tab: tab}, wire.CodeNoAgent, "isn't connected to Rex")
}

func TestStripNotInTheDashboardsTab(t *testing.T) {
	s, p, session, _, _, _ := sidecarTab1(t)
	dashboards, dashboard := s.AddTab(session, dashboardLabel)
	s.LabelPane(dashboard, dashboardLabel)
	c := s.AddSplit(dashboard)
	s.SetProcess(c, stripAgent(8))
	d := startStrips(t, s, p)
	d.look(c)
	d.expectCalls("in the Dashboard's tab", 0, 0)
	d.refused(wire.StripToggle{Plugin: "crabs", Tab: dashboards}, wire.CodeFailed, "Agent Dashboard's tab has no strip")
}

func TestStripSizedAgain(t *testing.T) {
	s, p, session, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.look(a)
	strip := d.own(tab)
	share := func() float64 { return sidecarWindow(t, s, strip).Layers[0].Layout.Split.Ratio }
	// The drags count too. A split opens at its share, so only the count tells
	// that a delayed resize has come.
	resized := func(n int) bool { return len(s.Calls("session.resize_pane")) == n && share() == stripAbove }
	eventually(t, "the first share", func() bool { return resized(1) })

	stripDrag(t, s, session, a, strip, 0.5) // as Rex.app evening out the tab
	c := s.AddSplit(a)
	d.look(a)
	sharesSettled(t)
	if !resized(3) {
		t.Errorf("after a new pane: %v after %d resizes", share(), len(s.Calls("session.resize_pane")))
	}

	stripDrag(t, s, session, a, strip, 0.7)
	d.look(a)
	sharesSettled(t)
	if n := len(s.Calls("session.resize_pane")); share() != 0.7 || n != 4 {
		t.Errorf("a dragged strip got %v after %d resizes", share(), n)
	}
	s.ClosePane(c)
	d.look(a)
	eventually(t, "the share after a closed pane", func() bool { return resized(5) })
}

func TestStripsOfAStoppedDaemon(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.look(a)
	kept := d.own(tab)
	resized := func() int { return len(s.Calls("session.resize_pane")) }
	eventually(t, "the share", func() bool { return resized() == 1 })
	d.side.stop()

	d = startStrips(t, s, p)
	d.look(a)
	d.expectCalls("the next daemon", 1, 0)
	if d.own(tab) != kept || resized() != 1 {
		t.Errorf("strip %q after %q, %d resizes", d.own(tab), kept, resized())
	}
	sidecarShell(s, a)
	d.look()
	d.expectCalls("the agent left", 1, 1)
}

func TestStripOfAnEarlierRexServer(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, stripAgent(7))
	d := startStrips(t, s, p)
	d.look(a)
	before, old := d.instance, d.own(tab)
	s.Restart()
	eventually(t, "the new server", func() bool {
		now := d.model.status().Rex
		return now.Connected && now.InstanceID != before
	})
	d.update(testContext(t)) // before the sidecars close the old one, a plain shell now
	d.look(a)
	if got := d.own(tab); got == "" || got == old {
		t.Errorf("strip %q after %q", got, old)
	}
	if sidecarWindow(t, s, old).WindowID != "" {
		t.Error("the old strip is still there")
	}
	d.expectCalls("the new server", 2, 1)
}

func TestStripWithoutAnAnswer(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	d := startStrips(t, s, p)
	d.look()
	s.SetProcess(a, stripAgent(7))
	eventually(t, "the agent", func() bool { return len(d.model.status().Agents) == 1 })
	s.BeforeAnswer("session.new_split", s.DropConnections)
	d.update(testContext(t))
	eventually(t, "the reconnect", func() bool {
		return len(s.Calls("session.bootstrap")) == 2 && d.model.status().Rex.Connected
	})
	if len(sidecarPanes(t, p)) != 0 {
		t.Fatal("already known")
	}

	d.look(a)
	d.expectCalls("the pane's program hasn't started", 1, 0)
	d.refused(wire.StripToggle{Plugin: "crabs", Tab: tab}, wire.CodeFailed, "a strip is just opening here")
	var strip string
	for _, b := range sidecarWindow(t, s, a).Layers[0].Blocks {
		if b.Label == "Crabs" {
			strip = b.BlockID
		}
	}
	d.side.programs[strip] = true
	d.look(a)
	d.expectCalls("found", 1, 0)
	if d.own(tab) != strip || sidecarPanes(t, p)[strip].Plugin != "crabs" {
		t.Errorf("ui.json has %+v", d.ui.data)
	}
	sidecarShell(s, a)
	d.look()
	d.expectCalls("the agent left", 1, 1)
}

func TestSidecarAndStripInOneTab(t *testing.T) {
	for _, stripFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("strip first %v", stripFirst), func(t *testing.T) {
			s, p, _, tab, a, _ := sidecarTab1(t)
			s.SetProcess(a, stripAgent(7))
			d := startStrips(t, s, p)
			d.side.config("plugins = [\"crabs\"]\n")
			eventually(t, "the agent", func() bool { return len(d.model.status().Agents) == 1 })
			if stripFirst {
				d.update(testContext(t))
			}
			d.look(a)
			d.expectCalls("both", 2, 0)

			side, strip := d.sidecar(tab), d.own(tab)
			w := sidecarWindow(t, s, strip)
			root := w.Layers[0].Layout.Split
			if root.Direction != rex.SplitVertical || root.After.BlockID != strip || root.Before.Split == nil ||
				root.Before.Split.Direction != rex.SplitHorizontal || root.Before.Split.After.BlockID != side {
				t.Errorf("the strip isn't below the sidecar: %+v", w.Layers[0].Layout)
			}
			if above := neighbour(w, rex.SplitVertical, strip); neighbour(w, rex.SplitHorizontal, side) == strip || above == "" || above == side {
				t.Errorf("neighbours %q and %q", neighbour(w, rex.SplitHorizontal, side), above)
			}
			sidecarShell(s, a)
			d.look()
			d.expectCalls("the agent left", 2, 2)
		})
	}
}

func TestStripInTheDaemon(t *testing.T) {
	s, p, _, _, a, _ := sidecarTab1(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	s.SetProcess(a, program(os.Getpid(), "claude", "/src"))
	uiMust(t, os.MkdirAll(p.Config, 0o700), os.WriteFile(p.Settings(), []byte(stripConfig), 0o600))
	stripInstall(t, p, "crabs", "Crabs", "pane")
	start(t, p, "1", false)
	strips := func() int {
		n := 0
		for _, pane := range sidecarPanes(t, p) {
			if pane.Plugin == "crabs" {
				n++
			}
		}
		return n
	}
	eventually(t, "a strip", func() bool { return strips() == 1 })

	ctx := testContext(t)
	plain := dial(t, p.Socket(), "sidecar")
	for method, params := range map[string]any{
		wire.MethodStripToggle: wire.StripToggle{Block: a}, wire.MethodPondAutoShow: 3,
	} {
		if failed, ok := errors.AsType[*wire.Error](plain.Call(ctx, method, params, nil)); !ok || failed.Code != wire.CodeBadParams {
			t.Errorf("%s: %v", method, failed)
		}
	}
	if failed, ok := errors.AsType[*wire.Error](plain.Call(ctx, wire.MethodStripToggle, map[string]string{"plugin": "crabs"}, nil)); !ok || failed.Code != wire.CodeBadParams {
		t.Errorf("without a tab: %v", failed)
	}
	var auto wire.SidecarAutoShow
	uiMust(t, plain.Call(ctx, wire.MethodPondAutoShow, nil, &auto))
	if auto.On == nil || !*auto.On {
		t.Errorf("auto-show is %v", auto.On)
	}
	off := false
	uiMust(t, plain.Call(ctx, wire.MethodPondAutoShow, wire.SidecarAutoShow{On: &off}, &auto))
	saved, err := config.Load(p.Settings())
	if uiMust(t, err); *auto.On || saved.Pond.AutoShow || !slices.Equal(saved.Plugins, config.Plugins{"crabs"}) {
		t.Errorf("auto-show is %v, saved %+v", *auto.On, saved)
	}
	var toggled wire.SidecarShown
	for _, want := range []bool{false, true} {
		uiMust(t, plain.Call(ctx, wire.MethodStripToggle, wire.StripToggle{Plugin: "crabs", Block: a}, &toggled))
		if toggled.Shown != want || strips() != map[bool]int{false: 0, true: 1}[want] {
			t.Errorf("shown %v with %d strips, want %v", toggled.Shown, strips(), want)
		}
	}

	sidecarShell(s, a)
	eventually(t, "no strip", func() bool { return strips() == 0 })
}

func TestUIStateOfStrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.json")
	u := uiLoad(t, path)
	one, two := stripKey("crabs", "window:1"), stripKey("crabs", "window:2")
	uiMust(t, u.setStripClosed("rex:1", one, true), u.setStripClosed("rex:1", two, true), u.setStripClosed("rex:1", two, false))

	u = uiLoad(t, path)
	if !u.stripClosed("rex:1", one) || u.stripClosed("rex:1", two) || !slices.Equal(u.closedStrips("rex:1"), []string{one}) {
		t.Errorf("closed %v", u.data.Strips)
	}
	if stripTab(one) != "window:1" {
		t.Errorf("tab %q of %q", stripTab(one), one)
	}
	if u.stripClosed("rex:2", one) || u.closedStrips("rex:2") != nil {
		t.Error("closed in another server")
	}
	uiMust(t, u.addPane("rex:2", "block:1", uiPane{Tab: "window:1", Plugin: "crabs"}))
	if u.stripClosed("rex:1", one) || len(u.closedStrips("rex:2")) != 0 {
		t.Errorf("the earlier server's are left: %v", u.data.Strips)
	}
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "closed_strips") {
		t.Errorf("saved %s, %v", data, err)
	}
}
