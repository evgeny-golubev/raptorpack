package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const dashboardEvery = 3 * time.Second

var errUnknownFormat = errors.New("the transcript has an unknown format")

// dashboards sends every open Dashboard the same data, every 3 seconds. While none
// is open it reads nothing.
type dashboards struct {
	model *model
	talk  *talk
	from  *sources
	woken chan struct{}

	mu      sync.Mutex
	clients map[*client]func(event string, data json.RawMessage)
	sent    []byte             // what all of them have
	stop    context.CancelFunc // of the collect that runs, for when the last one leaves

	// Only the goroutine of run touches these.
	readers  map[string]*transcript.Reader // by transcript
	sessions map[string]knownSession       // by block ID
	failure  string                        // the logged one
	unread   map[string]string             // the logged failure of each transcript
}

// knownSession is what an adapter found last for an agent, kept for a failure.
type knownSession struct {
	agent   agent.Identity
	session *agent.Session
}

func newDashboards(m *model, t *talk, from *sources) *dashboards {
	return &dashboards{
		model: m, talk: t, from: from, woken: make(chan struct{}, 1),
		clients: map[*client]func(string, json.RawMessage){},
	}
}

func (d *dashboards) handle(s *server) {
	s.handleInOrder(wire.MethodDashboardFollow, func(ctx context.Context, c *client, _ json.RawMessage) (any, *wire.Error) {
		if d.join(c, c.sendEvent) {
			c.calls.Go(func() {
				<-ctx.Done()
				d.leave(c)
			})
		}
		return nil, nil
	})
}

// join has the client get each snapshot through send, the next one at once. It
// tells whether the client is new.
func (d *dashboards) join(c *client, send func(event string, data json.RawMessage)) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.clients[c] != nil {
		return false
	}
	d.clients[c] = send
	d.sent = nil
	wake(d.woken)
	return true
}

func (d *dashboards) leave(c *client) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.clients, c)
	if len(d.clients) == 0 && d.stop != nil {
		d.stop()
	}
}

func (d *dashboards) open() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.clients) > 0
}

// run reads and sends while a Dashboard is open, until ctx ends.
func (d *dashboards) run(ctx context.Context) {
	var next <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.woken:
		case <-next:
		}
		next = nil
		if !d.open() {
			d.readers, d.sessions, d.unread = nil, nil, nil // they can be large
			continue
		}
		d.collect(ctx)
		next = time.After(dashboardEvery)
	}
}

// following is ctx until the last Dashboard leaves.
func (d *dashboards) following(ctx context.Context) (context.Context, context.CancelFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ctx, d.stop = context.WithCancel(ctx)
	if len(d.clients) == 0 {
		d.stop()
	}
	return ctx, d.stop
}

// collect reads what the Dashboard shows and sends it. Before a transcript has
// been read once, it sends the agents without their runs first. The context in
// use comes from the adapter, else from the transcript, as in Session. It stops
// when the last Dashboard leaves.
func (d *dashboards) collect(ctx context.Context) {
	ctx, cancel := d.following(ctx)
	defer cancel()
	status := d.model.status()
	api := d.model.connection()
	names, chats, tasks := d.conversation(ctx, status)
	shown := dashboard.Snapshot{Agents: []dashboard.Agent{}}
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
		a.Order, a.Name, a.Chat, a.Task = i, names[p.BlockID], chats[p.TabID], tasks[p.BlockID]
		shown.Agents = append(shown.Agents, a)
		if s := known.session; s != nil && s.Transcript != "" {
			paths[p.BlockID] = s.Transcript
			if readers[s.Transcript] = d.readers[s.Transcript]; readers[s.Transcript] == nil {
				readers[s.Transcript], fresh = transcript.NewReader(s.Transcript, p.Agent), true
			}
		}
	}
	d.readers, d.sessions = readers, sessions
	dashboard.Sort(shown.Agents)
	addTranscripts := func() {
		now := time.Now().Unix()
		for i, a := range shown.Agents {
			if path := paths[a.BlockID]; path != "" {
				state, known := readers[path].State, sessions[a.BlockID].session
				shown.Agents[i].Runs = dashboard.Runs(state.Runs, a.State, now)
				shown.Agents[i].Used = cmp.Or(known.Used, sessiontab.ContextUsed(state.Context, sessiontab.ContextWindow(known, state)))
			}
		}
	}
	if fresh {
		addTranscripts()
		d.send(shown)
	}

	unread := map[string]string{}
	for path, r := range readers {
		err := readToEnd(ctx, r)
		if err == nil && r.State.Unreadable() {
			err = errUnknownFormat
		}
		if err == nil || ctx.Err() != nil {
			continue
		}
		if unread[path] = err.Error(); d.unread[path] != unread[path] {
			d.model.log.Warn("the Dashboard can't read a transcript", "err", err)
		}
	}
	d.unread = unread
	addTranscripts()
	shown.RunsRead = ctx.Err() == nil && len(unread) == 0
	d.send(shown)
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

// conversation gives the agents' names by block ID, the tabs' addresses by Rex's ID,
// and the tasks of the open Hub runs by block ID. What can't be read stays out, but
// each agent has a name.
func (d *dashboards) conversation(ctx context.Context, status wire.Status) (names, chats, tasks map[string]string) {
	names, chats, tasks = map[string]string{}, map[string]string{}, map[string]string{}
	err := d.readConversation(ctx, status, names, chats, tasks)
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	if failure != "" && failure != d.failure && ctx.Err() == nil {
		d.model.log.Warn("the Dashboard can't read the conversation", "err", err)
	}
	d.failure = failure
	return names, chats, tasks
}

func (d *dashboards) readConversation(ctx context.Context, status wire.Status, names, chats, tasks map[string]string) error {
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
			members, failed = d.membersOf(ctx, id, chats)
		}
		maps.Copy(names, memberNames(members, agents[id]))
	}
	if !readable || failed != nil {
		return failed
	}
	runs, err := hub.NewRuns(d.talk.store, "").Open(ctx)
	for _, r := range runs {
		if r.Block != "" && r.Instance == status.Rex.InstanceID {
			tasks[r.Block] = dashboard.ClipMasked(r.Task)
		}
	}
	return err
}

// membersOf gives the members of the tab with Rex's ID, and adds its address to chats.
func (d *dashboards) membersOf(ctx context.Context, id string, chats map[string]string) ([]threads.Member, error) {
	tab, err := d.talk.threads.TabOf(ctx, id)
	if err != nil || tab.ID == 0 {
		return nil, err
	}
	chats[id] = tab.Address
	return d.talk.threads.Members(ctx, tab.ID)
}

// send gives each Dashboard the snapshot, unless it has it already.
func (d *dashboards) send(s dashboard.Snapshot) {
	data, err := json.Marshal(s)
	size := len(data)
	if err == nil && size > snapshotLimit {
		for i := range s.Agents {
			s.Agents[i].Runs = nil
		}
		s.RunsCut = true
		data, err = json.Marshal(s)
	}
	if err != nil {
		d.model.log.Error("Dashboard snapshot not sent", "err", err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if bytes.Equal(data, d.sent) {
		return
	}
	if size > snapshotLimit {
		d.model.log.Warn("Dashboard snapshot too large, sent without runs", "bytes", size)
	}
	d.sent = data
	for _, send := range d.clients {
		send(wire.EventDashboardSnapshot, data)
	}
}
