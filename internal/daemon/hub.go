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
	"github.com/evgeny-golubev/raptorpack/internal/deliver"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	hubEvery     = 2 * time.Second // while a run is open, for an end that came without an event
	hubTimeout   = 600             // seconds
	hubLines     = 120
	hubMaxTask   = threads.MaxPost // bytes, as the task is posted. A command line can't have much more
	hubShownTask = 1_000           // characters, in a list
	newTabWait   = 10 * time.Second
)

var restoreWait = 20 * time.Second // for the panes that Rex brings back after its restart

var hubBounds = [4]float64{0.1, 0.08, 0.8, 0.78} // of its float: x, y, width and height, as parts of the tab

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
	pause  time.Duration // before Enter, which some agents drop right after a paste
	newTab time.Duration // until the conversation knows a tab that was just opened
	woken  chan struct{}

	visited func(block string) // told of a pane before the user goes there through us

	adapters agentFiles

	// reports are those of the interactive runs that were asked for one, by run ID. Only the
	// goroutine of run touches them.
	reports map[string]*runReport

	// restored are the Hub panes that were open when the Rex Server before this one
	// ended, which it can bring back with only a login shell, until restoredBy.
	instance   string
	restored   map[string]uiPane
	restoredBy time.Time
	settling   sync.Mutex // also held to change instance and restoredBy, for settledPanes

	mu    sync.Mutex // held for a whole call or look, so also from a paste to its Enter
	ended []string   // the runs with a report that settle ended since the last readResults
}

func newHubs(ctx context.Context, t *talk, p paths.Paths, adapters map[agent.Kind]agent.Adapter) *hubs {
	return &hubs{
		ctx: ctx, talk: t, model: t.model, ui: t.ui, opener: newOpener(nil, t.binary, t.log, t.ui), log: t.log,
		runs: hub.NewRuns(t.store, p.Hub()), dir: p.Hub(), home: p.Home, shell: hub.LoginShell(os.Getenv("SHELL")),
		every: hubEvery, pause: deliver.EnterPause, newTab: newTabWait, woken: make(chan struct{}, 1), adapters: adapters,
		visited: func(string) {},
		reports: map[string]*runReport{},
	}
}

func (h *hubs) handle(to *server) {
	h.talk.serve(to, map[string]talkMethod{
		wire.MethodHubStart: h.locked(taking(h.start)), wire.MethodHubRead: h.locked(taking(h.read)),
		wire.MethodHubStatus: h.locked(taking(h.status)), wire.MethodHubStop: h.locked(taking(h.stop)),
		wire.MethodHubSend: h.locked(taking(h.send)), wire.MethodHubToggle: h.locked(taking(h.toggle)),
		wire.MethodHubDock: h.locked(taking(h.dock)), wire.MethodHubFloat: h.locked(taking(h.float)),
	})
}

// locked holds mu for the whole call. The method works with the daemon's ctx, so that a
// change is never left half done. A client that left while it waited for mu gets nothing
// done, as it may have told its user to try again.
func (h *hubs) locked(do talkMethod) talkMethod {
	return func(ctx context.Context, who talker, params json.RawMessage) (any, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return do(ctx, who, params)
	}
}

// run finds out when runs end, until ctx does.
func (h *hubs) run(ctx context.Context) {
	if h.talk.broken != nil {
		return
	}
	defer h.model.watch(h.woken)()
	// Without Rex nothing could mark the tab of a run that ended before this daemon.
	select {
	case <-ctx.Done():
	case <-h.talk.first:
	case <-time.After(h.talk.patience):
	}
	_ = h.readResults(ctx) // finds the transcripts of runs that are about to be ended. An error comes again below
	var cleaned time.Time
	failure := ""
	for ctx.Err() == nil {
		news := h.talk.next() // also tells that the tabs are back after a restart of Rex
		now := h.talk.now()
		h.mu.Lock()
		restoring := false
		err := h.update()
		if err == nil {
			err = h.restore() // a partner that can't come back keeps no other pane open
			restoring = h.closeRestored()
		}
		h.mu.Unlock()
		if err == nil {
			err = h.remember()
		}
		err = cmp.Or(err, h.readResults(ctx)) // also while a partner can't come back
		if err == nil && now.Sub(cleaned) >= cleanEvery {
			if err = h.runs.Clean(ctx, now); err == nil {
				cleaned = now
			}
		}
		again := cleanEvery
		unsettled, failed := h.runs.Unsettled(ctx, now)
		if unsettled || restoring {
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
		case <-news:
		case <-time.After(again):
		}
	}
}

// remember saves how the partners' agents resume, which is known only while they run.
func (h *hubs) remember() error {
	open, err := h.runs.Open(h.ctx)
	for _, run := range open {
		if run.Mode != hub.Partner {
			continue
		}
		found := h.sessionOf(run)
		if found == nil || found.ID != "" && found.Transcript == "" {
			continue // without a message in it an agent can't resume it
		}
		argv := h.adapters[run.Agent].ResumeArgv(found)
		if len(argv) == 0 {
			continue // a session not known for now keeps the saved one
		}
		err = cmp.Or(err, h.runs.SetResume(h.ctx, run.ID, hub.ResumeArgv(run.Agent, run.Args, argv)))
	}
	return err
}

// sessionOf is that of the agent in an open run's pane, or nil while it isn't known.
func (h *hubs) sessionOf(run hub.Run) *agent.Session {
	now := h.model.status()
	i := slices.IndexFunc(now.Agents, func(a wire.AgentPane) bool {
		return run.Instance == now.Rex.InstanceID && a.BlockID == run.Block && a.Agent == string(run.Agent)
	})
	if i < 0 {
		return nil
	}
	return h.session(now.Agents[i])
}

// runReport follows the transcript of an interactive run's agent for what it reports.
type runReport struct {
	path    string
	reader  *transcript.Reader // nil while the transcript isn't known
	looked  bool               // whether a transcript of it was read
	failure string             // the last one logged
}

// readsReport tells whether the run's result comes from its agent's transcript.
func readsReport(run hub.Run) bool { return run.Reported && run.Mode == hub.Interactive }

// readResults saves the result of each turn of the interactive runs that were asked for a
// report. A new prompt takes back the one before. A run that has ended is read once more,
// for what came after the last look.
func (h *hubs) readResults(ctx context.Context) error {
	h.mu.Lock()
	for _, id := range h.ended {
		if h.reports[id] == nil { // it ended before any look
			h.reports[id] = &runReport{}
		}
	}
	h.ended = nil
	h.mu.Unlock()
	open, err := h.runs.Open(ctx)
	if err != nil {
		return err
	}
	going := map[string]bool{}
	for _, run := range open {
		if !readsReport(run) {
			continue
		}
		going[run.ID] = true
		r := h.reports[run.ID]
		if r == nil {
			r = &runReport{}
			h.reports[run.ID] = r
		}
		found := h.sessionOf(run)
		if found != nil && found.Transcript != "" && found.Transcript != r.path {
			r.path, r.reader = found.Transcript, transcript.NewReader(found.Transcript, string(run.Agent))
		}
	}
	for id, r := range h.reports {
		if r.reader != nil {
			unread := readToEnd(ctx, r.reader)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			switch {
			case unread == nil:
				r.looked, r.failure = true, ""
			case r.failure != unread.Error():
				r.failure = unread.Error()
				h.log.Warn("the result of "+id+" can't be read", "err", unread)
			}
			if unread == nil && r.reader.State.Turn.Seq != 0 { // a new session has no turn yet
				set, failed := h.runs.SetResult(ctx, id, r.reader.State.Result())
				if failed != nil {
					err = cmp.Or(err, failed)
					continue
				}
				if set {
					h.talk.tell()
				}
			}
		}
		if !going[id] {
			err = cmp.Or(err, h.endReport(ctx, id, r))
		}
	}
	return err
}

// endReport drops a run that has ended. When none of its transcript could be read, as when
// it ended while no daemon ran, nobody can say that it gave no result.
func (h *hubs) endReport(ctx context.Context, id string, r *runReport) error {
	r.reader = nil // read for the last time, also when the rest fails and comes again
	if !r.looked {
		if err := h.runs.NotRead(ctx, id); err != nil {
			return err
		}
		h.talk.tell()
	}
	delete(h.reports, id)
	return nil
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
	return cmp.Or(err, failed, h.runs.Follow(h.ctx))
}

// restore opens the partners again that went down with Rex.
func (h *hubs) restore() error {
	server := h.model.status().Rex
	if !server.Connected {
		return nil
	}
	wanted, err := h.runs.Wanted(h.ctx, server.InstanceID)
	for _, run := range wanted {
		if failed := h.reopen(run, server); failed != nil {
			err = errors.Join(err, fmt.Errorf("partner %s after a restart of Rex: %w", run.ID, failed))
		}
	}
	return err
}

// closeRestored closes the Hub panes that Rex brought back from before its restart with
// only an idle login shell in them, as their runs are reopened in new panes or have
// ended. A pane of this Rex Server is never one of them. It tells whether some are
// left to look at again.
func (h *hubs) closeRestored() bool {
	server := h.model.status().Rex
	if !server.Connected {
		return false
	}
	if server.InstanceID != h.instance {
		h.settling.Lock()
		h.instance, h.restoredBy = server.InstanceID, h.talk.now().Add(restoreWait)
		h.settling.Unlock()
		h.restored = map[string]uiPane{}
		for block, p := range h.ui.earlierPanes(server.InstanceID) {
			if agent.IsHub(p.Label) {
				h.restored[block] = p
			}
		}
	}
	if len(h.restored) == 0 {
		return false
	}
	current := h.ui.panes(server.InstanceID)
	waiting := h.talk.now().Before(h.restoredBy)
	views := map[string]rex.View{}
	for block, p := range h.restored {
		if _, ours := current[block]; !ours {
			idle, known := h.restoredShell(views, block, p)
			if !known && waiting {
				continue
			}
			if idle {
				err := h.closePane(p.Session, block)
				delete(views, p.Session)
				if err != nil && !gone(err) {
					h.log.Warn("restored Hub pane not closed", "pane", block, "err", err)
					if waiting {
						continue
					}
				}
			}
		}
		delete(h.restored, block)
	}
	return len(h.restored) > 0
}

// restoredShell tells whether the pane is back as an idle login shell. Known is false
// while it isn't back, its shell still starts, it's the last pane tiled in its tab,
// whose close would close the tab, or Rex can't tell.
func (h *hubs) restoredShell(views map[string]rex.View, block string, p uiPane) (idle, known bool) {
	v, asked := views[p.Session]
	if !asked {
		_ = h.call("session.view", map[string]any{"session_id": p.Session}, &v)
		views[p.Session] = v
	}
	at := paneAt([]rex.View{v}, block)
	i := slices.IndexFunc(at.layer.Blocks, func(b rex.Block) bool { return b.BlockID == block })
	if i < 0 || at.layer.Blocks[i].Label != p.Label || at.layer.Kind == rex.LayerTiled && tiledIn(at.tab) < 2 {
		return false, false
	}
	var process rex.Process
	if err := h.block(p.Session, block, "process", nil, &process); err != nil ||
		process.Foreground == nil || process.Foreground.Name == "login" {
		return false, false
	}
	return strings.HasPrefix(process.Foreground.Argv0, "-"), true
}

func tiledIn(tab rex.Window) (n int) {
	for _, l := range tab.Layers {
		if l.Kind == rex.LayerTiled {
			n += len(l.Blocks)
		}
	}
	return n
}

func (h *hubs) reopen(run hub.Run, server wire.RexStatus) error {
	argv, err := run.ArgvAgain(h.talk.binary)
	if err != nil {
		return err
	}
	// A refused pane is final, so first see whether Rex is ready.
	var view rex.View
	if err := h.call("session.view", map[string]any{"session_id": run.Session}, &view); err != nil {
		return err
	}
	// A pane saved for another Rex Server than the one it's in would be opened once more.
	if h.model.status().Rex != server || !slices.ContainsFunc(view.Windows, func(w rex.Window) bool { return w.WindowID == run.Window }) {
		return nil
	}
	if err := h.runs.Claim(h.ctx, run.ID, server.InstanceID, h.talk.now()); err != nil {
		return err
	}
	e := hub.Exec{Dir: h.dir, ID: run.ID, Mode: run.Mode, Folder: run.Folder, Label: hub.Label(run.Agent, run.Task), Argv: argv}
	run.Instance = server.InstanceID
	run.Block, err = h.opener.open(h.ctx, h.pane(run, e))
	if unanswered(err) {
		return err
	}
	if failed := h.runs.Reopened(h.ctx, run.ID, run.Block); failed != nil {
		if err == nil {
			h.closeUnsaved(run)
		}
		return cmp.Or(err, failed)
	}
	if err != nil {
		return h.notStarted(run, err)
	}
	if err := h.arrive(run); err != nil {
		return err
	}
	if run.DockSide != "" {
		_, err = h.dock(h.ctx, talker{}, wire.HubDock{ID: run.ID, Side: run.DockSide, Share: run.DockShare})
	}
	return err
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
	end.Result = h.runs.ResultOf(run)
	if readsReport(run) {
		h.ended = append(h.ended, run.ID) // before its end is saved, after which its report may be dropped
	}
	first, err := h.runs.End(h.ctx, run.ID, end)
	if err != nil || !first {
		return err
	}
	h.talk.tell()
	// When Rex Server ends, it can bring back a stopped one's pane with only a shell, which
	// is closed by its record.
	if end.Status != hub.Stopped {
		// Rex keeps a pane whose command ended within about a second of its start. A timeout
		// is recorded before the agent's output is saved, so its pane closes by itself.
		if at, err := find(run); err == nil && at.open() && end.Status != hub.Timeout {
			if err := h.closePane(at.session, run.Block); err != nil && !gone(err) {
				h.log.Warn("ended run's pane not closed", "run", run.ID, "err", err)
			}
		}
		h.forget(run)
		if run.OpenerBlock != "" {
			_ = h.perform("client.tab.unread", map[string]any{"block_id": run.OpenerBlock, "unread": true}, true)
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
		return wire.LayerClosed
	case p.layer.Kind == rex.LayerTiled:
		return wire.LayerDocked
	case p.layer.State == "minimized":
		return wire.LayerMinimized
	}
	return wire.LayerNormal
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
			seen.view.SessionID = session
			views[session] = seen
		}
		if seen.err != nil {
			return hubPlace{}, seen.err
		}
		if at := paneAt([]rex.View{seen.view}, run.Block); at.open() {
			return at, nil
		}
		if h.model.status().Rex != server.Rex {
			return hubPlace{}, errNoRex
		}
		return hubPlace{}, nil
	}
}

func (h *hubs) connect() error {
	if h.opener.rex == nil {
		if h.opener.rex = h.model.connection(); h.opener.rex == nil {
			return errNoRex
		}
	}
	return nil
}

func (h *hubs) call(method string, params, out any) error {
	if err := h.connect(); err != nil {
		return err
	}
	return h.opener.call(h.ctx, method, params, out)
}

func (h *hubs) closePane(session, block string) error {
	return h.call("block.close", map[string]any{"session_id": session, "block_id": block}, nil)
}

func (h *hubs) block(session, block, method string, args, out any) error {
	if err := h.connect(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(h.ctx, h.opener.limit)
	defer cancel()
	_, err := h.opener.rex.Block(ctx, session, block, method, args, out)
	return err
}

// perform has Rex.app do something, all of them or only the first that can. Without
// any it does nothing, and it fails when Rex can't list them or none did it.
func (h *hubs) perform(action string, args map[string]any, all bool) error {
	var found struct {
		Clients []struct {
			ID string `json:"client_id"`
		} `json:"clients"`
	}
	err := h.call("client.list", map[string]any{"kinds": []string{"app"}}, &found)
	done := err == nil && len(found.Clients) == 0
	for _, c := range found.Clients {
		failed := h.call("client.perform", map[string]any{
			"client_id": c.ID, "action": action, "args": args, "timeout_ms": 2000,
		}, nil)
		if failed == nil && !all {
			return nil
		}
		done = done || failed == nil
		err = cmp.Or(err, failed)
	}
	if err != nil && !errors.Is(err, errNoRex) && !errors.Is(err, rex.ErrDisconnected) {
		h.log.Warn("Rex.app didn't do it", "action", action, "err", err)
	}
	if done {
		return nil
	}
	return err
}

// hubCommand is what p asks to run, once it can be run.
func hubCommand(p wire.HubStart) (hub.Command, error) {
	command := hub.Command{
		Agent: agent.ParseKind(p.Agent), Mode: cmp.Or(hub.Mode(p.Mode), hub.Oneshot),
		Task: p.Task, Model: p.Model, Args: p.Args, ReadOnly: p.ReadOnly,
	}
	command.Report = !p.NoReport && command.Mode != hub.Partner && hub.TakesReport(p.Task)
	_, _, err := command.Argv()
	switch {
	case err != nil:
	case p.Timeout < 0 || p.Timeout > 1e9:
		err = errBadTalk
	case len(p.Task) > hubMaxTask:
		err = fmt.Errorf("the task has %d bytes, and it can have %d at most: save it in a file and name that", len(p.Task), hubMaxTask)
	case strings.Contains(p.Task+p.Model+p.Args+p.Folder, "\x00"):
		err = errors.New("the command line of an agent can't have a zero byte")
	}
	return command, err
}

// runTab is the tab for a new run.
type runTab struct {
	threads.Tab
	server  wire.RexStatus // the one that has it
	session string
}

func (h *hubs) start(_ context.Context, who talker, p wire.HubStart) (any, error) {
	command, err := hubCommand(p)
	if err != nil {
		return nil, err
	}
	server := h.model.status().Rex
	if !server.Connected {
		return nil, errNoRex
	}
	p.Parent = cmp.Or(p.Parent, who.pane)
	session, window, err := h.where(p.Parent, p.Session)
	if err != nil {
		return nil, err
	}
	if p.Folder, err = h.folder(p.Folder, session, p.Parent); err != nil {
		return nil, err
	}
	tab, err := h.talk.threads.TabOf(h.ctx, window)
	if err != nil {
		return nil, err
	}
	if tab.ID == 0 {
		return nil, errors.New("the tab is too new, so try again")
	}
	id, started := hub.NewID(command.Agent), wire.HubStarted{}
	if _, started.Note, err = h.startIn(id, runTab{tab, server, session}, who, command, p); err != nil {
		return nil, err
	}
	if started.HubRun, err = h.shown(id); err != nil {
		return nil, err
	}
	return started, nil
}

// startIn starts p's command as the run id, in p.Folder and the tab. Without p.Parent the
// run has no opener. It gives the request with the first task, or 0 when none was posted,
// and a note when the agent runs but the conversation doesn't have all of it.
func (h *hubs) startIn(id string, tab runTab, who talker, command hub.Command, p wire.HubStart) (request int64, note string, err error) {
	opener, err := h.talk.threads.MemberIn(h.ctx, p.Parent)
	if err != nil {
		return 0, "", err
	}
	// As in reopen: a partner saved for an earlier Rex Server would be opened once more.
	if h.model.status().Rex != tab.server {
		return 0, "", errNoRex
	}
	kind, mode := command.Agent, command.Mode
	now := h.talk.now().Unix()
	run := hub.Run{
		ID: id, Tab: tab.ID, Opener: opener.ID, OpenerBlock: p.Parent, Agent: kind, Mode: mode, Task: p.Task,
		Model: p.Model, Args: p.Args, Folder: p.Folder, Instance: tab.server.InstanceID, RexSeen: now, Started: now,
		Session: tab.session, Window: tab.RexID, Reported: command.Report,
	}
	if command.Report {
		command.Task += "\n\n" + hub.ReportLines
	}
	var member threads.Member
	if mode != hub.Oneshot {
		role := threads.Hub
		if mode == hub.Partner {
			role = threads.Partner
		}
		if member, err = h.talk.threads.AddHub(h.ctx, tab.ID, string(kind), role, p.Folder); err != nil {
			return 0, "", err
		}
		run.Member, command.Task = member.ID, hub.FirstPrompt(command.Task, member.Name, h.talk.binary)
	}
	e := hub.Exec{Dir: h.dir, ID: run.ID, Mode: mode, Folder: p.Folder, Label: hub.Label(kind, p.Task)}
	if mode == hub.Oneshot {
		e.Limit = time.Duration(cmp.Or(p.Timeout, hubTimeout)) * time.Second
	}
	if e.Argv, e.Stream, err = command.Argv(); err != nil {
		return 0, "", err
	}
	// Before its pane, so that even an end at once has a run to belong to.
	if err := h.runs.Add(h.ctx, run); err != nil {
		return 0, "", err
	}
	defer func() { h.talk.tell(); wake(h.woken) }()
	run.Block, err = h.opener.open(h.ctx, h.pane(run, e))
	if unanswered(err) {
		err = fmt.Errorf("%w. Rex gave no answer, so look for a float %q before you try again", err, e.Label)
	}
	if err != nil {
		return 0, "", h.notStarted(run, err)
	}
	if err := h.runs.SetPane(h.ctx, run.ID, run.Block); err != nil {
		h.closeUnsaved(run)
		return 0, "", h.notStarted(run, err)
	}

	if mode != hub.Oneshot {
		if request, err = h.join(who, tab.Tab, member, run, p); err != nil {
			note = "The agent runs, but its task isn't in the conversation: " + err.Error()
			h.log.Warn("a Hub agent's task isn't in the conversation", "run", run.ID, "err", err)
		}
	}
	return request, note, nil
}

func (h *hubs) pane(run hub.Run, e hub.Exec) openPane {
	return openPane{
		instance: run.Instance, session: run.Session, tab: run.Window, label: e.Label, folder: run.Folder,
		args: e.Args(), shell: h.shell, bounds: hubBounds, minimized: true,
	}
}

// closeUnsaved closes a new pane that isn't in the database, as nothing could find it later.
func (h *hubs) closeUnsaved(run hub.Run) {
	_ = h.closePane(run.Session, run.Block)
	h.forget(run)
}

// notStarted ends a run whose pane didn't open.
func (h *hubs) notStarted(run hub.Run, why error) error {
	_, err := h.runs.End(h.ctx, run.ID, hub.End{Status: hub.Failed, At: h.talk.now().Unix(), Why: why.Error()})
	return errors.Join(why, err, h.update())
}

// join posts the first task, which the agent has already, and gives its name to the
// agent in the pane. In this order the task can't be delivered once more.
func (h *hubs) join(who talker, tab threads.Tab, member threads.Member, run hub.Run, p wire.HubStart) (request int64, failed error) {
	if strings.TrimSpace(p.Task) != "" && (p.Announce == nil || *p.Announce) {
		name := member.Name
		if who.Author != threads.Agent {
			who.Tab = tab.ID
		} else if who.Tab != tab.ID {
			name = tab.Address + "/" + name
		}
		post, err := h.talk.threads.Ask(h.ctx, who.Caller, 0, []string{name}, askText(who, p.Task), h.talk.now())
		if err == nil {
			request = post.Requests[0].ID
			_, err = h.talk.threads.MarkDelivered(h.ctx, request, h.talk.now())
		}
		failed = err
	}
	return request, cmp.Or(failed, h.arrive(run))
}

// arrive gives a run's name to the agent in its new pane.
func (h *hubs) arrive(run hub.Run) error {
	err := h.talk.threads.SetPane(h.ctx, run.Member, run.Block)
	// The last picture of Rex can have the agent already.
	h.talk.updating.Lock()
	h.talk.synced = nil
	h.talk.updating.Unlock()
	err = cmp.Or(err, h.talk.update(h.ctx))
	h.talk.tell()
	return err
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
	if h.block(at.session, parent, "process", nil, &process) == nil && process.Foreground != nil && isFolder(process.Foreground.Cwd) {
		return process.Foreground.Cwd, nil
	}
	for _, a := range h.model.status().Agents {
		if a.BlockID == parent && isFolder(a.Folder) { // Rex can't tell that of a Hub agent
			return a.Folder, nil
		}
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
	shown := []wire.HubRun{h.reported(run, at, unknown)}
	h.addOwnStates(shown)
	return shown[0]
}

// addOwnStates has all runs read at once, since they share one time limit. Some agents
// tell a question to the user only in their files, so that wins over what Rex says.
func (h *hubs) addOwnStates(runs []wire.HubRun) {
	var panes []wire.AgentPane
	var of []*wire.HubRun
	agents := h.model.status().Agents
	for i := range runs {
		run := &runs[i]
		if run.LayerID == "" || run.State == rex.PaneBlocked {
			continue
		}
		for _, a := range agents {
			if a.BlockID == run.BlockID && a.Agent == run.Agent {
				a.State = rex.PaneUnknown // as Rex has just said
				panes, of = append(panes, a), append(of, run)
			}
		}
	}
	for i, a := range h.adapters.withStates(h.ctx, panes) {
		if a.State == rex.PaneBlocked || of[i].State == "" && a.State != rex.PaneUnknown {
			of[i].State, of[i].Kind, of[i].Msg = a.State, "", ""
		}
	}
}

// reported is a run with what Rex says of its pane.
func (h *hubs) reported(run hub.Run, at hubPlace, unknown error) wire.HubRun {
	shown := wire.HubRun{
		ID: run.ID, Agent: string(run.Agent), Mode: string(run.Mode), Task: run.Task, Model: run.Model, Args: run.Args,
		Folder: run.Folder, Name: run.Name, SessionID: run.Session, TabID: run.Window, Parent: run.OpenerBlock,
		BlockID: run.Block, Status: string(run.Status), StoppedBy: run.StoppedBy, Error: run.Error, ExitCode: run.ExitCode,
		Started: run.Started, Finished: run.Ended, ResultFile: h.runs.AnswerFile(run),
		DockSide: run.DockSide, DockShare: run.DockShare,
		Result: maskedResult(run.Result), NoResult: run.NoResult(),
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
	if h.block(at.session, run.Block, "program_status", nil, &reported) == nil {
		if state := rex.PaneState(reported.Records); state.State != rex.PaneUnknown {
			shown.State, shown.Kind, shown.Msg = state.State, state.Kind, state.Msg
		}
	}
	return shown
}

func maskedResult(result transcript.Report) transcript.Report {
	result.Text = transcript.Mask(result.Text)
	return result
}

func (h *hubs) status(_ context.Context, who talker, p wire.HubStatus) (any, error) {
	if p.ID != "" {
		run, err := h.shown(p.ID)
		return wire.HubRuns{Runs: []wire.HubRun{run}}, err
	}
	found, err := h.list(who, p)
	if err != nil {
		return nil, err
	}
	find, all := h.look(), wire.HubRuns{Runs: []wire.HubRun{}}
	for _, run := range found {
		if task := []rune(run.Task); len(task) > hubShownTask {
			run.Task = string(task[:hubShownTask-1]) + "…"
		}
		at, unknown := find(run)
		all.Runs = append(all.Runs, h.reported(run, at, unknown))
	}
	h.addOwnStates(all.Runs)
	return all, nil
}

// list finds the runs that p asks for without an ID.
func (h *hubs) list(who talker, p wire.HubStatus) ([]hub.Run, error) {
	if err := h.update(); err != nil {
		return nil, err
	}
	switch {
	case p.Parent != "":
		return h.runs.OpenedFrom(h.ctx, p.Parent)
	case p.Session != "":
		return h.runs.In(h.ctx, p.Session)
	}
	return h.runs.Beside(h.ctx, cmp.Or(who.tab.ID, who.Tab))
}

func (h *hubs) read(_ context.Context, _ talker, p wire.HubRead) (any, error) {
	if p.Lines < 0 {
		return nil, errBadTalk
	}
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
	if err := h.block(at.session, run.Block, "format", map[string]any{"unwrap": true, "trim": true, "max_bytes": hub.ScreenSize}, &s); err != nil {
		return "", err
	}
	return s.Last(lines, func(offset int) (part hub.ScreenPart, err error) {
		err = h.block(at.session, run.Block, "blob_read", map[string]any{"id": s.ID, "offset": offset, "max_bytes": hub.ScreenSize}, &part)
		return part, err
	})
}

// stop also keeps a partner that has ended from coming back.
func (h *hubs) stop(_ context.Context, _ talker, p wire.HubStop) (any, error) {
	run, at, err := h.now(p.ID)
	if err != nil && (run.Status == hub.Running || !errors.Is(err, errHubUnknown)) {
		return nil, err
	}
	// A pane that went down with Rex can come back with only a shell, which its entry in
	// ui.json has closed then.
	if at.open() {
		err := h.closePane(at.session, run.Block)
		if err != nil && !gone(err) {
			return nil, fmt.Errorf("the run's pane didn't close: %w", err)
		}
		h.forget(run)
	}
	if err := errors.Join(h.runs.Stop(h.ctx, run.ID, h.talk.now()), h.update()); err != nil {
		return nil, err
	}
	h.talk.tell()
	wake(h.woken)
	if h.lostFocus(run, at) {
		_ = h.perform("client.navigate.back", map[string]any{}, false)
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

// opened is a run whose pane is there.
func (h *hubs) opened(id string) (hub.Run, hubPlace, error) {
	run, at, err := h.now(id)
	if err == nil && !at.open() {
		err = fmt.Errorf("the pane of %s is closed", id)
	}
	return run, at, err
}

// unsure is for a failed change, which a lost answer can hide.
func unsure(err error) error {
	if unanswered(err) {
		return fmt.Errorf("%w. Rex gave no answer, so look whether it worked before you try again", err)
	}
	return err
}

// wait ends early with the daemon.
func (h *hubs) wait(d time.Duration) {
	select {
	case <-h.ctx.Done():
	case <-time.After(d):
	}
}

// send goes ahead when the pane has the focus or the agent works, since the sender chose
// this run.
func (h *hubs) send(_ context.Context, _ talker, p wire.HubSend) (any, error) {
	run, at, err := h.opened(p.ID)
	switch {
	case err != nil:
		return nil, err
	case run.Mode == hub.Oneshot:
		return nil, errors.New("a oneshot takes no messages: start an interactive agent or a partner for that")
	}
	if err := h.typeMessage(at.session, run.Block, p.Message, true, func() error { return h.ready(run, at) }); err != nil {
		return nil, err
	}
	return wire.HubSent{HubRun: h.wire(run, at, nil), Sent: true}, nil
}

// typeMessage pastes the message into an agent's pane and presses Enter, each only when
// ready has no error right before.
func (h *hubs) typeMessage(session, block, message string, enter bool, ready func() error) error {
	// An escape sequence could end the paste, and what follows would be typed keys.
	text := strings.Trim(hub.Plain(message), "\n")
	switch {
	case strings.TrimSpace(text) == "":
		return errors.New("there is no message to send")
	case len(text) > hubMaxTask:
		return fmt.Errorf("the message has %d bytes, and it can have %d at most: save it in a file and name that", len(text), hubMaxTask)
	}
	if c := h.model.connection(); c != nil && c.State().NoInput {
		return h.cantType()
	}
	defer h.talk.tell() // looking for a doorbell can let requests expire, and one can have waited for this
	if _, busy := h.talk.typing.LoadOrStore(block, true); busy {
		return fmt.Errorf("nothing was typed: %w", errDoorbell)
	}
	defer h.talk.typing.Delete(block)
	if err := cmp.Or(ready(), h.noDoorbell(block)); err != nil {
		return fmt.Errorf("nothing was typed: %w", err)
	}
	if err := h.input(session, block, map[string]any{"paste": text}); err != nil {
		return fmt.Errorf("the message wasn't typed: %w", unsure(err))
	}
	if !enter {
		return nil
	}
	h.wait(h.pause)
	err := ready()
	if err == nil {
		err = h.input(session, block, map[string]any{"key": "enter"})
	}
	if err != nil {
		return fmt.Errorf("the message is in the agent's input, but without Enter, so look at its pane before you send it again: %w", err)
	}
	return nil
}

func (h *hubs) input(session, block string, part map[string]any) error {
	err := h.block(session, block, "input", map[string]any{"parts": []any{part}}, nil)
	if errors.Is(err, rex.ErrNoInput) {
		return h.cantType()
	}
	return err
}

func (h *hubs) cantType() error {
	return fmt.Errorf("%s, which this needs: update Rex Server to 1.1 or later", rex.CantType(h.model.status().Rex.Version))
}

// ready asks Rex itself right before a step: another program would run the text, and
// Enter answers a question. The slow parts come first.
func (h *hubs) ready(run hub.Run, at hubPlace) error {
	if run.Status != hub.Running {
		return errors.New("the agent has ended")
	}
	inFront, err := h.inFront(at.session, run.Block, true)
	if err != nil {
		return err
	}
	if inFront.Kind != run.Agent {
		return errors.New("the agent isn't in front in its pane: it's still starting, has ended, or runs another program there")
	}
	own := h.ownState(run.Block, inFront)
	state, err := h.stateNow(at.session, run.Block)
	if err != nil {
		return err
	}
	switch {
	case state == rex.PaneBlocked || own == agent.Blocked:
		return errors.New("the agent waits for the user, and a message would answer its question. Open its pane for that")
	case state == rex.PaneUnknown && own == agent.Unknown:
		return errors.New("can't tell whether the agent waits for the user, as when it has just started: try again, or open its pane")
	}
	return nil
}

// inFront is the agent that gets what is typed into a pane.
func (h *hubs) inFront(session, block string, inHub bool) (agent.Identity, error) {
	running, err := h.talk.processes(h.ctx, 0)
	if err != nil {
		return agent.Identity{}, err
	}
	var process rex.Process
	err = h.block(session, block, "process", nil, &process)
	return deliver.InFront(process, running, inHub), err
}

// stateNow is the state of a pane's agent as Rex has it now.
func (h *hubs) stateNow(session, block string) (string, error) {
	var status rex.ProgramStatus
	err := h.block(session, block, "program_status", nil, &status)
	return rex.PaneState(status.Records).State, err
}

// ownState is what the agent's files say, as some don't tell Rex about a question. It's
// unknown until the model has found the agent.
func (h *hubs) ownState(block string, id agent.Identity) agent.State {
	for _, a := range h.model.status().Agents {
		if a.BlockID != block || id != identity(a) {
			continue
		}
		if found := h.session(a); found != nil {
			return found.State
		}
	}
	return agent.Unknown
}

func identity(a wire.AgentPane) agent.Identity {
	return agent.Identity{Kind: agent.Kind(a.Agent), PID: a.PID, Started: a.Started}
}

// session is nil when none is known, or its files can't be read.
func (h *hubs) session(a wire.AgentPane) *agent.Session {
	ctx, cancel := context.WithTimeout(h.ctx, h.opener.limit)
	defer cancel()
	return h.adapters.session(ctx, a)
}

var errDoorbell = errors.New("a request from the conversation is just being typed there, so try again")

// noDoorbell fails while a request's line is in the pane without its Enter.
func (h *hubs) noDoorbell(block string) error {
	waiting, err := h.talk.threads.Waiting(h.ctx, h.talk.now())
	if slices.ContainsFunc(waiting, func(w threads.Waiting) bool { return w.Pasted != 0 && w.To.Block == block }) {
		return errDoorbell
	}
	return err
}

func (h *hubs) toggle(_ context.Context, who talker, p wire.HubToggle) (any, error) {
	id := p.ID
	if id == "" {
		var err error
		if id, err = h.newest(who, p.Session); err != nil {
			return nil, err
		}
	}
	run, at, err := h.opened(id)
	if err != nil {
		return nil, err
	}
	state := at.state()
	if who.Author != threads.Agent && (p.Open || state != wire.LayerNormal) {
		h.visited(run.Block)
	}
	switch {
	case state == wire.LayerDocked:
		err = h.call("session.focus_block", map[string]any{"session_id": at.session, "block_id": run.Block}, nil)
	case p.Open || state == wire.LayerMinimized:
		err = h.setFloat(at, at.layer.LayerID, "normal", true)
	default:
		err = h.setFloat(at, at.layer.LayerID, "minimized", false)
	}
	if err != nil {
		return nil, fmt.Errorf("the run's pane didn't change: %w", unsure(err))
	}
	h.talk.tell()
	return h.shown(id)
}

// newest is the last run opened in the session that still has its pane.
func (h *hubs) newest(who talker, session string) (string, error) {
	found, err := h.list(who, wire.HubStatus{Session: session})
	if err != nil {
		return "", err
	}
	find := h.look()
	for _, run := range slices.Backward(found) {
		if at, err := find(run); err != nil {
			return "", err
		} else if at.open() {
			return run.ID, nil
		}
	}
	return "", errors.New("no Hub run is open here")
}

// setFloat is never for a tiled layer, which is the whole tab.
func (h *hubs) setFloat(at hubPlace, layer, state string, focus bool) error {
	params := map[string]any{"session_id": at.session, "layer_id": layer, "state": state}
	if focus {
		params["focus"] = true
	}
	return h.call("session.set_layer_state", params, nil)
}

// dock saves the place once the pane has moved, so a run that is docked but didn't get its
// share comes back with it after a restart of Rex.
func (h *hubs) dock(_ context.Context, _ talker, p wire.HubDock) (any, error) {
	place, err := hub.NewDock(p.Side, p.Share)
	if err != nil {
		return nil, err
	}
	run, at, err := h.opened(p.ID)
	if err != nil {
		return nil, err
	}
	if at.state() == wire.LayerDocked {
		return nil, errors.New("the run is docked already")
	}
	anchor := hub.Anchor(at.tab, run.OpenerBlock)
	if anchor == "" {
		return nil, errors.New("there is no pane in the tab to dock beside")
	}
	if err := h.setFloat(at, at.layer.LayerID, "normal", false); err != nil {
		return nil, fmt.Errorf("the run wasn't docked: %w", unsure(err))
	}
	if err := h.call("session.move_block", place.Move(at.session, run.Block, anchor), nil); err != nil {
		// Without an answer it can have moved.
		if now, _ := h.look()(run); now.state() != wire.LayerDocked {
			_ = h.setFloat(at, at.layer.LayerID, at.state(), false)
			return nil, fmt.Errorf("the run wasn't docked: %w", unsure(err))
		}
	}
	err = h.runs.SetDock(h.ctx, run.ID, place)
	h.talk.tell()
	h.wait(h.opener.settle) // until Rex.app has evened out the new split
	if err := h.call("session.resize_pane", place.Resize(at.session, run.Block, anchor), nil); err != nil && h.ctx.Err() == nil {
		h.log.Warn("docked run not resized", "run", run.ID, "err", err)
	}
	if err != nil {
		return nil, fmt.Errorf("the run is docked, but that wasn't saved, so after a restart of Rex it floats: %w", err)
	}
	docked := wire.HubDocked{Anchor: anchor}
	docked.HubRun, err = h.shown(run.ID)
	return docked, err
}

func (h *hubs) float(_ context.Context, _ talker, p wire.HubFloat) (any, error) {
	run, at, err := h.opened(p.ID)
	if err != nil {
		return nil, err
	}
	if at.state() != wire.LayerDocked {
		return nil, errors.New("the run isn't docked")
	}
	var floated struct {
		LayerID string `json:"layer_id"`
	}
	move := map[string]any{"session_id": at.session, "block_id": run.Block, "bounds": hubBounds}
	if err := h.call("session.float_block", move, &floated); err != nil {
		// Without an answer it can have moved.
		now, _ := h.look()(run)
		if !now.open() || now.state() == wire.LayerDocked {
			return nil, fmt.Errorf("the run stays docked: %w", unsure(err))
		}
		floated.LayerID = now.layer.LayerID
	}
	err = h.runs.SetDock(h.ctx, run.ID, hub.Dock{})
	// Rex refuses this for the last pane that the tab shows, and then the float stays open.
	_ = h.setFloat(at, floated.LayerID, "minimized", false)
	h.talk.tell()
	if err != nil {
		return nil, fmt.Errorf("the run floats, but that wasn't saved, so after a restart of Rex it's docked: %w", err)
	}
	return h.shown(run.ID)
}

// paneAt is where the pane is. Without a layer, Rex doesn't have it.
func paneAt(views []rex.View, block string) hubPlace {
	for _, v := range views {
		for _, tab := range v.Windows {
			for _, layer := range tab.Layers {
				if slices.ContainsFunc(layer.Blocks, func(b rex.Block) bool { return b.BlockID == block }) {
					return hubPlace{v.SessionID, v, tab, layer}
				}
			}
		}
	}
	return hubPlace{}
}

// paneIn gives the pane's tab and the kind of its layer, which is empty when the
// session doesn't have the pane.
func paneIn(v rex.View, block string) (tab rex.Window, layer string) {
	at := paneAt([]rex.View{v}, block)
	return at.tab, at.layer.Kind
}

func inFront(v rex.View, tab rex.Window) bool {
	return v.ActiveWindowID == "" || v.ActiveWindowID == tab.WindowID
}
