package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// tabInfoLine is a line of a subagent's transcript at a time.
func tabInfoLine(at time.Time, text string) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":%q}}`, at.UTC().Format(time.RFC3339), text)
}

func TestTabInfoFromRex(t *testing.T) {
	s := rextest.New(t)
	session := s.AddSession("work")
	_, own := s.AddTab(session, "tab")
	s.LabelPane(own, "Crabs")
	claude := s.AddSplit(own)
	s.SetProcess(claude, program(7, "claude", "/src"))
	server := s.AddSplit(claude)
	s.SetProcess(server, program(9, "node", "/src/web"))
	s.SetPorts(server, rex.Port{Port: 5173, Protocol: "tcp"})
	shell := s.AddSplit(server)
	s.SetProcess(shell, rex.Process{Foreground: program(11, "-zsh", "/").Foreground, LastExit: 2})
	for _, label := range []string{"Sidecar: Claude", dashboardLabel, "View: a.md", settingsLabel} {
		s.LabelPane(s.AddSplit(shell), label)
	}
	other := s.AddSplit(shell)
	s.LabelPane(other, "Other") // another pane plugin's strip
	s.AddTab(session, "other")
	s.Focus(server)
	m, _ := followed(t, s, func(m *model) { m.second = 10 * time.Millisecond }, nil)

	f := newFollowTrial(t, m)
	started := time.Now().Truncate(time.Second)
	main := f.write("main.jsonl", followPrompt("go"))
	sub := f.write("sub.jsonl", tabInfoLine(started, "look"))
	f.adapter.set(func() {
		f.adapter.sessions[7] = agent.Session{
			ID: "s1", Transcript: main, Folder: "/src/app", Title: "Panel work",
			Model: "claude-opus-4-5", Effort: "high", State: agent.Working,
		}
		f.adapter.subagents = []agent.Subagent{
			{ID: "a1", Transcript: sub, Type: "Explore", Description: "Find the bug"},
			{ID: "a2", Type: "Plan", Description: "Done already", Finished: true},
		}
	})
	woken := make(chan struct{}, 1)
	ui := &uiState{path: filepath.Join(t.TempDir(), "ui.json")}
	uiMust(t, ui.addPane(m.status().Rex.InstanceID, other, uiPane{Session: session, Label: "Other", Plugin: "other"}))
	info := newTabInfo(m, f.from, ui, woken)

	want := plugin.Tab{
		Agents: []plugin.TabAgent{{
			Block: claude, Agent: "claude", Name: "Panel work", Model: "claude-opus-4-5", Effort: "high",
			State: "working", Started: 70, Pid: 7, Transcript: main, Cwd: "/src/app",
			Subagents: []plugin.TabSubagent{{Type: "Explore", Description: "Find the bug", Started: started.Unix()}},
		}},
		Panes: []plugin.TabPane{
			{Block: claude, Label: "shell", Pid: 7, Started: 70, Cwd: "/src/app"},
			{Block: server, Label: "shell", Program: "node", Pid: 9, Started: 90, Cwd: "/src/web", Port: 5173, Focused: true},
			{Block: shell, Label: "shell", Program: "-zsh", Pid: 11, Started: 110, Cwd: "/", Exit: exitCode(2)},
		},
	}
	ctx := testContext(t)
	var got plugin.Tab
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if got, _ = info.of(ctx, own); reflect.DeepEqual(got, want) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("got  %+v\nwant %+v", got, want)
		}
	}
	empty, _ := info.of(ctx, "nowhere")
	if data, err := plugin.Encode(empty); err != nil || !strings.Contains(string(data), `"agents":[],"panes":[]`) {
		t.Errorf("an empty tab is %s", data)
	}
}

// tabInfoTrial reads the tab of the pane "own" in a fake model, in a bubble.
type tabInfoTrial struct {
	*followTrial
	info  *tabInfo
	woken chan struct{}
	ctx   context.Context
}

func newTabInfoTrial(t *testing.T) *tabInfoTrial {
	f := newFollowTrial(t, followModel())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); synctest.Wait() })
	woken := make(chan struct{}, 1)
	return &tabInfoTrial{followTrial: f, info: newTabInfo(f.model, f.from, nil, woken), woken: woken, ctx: ctx}
}

func (d *tabInfoTrial) set(agents ...wire.AgentPane) {
	panes := []paneInfo{{block: "own", label: "Crabs"}}
	for _, a := range agents {
		panes = append(panes, paneInfo{block: a.BlockID, label: a.Label})
	}
	t := tab{id: "t", active: true, agents: agents, panes: panes}
	tabs := map[string]tab{}
	for _, p := range panes {
		tabs[p.block] = t
	}
	d.model.setTabs(tabs)
}

// view is that of the agent in "a", or nil.
func (d *tabInfoTrial) view() *view {
	d.info.mu.Lock()
	defer d.info.mu.Unlock()
	if a := d.info.agents["a"]; a != nil {
		return a.view
	}
	return nil
}

func (d *tabInfoTrial) asked() int {
	d.adapter.mu.Lock()
	defer d.adapter.mu.Unlock()
	return d.adapter.asked
}

func (d *tabInfoTrial) wasWoken() bool {
	select {
	case <-d.woken:
		return true
	default:
		return false
	}
}

func TestTabInfoReadsEachAgentAtMostEveryPoll(t *testing.T) {
	isolate(t)
	synctest.Test(t, func(t *testing.T) {
		d := newTabInfoTrial(t)
		path := d.session(1, "go")
		d.set(followAgent("a", 1))

		first, next := d.info.of(d.ctx, "own")
		if len(first.Agents) != 1 || first.Agents[0].Transcript != "" || !next.Equal(time.Now().Add(pollEvery)) {
			t.Errorf("before its session: %+v, next in %v", first, time.Until(next))
		}
		synctest.Wait()
		if !d.wasWoken() {
			t.Error("not woken for the session")
		}
		for range 5 {
			got, _ := d.info.of(d.ctx, "own")
			if got.Agents[0].Transcript != path {
				t.Fatalf("with its session: %+v", got.Agents[0])
			}
		}
		synctest.Wait()
		read := d.view()
		if n := d.asked(); n != 1 || read == nil || read.state == nil {
			t.Errorf("%d readings within a poll, view %+v", n, read)
		}

		followWait(pollEvery)
		d.info.of(d.ctx, "own")
		synctest.Wait()
		if n := d.asked(); n != 2 || d.view() != read {
			t.Errorf("after a poll: %d readings, the transcript read again: %v", n, d.view() != read)
		}
		if d.wasWoken() {
			t.Error("woken without a change")
		}

		d.write("1.jsonl", followReply("done"))
		d.adapter.set(func() {
			s := d.adapter.sessions[1]
			s.Effort = "max"
			d.adapter.sessions[1] = s
		})
		followWait(pollEvery)
		d.info.of(d.ctx, "own")
		synctest.Wait()
		got, _ := d.info.of(d.ctx, "own")
		if !d.wasWoken() || got.Agents[0].Effort != "max" || d.view() != read {
			t.Errorf("after a change: %+v, the transcript read again: %v", got.Agents[0], d.view() != read)
		}

		restarted := followAgent("a", 2)
		d.set(restarted)
		d.info.of(d.ctx, "own")
		synctest.Wait()
		if n := d.asked(); n != 4 {
			t.Errorf("%d readings, want one at once for a new run", n)
		}
		d.set()
		if got, next := d.info.of(d.ctx, "own"); len(got.Agents) != 0 || d.view() != nil || !next.IsZero() {
			t.Errorf("after the agent left: %+v, next %v", got, next)
		}
	})
}

func TestTabInfoKeepsASessionThroughAFailure(t *testing.T) {
	isolate(t)
	synctest.Test(t, func(t *testing.T) {
		d := newTabInfoTrial(t)
		path := d.session(1, "go")
		d.set(followAgent("a", 1))
		d.info.of(d.ctx, "own")
		synctest.Wait()
		d.adapter.set(func() { d.adapter.errs[1] = os.ErrPermission })
		followWait(pollEvery)
		d.info.of(d.ctx, "own")
		synctest.Wait()
		if got, _ := d.info.of(d.ctx, "own"); got.Agents[0].Transcript != path {
			t.Errorf("after a failure: %+v", got.Agents[0])
		}
	})
}

// A reading that takes longer than a poll mustn't have its caller come back at once.
func TestTabInfoSlowReading(t *testing.T) {
	isolate(t)
	synctest.Test(t, func(t *testing.T) {
		d := newTabInfoTrial(t)
		d.adapter.set(func() { d.adapter.slow[1] = true })
		d.set(followAgent("a", 1))
		d.info.of(d.ctx, "own")
		followWait(pollEvery + time.Second)
		if _, next := d.info.of(d.ctx, "own"); !next.After(time.Now()) {
			t.Errorf("next in %v", time.Until(next))
		}
		if n := d.asked(); n != 1 {
			t.Errorf("%d readings while one goes on", n)
		}
	})
}

func TestTabInfoFocus(t *testing.T) {
	s := rextest.New(t)
	session := s.AddSession("work")
	_, own := s.AddTab(session, "tab")
	neighbour := s.AddSplit(own)
	_, elsewhere := s.AddTab(session, "other")
	m, _ := followed(t, s, nil, nil)
	info := newTabInfo(m, nil, nil, nil)

	if err := info.focus(t.Context(), own, elsewhere); !errors.Is(err, errNotInTab) {
		t.Errorf("a pane in another tab: %v", err)
	}
	if err := info.focus(t.Context(), own, "nowhere"); !errors.Is(err, errNotInTab) {
		t.Errorf("an unknown pane: %v", err)
	}
	if calls := s.Calls("session.focus_block"); len(calls) != 0 {
		t.Errorf("focused %+v", calls)
	}

	shared := newPlugins(paths.Paths{}, "", m.log)
	side := shared.open(own, func(string, json.RawMessage) {}, make(chan struct{}, 1))
	side.info = info
	side.received(&pluginTab{PluginTab: wire.PluginTab{Name: "pond"}, pending: map[string]any{}}, plugin.Focus{Block: neighbour})
	if !waitFor(&shared.running, 10*time.Second) {
		t.Fatal("the focus didn't end")
	}
	// The fake refuses session.focus_block, but records it.
	if calls := s.Calls("session.focus_block"); len(calls) != 1 || calls[0].SessionID != session || calls[0].BlockID != neighbour {
		t.Errorf("focused %+v", calls)
	}
}

func TestSidecarPluginGetsTheTab(t *testing.T) {
	d := newPluginTrial(t)
	manifest := "name = \"echo\"\nprotocol = 1\ntitle = \"The echo\"\ncommand = [\"player\"]\nneeds = [\"tab\"]\n"
	uiMust(t, os.WriteFile(filepath.Join(d.paths.Plugin("echo"), "plugin.toml"), []byte(manifest), 0o600))
	path := d.session(1, "go")
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 5})
	d.until("the tab with the session", func() bool {
		lines := d.lines("echo", "tab")
		if len(lines) == 0 {
			return false
		}
		var got plugin.Tab
		uiMust(t, json.Unmarshal([]byte(lines[len(lines)-1]), &got))
		return len(got.Agents) == 1 && got.Agents[0].Block == "a" && got.Agents[0].Transcript == path && got.Agents[0].Focused
	})
}
