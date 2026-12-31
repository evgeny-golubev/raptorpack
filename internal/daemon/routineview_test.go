package daemon

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

func viewOf(paths ...string) *routineView {
	v := &routineView{}
	for _, path := range paths {
		one := shownRoutine{path: path}
		one.Name = path
		v.shown = append(v.shown, one)
	}
	return v
}

func routineNames(found []sessiontab.Routine) string {
	var names []string
	for _, r := range found {
		names = append(names, r.Name)
	}
	return strings.Join(names, " ")
}

func TestRoutineViewFolders(t *testing.T) {
	v := viewOf("/src/app", "/src/app/web", "/src/app-2", "/src", "/tree/fix")
	for _, c := range []struct {
		folders []string
		want    string
	}{
		{nil, ""},
		{[]string{"/src/app"}, "/src/app /src/app/web"},
		{[]string{"/src/app", "/tree/fix"}, "/src/app /src/app/web /tree/fix"},
		{[]string{"/src/app/web"}, "/src/app/web"},
		{[]string{"/"}, "/src/app /src/app/web /src/app-2 /src /tree/fix"},
	} {
		if got := routineNames(v.inside(c.folders)); got != c.want {
			t.Errorf("in %q: %q, want %q", c.folders, got, c.want)
		}
	}
	var none *routineView
	if none.inside([]string{"/"}) != nil || none.everywhere() != nil {
		t.Error("without a view there are routines")
	}
}

func TestRoutineRepoFolders(t *testing.T) {
	p := isolate(t)
	testenv.Git(t)
	folder := realPath(t.TempDir())
	app, tree, near, link := filepath.Join(folder, "app"), filepath.Join(folder, "tree"), filepath.Join(folder, "near"), filepath.Join(folder, "link")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", args[0], err, out)
		}
	}
	git("init", "-q", "-b", "main", app)
	uiMust(t, os.Symlink(app, link))
	s := newSources(p)
	folders := func(of string) string {
		var names []string
		for _, path := range repoFolders(s.gitState(t.Context(), gitState{}, of)) {
			name, err := filepath.Rel(folder, path)
			uiMust(t, err)
			names = append(names, name)
		}
		return strings.Join(names, " ")
	}
	check := func(what, of, want string) {
		t.Helper()
		if got := folders(of); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	check("without worktrees", app, "app")
	git("-C", app, "commit", "-q", "--allow-empty", "-m", "first")
	git("-C", app, "worktree", "add", "-q", "-b", "fix", tree)
	git("-C", app, "worktree", "add", "-q", "-b", "near", near)
	// As git writes it with worktree.useRelativePaths.
	uiMust(t, os.WriteFile(filepath.Join(app, ".git", "worktrees", "near", "gitdir"), []byte("../../../../near/.git\n"), 0o600))
	check("the repository", app, "app near tree")
	check("a worktree", tree, "app near tree")
	check("through a symlink", link, "app near tree")
	uiMust(t, os.Mkdir(filepath.Join(app, "web"), 0o700))
	check("a folder in it", filepath.Join(app, "web"), "app near tree")

	plain := filepath.Join(folder, "plain")
	uiMust(t, os.Mkdir(plain, 0o700))
	check("without a repository", plain, "plain")
}

func TestRoutineStates(t *testing.T) {
	now := time.Date(2027, 1, 6, 8, 0, 0, 0, time.UTC)
	at := func(day, hour int) int64 { return time.Date(2027, 1, 6+day, hour, 0, 0, 0, time.UTC).Unix() }
	run := func(state routine.State, why string) routine.Run {
		return routine.Run{ID: 1, State: state, Started: at(-1, 9), Error: why}
	}
	for _, c := range []struct {
		name    string
		r       routine.Routine
		blocked bool
		want    sessiontab.Routine
	}{
		{"never ran", routine.Routine{Enabled: true, Schedule: "0 9 * * *", Next: at(0, 9)}, false, sessiontab.Routine{On: true, Next: "today 09:00"}},
		{"by hand", routine.Routine{Enabled: true}, false, sessiontab.Routine{On: true, Next: "by hand"}},
		{"off", routine.Routine{Schedule: "0 9 * * *"}, false, sessiontab.Routine{}},
		{"new", routine.Routine{Schedule: "0 9 * * *", AddedBy: "claude-1"}, false, sessiontab.Routine{State: "new", AddedBy: "claude-1"}},
		{"an agent's that is on", routine.Routine{Enabled: true, AddedBy: "claude-1"}, false, sessiontab.Routine{On: true, Next: "by hand", AddedBy: "claude-1"}},
		{
			"an agent's that ran",
			routine.Routine{Schedule: "0 9 * * *", AddedBy: "claude-1", Runs: []routine.Run{run(routine.Done, "")}},
			false, sessiontab.Routine{State: "done", AddedBy: "claude-1"},
		},
		{"running", routine.Routine{Runs: []routine.Run{run(routine.Running, "")}}, false, sessiontab.Routine{Next: "by hand", State: "running"}},
		{"needs you", routine.Routine{Runs: []routine.Run{run(routine.Running, "")}}, true, sessiontab.Routine{Next: "by hand", State: "blocked"}},
		{"done while its agent waits", routine.Routine{Runs: []routine.Run{run(routine.Done, "")}}, true, sessiontab.Routine{Next: "by hand", State: "done"}},
		{
			"skipped while one runs", routine.Routine{Runs: []routine.Run{run(routine.Skipped, ""), run(routine.Running, "")}},
			false, sessiontab.Routine{Next: "by hand", State: "running"},
		},
		{"skipped", routine.Routine{Runs: []routine.Run{run(routine.Skipped, ""), run(routine.Done, "")}}, false, sessiontab.Routine{Next: "by hand", State: "skipped"}},
		{
			"failed", routine.Routine{Runs: []routine.Run{run(routine.Failed, "no\nlogin at https://bot:hunter2@git.example")}},
			false, sessiontab.Routine{Next: "by hand", State: "failed", Error: "no login at https://•••@git.example"},
		},
		{
			"missed", routine.Routine{Enabled: true, Schedule: "0 9 * * *", Next: at(1, 9), Missed: at(-1, 9), MissedCount: 2, Runs: []routine.Run{run(routine.Done, "")}},
			false, sessiontab.Routine{On: true, Next: "tomorrow 09:00", State: "missed"},
		},
		{
			"missed while one runs", routine.Routine{Missed: at(-1, 9), MissedCount: 1, Runs: []routine.Run{run(routine.Running, "")}},
			false, sessiontab.Routine{Next: "by hand", State: "running"},
		},
	} {
		if got := showRoutine(c.r, c.blocked, transcript.Report{}, now); got.Routine != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got.Routine, c.want)
		}
	}

	long := strings.Repeat("a long answer ", 1000)
	got := showRoutine(routine.Routine{
		Prompt: "Look\nat it", Schedule: "0 9 * * 1-5", Missed: at(-1, 9), MissedCount: 2,
		Runs: []routine.Run{{State: routine.Done, Started: at(-1, 9), Answer: "https://bot:hunter2@git.example " + long}},
	}, false, transcript.Report{}, now)
	if got.Prompt != "Look\nat it" || got.Schedule != "weekdays 09:00" || got.Missed != "2 since yesterday 09:00" || got.Runs[0].When != "yesterday 09:00" {
		t.Errorf("the Dashboard's: %+v", got)
	}
	if got := routineText(strings.Repeat(" ", routineRead-12) + "https://bot:hunter2@git.example"); got != "https://•••@git.example" {
		t.Errorf("a login where the text is cut: %q", got)
	}
	if answer := got.Runs[0].Answer; !strings.HasPrefix(answer, "https://•••@git.example a long") || len([]rune(answer)) != 200 {
		t.Errorf("the answer: %q", answer)
	}
}

func TestRoutineReports(t *testing.T) {
	stage := transcript.Report{Kind: "implementing", Text: "Fixing it"}
	secret := transcript.Report{Kind: "good", Text: "Set password=hunter22"}
	masked, none := transcript.Report{Kind: "good", Text: "Set password=•••"}, transcript.Report{}
	for _, c := range []struct {
		name          string
		state         routine.State
		blocked       bool
		reported      bool
		said          transcript.Report
		stage, result transcript.Report
		noResult      bool
	}{
		{"running", routine.Running, false, true, none, stage, none, false},
		{"needs you", routine.Running, true, true, none, stage, none, false},
		{"done", routine.Done, false, true, secret, none, masked, false},
		{"failed", routine.Failed, false, true, secret, none, masked, false},
		{"without one", routine.Done, false, true, none, none, none, true},
		{"failed without one", routine.Failed, false, true, none, none, none, false},
		{"not asked", routine.Done, false, false, none, none, none, false},
	} {
		run := routine.Run{State: c.state, Reported: c.reported, Result: c.said}
		got := showRoutine(routine.Routine{Runs: []routine.Run{run, {State: routine.Done}}}, c.blocked, stage, time.Now())
		if got.Stage != c.stage || got.Result != c.result || got.NoResult != c.noResult {
			t.Errorf("%s: the routine has %+v", c.name, got.Routine)
		}
		if one := got.Runs[0]; one.Stage != c.stage || one.Result != c.result || one.NoResult != c.noResult {
			t.Errorf("%s: the run is %+v", c.name, one)
		}
		if old := got.Runs[1]; old.Stage != none || old.Result != none || old.NoResult {
			t.Errorf("%s: the run before is %+v", c.name, old)
		}
	}
	got := showRoutine(routine.Routine{MissedCount: 1, Runs: []routine.Run{{State: routine.Done, Result: secret}}}, false, none, time.Now())
	if got.State != "missed" || got.Result != none || got.Runs[0].Result != masked {
		t.Errorf("with a missed start: %+v", got)
	}
}

// The stage of a running routine comes from its agent's transcript.
func TestRoutineStage(t *testing.T) {
	d := newRoutineTrial(t)
	r := d.adds(nil)
	start, err := d.r.all.Start(t.Context(), r.ID, d.now())
	uiMust(t, err)
	start.Run.Block = d.claude.block
	uiMust(t, d.r.all.Place(t.Context(), start.Run, d.tab))
	path := filepath.Join(t.TempDir(), "a.jsonl")
	write := func(lines ...string) { uiMust(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)) }
	prompt := followPrompt("fix it")
	write(prompt)
	adapter := &followAdapter{sessions: map[int]agent.Session{}}
	for _, a := range d.h.model.status().Agents {
		if a.BlockID == d.claude.block {
			adapter.sessions[a.PID] = agent.Session{State: agent.Blocked, Transcript: path}
		}
	}
	d.files = agentFiles{agent.Claude: adapter}
	changes := 0
	v := newRoutineView(d.talk, func() { changes++ })
	wants := func(what string, want transcript.Report, news int) {
		t.Helper()
		uiMust(t, v.look(t.Context()))
		if got := v.everywhere()[0]; got.Stage != want || got.Runs[0].Stage != want || changes != news {
			t.Errorf("%s: %+v after %d changes", what, got, changes)
		}
	}
	wants("before one", transcript.Report{}, 1)
	write(prompt, followReply("STAGE planning: Set password=hunter22"))
	wants("a stage", transcript.Report{Kind: "planning", Text: "Set password=•••"}, 2)
	wants("nothing new", transcript.Report{Kind: "planning", Text: "Set password=•••"}, 2)
	start.Run.State = routine.Done
	uiMust(t, d.r.all.End(t.Context(), start.Run, d.now()))
	wants("the end", transcript.Report{}, 3)
	if len(v.readers) != 0 {
		t.Error("the transcript is still read")
	}
}

// A question that only the agent's files have counts too.
func TestRoutineNeedsYou(t *testing.T) {
	d := newRoutineTrial(t)
	r := d.adds(nil)
	start, err := d.r.all.Start(t.Context(), r.ID, d.now())
	uiMust(t, err)
	start.Run.Block = d.claude.block
	uiMust(t, d.r.all.Place(t.Context(), start.Run, d.tab))
	adapter := &followAdapter{sessions: map[int]agent.Session{}}
	d.files = agentFiles{agent.Claude: adapter}
	changes := 0
	v := newRoutineView(d.talk, func() { changes++ })
	state := func() string {
		uiMust(t, v.look(t.Context()))
		return v.everywhere()[0].State
	}
	if got := state(); got != "running" {
		t.Errorf("at first %q", got)
	}
	for _, a := range d.h.model.status().Agents {
		if a.BlockID == d.claude.block {
			adapter.set(func() { adapter.sessions[a.PID] = agent.Session{State: agent.Blocked} })
		}
	}
	if got := state(); got != rex.PaneBlocked || changes != 2 {
		t.Errorf("with a question %q after %d changes", got, changes)
	}
	if state(); changes != 2 {
		t.Error("a look that finds nothing new counts as a change")
	}
}

// An agent that holds its request is idle, but the run waits for the user.
func TestRoutineHeldNeedsYou(t *testing.T) {
	d := newRoutineTrial(t)
	r := d.adds(existing)
	uiMust(t, d.r.start(t.Context(), r.ID))
	v := newRoutineView(d.talk, func() {})
	state := func() string {
		uiMust(t, v.look(t.Context()))
		return v.everywhere()[0].State
	}
	if got := state(); got != "running" {
		t.Errorf("at first %q", got)
	}
	user, request := threads.Caller{Author: threads.User}, d.gets().Runs[0].Request
	_, err := d.threads.Hold(t.Context(), user, request, "may I", d.now())
	uiMust(t, err)
	if got := state(); got != rex.PaneBlocked {
		t.Errorf("held: %q", got)
	}
	_, err = d.threads.Answer(t.Context(), user, request, "yes", d.now())
	uiMust(t, err)
	d.looks()
	if got := state(); got != "done" {
		t.Errorf("answered: %q", got)
	}
}

// Two runs can go to one agent, and a run has no pane while it starts.
func TestRoutineHeldNeedsYouAlone(t *testing.T) {
	d := newRoutineTrial(t)
	d.adds(existing)
	d.adds(func(r *routine.Routine) { existing(r); r.Name = "weekly" })
	uiMust(t, d.r.start(t.Context(), d.gets().ID))
	held := d.gets().Runs[0]
	weekly, err := d.r.all.Get(t.Context(), "weekly")
	uiMust(t, err)
	other, err := d.r.all.Start(t.Context(), weekly.ID, d.now())
	uiMust(t, err)
	_, err = d.threads.Hold(t.Context(), threads.Caller{Author: threads.User}, held.Request, "may I", d.now())
	uiMust(t, err)
	v := newRoutineView(d.talk, func() {})
	for _, block := range []string{held.Block, ""} {
		held.Block, other.Run.Block = block, block
		uiMust(t, d.r.all.Place(t.Context(), held, d.tab))
		uiMust(t, d.r.all.Place(t.Context(), other.Run, d.tab))
		uiMust(t, v.look(t.Context()))
		for _, r := range v.everywhere() {
			if want := map[string]string{"nightly": rex.PaneBlocked, "weekly": "running"}[r.Name]; r.State != want {
				t.Errorf("%s in pane %q: %q, want %q", r.Name, block, r.State, want)
			}
		}
	}
}

func TestDashboardSizeWithoutAnswers(t *testing.T) {
	isolate(t)
	d := newDashTrial(t)
	log := d.logged()
	prompt := "fix\nit"
	write := func(answer, full string) dashboard.Snapshot {
		routines := []dashboard.Routine{{Prompt: prompt, Runs: []dashboard.RoutineRun{{ID: 7, Answer: answer}}}}
		d.dashboards.write(dashboard.Snapshot{
			Agents:   []dashboard.Agent{{BlockID: "a", Runs: []dashboard.Run{{At: 1, Text: "run"}}}},
			Chats:    map[string]sessiontab.Talk{"t1": {Chat: []sessiontab.ChatLine{{Text: "chat…", Full: full}}}},
			Routines: routines,
		})
		if routines[0].Runs[0].Answer != answer || routines[0].Prompt != prompt {
			t.Error("the caller's routines were changed")
		}
		return d.last()
	}
	large := strings.Repeat("x", dashboardLimit)
	if got := write("yes", "whole"); got.Routines[0].Runs[0].Answer != "yes" || got.Routines[0].Prompt != prompt {
		t.Errorf("one that fits: %+v", got.Routines)
	}
	prompt = "fix\nit " + large
	if got := write("yes", "whole"); got.Routines[0].Prompt != dashboard.ClipMasked(prompt) || got.Routines[0].Runs[0].Answer != "yes" {
		t.Errorf("too large with its prompt: %d bytes of the prompt", len(got.Routines[0].Prompt))
	}
	prompt = "fix\nit"
	got := write(large, "whole")
	if r := got.Routines[0]; r.Prompt != "fix it" || r.Runs[0].ID != 7 || r.Runs[0].Answer != "" {
		t.Errorf("too large with its answers: %d bytes of the answer", len(r.Runs[0].Answer))
	}
	if got.Chats["t1"].Chat[0].Full != "whole" || got.RunsCut {
		t.Error("more than the answers was left out")
	}
	if got := write(large, large); got.Routines[0].Runs[0].Answer != "" || got.Chats["t1"].Chat[0].Full != "" || got.RunsCut {
		t.Error("too large with whole posts too")
	}
	for _, want := range []string{`left_out="routine prompts"`, `left_out="routine prompts, routine answers"`,
		`left_out="routine prompts, routine answers, whole posts"`} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log has no %s:\n%s", want, log)
		}
	}
}

// panelTrial has a sidecar's feed and a Dashboard that only look when they are woken.
type panelTrial struct {
	*routineTrial
	snaps string
	file  string
}

func newPanelTrial(t *testing.T) *panelTrial {
	t.Helper()
	d := &panelTrial{routineTrial: newRoutineTrial(t), snaps: t.TempDir()}
	writer, err := snap.New(d.snaps, time.Now)
	uiMust(t, err)
	m := d.h.model
	from := &sources{git: func(context.Context, string) (string, error) { return "", os.ErrNotExist }}
	ctx, cancel := context.WithCancel(context.Background())
	feed := newSnapfeed(ctx, m, d.talk, from, writer, config.Defaults)
	reading := newDashboards(m, d.talk, from, writer, config.Defaults, func() (string, bool, error) { return "", true, nil })
	reading.every, feed.dashboard = time.Hour, reading.woken
	view := newRoutineView(d.talk, feed.refresh)
	feed.routines, reading.routines = view, view
	var running sync.WaitGroup
	running.Go(func() { view.run(ctx) })
	running.Go(func() { reading.run(ctx) })
	d.file = filepath.Join(d.snaps, snap.FileName(d.tab)+".json")
	feed.start("reader", d.tab)
	t.Cleanup(func() { feed.stop("reader"); cancel(); running.Wait() })
	return d
}

// shows waits until both panels have the routines in these states.
func (d *panelTrial) shows(what string, want ...string) {
	d.t.Helper()
	same := func(found []sessiontab.Routine) bool {
		var got []string
		for _, r := range found {
			got = append(got, r.Name+" "+r.State)
		}
		return slices.Equal(got, want)
	}
	eventually(d.t, what, func() bool {
		_, side, _ := readSnap(d.file)
		_, dash, _ := readDashboard(d.t, d.snaps)
		var all []sessiontab.Routine
		for _, r := range dash.Routines {
			all = append(all, r.Routine)
		}
		return same(side.Routines) && same(all)
	})
}

func TestRoutinesReachThePanels(t *testing.T) {
	d := newPanelTrial(t)
	d.runs(d.claude.block, "claude", d.folder)
	d.rex.Focus(d.claude.block)
	r := d.adds(func(r *routine.Routine) { r.AddedBy, r.Enabled = "codex-1", false })
	d.tell()
	d.shows("a new one", "nightly new")

	start, err := d.r.all.Start(t.Context(), r.ID, d.now())
	uiMust(t, err)
	d.tell()
	d.shows("a start", "nightly running")

	start.Run.State = routine.Done
	uiMust(t, d.r.all.End(t.Context(), start.Run, d.now()))
	d.tell()
	d.shows("the end", "nightly done")

	read := func() string {
		side, err := os.ReadFile(d.file)
		uiMust(t, err)
		e, dash, _ := readDashboard(t, d.snaps)
		data, err := json.Marshal(dash)
		uiMust(t, err)
		var s snap.Envelope
		uiMust(t, json.Unmarshal(side, &s))
		return string(s.Data) + string(e.Data) + string(data)
	}
	before := read()
	time.Sleep(3 * sendEvery)
	if read() != before {
		t.Error("the snapshots change without news")
	}

	_, err = d.r.named("off", func(ctx context.Context, id int64) error { return d.r.all.Delete(ctx, id) })(t.Context(), talker{}, []byte(`{"name":"nightly"}`))
	if err == nil {
		t.Error("the deleted routine is still there")
	}
	d.shows("a call that deleted it")
}

func TestRoutinesInTheDaemonsPanels(t *testing.T) {
	p := isolate(t)
	fake := rextest.New(t)
	tab, _ := fake.AddTab(fake.AddSession("work"), "api")
	float := fake.AddFloat(tab)
	fake.LabelPane(float, dashboardLabel)
	fake.FlavorPane(float, dashboardFlavor)
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	uiMust(t, os.MkdirAll(p.State, 0o700))
	database, err := store.Open(t.Context(), p.Database())
	uiMust(t, err)
	uiMust(t, routine.New(database).Add(t.Context(), routine.Routine{Name: "nightly", Prompt: "fix it", Folder: t.TempDir(), Agent: "pi"}, time.Now()),
		database.Close())
	start(t, p, "1", false)
	eventually(t, "the Dashboard's routine", func() bool {
		_, shown, _ := readDashboard(t, p.Snap())
		return len(shown.Routines) == 1 && shown.Routines[0].Name == "nightly"
	})
	uiMust(t, stopped(t, p))
}
