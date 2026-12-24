package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// openDashRex adds to the Hub's fake Rex the new tabs that it doesn't know.
type openDashRex struct {
	rex.API
	s *rextest.Server

	mu    sync.Mutex
	tabs  []string // the session of each new tab
	named string   // block_ids to answer with instead, without a new tab
}

func (r *openDashRex) Call(ctx context.Context, method string, payload, out any) (uint64, error) {
	if method != "session.new_window" {
		return r.API.Call(ctx, method, payload, out)
	}
	p := payload.(map[string]any)
	block := p["layout"].(map[string]any)["block"].(map[string]any)
	if p["window_label"] != dashboardLabel || block["label"] != dashboardLabel || block["flavor"] != dashboardFlavor {
		return 0, fmt.Errorf("asked for %v", p)
	}
	r.mu.Lock()
	named := r.named
	r.mu.Unlock()
	if named != "" {
		return 0, json.Unmarshal([]byte(`{"block_ids":`+named+`}`), out)
	}
	session := p["session_id"].(string)
	_, pane := r.s.AddTab(session, dashboardLabel)
	r.s.LabelPane(pane, dashboardLabel)
	r.s.FlavorPane(pane, dashboardFlavor)
	r.mu.Lock()
	r.tabs = append(r.tabs, session)
	r.mu.Unlock()
	return 0, json.Unmarshal(fmt.Appendf(nil, `{"block_ids":[%q]}`, pane), out)
}

// openDashTrial serves dashboard_open of a hubTrial's Hub on a socket of its own.
type openDashTrial struct {
	*hubTrial
	fake    *openDashRex
	socket  string
	app     string
	session string
	web     string // the tab of d.other
}

func newOpenDash(t *testing.T) *openDashTrial {
	t.Helper()
	d := &openDashTrial{hubTrial: newHubTrial(t)}
	d.fake = &openDashRex{API: d.api, s: d.rex}
	d.h.mu.Lock()
	d.h.opener.rex = d.fake
	d.h.mu.Unlock()
	d.socket = filepath.Join(d.p.State, "dash.sock")
	s := newServer("1", slog.New(slog.NewTextHandler(io.Discard, nil)))
	current := &settings{path: d.p.Settings(), log: d.h.log, level: &slog.LevelVar{}}
	current.load() // as the daemon does at its start, so a change comes after it
	newDashOpener(d.h, current).handle(s)
	listener, err := listen(d.socket)
	uiMust(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { _ = s.serve(ctx, listener) })
	t.Cleanup(func() { cancel(); running.Wait() })
	d.app = d.rex.AddApp()
	at := d.at(d.claude.block)
	d.session, d.web = at.session, d.at(d.other.block).tab.WindowID
	return d
}

func (d *openDashTrial) settle(file string) {
	d.t.Helper()
	uiMust(d.t, os.MkdirAll(filepath.Dir(d.p.Settings()), 0o700))
	uiMust(d.t, os.WriteFile(d.p.Settings(), []byte(file), 0o600))
}

func (d *openDashTrial) opens(p wire.DashboardOpen) error {
	d.t.Helper()
	c := hook(d.t, d.socket, "")
	defer c.Close()
	return c.Call(testContext(d.t), wire.MethodDashboardOpen, p, nil)
}

// at is where Rex has the pane now.
func (d *openDashTrial) at(block string) hubPlace {
	d.t.Helper()
	for _, w := range sidecarWindows(d.t, d.rex) {
		for _, l := range w.Layers {
			if slices.ContainsFunc(l.Blocks, func(b rex.Block) bool { return b.BlockID == block }) {
				return hubPlace{session: d.sessionOf(w.WindowID), tab: w, layer: l}
			}
		}
	}
	return hubPlace{}
}

func (d *openDashTrial) sessionOf(tab string) string {
	d.t.Helper()
	ctx := testContext(d.t)
	var list struct{ Sessions []rex.Session }
	_, err := d.fake.Call(ctx, "session.list", nil, &list)
	uiMust(d.t, err)
	for _, s := range list.Sessions {
		var v rex.View
		_, err := d.fake.Call(ctx, "session.view", map[string]any{"session_id": s.SessionID}, &v)
		uiMust(d.t, err)
		if slices.ContainsFunc(v.Windows, func(w rex.Window) bool { return w.WindowID == tab }) {
			return s.SessionID
		}
	}
	return ""
}

// ours are our Dashboards that ui.json lists.
func (d *openDashTrial) ours() []string {
	d.t.Helper()
	var found []string
	for block, p := range sidecarPanes(d.t, d.p) {
		if p.Flavor == dashboardFlavor {
			found = append(found, block)
		}
	}
	return found
}

// one is our only Dashboard, which Rex has.
func (d *openDashTrial) one() string {
	d.t.Helper()
	ours := d.ours()
	if len(ours) != 1 || !d.at(ours[0]).open() {
		d.t.Fatalf("our Dashboards: %q", ours)
	}
	return ours[0]
}

// record is what ui.json has of our pane.
func (d *openDashTrial) record(block string) uiPane {
	d.t.Helper()
	return sidecarPanes(d.t, d.p)[block]
}

// floats are the tabs of the new floats.
func (d *openDashTrial) floats() []string {
	d.t.Helper()
	var all []string
	for _, c := range d.rex.Calls("session.new_layer") {
		var p struct {
			Window string     `json:"window_id"`
			Bounds [4]float64 `json:"bounds"`
			Layout struct {
				Block struct{ Label, Flavor string }
			}
		}
		uiMust(d.t, json.Unmarshal(c.Payload, &p))
		if b := p.Layout.Block; b.Label != dashboardLabel || b.Flavor != dashboardFlavor || p.Bounds != dashboardBounds {
			d.t.Errorf("a float %+v at %v", b, p.Bounds)
		}
		all = append(all, p.Window)
	}
	return all
}

func (d *openDashTrial) tabs() []string {
	d.fake.mu.Lock()
	defer d.fake.mu.Unlock()
	return slices.Clone(d.fake.tabs)
}

// shown is the last pane that got the focus, and what Rex.app was asked to show.
func (d *openDashTrial) shown() (focused, selected string) {
	d.t.Helper()
	jump := &jumpTrial{hubTrial: d.hubTrial}
	all, asked := jump.focused(), jump.selected()
	if len(all) > 0 {
		focused = all[len(all)-1]
	}
	if len(asked) > 0 {
		selected = asked[len(asked)-1]
	}
	return focused, selected
}

func (d *openDashTrial) wantShown(what, block string) {
	d.t.Helper()
	at := d.at(block)
	focused, selected := d.shown()
	if focused != at.session+" "+block || selected != d.app+" session.select "+at.session+" "+at.tab.WindowID {
		d.t.Errorf("%s: the focus on %q, Rex.app shows %q; want %s in %s", what, focused, selected, block, at.tab.WindowID)
	}
}

func (d *openDashTrial) wantCount(what string, floats, tabs int) {
	d.t.Helper()
	if got, also := len(d.floats()), len(d.tabs()); got != floats || also != tabs {
		d.t.Errorf("%s: %d floats and %d tabs opened, want %d and %d", what, got, also, floats, tabs)
	}
}

func TestDashboardInAFloat(t *testing.T) {
	d := newOpenDash(t)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	block := d.one()
	if got := d.floats(); !slices.Equal(got, []string{d.tab}) || len(d.tabs()) != 0 {
		t.Errorf("floats over %q and tabs %q", got, d.tabs())
	}
	if at := d.at(block); at.tab.WindowID != d.tab || at.layer.Kind != rex.LayerFloating {
		t.Errorf("it is in %+v", at)
	}
	want := uiPane{Session: d.session, Tab: d.tab, Label: dashboardLabel, Flavor: dashboardFlavor}
	if got := d.record(block); got != want {
		t.Errorf("ui.json has %+v", got)
	}
	d.wantShown("a new one", block)

	uiMust(t, d.opens(wire.DashboardOpen{Block: d.codex.block, Place: wire.DashboardTab}))
	d.wantCount("again", 1, 0)
	d.wantShown("again", block)
}

// A Dashboard that Rex.app doesn't show fails, and the next call shows the same one.
func TestDashboardNotShown(t *testing.T) {
	d := newOpenDash(t)
	d.rex.Refuse("client.perform", "", rex.CodeConflict)
	wantRefused(t, "a new one", d.opens(wire.DashboardOpen{Block: d.claude.block}), wire.CodeFailed, "the Dashboard isn't shown in Rex.app")
	block := d.one()
	wantRefused(t, "again", d.opens(wire.DashboardOpen{Block: d.claude.block}), wire.CodeFailed, "the Dashboard isn't shown in Rex.app")
	d.rex.Refuse("client.perform", "", "")
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	d.wantCount("after the refusals", 1, 0)
	d.wantShown("after the refusals", block)
}

func TestDashboardInATab(t *testing.T) {
	d := newOpenDash(t)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block, Place: wire.DashboardTab}))
	block := d.one()
	if got := d.tabs(); !slices.Equal(got, []string{d.session}) {
		t.Errorf("tabs in %q", got)
	}
	at := d.at(block)
	if at.tab.WindowID == d.tab || at.session != d.session || at.layer.Kind != rex.LayerTiled || at.tab.Label != dashboardLabel {
		t.Errorf("it is in %+v", at)
	}
	d.wantShown("a new one", block)

	uiMust(t, d.opens(wire.DashboardOpen{Block: d.other.block, Place: wire.DashboardFloat}))
	d.wantCount("again as a float", 0, 1)
	d.wantShown("again", block)
}

// Each case opens a new Dashboard, after the daemon has started.
func TestDashboardOpenBySettings(t *testing.T) {
	for _, tt := range []struct{ name, file, place, want string }{
		{"a tab by the settings", "dashboard.open = \"tab\"\n", "", wire.DashboardTab},
		{"a float by the settings", "dashboard.open = \"float\"\n", "", wire.DashboardFloat},
		{"a float asked for", "dashboard.open = \"tab\"\n", wire.DashboardFloat, wire.DashboardFloat},
		{"a tab asked for", "dashboard.open = \"float\"\n", wire.DashboardTab, wire.DashboardTab},
		{"a broken file", "dashboard.open = \"side\"\n", "", wire.DashboardFloat},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := newOpenDash(t)
			d.settle(tt.file)
			uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block, Place: tt.place}))
			if tt.want == wire.DashboardTab {
				d.wantCount(tt.name, 0, 1)
			} else {
				d.wantCount(tt.name, 1, 0)
			}
		})
	}
}

func TestDashboardFromAnotherSession(t *testing.T) {
	d := newOpenDash(t)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	block := d.one()
	session := d.rex.AddSession("docs")
	_, pane := d.rex.AddTab(session, "notes")
	eventually(t, "the new session", func() bool { return d.h.model.tab(pane).id != "" }) // attached
	uiMust(t, d.opens(wire.DashboardOpen{Block: pane}))
	d.wantCount("from another session", 1, 0)
	d.wantShown("from another session", block)

	layer := d.at(block).layer.LayerID
	_, err := d.fake.Call(testContext(t), "session.set_layer_state", map[string]any{"session_id": d.session, "layer_id": layer, "state": "minimized"}, nil)
	uiMust(t, err)
	before := len(d.moves())
	uiMust(t, d.opens(wire.DashboardOpen{Block: pane}))
	d.wantMoves("minimized", before, layerState(layer, "focus"), fmt.Sprintf(`focus_block {"block_id":%q}`, block))
	d.wantCount("minimized", 1, 0)
}

func TestDashboardForAnotherTab(t *testing.T) {
	d := newOpenDash(t)
	uiMust(t, d.opens(wire.DashboardOpen{For: d.claude.block}))
	first := d.one()
	if got := d.record(first).StartTab; got != d.tab {
		t.Errorf("it starts on %q", got)
	}
	uiMust(t, d.opens(wire.DashboardOpen{For: d.pi.block}))
	uiMust(t, d.opens(wire.DashboardOpen{For: first}))
	d.wantCount("for the same tab and for itself", 1, 0)
	d.wantShown("for the same tab", first)

	uiMust(t, d.opens(wire.DashboardOpen{For: d.other.block}))
	second := d.one()
	if got := d.floats(); !slices.Equal(got, []string{d.tab, d.web}) || second == first || d.at(first).open() {
		t.Errorf("floats over %q, %s after %s", got, second, first)
	}
	if got := d.record(second).StartTab; got != d.web {
		t.Errorf("the new one starts on %q", got)
	}
	d.wantShown("for another tab", second)

	// Without --for nothing is selected again.
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	d.wantCount("without --for", 2, 0)

	d.rex.Refuse("block.close", second, rex.CodeConflict)
	wantRefused(t, "a refused close", d.opens(wire.DashboardOpen{For: d.claude.block}), wire.CodeFailed, "didn't close")
	if d.one() != second {
		t.Error("the open one is gone")
	}
	d.wantCount("a refused close", 2, 0)
}

func TestDashboardTabForAnotherTab(t *testing.T) {
	d := newOpenDash(t)
	uiMust(t, d.opens(wire.DashboardOpen{For: d.claude.block, Place: wire.DashboardTab}))
	first := d.one()
	uiMust(t, d.opens(wire.DashboardOpen{For: d.other.block, Place: wire.DashboardFloat}))
	second := d.one()
	if got := d.tabs(); !slices.Equal(got, []string{d.session, d.session}) || len(d.floats()) != 0 || d.at(first).open() {
		t.Errorf("tabs in %q and floats %q", got, d.floats())
	}
	if a, b := d.record(first).StartTab, d.record(second).StartTab; a != "" || b != d.web {
		t.Errorf("start tabs %q then %q", a, b)
	}
	d.wantShown("a new tab", second)
}

// One of 1.x, with the same label but no flavor, never counts.
func TestDashboardBesideOnesNotInUIState(t *testing.T) {
	d := newOpenDash(t)
	old := d.rex.AddFloat(d.tab)
	d.rex.LabelPane(old, dashboardLabel)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	ours := d.one()
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.codex.block}))
	uiMust(t, d.opens(wire.DashboardOpen{For: d.other.block}))
	d.wantCount("beside them", 2, 0)
	if !d.at(old).open() || d.at(ours).open() {
		t.Error("closed the wrong one")
	}
	for _, c := range d.rex.Calls("session.focus_block", "block.close", "session.set_layer_state") {
		if c.BlockID == old || strings.Contains(string(c.Payload), old) {
			t.Errorf("%s of %s", c.Method, old)
		}
	}
}

func TestDashboardWhoseTabClosed(t *testing.T) {
	d := newOpenDash(t)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block, Place: wire.DashboardTab}))
	first := d.one()
	d.rex.ClosePane(first)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block, Place: wire.DashboardTab}))
	if second := d.one(); second == first {
		t.Error("no new one")
	}
	if _, kept := sidecarPanes(t, d.p)[first]; kept {
		t.Error("the gone one is still in ui.json")
	}
	d.wantCount("after its tab closed", 0, 2)
}

// Rex brings our Dashboard back after its restart, and the next open adopts it.
func TestDashboardAfterARestartOfRex(t *testing.T) {
	d := newOpenDash(t)
	uiMust(t, d.opens(wire.DashboardOpen{For: d.claude.block}))
	first := d.one()
	before := d.h.model.status().Rex.InstanceID
	d.rex.Restart()
	eventually(t, "the new server", func() bool {
		now := d.h.model.status().Rex
		return now.Connected && now.InstanceID != before
	})
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	if got := d.one(); got != first {
		t.Fatalf("%s after %s", got, first)
	}
	if want := (uiPane{Session: d.session, Tab: d.tab, Label: dashboardLabel, Flavor: dashboardFlavor}); d.record(first) != want {
		t.Errorf("ui.json has %+v", d.record(first))
	}
	d.wantCount("after a restart", 1, 0)
	d.wantShown("after a restart", first)

	uiMust(t, d.opens(wire.DashboardOpen{For: d.claude.block}))
	second := d.one()
	if second == first || d.at(first).open() || d.record(second).StartTab != d.tab {
		t.Errorf("%s after %s, which is open: %v", second, first, d.at(first).open())
	}
	d.wantCount("--for after a restart", 2, 0)
	if disowned := len(d.rex.Calls("session.disown_block")); disowned != 3 {
		t.Errorf("%d panes disowned, want the 2 new ones and the adopted one", disowned)
	}
}

// A Dashboard of ours that ui.json doesn't list yet, as after a restart of the daemon
// before it saw one, is adopted once and closed by its own block.
func TestDashboardAdopted(t *testing.T) {
	d := newOpenDash(t)
	lost := d.rex.AddFloat(d.tab)
	d.rex.LabelPane(lost, dashboardLabel)
	d.rex.FlavorPane(lost, dashboardFlavor)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.codex.block}))
	if got := d.one(); got != lost {
		t.Fatalf("our Dashboard is %s, not %s", got, lost)
	}
	d.wantCount("one that Rex has", 0, 0)
	d.wantShown("one that Rex has", lost)
	if disowned := d.rex.Calls("session.disown_block"); len(disowned) != 1 {
		t.Errorf("disowned %v", disowned)
	}

	other := d.rex.AddFloat(d.web)
	d.rex.LabelPane(other, dashboardLabel)
	d.rex.FlavorPane(other, dashboardFlavor)
	c := hook(t, d.socket, "")
	defer c.Close()
	uiMust(t, c.Call(testContext(t), wire.MethodDashboardClose, wire.DashboardClose{Block: other}, nil))
	if d.at(other).open() || !d.at(lost).open() {
		t.Error("closed the wrong one")
	}
}

func TestDashboardRefuses(t *testing.T) {
	d := newOpenDash(t)
	wantRefused(t, "no pane", d.opens(wire.DashboardOpen{}), wire.CodeBadParams, "a pane is needed")
	wantRefused(t, "a wrong place", d.opens(wire.DashboardOpen{Block: d.claude.block, Place: "side"}), wire.CodeBadParams, "float or tab")
	wantRefused(t, "an unknown pane", d.opens(wire.DashboardOpen{For: "block:999"}), wire.CodeFailed, "block:999 isn't in Rex")
	// Disowning without one ID would give up every pane of the session.
	for named, n := range map[string]string{`[]`: "0", `["a","b"]`: "2"} {
		d.fake.mu.Lock()
		d.fake.named = named
		d.fake.mu.Unlock()
		wantRefused(t, named, d.opens(wire.DashboardOpen{Block: d.claude.block, Place: wire.DashboardTab}), wire.CodeFailed, "Rex named "+n+" new panes")
	}
	if disowned := d.rex.Calls("session.disown_block"); len(disowned) != 0 || len(d.ours()) != 0 {
		t.Errorf("disowned %v, ui.json has %q", disowned, d.ours())
	}
	d.wantCount("refused", 0, 0)
}

// The whole daemon. Its fake Rex knows no focus_block, which may refuse the focus.
func TestDashboardInTheDaemon(t *testing.T) {
	s, p, session, tab, a, _ := sidecarTab1(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	start(t, p, "1", false)
	c := dial(t, p.Socket(), "sidecar")
	var err error
	eventually(t, "Rex", func() bool { // a daemon that just started isn't connected to it yet
		err = c.Call(testContext(t), wire.MethodDashboardOpen, wire.DashboardOpen{For: a}, nil)
		failed, _ := errors.AsType[*wire.Error](err)
		return failed == nil || failed.Code != wire.CodeNoAgent
	})
	if failed, _ := errors.AsType[*wire.Error](err); err != nil && (failed == nil || !strings.Contains(failed.Message, "didn't get the focus")) {
		t.Fatal(err)
	}
	ours := sidecarPanes(t, p)
	opened := s.Calls("session.new_layer")
	if len(ours) != 1 || len(opened) != 1 {
		t.Fatalf("ui.json has %v after %d floats", ours, len(opened))
	}
	for _, pane := range ours {
		if want := (uiPane{Session: session, Tab: tab, Label: dashboardLabel, Flavor: dashboardFlavor, StartTab: tab}); pane != want {
			t.Errorf("pane %+v", pane)
		}
	}
}

// A restarted daemon finds the Dashboard that the one before adopted in ui.json.
func TestDashboardAdoptedOnceInTheDaemon(t *testing.T) {
	s, p, session, _, a, _ := sidecarTab1(t)
	dash, restored := s.AddTab(session, dashboardLabel)
	s.LabelPane(restored, dashboardLabel)
	s.FlavorPane(restored, dashboardFlavor)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	for _, version := range []string{"1", "2"} {
		start(t, p, version, version != "1")
		c, err := wire.Dial(testContext(t), p.Socket(), wire.Hello{Version: version, Role: "sidecar"})
		uiMust(t, err)
		eventually(t, "Rex", func() bool {
			failed, _ := errors.AsType[*wire.Error](c.Call(testContext(t), wire.MethodDashboardOpen, wire.DashboardOpen{Block: a}, nil))
			return failed == nil || failed.Code != wire.CodeNoAgent
		})
		want := map[string]uiPane{restored: {Session: session, Tab: dash, Label: dashboardLabel, Flavor: dashboardFlavor}}
		if got := sidecarPanes(t, p); !maps.Equal(got, want) {
			t.Errorf("daemon %s: ui.json has %v", version, got)
		}
		c.Close()
	}
	if opened, disowned := s.Calls("session.new_layer", "session.new_window"), s.Calls("session.disown_block"); len(opened) != 0 || len(disowned) != 1 {
		t.Errorf("opened %v, disowned %v", opened, disowned)
	}
}
