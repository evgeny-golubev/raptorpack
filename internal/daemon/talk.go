package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/deliver"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	talkEvery   = time.Minute // for requests that expire
	talkStart   = 3 * time.Second
	cleanEvery  = 24 * time.Hour
	latestCount = 10 // threads

	talkLimit = wire.MaxLine - 64<<10 // of the posts in an answer, with room for the rest of it
)

var (
	errBadTalk     = errors.New("a part of this call is missing or wrong")
	errTalkTooLong = errors.New("these posts are too long for one answer: read one thread, one request, or only posts after a number, with --since")
	errUnknownTab  = errors.New("raptorpack doesn't know this tab yet")
)

// talk is the agents' conversation.
type talk struct {
	model     *model
	ui        *uiState
	log       *slog.Logger
	binary    string
	processes func(context.Context, int) (map[int]agent.Process, error)
	now       func() time.Time
	every     time.Duration
	patience  time.Duration // for the first picture of Rex
	waitLook  time.Duration // at the agents' own files while a wait goes on, as no event comes from them

	floats     *floats // nil in some tests, as the next two
	files      agentFiles
	answerFile func(run string) string // where a Hub run saves its answer

	store   *store.Store
	threads *threads.Threads
	broken  error // why there are none

	typing sync.Map // see deliver.Parts

	updating sync.Mutex
	synced   *threads.Seen // what the database has
	failure  string        // the logged one

	woken chan struct{}
	first chan struct{} // closed once seen is set

	mu   sync.Mutex
	seen *threads.Seen // the newest, which nobody changes
	news chan struct{} // closed at the next change
}

// newTalk works without its database too, and then only says why there is none.
func newTalk(ctx context.Context, path string, m *model, ui *uiState, binary string) *talk {
	t := &talk{
		model: m, ui: ui, log: m.log, binary: binary, processes: agent.Processes, now: time.Now,
		every: talkEvery, patience: talkStart, waitLook: 2 * time.Second,
		woken: make(chan struct{}, 1), first: make(chan struct{}), news: make(chan struct{}),
	}
	var err error
	if t.store, err = store.Open(ctx, path); err != nil {
		t.log.Error("no conversation", "err", err)
		t.broken = fmt.Errorf("the conversation isn't available: %w. Once that is fixed, run `raptorpack daemon stop`, and the next command starts it again", err)
		return t
	}
	t.threads = threads.New(t.store)
	return t
}

func (t *talk) close() {
	if t.store != nil {
		_ = t.store.Close()
	}
}

// seen is all that the conversation has to know of Rex. Only for the model's goroutine,
// which also calls showed.
func (m *model) seen() *threads.Seen {
	seen := &threads.Seen{Connected: m.connected, Instance: m.instance}
	for _, id := range slices.Sorted(maps.Keys(m.sessions)) {
		s := m.sessions[id]
		for i, w := range s.view.Windows {
			tab := threads.SeenTab{ID: w.WindowID, Label: w.Label, SessionID: id, Session: s.view.Label, Position: i}
			for _, l := range w.Layers {
				for _, b := range l.Blocks {
					p := s.panes[b.BlockID]
					if p == nil || helperPane(b.Label) {
						continue
					}
					folder := p.folder
					if folder == "" && p.process.Foreground != nil {
						folder = p.process.Foreground.Cwd
					}
					tab.Panes = append(tab.Panes, threads.SeenPane{
						ID: b.BlockID, Folder: folder, Hub: agent.IsHub(b.Label),
						Unknown: p.unknown["process"] != nil || p.unknown["agent"] != nil,
						Agent:   string(p.agent.Kind), PID: p.agent.PID, Started: p.agent.Started,
					})
				}
			}
			seen.Tabs = append(seen.Tabs, tab)
		}
	}
	return seen
}

// look takes a new picture of Rex, unless it's the same as the last one, as after a
// change of a title or a state. It never waits, as the model calls it.
func (t *talk) look(seen *threads.Seen) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if reflect.DeepEqual(seen, t.seen) {
		return
	}
	if t.seen == nil {
		close(t.first)
	}
	t.seen = seen
	wake(t.woken)
}

// tell wakes all that wait for a change, also of an agent's state.
func (t *talk) tell() {
	t.mu.Lock()
	defer t.mu.Unlock()
	close(t.news)
	t.news = make(chan struct{})
}

// next is closed at the next change. Get it before looking, or a change in between is
// missed.
func (t *talk) next() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.news
}

// deliver gets the requests to their agents until ctx ends.
func (t *talk) deliver(ctx context.Context, texts *inbox, adapters map[agent.Kind]agent.Adapter) {
	if t.broken != nil {
		return
	}
	deliver.New(deliver.Parts{
		Threads: t.threads, Inbox: texts, Status: t.model.status, Rex: t.model.connection,
		Adapters: adapters, Processes: t.model.processes, Next: t.next, Tell: t.tell,
		Delivered: t.delivered, Typing: &t.typing, Now: t.now, Log: t.log, Binary: t.binary,
	}).Run(ctx)
}

// delivered saves that a hook has given a request to its agent.
func (t *talk) delivered(ctx context.Context, request int64) error {
	_, err := t.threads.MarkDelivered(ctx, request, t.now())
	if err == nil {
		t.tell()
	}
	return err
}

func (t *talk) run(ctx context.Context) {
	if t.broken != nil {
		return
	}
	var cleaned time.Time
	for ctx.Err() == nil {
		err := t.update(ctx)
		if now := t.now(); err == nil && now.Sub(cleaned) >= cleanEvery {
			if err = t.store.Clean(ctx, now); err == nil {
				cleaned = now
			}
		}
		t.note(ctx, err)
		select {
		case <-ctx.Done():
		case <-t.woken:
		case <-time.After(t.every):
		}
	}
}

// note logs a failure once. Only run calls it.
func (t *talk) note(ctx context.Context, err error) {
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	if failure != "" && failure != t.failure && ctx.Err() == nil {
		t.log.Error("conversation not up to date", "err", err)
	}
	t.failure = failure
}

// update brings the database up to date with Rex and the time.
func (t *talk) update(ctx context.Context) error {
	t.updating.Lock()
	defer t.updating.Unlock()
	t.mu.Lock()
	seen := t.seen
	t.mu.Unlock()
	if seen != nil && seen != t.synced {
		if err := t.threads.Sync(ctx, *seen, t.now()); err != nil {
			return err
		}
		t.synced = seen
		defer t.tell()
	}
	changed, err := t.threads.Refresh(ctx, t.now())
	if changed {
		defer t.tell()
	}
	return err
}

// talker is who calls.
type talker struct {
	threads.Caller
	name string      // only an agent's
	tab  threads.Tab // that of the pane, or the one that was named
	pane string      // only what the client says
}

type talkMethod func(ctx context.Context, who talker, params json.RawMessage) (any, error)

func (t *talk) handle(to *server) {
	t.serve(to, map[string]talkMethod{
		wire.MethodTalkAsk: taking(t.ask), wire.MethodTalkSay: taking(t.say),
		wire.MethodTalkAnswer: taking(t.answer), wire.MethodTalkHold: taking(t.hold), wire.MethodTalkCancel: taking(t.cancel),
		wire.MethodTalkRead: taking(t.read), wire.MethodTalkChat: taking(t.chat),
		wire.MethodTalkWait: taking(t.wait), wire.MethodTalkWho: taking(t.who),
		wire.MethodHeldAnswer: taking(t.answerHeld), wire.MethodHeldCancel: taking(t.cancelHeld),
		wire.MethodViewOpen: taking(t.view),
	})
}

// serve adds methods that find out who calls.
func (t *talk) serve(to *server, methods map[string]talkMethod) {
	for method, do := range methods {
		to.handleClient(method, func(ctx context.Context, c *client, params json.RawMessage) (any, *wire.Error) {
			if len(params) == 0 {
				params = json.RawMessage("{}")
			}
			result, err := t.call(ctx, c, method, params, do)
			switch {
			case err == nil:
				return result, nil
			case ctx.Err() != nil:
				return nil, &wire.Error{Code: "stopping", Message: "the daemon is stopping"}
			case errors.Is(err, errBadTalk):
				return nil, &wire.Error{Code: wire.CodeBadParams, Message: err.Error()}
			}
			return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		})
	}
}

func taking[P any](do func(context.Context, talker, P) (any, error)) talkMethod {
	return func(ctx context.Context, who talker, params json.RawMessage) (any, error) {
		var p P
		if json.Unmarshal(params, &p) != nil {
			return nil, errBadTalk
		}
		return do(ctx, who, p)
	}
}

func (t *talk) call(ctx context.Context, c *client, method string, params json.RawMessage, do talkMethod) (any, error) {
	if t.broken != nil {
		return nil, t.broken
	}
	var named wire.TalkTab
	if json.Unmarshal(params, &named) != nil {
		return nil, errBadTalk
	}
	// Often the caller has just started this daemon.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.first:
	case <-time.After(t.patience):
	}
	if err := t.update(ctx); err != nil {
		return nil, err
	}
	who, err := t.caller(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("can't tell who calls, so try again: %w", err)
	}
	if named.Tab != "" || named.TabID != "" {
		tab, err := t.namedTab(ctx, named)
		if err != nil {
			return nil, err
		}
		if who.Author != threads.Agent {
			who.Tab = tab.ID
		} else if who.Tab != tab.ID && method != wire.MethodTalkWho {
			return nil, fmt.Errorf("you are %s of another tab, so leave --tab out and name an agent there like %q",
				who.name, tab.Address+"/<name>")
		}
		who.tab = tab
	}
	return do(ctx, who, params)
}

// namedTab is the tab that a call names, by Rex's ID first.
func (t *talk) namedTab(ctx context.Context, named wire.TalkTab) (threads.Tab, error) {
	if named.TabID == "" {
		return t.threads.FindTab(ctx, named.Tab)
	}
	tab, err := t.threads.TabOf(ctx, named.TabID)
	if err == nil && tab.ID == 0 {
		err = errUnknownTab
	}
	return tab, err
}

// caller is an agent only when the process that connected runs under the one in the
// pane that it names. Nothing that the client says is enough, since every agent could
// say it.
func (t *talk) caller(ctx context.Context, c *client) (talker, error) {
	block := c.hello.Block
	who := talker{Caller: threads.Caller{Author: threads.Unknown}, pane: block}
	if block == "" {
		return who, nil
	}
	var err error
	if who.tab, err = t.threads.TabOf(ctx, t.model.tab(block).id); err != nil {
		return who, err
	}
	who.Tab = who.tab.ID
	user, err := t.isUser(ctx, c)
	if err != nil {
		return who, err
	}
	if user {
		who.Author = threads.User
		return who, nil
	}
	m, err := t.threads.MemberIn(ctx, block)
	if err != nil || m.ID == 0 {
		return who, err
	}
	who.Tab = m.Tab // also while Rex isn't there
	running, err := t.processes(ctx, 0)
	if err == nil && agentAbove(c.pid, running) == (agent.Identity{Kind: agent.Kind(m.Agent), PID: m.PID, Started: m.Started}) {
		who.Author, who.Member, who.name = threads.Agent, m.ID, m.Name
	}
	return who, err
}

// agentAbove is the nearest agent that a process runs under, as a hook finds its own.
func agentAbove(pid int, running map[int]agent.Process) agent.Identity {
	var above []rex.Proc
	for len(above) < len(running) {
		p, ok := running[pid]
		if !ok {
			break
		}
		above = append(above, rex.Proc{PID: pid, Argv0: p.Argv0})
		pid = p.Parent
	}
	id, _ := agent.Detect(rex.Process{Ancestors: above})
	id.Started = running[id.PID].Started
	return id
}

// isUser tells whether the program of a sidecar that we opened has connected itself. An
// agent can open a pane of its own, but not become the program in ours. Rex can show the
// login that it runs the program under instead, which has no other child.
func (t *talk) isUser(ctx context.Context, c *client) (bool, error) {
	pane, ours := onlySidecars(t.ui.panes(t.model.status().Rex.InstanceID))[c.hello.Block]
	if !ours || c.pid == 0 {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, t.model.limit)
	defer cancel()
	var process rex.Process
	if _, err := t.model.connection().Block(ctx, pane.Session, c.hello.Block, "process", nil, &process); err != nil {
		return false, err
	}
	front := process.Foreground
	if front == nil || front.PID == 0 || front.Name != "login" {
		return pid(process) == c.pid, nil
	}
	running, err := t.processes(ctx, c.pid)
	return err == nil && running[c.pid].Parent == front.PID, err
}

func (t *talk) ask(ctx context.Context, who talker, p wire.TalkAsk) (any, error) {
	defer t.tell()
	var agents []string
	for name := range strings.SplitSeq(p.Agents, ",") {
		if name = strings.TrimSpace(name); name != "" {
			agents = append(agents, name)
		}
	}
	post, err := t.threads.Ask(ctx, who.Caller, p.Thread, agents, p.Text, t.now())
	return posted(post), err
}

func (t *talk) say(ctx context.Context, who talker, p wire.TalkSay) (any, error) {
	defer t.tell()
	post, err := t.threads.Say(ctx, who.Caller, p.Thread, p.Text, t.now())
	return posted(post), err
}

func (t *talk) answer(ctx context.Context, who talker, p wire.TalkReply) (any, error) {
	defer t.tell()
	post, err := t.threads.Answer(ctx, who.Caller, p.Request, p.Text, t.now())
	return posted(post), err
}

func (t *talk) hold(ctx context.Context, who talker, p wire.TalkReply) (any, error) {
	defer t.tell()
	post, err := t.threads.Hold(ctx, who.Caller, p.Request, p.Text, t.now())
	return posted(post), err
}

func (t *talk) cancel(ctx context.Context, who talker, p wire.TalkCancel) (any, error) {
	defer t.tell()
	return nil, t.threads.Cancel(ctx, who.Caller, p.Request, t.now())
}

func (t *talk) answerHeld(ctx context.Context, who talker, p wire.TalkReply) (any, error) {
	if err := t.mayDecide(ctx, who, p.Request); err != nil {
		return nil, err
	}
	return t.answer(ctx, who, p)
}

func (t *talk) cancelHeld(ctx context.Context, who talker, p wire.TalkCancel) (any, error) {
	if err := t.mayDecide(ctx, who, p.Request); err != nil {
		return nil, err
	}
	return t.cancel(ctx, who, p)
}

// mayDecide keeps an answer of the user from being saved as that of an unknown caller.
func (t *talk) mayDecide(ctx context.Context, who talker, request int64) error {
	if who.Author != threads.User {
		return errors.New("only a sidecar that raptorpack opened can speak for you, so nothing was changed")
	}
	found, err := t.threads.Requests(ctx, who.Caller, request)
	if err == nil && found[0].State != threads.Held {
		err = fmt.Errorf("request %d is already %s, so nothing was changed", request, found[0].State)
	}
	return err
}

// view opens a float over the caller's pane.
func (t *talk) view(ctx context.Context, who talker, p wire.ViewOpen) (any, error) {
	if who.pane == "" {
		return nil, errBadTalk
	}
	shown, err := t.viewed(ctx, who, p)
	if err != nil {
		return nil, err
	}
	shown.pane = who.pane
	return nil, t.floats.open(shown)
}

func (t *talk) viewed(ctx context.Context, who talker, p wire.ViewOpen) (float, error) {
	switch {
	case p.Post > 0:
		found, err := t.threads.Latest(ctx, who.Caller, p.Post-1, talkThreads) // as many as CHAT can show
		if err != nil {
			return float{}, err
		}
		for _, thread := range found {
			for _, post := range thread.Posts {
				if post.ID == p.Post {
					return postsFloat(fmt.Sprintf("post %d", p.Post), []threads.Post{post})
				}
			}
		}
		return float{}, fmt.Errorf("post %d isn't in this tab", p.Post)
	case p.Request > 0:
		thread, err := t.threads.ReadRequest(ctx, who.Caller, p.Request)
		if err != nil {
			return float{}, err
		}
		return postsFloat(fmt.Sprintf("request %d", p.Request), thread.Posts)
	case hubRun.MatchString(p.Run):
		return answerFloat(p.Run, t.answerFile(p.Run))
	}
	return float{}, errBadTalk
}

func (t *talk) read(ctx context.Context, who talker, p wire.TalkRead) (any, error) {
	var found []threads.Thread
	var err error
	switch {
	case p.Request != 0 && p.Thread != 0:
		return nil, errBadTalk
	case p.Request != 0:
		return t.readRequest(ctx, who, p)
	case p.Thread != 0:
		found = make([]threads.Thread, 1)
		found[0], err = t.threads.Read(ctx, who.Caller, p.Thread, p.Since)
	default:
		found, err = t.threads.Latest(ctx, who.Caller, p.Since, latestCount)
	}
	if err != nil {
		return nil, err
	}
	return t.posts(found, p.JSON)
}

// chat is what Session's CHAT shows of the tab.
func (t *talk) chat(ctx context.Context, who talker, _ wire.TalkTab) (any, error) {
	latest, err := t.threads.Latest(ctx, who.Caller, 0, talkThreads)
	if err != nil {
		return nil, err
	}
	var said sessiontab.Talk
	said.SetChat(latest)
	return said, nil
}

// readRequest tells the agent asked what to do, as long as it can answer and nothing more
// was said, such as why it was held.
func (t *talk) readRequest(ctx context.Context, who talker, p wire.TalkRead) (any, error) {
	requests, err := t.threads.Requests(ctx, who.Caller, p.Request)
	if err != nil {
		return nil, err
	}
	thread, err := t.threads.ReadRequest(ctx, who.Caller, p.Request)
	if err != nil {
		return nil, err
	}
	r := requests[0]
	if asked := who.Author == threads.Unknown || who.Member == r.Member; asked && r.State.Open() && len(thread.Posts) == 1 && !p.JSON {
		return wire.TalkPosts{Text: deliver.WholeRequest(r, thread.Posts[0].Text, t.binary)}, nil
	}
	return t.posts([]threads.Thread{thread}, p.JSON)
}

// posts is the only way out for what agents wrote. It leaves out threads without posts.
func (t *talk) posts(found []threads.Thread, asJSON bool) (wire.TalkPosts, error) {
	var posts wire.TalkPosts
	for _, thread := range found {
		switch {
		case len(thread.Posts) == 0:
		case asJSON:
			posts.Threads = append(posts.Threads, wireThread(thread))
		default:
			posts.Text += deliver.Thread(thread, t.binary)
		}
	}
	data, err := json.Marshal(posts)
	if err == nil && len(data) > talkLimit {
		err = errTalkTooLong
	}
	if err != nil {
		return wire.TalkPosts{}, err
	}
	return posts, nil
}

func (t *talk) who(ctx context.Context, who talker, _ wire.TalkWho) (any, error) {
	tab := cmp.Or(who.tab.ID, who.Tab)
	if tab == 0 {
		return nil, errors.New("the tab of this call isn't known, so name it with --tab")
	}
	members, err := t.threads.Members(ctx, tab)
	if err != nil {
		return nil, err
	}
	open, err := t.threads.OpenRequests(ctx, tab)
	if err != nil {
		return nil, err
	}
	here := slices.DeleteFunc(slices.Clone(t.model.status().Agents), func(a wire.AgentPane) bool {
		return !slices.ContainsFunc(members, func(m threads.Member) bool { return m.State == threads.Here && m.Block == a.BlockID })
	})
	states := map[string]string{}
	for _, a := range t.files.withStates(ctx, here) {
		states[a.BlockID] = a.State
	}
	found := wire.TalkMembers{You: who.name, Tab: who.tab.Address, Members: []wire.TalkMember{}}
	for _, m := range members {
		shown := wire.TalkMember{Name: m.Name, Agent: m.Agent, State: "away"}
		if m.State == threads.Here {
			shown.State = cmp.Or(states[m.Block], rex.PaneUnknown)
		}
		for _, r := range open {
			if r.Member == m.ID {
				shown.Requests = append(shown.Requests, wireRequest(r, shown.State == rex.PaneBlocked))
			}
		}
		found.Members = append(found.Members, shown)
	}
	return found, nil
}

func posted(p threads.Post) wire.TalkPosted {
	return wire.TalkPosted{Thread: p.Thread, Post: p.ID, Requests: wireRequests(p.Requests)}
}

func wireThread(t threads.Thread) wire.TalkThread {
	shown := wire.TalkThread{ID: t.ID}
	for _, p := range t.Posts {
		shown.Posts = append(shown.Posts, wire.TalkPost{
			ID: p.ID, From: wireSpeaker(p.From), Kind: string(p.Kind), Request: p.Request, At: p.At, Text: p.Text,
			Requests: wireRequests(p.Requests),
		})
	}
	return shown
}

func wireSpeaker(s threads.Speaker) wire.TalkSpeaker {
	return wire.TalkSpeaker{Author: string(s.Author), Name: s.Name}
}

func wireRequests(requests []threads.Request) []wire.TalkRequest {
	var shown []wire.TalkRequest
	for _, r := range requests {
		shown = append(shown, wireRequest(r, false))
	}
	return shown
}

func wireRequest(r threads.Request, blocked bool) wire.TalkRequest {
	open := r.State.Open()
	return wire.TalkRequest{
		ID: r.ID, Thread: r.Thread, From: wireSpeaker(r.From), To: r.Name, State: string(r.State),
		Closed: open && r.Closed, Blocked: open && blocked, Changed: r.Changed, Expires: r.Expires,
	}
}
