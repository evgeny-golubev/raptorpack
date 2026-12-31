package daemon

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// The states of a routine beside those of its last run.
const (
	routineBlocked = rex.PaneBlocked // its run goes on, and its agent needs the user
	routineMissed  = "missed"
	routineNew     = "new" // see isNew
)

const routineRead = 8_000 // bytes

// routineView has the routines as the sidecars and the Dashboard show them. A nil one has none.
type routineView struct {
	talk    *talk
	all     *routine.Routines
	refresh func() // called when they changed

	readers map[string]*transcript.Reader // of the running agents, by transcript. Only look touches it

	mu    sync.Mutex
	shown []shownRoutine
}

type shownRoutine struct {
	dashboard.Routine
	path string // of its folder, without symlinks
}

func newRoutineView(t *talk, refresh func()) *routineView {
	return &routineView{talk: t, all: routine.New(t.store), refresh: refresh}
}

// run looks at each change that the conversation tells, and every few seconds for what
// nobody tells: a missed start, a question that only the agent's files have, and midnight.
func (v *routineView) run(ctx context.Context) {
	if v.talk.broken != nil {
		return
	}
	failure := ""
	for ctx.Err() == nil {
		news, pause := v.talk.next(), time.After(sendEvery)
		if err := v.look(ctx); err == nil {
			failure = ""
		} else if failure != err.Error() && ctx.Err() == nil {
			failure = err.Error()
			v.talk.log.Error("the panels' routines not up to date", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-news:
		case <-time.After(routineEvery):
		}
		select {
		case <-ctx.Done():
		case <-pause:
		}
	}
}

func (v *routineView) look(ctx context.Context) error {
	all, err := v.all.List(ctx)
	if err != nil {
		return err
	}
	panes := v.panes(ctx, all)
	blocked, stages, now := v.blocked(ctx, all, panes), v.stages(ctx, all, panes), v.talk.now()
	var shown []shownRoutine
	for _, r := range all {
		shown = append(shown, shownRoutine{showRoutine(r, blocked[r.ID], stages[r.ID], now), realPath(r.Folder)})
	}
	v.mu.Lock()
	changed := !reflect.DeepEqual(shown, v.shown)
	v.shown = shown
	v.mu.Unlock()
	if changed {
		v.refresh()
	}
	return nil
}

// panes are those of the agents that run a routine now, with their states.
func (v *routineView) panes(ctx context.Context, all []routine.Routine) []wire.AgentPane {
	var panes []wire.AgentPane
	for _, a := range v.talk.model.status().Agents {
		if slices.ContainsFunc(all, func(r routine.Routine) bool {
			run, _ := lastRun(r)
			return run.State == routine.Running && run.Block == a.BlockID
		}) {
			panes = append(panes, a)
		}
	}
	return v.talk.files.withStates(ctx, panes)
}

// stages are what the agents of the running routines say, by the routines' IDs.
func (v *routineView) stages(ctx context.Context, all []routine.Routine, panes []wire.AgentPane) map[int64]transcript.Report {
	limited, cancel := context.WithTimeout(ctx, agentFilesLimit)
	defer cancel()
	stages, readers := map[int64]transcript.Report{}, map[string]*transcript.Reader{}
	for _, r := range all {
		run, _ := lastRun(r)
		i := slices.IndexFunc(panes, func(a wire.AgentPane) bool { return a.BlockID == run.Block })
		if run.State != routine.Running || i < 0 {
			continue
		}
		found := v.talk.files.session(limited, panes[i])
		if found == nil || found.Transcript == "" {
			continue
		}
		path := found.Transcript
		if readers[path] = cmp.Or(readers[path], v.readers[path]); readers[path] == nil {
			readers[path] = transcript.NewReader(path, panes[i].Agent)
		}
		if readToEnd(ctx, readers[path]) == nil {
			stages[r.ID], _ = sessiontab.Reports(readers[path].State, panes[i].State)
		}
	}
	v.readers = readers
	return stages
}

// blocked tells by their IDs which routines run and need the user.
func (v *routineView) blocked(ctx context.Context, all []routine.Routine, panes []wire.AgentPane) map[int64]bool {
	var waiting []string
	for _, a := range panes {
		if a.State == rex.PaneBlocked {
			waiting = append(waiting, a.BlockID)
		}
	}
	blocked := map[int64]bool{}
	for _, r := range all {
		run, _ := lastRun(r)
		blocked[r.ID] = run.State == routine.Running && (slices.Contains(waiting, run.Block) || v.held(ctx, run.Request))
	}
	return blocked
}

// held tells that the agent left the request to the user.
func (v *routineView) held(ctx context.Context, request int64) bool {
	if request == 0 {
		return false
	}
	thread, _ := v.talk.threads.ReadRequest(ctx, threads.Caller{Author: threads.User}, request)
	return slices.ContainsFunc(thread.Posts, func(p threads.Post) bool {
		return slices.ContainsFunc(p.Requests, func(r threads.Request) bool { return r.ID == request && r.State == threads.Held })
	})
}

func (v *routineView) everywhere() []dashboard.Routine {
	var all []dashboard.Routine
	for _, r := range v.list() {
		all = append(all, r.Routine)
	}
	return all
}

// inside gives the routines for these folders, which repoFolders made.
func (v *routineView) inside(folders []string) []sessiontab.Routine {
	var found []sessiontab.Routine
	for _, r := range v.list() {
		if slices.ContainsFunc(folders, func(folder string) bool {
			return r.path == folder || strings.HasPrefix(r.path, strings.TrimSuffix(folder, "/")+"/")
		}) {
			found = append(found, r.Routine.Routine)
		}
	}
	return found
}

func (v *routineView) list() []shownRoutine {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.shown // look replaces it whole
}

// routineText and a prompt look only at the start of a text, which can be very long.
func routineText(text string) string {
	return dashboard.ClipMasked(transcript.Start(text, routineRead))
}

func showRoutine(r routine.Routine, blocked bool, stage transcript.Report, now time.Time) dashboard.Routine {
	shown := dashboard.Routine{
		Routine: sessiontab.Routine{Name: r.Name, On: r.Enabled, AddedBy: r.AddedBy},
		Prompt:  dashboard.ClipPrompt(transcript.Start(r.Prompt, routineRead)), Folder: r.Folder, Agent: r.Agent, Schedule: r.Schedule,
	}
	if schedule, err := routine.Parse(r.Schedule); err == nil {
		shown.Schedule = schedule.Words()
	}
	switch {
	case r.Schedule == "":
		shown.Next = "by hand"
	case r.Next != 0:
		shown.Next = routine.When(r.Next, now)
	}
	if r.MissedCount > 0 {
		shown.Missed = missedWords(r, now)
	}

	last, ran := lastRun(r)
	switch {
	case last.State == routine.Running && blocked:
		shown.State, shown.Stage = routineBlocked, stage
	case last.State != routine.Running && r.MissedCount > 0:
		shown.State = routineMissed
	case ran:
		shown.State = string(last.State)
		shown.Error = routineText(last.Error)
		shown.Result, shown.NoResult = sessiontab.ShownReport(last.Result), last.NoResult()
		if last.State == routine.Running {
			shown.Stage = stage
		}
	case isNew(r):
		shown.State = routineNew
	}
	for _, run := range r.Runs {
		one := dashboard.RoutineRun{
			ID: run.ID, State: run.State, When: routine.When(run.Started, now), Started: run.Started, Ended: run.Ended,
			ByHand: run.ByHand, Error: routineText(run.Error), Answer: routineText(run.Answer),
			Result: sessiontab.ShownReport(run.Result), NoResult: run.NoResult(),
		}
		if run.State == routine.Running {
			one.Stage = stage
		}
		shown.Runs = append(shown.Runs, one)
	}
	return shown
}

// isNew tells of a routine with its runs that the user hasn't agreed to yet.
func isNew(r routine.Routine) bool { return r.AddedBy != "" && !r.Enabled && len(r.Runs) == 0 }

func missedWords(r routine.Routine, now time.Time) string {
	return fmt.Sprintf("%d since %s", r.MissedCount, routine.When(r.Missed, now))
}

// lastRun is the one that goes on, else the newest.
func lastRun(r routine.Routine) (routine.Run, bool) {
	if len(r.Runs) == 0 {
		return routine.Run{}, false
	}
	i := slices.IndexFunc(r.Runs, func(run routine.Run) bool { return run.State == routine.Running })
	return r.Runs[max(0, i)], true
}

// repoFolders are those of the repository and all its worktrees, or the folder itself
// outside a repository. It reads git's own files, so that it can look often.
func repoFolders(g gitState) []string {
	folders := []string{realPath(g.root)}
	if g.common == "" {
		return folders
	}
	if main, found := strings.CutSuffix(g.common, "/.git"); found {
		folders = append(folders, realPath(main))
	}
	worktrees := filepath.Join(g.common, "worktrees")
	entries, _ := os.ReadDir(worktrees) // there is none without linked worktrees
	for _, e := range entries {
		data, _ := os.ReadFile(filepath.Join(worktrees, e.Name(), "gitdir"))
		link := strings.TrimSpace(string(data)) // the worktree's .git file
		if link == "" {
			continue
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(worktrees, e.Name(), link)
		}
		folders = append(folders, realPath(filepath.Dir(link)))
	}
	slices.Sort(folders)
	return slices.Compact(folders)
}

// realPath is the path without symlinks, or as it is when it isn't there.
func realPath(path string) string {
	found, _ := filepath.EvalSymlinks(path)
	return cmp.Or(found, filepath.Clean(path))
}
