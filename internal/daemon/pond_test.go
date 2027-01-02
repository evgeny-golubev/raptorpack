package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// pondConfig turns the sidecars' auto-show off, so only strips open.
const pondConfig = "[sidecar]\nauto_show = false\n"

// pondTrial is a daemon's ponds beside its sidecars on a fake Rex, without their own
// loops: look has both catch up.
type pondTrial struct {
	*ponds
	*sidecarTrial
	rows *atomic.Int64 // that every strip shows
}

// pondSized is a fake Rex whose blocks have a size.
type pondSized struct {
	rex.API
	rows *atomic.Int64
}

func (r pondSized) Block(ctx context.Context, session, block, method string, args, out any) (uint64, error) {
	if method == "size" {
		data, _ := json.Marshal(map[string]int64{"columns": 80, "rows": r.rows.Load()})
		return 0, json.Unmarshal(data, out)
	}
	return r.API.Block(ctx, session, block, method, args, out)
}

func startPonds(t *testing.T, s *rextest.Server, p paths.Paths, config string) *pondTrial {
	t.Helper()
	d := &pondTrial{sidecarTrial: startSidecars(t, s, p), rows: &atomic.Int64{}}
	d.config(config)
	d.rows.Store(4)
	d.opener.rex = pondSized{API: d.model.connection(), rows: d.rows}
	d.ponds = newPonds(d.sidecars, make(chan struct{}, 1))
	return d
}

// look waits until the model has these agents, and then updates the sidecars and the
// ponds twice, since the second time must change nothing.
func (d *pondTrial) look(agents ...string) {
	d.t.Helper()
	d.sidecarTrial.look(agents...)
	for range 2 {
		if d.update(testContext(d.t)) {
			d.t.Error("waits for a sidecar that was decided")
		}
	}
}

// strip is the one that ui.json has for the tab, when Rex still has it too.
func (d *pondTrial) strip(tab string) string {
	d.t.Helper()
	for block, p := range pondPanes(sidecarPanes(d.t, d.p)) {
		if p.Tab == tab && sidecarWindow(d.t, d.rex, block).WindowID != "" {
			return block
		}
	}
	return ""
}

func (d *pondTrial) toggles(want bool, q wire.SidecarToggle, tab string) {
	d.t.Helper()
	if shown, failed := d.toggle(testContext(d.t), q); failed != nil || shown != want {
		d.t.Errorf("%+v: shown %v, %v", q, shown, failed)
	}
	if got := d.strip(tab) != ""; got != want {
		d.t.Errorf("%+v: there is %v", q, got)
	}
}

func (d *pondTrial) refused(q wire.SidecarToggle, code, message string) {
	d.t.Helper()
	if _, failed := d.toggle(testContext(d.t), q); failed == nil || failed.Code != code || !strings.Contains(failed.Message, message) {
		d.t.Errorf("toggle %+v: %v, want %s with %q", q, failed, code, message)
	}
}

func (d *pondTrial) restarts() {
	d.t.Helper()
	before := d.model.status().Rex.InstanceID
	d.rex.Restart()
	eventually(d.t, "the new server", func() bool {
		now := d.model.status().Rex
		return now.Connected && now.InstanceID != before
	})
}

func pondAgent(pid int) rex.Process { return program(pid, "claude", "/src") }

func TestPondComesAndGoesWithTheAgents(t *testing.T) {
	s, p, session, tab, a, b := sidecarTab1(t)
	d := startPonds(t, s, p, pondConfig)
	d.look()
	d.expectCalls("without an agent", 0, 0)
	top := sidecarWindow(t, s, a).Top()

	s.SetProcess(b, pondAgent(7))
	d.look(b)
	d.expectCalls("an agent", 1, 0)
	strip := d.strip(tab)
	split := openPayload(t, s, "session.new_split")
	block := split["layout"].(map[string]any)["block"].(map[string]any)
	if split["session_id"] != session || split["anchor_id"] != top || split["direction"] != "vertical" || split["side"] != "after" ||
		split["ratio"] != 0.912 || split["focus"] != false || len(block) != 2 || block["label"] != "Crabs" || block["flavor"] != pondFlavor {
		t.Errorf("split %v", split)
	}
	if got := sidecarPanes(t, p)[strip]; got != (uiPane{Session: session, Tab: tab, Label: "Crabs", Flavor: pondFlavor}) {
		t.Errorf("recorded %+v", got)
	}
	if root := sidecarWindow(t, s, strip).Layers[0].Layout.Split; root.Direction != rex.SplitVertical || root.After.BlockID != strip {
		t.Errorf("layout %+v", root)
	}
	eventually(t, "the share", func() bool { return len(s.Calls("session.resize_pane")) == 1 })
	if got := openPayload(t, s, "session.resize_pane"); got["direction"] != "vertical" || got["before_block_id"] != a ||
		got["after_block_id"] != strip || got["ratio"] != 0.912 {
		t.Errorf("resize %v", got)
	}

	s.SetProcess(a, pondAgent(8))
	d.look(a, b)
	sidecarShell(s, b)
	d.look(a)
	d.expectCalls("another agent", 1, 0)
	s.ClosePane(a)
	d.look()
	d.expectCalls("the last agent's pane closed", 1, 1)
	if len(sidecarPanes(t, p)) != 0 {
		t.Errorf("ui.json has %v", sidecarPanes(t, p))
	}
}

func TestPondWithoutAutoShow(t *testing.T) {
	s, p, session, one, a, _ := sidecarTab1(t)
	two, b := s.AddTab(session, "two")
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig+"[pond]\nauto_show = false\n")
	d.look(a)
	d.expectCalls("without auto-show", 0, 0)

	d.toggles(true, wire.SidecarToggle{Block: a}, one)
	d.look(a)
	d.toggles(false, wire.SidecarToggle{Block: d.strip(one)}, one)
	if !d.ui.pondClosed(d.instance, one) || len(sidecarPanes(t, p)) != 0 {
		t.Errorf("ui.json has %+v", d.ui.data)
	}
	d.toggles(true, wire.SidecarToggle{Tab: one}, one)

	// In a tab without an agent it stays, also after one came and went.
	s.Focus(b)
	d.toggles(true, wire.SidecarToggle{Session: session, Block: "block:gone"}, two)
	d.look(a)
	s.SetProcess(b, pondAgent(8))
	d.look(a, b)
	sidecarShell(s, b)
	d.look(a)
	if d.strip(two) == "" {
		t.Error("the strip of a tab without an agent closed")
	}
	d.toggles(false, wire.SidecarToggle{Block: b}, two)
	d.look(a)
	d.refused(wire.SidecarToggle{Tab: "window:9"}, wire.CodeFailed, "no such tab")
	d.refused(wire.SidecarToggle{Block: "block:9"}, wire.CodeFailed, "no such tab")

	sidecarShell(s, a)
	d.look()
	if d.strip(one) != "" || len(sidecarPanes(t, p)) != 0 {
		t.Error("a strip from a toggle in an agent's tab stays without an agent")
	}
}

func TestPondThatTheUserClosed(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.look(a)
	s.ClosePane(d.strip(tab))
	d.look(a)
	s.SetProcess(b, pondAgent(8))
	d.look(a, b)
	d.expectCalls("closed by the user", 1, 0)

	d.stop()
	d = startPonds(t, s, p, pondConfig)
	d.look(a, b)
	d.expectCalls("after a restart", 1, 0)
	sidecarShell(s, a)
	sidecarShell(s, b)
	d.look()
	if len(sidecarPanes(t, p)) != 0 || d.ui.pondClosed(d.instance, tab) {
		t.Errorf("without agents ui.json has %+v", d.ui.data)
	}
	s.SetProcess(a, pondAgent(9))
	d.look(a)
	if d.strip(tab) == "" {
		t.Error("the next agent has no strip")
	}
}

func TestPondToggleThatStartedTheDaemon(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.look(a)
	own := d.strip(tab)
	d.toggles(true, wire.SidecarToggle{Block: a, Started: true}, tab)
	if d.strip(tab) != own {
		t.Error("opened a second one")
	}
	d.toggles(false, wire.SidecarToggle{Block: a}, tab)
}

func TestNoPondBesideTheDashboard(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	s.FlavorPane(b, dashboardFlavor)
	s.LabelPane(b, dashboardLabel)
	d := startPonds(t, s, p, pondConfig)
	d.look(a)
	d.expectCalls("the Dashboard's tab", 0, 0)
	d.refused(wire.SidecarToggle{Tab: tab}, wire.CodeFailed, "Agent Dashboard's tab has no pond")
}

func TestNoPondBesideAForeignOne(t *testing.T) {
	s, p, _, tab, a, b := sidecarTab1(t)
	s.LabelPane(b, "Crabs")
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.look(a)
	d.expectCalls("beside 1.x's", 0, 0)
	d.refused(wire.SidecarToggle{Tab: tab}, wire.CodeFailed, "another program's pond")

	s.ClosePane(b)
	d.look(a)
	d.expectCalls("once 1.x's closed", 1, 0)
}

func TestPondAdopted(t *testing.T) {
	s, p, session, one, a, _ := sidecarTab1(t)
	two, b := s.AddTab(session, "two")
	// Nothing but the strip names this session after a restart of Rex.
	quiet := s.AddSession("quiet")
	three, c := s.AddTab(quiet, "three")
	s.SetProcess(a, pondAgent(7))
	s.SetProcess(b, pondAgent(8))
	d := startPonds(t, s, p, pondConfig)
	d.look(a, b)
	d.toggles(true, wire.SidecarToggle{Block: c}, three)
	own := []string{d.strip(one), d.strip(two), d.strip(three)}
	same := func(what string) {
		t.Helper()
		d.look(a, b)
		if got := []string{d.strip(one), d.strip(two), d.strip(three)}; !slices.Equal(got, own) {
			t.Errorf("%s: strips %q, not %q", what, got, own)
		}
		d.expectCalls(what, 3, 0)
	}
	d.stop()
	d = startPonds(t, s, p, pondConfig)
	same("the next daemon")

	d.restarts()
	same("the next Rex")
	d.toggles(false, wire.SidecarToggle{Block: c}, three)
	sidecarShell(s, a)
	d.look(b)
	d.expectCalls("an agent left", 3, 2)
}

// Rex brings the agents' panes back as shells, until resume types into them.
func TestPondWaitsForResume(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig+"[pond]\nauto_show = false\n")
	d.look(a)
	d.toggles(true, wire.SidecarToggle{Block: a}, tab)
	restart := func() {
		t.Helper()
		sidecarShell(s, a)
		d.restarts()
		d.look()
	}
	restart()
	d.expectCalls("while its agent isn't back", 1, 0)
	s.SetProcess(a, pondAgent(8))
	d.look(a)
	sidecarShell(s, a)
	d.look()
	d.expectCalls("once its agent came and went", 1, 1)

	s.SetProcess(a, pondAgent(9))
	d.look(a)
	d.toggles(true, wire.SidecarToggle{Block: a}, tab)
	strip := d.strip(tab)
	if strip == "" {
		t.Fatal("no strip")
	}
	restart()
	d.held[strip] = time.Now()
	d.look()
	d.expectCalls("an agent that never came back", 2, 2)

	s.SetProcess(a, pondAgent(10))
	d.look(a)
	d.toggles(true, wire.SidecarToggle{Block: a}, tab)
	d.config(pondConfig + "[pond]\nauto_show = false\n[resume]\nenabled = false\n")
	restart()
	d.expectCalls("with resume off", 3, 3)
}

func TestPondWithoutAnAnswer(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.sidecarTrial.look(a)
	s.BeforeAnswer("session.new_split", s.DropConnections)
	d.update(testContext(t))
	eventually(t, "the reconnect", func() bool {
		return len(s.Calls("session.bootstrap")) == 2 && d.model.status().Rex.Connected
	})
	d.look(a)
	d.expectCalls("found", 1, 0)
	if d.strip(tab) == "" {
		t.Errorf("ui.json has %+v", d.ui.data)
	}
	d.toggles(false, wire.SidecarToggle{Tab: tab}, tab)
	d.toggles(true, wire.SidecarToggle{Tab: tab}, tab)
}

// late opens a strip that Rex has only after the call for it got no answer.
type late struct{ rex.API }

func (r late) Call(ctx context.Context, method string, payload, out any) (uint64, error) {
	if method == "session.new_split" {
		return 0, context.DeadlineExceeded
	}
	return r.API.Call(ctx, method, payload, out)
}

func TestPondThatOpensLate(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	d := startPonds(t, s, p, pondConfig)
	d.look()
	usual := d.opener.rex
	d.opener.rex = late{usual}
	d.refused(wire.SidecarToggle{Tab: tab}, wire.CodeFailed, "deadline")
	d.opener.rex = usual
	s.SetProcess(a, pondAgent(7))
	d.look(a)
	d.refused(wire.SidecarToggle{Tab: tab}, wire.CodeFailed, "just opening here")
	d.expectCalls("before Rex has it", 0, 0)

	strip := s.AddSplit(a)
	s.LabelPane(strip, pondLabel)
	s.FlavorPane(strip, pondFlavor)
	sidecarShell(s, a)
	d.look()
	d.expectCalls("found", 0, 0)
	if d.strip(tab) != strip || !sidecarPanes(t, p)[strip].Stays {
		t.Errorf("ui.json has %+v", d.ui.data)
	}
}

// The model reads a new pane after Rex has it, so its agent may not be known yet.
func TestPondWhileTheModelIsBehind(t *testing.T) {
	s, p, _, _, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.look(a)
	sidecarShell(s, a)
	eventually(t, "no agent", func() bool { return len(d.model.status().Agents) == 0 })
	d.model.mu.Lock()
	maps.DeleteFunc(d.model.tabs, func(block string, _ tab) bool { return block != a })
	d.model.mu.Unlock()
	d.update(testContext(t))
	d.expectCalls("a pane that the model doesn't have", 1, 0)
}

func TestPondTriesAgain(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.sidecarTrial.look(a)
	s.Refuse("session.new_split", d.model.status().Agents[0].SessionID, rex.CodeNotFound)
	d.update(testContext(t))
	s.Refuse("session.new_split", d.model.status().Agents[0].SessionID, "")
	d.look(a)
	d.expectCalls("the anchor was gone once", 2, 0)
	if d.strip(tab) == "" {
		t.Error("no strip")
	}

	s.Refuse("session.new_split", d.model.status().Agents[0].SessionID, rex.CodeNotFound)
	s.ClosePane(a)
	_, b := s.AddTab(d.model.allPanes().panes[0].session, "two")
	s.SetProcess(b, pondAgent(8))
	d.look(b)
	for range sidecarTries {
		d.look(b)
	}
	if got := len(s.Calls("session.new_split")) - 2; got != sidecarTries {
		t.Errorf("tried %d times, want %d", got, sidecarTries)
	}
}

func TestPondWaitsForOurLua(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.sidecarTrial.look(a)
	s.Unload(true)
	for range sidecarTries + 2 {
		d.update(testContext(t))
	}
	s.Unload(false)
	d.look(a)
	if d.strip(tab) == "" {
		t.Error("no strip once Rex has loaded it")
	}
}

func TestPondToggleFailures(t *testing.T) {
	s, p, session, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig+"[pond]\nauto_show = false\n")
	d.look(a)
	q := wire.SidecarToggle{Tab: tab}
	fails := func(method, id, message string) {
		t.Helper()
		before := sidecarPanes(t, p)
		s.Refuse(method, id, rex.CodeConflict)
		d.refused(q, wire.CodeFailed, message)
		s.Refuse(method, id, "")
		if got := sidecarPanes(t, p); !maps.Equal(got, before) || d.ui.pondClosed(d.instance, tab) {
			t.Errorf("%s: ui.json has %+v", method, d.ui.data)
		}
	}
	fails("session.list", "", "refuses session.list")
	fails("session.view", session, "try again")
	fails("session.new_split", session, "refuses session.new_split")
	d.toggles(true, q, tab)
	fails("block.close", d.strip(tab), "refuses block.close")

	d.stop()
	d.model.mu.Lock()
	d.model.shown.Rex.Connected = false
	d.model.mu.Unlock()
	d.refused(q, wire.CodeNoAgent, "isn't connected")
}

func TestPondSizedAgain(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.look(a)
	strip := d.strip(tab)
	resized := func(n int, share float64) func() bool {
		return func() bool {
			got := sidecarWindow(t, s, strip).Layers[0].Layout.Split.Ratio
			return len(s.Calls("session.resize_pane")) == n && got > share-0.001 && got < share+0.001
		}
	}
	eventually(t, "the first share", resized(1, 0.912))

	d.rows.Store(2)
	d.look(a)
	eventually(t, "a share for 3 rows", resized(2, 0.868))
	d.look(a)
	s.AddSplit(a)
	d.look(a)
	eventually(t, "the share after a new pane", resized(3, 0.868))
}

// The sidecar opens first, or it would cut the strip's width.
func TestPondBelowTheSidecar(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, "")
	eventually(t, "the agent", func() bool { return len(d.model.status().Agents) == 1 })
	if !d.update(testContext(t)) {
		t.Error("doesn't wait for the sidecar")
	}
	d.expectCalls("before the sidecar", 0, 0)
	d.look(a)
	d.expectCalls("both", 2, 0)
	strip := d.strip(tab)
	root := sidecarWindow(t, s, strip).Layers[0].Layout.Split
	if root.Direction != rex.SplitVertical || root.After.BlockID != strip || root.Before.Split == nil ||
		root.Before.Split.Direction != rex.SplitHorizontal {
		t.Errorf("the strip isn't below the sidecar: %+v", root)
	}
}

func TestSidecarOpenedAfterThePond(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.look(a)
	if shown, failed := d.sidecars.toggle(testContext(t), wire.SidecarToggle{Tab: tab}); failed != nil || !shown {
		t.Fatalf("the sidecar: shown %v, %v", shown, failed)
	}
	strip := d.strip(tab)
	root := sidecarWindow(t, s, strip).Layers[0].Layout.Split
	if root.Direction != rex.SplitVertical || root.After.BlockID != strip || root.Before.Split == nil ||
		root.Before.Split.Direction != rex.SplitHorizontal ||
		sidecarPanes(t, p)[root.Before.Split.After.BlockID].Flavor != sidecarFlavor {
		t.Errorf("the strip isn't below the sidecar: %+v", root)
	}
}

// The whole daemon, with its own loops.
func TestPondInTheDaemon(t *testing.T) {
	s, p, _, tab, a, _ := sidecarTab1(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	s.SetProcess(a, program(os.Getpid(), "claude", "/src"))
	uiMust(t, os.MkdirAll(p.Config, 0o700), os.WriteFile(p.Settings(), []byte(pondConfig), 0o600))
	ended := start(t, p, "1", false)
	strips := func() int { return len(pondPanes(sidecarPanes(t, p))) }
	eventually(t, "a strip", func() bool { return strips() == 1 })
	file := filepath.Join(p.Snap(), snap.FileName(tab)+".json")
	eventually(t, "the snapshot without a sidecar", func() bool { _, got, ok := readSnap(file); return ok && len(got.Members) == 1 })

	ctx := testContext(t)
	c := dial(t, p.Socket(), "sidecar")
	for _, params := range []any{wire.SidecarToggle{}, 3} {
		if failed, ok := errors.AsType[*wire.Error](c.Call(ctx, wire.MethodPondToggle, params, nil)); !ok || failed.Code != wire.CodeBadParams {
			t.Errorf("%v: %v", params, failed)
		}
	}
	for _, want := range []bool{false, true} {
		var toggled wire.SidecarShown
		uiMust(t, c.Call(ctx, wire.MethodPondToggle, wire.SidecarToggle{Block: a}, &toggled))
		if toggled.Shown != want || (strips() == 1) != want {
			t.Errorf("shown %v with %d strips, want %v", toggled.Shown, strips(), want)
		}
		if _, err := os.Stat(file); !want && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the snapshot after the strip: %v", err)
		}
	}

	uiMust(t, stopForUninstall(ctx, p), result(t, "the daemon's end", ended))
	if n := len(sidecarWindow(t, s, a).Layers[0].Blocks); n != 2 || strips() != 0 {
		t.Errorf("after uninstall %d panes in the tab, %d strips", n, strips())
	}
	if n := len(s.Calls("session.new_split")); n != 2 {
		t.Errorf("%d strips opened", n)
	}
}

func TestNoPondAfterCloseAll(t *testing.T) {
	s, p, session, _, a, _ := sidecarTab1(t)
	s.SetProcess(a, pondAgent(7))
	d := startPonds(t, s, p, pondConfig)
	d.look(a)
	d.closeAll(testContext(t))
	_, b := s.AddTab(session, "two")
	s.SetProcess(b, pondAgent(8))
	d.look(a, b)
	d.expectCalls("after closeAll", 1, 1)
}
