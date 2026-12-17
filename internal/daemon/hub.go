package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	hubEvery     = 2 * time.Second // while a run is open, for an end that came without an event
	hubTimeout   = 600             // seconds
	hubLines     = 120
	hubMaxTask   = 200_000 // bytes, as of a post. A command line can't have much more
	hubShownTask = 1_000   // characters, in a list
)

// hubs are the Hub runs. Their panes are in ui.json too.
type hubs struct {
	ctx    context.Context // the daemon's, so that a start is never left half done
	talk   *talk
	model  *model
	ui     *uiState
	opener *opener
	log    *slog.Logger
	runs   *hub.Runs
	dir    string // of the runs' files
	home   string
	shell  string // the user's login shell
	every  time.Duration
	woken  chan struct{}

	mu sync.Mutex // held for a whole start, stop or look
}

func newHubs(ctx context.Context, t *talk, p paths.Paths) *hubs {
	return &hubs{
		ctx: ctx, talk: t, model: t.model, ui: t.ui, opener: newOpener(nil, t.binary, t.log, t.ui), log: t.log,
		runs: hub.NewRuns(t.store, p.Hub()), dir: p.Hub(), home: p.Home, shell: hub.LoginShell(os.Getenv("SHELL")),
		every: hubEvery, woken: make(chan struct{}, 1),
	}
}

// hubMethod gets the pane that the call came from. Only who is proven.
type hubMethod func(who talker, pane string, params json.RawMessage) (any, error)

func hubTaking[P any](do func(talker, string, P) (any, error)) hubMethod {
	return func(who talker, pane string, params json.RawMessage) (any, error) {
		var p P
		if json.Unmarshal(params, &p) != nil {
			return nil, errBadTalk
		}
		return do(who, pane, p)
	}
}

func (h *hubs) handle(to *server) {
	for method, do := range map[string]hubMethod{
		wire.MethodHubStart: hubTaking(h.start), wire.MethodHubRead: hubTaking(h.read),
		wire.MethodHubStatus: hubTaking(h.status), wire.MethodHubStop: hubTaking(h.stop),
	} {
		to.handleClient(method, func(ctx context.Context, c *client, params json.RawMessage) (any, *wire.Error) {
			if len(params) == 0 {
				params = json.RawMessage("{}")
			}
			result, err := h.talk.call(ctx, c, method, params, func(_ context.Context, who talker, params json.RawMessage) (any, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				return do(who, c.hello.Block, params)
			})
			switch {
			case err == nil:
				return result, nil
			case errors.Is(err, errBadTalk):
				return nil, &wire.Error{Code: wire.CodeBadParams, Message: err.Error()}
			case ctx.Err() != nil:
				return nil, &wire.Error{Code: "stopping", Message: "the daemon is stopping"}
			}
			return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		})
	}
}

// run finds out when runs end, until ctx does.
func (h *hubs) run(ctx context.Context) {
	if h.talk.broken != nil {
		return
	}
	defer h.model.watch(h.woken)()
	var cleaned time.Time
	failure := ""
	for ctx.Err() == nil {
		now := h.talk.now()
		h.mu.Lock()
		err := h.update()
		h.mu.Unlock()
		if err == nil && now.Sub(cleaned) >= cleanEvery {
			if err = h.runs.Clean(ctx, now); err == nil {
				cleaned = now
			}
		}
		again := cleanEvery
		unsettled, failed := h.runs.Unsettled(ctx, now)
		if unsettled {
			again = h.every
		}
		if err = cmp.Or(err, failed); err == nil {
			failure = ""
		} else if again = h.every; failure != err.Error() && ctx.Err() == nil {
			failure = err.Error()
			h.log.Error("Hub runs not up to date", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-h.woken:
		case <-time.After(again):
		}
	}
}

// update finds the runs that have ended. Hold mu, as for all that follow.
func (h *hubs) update() error {
	open, err := h.runs.Open(h.ctx)
	if err != nil {
		return err
	}
	find := h.look()
	for _, run := range open {
		err = cmp.Or(err, h.settle(run, find))
	}
	instance := ""
	if now := h.model.status().Rex; now.Connected {
		instance = now.InstanceID
	}
	left, failed := h.runs.Judge(h.ctx, instance, h.talk.now())
	if left { // so that the requests to them fail
		failed = cmp.Or(failed, h.talk.update(h.ctx))
		h.talk.tell()
	}
	return cmp.Or(err, failed)
}

// settle saves the end of a run, if it has ended.
func (h *hubs) settle(run hub.Run, find func(hub.Run) (hubPlace, error)) error {
	end, ended := h.runs.Recorded(run.ID)
	if !ended {
		// Rex may not know now, and then the next look does.
		if at, err := find(run); err != nil || at.open() {
			return nil
		}
		// The end is recorded before the pane closes, so there may be one by now.
		if end, ended = h.runs.Recorded(run.ID); !ended {
			end = hub.End{Status: hub.Stopped, At: h.talk.now().Unix()}
			if run.Block == "" {
				end.Status, end.Why = hub.Failed, "the daemon ended while it opened this run"
			}
		}
	}
	first, err := h.runs.End(h.ctx, run.ID, end)
	if err != nil || !first {
		return err
	}
	h.talk.tell()
	// When Rex Server ends, it can bring back a stopped one's pane with only a shell, which
	// is closed by its record.
	if end.Status != hub.Stopped {
		h.forget(run)
		if run.OpenerBlock != "" {
			h.perform("client.tab.unread", map[string]any{"block_id": run.OpenerBlock, "unread": true}, true)
		}
	}
	return nil
}

func (h *hubs) forget(run hub.Run) {
	if err := h.ui.removePane(run.Instance, run.Block); err != nil {
		h.log.Warn("ui.json not saved", "pane", run.Block, "err", err)
	}
}

// hubPlace is where a run's pane is. Without a layer it's closed.
type hubPlace struct {
	session string
	view    rex.View
	tab     rex.Window
	layer   rex.Layer
}

func (p hubPlace) open() bool { return p.layer.LayerID != "" }

func (p hubPlace) state() string {
	switch {
	case !p.open():
		return "closed"
	case p.layer.Kind == rex.LayerTiled:
		return "docked"
	case p.layer.State == "minimized":
		return "minimized"
	}
	return "normal"
}

// look gives a function that finds the panes of runs as they are now. It asks Rex itself,
// since the model may be behind, and once for each session.
func (h *hubs) look() func(hub.Run) (hubPlace, error) {
	server := h.model.status()
	type answer struct {
		view rex.View
		err  error
	}
	views := map[string]answer{}
	return func(run hub.Run) (hubPlace, error) {
		if !server.Rex.Connected {
			return hubPlace{}, errNoRex
		}
		// After a restart of Rex the same block can be back, but without its program.
		if run.Block == "" || run.Instance != server.Rex.InstanceID {
			return hubPlace{}, nil
		}
		session := run.Session
		for _, a := range server.Agents {
			if a.BlockID == run.Block {
				session = a.SessionID // its tab may have moved to another one
			}
		}
		seen, asked := views[session]
		if !asked {
			seen.err = h.call("session.view", map[string]any{"session_id": session}, &seen.view)
			if gone(seen.err) {
				seen.err = nil
			}
			views[session] = seen
		}
		if seen.err != nil {
			return hubPlace{}, seen.err
		}
		for _, tab := range seen.view.Windows {
			for _, layer := range tab.Layers {
				if slices.ContainsFunc(layer.Blocks, func(b rex.Block) bool { return b.BlockID == run.Block }) {
					return hubPlace{session, seen.view, tab, layer}, nil
				}
			}
		}
		if h.model.status().Rex != server.Rex {
			return hubPlace{}, errNoRex
		}
		return hubPlace{}, nil
	}
}

func (h *hubs) call(method string, params, out any) error {
	if h.opener.rex == nil {
		if h.opener.rex = h.model.connection(); h.opener.rex == nil {
			return errNoRex
		}
	}
	return h.opener.call(h.ctx, method, params, out)
}

func (h *hubs) block(run hub.Run, at hubPlace, method string, args, out any) error {
	ctx, cancel := context.WithTimeout(h.ctx, h.opener.limit)
	defer cancel()
	_, err := h.opener.rex.Block(ctx, at.session, run.Block, method, args, out)
	return err
}

// perform has Rex.app do something, all of them or only the first that can. Nothing
// depends on it, and without any it does nothing.
func (h *hubs) perform(action string, args map[string]any, all bool) {
	var found struct {
		Clients []struct {
			ID string `json:"client_id"`
		} `json:"clients"`
	}
	err := h.call("client.list", map[string]any{"kinds": []string{"app"}}, &found)
	for _, c := range found.Clients {
		failed := h.call("client.perform", map[string]any{
			"client_id": c.ID, "action": action, "args": args, "timeout_ms": 2000,
		}, nil)
		if failed == nil && !all {
			return
		}
		err = cmp.Or(err, failed)
	}
	if err != nil && !errors.Is(err, errNoRex) && !errors.Is(err, rex.ErrDisconnected) {
		h.log.Warn("Rex.app didn't do it", "action", action, "err", err)
	}
}

func (h *hubs) start(who talker, pane string, p wire.HubStart) (any, error) {
	kind, mode := agent.Kind(strings.ToLower(p.Agent)), cmp.Or(hub.Mode(p.Mode), hub.Oneshot)
	command := hub.Command{Agent: kind, Mode: mode, Task: p.Task, Model: p.Model, Args: p.Args, ReadOnly: p.ReadOnly}
	_, _, err := command.Argv()
	switch {
	case err != nil:
		return nil, err
	case p.Timeout < 0 || p.Timeout > 1e9:
		return nil, errBadTalk
	case len(p.Task) > hubMaxTask:
		return nil, fmt.Errorf("the task has %d bytes, and it can have %d at most: save it in a file and name that", len(p.Task), hubMaxTask)
	case strings.Contains(p.Task+p.Model+p.Args+p.Folder, "\x00"):
		return nil, errors.New("the command line of an agent can't have a zero byte")
	}
	server := h.model.status().Rex
	if !server.Connected {
		return nil, errNoRex
	}
	parent := cmp.Or(p.Parent, pane)
	session, window, err := h.where(parent, p.Session)
	if err != nil {
		return nil, err
	}
	folder, err := h.folder(p.Folder, session, parent)
	if err != nil {
		return nil, err
	}
	tab, err := h.talk.threads.TabOf(h.ctx, window)
	if err != nil {
		return nil, err
	}
	if tab.ID == 0 {
		return nil, errors.New("the tab is too new, so try again")
	}
	opener, err := h.talk.threads.MemberIn(h.ctx, parent)
	if err != nil {
		return nil, err
	}

	now := h.talk.now().Unix()
	run := hub.Run{
		ID: hub.NewID(kind), Tab: tab.ID, Opener: opener.ID, OpenerBlock: parent, Agent: kind, Mode: mode, Task: p.Task,
		Model: p.Model, Args: p.Args, Folder: folder, Instance: server.InstanceID, RexSeen: now, Started: now,
	}
	var member threads.Member
	if mode != hub.Oneshot {
		role := threads.Hub
		if mode == hub.Partner {
			role = threads.Partner
		}
		if member, err = h.talk.threads.AddHub(h.ctx, tab.ID, string(kind), role, folder); err != nil {
			return nil, err
		}
		run.Member, command.Task = member.ID, hub.FirstPrompt(p.Task, member.Name, h.talk.binary)
	}
	e := hub.Exec{Dir: h.dir, ID: run.ID, Mode: mode, Folder: folder, Label: hub.Label(kind, p.Task)}
	if mode == hub.Oneshot {
		e.Limit = time.Duration(cmp.Or(p.Timeout, hubTimeout)) * time.Second
	}
	if e.Argv, e.Stream, err = command.Argv(); err != nil {
		return nil, err
	}
	// Before its pane, so that even an end at once has a run to belong to.
	if err := h.runs.Add(h.ctx, run); err != nil {
		return nil, err
	}
	defer func() { h.talk.tell(); wake(h.woken) }()
	run.Block, err = h.opener.open(h.ctx, openPane{
		instance: server.InstanceID, session: session, tab: window, label: e.Label, folder: folder,
		args: e.Args(), shell: h.shell, bounds: [4]float64{0.1, 0.08, 0.8, 0.78}, minimized: true,
	})
	if unanswered(err) {
		err = fmt.Errorf("%w. Rex gave no answer, so look for a float %q before you try again", err, e.Label)
	}
	if err != nil {
		return nil, h.notStarted(run, err)
	}
	if err := h.runs.SetPane(h.ctx, run.ID, run.Block); err != nil {
		// Nothing could find the pane later.
		_ = h.call("block.close", map[string]any{"session_id": session, "block_id": run.Block}, nil)
		h.forget(run)
		return nil, h.notStarted(run, err)
	}

	var started wire.HubStarted
	if mode != hub.Oneshot {
		if err := h.join(who, tab, member, run, p); err != nil {
			started.Note = "The agent runs, but its task isn't in the conversation: " + err.Error()
			h.log.Warn("a Hub agent's task isn't in the conversation", "run", run.ID, "err", err)
		}
	}
	if started.HubRun, err = h.shown(run.ID); err != nil {
		return nil, err
	}
	return started, nil
}

// notStarted ends a run whose pane didn't open.
func (h *hubs) notStarted(run hub.Run, why error) error {
	_, err := h.runs.End(h.ctx, run.ID, hub.End{Status: hub.Failed, At: h.talk.now().Unix(), Why: why.Error()})
	return errors.Join(why, err, h.update())
}

// join posts the first task, which the agent has already, and gives its name to the
// agent in the pane. In this order the task can't be delivered once more.
func (h *hubs) join(who talker, tab threads.Tab, member threads.Member, run hub.Run, p wire.HubStart) error {
	var failed error
	if strings.TrimSpace(p.Task) != "" && (p.Announce == nil || *p.Announce) {
		name := member.Name
		if who.Author != threads.Agent {
			who.Tab = tab.ID
		} else if who.Tab != tab.ID {
			name = tab.Address + "/" + name
		}
		post, err := h.talk.threads.Ask(h.ctx, who.Caller, 0, []string{name}, p.Task, h.talk.now())
		if err == nil {
			_, err = h.talk.threads.MarkDelivered(h.ctx, post.Requests[0].ID, h.talk.now())
		}
		failed = err
	}
	err := h.talk.threads.SetPane(h.ctx, member.ID, run.Block)
	// The last picture of Rex can have the agent already.
	h.talk.updating.Lock()
	h.talk.synced = nil
	h.talk.updating.Unlock()
	err = cmp.Or(err, h.talk.update(h.ctx))
	h.talk.tell()
	return cmp.Or(failed, err)
}

// where finds the parent's tab, else the one that the session shows.
func (h *hubs) where(parent, session string) (sessionID, tab string, err error) {
	var list struct {
		Sessions []rex.Session `json:"sessions"`
	}
	if err := h.call("session.list", nil, &list); err != nil {
		return "", "", err
	}
	for _, s := range list.Sessions {
		if session != "" && s.SessionID != session {
			continue
		}
		var v rex.View
		if err := h.call("session.view", map[string]any{"session_id": s.SessionID}, &v); err != nil && !gone(err) {
			return "", "", err
		}
		if tab, layer := paneIn(v, parent); layer != "" {
			return s.SessionID, tab.WindowID, nil
		}
		for _, w := range v.Windows {
			if session != "" && inFront(v, w) {
				return s.SessionID, w.WindowID, nil
			}
		}
	}
	if session != "" {
		return "", "", fmt.Errorf("there is no session %q with a tab", session)
	}
	return "", "", errors.New("the tab to run in wasn't found: run this in a Rex pane, or name a pane or a session")
}

func (h *hubs) folder(named, session, parent string) (string, error) {
	isFolder := func(path string) bool {
		info, err := os.Stat(path)
		return filepath.IsAbs(path) && err == nil && info.IsDir()
	}
	switch {
	case isFolder(named):
		return named, nil
	case named != "":
		return "", fmt.Errorf("%q isn't the full path of a folder", named)
	}
	var process rex.Process
	at := hubPlace{session: session}
	if h.block(hub.Run{Block: parent}, at, "process", nil, &process) == nil && process.Foreground != nil && isFolder(process.Foreground.Cwd) {
		return process.Foreground.Cwd, nil
	}
	return h.home, nil
}

// shown is a run as it is now.
func (h *hubs) shown(id string) (wire.HubRun, error) {
	run, at, err := h.now(id)
	if err != nil && !errors.Is(err, errHubUnknown) {
		return wire.HubRun{}, err
	}
	return h.wire(run, at, err), nil
}

// errHubUnknown says that Rex can't tell where a run's pane is.
var errHubUnknown = errors.New("can't tell whether the run's pane is open")

func (h *hubs) now(id string) (hub.Run, hubPlace, error) {
	if err := h.update(); err != nil {
		return hub.Run{}, hubPlace{}, err
	}
	run, err := h.runs.Get(h.ctx, id)
	if err != nil {
		return run, hubPlace{}, err
	}
	at, err := h.look()(run)
	if err != nil {
		err = fmt.Errorf("%w: %w", errHubUnknown, err)
	}
	return run, at, err
}

func (h *hubs) wire(run hub.Run, at hubPlace, unknown error) wire.HubRun {
	shown := wire.HubRun{
		ID: run.ID, Agent: string(run.Agent), Mode: string(run.Mode), Task: run.Task, Model: run.Model, Args: run.Args,
		Folder: run.Folder, Name: run.Name, SessionID: run.Session, TabID: run.Window, Parent: run.OpenerBlock,
		BlockID: run.Block, Status: string(run.Status), StoppedBy: run.StoppedBy, Error: run.Error, ExitCode: run.ExitCode,
		Started: run.Started, Finished: run.Ended,
	}
	if unknown != nil {
		return shown
	}
	shown.Layer = at.state()
	if !at.open() {
		return shown
	}
	shown.SessionID, shown.TabID, shown.LayerID = at.session, at.tab.WindowID, at.layer.LayerID
	var reported rex.ProgramStatus
	if h.block(run, at, "program_status", nil, &reported) == nil {
		state := rex.PaneState(reported.Records)
		shown.State, shown.Kind, shown.Msg = state.State, state.Kind, state.Msg
	}
	return shown
}

func (h *hubs) status(who talker, pane string, p wire.HubStatus) (any, error) {
	if p.ID != "" {
		run, err := h.shown(p.ID)
		return wire.HubRuns{Runs: []wire.HubRun{run}}, err
	}
	if err := h.update(); err != nil {
		return nil, err
	}
	var found []hub.Run
	var err error
	switch {
	case p.Parent != "":
		found, err = h.runs.OpenedFrom(h.ctx, p.Parent)
	case p.Session != "":
		found, err = h.runs.In(h.ctx, p.Session)
	default:
		found, err = h.runs.Beside(h.ctx, who.tab.ID)
	}
	if err != nil {
		return nil, err
	}
	find, all := h.look(), wire.HubRuns{Runs: []wire.HubRun{}}
	for _, run := range found {
		if task := []rune(run.Task); len(task) > hubShownTask {
			run.Task = string(task[:hubShownTask-1]) + "…"
		}
		at, unknown := find(run)
		all.Runs = append(all.Runs, h.wire(run, at, unknown))
	}
	return all, nil
}

func (h *hubs) read(_ talker, _ string, p wire.HubRead) (any, error) {
	run, at, unknown := h.now(p.ID)
	if unknown != nil && !errors.Is(unknown, errHubUnknown) {
		return nil, unknown
	}
	answer := wire.HubOutput{HubRun: h.wire(run, at, unknown)}
	ended := run.Status != hub.Running
	switch {
	case ended && (run.Mode == hub.Oneshot || !at.open()):
		answer.Output = h.runs.Saved(run)
	case unknown != nil:
		return nil, unknown
	default:
		var err error
		if answer.Output, err = h.screen(run, at, cmp.Or(p.Lines, hubLines)); err != nil {
			return nil, fmt.Errorf("the run's pane wasn't read: %w", err)
		}
	}
	return answer, nil
}

func (h *hubs) screen(run hub.Run, at hubPlace, lines int) (string, error) {
	var s hub.Screen
	// Without unwrap a narrow pane would cut the agent's lines.
	if err := h.block(run, at, "format", map[string]any{"unwrap": true, "trim": true, "max_bytes": hub.ScreenSize}, &s); err != nil {
		return "", err
	}
	return s.Last(lines, func(offset int) (part hub.ScreenPart, err error) {
		err = h.block(run, at, "blob_read", map[string]any{"id": s.ID, "offset": offset, "max_bytes": hub.ScreenSize}, &part)
		return part, err
	})
}

// stop also keeps a partner that has ended from coming back.
func (h *hubs) stop(_ talker, _ string, p wire.HubStop) (any, error) {
	run, at, err := h.now(p.ID)
	if err != nil && (run.Status == hub.Running || !errors.Is(err, errHubUnknown)) {
		return nil, err
	}
	if at.open() {
		err := h.call("block.close", map[string]any{"session_id": at.session, "block_id": run.Block}, nil)
		if err != nil && !gone(err) {
			return nil, fmt.Errorf("the run's pane didn't close: %w", err)
		}
	}
	h.forget(run)
	if err := errors.Join(h.runs.Stop(h.ctx, run.ID, h.talk.now()), h.update()); err != nil {
		return nil, err
	}
	h.talk.tell()
	wake(h.woken)
	if h.lostFocus(run, at) {
		h.perform("client.navigate.back", map[string]any{}, false)
	}
	return h.shown(run.ID)
}

// lostFocus tells whether the closed pane had the focus, and Rex gave it to another pane
// than the one the run was opened from.
func (h *hubs) lostFocus(run hub.Run, was hubPlace) bool {
	before, layer := paneIn(was.view, run.OpenerBlock)
	if !was.open() || layer == "" || before.WindowID != was.tab.WindowID || !inFront(was.view, was.tab) || was.tab.FocusedBlockID != run.Block {
		return false
	}
	var now rex.View
	if h.call("session.view", map[string]any{"session_id": was.session}, &now) != nil {
		return false
	}
	after, layer := paneIn(now, run.OpenerBlock)
	return layer != "" && after.FocusedBlockID != run.OpenerBlock
}
