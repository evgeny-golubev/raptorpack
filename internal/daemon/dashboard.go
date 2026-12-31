package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	dashboardEvery = 3 * time.Second
	dashboardName  = "dashboard" // of the snapshot files
	dashboardKind  = "dashboard"
	dashboardLimit = 1 << 20 // bytes of its data
)

var errUnknownFormat = errors.New("the transcript has an unknown format")

// dashboards writes the snapshot of our Dashboard every few seconds while one is
// open. While none is open it asks Rex nothing.
type dashboards struct {
	model    *model
	talk     *talk
	from     *sources
	writer   *snap.Writer
	settings func() config.Config
	opened   func() (startTab string, open bool, err error)
	every    time.Duration
	routines *routineView
	asks     *questions // nil in most tests
	woken    chan struct{}

	// Only the goroutine of run touches these.
	writing  bool
	readers  map[string]*transcript.Reader // by transcript
	sessions map[string]knownSession       // by block ID
	failure  string                        // the logged one
	unread   map[string]string             // the logged failure of each transcript
	cut      string                        // what the log says was left out for the size
}

// knownSession is what an adapter found last for an agent, kept for a failure.
type knownSession struct {
	agent   agent.Identity
	session *agent.Session
}

// conversation is what the Dashboard shows of the agents' conversation.
type conversation struct {
	names     map[string]string          // of the agents, by block ID
	asked     map[string]int             // open requests to the agents, by block ID
	tasks     map[string]string          // of the open Hub runs, by block ID
	addresses map[string]string          // of the tabs, by Rex's ID
	chats     map[string]sessiontab.Talk // of the tabs, by Rex's ID
}

func newDashboards(m *model, t *talk, from *sources, writer *snap.Writer, settings func() config.Config, opened func() (string, bool, error)) *dashboards {
	return &dashboards{
		model: m, talk: t, from: from, writer: writer, settings: settings, opened: opened,
		every: dashboardEvery, woken: make(chan struct{}, 1),
	}
}

// run looks at once, then after every period or wake, until ctx ends.
func (d *dashboards) run(ctx context.Context) {
	for {
		d.step(ctx)
		select {
		case <-ctx.Done():
			return
		case <-d.woken:
		case <-time.After(d.every):
		}
	}
}

// step reads and writes while our Dashboard is open, and removes the files once
// none is. When that can't be told, as without Rex, everything stays as it was.
func (d *dashboards) step(ctx context.Context) {
	startTab, open, err := d.opened()
	switch {
	case err != nil:
		return
	case open:
		d.collect(ctx, startTab)
		return
	}
	d.readers, d.sessions, d.unread = nil, nil, nil // they can be large
	if !d.writing {
		return
	}
	d.writing = false
	if err := d.writer.Remove(dashboardName); err != nil {
		d.model.log.Warn("Dashboard snapshot not removed", "err", err)
	}
}

// collect reads what the Dashboard shows and writes it. Before a transcript has
// been read once, it writes the agents without their runs first. The context in
// use comes from the adapter, else from the transcript, as in Session.
func (d *dashboards) collect(ctx context.Context, startTab string) {
	status := d.model.status()
	api := d.model.connection()
	said := d.conversation(ctx, status)
	shown := dashboard.Snapshot{Agents: []dashboard.Agent{}, Chats: said.chats, Routines: d.routines.everywhere(), StartTab: startTab, Settings: config.Items(d.settings())}
	readers, sessions := map[string]*transcript.Reader{}, map[string]knownSession{}
	paths := map[string]string{} // by block ID
	fresh := false
	for i, p := range status.Agents {
		if helperPane(p.Label) {
			continue
		}
		records, open := d.records(ctx, api, p)
		if !open {
			continue
		}
		known := d.session(ctx, p)
		sessions[p.BlockID] = known
		a := dashboard.NewAgent(p, records, known.session)
		a.Order, a.Name, a.Asked, a.Chat, a.Task = i, said.names[p.BlockID], said.asked[p.BlockID], said.addresses[p.TabID], said.tasks[p.BlockID]
		a.Ask, _ = d.asks.ask(processIn(p))
		a.Autopilot = d.asks.autopilotOf(processIn(p)).on
		shown.Agents = append(shown.Agents, a)
		if s := known.session; s != nil && s.Transcript != "" {
			paths[p.BlockID] = s.Transcript
			if readers[s.Transcript] = d.readers[s.Transcript]; readers[s.Transcript] == nil {
				readers[s.Transcript], fresh = transcript.NewReader(s.Transcript, p.Agent), true
			}
		}
	}
	d.readers, d.sessions = readers, sessions
	addTranscripts := func() {
		now := time.Now().Unix()
		for i, a := range shown.Agents {
			if path := paths[a.BlockID]; path != "" {
				state, known := readers[path].State, sessions[a.BlockID].session
				shown.Agents[i].Asks = dashboard.Asks(state, a.State)
				shown.Agents[i].Stage, shown.Agents[i].Result = sessiontab.Reports(state, a.State)
				shown.Agents[i].Runs = dashboard.Runs(state.Runs, a.State, now)
				shown.Agents[i].Used = cmp.Or(known.Used, sessiontab.ContextUsed(state.Context, sessiontab.ContextWindow(known, state)))
			}
		}
	}
	if ctx.Err() != nil { // what couldn't be read would replace what was
		return
	}
	if fresh {
		addTranscripts()
		d.write(shown)
	}

	unread := map[string]string{}
	for path, r := range readers {
		err := readToEnd(ctx, r)
		if err == nil && r.State.Unreadable() {
			err = errUnknownFormat
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			continue
		}
		if unread[path] = err.Error(); d.unread[path] != unread[path] {
			d.model.log.Warn("the Dashboard can't read a transcript", "err", err)
		}
	}
	d.unread = unread
	addTranscripts()
	shown.RunsRead = len(unread) == 0
	d.write(shown)
}

// records are those of the pane's programs. When Rex can't tell, the state that
// the model knows stands in for them. It's false when the pane is gone.
func (d *dashboards) records(ctx context.Context, api rex.API, p wire.AgentPane) ([]dashboard.Record, bool) {
	var known []dashboard.Record
	if p.State != rex.PaneUnknown {
		known = []dashboard.Record{{StatusRecord: rex.StatusRecord{State: p.State}}}
	}
	if api == nil {
		return known, true
	}
	var answer struct {
		Records []dashboard.Record `json:"records"`
	}
	limited, cancel := context.WithTimeout(ctx, d.model.limit)
	defer cancel()
	_, err := api.Block(limited, p.SessionID, p.BlockID, "program_status", nil, &answer)
	switch {
	case gone(err):
		return nil, false
	case err != nil:
		return known, true
	}
	return answer.Records, true
}

// session is the agent's, through the adapters that the sidecars use too, so they
// share their caches. When none is found, also after a failure, the one from
// before stays, as the follower keeps its transcript.
func (d *dashboards) session(ctx context.Context, p wire.AgentPane) knownSession {
	id := agent.Identity{Kind: agent.Kind(p.Agent), PID: p.PID, Started: p.Started}
	adapter := d.from.adapters[id.Kind]
	if adapter == nil {
		return knownSession{agent: id}
	}
	limited, cancel := context.WithTimeout(ctx, sourceLimit)
	defer cancel()
	found, err := adapter.Session(limited, agent.Pane{Identity: id, Folder: p.Folder, Title: p.Title})
	if before := d.sessions[p.BlockID]; (err != nil || found == nil) && before.agent == id {
		return before
	}
	return knownSession{agent: id, session: found}
}

// readToEnd reads on from where the reader stopped, also when the file was
// rewritten. A missing file has no runs yet, but one that was read and is gone
// fails.
func readToEnd(ctx context.Context, r *transcript.Reader) error {
	for ctx.Err() == nil {
		left, err := r.Read()
		if errors.Is(err, fs.ErrNotExist) && r.State.Seq == 0 {
			return nil
		}
		if err != nil || left == 0 {
			return err
		}
	}
	return nil
}

// conversation leaves out what can't be read, but each agent has a name.
func (d *dashboards) conversation(ctx context.Context, status wire.Status) conversation {
	said := conversation{
		names: map[string]string{}, asked: map[string]int{}, tasks: map[string]string{},
		addresses: map[string]string{}, chats: map[string]sessiontab.Talk{},
	}
	err := d.readConversation(ctx, status, said)
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	if failure != "" && failure != d.failure && ctx.Err() == nil {
		d.model.log.Warn("the Dashboard can't read the conversation", "err", err)
	}
	d.failure = failure
	return said
}

func (d *dashboards) readConversation(ctx context.Context, status wire.Status, said conversation) error {
	var tabs []string
	agents := map[string][]wire.AgentPane{} // by tab
	for _, p := range status.Agents {
		if helperPane(p.Label) {
			continue
		}
		if agents[p.TabID] == nil {
			tabs = append(tabs, p.TabID)
		}
		agents[p.TabID] = append(agents[p.TabID], p)
	}
	readable := d.talk.broken == nil
	var failed error
	for _, id := range tabs {
		var members []threads.Member
		if readable && failed == nil {
			members, failed = d.readTab(ctx, id, said)
		}
		maps.Copy(said.names, memberNames(members, agents[id]))
	}
	if !readable || failed != nil {
		return failed
	}
	runs, err := hub.NewRuns(d.talk.store, "").Open(ctx)
	for _, r := range runs {
		if r.Block != "" && r.Instance == status.Rex.InstanceID {
			said.tasks[r.Block] = dashboard.ClipMasked(r.Task)
		}
	}
	return err
}

// readTab gives the members of the tab with Rex's ID, and adds its address, the open
// requests to its members and its CHAT to said.
func (d *dashboards) readTab(ctx context.Context, id string, said conversation) ([]threads.Member, error) {
	tab, err := d.talk.threads.TabOf(ctx, id)
	if err != nil || tab.ID == 0 {
		return nil, err
	}
	said.addresses[id] = tab.Address
	members, err := d.talk.threads.Members(ctx, tab.ID)
	if err != nil {
		return nil, err
	}
	open, err := d.talk.threads.OpenRequests(ctx, tab.ID)
	if err != nil {
		return members, err
	}
	maps.Copy(said.asked, openTo(members, open))
	chat, err := d.talk.chat(ctx, tab.ID)
	if err != nil {
		return members, err
	}
	said.chats[id] = chat
	return members, nil
}

// write puts the snapshot in its files, which the writer leaves alone when it is
// the same as before. One that is too large goes with one line of the routines' prompts, then
// also without their answers, without the whole text of cut posts, without its runs, and
// without its chats.
func (d *dashboards) write(s dashboard.Snapshot) {
	type cut struct {
		what string
		from func()
	}
	cuts := []cut{
		{"whole posts", func() { s.Chats = withoutFull(s.Chats) }},
		{"runs", func() {
			for i := range s.Agents {
				s.Agents[i].Runs = nil
			}
			s.RunsCut = true
		}},
		{"chats", func() { s.Chats = nil }},
	}
	if len(s.Routines) > 0 {
		cuts = append([]cut{
			{"routine prompts", func() { s.Routines = shortPrompts(s.Routines) }},
			{"routine answers", func() { s.Routines = withoutAnswers(s.Routines) }},
		}, cuts...)
	}
	data, err := json.Marshal(s)
	size, done := len(data), []string{}
	for _, c := range cuts {
		if err != nil || len(data) <= dashboardLimit {
			break
		}
		c.from()
		done = append(done, c.what)
		data, err = json.Marshal(s)
	}
	left := strings.Join(done, ", ")
	if left != "" && left != d.cut {
		d.model.log.Warn("Dashboard snapshot too large", "bytes", size, "left_out", left)
	}
	d.cut = left
	if err == nil {
		err = d.writer.Write(dashboardName, dashboardKind, data)
	}
	if err != nil {
		d.model.log.Warn("Dashboard snapshot not written", "err", err)
		return
	}
	d.writing = true
}

// shortPrompts is a copy, since the routineView keeps the routines.
func shortPrompts(routines []dashboard.Routine) []dashboard.Routine {
	short := slices.Clone(routines)
	for i := range short {
		short[i].Prompt = dashboard.ClipMasked(short[i].Prompt)
	}
	return short
}

func withoutAnswers(routines []dashboard.Routine) []dashboard.Routine {
	short := slices.Clone(routines)
	for i := range short {
		short[i].Runs = slices.Clone(short[i].Runs)
		for j := range short[i].Runs {
			short[i].Runs[j].Answer = ""
		}
	}
	return short
}

// withoutFull is a copy, since the next write shares the chats.
func withoutFull(chats map[string]sessiontab.Talk) map[string]sessiontab.Talk {
	short := make(map[string]sessiontab.Talk, len(chats))
	for id, talk := range chats {
		talk.Chat = slices.Clone(talk.Chat)
		for i := range talk.Chat {
			talk.Chat[i].Full = ""
		}
		short[id] = talk
	}
	return short
}
