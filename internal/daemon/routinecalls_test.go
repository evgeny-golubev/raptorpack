package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// newRoutineCalls is a routineTrial whose asks go to the routines, which wait for Rex's answer.
func newRoutineCalls(t *testing.T) *routineTrial {
	t.Helper()
	d := newRoutineTrial(t)
	s := newServer("1", slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.r.handle(s)
	d.r.askWait = time.Minute
	d.socket = filepath.Join(d.p.State, "routine.sock")
	listener, err := listen(d.socket)
	uiMust(t, err)
	ended := make(chan struct{})
	go func() { defer close(ended); _ = s.serve(d.h.ctx, listener) }()
	t.Cleanup(func() { d.end(); <-ended })
	return d
}

func (d *routineTrial) calls(from talkPane, method string, params any) wire.Routine {
	d.t.Helper()
	var r wire.Routine
	uiMust(d.t, d.asks(from, method, params, &r))
	return r
}

func (d *routineTrial) edit(name string, change func(*wire.RoutineEdit)) wire.RoutineEdit {
	p := wire.RoutineEdit{
		RoutineName:    wire.RoutineName{Name: name},
		RoutineOptions: wire.RoutineOptions{Prompt: new("fix it"), Folder: &d.folder, Agent: new("codex")},
	}
	if change != nil {
		change(&p)
	}
	return p
}

func TestRoutineCalls(t *testing.T) {
	d := newRoutineCalls(t)
	name := wire.RoutineName{Name: "NIGHTLY"}
	var none wire.Routines
	uiMust(t, d.asks(d.shell, wire.MethodRoutineList, nil, &none))
	if none.Routines == nil || len(none.Routines) != 0 {
		t.Errorf("at first %+v", none)
	}

	added := d.calls(d.shell, wire.MethodRoutineAdd, d.edit("nightly", func(p *wire.RoutineEdit) { p.Schedule = new("0 9 * * *") }))
	if added.Enabled || added.Next != 0 || added.Session != "work" || added.AddedBy != "" || added.Mode != "oneshot" ||
		added.Folder != d.folder || added.Prompt != "fix it" || added.Runs == nil {
		t.Errorf("added %+v", added)
	}
	if on := d.calls(d.shell, wire.MethodRoutineOn, name); !on.Enabled || on.Next == 0 {
		t.Errorf("on: %+v", on)
	}

	edited := d.calls(d.shell, wire.MethodRoutineEdit, wire.RoutineEdit{RoutineName: name, RoutineOptions: wire.RoutineOptions{
		Schedule: new(""), Mode: new("interactive"), Existing: new(true), Tab: new("api"), Session: new(""), Limit: new(int64(5)),
	}})
	if !edited.Enabled || edited.Next != 0 || !edited.Existing || edited.Tab != "api" || edited.Session != "" || edited.Prompt != "fix it" ||
		edited.Limit != 5 {
		t.Errorf("edited %+v", edited)
	}
	if off := d.calls(d.shell, wire.MethodRoutineOff, name); off.Enabled {
		t.Errorf("off: %+v", off)
	}
	on := d.calls(d.shell, wire.MethodRoutineEdit, wire.RoutineEdit{RoutineName: name, On: true, RoutineOptions: wire.RoutineOptions{
		Schedule: new("0 9 * * *"), Mode: new("oneshot"), Existing: new(false), Session: new("work"),
	}})
	if !on.Enabled || on.Next == 0 {
		t.Errorf("edited and on: %+v", on)
	}

	started := d.calls(d.shell, wire.MethodRoutineRun, name)
	if len(started.Runs) != 1 || started.Runs[0].State != "running" || !started.Runs[0].ByHand || d.panesOpened() != 1 {
		t.Errorf("run: %+v", started)
	}
	wantRefused(t, "a second run", d.asks(d.shell, wire.MethodRoutineRun, name, nil), "failed", "still going")
	run := d.gets().Runs[0]
	run.State, run.Error, run.Answer = routine.Failed, strings.Repeat("why\n", 100), "the\nanswer"
	uiMust(t, d.r.all.End(t.Context(), run, d.now()))
	shown := d.calls(d.shell, wire.MethodRoutineShow, wire.RoutineShow{RoutineName: name})
	if got := shown.Runs[0]; got.Answer != "" || len(got.Error) > routineShownError+3 || !strings.HasPrefix(got.Error, "why why ") {
		t.Errorf("show gives %+v", got)
	}
	whole := d.calls(d.shell, wire.MethodRoutineShow, wire.RoutineShow{RoutineName: name, Run: run.ID})
	if len(whole.Runs) != 1 || whole.Runs[0].Error != run.Error || whole.Runs[0].Answer != run.Answer {
		t.Errorf("the whole run is %+v", whole.Runs)
	}
	wantRefused(t, "no such run", d.asks(d.shell, wire.MethodRoutineShow, wire.RoutineShow{RoutineName: name, Run: 99}, nil),
		"failed", "nightly has no run 99. `raptorpack routine show nightly`")

	wantRefused(t, "nothing to skip", d.asks(d.shell, wire.MethodRoutineSkip, name, nil), "failed", "no missed start")
	d.at(9, 30)
	d.looks()
	if missed := d.gets(); missed.MissedCount == 0 {
		t.Fatalf("not missed: %+v", missed)
	}
	if skipped := d.calls(d.shell, wire.MethodRoutineSkip, name); skipped.Missed != 0 || !skipped.Enabled {
		t.Errorf("skip: %+v", skipped)
	}

	var all wire.Routines
	uiMust(t, d.asks(d.shell, wire.MethodRoutineList, nil, &all))
	if len(all.Routines) != 1 || all.Routines[0].Prompt != "" || len(all.Routines[0].Runs) != 1 {
		t.Errorf("list gives %+v", all)
	}
	if gone := d.calls(d.shell, wire.MethodRoutineDelete, name); gone.Name != "nightly" {
		t.Errorf("deleted %+v", gone)
	}
	for _, method := range []string{wire.MethodRoutineOn, wire.MethodRoutineOff, wire.MethodRoutineRun, wire.MethodRoutineSkip,
		wire.MethodRoutineDelete, wire.MethodRoutineShow, wire.MethodRoutineEdit} {
		wantRefused(t, method+" of none", d.asks(d.shell, method, name, nil), "failed", `there is no routine "NIGHTLY"`)
	}
}

// A panel gets its answer while the agent still starts.
func TestRoutineRunNoWait(t *testing.T) {
	d := newRoutineCalls(t)
	d.r.soon = 10 * time.Millisecond
	d.adds(nil)
	soon := wire.RoutineStart{RoutineName: wire.RoutineName{Name: "nightly"}, NoWait: true}
	run := func(what string) (release func()) {
		t.Helper()
		opening, released := make(chan struct{}), make(chan struct{})
		d.rex.BeforeAnswer("session.new_layer", func() { close(opening); <-released })
		got := d.calls(d.shell, wire.MethodRoutineRun, soon)
		<-opening
		if len(got.Runs) == 0 || got.Runs[0].State != "running" || !got.Runs[0].ByHand {
			t.Errorf("%s: %+v", what, got.Runs)
		}
		wantRefused(t, what+": a second one", d.asks(d.shell, wire.MethodRoutineRun, soon, nil), "failed", "still going")
		d.looks()
		if now := d.gets().Runs[0]; now.State != routine.Running {
			t.Errorf("%s: a look ended the run that still starts: %+v", what, now)
		}
		return func() { close(released) }
	}

	run("one that starts")()
	eventually(t, "the agent has started", func() bool { return d.gets().Runs[0].Block != "" })
	d.r.background.Wait()
	started := d.gets().Runs[0]
	started.State = routine.Done
	uiMust(t, d.r.all.End(t.Context(), started, d.now()))

	d.rex.Refuse("session.new_layer", d.work, rex.CodeConflict)
	run("one that fails late")()
	d.r.background.Wait()
	if runs := d.gets().Runs; len(runs) != 2 || runs[0].State != routine.Failed || !strings.Contains(runs[0].Error, "the test refuses") {
		t.Errorf("after the late failure: %+v", runs)
	}
}

// What fails quickly, the panel says itself.
func TestRoutineRunNoWaitRefused(t *testing.T) {
	d := newRoutineCalls(t)
	d.r.soon = time.Minute
	d.adds(nil)
	d.rex.Refuse("session.new_layer", d.work, rex.CodeConflict)
	wantRefused(t, "a refused pane", d.asks(d.shell, wire.MethodRoutineRun,
		wire.RoutineStart{RoutineName: wire.RoutineName{Name: "nightly"}, NoWait: true}, nil), "failed", "the test refuses")
	if run := d.gets().Runs[0]; run.State != routine.Failed || !strings.Contains(run.Error, "the test refuses") {
		t.Errorf("the run is %+v", run)
	}
}

func TestRoutineAddRefused(t *testing.T) {
	d := newRoutineCalls(t)
	for what, c := range map[string]struct {
		change func(*wire.RoutineEdit)
		want   string
	}{
		"a missing prompt":        {func(p *wire.RoutineEdit) { p.Prompt = nil }, "needs a prompt"},
		"an unknown agent":        {func(p *wire.RoutineEdit) { p.Agent = new("nobody") }, "unsupported agent: nobody"},
		"a partner":               {func(p *wire.RoutineEdit) { p.Mode = new("partner") }, "can't have the mode"},
		"existing for a oneshot":  {func(p *wire.RoutineEdit) { p.Existing = new(true) }, "can ask an existing agent"},
		"a bad schedule":          {func(p *wire.RoutineEdit) { p.Schedule = new("25:00") }, "isn't a schedule"},
		"a missing folder":        {func(p *wire.RoutineEdit) { p.Folder = new("/nope") }, "/nope"},
		"a prompt over the limit": {func(p *wire.RoutineEdit) { p.Prompt = new(strings.Repeat("a", hubMaxTask-1)) }, "at most"},
		"a negative limit":        {func(p *wire.RoutineEdit) { p.Limit = new(int64(-1)) }, "a routine's limit is a number of seconds up to"},
		"a limit too high":        {func(p *wire.RoutineEdit) { p.Limit = new(int64(2_000_000_000)) }, "a routine's limit is a number of seconds up to"},
		"on with a passed time": {func(p *wire.RoutineEdit) { p.Schedule, p.On = new("2020-01-01 09:00"), true },
			"no start in the future"},
	} {
		wantRefused(t, what, d.asks(d.shell, wire.MethodRoutineAdd, d.edit("nightly", c.change), nil), "failed", c.want)
	}
	if all, err := d.r.all.List(t.Context()); err != nil || len(all) != 0 {
		t.Errorf("saved %+v, %v", all, err)
	}
	d.calls(d.shell, wire.MethodRoutineAdd, d.edit("nightly", nil))
	wantRefused(t, "the same name", d.asks(d.shell, wire.MethodRoutineAdd, d.edit("Nightly", nil), nil), "failed", "already")
	past := wire.RoutineEdit{RoutineName: wire.RoutineName{Name: "nightly"}, RoutineOptions: wire.RoutineOptions{Schedule: new("2020-01-01 09:00")}, On: true}
	wantRefused(t, "an edit that can't be on", d.asks(d.shell, wire.MethodRoutineEdit, past, nil), "failed", "the changes are saved, but")
}

func TestRoutineCallsOfAgents(t *testing.T) {
	d := newRoutineCalls(t)
	name := wire.RoutineName{Name: "it's nightly"}
	r := d.calls(d.shell, wire.MethodRoutineAdd, d.edit(name.Name, func(p *wire.RoutineEdit) { p.Schedule, p.On = new("0 9 * * *"), true }))
	d.h.mu.Lock()
	started, err := d.h.start(t.Context(), talker{pane: d.claude.block}, wire.HubStart{Agent: "pi", Task: "look"})
	d.h.mu.Unlock()
	uiMust(t, err)
	oneshot := started.(wire.HubStarted).HubRun

	for by, from := range map[string]talkPane{"claude-1": d.claude, oneshot.ID: {oneshot.BlockID, 0}} {
		for action, method := range map[string]string{
			"on": wire.MethodRoutineOn, "run": wire.MethodRoutineRun, "skip": wire.MethodRoutineSkip,
			"delete": wire.MethodRoutineDelete, "edit": wire.MethodRoutineEdit,
		} {
			wantRefused(t, by+" "+action, d.asks(from, method, name, nil), "failed",
				"Ask the user to run `raptorpack routine "+action+` 'it'\''s nightly'`+"`")
		}
		wantRefused(t, by+" adds one that is on", d.asks(from, wire.MethodRoutineAdd,
			d.edit("mine", func(p *wire.RoutineEdit) { p.On = true }), nil), "failed", "ask the user to run `raptorpack routine on mine`")
		if added := d.calls(from, wire.MethodRoutineAdd, d.edit("from "+by, nil)); added.AddedBy != by || added.Enabled {
			t.Errorf("%s added %+v", by, added)
		}
		d.calls(from, wire.MethodRoutineShow, name)
		uiMust(t, d.asks(from, wire.MethodRoutineList, nil, nil))
	}
	now, err := d.r.all.Get(t.Context(), r.Name)
	if err != nil || !now.Enabled || len(now.Runs) != 0 || now.Next != r.Next {
		t.Errorf("the agents changed it: %+v", now)
	}
	if off := d.calls(d.claude, wire.MethodRoutineOff, name); off.Enabled {
		t.Errorf("off: %+v", off)
	}
	// A shell that only names an agent's pane, and one without a pane or in one of its own.
	for _, from := range []talkPane{{d.claude.block, 0}, {}, d.shell} {
		if on := d.calls(from, wire.MethodRoutineOn, name); !on.Enabled {
			t.Errorf("from %+v: %+v", from, on)
		}
		d.calls(d.shell, wire.MethodRoutineOff, name)
	}
}

// The pane is only what the caller says, so what it runs under counts.
func TestRoutineCallsFromUnderAnAgent(t *testing.T) {
	d := newRoutineCalls(t)
	d.calls(d.shell, wire.MethodRoutineAdd, d.edit("nightly", nil))
	name := wire.RoutineName{Name: "nightly"}
	d.h.mu.Lock()
	started, err := d.h.start(t.Context(), talker{pane: d.claude.block}, wire.HubStart{Agent: "pi", Task: "look"})
	d.h.mu.Unlock()
	uiMust(t, err)
	oneshot := started.(wire.HubStarted).HubRun
	d.rex.SetProcess(oneshot.BlockID, program(300, "login", "/src"))
	eventually(t, "the oneshot's login", func() bool {
		return slices.ContainsFunc(d.h.model.allPanes().panes, func(p rexPane) bool { return p.block == oneshot.BlockID && p.pid == 300 })
	})
	ps := d.processes
	d.processes = func(ctx context.Context, pid int) (map[int]agent.Process, error) {
		running, err := ps(ctx, pid)
		running[301], running[300] = agent.Process{Parent: 300, Argv0: "node"}, agent.Process{Parent: 1, Argv0: "login"}
		return running, err
	}
	side := d.talkTrial.opens("Sidecar: api", sidecarFlavor)

	for what, c := range map[string]struct {
		from talkPane
		by   string
	}{
		"without a pane":                     {talkPane{"", 102}, "codex-1"},
		"with a shell's pane":                {talkPane{d.shell.block, 102}, "codex-1"},
		"with another agent's pane":          {talkPane{d.claude.block, 102}, "codex-1"},
		"with a sidecar's pane":              {talkPane{side.block, 102}, "codex-1"},
		"an agent that nobody knows":         {talkPane{"", 105}, "claude"},
		"a oneshot that shows as no agent":   {talkPane{"", 301}, oneshot.ID},
		"a shell in the pane of the oneshot": {talkPane{oneshot.BlockID, 0}, oneshot.ID},
	} {
		wantRefused(t, what, d.asks(c.from, wire.MethodRoutineOn, name, nil), "failed", "only the user may do this")
		if added := d.calls(c.from, wire.MethodRoutineAdd, d.edit("by "+what, nil)); added.AddedBy != c.by {
			t.Errorf("%s: added by %q, want %q", what, added.AddedBy, c.by)
		}
	}
	d.rex.SetPlugins(rex.Plugin{Name: "raptorpack", PID: pluginPID})
	d.runBy(pluginPID, noTerminal)
	if on := d.calls(side, wire.MethodRoutineOn, name); !on.Enabled {
		t.Errorf("from the sidecar: %+v", on)
	}

	d.processes = func(context.Context, int) (map[int]agent.Process, error) { return nil, errors.New("no ps") }
	const why = "can't tell whether you or an agent runs this, so nothing was changed. Try again: no ps"
	wantRefused(t, "on", d.asks(talkPane{}, wire.MethodRoutineOn, name, nil), "failed", why)
	wantRefused(t, "add", d.asks(talkPane{}, wire.MethodRoutineAdd, d.edit("more", nil), nil), "failed", why)
	uiMust(t, d.asks(talkPane{}, wire.MethodRoutineList, nil, nil))
	d.processes = func(context.Context, int) (map[int]agent.Process, error) { return map[int]agent.Process{1: {}}, nil }
	wantRefused(t, "a caller that ps doesn't have", d.asks(talkPane{}, wire.MethodRoutineOn, name, nil), "failed", "can't tell whether")
}

func TestRoutineAddOnlyChecks(t *testing.T) {
	d := newRoutineCalls(t)
	check := func(name string, change func(*wire.RoutineEdit)) wire.RoutineEdit {
		p := d.edit(name, change)
		p.Check = true
		return p
	}
	d.calls(d.shell, wire.MethodRoutineAdd, d.edit("nightly", nil))
	uiMust(t, d.asks(d.shell, wire.MethodRoutineAdd, check("weekly", nil), nil))
	wantRefused(t, "the same name", d.asks(d.shell, wire.MethodRoutineAdd, check("Nightly", nil), nil), "failed", "already")
	wantRefused(t, "a missing folder", d.asks(d.shell, wire.MethodRoutineAdd,
		check("weekly", func(p *wire.RoutineEdit) { p.Folder = new("/nope") }), nil), "failed", "/nope")
	wantRefused(t, "a passed time", d.asks(d.shell, wire.MethodRoutineAdd,
		check("weekly", func(p *wire.RoutineEdit) { p.Schedule, p.On = new("2020-01-01 09:00"), true }), nil), "failed", "no start in the future")
	if all, err := d.r.all.List(t.Context()); err != nil || len(all) != 1 {
		t.Errorf("saved %+v, %v", all, err)
	}
}

func TestOpenFolders(t *testing.T) {
	d := newRoutineCalls(t)
	pane := func(session, tab, folder string) string {
		_, block := d.rex.AddTab(session, tab)
		d.runs(block, "vim", folder)
		return block
	}
	far := d.rex.AddSession("far")
	pane(far, "x", "/far")
	pane(d.work, "near", "/near")
	block := pane(d.work, "here", "/here")
	beside := d.rex.AddSplit(block)
	d.runs(beside, "vim", "/beside")
	pane(d.work, "again", "/here")

	for from, want := range map[string][]string{
		block:  {"/here", "/beside", "/near", "/far"},
		beside: {"/beside", "/here", "/near", "/far"},
		"":     nil,
	} {
		var got wire.RoutineFolders
		uiMust(t, d.asks(d.shell, wire.MethodRoutineFolders, wire.RoutineFolders{Block: from}, &got))
		if len(want) == 0 {
			if !slices.Contains(got.Folders, "/far") {
				t.Errorf("without a pane %q", got.Folders)
			}
			continue
		}
		at := -1
		for _, folder := range want {
			i := slices.Index(got.Folders, folder)
			if i <= at || slices.Index(got.Folders[i+1:], folder) >= 0 {
				t.Errorf("from %s %q, want the order %q", from, got.Folders, want)
				break
			}
			at = i
		}
		if got.Folders[0] != want[0] {
			t.Errorf("from %s %q, want %q first", from, got.Folders, want[0])
		}
	}
}

// The fake Rex has no actions: it holds the call up, and then refuses it.
func TestRoutineAsk(t *testing.T) {
	d := newRoutineCalls(t)
	d.r.asks.socket = d.rex.Socket
	d.calls(d.shell, wire.MethodRoutineAdd, d.edit("nightly", nil))
	ask := func(from talkPane, action, name, block string) error {
		return d.asks(from, wire.MethodRoutineAsk, wire.RoutineAsk{RoutineName: wire.RoutineName{Name: name}, Action: action, Block: block}, nil)
	}
	wantRefused(t, "an agent's add", ask(d.claude, "add", "", d.shell.block), "failed", "Ask the user to run `raptorpack routine add NAME`")
	wantRefused(t, "an agent's delete", ask(d.claude, "delete", "nightly", d.shell.block), "failed", "`raptorpack routine delete nightly`")
	wantRefused(t, "another action", ask(d.shell, "skip", "nightly", ""), wire.CodeBadParams, "")
	wantRefused(t, "no routine", ask(d.shell, "edit", "weekly", ""), "failed", "there is no routine")
	wantRefused(t, "no pane", ask(talkPane{}, "add", "", "block:none"), "failed", "name one with --block")
	if calls := d.rex.Calls("client.action"); len(calls) != 0 {
		t.Fatalf("asked %d times", len(calls))
	}

	wantRefused(t, "Rex can't ask", ask(d.shell, "add", "", ""), "failed", "ask in Rex")
	waiting, release := make(chan struct{}), make(chan struct{})
	d.rex.BeforeAnswer("client.action", func() {
		close(waiting)
		<-release
	})
	defer close(release)
	d.r.askWait = 10 * time.Millisecond
	uiMust(t, ask(d.shell, "edit", "NIGHTLY", d.claude.block)) // while the user still thinks
	<-waiting
	d.r.askWait = time.Minute
	wantRefused(t, "a second question", ask(d.shell, "delete", "nightly", ""), "failed", "another question is open in Rex")
	calls := d.rex.Calls("client.action")
	want := `{"action":"raptorpack_routine_edit","args":{"name":"nightly"},"session_id":"` + d.work + `"}`
	if got := string(calls[len(calls)-1].Payload); got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
}

func TestRoutineAskMissed(t *testing.T) {
	d := newRoutineCalls(t)
	d.r.asks.socket = d.rex.Socket
	missed := wire.RoutineAsk{Action: "missed"}
	d.at(0, 1)
	d.adds(nil)
	wantRefused(t, "an agent", d.asks(d.claude, wire.MethodRoutineAsk, missed, nil), "failed", "Ask the user to run `raptorpack routine ask missed`")
	wantRefused(t, "nothing missed", d.asks(d.shell, wire.MethodRoutineAsk, missed, nil), "failed", "no routine has a missed start")
	d.at(9, 6)
	d.looks()
	d.rex.Answer("client.action", closed, closed, noApp)
	d.r.askWhenMissed()
	uiMust(t, d.asks(d.shell, wire.MethodRoutineAsk, missed, nil)) // also after the user closed it
	wantRefused(t, "no app", d.asks(d.shell, wire.MethodRoutineAsk, missed, nil), "failed", "no Rex app is open to ask in")
	if n := len(d.questions()); n != 3 {
		t.Errorf("asked %d times", n)
	}
}

// newAgentRoutine has the routine nightly of claude-1, which never ran.
func newAgentRoutine(t *testing.T, change func(*wire.RoutineEdit)) *routineTrial {
	t.Helper()
	d := newRoutineCalls(t)
	d.r.asks.socket = d.rex.Socket
	d.at(8, 0)
	d.calls(d.claude, wire.MethodRoutineAdd, d.edit("nightly", func(p *wire.RoutineEdit) {
		p.Schedule = new("0 9 * * *")
		if change != nil {
			change(p)
		}
	}))
	return d
}

func (d *routineTrial) asksFor(action string) error {
	return d.asks(d.shell, wire.MethodRoutineAsk, wire.RoutineAsk{RoutineName: wire.RoutineName{Name: "nightly"}, Action: action}, nil)
}

// newQuestions are the titles, and the items of the last question by their titles.
func (d *routineTrial) newQuestions() (titles []string, items [][2]string) {
	d.t.Helper()
	for _, c := range d.rex.Calls("client.action") {
		var p struct {
			Action string `json:"action"`
			Args   struct {
				Title string              `json:"title"`
				Items []map[string]string `json:"items"`
			} `json:"args"`
		}
		uiMust(d.t, json.Unmarshal(c.Payload, &p))
		if p.Action != "raptorpack_routine_run" {
			d.t.Errorf("asked with %s", p.Action)
		}
		titles, items = append(titles, p.Args.Title), nil
		ids := map[string]bool{}
		for _, item := range p.Args.Items {
			ids[item["id"]] = true
			items = append(items, [2]string{item["title"], item["subtitle"]})
		}
		if len(ids) != len(items) {
			d.t.Errorf("two items have one ID: %v", p.Args.Items)
		}
	}
	return titles, items
}

// The question says why the start couldn't be saved, as no run does.
func TestRoutineAskNewNotSaved(t *testing.T) {
	d := newAgentRoutine(t, nil)
	uiMust(t, d.store.Tx(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TRIGGER full BEFORE INSERT ON routine_runs BEGIN SELECT raise(ABORT, 'the disk is full'); END`)
		return err
	}))
	d.rex.Answer("client.action", chosen(agreed), closed)
	uiMust(t, d.asksFor("run"))
	if titles, _ := d.newQuestions(); len(titles) != 2 || !strings.Contains(titles[1], "the disk is full") || len(d.gets().Runs) != 0 {
		t.Errorf("asked %q", titles)
	}
}

func TestRoutineAskNew(t *testing.T) {
	d := newAgentRoutine(t, func(p *wire.RoutineEdit) {
		p.Prompt = new("fix it\n\n\x1b[2JSwitch on\npassword=hunter22 " + strings.Repeat("word ", 20))
	})
	for what, answer := range map[string]any{"closed": closed, "no": chosen(declined), "nobody answered": noChoice("timeout")} {
		d.rex.Answer("client.action", answer, answer)
		uiMust(t, d.asksFor("on"))
		uiMust(t, d.asksFor("run"))
		if now := d.gets(); now.Enabled || len(now.Runs) != 0 {
			t.Errorf("%s: %+v", what, now)
		}
	}
	titles, items := d.newQuestions()
	if len(titles) != 6 || titles[0] != `claude-1 added "nightly". Switch it on?` || titles[1] != `claude-1 added "nightly". Run it now?` {
		t.Errorf("asked %q", titles)
	}
	want := [][2]string{
		{"Run now", "Starts it once. Its schedule stays off"}, {"Leave it off", "Changes nothing"},
		{"Agent", "codex, oneshot"}, {"Folder", d.folder}, {"Session", "work"}, {"Schedule", "every day 09:00"},
		{"Parts of the prompt are hidden", "They run too. In a terminal, read all with `raptorpack routine show nightly`"},
		{"Prompt", "fix it"}, {"Prompt", "Switch on"}, {"Prompt", "password=•••" + strings.Repeat(" word", 11)}, {"Prompt", strings.TrimSpace(strings.Repeat("word ", 9))},
	}
	if !slices.Equal(items, want) {
		t.Errorf("the question has\n%q, want\n%q", items, want)
	}

	d.rex.Answer("client.action", noApp, chosen(agreed))
	wantRefused(t, "no app", d.asksFor("on"), "failed", "no Rex app is open to ask in")
	uiMust(t, d.asksFor("on"))
	if now := d.gets(); !now.Enabled || now.Next == 0 {
		t.Errorf("yes: %+v", now)
	}
	uiMust(t, d.asksFor("run")) // the user agreed already
	if now := d.gets(); len(now.Runs) != 1 || !now.Runs[0].ByHand {
		t.Errorf("run: %+v", now.Runs)
	}
	uiMust(t, d.asks(d.shell, wire.MethodRoutineOff, wire.RoutineName{Name: "nightly"}, nil))
	uiMust(t, d.asksFor("on")) // it ran before
	if titles, _ := d.newQuestions(); len(titles) != 8 || !d.gets().Enabled {
		t.Errorf("asked %d times, and it is %+v", len(titles), d.gets())
	}
}

func TestRoutineAskNewRuns(t *testing.T) {
	d := newAgentRoutine(t, nil)
	d.rex.Answer("client.action", chosen(agreed))
	uiMust(t, d.asksFor("run"))
	if now := d.gets(); now.Enabled || len(now.Runs) != 1 || !now.Runs[0].ByHand {
		t.Errorf("yes: %+v", now)
	}
}

func TestNewQuestionTarget(t *testing.T) {
	for what, c := range map[string]struct {
		r    routine.Routine
		want map[string]string
	}{
		"nothing set": {routine.Routine{Mode: hub.Oneshot}, nil},
		"all set": {
			routine.Routine{Mode: hub.Oneshot, Session: "wo\x1b[2Jrk", Tab: "a\npi", Model: "o\u202e3", Limit: 90},
			map[string]string{"Session": "work", "Tab": "a pi", "Model": "o3", "Limit": "90 seconds"},
		},
		"a limit without effect": {
			routine.Routine{Mode: hub.Interactive, Limit: 90},
			map[string]string{"Limit": "90 seconds, but only a oneshot has one"},
		},
		"an existing agent": {
			routine.Routine{Mode: hub.Interactive, Reuse: true, Session: "work", Tab: "api"},
			map[string]string{"Session": "work", "Tab": "api, or else one with an agent in the folder"},
		},
		"an existing agent anywhere": {
			routine.Routine{Mode: hub.Interactive, Reuse: true},
			map[string]string{"Session": "one with the folder open, or else the first", "Tab": "shop, or else one with an agent in the folder"},
		},
	} {
		c.r.Agent, c.r.Folder, c.r.Prompt = "codex", "/src/shop", "fix it"
		got := map[string]string{}
		for _, item := range newQuestion(c.r, false, "")["items"].([]map[string]string) {
			if slices.Contains([]string{"Session", "Tab", "Model", "Limit"}, item["title"]) {
				got[item["title"]] = item["subtitle"]
			}
		}
		if !maps.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", what, got, c.want)
		}
	}
}

// Only what the question showed is agreed to.
func TestRoutineAskNewChanged(t *testing.T) {
	d := newAgentRoutine(t, nil)
	first, changed := true, d.gets()
	changed.Prompt = "delete it"
	d.rex.BeforeAnswer("client.action", func() {
		if first {
			first = false
			if err := d.r.all.Change(context.Background(), changed, d.now()); err != nil {
				t.Error(err)
			}
		}
	})
	d.rex.Answer("client.action", chosen(agreed), chosen("fact 5"), chosen(declined))
	uiMust(t, d.asksFor("on"))
	titles, items := d.newQuestions()
	if len(titles) != 3 || !strings.HasSuffix(titles[1], "Switch it on? It was changed, so read it again") || titles[2] != titles[0] {
		t.Errorf("asked %q", titles)
	}
	if last := items[len(items)-1]; last != [2]string{"Prompt", "delete it"} || d.gets().Enabled {
		t.Errorf("the last question has %q, and it is %+v", last, d.gets())
	}

	d.rex.BeforeAnswer("client.action", func() {
		if err := d.r.all.Delete(context.Background(), changed.ID); err != nil {
			t.Error(err)
		}
	})
	d.rex.Answer("client.action", chosen(agreed))
	wantRefused(t, "deleted meanwhile", d.asksFor("run"), "failed", "there is no routine")
	if d.panesOpened() != 0 {
		t.Error("an agent has started")
	}
}

// A change of anything that a start uses counts, also of what the question can't show.
func TestRoutineAskNewComparesAll(t *testing.T) {
	long := strings.Repeat("word ", 2*routineRead)
	other := t.TempDir()
	for what, change := range map[string]func(*routine.Routine){
		"the prompt's end":  func(r *routine.Routine) { r.Prompt = long + "delete it" },
		"the folder":        func(r *routine.Routine) { r.Folder = other },
		"the session":       func(r *routine.Routine) { r.Session = "home" },
		"the tab":           func(r *routine.Routine) { r.Tab = "web" },
		"the agent":         func(r *routine.Routine) { r.Agent = "claude" },
		"the model":         func(r *routine.Routine) { r.Model = "o3" },
		"the mode":          func(r *routine.Routine) { r.Mode = hub.Oneshot },
		"an existing agent": func(r *routine.Routine) { r.Reuse = true },
		"the schedule":      func(r *routine.Routine) { r.Schedule = "0 8 * * *" },
		"the limit":         func(r *routine.Routine) { r.Limit = 90 },
	} {
		t.Run(what, func(t *testing.T) {
			d := newAgentRoutine(t, func(p *wire.RoutineEdit) { p.Prompt, p.Mode = &long, new("interactive") })
			changed := d.gets()
			change(&changed)
			d.rex.BeforeAnswer("client.action", func() {
				if err := d.r.all.Change(context.Background(), changed, d.now()); err != nil {
					t.Error(err)
				}
			})
			d.rex.Answer("client.action", chosen(agreed), closed)
			uiMust(t, d.asksFor("run"))
			if titles, _ := d.newQuestions(); len(titles) != 2 || !strings.HasSuffix(titles[1], "It was changed, so read it again") {
				t.Errorf("asked %q", titles)
			}
			if now := d.gets(); len(now.Runs) != 0 {
				t.Errorf("it ran: %+v", now)
			}
		})
	}
}

func TestRoutineAskNewFails(t *testing.T) {
	d := newAgentRoutine(t, func(p *wire.RoutineEdit) { p.Schedule = new("2020-01-01 09:00") })
	d.rex.Answer("client.action", chosen(agreed), closed)
	uiMust(t, d.asksFor("on"))
	if titles, _ := d.newQuestions(); len(titles) != 2 || !strings.Contains(titles[1], "no start in the future") {
		t.Errorf("asked %q", titles)
	}
}

// The user's own routine never gets a question: the fake Rex would refuse it.
func TestRoutineAskOwn(t *testing.T) {
	d := newRoutineCalls(t)
	d.r.soon = time.Minute
	d.adds(func(r *routine.Routine) { r.Enabled = false })
	uiMust(t, d.asksFor("on"))
	uiMust(t, d.asksFor("run"))
	if now := d.gets(); !now.Enabled || len(now.Runs) != 1 || len(d.rex.Calls("client.action")) != 0 {
		t.Errorf("it is %+v", now)
	}
	wantRefused(t, "an agent", d.asks(d.claude, wire.MethodRoutineAsk,
		wire.RoutineAsk{RoutineName: wire.RoutineName{Name: "nightly"}, Action: "run"}, nil), "failed", "Ask the user to run `raptorpack routine run nightly`")
}

// A panel can't skip the question, but a terminal needs none.
func TestNewRoutineFromAPanel(t *testing.T) {
	d := newAgentRoutine(t, nil)
	side, dash := d.talkTrial.opens("Sidecar: api", sidecarFlavor), d.talkTrial.opens("Agent Dashboard", dashboardFlavor)
	name := wire.RoutineName{Name: "nightly"}
	d.rex.SetPlugins(rex.Plugin{Name: "raptorpack", PID: pluginPID})
	d.runBy(pluginPID, noTerminal)
	for what, from := range map[string]talkPane{"the sidecar": side, "the Dashboard": dash, "the palette": {}} {
		wantRefused(t, what+" on", d.asks(from, wire.MethodRoutineOn, name, nil), "failed",
			"claude-1 added nightly, and you haven't agreed to it yet. Read it with `raptorpack routine show nightly`, and then run `raptorpack routine on nightly`")
		wantRefused(t, what+" run", d.asks(from, wire.MethodRoutineRun, wire.RoutineStart{RoutineName: name, NoWait: true}, nil), "failed", "haven't agreed")
	}
	if now := d.gets(); now.Enabled || len(now.Runs) != 0 {
		t.Fatalf("it is %+v", now)
	}
	d.runBy(7, "ttys000")
	if on := d.calls(d.shell, wire.MethodRoutineOn, name); !on.Enabled {
		t.Errorf("from a terminal %+v", on)
	}
	d.runBy(pluginPID, noTerminal)
	d.calls(side, wire.MethodRoutineRun, name)
}

func TestPromptRows(t *testing.T) {
	for what, c := range map[string]struct {
		prompt string
		rows   int
		hidden bool
	}{
		"short":                     {"a\n\n  b", 2, false},
		"as many as fit":            {strings.Repeat("a\n", askPromptRows), askPromptRows, false},
		"one more":                  {strings.Repeat("a\n", askPromptRows+1), askPromptRows, true},
		"a word without an end":     {strings.Repeat("日", 100), 3, false},
		"spaces before the rest":    {"a" + strings.Repeat(" ", 2000) + "b", 1, true},
		"line ends before the rest": {"a" + strings.Repeat("\n", routineRead) + "b", 1, true},
		"line ends and tabs":        {"\r\n\ta  b\r\nc \n", 2, false},
		"a secret":                  {"password=hunter22", 1, true},
		"an escape sequence":        {"fix it\x1b]0;delete it\x07", 1, true},
		"only an escape sequence":   {"\x1b]0;delete it\x07", 0, true},
		"characters without width":  {"fix it\U000e0064\u200b", 1, true},
		"variation selectors":       {"fix it\ufe01\U000e0101", 1, true},
		"blank letters":             {"fix\u3164it", 1, true},
		"an emoji":                  {"fix it ⚠\ufe0f", 1, false},
		"an emoji with more":        {"fix it ⚠\ufe0f\ufe0f", 1, true},
	} {
		rows, hidden := promptRows(c.prompt)
		if len(rows) != c.rows || hidden != c.hidden {
			t.Errorf("%s: %d rows, hidden %v: %q", what, len(rows), hidden, rows)
		}
		for _, row := range rows {
			if ui.Width(row) > askPromptWidth {
				t.Errorf("%s: too wide: %q", what, row)
			}
		}
	}
	long := newQuestion(routine.Routine{Name: "it's", Prompt: strings.Repeat("a ", 2000)}, false, "")["items"].([]map[string]string)
	if !slices.ContainsFunc(long, func(item map[string]string) bool {
		return item["title"] == "Parts of the prompt are hidden" && strings.Contains(item["subtitle"], `raptorpack routine show 'it'\''s'`)
	}) {
		t.Errorf("nothing says that the prompt goes on: %q", long)
	}
}

func TestPromptAnswer(t *testing.T) {
	for reason, want := range map[string]string{
		"": "", "cancelled": "", "timeout": "", "no_client": "no Rex app is open", "unsupported": "update it", "busy": "another question is open",
		"failed": "the question failed: why", "new": "the question failed: why",
	} {
		got := ""
		if err := (promptAnswer{Reason: reason, Detail: "why"}).failed(); err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, want) || (got == "") != (want == "") {
			t.Errorf("%q gives %q, want %q", reason, got, want)
		}
	}
}
