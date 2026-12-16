package daemon

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	agentsAgain = 10 * time.Second // when nothing runs
	agentsQuiet = 300              // seconds until a teammate that has reported is done
	agentsKept  = 20               // finished ones
	taskGrace   = 15               // seconds for a background task's shell to appear
)

// view is a session's transcript as far as it has been read, with what belongs
// to it. Only its follower's goroutine uses it.
type view struct {
	path, root string
	session    string // its ID
	kind       agent.Kind
	reader     *transcript.Reader
	state      *transcript.State // nil until the transcript has been read to its end
	percent    int               // read so far, until then
	err        error

	agents    []*subagent
	unread    []*subagent         // whose transcript may have more
	lanes     []*transcript.Agent // agents as shown, oldest first
	listedAt  time.Time
	listedSeq int

	agentsErr    error // of the last look for subagents
	agentsFailed int   // in a row

	processes []transcript.BackgroundTask
	// ended has the background tasks whose shell is gone. They stay in the State,
	// whose parser needs them when their notice comes.
	ended map[string]bool
	plan  *transcript.PlanView
}

func newView(kind agent.Kind, s *agent.Session) *view {
	v := &view{path: s.Transcript, root: s.Folder, session: s.ID, kind: kind}
	v.open()
	return v
}

// open starts at the beginning. Not every transcript names its folder, which
// shortens the paths in the log, so it's set before the first line.
func (v *view) open() {
	v.reader = transcript.NewReader(v.path, string(v.kind))
	v.reader.State.Root = v.root
}

// read reads the next part of the transcript, up to 1 MiB, and says whether there
// is more and whether what is shown changed.
func (v *view) read() (more, changed bool) {
	before, seq := v.reader.State, v.reader.State.Seq
	var left int64
	size, err := fileSize(v.path)
	if err == nil {
		left, err = v.reader.Read()
	}
	if v.reader.State != before { // rewritten
		v.open()
		return true, false
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = nil // no message yet, or the agent removed it
	}
	failed := v.err
	if v.err = nil; err != nil {
		v.err, left = brief(v.path, err), 0
	}
	switch {
	case v.state == v.reader.State:
		return left > 0, v.state.Seq != seq || (failed == nil) != (v.err == nil)
	case left > 0:
		percent := int(100 * max(0, size-left) / max(1, size))
		changed = v.state == nil && percent != v.percent
		v.percent = percent
		return true, changed
	}
	v.state = v.reader.State
	v.agents, v.unread, v.lanes, v.listedAt = nil, nil, nil, time.Time{}
	v.processes, v.ended, v.plan = nil, map[string]bool{}, nil
	return false, true
}

// fileSize is of a regular file: a path from an agent's files could name a pipe,
// and reading it would never end.
func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("not a file")
	}
	return info.Size(), nil
}

// brief names only the file of a path, since the pane shows it.
func brief(path string, err error) error {
	if failed, ok := errors.AsType[*fs.PathError](err); ok {
		err = failed.Err
	}
	return fmt.Errorf("%s: %w", filepath.Base(path), err)
}

func (v *view) turnRuns() bool {
	return v.state != nil && v.state.Turn.At != 0 && v.state.Turn.MS == nil
}

type subagent struct {
	*transcript.Agent
	found  agent.Subagent
	since  int64 // when it was first listed
	reader *transcript.AgentReader
	pruned bool
}

// agentsDue says whether to look for subagents now: at each poll while something
// runs or the transcript grows, else seldom.
func (v *view) agentsDue(working bool) bool {
	return working || v.turnRuns() || v.state.Seq != v.listedSeq || time.Since(v.listedAt) >= agentsAgain ||
		slices.ContainsFunc(v.agents, func(a *subagent) bool { return !a.Finished })
}

// finishedIDs are the subagents that need no more reading. A team member can get
// more work.
func (v *view) finishedIDs() map[string]bool {
	done := map[string]bool{}
	for _, a := range v.agents {
		if a.Finished && a.Teammate == "" {
			done[a.ID] = true
		}
	}
	for _, a := range v.agents { // two runs of Pi can have the same ID
		if !a.Finished {
			delete(done, a.ID)
		}
	}
	return done
}

// list takes the subagents that the adapter found, to be read by readAgent.
func (v *view) list(found []agent.Subagent) {
	v.listedAt, v.listedSeq = time.Now(), v.state.Seq
	for _, f := range found {
		i := slices.IndexFunc(v.agents, func(a *subagent) bool {
			return a.ID == f.ID && (a.found.Transcript == f.Transcript || a.found.Transcript == "" || f.Transcript == "")
		})
		if i < 0 {
			i = len(v.agents)
			v.agents = append(v.agents, &subagent{Agent: transcript.NewAgent(f.ID, string(v.kind)), since: v.listedAt.Unix()})
		}
		a := v.agents[i]
		f.Transcript = cmp.Or(f.Transcript, a.found.Transcript)
		a.found = f
		if a.Finished && f.Teammate == "" && v.finished(a) {
			continue
		}
		if a.pruned {
			*a = subagent{Agent: transcript.NewAgent(f.ID, string(v.kind)), found: f, since: v.listedAt.Unix()}
		}
		a.Type, a.Teammate = f.Type, f.Teammate
		a.Description = cmp.Or(f.Description, v.state.AgyRoles[f.ID])
		if !slices.Contains(v.unread, a) {
			v.unread = append(v.unread, a)
		}
	}
}

// finished follows Claude's mark, or what a Codex parent's transcript says last.
// A team member is done once it has reported and nothing came after, or it has
// been quiet since.
func (v *view) finished(a *subagent) bool {
	if name := a.found.Teammate; name != "" {
		reported, ok := v.state.TeammateReport[name]
		return ok && (reported >= a.Last-1 || time.Now().Unix()-a.Last > agentsQuiet)
	}
	status := v.state.SubagentStatus[a.ID]
	return a.found.Finished || status == "completed" || status == "interrupted"
}

// readAgent reads the next part of one subagent's transcript, up to 1 MiB. One
// that can't be read is shown as far as it got.
func (v *view) readAgent() {
	a := v.unread[0]
	if path := a.found.Transcript; path != "" {
		if a.reader == nil {
			a.reader = transcript.NewAgentReader(path, a.Agent)
		}
		_, err := fileSize(path)
		var left int64
		if err == nil {
			left, err = a.reader.Read(&v.state.Gate)
		}
		if err == nil && left > 0 {
			return
		}
	}
	v.unread = v.unread[1:]
	if a.Finished = v.finished(a); a.Finished {
		clear(a.Calls)
	} else if a.Last == 0 && a.Teammate == "" {
		a.Last = a.since // or one that crashed before its first line would run forever
	}
	if len(v.unread) == 0 {
		v.arrange()
	}
}

// arrange makes the lanes, and forgets all but the name of old finished subagents.
func (v *view) arrange() {
	var done []*subagent
	for _, a := range v.agents {
		if a.Finished && a.Teammate == "" && !a.pruned {
			done = append(done, a)
		}
	}
	slices.SortStableFunc(done, func(a, b *subagent) int {
		return cmp.Compare(cmp.Or(b.Last, b.Start), cmp.Or(a.Last, a.Start))
	})
	for _, a := range done[min(len(done), agentsKept):] {
		a.Agent, a.reader, a.pruned = &transcript.Agent{ID: a.ID, Finished: true}, nil, true
	}
	v.lanes = nil
	for _, a := range v.agents {
		if !a.pruned {
			v.lanes = append(v.lanes, a.Agent)
		}
	}
	slices.SortStableFunc(v.lanes, func(a, b *transcript.Agent) int { return cmp.Compare(a.Start, b.Start) })
}

// openTasks are the background tasks whose shell may still run.
func (v *view) openTasks() map[string]transcript.BackgroundTask {
	open := maps.Clone(v.state.TasksBG)
	maps.DeleteFunc(open, func(id string, _ transcript.BackgroundTask) bool { return v.ended[id] })
	return open
}

// matchTasks finds the open tasks that have a live shell under the agent's PID.
// One without a shell has ended, also when its notice never comes, or ps would
// run forever.
func (v *view) matchTasks(pid int, running map[int]agent.Process) {
	now := time.Now().Unix()
	open := v.openTasks()
	// Without the ended ones, which could take the shell of another task.
	tasks := transcript.State{TasksBG: open}
	v.processes = tasks.RunningTasks(now, sessiontab.ShellAges(pid, running, now))
	for _, task := range v.processes {
		delete(open, task.ID)
	}
	for id, task := range open {
		if task.Expires != 0 && now > task.Expires || now-task.At > taskGrace {
			v.ended[id] = true
		}
	}
}

// liveProcesses leaves out what waits for a Hub agent, and what ended since the
// last ps.
func (v *view) liveProcesses() []transcript.BackgroundTask {
	var live []transcript.BackgroundTask
	for _, task := range v.processes {
		if _, open := v.state.TasksBG[task.ID]; open && !task.Hub {
			live = append(live, task)
		}
	}
	return live
}

func (v *view) planView(root string, working bool) *transcript.PlanView {
	now := time.Now()
	var running []*transcript.Agent
	for _, a := range v.lanes {
		if sessiontab.AgentRunning(a, now) {
			running = append(running, a)
		}
	}
	return v.state.PlanView(root, running, working, now.Unix())
}
