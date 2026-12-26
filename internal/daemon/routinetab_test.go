package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// tabRex adds new tabs and sessions to the fake Rex, which doesn't know them.
type tabRex struct {
	rex.API
	s *rextest.Server

	mu      sync.Mutex
	asked   []string // what was opened, such as "session:1 api /src"
	focused bool     // one of them took the focus
	down    func()   // called before the answer
	opening func()   // called before one opens
}

func (r *tabRex) Call(ctx context.Context, method string, payload, out any) (uint64, error) {
	if method != "session.new_window" && method != "session.create" {
		return r.API.Call(ctx, method, payload, out)
	}
	if r.opening != nil {
		r.opening()
	}
	type tab struct {
		Label  string `json:"window_label"`
		Focus  *bool  `json:"focus"`
		Layout struct {
			Block struct {
				Label   string `json:"label"`
				Options struct {
					Cwd     string   `json:"cwd"`
					Command []string `json:"command"`
				} `json:"options"`
			} `json:"block"`
		} `json:"layout"`
	}
	var p struct {
		tab
		Session string `json:"session_id"`
		Label   string `json:"label"`
		Tabs    []tab  `json:"initial_windows"`
	}
	data, _ := json.Marshal(payload)
	if err := json.Unmarshal(data, &p); err != nil {
		return 0, err
	}
	session, named, wanted := p.Session, p.Session, p.tab
	front := ""
	if method == "session.create" {
		session, named, wanted = r.s.AddSession(p.Label), "new "+p.Label, p.Tabs[0]
	} else {
		var v rex.View
		if _, err := r.API.Call(ctx, "session.view", map[string]any{"session_id": session}, &v); err != nil {
			return 0, err
		}
		for _, w := range v.Windows {
			if w.WindowID == v.ActiveWindowID {
				front = w.FocusedBlockID
			}
		}
	}
	id, pane := r.s.AddTab(session, wanted.Label)
	r.s.SetProcess(pane, program(1, "-zsh", wanted.Layout.Block.Options.Cwd))
	if front != "" && wanted.Focus != nil && !*wanted.Focus {
		r.s.Focus(front)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, fmt.Sprintf("%s %s %s", named, wanted.Label, wanted.Layout.Block.Options.Cwd))
	r.focused = r.focused || method == "session.new_window" && (wanted.Focus == nil || *wanted.Focus)
	if r.down != nil {
		r.down()
		return 0, rex.ErrDisconnected
	}
	if method == "session.create" {
		return 0, json.Unmarshal(fmt.Appendf(nil, `{"session_id":%q,"initial_windows":[{"window_id":%q,"block_ids":[%q]}]}`, session, id, pane), out)
	}
	return 0, json.Unmarshal(fmt.Appendf(nil, `{"window_id":%q,"block_ids":[%q]}`, id, pane), out)
}

func (r *tabRex) opened() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.asked, ", ")
}

// tabTrial is a hubTrial for routines. The session work has the tabs api, with agents and
// a shell in /src, and web, which is in front and has an agent there.
type tabTrial struct {
	*hubTrial
	fake   *tabRex
	folder string // no pane is in it yet
	work   string
	web    string // a tab
}

func newTabTrial(t *testing.T) *tabTrial {
	t.Helper()
	d := &tabTrial{hubTrial: newHubTrial(t), folder: filepath.Join(t.TempDir(), "shop")}
	uiMust(t, os.Mkdir(d.folder, 0o700))
	var err error
	d.folder, err = filepath.EvalSymlinks(d.folder)
	uiMust(t, err)
	d.fake = &tabRex{API: d.api, s: d.rex}
	d.h.mu.Lock()
	d.h.opener.rex = d.fake
	d.h.mu.Unlock()
	d.web = d.h.model.tab(d.other.block).id
	d.work = d.h.model.status().Agents[0].SessionID
	return d
}

// adds adds a tab whose pane has the program in the folder, and waits for the model.
func (d *tabTrial) adds(session, label, argv0, folder string) string {
	d.t.Helper()
	tab, pane := d.rex.AddTab(session, label)
	d.runs(pane, argv0, folder)
	return tab
}

func (d *tabTrial) runs(pane, argv0, folder string) {
	d.t.Helper()
	d.rex.SetProcess(pane, program(101, argv0, folder))
	eventually(d.t, "the program", func() bool {
		for _, p := range d.h.model.allPanes().panes {
			if p.block == pane && p.cwd == folder && p.program == argv0 {
				return true
			}
		}
		return false
	})
}

func (d *tabTrial) finds(r routine.Routine) (runTab, error) {
	d.t.Helper()
	if r.Folder == "" {
		r.Folder = d.folder
	}
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	return d.h.routineTab(r)
}

// wants checks the tab and that nothing was opened.
func (d *tabTrial) wants(what string, r routine.Routine, want string) {
	d.t.Helper()
	got, err := d.finds(r)
	if err != nil || got.RexID != want || got.ID == 0 || got.session == "" {
		d.t.Errorf("%s: %+v, want %s, %v", what, got, want, err)
	}
	if opened := d.fake.opened(); opened != "" {
		d.t.Fatalf("%s: opened %s", what, opened)
	}
}

func TestRoutineTabFound(t *testing.T) {
	d := newTabTrial(t)
	named := routine.Routine{Session: "work", Tab: "api"}
	d.wants("by its name", named, d.tab)

	again := d.adds(d.work, "api", "-zsh", "/")
	d.wants("the first of two", named, d.tab)
	named.LastWindow = again
	d.wants("the last one of two", named, again)
	named.LastWindow = d.web
	d.wants("not the last one with another name", named, d.tab)

	other := d.rex.AddSession("other")
	d.adds(other, "api", "claude", d.folder)
	d.wants("no agent of another session", named, d.tab)

	agent := d.adds(d.work, "agent", "codex", d.folder)
	elsewhere := routine.Routine{Session: "work", Tab: "nope"}
	d.wants("by its agent", elsewhere, agent)
	second := d.adds(d.work, "second", "claude", d.folder)
	d.wants("the first agent", elsewhere, agent)
	elsewhere.LastWindow = second
	d.wants("the last agent", elsewhere, second)

	link := filepath.Join(t.TempDir(), "link")
	uiMust(t, os.Symlink(d.folder, link))
	d.wants("through a link", routine.Routine{Session: "work", Tab: "nope", Folder: link}, agent)
	d.wants("before an agent", routine.Routine{Session: "work", Tab: "web"}, d.web)
}

func TestRoutineTabWithoutNames(t *testing.T) {
	d := newTabTrial(t)
	other := d.rex.AddSession("other")
	d.adds(other, "first", "-zsh", "/")
	named := d.adds(d.work, "shop", "-zsh", "/")
	d.wants("the first session, by the folder's name", routine.Routine{}, named)

	d.adds(other, "shell", "-zsh", d.folder)
	agent := d.adds(other, "agent", "claude", d.folder)
	d.wants("the session with the folder", routine.Routine{}, agent)
}

func TestRoutineTabInTwoSessions(t *testing.T) {
	d := newTabTrial(t)
	twin := d.rex.AddSession("work")
	only := d.adds(twin, "jobs", "-zsh", "/")
	d.wants("only the second has it", routine.Routine{Session: "work", Tab: "jobs"}, only)
	both := d.adds(twin, "api", "-zsh", "/")
	d.wants("both have it", routine.Routine{Session: "work", Tab: "api"}, d.tab)
	d.wants("both, the last one", routine.Routine{Session: "work", Tab: "api", LastWindow: both}, both)

	got, err := d.finds(routine.Routine{Session: "work", Tab: "new"})
	if want := d.work + " new " + d.folder; err != nil || got.session != d.work || d.fake.opened() != want {
		t.Errorf("%+v, opened %s, want %s, %v", got, d.fake.opened(), want, err)
	}
}

func TestRoutineTabOpened(t *testing.T) {
	d := newTabTrial(t)
	d.rex.Focus(d.claude.block)
	r := routine.Routine{Session: "work", Tab: "jobs"}
	got, err := d.finds(r)
	uiMust(t, err)
	if want := d.work + " jobs " + d.folder; got.Label != "jobs" || got.ID == 0 || got.session != d.work || d.fake.opened() != want {
		t.Errorf("%+v, opened %s, want %s", got, d.fake.opened(), want)
	}
	if again, err := d.finds(r); err != nil || again != got {
		t.Errorf("then %+v, want %+v, %v", again, got, err)
	}

	d.rex.LabelTab(got.RexID, "renamed")
	r.LastWindow = got.RexID
	renamed, err := d.finds(r)
	if err != nil || renamed.RexID == got.RexID || renamed.Label != "jobs" {
		t.Errorf("after a new name %+v, %v", renamed, err)
	}
	var v rex.View
	uiMust(t, d.h.opener.call(t.Context(), "session.view", map[string]any{"session_id": d.work}, &v))
	if at := paneAt([]rex.View{v}, d.claude.block); d.fake.focused || v.ActiveWindowID != d.tab || at.tab.FocusedBlockID != d.claude.block {
		t.Errorf("the focus went away: %+v", v)
	}
	if panes := d.h.ui.panes(got.server.InstanceID); len(panes) != 0 {
		t.Errorf("ui.json has the user's shells: %v", panes)
	}
}

func TestRoutineSessionCreated(t *testing.T) {
	d := newTabTrial(t)
	got, err := d.finds(routine.Routine{Session: "nightly", Tab: "jobs"})
	if want := "new nightly jobs " + d.folder; err != nil || got.Session != "nightly" || got.session == d.work || d.fake.opened() != want {
		t.Errorf("%+v, opened %s, want %s, %v", got, d.fake.opened(), want, err)
	}
	d.rex.RemoveSession(d.work)
	d.rex.RemoveSession(got.session)
	eventually(t, "no session", func() bool { return d.h.model.allPanes().sessions == 0 })
	got, err = d.finds(routine.Routine{})
	if err != nil || got.Session != "shop" || got.Label != "shop" {
		t.Errorf("without any session %+v, %v", got, err)
	}
}

// A panel gets its answer while Rex still opens the tab.
func TestRoutineRunNoWaitNewTab(t *testing.T) {
	d := newRoutineCalls(t)
	d.adds(func(r *routine.Routine) { r.Tab = "jobs" })
	opening, released := make(chan struct{}), make(chan struct{})
	d.fake.opening = func() { close(opening); <-released }
	start := time.Now()
	got := d.calls(d.shell, wire.MethodRoutineRun, wire.RoutineStart{RoutineName: wire.RoutineName{Name: "nightly"}, NoWait: true})
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("answered after %s", took)
	}
	<-opening
	if len(got.Runs) != 1 || got.Runs[0].State != "running" {
		t.Errorf("answered with %+v", got.Runs)
	}
	close(released)
	eventually(t, "the agent has started", func() bool { return d.gets().Runs[0].Block != "" })
	d.r.background.Wait()
	if want := d.work + " jobs " + d.folder; d.fake.opened() != want {
		t.Errorf("opened %s, want %s", d.fake.opened(), want)
	}
}

func TestRoutineTabWithoutRex(t *testing.T) {
	d := newTabTrial(t)
	if _, err := d.finds(routine.Routine{Folder: "/nope"}); err == nil || !strings.Contains(err.Error(), "/nope") {
		t.Errorf("without its folder: %v", err)
	}
	found, err := d.finds(routine.Routine{Session: "work", Tab: "api"})
	uiMust(t, err)

	d.h.mu.Lock()
	d.h.newTab = time.Millisecond
	if _, err := d.h.knownTab(found.server, "window:0"); err == nil || !strings.Contains(err.Error(), "window:0") {
		t.Errorf("a tab that nobody knows: %v", err)
	}
	d.h.newTab = time.Minute
	d.h.mu.Unlock()

	d.fake.down = d.rex.Restart
	if _, err := d.finds(routine.Routine{Session: "work", Tab: "new"}); !errors.Is(err, rex.ErrDisconnected) {
		t.Errorf("while a tab opens: %v", err)
	}
	eventually(t, "the restart", func() bool {
		now := d.h.model.status().Rex
		return now.Connected && now.InstanceID != found.server.InstanceID
	})
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	if _, err := d.h.knownTab(found.server, "window:0"); !errors.Is(err, errNoRex) {
		t.Errorf("while the conversation learns of it: %v", err)
	}
}
