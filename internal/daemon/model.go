package daemon

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var (
	// terminalMethods together tell all that is shown of a pane.
	terminalMethods = []string{"process", "program_status", "title", "ports"}
	// methodOf gives the one that an event is about.
	methodOf = map[string]string{
		"process_changed":        "process",
		"program_status_changed": "program_status",
		"program_status_removed": "program_status",
		"title_changed":          "title",
		"ports_changed":          "ports",
	}
)

// agentLooks is how often a pane without an agent is read again, after 1, 2 and
// 3 more seconds: a shell or a launcher becomes the agent under the same PID,
// without a process_changed.
const agentLooks = 3

var errNoHubAgent = errors.New("no agent under the Hub's wrapper yet")

// model follows Rex. Only the goroutine of run touches the fields below watchers,
// except for connection.
type model struct {
	daemon    string // its version
	log       *slog.Logger
	changed   func()        // called after status has the change
	showed    func()        // called after each look at Rex, also when nothing changed. Can be nil
	linked    func(up bool) // called on each connect and disconnect. Can be nil
	second    time.Duration
	limit     time.Duration // of one call to Rex
	processes func(context.Context, int) (map[int]agent.Process, error)
	folder    func(context.Context, int) (string, error) // a process's

	mu       sync.Mutex
	shown    wire.Status
	all      rexPanes
	tabs     map[string]tab                // by each of their panes
	watchers map[chan struct{}]func() bool // each tells whether it wants the panes' changes too, or is nil

	rex       rex.API
	connected bool
	failure   string
	instance  string
	started   time.Time // Rex
	revision  int
	version   string
	attached  map[string]bool // nil until this connection has its bootstrap
	sessions  map[string]*session
	retry     <-chan time.Time
}

type session struct {
	seq   uint64 // events up to it are already in view
	view  rex.View
	panes map[string]*pane
}

type pane struct {
	seq     map[string]uint64 // by method: events up to it are already in the fields below
	hub     bool
	checked bool // since the last missed events, after which the same PID can be another run
	process rex.Process
	records []rex.StatusRecord
	title   string
	agent   agent.Identity
	folder  string
	started int64 // of the foreground program, unless the pane has an agent or is a Hub's
	port    int   // the first TCP port its programs listen on, or 0

	unknown map[string]error // what couldn't be found out
	lookAt  time.Time        // when to read it again, or zero
	delay   time.Duration    // before that look, or 0 when nothing is unknown
	looks   int              // left for an agent to appear
}

type place struct{ session, block string }

// tab is what the sidecar in a tab needs to know of it.
type tab struct {
	id, label string
	active    bool             // the one that its session shows
	focused   string           // a block ID
	agents    []wire.AgentPane // the tiled ones first; never change the list
	panes     []paneInfo       // in layout order; never change the list
}

// paneInfo is what a tab's plugins see of one of its panes. Of one with an agent
// it's only the block and label: its agent's tools would wake the watchers.
type paneInfo struct {
	block, label string
	program      string // the foreground's argv0, else its name
	pid          int
	started      int64
	cwd          string
	exit         *int // of the shell's last command, nil when unknown
	port         int
}

// rexPanes is every pane of Rex, all from one moment.
type rexPanes struct {
	connected bool
	instance  string
	started   time.Time // Rex
	sessions  int
	panes     []rexPane // never change the list
}

type rexPane struct {
	session, window, block string
	flavor, label, title   string
	agent                  agent.Identity
	pid                    int    // of the foreground program, as the next one
	program                string // its argv0, else its name
	cwd                    string // the agent's folder, else the program's
}

func newModel(version string, log *slog.Logger, changed func()) *model {
	return &model{
		daemon: version, log: log, changed: changed,
		second: time.Second, limit: 5 * time.Second, processes: agent.Processes, folder: agent.Folder,
		shown:    wire.Status{Version: version, Agents: []wire.AgentPane{}},
		watchers: map[chan struct{}]func() bool{},
	}
}

func (m *model) status() wire.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.shown
}

func (m *model) allPanes() rexPanes {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.all
}

// connection is the one to Rex, or nil before the first.
func (m *model) connection() rex.API {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rex
}

// tab is the one with this pane, or the zero tab.
func (m *model) tab(block string) tab {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tabs[block]
}

// window is the tab with this window ID, or the zero tab.
func (m *model) window(id string) tab {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tabs {
		if t.id == id {
			return t
		}
	}
	return tab{}
}

// inTab gives a tab's panes and its agents, both from one moment.
func (m *model) inTab(id string) (panes map[string]bool, agents []wire.AgentPane) {
	m.mu.Lock()
	defer m.mu.Unlock()
	panes = map[string]bool{}
	for block, t := range m.tabs {
		if t.id == id {
			panes[block], agents = true, t.agents
		}
	}
	return panes, agents
}

// watch wakes woken after each change of a tab but a title's and its panes',
// until stop.
func (m *model) watch(woken chan struct{}) (stop func()) { return m.watchPanes(woken, nil) }

// watchPanes also wakes woken after a change of a tab's panes while panes tells
// true. A command in a shell changes them, and most watchers don't need that.
// panes is called without the model's lock.
func (m *model) watchPanes(woken chan struct{}, panes func() bool) (stop func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.watchers[woken] = panes
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.watchers, woken)
	}
}

func (m *model) setTabs(tabs map[string]tab) {
	m.mu.Lock()
	same := maps.EqualFunc(tabs, m.tabs, func(a, b tab) bool {
		return a.id == b.id && a.label == b.label && a.active == b.active && a.focused == b.focused &&
			slices.EqualFunc(a.agents, b.agents, sameButTitle)
	})
	samePanes := maps.EqualFunc(tabs, m.tabs, func(a, b tab) bool { return reflect.DeepEqual(a.panes, b.panes) })
	m.tabs = tabs
	var asking []func()
	for woken, panes := range m.watchers {
		switch {
		case !same:
			wake(woken)
		case !samePanes && panes != nil:
			asking = append(asking, func() {
				if panes() {
					wake(woken)
				}
			})
		}
	}
	m.mu.Unlock()
	for _, ask := range asking {
		ask()
	}
}

// sameButTitle tells whether nothing else changed. Codex animates its title while
// it works, and nobody needs each picture of that.
func sameButTitle(a, b wire.AgentPane) bool {
	a.Title = b.Title
	return a == b
}

// run follows Rex until ctx ends.
func (m *model) run(ctx context.Context, home string) {
	for wait := m.second; ; wait = min(2*wait, 30*m.second) {
		socket, err := rex.Endpoint(os.Getenv, home)
		var client *rex.Client
		if err == nil {
			client, err = rex.Dial(ctx, socket)
		}
		if err == nil {
			defer client.Close()
			m.follow(ctx, client)
			return
		}
		m.fail(ctx, err)
		m.show()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (m *model) follow(ctx context.Context, api rex.API) {
	m.mu.Lock()
	m.rex = api
	m.mu.Unlock()
	m.rebuild(ctx)
	for {
		m.show()
		select {
		case <-ctx.Done():
			return
		case e, ok := <-api.Events():
			if !ok {
				return
			}
			m.apply(ctx, e)
		case <-m.nextLook():
			m.fail(ctx, m.look(ctx))
		case <-m.retry:
			m.rebuild(ctx)
		}
	}
}

// fail has everything read again later. A lost connection brings its own
// events, so it isn't handled here.
func (m *model) fail(ctx context.Context, err error) {
	if err == nil || ctx.Err() != nil || errors.Is(err, rex.ErrDisconnected) {
		return
	}
	m.retry = time.After(5 * m.second)
	m.disconnected(err)
}

func (m *model) disconnected(err error) {
	if m.failure != err.Error() {
		m.log.Warn("not following Rex", "err", err)
	}
	m.connected, m.failure = false, err.Error()
	m.link(false)
}

func (m *model) link(up bool) {
	if m.linked != nil {
		m.linked(up)
	}
}

// rebuild reads everything. Until it's complete the old picture stays.
func (m *model) rebuild(ctx context.Context) {
	m.retry = nil
	sessions, err := m.readAll(ctx)
	if err != nil {
		m.fail(ctx, err)
		return
	}
	m.sessions = sessions
	if !m.connected {
		m.log.Info("following Rex", "version", m.version)
	}
	m.connected, m.failure = true, ""
	m.link(true)
}

func (m *model) readAll(ctx context.Context) (map[string]*session, error) {
	var list struct {
		Sessions []rex.Session `json:"sessions"`
	}
	if m.attached == nil {
		var b rex.Bootstrap
		// With null instead of an empty list Rex attaches one it picks.
		scope := map[string]any{"event_scope": "all", "attach_session_ids": []string{}}
		if _, err := m.call(ctx, "session.bootstrap", scope, &b); err != nil {
			return nil, err
		}
		var v rex.ServerVersion
		if _, err := m.call(ctx, "server.version", nil, &v); err != nil && !missing(err) {
			return nil, err
		}
		if b.ServerStatus.InstanceID != m.instance {
			m.sessions = nil // nothing of another server is worth keeping
		}
		m.instance, m.version, m.attached = b.ServerStatus.InstanceID, v.RexVersion, map[string]bool{}
		m.started = b.ServerStatus.StartedAt
		m.revision = m.rex.State().Revision
		list.Sessions = b.AttachAll.Sessions
	} else if _, err := m.call(ctx, "session.list", nil, &list); err != nil {
		return nil, err
	}

	sessions := map[string]*session{}
	for _, s := range list.Sessions {
		read, err := m.readSession(ctx, s.SessionID, true)
		if err == nil {
			sessions[s.SessionID] = read
		} else if !gone(err) {
			return nil, err
		}
	}
	return sessions, nil
}

// readSession reads the layout and the panes that are new in it, or every pane
// when events may have been missed.
func (m *model) readSession(ctx context.Context, id string, missed bool) (*session, error) {
	s := &session{panes: map[string]*pane{}}
	var err error
	params := map[string]any{"session_id": id}
	if m.attached[id] {
		s.seq, err = m.call(ctx, "session.view", params, &s.view)
	} else {
		var a rex.Attached
		s.seq, err = m.call(ctx, "session.attach", params, &a)
		s.view = a.View
	}
	if err != nil {
		return nil, err
	}
	m.attached[id] = true

	for _, b := range blocks(s.view) {
		at, hub := place{id, b.BlockID}, agent.IsHub(b.Label)
		p := m.pane(at)
		switch {
		case p == nil || missed:
			fresh := &pane{hub: hub, seq: map[string]uint64{}, unknown: map[string]error{}, looks: agentLooks}
			if p != nil {
				fresh.process, fresh.agent, fresh.folder = p.process, p.agent, p.folder
				fresh.records, fresh.title, fresh.port = p.records, p.title, p.port
			}
			p = fresh
			if err := m.readPane(ctx, at, p, terminalMethods...); err != nil {
				return nil, err
			}
		case p.hub != hub:
			p.hub = hub
			m.setProcess(ctx, at, p, p.process)
			m.lookLater(p)
		}
		s.panes[b.BlockID] = p
	}
	return s, nil
}

func blocks(v rex.View) []rex.Block {
	var all []rex.Block
	for _, w := range v.Windows {
		for _, l := range w.Layers {
			all = append(all, l.Blocks...)
		}
	}
	return all
}

// readPane leaves what Rex can't tell as it was, and notes it as unknown, since
// that may be so for this pane only. A new program without an agent has its
// ports read too.
func (m *model) readPane(ctx context.Context, at place, p *pane, methods ...string) error {
	newProgram := false
	for _, method := range methods {
		var answer struct {
			rex.Process
			rex.ProgramStatus
			rex.Ports
			Title string `json:"title"`
		}
		limited, cancel := context.WithTimeout(ctx, m.limit)
		seq, err := m.rex.Block(limited, at.session, at.block, method, nil, &answer)
		cancel()
		if ctx.Err() != nil || errors.Is(err, rex.ErrDisconnected) {
			return err
		}
		p.seq[method] = seq
		known := method == "process" && p.agent.Kind != ""
		if gone(err) || missing(err) && !known {
			err = nil
		}
		m.note(at, p, method, err)
		if errors.Is(err, context.DeadlineExceeded) {
			break // the others would take as long
		}
		if err != nil {
			continue
		}
		switch method {
		case "process":
			if newProgram = pid(answer.Process) != pid(p.process); newProgram {
				p.port = 0
			}
			m.setProcess(ctx, at, p, answer.Process)
			p.checked = true
		case "program_status":
			p.records = answer.Records
		case "title":
			p.title = answer.Title
		case "ports":
			p.port = answer.Listening()
		}
	}
	if newProgram && p.agent.Kind == "" && !slices.Contains(methods, "ports") {
		return m.readPane(ctx, at, p, "ports")
	}
	m.lookLater(p)
	return nil
}

func (m *model) note(at place, p *pane, what string, err error) {
	if err == nil {
		delete(p.unknown, what)
		return
	}
	if old := p.unknown[what]; err != errNoHubAgent && (old == nil || old.Error() != err.Error()) {
		m.log.Warn("pane not fully known", "pane", at.block, "missing", what, "err", err)
	}
	p.unknown[what] = err
}

// lookLater has a pane with something unknown read again, ever later until
// its foreground program changes, and one without an agent only a few times.
func (m *model) lookLater(p *pane) {
	if len(p.unknown) == 0 && (p.delay > 0 || p.agent.Kind != "") {
		p.delay, p.lookAt = 0, time.Time{}
	}
	switch {
	case !p.lookAt.IsZero():
	case len(p.unknown) > 0:
		p.delay = min(max(2*p.delay, m.second), 30*m.second)
		p.lookAt = time.Now().Add(p.delay)
	case p.agent.Kind == "" && p.looks > 0:
		p.lookAt = time.Now().Add(time.Duration(agentLooks+1-p.looks) * m.second)
		p.looks--
	}
}

func (m *model) nextLook() <-chan time.Time {
	if m.attached == nil {
		return nil // the rebuild reads every pane
	}
	var next time.Time
	for _, s := range m.sessions {
		for _, p := range s.panes {
			if !p.lookAt.IsZero() && (next.IsZero() || p.lookAt.Before(next)) {
				next = p.lookAt
			}
		}
	}
	if next.IsZero() {
		return nil
	}
	return time.After(time.Until(next))
}

func (m *model) look(ctx context.Context) error {
	for id, s := range m.sessions {
		for block, p := range s.panes {
			if p.lookAt.IsZero() || time.Now().Before(p.lookAt) {
				continue
			}
			p.lookAt = time.Time{}
			methods := terminalMethods
			if len(p.unknown) == 0 {
				methods = []string{"process"}
			}
			if err := m.readPane(ctx, place{id, block}, p, methods...); err != nil {
				return err
			}
			m.fillStarted(ctx, p)
		}
	}
	return nil
}

func (m *model) call(ctx context.Context, method string, params, out any) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, m.limit)
	defer cancel()
	return m.rex.Call(ctx, method, params, out)
}

// pluginPID is the PID of RaptorPack's Lua plugin process as Rex lists it now, or 0
// when Rex doesn't list the plugin. It's never kept: `rex config reload` restarts the
// plugin with a new PID, and another process can get the old one.
func (m *model) pluginPID(ctx context.Context) (int, error) {
	api := m.connection()
	if api == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, m.limit)
	defer cancel()
	var status rex.ServerStatus
	if _, err := api.Call(ctx, "server.status", nil, &status); err != nil {
		m.log.Warn("can't read Rex's plugins", "err", err)
		return 0, err
	}
	for _, p := range status.Plugins {
		if p.Name == "raptorpack" {
			return p.PID, nil
		}
	}
	return 0, nil
}

// refused tells whether Rex's answer is one of these codes.
func refused(err error, codes ...string) bool {
	refusal, ok := errors.AsType[*rex.Error](err)
	return ok && slices.Contains(codes, refusal.Code)
}

// notLoaded tells that Rex hasn't loaded our Lua yet, as just after setup.
func notLoaded(err error) bool {
	return refused(err, rex.CodeNotFound) && strings.Contains(err.Error(), "block flavor not found")
}

// gone tells that Rex no longer has the session or pane.
func gone(err error) bool { return refused(err, rex.CodeNotFound, rex.CodeSessionNotFound) }

// missing tells that Rex doesn't have what was asked for, so asking again is
// no use.
func missing(err error) bool {
	return gone(err) || refused(err, rex.CodeMethodNotFound, rex.CodeNotSupported)
}

func (m *model) pane(at place) *pane {
	if s := m.sessions[at.session]; s != nil {
		return s.panes[at.block]
	}
	return nil
}

func (m *model) setProcess(ctx context.Context, at place, p *pane, process rex.Process) {
	sameProgram := pid(process) == pid(p.process)
	if !sameProgram && p.delay > 0 {
		p.delay, p.lookAt = 0, time.Time{}
	}
	if !reflect.DeepEqual(process, p.process) {
		p.looks = agentLooks
		if p.delay == 0 {
			p.lookAt = time.Time{}
		}
	}
	p.process = process
	id, folder := agent.Detect(process)
	var err error
	switch {
	case id.Kind != "":
		if id.Kind == p.agent.Kind && id.PID == p.agent.PID {
			id.Started = p.agent.Started
		}
		if id.Started == 0 || !p.checked || p.unknown["agent"] != nil {
			var running map[int]agent.Process
			if running, err = m.processes(ctx, id.PID); err == nil {
				id.Started = running[id.PID].Started
			}
		}
	case p.hub && pid(process) != 0:
		id, folder, err = m.hubAgent(ctx, p, process, sameProgram)
	}
	var folderErr error
	if p.hub && id.Kind != "" && folder == "" {
		if folder, folderErr = m.folder(ctx, id.PID); folderErr != nil && id == p.agent {
			folder = p.folder
		}
	}
	p.agent, p.folder = id, folder
	if !sameProgram {
		p.started = 0
	}
	if ctx.Err() == nil {
		m.note(at, p, "agent", err)
		m.note(at, p, "folder", folderErr)
	}
}

// fillStarted looks up the start of a pane's foreground program. Only looks do
// it: a ps at each program change would hold up the picture, and most commands
// end before the next look.
func (m *model) fillStarted(ctx context.Context, p *pane) {
	fg := pid(p.process)
	if p.started != 0 || fg == 0 || !p.checked || p.agent.Kind != "" || p.hub {
		return
	}
	if running, err := m.processes(ctx, fg); err == nil {
		p.started = running[fg].Started
	}
}

func (m *model) hubAgent(ctx context.Context, p *pane, process rex.Process, sameProgram bool) (agent.Identity, string, error) {
	running, err := m.processes(ctx, 0)
	if err != nil && sameProgram {
		return p.agent, p.folder, err // what the wrapper ran may still run
	}
	id, folder := agent.DetectHub(process, running)
	if err == nil && id.Kind == "" {
		err = errNoHubAgent
	}
	return id, folder, err
}

func pid(p rex.Process) int {
	if p.Foreground == nil {
		return 0
	}
	return p.Foreground.PID
}

func (m *model) apply(ctx context.Context, e rex.Event) {
	switch e.Type {
	case rex.EventLost:
		m.attached, m.retry = nil, nil
		err := m.rex.State().Err
		if err == nil { // it's already back
			err = rex.ErrDisconnected
		}
		m.disconnected(err)
		return
	case rex.EventReconnected, "event_dropped":
		m.rebuild(ctx)
		return
	case "session_destroyed":
		delete(m.sessions, e.SessionID)
		delete(m.attached, e.SessionID) // it can come back with the same ID
		return
	}
	if m.attached == nil {
		return // the rebuild reads it
	}
	switch e.Type {
	case "session_created", "session_view_changed", "active_window_changed", "window_label_changed", "session_label_changed":
		if s := m.sessions[e.SessionID]; s == nil || e.Seq > s.seq {
			m.fail(ctx, m.update(ctx, e.SessionID))
		}
	default:
		at, method := place{e.SessionID, e.BlockID}, methodOf[e.Type]
		if p := m.pane(at); p != nil && method != "" && e.Seq > p.seq[method] {
			m.fail(ctx, m.readPane(ctx, at, p, method))
		}
	}
}

func (m *model) update(ctx context.Context, id string) error {
	s, err := m.readSession(ctx, id, false)
	if gone(err) {
		delete(m.sessions, id)
		return nil
	}
	if err == nil && m.sessions != nil {
		m.sessions[id] = s
	}
	return err
}

// show calls changed when something other than a title has changed.
func (m *model) show() {
	next := wire.Status{
		Version: m.daemon,
		Rex: wire.RexStatus{
			Connected: m.connected, Error: m.failure,
			Version: m.version, Revision: m.revision, InstanceID: m.instance,
			NoInput: m.connected && m.rex != nil && m.rex.State().NoInput,
		},
		Agents: []wire.AgentPane{},
	}
	all := rexPanes{connected: m.connected, instance: m.instance, started: m.started, sessions: len(m.sessions)}
	tabs := map[string]tab{}
	for _, id := range slices.Sorted(maps.Keys(m.sessions)) {
		s := m.sessions[id]
		for _, w := range s.view.Windows {
			var panes []paneInfo
			var tiled, floats []wire.AgentPane
			for _, l := range w.Layers {
				for _, b := range l.Blocks {
					p := s.panes[b.BlockID]
					panes = append(panes, infoOf(b, p))
					if p != nil {
						all.panes = append(all.panes, rexPaneOf(id, w.WindowID, b, p))
					}
					if p == nil || p.agent.Kind == "" {
						continue
					}
					found := wire.AgentPane{
						SessionID: id, Session: s.view.Label, TabID: w.WindowID, Tab: w.Label,
						BlockID: b.BlockID, Label: b.Label, Title: p.title,
						Agent: string(p.agent.Kind), PID: p.agent.PID, Started: p.agent.Started, Folder: p.folder,
						Focused: s.view.ActiveWindowID == w.WindowID && w.FocusedBlockID == b.BlockID,
						State:   rex.PaneState(p.records).State,
					}
					next.Agents = append(next.Agents, found)
					if l.Kind == rex.LayerTiled {
						tiled = append(tiled, found)
					} else {
						floats = append(floats, found)
					}
				}
			}
			for _, info := range panes {
				tabs[info.block] = tab{
					id: w.WindowID, label: w.Label, focused: w.FocusedBlockID,
					active: s.view.ActiveWindowID == "" || s.view.ActiveWindowID == w.WindowID,
					agents: slices.Concat(tiled, floats), panes: panes,
				}
			}
		}
	}
	m.mu.Lock()
	m.all = all
	m.mu.Unlock()
	m.setTabs(tabs)
	old := m.status()
	m.mu.Lock()
	m.shown = next
	m.mu.Unlock()
	if next.Rex != old.Rex || !slices.EqualFunc(next.Agents, old.Agents, sameButTitle) {
		m.changed()
	}
	if m.showed != nil {
		m.showed()
	}
}

func rexPaneOf(session, window string, b rex.Block, p *pane) rexPane {
	found := rexPane{
		session: session, window: window, block: b.BlockID, flavor: b.Flavor, label: b.Label, title: p.title,
		agent: p.agent, cwd: p.folder,
	}
	procs := p.process.Ancestors
	if fg := p.process.Foreground; fg != nil {
		found.pid, found.program = fg.PID, cmp.Or(fg.Argv0, fg.Name)
		procs = append([]rex.Proc{*fg}, procs...)
	}
	for _, proc := range procs { // Rex can't tell the folder of root's programs
		found.cwd = cmp.Or(found.cwd, proc.Cwd)
	}
	return found
}

func infoOf(b rex.Block, p *pane) paneInfo {
	info := paneInfo{block: b.BlockID, label: b.Label}
	if p == nil || p.agent.Kind != "" {
		return info
	}
	info.started, info.port = p.started, p.port
	if code, known := p.process.ExitCode(); known {
		info.exit = &code
	}
	if fg := p.process.Foreground; fg != nil {
		info.program, info.pid, info.cwd = cmp.Or(fg.Argv0, fg.Name), fg.PID, fg.Cwd
	}
	return info
}
