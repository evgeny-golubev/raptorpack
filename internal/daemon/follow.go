package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	sendEvery   = 200 * time.Millisecond
	readWorking = 200 * time.Millisecond // the transcript, while the agent works
	readIdle    = time.Second
	talkWait    = time.Second     // between two readings of the conversation
	pollEvery   = 2 * time.Second // the rest
	sourceLimit = 5 * time.Second // of one reading in the background
	firstLook   = time.Second     // to find a new agent's session before it's shown without

	talkThreads = 20 // the latest, for CHAT
	hubOutputs  = 5  // the latest that ended or are oneshots running, of each agent: AGENTS shows no more
)

var snapshotLimit = wire.MaxLine - 1024 // with room for the rest of its line; smaller in a test

// follower keeps the snapshot of one window up to date. It reads nothing while
// the window isn't shown.
type follower struct {
	model    *model
	talk     *talk
	from     *sources
	window   string // the tab's ID
	settings func() config.Config
	send     func(snapshot json.RawMessage)
	woken    chan struct{}
	routines *routineView
	asks     *questions // nil in most tests

	mu       sync.Mutex
	pinned   string // a block ID, or empty to follow the focus
	pinFocus string // the tab's focused pane when it was pinned, or focusKept for a passing float
	// shownChanges are those in the last snapshot, for the diff of a file in it.
	shownChanges *changes.Data

	// Only the goroutine of run touches these.
	tab     tab
	members map[string]*member // by block ID
	shown   *member            // stays after its agent has left, until there is another one
	shownAt time.Time          // when it was selected
	busy    map[job]bool
	done    chan func()
	pollAt  time.Time
	readAt  time.Time
	sentAt  time.Time // when sent was last compared
	sent    []byte
	turn    int64 // when the running turn in sent began, or 0
	dirty   bool

	sentSettings []config.Item
	sentRoutines []sessiontab.Routine
	sentAsk      *sessiontab.Ask
	sentPilots   map[string]autopilotShown

	said      tabTalk
	saidAt    time.Time           // when it was last read
	news      <-chan struct{}     // closed once it may have changed since. Nil when it has to be read
	places    map[string]runPlace // of the open panes of Hub runs, by block ID
	focusKept string              // the last focused pane that isn't a passing float
}

// tabTalk is what a tab shows of its conversation.
type tabTalk struct {
	sessiontab.Talk
	members []threads.Member // the tab's, without those gone
	asked   map[string]int   // open requests to the agents here, by block ID
	runs    []tabRun         // those of its agents, oldest first
}

// memberNames gives each agent its name in the conversation, by block ID. One without
// a name, such as a Hub oneshot or an agent that the conversation doesn't know yet,
// shows the next number of its kind after the tab's members.
func memberNames(members []threads.Member, agents []wire.AgentPane) map[string]string {
	names, last := map[string]string{}, map[string]int{}
	for _, m := range members {
		last[m.Agent] = max(last[m.Agent], m.Number)
		if m.State == threads.Here {
			names[m.Block] = m.Name
		}
	}
	for _, p := range agents {
		if names[p.BlockID] != "" {
			continue
		}
		// A Hub agent's name waits in its pane until the conversation finds it there.
		i := slices.IndexFunc(members, func(m threads.Member) bool { return m.Block == p.BlockID && m.Agent == p.Agent })
		if i >= 0 {
			names[p.BlockID] = members[i].Name
			continue
		}
		last[p.Agent]++
		names[p.BlockID] = fmt.Sprintf("%s-%d", p.Agent, last[p.Agent])
	}
	return names
}

// openTo counts the open requests to each member that is in its pane, by block ID.
func openTo(members []threads.Member, open []threads.Request) map[string]int {
	asked := map[string]int{}
	for _, m := range members {
		if m.State != threads.Here {
			continue
		}
		for _, r := range open {
			if r.Member == m.ID {
				asked[m.Block]++
			}
		}
	}
	return asked
}

// tabRun is a Hub run that an agent in the tab opened, or that runs in the tab.
type tabRun struct {
	sessiontab.Run
	opener  string // a block ID
	session string // Rex's
}

type runPlace struct{ docked, minimized bool }

// member is one run of an agent in the tab.
type member struct {
	pane     wire.AgentPane
	since    time.Time
	looked   bool           // the adapter has answered
	session  *agent.Session // the last one it found
	err      error
	failures int // in a row
	git      gitState
	folders  []string  // of its repository, for the routines there
	view     *view     // nil before its first transcript
	readAt   time.Time // when to read on in it, while another member is shown

	changes      *changes.Data // nil while the Changes tab is off, or before the first reading
	prLookup     changes.Lookup
	changesAt    time.Time // when they were last read
	changesSeq   int       // of the turn then
	changesEdits int
}

// job is a reading in the background, of which a member has one of each kind at
// a time. The conversation's has no member.
type job struct {
	member *member
	what   string
}

// newFollower is for the window with this ID. settings gives the daemon's
// last loaded ones; send gets each new snapshot.
func newFollower(m *model, t *talk, from *sources, window string, settings func() config.Config, send func(snapshot json.RawMessage)) *follower {
	return &follower{
		model: m, talk: t, from: from, window: window, settings: settings, send: send, woken: make(chan struct{}, 1),
		members: map[string]*member{}, busy: map[job]bool{}, done: make(chan func()),
	}
}

// pin shows this member whichever pane has focus, until it leaves the tab or the
// tab's focus moves to a pane that isn't a passing float. An empty ID follows the focus again.
func (f *follower) pin(block string) {
	f.mu.Lock()
	f.pinned, f.pinFocus = block, f.model.window(f.window).focused
	f.mu.Unlock()
	wake(f.woken)
}

// run follows until ctx ends.
func (f *follower) run(ctx context.Context) {
	defer f.model.watch(f.woken)()
	for ctx.Err() == nil {
		var next <-chan time.Time
		if at := f.step(ctx); !at.IsZero() {
			next = time.After(time.Until(at))
		}
		select {
		case <-ctx.Done():
		case <-f.woken:
		case <-f.news:
			f.news = nil
		case apply := <-f.done:
			apply()
		case <-next:
		}
	}
}

// step does what is due and returns when it has to be called again, or zero when
// only a change of the tab matters. It reads at most one part of each
// transcript that it follows.
func (f *follower) step(ctx context.Context) time.Time {
	now := time.Now()
	f.look(ctx, now)
	ask, _ := f.shownAsk()
	f.dirty = f.dirty || !reflect.DeepEqual(config.Items(f.settings()), f.sentSettings) ||
		!slices.Equal(f.shownRoutines(), f.sentRoutines) || !reflect.DeepEqual(ask, f.sentAsk) ||
		!reflect.DeepEqual(f.autopilots(), f.sentPilots)
	if !f.tab.active {
		if f.sent == nil {
			f.publish() // the Lua block counts a missing file as no daemon
		}
		return time.Time{}
	}
	if !now.Before(f.pollAt) {
		f.pollAt = now.Add(pollEvery)
		for _, m := range f.members {
			f.findSession(ctx, m)
		}
		f.findPlaces(ctx) // nobody tells when the user moves a float
		if slices.ContainsFunc(f.said.runs, runningOneshot) {
			f.news = nil // its output grows, and nobody tells
		}
	}
	next := earlier(f.pollAt, f.readTalk(ctx, now))
	if m := f.shown; m != nil && m.view != nil {
		next = earlier(next, f.read(ctx, m, now))
	}
	for _, m := range f.members {
		if m != f.shown && m.view != nil && agent.IsHub(m.pane.Label) {
			next = earlier(next, f.readReports(m, now))
		}
	}
	if f.dirty {
		if at := f.sendAt(); at.After(time.Now()) {
			next = earlier(next, at)
		} else {
			f.publish()
		}
	}
	return next
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// look takes over what the model knows of the tab, and chooses the member to show.
func (f *follower) look(ctx context.Context, now time.Time) {
	before := f.tab
	// With the pin, so that a pin made after this reading isn't checked against
	// a focus older than its own.
	f.mu.Lock()
	f.tab = f.model.window(f.window)
	if f.tab.id != before.id {
		f.members, f.shown = map[string]*member{}, nil
		f.said, f.saidAt, f.news, f.places = tabTalk{}, time.Time{}, nil, nil
		f.focusKept = ""
	}
	if f.passingFloat(f.pinFocus) {
		f.pinFocus = f.focusKept // the focus going back there keeps the pin
	}
	pinned, pinFocus := f.pinned, f.pinFocus
	f.mu.Unlock()
	// Focus on a float that the sidecar opened doesn't move the details.
	float := f.passingFloat(f.tab.focused)
	if !float {
		f.focusKept = f.tab.focused
	}
	if !f.tab.active {
		for _, m := range f.members {
			if m != f.shown {
				m.view = nil // it can be large, and is read again when needed
			}
		}
		return
	}
	if !before.active || f.tab.id != before.id {
		f.pollAt, f.readAt, f.dirty = now, now, true
	}
	f.dirty = f.dirty || f.tab.label != before.label

	members, list := map[string]*member{}, []sessiontab.Member{}
	for _, p := range f.tab.agents {
		if helperPane(p.Label) {
			continue
		}
		m := f.members[p.BlockID]
		if m == nil || m.pane.Agent != p.Agent || m.pane.PID != p.PID || m.pane.Started != p.Started {
			m = &member{since: now}
			f.pollAt, f.dirty = now, true
		}
		if m.pane.State != p.State {
			f.dirty = true
			if m == f.shown {
				f.readAt = now
			}
		}
		m.pane = p
		members[p.BlockID] = m
		list = append(list, sessiontab.Member{Block: p.BlockID})
	}
	f.dirty = f.dirty || len(members) != len(f.members)
	f.members = members

	last := ""
	if f.shown != nil {
		last = f.shown.pane.BlockID
	}
	want := pinned
	if f.tab.focused != pinFocus && !float {
		want = ""
	}
	chosen := sessiontab.Select(list, want, f.focusKept, last)
	f.mu.Lock()
	if (want != pinned || chosen != want) && f.pinned == pinned && f.pinFocus == pinFocus {
		f.pinned = "" // a newer pin waits for the next look
	}
	f.mu.Unlock()
	if m := members[chosen]; m != nil && m != f.shown {
		f.shown, f.shownAt, f.readAt, f.dirty = m, now, now, true
		f.gather(ctx, m)
	}
}

// passingFloat is whether the pane is a question's float, or a Hub run's that isn't docked,
// as far as is known. The user only passes through it.
func (f *follower) passingFloat(block string) bool {
	label := ""
	if i := slices.IndexFunc(f.tab.panes, func(p paneInfo) bool { return p.block == block }); i >= 0 {
		label = f.tab.panes[i].label
	} else if i := slices.IndexFunc(f.tab.agents, func(p wire.AgentPane) bool { return p.BlockID == block }); i >= 0 {
		label = f.tab.agents[i].Label
	}
	return strings.HasPrefix(label, questionFormPrefix) || agent.IsHub(label) && !f.places[block].docked
}

// readTalk reads the tab's conversation when it may have changed, which a change of any
// agent's state also counts as. It returns when to call it again.
func (f *follower) readTalk(ctx context.Context, now time.Time) time.Time {
	j := job{what: "conversation"}
	if f.news != nil || f.busy[j] {
		return f.pollAt
	}
	if at := f.saidAt.Add(talkWait); at.After(now) {
		return at
	}
	f.saidAt, f.news = now, f.talk.next()
	tab := f.tab.id
	var panes []string
	for _, p := range f.tab.agents {
		panes = append(panes, p.BlockID)
	}
	if f.shown != nil { // also after its agent has left
		panes = append(panes, f.shown.pane.BlockID)
	}
	f.start(ctx, j, sourceLimit, func(limited context.Context) func() {
		said, err := f.talk.inTab(limited, tab, panes)
		return func() {
			if f.tab.id != tab {
				return
			}
			if err != nil {
				said, f.news = f.said, nil
				said.Error = reason(err)
			}
			f.dirty = f.dirty || !reflect.DeepEqual(said, f.said)
			f.said = said
			f.findPlaces(ctx)
		}
	})
	return f.pollAt
}

// findPlaces asks Rex where the panes of the Hub runs are.
func (f *follower) findPlaces(ctx context.Context) {
	i := slices.IndexFunc(f.said.runs, func(r tabRun) bool { return r.Block != "" })
	api := f.model.connection()
	if i < 0 || api == nil || !f.tab.active {
		return
	}
	tab, session := f.tab.id, f.said.runs[i].session
	f.start(ctx, job{what: "places"}, sourceLimit, func(limited context.Context) func() {
		var view rex.View
		_, err := api.Call(limited, "session.view", map[string]any{"session_id": session}, &view)
		places := map[string]runPlace{}
		for _, w := range view.Windows {
			for _, l := range w.Layers {
				for _, b := range l.Blocks {
					places[b.BlockID] = runPlace{l.Kind == rex.LayerTiled, l.State == "minimized"}
				}
			}
		}
		return func() {
			if err != nil || f.tab.id != tab {
				return
			}
			maps.DeleteFunc(places, func(block string, _ runPlace) bool {
				return !slices.ContainsFunc(f.said.runs, func(r tabRun) bool { return r.Block == block })
			})
			f.dirty = f.dirty || !maps.Equal(places, f.places)
			f.places = places
		}
	})
}

// inTab reads what the tab with Rex's ID shows, with the Hub runs of these panes. It is
// empty while the tab isn't known yet.
func (t *talk) inTab(ctx context.Context, id string, panes []string) (tabTalk, error) {
	said := tabTalk{asked: map[string]int{}}
	if t.broken != nil {
		said.Error = "Not available: run raptorpack who" // it prints the long reason
		return said, nil
	}
	tab, err := t.threads.TabOf(ctx, id)
	if err != nil || tab.ID == 0 {
		return said, err
	}
	user := threads.Caller{Author: threads.User, Tab: tab.ID}
	latest, err := t.threads.Latest(ctx, user, 0, talkThreads)
	if err != nil {
		return said, err
	}
	said.SetChat(latest)
	members, err := t.threads.Members(ctx, tab.ID)
	if err != nil {
		return said, err
	}
	open, err := t.threads.OpenRequests(ctx, tab.ID)
	if err != nil {
		return said, err
	}
	said.members, said.asked = members, openTo(members, open)
	for _, r := range open {
		if r.State != threads.Held || len(said.Held) == sessiontab.MaxHeld {
			continue
		}
		about, err := t.threads.ReadRequest(ctx, user, r.ID)
		if err != nil {
			return said, err
		}
		said.Held = append(said.Held, sessiontab.NewHeld(r, about.Posts))
	}
	said.runs, err = t.runsOf(ctx, tab.ID, panes)
	return said, err
}

// runsOf gives the Hub runs that were opened from these panes or run in them.
func (t *talk) runsOf(ctx context.Context, tab int64, panes []string) ([]tabRun, error) {
	all := hub.NewRuns(t.store, filepath.Dir(t.answerFile("")))
	found, err := all.Beside(ctx, tab)
	instance := t.model.status().Rex.InstanceID
	var runs []tabRun
	withOutput := map[string]int{} // by the pane that opened them, with the running oneshots
	for _, run := range slices.Backward(found) {
		if run.Instance != instance {
			run.Block = "" // after a restart of Rex it can be another program's
		}
		if !slices.Contains(panes, run.OpenerBlock) && !slices.Contains(panes, run.Block) {
			continue
		}
		saved, answer := "", false
		if run.Mode != hub.Partner && (run.Status != hub.Running || run.Mode == hub.Oneshot) {
			if withOutput[run.OpenerBlock]++; withOutput[run.OpenerBlock] <= hubOutputs {
				file, err := os.Stat(t.answerFile(run.ID))
				// A running oneshot's answer isn't one yet, so its last line shows how far it got.
				saved, answer = all.Saved(run), run.Status != hub.Running && err == nil && file.Mode().IsRegular() && file.Size() > 0
			}
		}
		runs = append(runs, tabRun{sessiontab.NewRun(run, saved, answer), run.OpenerBlock, run.Session})
	}
	slices.Reverse(runs)
	return runs, err
}

// The labels of v2's floats.
const (
	viewLabel      = "View: "
	diffLabel      = "Diff: "
	settingsLabel  = "RaptorPack: Settings"
	dashboardLabel = "Agent Dashboard"
)

// helperPane tells the panes that never count as an agent's, whatever runs there.
func helperPane(label string) bool {
	return label == pondLabel || label == dashboardLabel || label == settingsLabel || slices.ContainsFunc(
		[]string{sidecarLabel, diffLabel, viewLabel}, func(prefix string) bool { return strings.HasPrefix(label, prefix) })
}

// start reads something without holding up the pane, unless the last reading of it
// still goes on. What read returns then runs in the goroutine of run.
func (f *follower) start(ctx context.Context, j job, limit time.Duration, read func(context.Context) func()) {
	if f.busy[j] {
		return
	}
	f.busy[j] = true
	go func() {
		limited, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		apply := read(limited)
		select {
		case f.done <- func() { delete(f.busy, j); apply() }:
		case <-ctx.Done():
		}
	}()
}

func (f *follower) findSession(ctx context.Context, m *member) {
	kind := agent.Kind(m.pane.Agent)
	pane := agent.Pane{
		Identity: agent.Identity{Kind: kind, PID: m.pane.PID, Started: m.pane.Started},
		Folder:   m.pane.Folder, Title: m.pane.Title,
	}
	f.start(ctx, job{m, "session"}, sourceLimit, func(limited context.Context) func() {
		var found *agent.Session
		var err error
		if adapter := f.from.adapters[kind]; adapter != nil {
			found, err = adapter.Session(limited, pane)
		}
		return func() { f.foundSession(ctx, m, found, err) }
	})
}

func (f *follower) foundSession(ctx context.Context, m *member, found *agent.Session, err error) {
	problem := m.problem()
	if m.err = err; err != nil {
		m.failures++
	} else {
		m.failures = 0
		f.dirty = f.dirty || !reflect.DeepEqual(found, m.session)
		m.session = found
		// Without any session the old one stays: an adapter that can't tell which one
		// it is also finds none.
		if found != nil && found.Transcript == "" && m.view != nil && m.view.session != found.ID {
			m.view = nil // a new one, as after /clear, before its first message
		}
		if found != nil && found.Transcript != "" && (m.view == nil || m.view.path != found.Transcript) {
			m.view = newView(agent.Kind(m.pane.Agent), found)
			if m == f.shown {
				f.readAt = time.Time{}
			}
		}
	}
	f.dirty = f.dirty || !m.looked || m.problem() != problem
	m.looked = true
	if m == f.shown && f.tab.active {
		f.gather(ctx, m)
	}
}

// problem is why the member's files can't be read. A single failure can be a
// short lock of a database, so the session from before it stays.
func (m *member) problem() string {
	err := m.err
	if m.failures == 1 && m.session != nil {
		err = nil
	}
	what := ""
	if v := m.view; err == nil && v != nil {
		if err = v.err; err == nil && v.agentsFailed > 1 {
			what, err = "subagents: ", v.agentsErr
		}
	}
	if err == nil {
		return ""
	}
	return what + reason(err)
}

func reason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "that took too long"
	}
	return err.Error()
}

func (m *member) folder() string {
	if m.session != nil && m.session.Folder != "" {
		return m.session.Folder
	}
	return m.pane.Folder
}

func (m *member) working() bool { return m.session != nil && m.session.State == agent.Working }

// gather reads what is shown of the selected member beside its transcript. It
// follows each reading of its session, so every 2 seconds.
func (f *follower) gather(ctx context.Context, m *member) {
	if folder := m.folder(); filepath.IsAbs(folder) {
		old := m.git
		f.start(ctx, job{m, "git"}, sourceLimit, func(limited context.Context) func() {
			state := f.from.gitState(limited, old, folder)
			folders := repoFolders(state)
			return func() {
				f.dirty = f.dirty || state != m.git
				m.git, m.folders = state, folders
			}
		})
	}
	f.readChanges(ctx, m)

	v, found := m.view, m.session
	if v == nil || v.state == nil {
		return
	}
	plan := v.planView(cmp.Or(m.git.root, m.folder()), m.working())
	f.dirty = f.dirty || !reflect.DeepEqual(plan, v.plan)
	v.plan = plan

	state := v.state
	current := func() bool { return m.view == v && v.state == state }
	adapter := f.from.adapters[agent.Kind(m.pane.Agent)]
	if adapter != nil && found != nil && found.Transcript == v.path && v.agentsDue(m.working()) {
		done := v.finishedIDs()
		f.start(ctx, job{m, "subagents"}, sourceLimit, func(limited context.Context) func() {
			subagents, err := adapter.Subagents(limited, found, done)
			return func() {
				if !current() {
					return
				}
				problem := m.problem()
				if v.agentsErr = err; err != nil {
					v.agentsFailed++
				} else {
					v.agentsFailed = 0
					v.list(subagents)
				}
				f.dirty = f.dirty || m.problem() != problem
			}
		})
	}
	if m.pane.PID != 0 && len(v.openTasks()) > 0 {
		f.start(ctx, job{m, "processes"}, sourceLimit, func(limited context.Context) func() {
			running, err := f.from.allProcesses(limited)
			return func() {
				if err != nil || !current() {
					return
				}
				before := v.processes
				v.matchTasks(m.pane.PID, running)
				f.dirty = f.dirty || !slices.Equal(before, v.processes)
			}
		})
	}
}

// read reads on in the member's transcript when that is due, else in one of its
// subagents', and returns when to read again.
func (f *follower) read(ctx context.Context, m *member, now time.Time) time.Time {
	v := m.view
	if now.Before(f.readAt) {
		if len(v.unread) == 0 {
			return f.readAt
		}
		v.readAgent()
		f.dirty = true
	} else {
		state := v.state
		more, changed := v.read()
		f.dirty = f.dirty || changed
		if v.state != state {
			f.gather(ctx, m)
		}
		every := readIdle
		switch {
		case more:
			every = 0
		case v.turnRuns() || m.working() || m.pane.State == rex.PaneWorking:
			every = readWorking
		}
		f.readAt = now.Add(every)
	}
	f.readChanges(ctx, m)
	if len(v.unread) > 0 {
		return now
	}
	return f.readAt
}

// readReports reads on in the transcript of a Hub agent that isn't shown, only for what it
// reports, and returns when to read again.
func (f *follower) readReports(m *member, now time.Time) time.Time {
	if now.Before(m.readAt) {
		return m.readAt
	}
	before, _ := f.withReports(m)
	more, _ := m.view.read()
	after, _ := f.withReports(m)
	f.dirty = f.dirty || after != before
	if m.readAt = now.Add(readIdle); more {
		m.readAt = now
	}
	return m.readAt
}

// sendAt is when a change may go out: at most 5 times a second, but the end of a
// turn at once, and an agent that just appeared once its session is known.
func (f *follower) sendAt() time.Time {
	at := f.sentAt.Add(sendEvery)
	m := f.shown
	if m == nil {
		return at
	}
	if first := m.since.Add(firstLook); !m.looked && first.After(at) {
		return first
	}
	if v := m.view; f.turn != 0 && v != nil && v.state != nil && v.state.Turn.At == f.turn && v.state.Turn.MS != nil {
		return time.Time{}
	}
	return at
}

func (f *follower) publish() {
	f.dirty, f.sentAt = false, time.Now()
	s := f.snapshot()
	f.sentSettings, f.sentRoutines, f.sentAsk = s.Settings, s.Routines, s.Ask
	// At once, since the Snapshot shares lists that the next reading changes.
	data, err := json.Marshal(s)
	if err != nil {
		f.model.log.Error("snapshot not sent", "window", f.window, "err", err)
		return
	}
	f.turn = 0
	if s.Turn.MS == nil {
		f.turn = s.Turn.At
	}
	size := len(data)
	if size > snapshotLimit {
		// The limits of a Snapshot leave out IDs, which come from the agents' files.
		data, _ = json.Marshal(sessiontab.Snapshot{ // all that can fail was encoded above
			Selected: s.Selected, Agent: s.Agent, Error: "this session has too much to show", Settings: s.Settings,
		})
	}
	if slices.Equal(data, f.sent) {
		return
	}
	if size > snapshotLimit {
		f.model.log.Warn("snapshot too large", "window", f.window, "bytes", size)
	}
	f.sent = data
	f.send(data)
}

// unnamedTab is Rex's own label for one.
var unnamedTab = regexp.MustCompile(`^Window [0-9A-Fa-f]+$`)

func (f *follower) snapshot() sessiontab.Snapshot {
	var s sessiontab.Snapshot
	if !unnamedTab.MatchString(f.tab.label) {
		s.Tab = f.tab.label
	}
	var here []wire.AgentPane
	for _, p := range f.tab.agents {
		if f.members[p.BlockID] != nil {
			here = append(here, p)
		}
	}
	names := memberNames(f.said.members, here)
	f.sentPilots = f.autopilots()
	for _, p := range here {
		m := f.members[p.BlockID]
		shown, _ := f.withReports(m)
		shown.Name, shown.Asked = names[p.BlockID], f.said.asked[p.BlockID]
		shown.Hub = agent.IsHub(p.Label)
		shown.Asks = m == f.shown && m.asks()
		shown.Autopilot = f.sentPilots[p.BlockID].on
		s.Autopilot = s.Autopilot || m == f.shown && shown.Autopilot
		s.Members = append(s.Members, shown)
	}
	s.Talk = f.said.Talk
	s.Settings = config.Items(f.settings())
	m := f.shown
	s.Runs, s.Routines = f.shownRuns(), f.shownRoutines()
	if m != nil && f.changesOn() {
		s.Changes = m.changes
	}
	f.mu.Lock()
	f.shownChanges = s.Changes
	f.mu.Unlock()
	if m == nil {
		return s
	}

	var state *transcript.State
	v := m.view
	if v != nil {
		state = v.state
	}
	s.Error = m.problem()
	s.Fill(m.session, state)
	s.SetAsk(f.shownAsk())
	s.AddGiven(f.sentPilots[m.pane.BlockID].given)
	s.Selected, s.Agent = m.pane.BlockID, agent.Kind(m.pane.Agent)
	if m.session != nil {
		s.Session = m.session.ID
	}
	if root := cmp.Or(m.git.root, m.folder()); s.Tab == "" && root != "" {
		s.Tab = filepath.Base(root)
	}
	s.Branch = cmp.Or(m.git.branch, s.Branch)
	s.Worktree, s.Repo = m.git.worktree, m.git.repo
	switch {
	case v == nil:
	case state == nil:
		percent := v.percent
		s.Reading = &percent
	default:
		s.Plan, s.Agents, s.Processes = v.plan, v.lanes, v.liveProcesses()
	}
	return s
}

// shownRuns are for AGENTS those of the selected agent, and for MEMBERS those in its
// panes. A partner, or a running interactive run that is a member, shows in MEMBERS only.
func (f *follower) shownRuns() []sessiontab.Run {
	shown := ""
	if f.shown != nil {
		shown = f.shown.pane.BlockID
	}
	var runs []sessiontab.Run
	for _, r := range f.said.runs {
		place, open := f.places[r.Block]
		in := f.members[r.Block]
		if run, ok := shownRun(r, shown, in, place, open); ok {
			if in != nil && run.Running() {
				if reports, known := f.withReports(in); known { // as MEMBERS has them
					run.Stage, run.Result = reports.Stage, reports.Result
				}
			}
			runs = append(runs, run)
		}
	}
	return runs
}

// shownRun is a run as the agent in the pane shown sees it, with in the member in the
// run's pane, if any. It is false when the run shows neither in AGENTS nor in MEMBERS.
func shownRun(r tabRun, shown string, in *member, place runPlace, open bool) (sessiontab.Run, bool) {
	r.External = shown != "" && r.opener == shown && r.Kind != hub.Partner && (r.Kind == hub.Oneshot || in == nil || !r.Running())
	if in == nil && !r.External {
		return sessiontab.Run{}, false
	}
	r.Open, r.Docked, r.Minimized = open, place.docked, place.minimized
	r.Blocked = in != nil && (in.snapshot().State == rex.PaneBlocked || in.session != nil && in.session.State == agent.Blocked)
	return r.Run, true
}

// shownRoutines are those in the repository of the selected agent.
func (f *follower) shownRoutines() []sessiontab.Routine {
	if f.shown == nil {
		return nil
	}
	return f.routines.inside(f.shown.folders)
}

// shownAsk is the held question of the selected agent, with the texts of all its questions.
func (f *follower) shownAsk() (*sessiontab.Ask, []string) {
	if f.shown == nil {
		return nil, nil
	}
	return f.asks.ask(processIn(f.shown.pane))
}

// autopilots is Autopilot of the agents in the tab and of the one shown, by block ID.
func (f *follower) autopilots() map[string]autopilotShown {
	pilots := map[string]autopilotShown{}
	if f.shown != nil {
		pilots[f.shown.pane.BlockID] = f.asks.autopilotOf(processIn(f.shown.pane))
	}
	for block, m := range f.members {
		pilots[block] = f.asks.autopilotOf(processIn(m.pane))
	}
	return pilots
}

func runningOneshot(r tabRun) bool { return r.Kind == hub.Oneshot && r.Running() }

// asks is as on the Dashboard, where a question that only the session tells counts as blocked.
func (m *member) asks() bool {
	return m.view != nil && m.view.state != nil && (m.session == nil || m.session.State != agent.Blocked) &&
		dashboard.Asks(m.view.state, m.snapshot().State)
}

// withReports is m.snapshot with what its agent reports. known is false while its
// transcript isn't read.
func (f *follower) withReports(m *member) (shown sessiontab.Member, known bool) {
	shown = m.snapshot()
	if m.view == nil || m.view.state == nil || m != f.shown && !agent.IsHub(m.pane.Label) {
		return shown, false
	}
	shown.Stage, shown.Result = sessiontab.Reports(m.view.state, shown.State)
	return shown, true
}

func (m *member) snapshot() sessiontab.Member {
	shown := sessiontab.Member{Block: m.pane.BlockID, Agent: agent.Kind(m.pane.Agent), State: m.pane.State}
	if found := m.session; found != nil {
		shown.Title, shown.Effort, shown.Used = found.Title, found.Effort, found.Used
		shown.Model = ui.ModelName(cmp.Or(strings.TrimSpace(found.ModelLabel), strings.TrimSpace(found.Model)))
		if shown.State == rex.PaneUnknown && found.State != agent.Unknown {
			shown.State = string(found.State) // the same words
		}
	}
	return shown
}
