package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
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
	hubOutputs  = 5  // the latest that ended, of each agent: AGENTS shows no more
)

var snapshotLimit = wire.MaxLine - 1024 // with room for the rest of its line; smaller in a test

// follower keeps one Session pane up to date. It reads nothing while the pane's
// tab isn't shown.
type follower struct {
	model *model
	talk  *talk
	from  *sources
	block string // the pane's
	send  func(event string, data json.RawMessage)
	woken chan struct{}

	plugins *pluginTabs

	mu     sync.Mutex
	pinned string // a block ID, or empty to follow the focus

	// Only the goroutine of run touches these.
	tab     tab
	hidden  bool               // as the pane knows it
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

	said   tabTalk
	saidAt time.Time           // when it was last read
	news   <-chan struct{}     // closed once it may have changed since. Nil when it has to be read
	places map[string]runPlace // of the open panes of Hub runs, by block ID

	// The last turn for the plugins, which is only made again when turnKey changes.
	turnKey   turnKey
	turnFiles []plugin.TurnFile
}

type turnKey struct {
	state      *transcript.State
	seq, edits int
	cwd, root  string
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
	view     *view // nil before its first transcript
}

// job is a reading in the background, of which a member has one of each kind at
// a time. The conversation's has no member.
type job struct {
	member *member
	what   string
}

// newFollower is for the pane with this block ID. send gets the pane's events and
// must not wait.
func newFollower(m *model, t *talk, from *sources, plugins *plugins, ui *uiState, block string, send func(event string, data json.RawMessage)) *follower {
	f := &follower{
		model: m, talk: t, from: from, block: block, send: send, woken: make(chan struct{}, 1),
		members: map[string]*member{}, busy: map[job]bool{}, done: make(chan func()),
	}
	f.plugins = plugins.open(block, send, f.woken)
	f.plugins.info = newTabInfo(m, from, ui, f.woken)
	return f
}

// handleSession adds the Session pane's methods.
func handleSession(s *server, m *model, t *talk, from *sources, plugins *plugins, ui *uiState) {
	s.handleInOrder(wire.MethodSessionFollow, func(ctx context.Context, c *client, _ json.RawMessage) (any, *wire.Error) {
		if c.hello.Block == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "only a Rex pane can follow a session"}
		}
		if c.follower == nil {
			f := newFollower(m, t, from, plugins, ui, c.hello.Block, c.sendEvent)
			c.follower = f
			c.calls.Go(func() { f.run(ctx) })
		}
		return wire.SessionFollowed{Folds: wire.Folds{Folded: ui.folded()}, PluginTabs: c.follower.plugins.list()}, nil
	})
	s.handleInOrder(wire.MethodSessionPin, func(_ context.Context, c *client, params json.RawMessage) (any, *wire.Error) {
		var p wire.SessionPin
		if json.Unmarshal(params, &p) != nil || c.follower == nil {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a pin needs a pane, after " + wire.MethodSessionFollow}
		}
		c.follower.pin(p.Block)
		return nil, nil
	})
	var folding sync.Mutex // so that the last event has the last change
	s.handle(wire.MethodSessionFold, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.SessionFold
		if json.Unmarshal(params, &p) != nil || p.Box == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a fold needs its box"}
		}
		folding.Lock()
		defer folding.Unlock()
		if err := ui.setFolded(p.Box, p.Folded); err != nil {
			s.log.Warn("ui.json not saved", "err", err)
		}
		s.publish(wire.EventFolds, wire.Folds{Folded: ui.folded()})
		return nil, nil
	})
}

// pin shows this member whichever pane has focus, until it leaves the tab. An
// empty ID follows the focus again.
func (f *follower) pin(block string) {
	f.mu.Lock()
	f.pinned = block
	f.mu.Unlock()
	wake(f.woken)
}

// run follows until ctx ends.
func (f *follower) run(ctx context.Context) {
	defer f.model.watchPanes(f.woken, f.plugins.needsTab)()
	defer f.plugins.shared.close(f.plugins)
	var sending sync.WaitGroup
	defer sending.Wait()
	sending.Go(func() { f.plugins.run(ctx) })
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
// only a change of the tab matters. It reads at most one part of one transcript.
func (f *follower) step(ctx context.Context) time.Time {
	now := time.Now()
	f.look(ctx, now)
	if hidden := !f.tab.active; hidden != f.hidden {
		f.hidden = hidden
		data, _ := json.Marshal(wire.SessionHidden{Hidden: hidden}) // a bool can't fail
		f.send(wire.EventSessionHidden, data)
	}
	if f.hidden {
		f.plugins.follow(ctx, false, nil, nil)
		return time.Time{}
	}
	if !now.Before(f.pollAt) {
		f.pollAt = now.Add(pollEvery)
		for _, m := range f.members {
			f.findSession(ctx, m)
		}
		f.findPlaces(ctx) // nobody tells when the user moves a float
	}
	next := earlier(f.pollAt, f.readTalk(ctx, now))
	if m := f.shown; m != nil && m.view != nil {
		next = earlier(next, f.read(ctx, m, now))
	}
	if f.dirty {
		if at := f.sendAt(); at.After(time.Now()) {
			next = earlier(next, at)
		} else {
			f.publish()
		}
	}
	var known *plugin.Context
	if f.plugins.used() {
		if known = f.context(now); known == nil {
			next = earlier(next, f.shownAt.Add(firstLook))
		}
	}
	var data *plugin.Tab
	if f.plugins.needsTab() {
		tab, due := f.plugins.info.of(ctx, f.block)
		if data = &tab; !due.IsZero() {
			next = earlier(next, due)
		}
	}
	f.plugins.follow(ctx, true, known, data)
	return next
}

// context is what the plugins get to know of the selected agent. It's nil for a
// moment after the agent was selected, until its folder and repository are known.
func (f *follower) context(now time.Time) *plugin.Context {
	c := &plugin.Context{WindowID: f.tab.id}
	m := f.shown
	if m == nil {
		return c
	}
	if known := m.looked && m.git.folder == m.folder(); !known && now.Before(f.shownAt.Add(firstLook)) {
		return nil
	}
	c.Agent, c.SessionID = m.pane.Agent, m.pane.SessionID
	c.Cwd = cmp.Or(m.git.folder, m.folder()) // the one that Repo is for
	if m.git.dir != "" {
		c.Repo = m.git.root
	}
	if m.view == nil || m.view.state == nil {
		// Before its first message a session has no transcript, and no turn either.
		c.TurnUnknown = m.session == nil || m.session.Transcript != ""
		return c
	}
	state := m.view.state
	key := turnKey{state, state.Turn.Seq, state.Turn.Edits, c.Cwd, cmp.Or(c.Repo, c.Cwd)}
	if key != f.turnKey {
		f.turnKey, f.turnFiles = key, turnFiles(state.Turn, key.cwd, key.root)
	}
	c.TurnFiles = f.turnFiles
	if n := len(state.Runs); n > 0 {
		c.LastPromptAt = state.Runs[n-1].At // a Turn can begin without a prompt
	}
	return c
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
	f.tab = f.model.tab(f.block)
	if f.tab.id != before.id {
		f.members, f.shown = map[string]*member{}, nil
		f.said, f.saidAt, f.news, f.places = tabTalk{}, time.Time{}, nil, nil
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
		if p.BlockID == f.block || helperPane(p.Label) {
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
	f.mu.Lock()
	chosen := sessiontab.Select(list, f.pinned, f.tab.focused, last)
	if chosen != "" && chosen != f.pinned {
		f.pinned = ""
	}
	f.mu.Unlock()
	if m := members[chosen]; m != nil && m != f.shown {
		f.shown, f.shownAt, f.readAt, f.dirty = m, now, now, true
		f.gather(ctx, m)
	}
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
	f.start(ctx, j, func(limited context.Context) func() {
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
	f.start(ctx, job{what: "places"}, func(limited context.Context) func() {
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
	said.members = members
	for _, m := range members {
		if m.State != threads.Here {
			continue
		}
		for _, r := range open {
			if r.Member == m.ID {
				said.asked[m.Block]++
			}
		}
	}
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
	ended := map[string]int{} // by the pane that opened them
	for _, run := range slices.Backward(found) {
		if run.Instance != instance {
			run.Block = "" // after a restart of Rex it can be another program's
		}
		if !slices.Contains(panes, run.OpenerBlock) && !slices.Contains(panes, run.Block) {
			continue
		}
		saved, answer := "", false
		if run.Status != hub.Running && run.Mode != hub.Partner {
			if ended[run.OpenerBlock]++; ended[run.OpenerBlock] <= hubOutputs {
				_, missing := answerFloat(run.ID, t.answerFile(run.ID))
				saved, answer = all.Saved(run), missing == nil
			}
		}
		runs = append(runs, tabRun{sessiontab.NewRun(run, saved, answer), run.OpenerBlock, run.Session})
	}
	slices.Reverse(runs)
	return runs, err
}

// helperPane tells the panes that never count as an agent's, whatever runs there.
func helperPane(label string) bool {
	return label == "Crabs" || label == dashboardLabel || label == settingsLabel || slices.ContainsFunc(
		[]string{sidecarLabel, diffLabel, viewLabel}, func(prefix string) bool { return strings.HasPrefix(label, prefix) })
}

// start reads something without holding up the pane, unless the last reading of it
// still goes on. What read returns then runs in the goroutine of run.
func (f *follower) start(ctx context.Context, j job, read func(context.Context) func()) {
	if f.busy[j] {
		return
	}
	f.busy[j] = true
	go func() {
		limited, cancel := context.WithTimeout(ctx, sourceLimit)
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
	f.start(ctx, job{m, "session"}, func(limited context.Context) func() {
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
		f.start(ctx, job{m, "git"}, func(limited context.Context) func() {
			state := f.from.gitState(limited, old, folder)
			return func() {
				f.dirty = f.dirty || state != m.git
				m.git = state
			}
		})
	}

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
		f.start(ctx, job{m, "subagents"}, func(limited context.Context) func() {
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
		f.start(ctx, job{m, "processes"}, func(limited context.Context) func() {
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
	if len(v.unread) > 0 {
		return now
	}
	return f.readAt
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
	// At once, since the Snapshot shares lists that the next reading changes.
	data, err := json.Marshal(s)
	if err != nil {
		f.model.log.Error("snapshot not sent", "pane", f.block, "err", err)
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
			Selected: s.Selected, Agent: s.Agent, Error: "this session has too much to show",
		})
	}
	if slices.Equal(data, f.sent) {
		return
	}
	if size > snapshotLimit {
		f.model.log.Warn("snapshot too large", "pane", f.block, "bytes", size)
	}
	f.sent = data
	f.send(wire.EventSessionSnapshot, data)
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
	for _, p := range here {
		shown := f.members[p.BlockID].snapshot()
		shown.Name, shown.Asked = names[p.BlockID], f.said.asked[p.BlockID]
		shown.Hub = agent.IsHub(p.Label)
		s.Members = append(s.Members, shown)
	}
	s.Talk = f.said.Talk
	m := f.shown
	s.Runs = f.shownRuns()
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

// shownRuns are for AGENTS those of the selected agent, where partners don't count, and
// for MEMBERS those in its panes.
func (f *follower) shownRuns() []sessiontab.Run {
	var runs []sessiontab.Run
	for _, r := range f.said.runs {
		in := f.members[r.Block]
		r.External = f.shown != nil && r.opener == f.shown.pane.BlockID && r.Kind != hub.Partner
		if in == nil && !r.External {
			continue
		}
		place, open := f.places[r.Block]
		r.Open, r.Docked, r.Minimized = open, place.docked, place.minimized
		r.Blocked = in != nil && (in.snapshot().State == rex.PaneBlocked || in.session != nil && in.session.State == agent.Blocked)
		runs = append(runs, r.Run)
	}
	return runs
}

func (m *member) snapshot() sessiontab.Member {
	shown := sessiontab.Member{Block: m.pane.BlockID, Agent: agent.Kind(m.pane.Agent), State: m.pane.State}
	if found := m.session; found != nil {
		shown.Title, shown.Used = found.Title, found.Used
		shown.Model = ui.ModelName(cmp.Or(found.ModelLabel, found.Model))
		if shown.State == rex.PaneUnknown && found.State != agent.Unknown {
			shown.State = string(found.State) // the same words
		}
	}
	return shown
}
