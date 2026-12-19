package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// sidecarTrial is a daemon's sidecars on a fake Rex, without their own loop:
// look has them catch up.
type sidecarTrial struct {
	*sidecars
	t    *testing.T
	rex  *rextest.Server
	p    paths.Paths
	logs *syncBuffer
	stop func()

	programs map[string]bool // the panes whose program is connected to this daemon
}

func startSidecars(t *testing.T, s *rextest.Server, p paths.Paths) *sidecarTrial {
	t.Helper()
	uiMust(t, os.MkdirAll(p.State, 0o700), os.MkdirAll(p.Config, 0o700))
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	m := newModel("1", log, func() {})
	m.processes = func(_ context.Context, pid int) (map[int]agent.Process, error) {
		return map[int]agent.Process{pid: {Started: int64(pid)}}, nil
	}
	from := &sources{git: func(_ context.Context, folder string) (string, error) {
		if folder != "/src/app/internal" {
			return "", errors.New("no repository")
		}
		return "/src/app\n/src/app/.git\n/src/app/.git\nmain\n", nil
	}}
	current := &settings{path: p.Settings(), log: log, level: &slog.LevelVar{}, plugins: newPlugins(p, "", log)}
	side := newSidecars(m, from, current, uiLoad(t, p.UI()), "/bin/raptorpack", "/home/me", make(chan struct{}, 1))
	side.opener.settle = time.Millisecond

	client, err := rex.Dial(testContext(t), s.Socket)
	uiMust(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.follow(ctx, client); close(done) }()
	trial := &sidecarTrial{sidecars: side, t: t, rex: s, p: p, logs: logs, programs: map[string]bool{}}
	side.connected = func(block string) bool { return trial.programs[block] }
	trial.stop = func() { cancel(); <-done; client.Close() }
	t.Cleanup(trial.stop)
	eventually(t, "the first picture", func() bool { return m.status().Rex.Connected })
	return trial
}

// look waits until the model has these agents, and then updates twice, since
// the second time must change nothing.
func (d *sidecarTrial) look(agents ...string) {
	d.t.Helper()
	slices.Sort(agents)
	eventually(d.t, "the agents", func() bool {
		var got []string
		for _, a := range d.model.status().Agents {
			got = append(got, a.BlockID)
		}
		slices.Sort(got)
		return slices.Equal(got, agents)
	})
	d.update(testContext(d.t))
	d.update(testContext(d.t))
}

// own is the pane that ui.json has for the tab, when Rex still has it too.
func (d *sidecarTrial) own(tab string) string {
	d.t.Helper()
	found := ""
	for block, p := range sidecarPanes(d.t, d.p) {
		if p.Tab == tab && sidecarWindow(d.t, d.rex, block).WindowID != "" {
			found = block
		}
	}
	return found
}

// sidecarPanes are the ones in ui.json.
func sidecarPanes(t *testing.T, p paths.Paths) map[string]uiPane {
	t.Helper()
	ui := uiLoad(t, p.UI())
	return ui.panes(ui.data.Instance)
}

// sidecarWindow is the tab with the pane, as another client sees it.
func sidecarWindow(t *testing.T, s *rextest.Server, block string) rex.Window {
	t.Helper()
	for _, w := range sidecarWindows(t, s) {
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				if b.BlockID == block {
					return w
				}
			}
		}
	}
	return rex.Window{}
}

func sidecarWindows(t *testing.T, s *rextest.Server) []rex.Window {
	t.Helper()
	ctx := testContext(t)
	c, err := rex.Dial(ctx, s.Socket)
	uiMust(t, err)
	defer c.Close()
	var list struct{ Sessions []rex.Session }
	_, err = c.Call(ctx, "session.list", nil, &list)
	uiMust(t, err)
	var all []rex.Window
	for _, session := range list.Sessions {
		var a rex.Attached
		_, err := c.Call(ctx, "session.attach", map[string]any{"session_id": session.SessionID}, &a)
		uiMust(t, err)
		all = append(all, a.View.Windows...)
	}
	return all
}

func (d *sidecarTrial) expectCalls(what string, opened, closed int) {
	d.t.Helper()
	if o, c := len(d.rex.Calls("session.new_split")), len(d.rex.Calls("block.close")); o != opened || c != closed {
		d.t.Errorf("%s: %d opened and %d closed, want %d and %d; log %s", what, o, c, opened, closed, d.logs)
	}
}

func (d *sidecarTrial) config(text string) {
	d.t.Helper()
	uiMust(d.t, os.WriteFile(d.p.Settings(), []byte(text), 0o600))
}

// sidecarTab1 is a fake Rex with a tab of two shells.
func sidecarTab1(t *testing.T) (s *rextest.Server, p paths.Paths, session, tab, a, b string) {
	t.Helper()
	p = isolate(t)
	s = rextest.New(t)
	session = s.AddSession("work")
	tab, a = s.AddTab(session, "editor")
	b = s.AddSplit(a)
	return s, p, session, tab, a, b
}

func sidecarShell(s *rextest.Server, pane string) { s.SetProcess(pane, program(1, "-zsh", "/")) }

func TestSidecarComesAndGoesWithTheAgents(t *testing.T) {
	s, p, session, tab, a, b := sidecarTab1(t)
	d := startSidecars(t, s, p)
	d.look()
	d.expectCalls("without an agent", 0, 0)
	top := sidecarWindow(t, s, a).Top()

	s.SetProcess(b, program(7, "claude", "/src/app/internal"))
	d.look(b)
	d.expectCalls("an agent", 1, 0)
	pane := d.own(tab)
	split := openPayload(t, s, "session.new_split")
	block := split["layout"].(map[string]any)["block"].(map[string]any)
	if split["session_id"] != session || split["anchor_id"] != top || split["focus"] != false || split["ratio"] != 0.7 ||
		block["label"] != "Sidecar: editor" || block["options"].(map[string]any)["cwd"] != "/src/app" {
		t.Errorf("split %v", split)
	}
	if w := sidecarWindow(t, s, pane); w.FocusedBlockID != a || w.Layers[0].Layout.Split.After.BlockID != pane {
		t.Errorf("tab %+v", w)
	}
	eventually(t, "the share", func() bool { return len(s.Calls("session.resize_pane")) == 1 })
	if got := openPayload(t, s, "session.resize_pane"); got["before_block_id"] != b || got["after_block_id"] != pane || got["ratio"] != 0.7 {
		t.Errorf("resize %v", got)
	}

	s.SetProcess(a, program(8, "codex", "/src"))
	d.look(a, b)
	sidecarShell(s, b)
	d.look(a)
	d.expectCalls("another agent", 1, 0)
	s.ClosePane(a)
	d.look()
	d.expectCalls("the last agent's pane closed", 1, 1)
	if d.own(tab) != "" || len(sidecarPanes(t, p)) != 0 {
		t.Error("the sidecar is still there")
	}
	s.SetProcess(b, program(9, "claude", "/src"))
	d.look(b)
	d.expectCalls("the next agent", 2, 1)
}

func TestSidecarOnlyForAgentsInSplits(t *testing.T) {
	s, p, session, tab, a, b := sidecarTab1(t)
	float := s.AddFloat(tab)
	_, dashboard := s.AddTab(session, "dashboard")
	s.LabelPane(a, "Hub: codex · fix")
	s.LabelPane(dashboard, "Agent Dashboard")
	for i, pane := range []string{a, float, dashboard} {
		s.SetProcess(pane, program(7+i, "claude", "/src"))
	}
	d := startSidecars(t, s, p)
	d.look(a, float, dashboard)
	d.expectCalls("no agent of the user's", 0, 0)
	if _, failed := d.toggle(testContext(t), wire.SidecarToggle{Tab: tab}); failed == nil || failed.Code != wire.CodeNoAgent {
		t.Errorf("toggle: %v", failed)
	}

	s.SetProcess(b, program(20, "claude", "/src"))
	d.look(a, b, float, dashboard)
	d.expectCalls("one in a split", 1, 0)
	sidecarShell(s, b)
	d.look(a, float, dashboard)
	d.expectCalls("only others left", 1, 1)
}

func TestSidecarNotInTheDashboardsTab(t *testing.T) {
	s, p, session, tab, a, _ := sidecarTab1(t)
	dashboards, dashboard := s.AddTab(session, dashboardLabel)
	s.LabelPane(dashboard, dashboardLabel)
	b := s.AddSplit(dashboard)
	float := s.AddFloat(tab) // over an agent's tab, as ours or one of 1.x
	s.LabelPane(float, dashboardLabel)
	s.SetProcess(a, program(7, "claude", "/src"))
	s.SetProcess(b, program(8, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.look(a, b)
	d.expectCalls("beside the Dashboard", 1, 0)
	if d.own(dashboards) != "" || d.own(tab) == "" {
		t.Error("a sidecar in the Dashboard's tab, or none beside its float")
	}
	if _, failed := d.toggle(testContext(t), wire.SidecarToggle{Tab: dashboards}); failed == nil || failed.Code != wire.CodeNoAgent {
		t.Errorf("toggle: %v", failed)
	}
}

func TestSidecarFollowsAMovedAgent(t *testing.T) {
	s, p, session, one, a, _ := sidecarTab1(t)
	two, _ := s.AddTab(session, "Window 2f")
	s.SetProcess(a, program(7, "claude", "/src/app/internal"))
	d := startSidecars(t, s, p)
	d.look(a)
	s.MovePane(a, two)
	eventually(t, "the move", func() bool {
		_, agents := d.model.inTab(two)
		return len(agents) == 1
	})
	d.look(a)
	d.expectCalls("moved", 2, 1)
	pane := d.own(two)
	if d.own(one) != "" || pane == "" {
		t.Fatal("the sidecar didn't move")
	}
	if got := sidecarPanes(t, p)[pane].Label; got != "Sidecar: app" {
		t.Errorf("label %q in a tab without a name", got)
	}
	s.RemoveSession(session)
	d.look()
	if got := sidecarPanes(t, p); len(got) != 0 {
		t.Errorf("after the session's end: %v", got)
	}
}

func TestSidecarThatTheUserClosed(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.look(a)
	s.ClosePane(d.own(tab))
	d.look(a)
	s.SetProcess(b, program(8, "claude", "/src"))
	d.look(a, b)
	d.expectCalls("closed by the user", 1, 0)

	d.stop()
	d = startSidecars(t, s, p)
	d.look(a, b)
	d.expectCalls("after a restart", 1, 0)
	sidecarShell(s, a)
	sidecarShell(s, b)
	d.look()
	if len(sidecarPanes(t, p)) != 0 || d.ui.sidecarClosed(d.instance, tab) {
		t.Errorf("without agents ui.json has %+v", d.ui.data)
	}
	s.SetProcess(a, program(9, "claude", "/src"))
	d.look(a)
	if d.own(tab) == "" {
		t.Error("the next agent has no sidecar")
	}
}

func TestSidecarStaysWhenRexCantTell(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.look(a)
	pane := d.own(tab)
	s.Refuse("process", a, rex.CodeBadRequest)
	s.DropConnections()
	eventually(t, "the failed read", func() bool {
		return strings.Contains(d.logs.String(), "missing=process") && d.model.status().Rex.Connected
	})
	d.look(a)
	d.expectCalls("an unreadable pane", 1, 0)
	s.ClosePane(pane)
	d.look(a)
	if !d.ui.sidecarClosed(d.instance, tab) {
		t.Error("forgot that the user closed it")
	}
	s.ClosePane(a)
	d.look()
	if d.ui.sidecarClosed(d.instance, tab) {
		t.Error("the agent's pane is gone, but it still counts")
	}
}

func TestSidecarsOfAStoppedDaemon(t *testing.T) {
	s, p, session, one, a, _ := sidecarTab1(t)
	two, b := s.AddTab(session, "two")
	three, c := s.AddTab(session, "three")
	for i, pane := range []string{a, b, c} {
		s.SetProcess(pane, program(7+i, "claude", "/src"))
	}
	d := startSidecars(t, s, p)
	d.look(a, b, c)
	kept := d.own(one)
	resized := func() int { return len(s.Calls("session.resize_pane")) }
	eventually(t, "the shares", func() bool { return resized() == 3 })
	d.stop()

	s.ClosePane(d.own(two))
	sidecarShell(s, c)
	foreign := s.AddSplit(c)
	s.LabelPane(foreign, "Sidecar: three")
	d = startSidecars(t, s, p)
	d.look(a, b)
	d.expectCalls("the next daemon", 3, 1)
	if resized() != 3 {
		t.Error("the restart resized a sidecar that the user may have dragged")
	}
	if d.own(one) != kept || d.own(two) != "" || d.own(three) != "" {
		t.Error("wrong sidecars after the restart")
	}
	if sidecarWindow(t, s, foreign).WindowID != three {
		t.Error("closed a pane of another program")
	}

	// Rex can bring a closed pane back.
	uiMust(t, d.ui.setSidecarClosed(d.instance, one, true))
	d.look(a, b)
	if d.ui.sidecarClosed(d.instance, one) {
		t.Error("a sidecar on show counts as closed")
	}
}

func TestSidecarOfAnEarlierRexServer(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.look(a)
	before, old := d.instance, d.own(tab)
	foreign := s.AddSplit(b)
	s.LabelPane(foreign, "Sidecar: editor")
	s.Restart()
	eventually(t, "the new server", func() bool {
		now := d.model.status().Rex
		return now.Connected && now.InstanceID != before
	})
	d.look(a)
	if got := d.own(tab); got == "" || got == old {
		t.Errorf("sidecar %q after %q", got, old)
	}
	if sidecarWindow(t, s, old).WindowID != "" {
		t.Error("the old sidecar, a plain shell now, is still there")
	}
	d.expectCalls("the new server", 2, 1)
	sidecarShell(s, a)
	d.look()
	if d.own(tab) != "" || sidecarWindow(t, s, foreign).WindowID == "" || sidecarWindow(t, s, b).WindowID == "" {
		t.Error("closed the wrong pane")
	}
}

func TestSidecarWhoseSessionComesBackLater(t *testing.T) {
	s, p, session, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.look(a)
	old := d.own(tab)
	d.stop()
	s.Restart()
	s.Refuse("session.view", session, rex.CodeSessionNotFound)
	d = startSidecars(t, s, p)
	d.look(a)
	d.expectCalls("before the session is back", 1, 0)
	s.Refuse("session.view", session, "")
	d.look(a)
	d.expectCalls("the session is back", 2, 1)
	if got := d.own(tab); got == "" || sidecarWindow(t, s, old).WindowID != "" {
		t.Errorf("sidecar %q, and the old one may still be there", got)
	}
}

// restoredSidecar is a new daemon on a restarted Rex without agents, which brought
// the sidecar of the daemon before back.
func restoredSidecar(t *testing.T) (d *sidecarTrial, session, old string) {
	t.Helper()
	s, p, session, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d = startSidecars(t, s, p)
	d.look(a)
	old = d.own(tab)
	d.stop()
	s.Restart()
	sidecarShell(s, a)
	return startSidecars(t, s, p), session, old
}

func TestRestoredSidecarWaitsForItsShell(t *testing.T) {
	d, _, old := restoredSidecar(t)
	d.rex.SetProcess(old, rex.Process{})
	d.look()
	d.expectCalls("without a program", 1, 0)
	d.rex.SetProcess(old, rex.Process{Foreground: &rex.Proc{PID: 1, Name: "login"}})
	d.look()
	d.expectCalls("at the login", 1, 0)
	sidecarShell(d.rex, old)
	d.rex.Refuse("process", old, rex.CodeBadRequest)
	d.look()
	d.expectCalls("unreadable", 1, 0)
	d.rex.Refuse("process", old, "")
	d.look()
	d.expectCalls("an idle shell", 1, 1)
}

// A partner can be open again before the sidecars look.
func TestRestoredSidecarAfterANewPane(t *testing.T) {
	d, session, old := restoredSidecar(t)
	uiMust(t, d.ui.addPane(d.model.status().Rex.InstanceID, "block:partner", uiPane{Session: session, Label: "Hub: pi"}))
	sidecarShell(d.rex, old)
	d.look()
	d.expectCalls("an idle shell", 1, 1)
}

func TestRestoredSidecarInUse(t *testing.T) {
	for _, argv0 := range []string{"vim", "bash"} {
		d, _, old := restoredSidecar(t)
		d.rex.SetProcess(old, program(5, argv0, "/src"))
		d.look()
		sidecarShell(d.rex, old)
		d.look()
		d.expectCalls("the user ran "+argv0, 1, 0)
	}
}

func TestRestoredSidecarThatComesTooLate(t *testing.T) {
	d, session, _ := restoredSidecar(t)
	d.rex.Refuse("session.view", session, rex.CodeSessionNotFound)
	d.look()
	d.restoredBy = time.Now()
	d.look()
	d.rex.Refuse("session.view", session, "")
	d.look()
	d.expectCalls("after the limit", 1, 0)
}

// TestRestoredFloats has the floats of the daemon before, which it recorded as it
// does the sidecars, its Dashboard in a tab, and floats of 1.x.
func TestRestoredFloats(t *testing.T) {
	s, p, session, tab, a, _ := sidecarTab1(t)
	floats := map[string]string{} // by label
	for _, label := range []string{"View: a.md", "Diff: a.go", "View: in use", "View: of 1.x", dashboardLabel, "Agent Dashboard of 1.x"} {
		floats[label] = s.AddFloat(tab)
		s.LabelPane(floats[label], strings.TrimSuffix(label, " of 1.x"))
		sidecarShell(s, floats[label])
	}
	_, floats["Agent Dashboard in a tab"] = s.AddTab(session, dashboardLabel)
	s.LabelPane(floats["Agent Dashboard in a tab"], dashboardLabel)
	sidecarShell(s, floats["Agent Dashboard in a tab"])
	s.SetProcess(floats["View: in use"], program(5, "vim", "/src"))
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.look(a)
	old := d.own(tab)
	for label, block := range floats {
		if !strings.HasSuffix(label, " of 1.x") {
			uiMust(t, d.ui.addPane(d.instance, block, uiPane{Session: session, Tab: tab, Label: strings.TrimSuffix(label, " in a tab")}))
		}
	}
	d.look(a)
	d.expectCalls("before the restart", 1, 0)
	d.stop()
	s.Restart()
	sidecarShell(s, old)

	d = startSidecars(t, s, p)
	d.look(a)
	d.expectCalls("the new server", 2, 5)
	for label, block := range floats {
		stays := label == "View: in use" || strings.HasSuffix(label, " of 1.x")
		if got := sidecarWindow(t, s, block).WindowID != ""; got != stays {
			t.Errorf("%s: there %v, want %v", label, got, stays)
		}
	}
	if got := d.own(tab); got == "" || got == old {
		t.Errorf("sidecar %q after %q", got, old)
	}
}

func TestTwoDaemonsOnOneRex(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	other := paths.Paths{Home: p.Home, Config: filepath.Join(p.Config, "other"), State: filepath.Join(p.State, "other")}
	s.SetProcess(a, program(7, "claude", "/src"))
	one, two := startSidecars(t, s, p), startSidecars(t, s, other)
	one.look(a)
	two.look(a)
	first, second := one.own(tab), two.own(tab)
	if first == "" || second == "" || first == second {
		t.Fatalf("sidecars %q and %q", first, second)
	}
	if shown, failed := one.toggle(testContext(t), wire.SidecarToggle{Tab: tab}); shown || failed != nil {
		t.Errorf("toggle: %v, %v", shown, failed)
	}
	one.look(a)
	two.look(a)
	if one.own(tab) != "" || two.own(tab) != second {
		t.Error("closed the other daemon's")
	}
	one.config("sidecar.width = 50\n")
	one.look(a)
	for _, c := range s.Calls("session.resize_pane") {
		if strings.Contains(string(c.Payload), `"ratio":0.5`) {
			t.Error("resized the other daemon's")
		}
	}
	sidecarShell(s, a)
	one.look()
	if two.own(tab) != second {
		t.Error("the first daemon closed the second one's")
	}
	two.look()
	if two.own(tab) != "" {
		t.Error("the second daemon left its own")
	}
}

func TestSidecarToggle(t *testing.T) {
	s, p, session, one, a, _ := sidecarTab1(t)
	two, b := s.AddTab(session, "two")
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.config("sidecar.auto_show = false\n")
	d.look(a)
	d.expectCalls("without auto-show", 0, 0)

	toggle := func(want bool, q wire.SidecarToggle) {
		t.Helper()
		if shown, failed := d.toggle(testContext(t), q); failed != nil || shown != want {
			t.Errorf("%+v: shown %v, %v", q, shown, failed)
		}
		d.look(a)
		if got := d.own(one) != ""; got != want {
			t.Errorf("%+v: there is %v", q, got)
		}
	}
	toggle(true, wire.SidecarToggle{Block: a, Session: session})
	toggle(false, wire.SidecarToggle{Block: d.own(one)})
	for _, q := range []wire.SidecarToggle{{Tab: two}, {Block: b}, {Session: session}, {Tab: "window:9"}, {Block: "block:9"}} {
		if _, failed := d.toggle(testContext(t), q); failed == nil || failed.Code != wire.CodeNoAgent {
			t.Errorf("%+v: %v", q, failed)
		}
	}
	s.Focus(a)
	eventually(t, "the tab is active", func() bool { return d.model.tab(a).active })
	toggle(true, wire.SidecarToggle{Session: session, Block: "block:gone"})

	// Closed by hand: Rex may keep the pane for an undo, which must not bring a
	// second sidecar.
	byHand := d.own(one)
	s.ClosePane(byHand)
	d.look(a)
	toggle(true, wire.SidecarToggle{Tab: one})
	if calls := s.Calls("block.close"); calls[len(calls)-1].BlockID != byHand || d.own(one) == byHand {
		t.Errorf("the last one closed is %s, not %s", calls[len(calls)-1].BlockID, byHand)
	}
	if got := sidecarPanes(t, p); len(got) != 1 {
		t.Errorf("ui.json has %v", got)
	}
	shown := d.own(one)
	s.Refuse("block.close", shown, rex.CodeBadRequest)
	if _, failed := d.toggle(testContext(t), wire.SidecarToggle{Tab: one}); failed == nil || failed.Code != wire.CodeFailed {
		t.Errorf("a refused close: %v", failed)
	}
	s.Refuse("block.close", shown, "")
	sidecarShell(s, a)
	d.look()
	if len(sidecarPanes(t, p)) != 0 {
		t.Error("a sidecar from a toggle stays without an agent")
	}
}

func TestToggleThatStartedTheDaemon(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.look(a)
	own := d.own(tab)
	toggle := func(what string, started, want bool) {
		t.Helper()
		shown, failed := d.toggle(testContext(t), wire.SidecarToggle{Block: a, Started: started})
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

	d.stop()
	d = startSidecars(t, s, p)
	d.look(a)
	toggle("one from an earlier daemon", true, false)
}

func TestChangedSettings(t *testing.T) {
	s, p, session, one, a, _ := sidecarTab1(t)
	two, b := s.AddTab(session, "two")
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.config("sidecar.auto_show = false\n")
	d.look(a)
	d.config("log.level = \"error\"\n")
	d.look(a)
	d.expectCalls("turned on beside an open agent", 0, 0)
	if d.settings.level.Level() != slog.LevelError {
		t.Error("the log level stays")
	}
	s.SetProcess(b, program(8, "claude", "/src"))
	d.look(a, b)
	d.expectCalls("a new agent", 1, 0)

	ratio := func() float64 {
		return sidecarWindow(t, s, b).Layers[0].Layout.Split.Ratio
	}
	eventually(t, "the first share", func() bool { return len(s.Calls("session.resize_pane")) == 1 })
	d.config("sidecar.width = 40\n")
	d.look(a, b)
	if ratio() != 0.6 || len(s.Calls("session.resize_pane")) != 2 {
		t.Errorf("share %v after %d resizes", ratio(), len(s.Calls("session.resize_pane")))
	}
	for range 2 {
		d.config("sidecar.auto_show = \n")
		d.look(a, b)
	}
	if ratio() != 0.6 || d.own(two) == "" || d.own(one) != "" || d.settings.load().Sidecar != (config.Sidecar{AutoShow: true, Width: 40}) {
		t.Errorf("a broken file changed the settings to %+v", d.settings.load())
	}
	if n := strings.Count(d.logs.String(), "settings not used"); n != 1 {
		t.Errorf("logged %d times: %s", n, d.logs)
	}
}

func TestSidecarThatCantOpen(t *testing.T) {
	s, p, session, tab, a, b := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	s.Refuse("session.new_split", session, rex.CodeNotFound)
	d.look(a)
	d.look(a)
	d.expectCalls("the anchor is gone", 2, 0)
	if n := strings.Count(d.logs.String(), "no sidecar opened in"); n != 1 {
		t.Errorf("logged %d times: %s", n, d.logs)
	}
	sidecarShell(s, a)
	d.look()
	s.Refuse("session.new_split", session, rex.CodeConflict)
	s.SetProcess(a, program(8, "claude", "/src"))
	d.look(a)
	d.expectCalls("a limit", 3, 0)
	if _, err := d.open(testContext(t), tab, sidecarTab{session: session, agents: d.model.status().Agents}, 30); err == nil {
		t.Error("opened one in a tab without a layout")
	}
	if len(s.Calls("session.new_layer")) != 0 {
		t.Error("opened a float")
	}

	sidecarShell(s, a)
	d.look()
	s.Refuse("session.new_split", session, "")
	s.Refuse("session.view", session, rex.CodeConflict)
	s.SetProcess(b, program(9, "claude", "/src"))
	d.look(b)
	d.expectCalls("an unreadable session", 3, 0)
	s.Refuse("session.view", session, "")
	d.look(b)
	d.expectCalls("a readable session", 4, 0)
	eventually(t, "the share", func() bool { return len(s.Calls("session.resize_pane")) == 1 })
	// The next daemon has no change of the tab to read, which would fail here.
	d.stop()
	d = startSidecars(t, s, p)
	d.look(b)
	s.Refuse("session.view", session, rex.CodeConflict)
	uiMust(t, d.ui.setSidecarClosed(d.instance, "window:unread", true))
	sidecarShell(s, b)
	d.look()
	if !d.model.status().Rex.Connected {
		t.Error("the daemon does nothing at all")
	}
	if d.own(tab) == "" || len(sidecarPanes(t, p)) != 1 {
		t.Error("closed a sidecar without knowing its tab")
	}
	if !d.ui.sidecarClosed(d.instance, "window:unread") {
		t.Error("forgot a closed sidecar without knowing its tab")
	}
}

// The model is behind Rex: it knows neither that the agent's pane is gone nor that
// another agent has started.
func TestSidecarWhileTheModelIsBehind(t *testing.T) {
	for _, closed := range []bool{false, true} {
		s, p, _, tab, a, b := sidecarTab1(t)
		s.SetProcess(a, program(7, "claude", "/src"))
		d := startSidecars(t, s, p)
		d.look(a)
		pane := d.own(tab)
		if closed {
			s.ClosePane(pane)
			d.look(a)
		}

		asked, release := make(chan struct{}), make(chan struct{})
		s.BeforeAnswer("process", func() { close(asked); <-release })
		s.SetProcess(b, program(8, "claude", "/src"))
		result(t, "the model's question", asked)
		s.ClosePane(a)
		d.update(testContext(t))
		close(release)
		d.look(b)
		d.expectCalls("another agent took over", 1, 0)
		if (d.own(tab) == pane) == closed || d.ui.sidecarClosed(d.instance, tab) != closed {
			t.Errorf("closed by the user %v: pane %q, ui.json %+v", closed, d.own(tab), d.ui.data)
		}
	}
}

// sidecarBlocks are the panes with a sidecar's label.
func sidecarBlocks(t *testing.T, s *rextest.Server) (found []string) {
	t.Helper()
	for _, w := range sidecarWindows(t, s) {
		for _, b := range w.Layers[0].Blocks {
			if strings.HasPrefix(b.Label, sidecarLabel) {
				found = append(found, b.BlockID)
			}
		}
	}
	return found
}

func TestSidecarWithoutAnAnswer(t *testing.T) {
	for _, what := range []string{"disconnected", "too slow", "another daemon's", "without its agent"} {
		t.Run(what, func(t *testing.T) {
			s, p, _, tab, a, _ := sidecarTab1(t)
			d := startSidecars(t, s, p)
			d.look()
			s.SetProcess(a, program(7, "claude", "/src"))
			eventually(t, "the agent", func() bool { return len(d.model.status().Agents) == 1 })
			if what == "too slow" {
				d.opener.limit = 300 * time.Millisecond
				release := make(chan struct{})
				s.BeforeAnswer("session.new_split", func() { <-release })
				d.update(testContext(t))
				close(release)
			} else {
				s.BeforeAnswer("session.new_split", s.DropConnections)
				d.update(testContext(t))
				eventually(t, "the reconnect", func() bool {
					return len(s.Calls("session.bootstrap")) == 2 && d.model.status().Rex.Connected
				})
			}
			if len(sidecarPanes(t, p)) != 0 {
				t.Fatal("already known")
			}

			d.look(a)
			d.expectCalls("the pane's program hasn't started", 1, 0)
			if _, failed := d.toggle(testContext(t), wire.SidecarToggle{Tab: tab}); failed == nil || failed.Code != wire.CodeFailed {
				t.Errorf("toggle: %v", failed)
			}
			panes := sidecarBlocks(t, s)
			if len(panes) != 1 {
				t.Fatalf("panes %q", panes)
			}
			if what == "another daemon's" {
				s.SetProcess(panes[0], program(9, d.opener.binary, "/src"))
				d.look(a)
				d.expectCalls("maybe ours", 1, 0)
				sidecarGiveUp(d, tab)
				d.look(a)
				d.expectCalls("not ours", 2, 0)
				if own := d.own(tab); own == "" || own == panes[0] {
					t.Errorf("our sidecar is %q", own)
				}
				return
			}
			if what == "without its agent" {
				sidecarShell(s, a)
				d.look()
				d.programs[panes[0]] = true
				d.look()
				d.expectCalls("the agent left first", 1, 1)
				return
			}
			d.programs[panes[0]] = true
			d.look(a)
			d.expectCalls("found", 1, 0)
			if d.own(tab) != panes[0] || d.ui.sidecarClosed(d.instance, tab) {
				t.Errorf("ui.json has %+v", d.ui.data)
			}
			eventually(t, "its share", func() bool { return len(s.Calls("session.resize_pane")) == 1 })
			sidecarShell(s, a)
			d.look()
			d.expectCalls("the agent left", 1, 1)
		})
	}
}

// sidecarGiveUp lets the time pass in which a lost sidecar may still appear.
func sidecarGiveUp(d *sidecarTrial, tab string) {
	lost := d.lost[tab]
	lost.until = time.Now()
	d.lost[tab] = lost
}

// sidecarLate loses the first requests for a split on their way to Rex.
type sidecarLate struct {
	rex.API
	losses int
}

func (l *sidecarLate) Call(ctx context.Context, method string, payload, out any) (uint64, error) {
	if method == "session.new_split" && l.losses > 0 {
		l.losses--
		return 0, context.DeadlineExceeded
	}
	return l.API.Call(ctx, method, payload, out)
}

func TestSidecarThatOpensLate(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	d := startSidecars(t, s, p)
	d.config("sidecar.auto_show = false\n")
	s.SetProcess(a, program(7, "claude", "/src"))
	d.look(a)
	d.opener.rex = &sidecarLate{d.opener.rex, 1}
	toggle := func() *wire.Error {
		_, failed := d.toggle(testContext(t), wire.SidecarToggle{Tab: tab})
		return failed
	}
	if toggle() == nil {
		t.Fatal("no error without an answer")
	}
	if toggle() == nil {
		t.Error("opened a second one while the first may still come")
	}
	d.expectCalls("at once", 0, 0)
	sidecarGiveUp(d, tab)
	if failed := toggle(); failed != nil {
		t.Errorf("later: %v", failed)
	}
	d.expectCalls("later", 1, 0)

	late := s.AddSplit(b)
	s.LabelPane(late, "Sidecar: editor")
	d.programs[late] = true
	d.look(a)
	if got := sidecarPanes(t, p); len(got) != 2 || got[late].Tab != tab {
		t.Errorf("ui.json has %v", got)
	}
	sidecarShell(s, a)
	d.look()
	if got := sidecarBlocks(t, s); len(got) != 0 {
		t.Errorf("left without an agent: %q", got)
	}
}

func TestTwoSidecarsWithoutAnAnswer(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	d := startSidecars(t, s, p)
	d.config("sidecar.auto_show = false\n")
	s.SetProcess(a, program(7, "claude", "/src"))
	d.look(a)
	d.opener.rex = &sidecarLate{d.opener.rex, 2}
	var late []string
	for range 2 {
		if _, failed := d.toggle(testContext(t), wire.SidecarToggle{Tab: tab}); failed == nil {
			t.Fatal("no error without an answer")
		}
		sidecarGiveUp(d, tab)
		pane := s.AddSplit(b)
		s.LabelPane(pane, "Sidecar: editor")
		late = append(late, pane)
	}
	for i, pane := range late {
		d.programs[pane] = true
		d.look(a)
		if got := sidecarPanes(t, p); len(got) != i+1 || got[pane].Tab != tab {
			t.Errorf("pane %d: ui.json has %v", i+1, got)
		}
	}

	before := len(s.Calls("session.resize_pane"))
	d.config("sidecar.auto_show = false\nsidecar.width = 40\n")
	d.update(testContext(t))
	resized := map[string]bool{}
	for _, c := range s.Calls("session.resize_pane")[before:] {
		var p struct {
			After string  `json:"after_block_id"`
			Ratio float64 `json:"ratio"`
		}
		uiMust(t, json.Unmarshal(c.Payload, &p))
		resized[p.After] = resized[p.After] || p.Ratio == 0.6
	}
	if !resized[late[0]] || !resized[late[1]] {
		t.Errorf("resized %v", resized)
	}

	s.ClosePane(late[0])
	for range 10 {
		d.update(testContext(t))
	}
	if d.ui.sidecarClosed(d.instance, tab) || strings.Contains(d.logs.String(), "sidecar closed in its tab") {
		t.Errorf("one of two closed by hand: log %s", d.logs)
	}
}

// The first opening completes while the second one is still awaited.
func TestToggleBetweenTwoLateSidecars(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	d := startSidecars(t, s, p)
	d.config("sidecar.auto_show = false\n")
	s.SetProcess(a, program(7, "claude", "/src"))
	d.look(a)
	d.opener.rex = &sidecarLate{d.opener.rex, 2}
	toggle := func() (bool, *wire.Error) { return d.toggle(testContext(t), wire.SidecarToggle{Tab: tab}) }
	_, _ = toggle()
	sidecarGiveUp(d, tab)
	_, _ = toggle()
	first := s.AddSplit(b)
	s.LabelPane(first, "Sidecar: editor")
	d.programs[first] = true
	d.look(a)
	if shown, failed := toggle(); shown || failed != nil || sidecarWindow(t, s, first).WindowID != "" {
		t.Errorf("hiding the first: shown %v, %v", shown, failed)
	}
	if _, failed := toggle(); failed == nil {
		t.Error("opened a third one while the second may still come")
	}
}

func TestSidecarNeighbour(t *testing.T) {
	pane := func(id string) *rex.Layout { return &rex.Layout{BlockID: id} }
	split := func(direction string, before, after *rex.Layout) *rex.Layout {
		return &rex.Layout{Split: &rex.Split{Direction: direction, Before: before, After: after}}
	}
	const h, v = rex.SplitHorizontal, rex.SplitVertical
	for _, c := range []struct {
		name   string
		layout *rex.Layout
		want   string
	}{
		{"one pane", split(h, pane("a"), pane("side")), "a"},
		{"two beside each other", split(h, split(h, pane("a"), pane("b")), pane("side")), "a"},
		{"two above each other", split(h, split(v, pane("a"), pane("b")), pane("side")), "a"},
		{"deeper on the left", split(h, split(v, split(h, pane("a"), pane("b")), pane("c")), pane("side")), "a"},
		{"nested on the right", split(v, pane("a"), split(h, pane("b"), pane("side"))), "b"},
		{"nested on the left", split(h, split(h, pane("a"), pane("side")), pane("b")), "a"},
		{"on the left", split(h, pane("side"), pane("a")), ""},
		{"below", split(v, pane("a"), pane("side")), ""},
		{"above another pane", split(h, pane("a"), split(v, pane("side"), pane("b"))), ""},
		{"alone", pane("side"), ""},
	} {
		float := rex.Layer{Kind: rex.LayerFloating, Layout: split(h, pane("x"), pane("side"))}
		w := rex.Window{Layers: []rex.Layer{{Kind: rex.LayerTiled, Layout: c.layout}, float}}
		if got := neighbour(w, rex.SplitHorizontal, "side"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestChangedWidth(t *testing.T) {
	s, p, session, _, a, b := sidecarTab1(t)
	other := s.AddSession("other")
	_, c := s.AddTab(other, "two")
	s.SetProcess(a, program(7, "claude", "/src"))
	s.SetProcess(c, program(8, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.look(a, c)
	resizes := func() int { return len(s.Calls("session.resize_pane")) }
	eventually(t, "the first shares", func() bool { return resizes() == 2 })
	ratio := func(pane string) float64 { return sidecarWindow(t, s, pane).Layers[0].Layout.Split.Ratio }

	// The next daemon has no change of the tabs to read, which would fail here and
	// stop it for 5 seconds, and no share that it still sets.
	d.stop()
	d = startSidecars(t, s, p)
	d.look(a, c)
	s.Refuse("session.view", session, rex.CodeConflict)
	s.Refuse("session.resize_pane", other, rex.CodeConflict)
	d.config("sidecar.width = 40\n")
	d.look(a, c)
	if ratio(a) != 0.7 || ratio(c) != 0.7 {
		t.Fatalf("shares %v and %v", ratio(a), ratio(c))
	}
	s.Refuse("session.view", session, "")
	s.Refuse("session.resize_pane", other, "")
	d.look(a, c)
	if ratio(a) != 0.6 || ratio(c) != 0.6 {
		t.Errorf("shares %v and %v", ratio(a), ratio(c))
	}
	if got := sidecarWindow(t, s, b).Layers[0].Layout.Split.Before.Split.Ratio; got != 0.5 {
		t.Errorf("the user's own split has %v", got)
	}
}

func TestWidthChangedWhileOneOpens(t *testing.T) {
	s, p, _, _, a, _ := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.opener.settle = 300 * time.Millisecond
	d.look(a)
	d.config("sidecar.width = 40\n")
	d.look(a)
	eventually(t, "both resizes", func() bool { return len(s.Calls("session.resize_pane")) == 2 })
	if got := sidecarWindow(t, s, a).Layers[0].Layout.Split.Ratio; got != 0.6 {
		t.Errorf("share %v", got)
	}
}

// beforeResize runs f once, when a width is read but not sent yet.
type beforeResize struct {
	rex.API
	once sync.Once
	f    func()
}

func (b *beforeResize) Call(ctx context.Context, method string, payload, out any) (uint64, error) {
	if method == "session.resize_pane" {
		first := false
		b.once.Do(func() { first = true })
		if first {
			b.f()
		}
	}
	return b.API.Call(ctx, method, payload, out)
}

func TestWidthChangedDuringAResize(t *testing.T) {
	s, p, _, _, a, _ := sidecarTab1(t)
	s.SetProcess(a, program(7, "claude", "/src"))
	d := startSidecars(t, s, p)
	d.opener.settle = 100 * time.Millisecond
	d.opener.rex = &beforeResize{API: d.model.connection(), f: func() {
		d.config("sidecar.width = 40\n")
		d.update(testContext(t))
	}}
	d.look(a)
	eventually(t, "the old width", func() bool { return len(s.Calls("session.resize_pane")) >= 2 })
	eventually(t, "the new width again", func() bool {
		return sidecarWindow(t, s, a).Layers[0].Layout.Split.Ratio == 0.6
	})
}

func TestToggleBeforeRexIsThere(t *testing.T) {
	p := isolate(t)
	m := followModel()
	current := &settings{path: p.Settings(), log: m.log, level: &slog.LevelVar{}, plugins: newPlugins(p, "", m.log)}
	d := newSidecars(m, &sources{}, current, uiLoad(t, p.UI()), "/bin/raptorpack", "/home/me", make(chan struct{}, 1))
	if _, failed := d.toggle(testContext(t), wire.SidecarToggle{Tab: "t"}); failed == nil || failed.Code != wire.CodeNoAgent {
		t.Errorf("toggle: %v", failed)
	}
}

// The whole daemon, with its own loop.
func TestSidecarInTheDaemon(t *testing.T) {
	s, p, session, tab, a, _ := sidecarTab1(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	s.SetProcess(a, program(os.Getpid(), "claude", "/src"))
	start(t, p, "1", false)
	ui := func() map[string]uiPane { return sidecarPanes(t, p) }
	eventually(t, "a sidecar", func() bool { return len(ui()) == 1 })
	var side string
	for block, pane := range ui() {
		side = block
		if pane != (uiPane{Session: session, Tab: tab, Label: "Sidecar: editor"}) {
			t.Errorf("pane %+v", pane)
		}
	}

	ctx := testContext(t)
	pane := hook(t, p.Socket(), side)
	code := func(method string, params any) string {
		failed, _ := errors.AsType[*wire.Error](pane.Call(ctx, method, params, nil))
		if failed == nil {
			return ""
		}
		return failed.Code
	}
	if got := code(wire.MethodSessionPin, wire.SessionPin{Block: a}); got != wire.CodeBadParams {
		t.Errorf("a pin before the follow: %q", got)
	}
	var folds wire.Folds
	uiMust(t,
		pane.Subscribe(ctx, wire.EventFolds),
		pane.Call(ctx, wire.MethodSessionFold, wire.SessionFold{Box: "Plan", Folded: true}, nil),
		pane.Call(ctx, wire.MethodSessionFollow, nil, &folds),
		pane.Call(ctx, wire.MethodSessionFollow, nil, nil),
		pane.Call(ctx, wire.MethodSessionPin, wire.SessionPin{Block: a}, nil),
	)
	if !slices.Equal(folds.Folded, []string{"Plan"}) || !slices.Equal(uiLoad(t, p.UI()).folded(), folds.Folded) {
		t.Errorf("folds %v", folds)
	}
	event := result(t, "the folds", pane.Events())
	if event.Name != wire.EventFolds || !bytes.Equal(event.Data, []byte(`{"folded":["Plan"]}`)) {
		t.Errorf("event %s %s", event.Name, event.Data)
	}
	event = result(t, "a snapshot", pane.Events())
	for event.Name == wire.EventSessionHidden { // the model may not know the pane yet
		event = result(t, "a snapshot", pane.Events())
	}
	var shown sessiontab.Snapshot
	uiMust(t, json.Unmarshal(event.Data, &shown))
	if event.Name != wire.EventSessionSnapshot || shown.Selected != a || shown.Tab != "editor" {
		t.Errorf("event %s %s", event.Name, event.Data)
	}

	plain := dial(t, p.Socket(), "sidecar")
	for method, params := range map[string]any{
		wire.MethodSessionFollow: nil, wire.MethodSessionFold: wire.SessionFold{}, wire.MethodSidecarToggle: wire.SidecarToggle{},
		wire.MethodSidecarAutoShow: 3,
	} {
		if failed, ok := errors.AsType[*wire.Error](plain.Call(ctx, method, params, nil)); !ok || failed.Code != wire.CodeBadParams {
			t.Errorf("%s: %v", method, failed)
		}
	}
	var auto wire.SidecarAutoShow
	uiMust(t, plain.Call(ctx, wire.MethodSidecarAutoShow, nil, &auto))
	if auto.On == nil || !*auto.On {
		t.Errorf("auto-show is %v", auto.On)
	}
	off := false
	uiMust(t, plain.Call(ctx, wire.MethodSidecarAutoShow, wire.SidecarAutoShow{On: &off}, &auto))
	if data, _ := os.ReadFile(p.Settings()); *auto.On || string(data) != "[sidecar]\nauto_show = false\n" {
		t.Errorf("auto-show is %v, saved %s", *auto.On, data)
	}
	var toggled wire.SidecarShown
	uiMust(t, plain.Call(ctx, wire.MethodSidecarToggle, wire.SidecarToggle{Block: a}, &toggled))
	if toggled.Shown || sidecarWindow(t, s, side).WindowID != "" {
		t.Error("still shown")
	}
	leaving := dial(t, p.Socket(), "sidecar")
	uiMust(t, leaving.Call(ctx, wire.MethodSidecarToggle, wire.SidecarToggle{Block: a}, &toggled))
	leaving.Close()
	if !toggled.Shown || len(ui()) != 1 {
		t.Error("not shown again")
	}

	// Only the timer sees a changed file.
	resizes := func() int { return len(s.Calls("session.resize_pane")) }
	eventually(t, "the second one's share", func() bool { return resizes() == 2 })
	time.Sleep(300 * time.Millisecond)
	uiMust(t, os.WriteFile(p.Settings(), []byte("sidecar.width = 40\n"), 0o600))
	eventually(t, "the new width", func() bool { return resizes() == 3 })

	sidecarShell(s, a)
	eventually(t, "no sidecar", func() bool { return len(ui()) == 0 })
	if n := len(sidecarWindows(t, s)[0].Layers[0].Blocks); n != 2 {
		t.Errorf("%d panes in the tab", n)
	}
}

func TestLostSidecarInTheDaemon(t *testing.T) {
	s, p, _, _, a, _ := sidecarTab1(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	s.SetProcess(a, program(os.Getpid(), "claude", "/src"))
	s.BeforeAnswer("session.new_split", s.DropConnections)
	start(t, p, "1", false)
	eventually(t, "the sidecar", func() bool { return len(s.Calls("session.new_split")) == 1 })
	side := sidecarBlocks(t, s)[0]
	uiMust(t, hook(t, p.Socket(), side).Subscribe(testContext(t), wire.EventFolds))
	eventually(t, "its record", func() bool { return len(sidecarPanes(t, p)) == 1 })
	if _, ours := sidecarPanes(t, p)[side]; !ours {
		t.Error("opened another one")
	}
}

func TestFollowTellsTheSession(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "one")
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(3 * time.Second)
		if got := f.last().Session; got != "one" {
			t.Errorf("session %q", got)
		}
	})
}
