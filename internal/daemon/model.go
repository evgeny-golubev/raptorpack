package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const rexCallTimeout = 5 * time.Second

// model follows Rex. Only the goroutine of run touches the fields below shown.
type model struct {
	daemon   string // its version
	log      *slog.Logger
	changed  func() // called after status has the change
	second   time.Duration
	children func(context.Context, int) ([]rex.Proc, error)
	started  func(context.Context, int) (int64, error)

	mu    sync.Mutex
	shown wire.Status

	rex       rex.API
	connected bool
	failure   string
	instance  string
	revision  int
	version   string
	attached  map[string]bool // nil until this connection has its bootstrap
	sessions  map[string]*session
	lookups   uint64

	background sync.WaitGroup
	found      chan found
	again      chan place
	retry      <-chan time.Time
}

type session struct {
	seq   uint64 // events up to it are already in view
	view  rex.View
	panes map[string]*pane
}

type pane struct {
	seq     uint64 // events up to it are already in the fields below
	hub     bool
	process rex.Process
	records []rex.StatusRecord
	title   string
	agent   agent.Identity
	folder  string
	lookup  uint64 // the newest one; the answers of others are out of date
}

type place struct{ session, block string }

type found struct {
	place
	lookup uint64
	agent  agent.Identity
	folder string
	err    error
}

func newModel(version string, log *slog.Logger, changed func()) *model {
	return &model{
		daemon: version, log: log, changed: changed, second: time.Second,
		children: agent.Children, started: agent.Started,
		shown: wire.Status{Version: version, Agents: []wire.AgentPane{}},
		found: make(chan found), again: make(chan place),
	}
}

func (m *model) status() wire.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.shown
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
	ctx, cancel := context.WithCancel(ctx)
	defer m.background.Wait()
	defer cancel()
	m.rex = api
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
		case f := <-m.found:
			m.use(f)
		case at := <-m.again:
			if p := m.pane(at); p != nil && m.attached != nil {
				m.fail(ctx, m.readPane(ctx, at, p, false))
			}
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
		m.instance, m.version, m.attached = b.ServerStatus.InstanceID, v.RexVersion, map[string]bool{}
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
		} else if !missing(err) {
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
		at := place{id, b.BlockID}
		p, known := &pane{hub: agent.IsHub(b.Label)}, m.pane(at)
		if known != nil {
			*p = *known
			p.hub = agent.IsHub(b.Label)
		}
		if known == nil || missed {
			if err := m.readPane(ctx, at, p, missed); err != nil {
				return nil, err
			}
		} else if p.hub != known.hub {
			m.setProcess(ctx, at, p, p.process, true)
		}
		if known == nil {
			m.lookAgain(ctx, at)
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

// lookAgain is for a pane opened with a command: its shell becomes the agent
// without a process_changed.
func (m *model) lookAgain(ctx context.Context, at place) {
	m.background.Go(func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(m.second):
		}
		select {
		case <-ctx.Done():
		case m.again <- at:
		}
	})
}

// readPane leaves unknown what Rex doesn't have, as for a pane just closed.
func (m *model) readPane(ctx context.Context, at place, p *pane, missed bool) error {
	var process rex.Process
	var status rex.ProgramStatus
	var title titleChanged
	var seqs []uint64
	for _, part := range []struct {
		method string
		out    any
	}{{"process", &process}, {"program_status", &status}, {"title", &title}} {
		ctx, cancel := context.WithTimeout(ctx, rexCallTimeout)
		seq, err := m.rex.Block(ctx, at.session, at.block, part.method, nil, part.out)
		cancel()
		if err != nil && !missing(err) {
			return err
		}
		seqs = append(seqs, seq)
	}
	p.seq, p.records, p.title = slices.Min(seqs), status.Records, title.Title
	m.setProcess(ctx, at, p, process, missed)
	return nil
}

func (m *model) call(ctx context.Context, method string, params, out any) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, rexCallTimeout)
	defer cancel()
	return m.rex.Call(ctx, method, params, out)
}

// missing tells that Rex doesn't have what was asked for, so asking again is
// no use.
func missing(err error) bool {
	refusal, ok := errors.AsType[*rex.Error](err)
	return ok && slices.Contains([]string{
		rex.CodeNotFound, rex.CodeSessionNotFound, rex.CodeMethodNotFound, rex.CodeNotSupported,
	}, refusal.Code)
}

func (m *model) pane(at place) *pane {
	if s := m.sessions[at.session]; s != nil {
		return s.panes[at.block]
	}
	return nil
}

// setProcess shows the agent at once, and looks up what needs ps in the
// background. With missed, the same PID can be another run.
func (m *model) setProcess(ctx context.Context, at place, p *pane, process rex.Process, missed bool) {
	id, folder, _ := agent.Detect(ctx, process, func(context.Context, int) (int64, error) { return 0, nil })
	sameWrapper := p.hub && id.Kind == "" && pid(process) != 0 && pid(process) == pid(p.process)
	p.process = process
	m.lookups++
	p.lookup = m.lookups

	switch {
	case sameWrapper: // what it ran may still run
	case id.Kind == p.agent.Kind && id.PID == p.agent.PID:
		p.folder = folder
		if p.agent.Started != 0 && !missed {
			return
		}
	default:
		p.agent, p.folder = id, folder
	}
	if id.Kind == "" && !p.hub {
		return
	}

	f, hub := found{place: at, lookup: p.lookup}, p.hub
	m.background.Go(func() {
		if hub {
			f.agent, f.folder, f.err = agent.DetectHub(ctx, process, m.children, m.started)
		} else {
			f.agent, f.folder, f.err = agent.Detect(ctx, process, m.started)
		}
		select {
		case <-ctx.Done():
		case m.found <- f:
		}
	})
}

func pid(p rex.Process) int {
	if p.Foreground == nil {
		return 0
	}
	return p.Foreground.PID
}

func (m *model) use(f found) {
	p := m.pane(f.place)
	if p == nil || p.lookup != f.lookup || f.err != nil && f.agent.Kind == "" {
		return
	}
	p.agent, p.folder = f.agent, f.folder
}

type titleChanged struct {
	Title string `json:"title"`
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
		return
	}
	if m.attached == nil {
		return // the rebuild reads it
	}
	var err error
	s := m.sessions[e.SessionID]
	switch {
	case e.Type == "session_created" || e.Type == "session_view_changed":
		if s == nil || e.Seq > s.seq {
			err = m.update(ctx, e.SessionID)
		}
	case s == nil:
	case e.BlockID != "":
		if p := s.panes[e.BlockID]; p != nil && e.Seq > p.seq {
			err = m.applyPane(ctx, p, e)
		}
	case e.Seq > s.seq:
		err = applyLayout(&s.view, e)
	}
	m.fail(ctx, err)
}

func (m *model) update(ctx context.Context, id string) error {
	s, err := m.readSession(ctx, id, false)
	if missing(err) {
		delete(m.sessions, id)
		return nil
	}
	if err == nil && m.sessions != nil {
		m.sessions[id] = s
	}
	return err
}

func applyLayout(v *rex.View, e rex.Event) error {
	var in struct {
		WindowID string `json:"window_id"`
		Label    string `json:"label"`
	}
	switch e.Type {
	case "active_window_changed", "window_label_changed", "session_label_changed":
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
	}
	switch e.Type {
	case "active_window_changed":
		v.ActiveWindowID = in.WindowID
	case "session_label_changed":
		v.Label = in.Label
	case "window_label_changed":
		for i := range v.Windows {
			if v.Windows[i].WindowID == in.WindowID {
				v.Windows[i].Label = in.Label
			}
		}
	}
	return nil
}

func (m *model) applyPane(ctx context.Context, p *pane, e rex.Event) error {
	switch e.Type {
	case "process_changed":
		var process rex.Process
		if err := json.Unmarshal(e.Payload, &process); err != nil {
			return err
		}
		m.setProcess(ctx, place{e.SessionID, e.BlockID}, p, process, false)
	case "program_status_changed":
		var in struct {
			Record rex.StatusRecord `json:"record"`
		}
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
		p.records = append(without(p.records, in.Record.ID), in.Record)
	case "program_status_removed":
		var in struct {
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
		p.records = without(p.records, in.IDs...)
	case "title_changed":
		var in titleChanged
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
		p.title = in.Title
	}
	return nil
}

func without(records []rex.StatusRecord, ids ...string) []rex.StatusRecord {
	return slices.DeleteFunc(slices.Clone(records), func(r rex.StatusRecord) bool { return slices.Contains(ids, r.ID) })
}

// show tells the subscribers when something they can see has changed.
func (m *model) show() {
	next := wire.Status{
		Version: m.daemon,
		Rex: wire.RexStatus{
			Connected: m.connected, Error: m.failure,
			Version: m.version, Revision: m.revision, InstanceID: m.instance,
		},
		Agents: []wire.AgentPane{},
	}
	for _, id := range slices.Sorted(maps.Keys(m.sessions)) {
		s := m.sessions[id]
		for _, w := range s.view.Windows {
			for _, l := range w.Layers {
				for _, b := range l.Blocks {
					p := s.panes[b.BlockID]
					if p == nil || p.agent.Kind == "" {
						continue
					}
					next.Agents = append(next.Agents, wire.AgentPane{
						SessionID: id, Session: s.view.Label, TabID: w.WindowID, Tab: w.Label,
						BlockID: b.BlockID, Label: b.Label, Title: p.title,
						Agent: string(p.agent.Kind), PID: p.agent.PID, Started: p.agent.Started, Folder: p.folder,
						Focused: s.view.ActiveWindowID == w.WindowID && w.FocusedBlockID == b.BlockID,
						State:   rex.PaneState(p.records).State,
					})
				}
			}
		}
	}
	if reflect.DeepEqual(next, m.status()) {
		return
	}
	m.mu.Lock()
	m.shown = next
	m.mu.Unlock()
	m.changed()
}
