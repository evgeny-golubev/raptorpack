package daemon

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var errNotInTab = errors.New("the pane isn't in the plugin's tab")

// tabInfo makes what plugins get to know of the tab of one pane. It reads the
// sessions of the tab's agents in the background, each at most every pollEvery,
// and wakes woken when that changed something. Safe for use from several
// goroutines, and it needs no follower.
type tabInfo struct {
	model *model
	from  *sources
	ui    *uiState // whose strips are left out; nil leaves none out
	woken chan struct{}

	mu     sync.Mutex
	agents map[string]*tabAgent // by block ID
}

// tabAgent is what is known of one run of an agent.
type tabAgent struct {
	pane    wire.AgentPane
	readAt  time.Time // when its last reading began
	busy    bool      // while a reading goes on, which alone uses session and view
	session *agent.Session
	view    *view                // its transcript as far as it has been read
	running []plugin.TabSubagent // never changed, as a sent Tab shares it
}

func newTabInfo(m *model, from *sources, ui *uiState, woken chan struct{}) *tabInfo {
	return &tabInfo{model: m, from: from, ui: ui, woken: woken, agents: map[string]*tabAgent{}}
}

// strips are the panes of our strips, whatever their labels.
func (i *tabInfo) strips() map[string]bool {
	found := map[string]bool{}
	if i.ui == nil {
		return found
	}
	for block, p := range i.ui.panes(i.model.status().Rex.InstanceID) {
		if p.Plugin != "" {
			found[block] = true
		}
	}
	return found
}

// of is the Tab of own's tab, without own, strips and helper panes, and when to
// call it again for fresh sessions, or zero. The readings that are due start
// here and end with ctx.
func (i *tabInfo) of(ctx context.Context, own string) (plugin.Tab, time.Time) {
	t := i.model.tab(own)
	strips := i.strips()
	left := func(block, label string) bool { return block == own || strips[block] || helperPane(label) }
	data := plugin.Tab{Agents: []plugin.TabAgent{}, Panes: []plugin.TabPane{}}
	now := time.Now()
	var next time.Time
	i.mu.Lock()
	defer i.mu.Unlock()
	agents := map[string]*tabAgent{}
	byBlock := map[string]plugin.TabAgent{}
	for _, p := range t.agents {
		if left(p.BlockID, p.Label) {
			continue
		}
		a := i.agents[p.BlockID]
		if a == nil || a.pane.Agent != p.Agent || a.pane.PID != p.PID || a.pane.Started != p.Started {
			a = &tabAgent{}
		}
		a.pane = p
		agents[p.BlockID] = a
		if !a.busy && !now.Before(a.readAt.Add(pollEvery)) {
			i.read(ctx, a, now)
		}
		due := a.readAt.Add(pollEvery)
		if a.busy { // its end wakes woken, and a long one would make due past
			due = now.Add(pollEvery)
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
		info := a.info(t.focused)
		byBlock[p.BlockID] = info
		data.Agents = append(data.Agents, info)
	}
	i.agents = agents
	for _, p := range t.panes {
		if left(p.block, p.label) {
			continue
		}
		pane := plugin.TabPane{
			Block: p.block, Label: p.label, Program: p.program, Pid: p.pid, Started: p.started,
			Cwd: p.cwd, Exit: p.exit, Port: p.port, Focused: p.block == t.focused,
		}
		if a, ok := byBlock[p.block]; ok { // the model leaves these out for an agent's pane
			pane.Pid, pane.Started, pane.Cwd = a.Pid, a.Started, a.Cwd
		}
		data.Panes = append(data.Panes, pane)
	}
	return data, next
}

func (a *tabAgent) info(focused string) plugin.TabAgent {
	p := a.pane
	info := plugin.TabAgent{
		Block: p.BlockID, Agent: p.Agent, State: p.State, Started: p.Started, Pid: p.PID, Cwd: p.Folder,
		Focused: p.BlockID == focused, Subagents: a.running,
	}
	if s := a.session; s != nil {
		info.Name, info.Model, info.Effort, info.Transcript = s.Title, cmp.Or(s.Model, s.ModelLabel), s.Effort, s.Transcript
		info.Started, info.Cwd = cmp.Or(p.Started, s.Started), cmp.Or(s.Folder, p.Folder)
		if info.State == rex.PaneUnknown && s.State != agent.Unknown {
			info.State = string(s.State) // the same words
		}
	}
	if info.Subagents == nil {
		info.Subagents = []plugin.TabSubagent{}
	}
	return info
}

// read starts a reading of the agent's session in the background.
func (i *tabInfo) read(ctx context.Context, a *tabAgent, now time.Time) {
	a.busy, a.readAt = true, now
	pane, old, oldView := a.pane, a.session, a.view
	go func() {
		limited, cancel := context.WithTimeout(ctx, sourceLimit)
		defer cancel()
		session, v, running := i.readAgent(limited, pane, old, oldView)
		i.mu.Lock()
		defer i.mu.Unlock()
		changed := !reflect.DeepEqual(session, a.session) || !reflect.DeepEqual(running, a.running)
		a.busy, a.session, a.view, a.running = false, session, v, running
		if changed {
			wake(i.woken)
		}
	}()
}

// readAgent finds the session, reads on in its transcript and gives its running
// subagents. Without a session the old one stays, as an adapter that can't tell
// which one it is finds none.
func (i *tabInfo) readAgent(ctx context.Context, p wire.AgentPane, s *agent.Session, v *view) (*agent.Session, *view, []plugin.TabSubagent) {
	kind := agent.Kind(p.Agent)
	adapter := i.from.adapters[kind]
	if adapter == nil {
		return s, v, nil
	}
	pane := agent.Pane{Identity: agent.Identity{Kind: kind, PID: p.PID, Started: p.Started}, Folder: p.Folder, Title: p.Title}
	if found, err := adapter.Session(ctx, pane); err == nil && found != nil {
		s = found
	}
	if s == nil || s.Transcript == "" {
		return s, nil, nil
	}
	if v == nil || v.path != s.Transcript {
		v = newView(kind, s)
	}
	for more := true; more && ctx.Err() == nil; {
		more, _ = v.read()
	}
	if v.state == nil {
		return s, v, nil
	}
	if v.agentsDue(s.State == agent.Working) {
		if found, err := adapter.Subagents(ctx, s, v.finishedIDs()); err == nil {
			v.list(found)
		}
	}
	for len(v.unread) > 0 && ctx.Err() == nil {
		v.readAgent()
	}
	now := time.Now()
	var running []plugin.TabSubagent
	for _, a := range v.lanes {
		if sessiontab.AgentRunning(a, now) {
			running = append(running, plugin.TabSubagent{Type: a.Type, Description: a.Description, Started: a.Start})
		}
	}
	return s, v, running
}

// focus gives the focus to block when it's in own's tab. Rex is asked where both
// are, since the model may be behind.
func (i *tabInfo) focus(own, block string) error {
	api := i.model.connection()
	if api == nil {
		return errNoRex
	}
	ctx, cancel := context.WithTimeout(context.Background(), i.model.limit)
	defer cancel()
	var list struct {
		Sessions []rex.Session `json:"sessions"`
	}
	if _, err := api.Call(ctx, "session.list", nil, &list); err != nil {
		return err
	}
	for _, s := range list.Sessions {
		var v rex.View
		if _, err := api.Call(ctx, "session.view", map[string]any{"session_id": s.SessionID}, &v); err != nil {
			return err
		}
		mine, layer := paneIn(v, own)
		if layer == "" {
			continue
		}
		if theirs, layer := paneIn(v, block); layer == "" || theirs.WindowID != mine.WindowID {
			return errNotInTab
		}
		_, err := api.Call(ctx, "session.focus_block", map[string]any{"session_id": s.SessionID, "block_id": block}, nil)
		return err
	}
	return errNotInTab
}
