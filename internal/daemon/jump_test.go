package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// jumpTrial serves dashboard_jump of a hubTrial's Hub on a socket of its own, since
// the trial's server has only the Hub's methods.
type jumpTrial struct {
	*hubTrial
	jumpSocket string
	visited    atomic.Value // the pane that was told of last
}

func newJumpTrial(t *testing.T) *jumpTrial {
	t.Helper()
	return serveJump(t, newHubTrial(t))
}

func serveJump(t *testing.T, trial *hubTrial) *jumpTrial {
	t.Helper()
	d := &jumpTrial{hubTrial: trial}
	d.jumpSocket = filepath.Join(d.p.State, "jump.sock")
	s := newServer("1", slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.h.handleJump(s, newDashOpener(d.h, d.settings()), func(block string) { d.visited.Store(block) })
	listener, err := listen(d.jumpSocket)
	uiMust(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { _ = s.serve(ctx, listener) })
	t.Cleanup(func() { cancel(); running.Wait() })
	return d
}

func (d *jumpTrial) jumps(block string) error {
	d.t.Helper()
	return d.jumpsFrom(block, "")
}

// jumpsFrom jumps as the Dashboard in the pane dash does.
func (d *jumpTrial) jumpsFrom(block, dash string) error {
	d.t.Helper()
	c := hook(d.t, d.jumpSocket, "")
	defer c.Close()
	return c.Call(testContext(d.t), wire.MethodDashboardJump, wire.DashboardJump{Block: block, Dashboard: dash}, nil)
}

func (d *hubTrial) settings() *settings {
	return &settings{path: d.p.Settings(), log: d.h.log, level: &slog.LevelVar{}}
}

// agent waits until the daemon knows the agent in a pane.
func (d *jumpTrial) agent(block string) wire.AgentPane {
	d.t.Helper()
	var found wire.AgentPane
	eventually(d.t, "the agent in "+block, func() bool {
		agents := d.h.model.status().Agents
		i := slices.IndexFunc(agents, func(a wire.AgentPane) bool { return a.BlockID == block })
		if i >= 0 {
			found = agents[i]
		}
		return i >= 0
	})
	return found
}

// focused lists the panes that got the focus, each after its session.
func (d *jumpTrial) focused() []string {
	var all []string
	for _, c := range d.rex.Calls("session.focus_block") {
		all = append(all, c.SessionID+" "+c.BlockID)
	}
	return all
}

// selected lists what each Rex.app was asked to show: the app, its session and its tab.
func (d *jumpTrial) selected() []string {
	d.t.Helper()
	var all []string
	for _, c := range d.rex.Calls("client.perform") {
		var p struct {
			Client string `json:"client_id"`
			Action string `json:"action"`
			Args   struct {
				Session string `json:"session_id"`
				Window  string `json:"window_id"`
			} `json:"args"`
		}
		uiMust(d.t, json.Unmarshal(c.Payload, &p))
		all = append(all, strings.Join([]string{p.Client, p.Action, p.Args.Session, p.Args.Window}, " "))
	}
	return all
}

func (d *jumpTrial) want(what string, got, want []string) {
	d.t.Helper()
	if !slices.Equal(got, want) {
		d.t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func TestJumpInTheSameTab(t *testing.T) {
	d := newJumpTrial(t)
	first, second := d.rex.AddApp(), d.rex.AddApp()
	codex := d.agent(d.codex.block)
	uiMust(t, d.jumps(d.codex.block))
	if got := d.visited.Load(); got != d.codex.block {
		t.Errorf("told of the visit to %v", got)
	}
	d.want("the focus", d.focused(), []string{codex.SessionID + " " + d.codex.block})
	d.want("Rex.app", d.selected(), []string{
		first + " session.select " + codex.SessionID + " " + d.tab,
		second + " session.select " + codex.SessionID + " " + d.tab,
	})
	d.wantMoves("a tiled pane", 0, fmt.Sprintf(`focus_block {"block_id":%q}`, d.codex.block))
}

func TestJumpToAnotherSession(t *testing.T) {
	d := newJumpTrial(t)
	app := d.rex.AddApp()
	d.agent(d.claude.block)
	session := d.rex.AddSession("other")
	tab, pane := d.rex.AddTab(session, "docs")
	d.rex.SetProcess(pane, program(105, "claude", "/src"))
	d.agent(pane)
	uiMust(t, d.jumps(pane))
	d.want("the focus", d.focused(), []string{session + " " + pane})
	d.want("Rex.app", d.selected(), []string{app + " session.select " + session + " " + tab})
}

func TestJumpToAMinimizedFloat(t *testing.T) {
	d := newJumpTrial(t)
	app := d.rex.AddApp()
	run := d.partner("working")
	if run.Layer != wire.LayerMinimized {
		t.Fatalf("the partner's float is %s", run.Layer)
	}
	focus := fmt.Sprintf(`focus_block {"block_id":%q}`, run.BlockID)
	before := len(d.moves())
	uiMust(t, d.jumps(run.BlockID))
	d.wantMoves("a minimized float", before, layerState(run.LayerID, "focus"), focus)
	d.want("Rex.app", d.selected(), []string{app + " session.select " + run.SessionID + " " + run.TabID})
	if got := d.gets(run.ID).Layer; got != wire.LayerNormal {
		t.Errorf("the float is %s", got)
	}

	before = len(d.moves())
	uiMust(t, d.jumps(run.BlockID))
	d.wantMoves("a float in front", before, focus)
}

func TestJumpRefuses(t *testing.T) {
	d := newJumpTrial(t)
	d.rex.AddApp()
	d.agent(d.codex.block)
	d.agent(d.pi.block)
	wantRefused(t, "no pane", d.jumps(""), wire.CodeBadParams, "a pane is needed")
	for what, block := range map[string]string{"a shell": d.shell.block, "a tab": d.tab, "an unknown pane": "block:999"} {
		wantRefused(t, what, d.jumps(block), wire.CodeFailed, "isn't in Rex")
	}
	d.rex.ClosePane(d.codex.block)
	wantRefused(t, "a closed pane", d.jumps(d.codex.block), wire.CodeFailed, "isn't in Rex")

	d.rex.Refuse("session.focus_block", d.pi.block, rex.CodeConflict)
	wantRefused(t, "a refused focus", d.jumps(d.pi.block), wire.CodeFailed, "didn't get the focus")
	d.rex.Refuse("session.focus_block", d.pi.block, rex.CodeNotFound)
	wantRefused(t, "a pane gone at the focus", d.jumps(d.pi.block), wire.CodeFailed, "isn't in Rex")
	d.want("Rex.app", d.selected(), nil)
}

// The Dashboard stays when Rex.app doesn't show the agent, whatever Rex.app says,
// also when Rex can't list its Rex.apps.
func TestJumpNotShown(t *testing.T) {
	d := newJumpTrial(t)
	d.rex.AddApp()
	d.agent(d.codex.block)
	for _, code := range []string{rex.CodeConflict, rex.CodeNotFound} {
		d.rex.Refuse("client.perform", "", code)
		wantRefused(t, code, d.jumps(d.codex.block), wire.CodeFailed, "the agent isn't shown in Rex.app")
	}
	d.rex.Refuse("client.perform", "", "")
	d.rex.Refuse("client.list", "", rex.CodeConflict)
	wantRefused(t, "a failed list", d.jumps(d.codex.block), wire.CodeFailed, "the agent isn't shown in Rex.app")
}

func TestJumpToAFloatThatStaysMinimized(t *testing.T) {
	d := newJumpTrial(t)
	d.rex.AddApp()
	run := d.partner("working")
	d.rex.Refuse("session.set_layer_state", run.SessionID, rex.CodeConflict)
	wantRefused(t, "a float that stays minimized", d.jumps(run.BlockID), wire.CodeFailed, "the agent's float didn't come back")
	d.want("the focus", d.focused(), nil)
	d.want("Rex.app", d.selected(), nil)
}

// It refuses at once, before it looks for a pane.
func TestJumpWithoutRexConnected(t *testing.T) {
	m := followModel()
	h := newHubs(t.Context(), &talk{model: m, log: m.log}, paths.Paths{}, nil)
	s := newServer("1", m.log)
	h.handleJump(s, newDashOpener(h, &settings{log: m.log, level: &slog.LevelVar{}}), func(string) {})
	_, failed := s.handlers[wire.MethodDashboardJump](t.Context(), wire.Hello{}, json.RawMessage(`{"block_id":"block:1"}`))
	if failed == nil || failed.Code != wire.CodeNoAgent || failed.Message != errNoRex.Error() {
		t.Errorf("got %v", failed)
	}
}

func TestJumpWithoutRexApp(t *testing.T) {
	d := newJumpTrial(t)
	codex := d.agent(d.codex.block)
	uiMust(t, d.jumps(d.codex.block))
	d.want("the focus", d.focused(), []string{codex.SessionID + " " + d.codex.block})
	d.want("Rex.app", d.selected(), nil)
}

func (d *openDashTrial) closes(block string) error {
	d.t.Helper()
	c := hook(d.t, d.socket, "")
	defer c.Close()
	return c.Call(testContext(d.t), wire.MethodDashboardClose, wire.DashboardClose{Block: block}, nil)
}

func TestJumpClosesTheDashboardFloat(t *testing.T) {
	d := newOpenDash(t)
	jump := serveJump(t, d.hubTrial)
	jump.agent(d.codex.block)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	dash := d.one()

	wantRefused(t, "a failed jump", jump.jumpsFrom("block:999", dash), wire.CodeFailed, "isn't in Rex")
	if d.one() != dash {
		t.Error("a failed jump closed the Dashboard")
	}
	uiMust(t, jump.jumpsFrom(d.codex.block, dash))
	if d.at(dash).open() || len(d.ours()) != 0 {
		t.Errorf("the Dashboard float stays, ui.json has %q", d.ours())
	}
	d.wantShown("after the jump", d.codex.block)
}

func TestJumpKeepsTheDashboardTab(t *testing.T) {
	d := newOpenDash(t)
	jump := serveJump(t, d.hubTrial)
	jump.agent(d.codex.block)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block, Place: wire.DashboardTab}))
	dash := d.one()
	uiMust(t, jump.jumpsFrom(d.codex.block, dash))
	if d.one() != dash {
		t.Error("the Dashboard tab closed")
	}
	d.wantShown("after the jump", d.codex.block)
}

// A 1.x Dashboard float, with the same label, stays after a jump from it.
func TestJumpKeepsOtherFloats(t *testing.T) {
	d := newOpenDash(t)
	jump := serveJump(t, d.hubTrial)
	jump.agent(d.codex.block)
	old := d.rex.AddFloat(d.tab)
	d.rex.LabelPane(old, dashboardLabel)
	uiMust(t, jump.jumpsFrom(d.codex.block, old))
	if !d.at(old).open() || len(d.rex.Calls("block.close")) != 0 {
		t.Error("closed a float that isn't ours")
	}
}

func TestDashboardClose(t *testing.T) {
	d := newOpenDash(t)
	old := d.rex.AddFloat(d.tab)
	d.rex.LabelPane(old, dashboardLabel)
	wantRefused(t, "no block", d.closes(""), wire.CodeBadParams, "a Dashboard is needed")
	for _, block := range []string{old, d.claude.block, "block:999"} {
		wantRefused(t, block, d.closes(block), wire.CodeFailed, "isn't a RaptorPack Dashboard")
	}
	if !d.at(old).open() || !d.at(d.claude.block).open() || len(d.rex.Calls("block.close")) != 0 {
		t.Error("closed a pane that isn't ours")
	}

	for _, place := range []string{wire.DashboardFloat, wire.DashboardTab} {
		uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block, Place: place}))
		dash := d.one()
		uiMust(t, d.closes(dash))
		if d.at(dash).open() || len(d.ours()) != 0 {
			t.Errorf("%s: the Dashboard stays, ui.json has %q", place, d.ours())
		}
	}
}

func TestDashboardCloseFailures(t *testing.T) {
	d := newOpenDash(t)
	opener, ctx := newDashOpener(d.h, d.settings()), testContext(t)
	uiMust(t, d.opens(wire.DashboardOpen{Block: d.claude.block}))
	dash := d.one()
	d.rex.Refuse("session.list", "", rex.CodeConflict)
	wantRefused(t, "an unknown block that can't be looked for", d.closes("block:999"), wire.CodeFailed, "refuses session.list")
	d.rex.Refuse("session.list", "", "")
	d.rex.Refuse("session.view", d.session, rex.CodeConflict)
	if err := opener.closeOne(ctx, dash, true); err == nil {
		t.Error("closed after a jump without knowing whether it's a float")
	}
	d.rex.Refuse("session.view", d.session, "")
	if d.one() != dash {
		t.Error("a failure closed the Dashboard")
	}
	d.rex.ClosePane(dash)
	if err := opener.closeOne(ctx, dash, true); err != nil || len(d.ours()) != 0 {
		t.Errorf("a float that the user closed first: %v, ui.json has %q", err, d.ours())
	}
}

func TestDashboardWithoutRexConnected(t *testing.T) {
	m := followModel()
	d := newDashOpener(newHubs(t.Context(), &talk{model: m, log: m.log}, paths.Paths{}, nil), &settings{log: m.log, level: &slog.LevelVar{}})
	_, _, looked := d.opened()
	for what, err := range map[string]error{
		"open":  d.open(t.Context(), wire.DashboardOpen{Block: "block:1"}),
		"close": d.closeOne(t.Context(), "block:1", false),
		"look":  looked,
	} {
		if !errors.Is(err, errNoRex) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// Uninstall closes our Dashboard too, or its Lua would start the daemon again.
func TestDashboardClosedOnUninstall(t *testing.T) {
	s, p, _, _, a, _ := sidecarTab1(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	ended := start(t, p, "1", false)
	c := dial(t, p.Socket(), "sidecar")
	eventually(t, "our Dashboard", func() bool {
		_ = c.Call(testContext(t), wire.MethodDashboardOpen, wire.DashboardOpen{For: a}, nil) // its fake Rex refuses the focus
		return len(sidecarPanes(t, p)) == 1
	})
	var dash string
	for block := range sidecarPanes(t, p) {
		dash = block
	}

	uiMust(t, stopForUninstall(testContext(t), p))
	if err := result(t, "the daemon's end", ended); err != nil {
		t.Fatal(err)
	}
	if sidecarWindow(t, s, dash).WindowID != "" || len(sidecarPanes(t, p)) != 0 {
		t.Error("the Dashboard is still open")
	}
}
