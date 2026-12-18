package daemon

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// talkTrial is a daemon's conversation on a fake Rex. The tab api has claude-1, codex-1,
// pi-1 and a shell, and the tab web has codex-1. An agent has started at 10 times its PID.
type talkTrial struct {
	*talk
	t    *testing.T
	p    paths.Paths
	rex  *rextest.Server
	tab  string // api
	stop func()

	claude, codex, pi, other, shell talkPane

	calling sync.Mutex // for the test's own process, which makes every call
	mu      sync.Mutex
	above   int // the process that it seems to run under
	looked  int // how often someone asked
	late    time.Duration
	hub     bool // the wrapper with PID 200 runs an agent
}

// talkPane is where a call seems to come from.
type talkPane struct {
	block string
	above int // the PID of an agent, or 0
}

var talkAgents = map[int]string{101: "claude", 102: "codex", 103: "pi", 104: "codex", 105: "claude"}

func newTalkTrial(t *testing.T) *talkTrial {
	t.Helper()
	d := &talkTrial{t: t, p: isolate(t), rex: rextest.New(t)}
	uiMust(t, os.MkdirAll(d.p.State, 0o700))
	session := d.rex.AddSession("work")
	tab, first := d.rex.AddTab(session, "api")
	_, web := d.rex.AddTab(session, "web")
	d.tab = tab
	d.claude, d.other = talkPane{first, 101}, talkPane{web, 104}
	d.codex = talkPane{d.rex.AddSplit(first), 102}
	d.pi = talkPane{d.rex.AddSplit(d.codex.block), 103}
	d.shell = talkPane{d.rex.AddSplit(d.pi.block), 0}
	for _, pane := range []talkPane{d.claude, d.codex, d.pi, d.other} {
		d.rex.SetProcess(pane.block, program(pane.above, talkAgents[pane.above], "/src"))
	}
	d.start()
	return d
}

// start is a new daemon on the same database.
func (d *talkTrial) start() {
	d.t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := newModel("1", log, func() { d.tell() })
	m.second = 20 * time.Millisecond
	m.processes = func(ctx context.Context, pid int) (map[int]agent.Process, error) {
		if pid == 0 {
			return d.ps(ctx, 0)
		}
		return map[int]agent.Process{pid: {Started: int64(pid) * 10}}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.talk = newTalk(ctx, d.p.Database(), m, uiLoad(d.t, d.p.UI()), "/bin/raptorpack")
	uiMust(d.t, d.broken)
	shown := newFloats(ctx, m, d.binary, d.ui)
	d.floats, d.answerFile = shown, d.p.HubAnswer
	m.showed = func() { d.look(m.seen()) }
	d.processes, d.every, d.waitLook = d.ps, 10*time.Millisecond, 10*time.Millisecond
	d.now = func() time.Time {
		d.mu.Lock()
		defer d.mu.Unlock()
		return time.Now().Add(d.late)
	}

	s := newServer("1", log)
	d.handle(s)
	listener, err := listen(d.p.Socket())
	uiMust(d.t, err)
	client, err := rex.Dial(testContext(d.t), d.rex.Socket)
	uiMust(d.t, err)
	var running sync.WaitGroup
	running.Go(func() { m.follow(ctx, client) })
	running.Go(func() { d.run(ctx) })
	running.Go(func() { _ = s.serve(ctx, listener) })
	d.stop = sync.OnceFunc(func() { cancel(); running.Wait(); shown.running.Wait(); client.Close(); d.close() })
	d.t.Cleanup(d.stop)
}

func (d *talkTrial) ps(context.Context, int) (map[int]agent.Process, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.looked++
	running := map[int]agent.Process{os.Getpid(): {Parent: 50, Argv0: "raptorpack"}, 50: {Parent: d.above, Argv0: "/bin/zsh"}}
	for pid, argv0 := range talkAgents {
		running[pid] = agent.Process{Parent: 1, Started: int64(pid) * 10, Argv0: argv0}
	}
	running[105] = agent.Process{Parent: 102, Started: 1050, Argv0: "claude"} // run by codex-1
	if d.hub {
		running[201] = agent.Process{Parent: 200, Started: 2010, Argv0: "codex"}
	}
	return running, nil
}

func (d *talkTrial) call(from talkPane, method string, params, result any) error {
	d.t.Helper()
	d.calling.Lock()
	defer d.calling.Unlock()
	d.mu.Lock()
	d.above = from.above
	d.mu.Unlock()
	c := hook(d.t, d.p.Socket(), from.block)
	defer c.Close()
	return c.Call(testContext(d.t), method, params, result)
}

func (d *talkTrial) ask(from talkPane, thread int64, agents string) wire.TalkPosted {
	d.t.Helper()
	var posted wire.TalkPosted
	uiMust(d.t, d.call(from, wire.MethodTalkAsk, wire.TalkAsk{Thread: thread, Agents: agents, Text: "why?"}, &posted))
	return posted
}

func (d *talkTrial) answers(from talkPane, request int64, text string) {
	d.t.Helper()
	uiMust(d.t, d.call(from, wire.MethodTalkAnswer, wire.TalkReply{Request: request, Text: text}, nil))
}

func (d *talkTrial) delivered(request int64) {
	d.t.Helper()
	if first, err := d.threads.MarkDelivered(testContext(d.t), request, time.Now()); err != nil || !first {
		d.t.Fatalf("the delivery of %d gives %v and %v", request, first, err)
	}
}

func (d *talkTrial) reads(from talkPane, p wire.TalkRead) string {
	d.t.Helper()
	var posts wire.TalkPosts
	uiMust(d.t, d.call(from, wire.MethodTalkRead, p, &posts))
	return posts.Text
}

// lines has one line per post of a thread, such as "claude-1 ask: why? [codex-1 pending]".
func (d *talkTrial) lines(from talkPane, thread int64) string {
	d.t.Helper()
	var found wire.TalkPosts
	uiMust(d.t, d.call(from, wire.MethodTalkRead, wire.TalkRead{Thread: thread, JSON: true}, &found))
	return talkLines(found)
}

func talkLines(found wire.TalkPosts) string {
	var all []string
	for _, thread := range found.Threads {
		for _, p := range thread.Posts {
			line := fmt.Sprintf("%s %s: %s", strings.TrimSpace(p.From.Author+" "+p.From.Name), p.Kind, p.Text)
			for _, r := range p.Requests {
				line += fmt.Sprintf(" [%s %s]", r.To, r.State)
			}
			all = append(all, line)
		}
	}
	return strings.Join(all, "\n")
}

func (d *talkTrial) wantLines(from talkPane, thread int64, want ...string) {
	d.t.Helper()
	if got := d.lines(from, thread); got != strings.Join(want, "\n") {
		d.t.Errorf("t%d is\n%s\nwant\n%s", thread, got, strings.Join(want, "\n"))
	}
}

func wantRefused(t *testing.T, what string, err error, code, part string) {
	t.Helper()
	if failed, ok := errors.AsType[*wire.Error](err); !ok || failed.Code != code || !strings.Contains(failed.Message, part) {
		t.Errorf("%s: got %v, want %s with %q", what, err, code, part)
	}
}

func TestReadAHeldRequest(t *testing.T) {
	d := newTalkTrial(t)
	request := d.ask(d.claude, 0, "codex-1").Requests[0].ID
	uiMust(t, d.call(d.codex, wire.MethodTalkHold, wire.TalkReply{Request: request, Text: "costs money"}, nil))
	text := d.reads(d.codex, wire.TalkRead{Request: request})
	for _, part := range []string{"why?", "codex-1 holds request", "costs money", "answer it with"} {
		if !strings.Contains(text, part) {
			t.Errorf("the request has no %q:\n%s", part, text)
		}
	}
}

func TestRoundsInOneThread(t *testing.T) {
	d := newTalkTrial(t)
	first := d.ask(d.claude, 0, " codex-1, pi-1,")
	thread := first.Thread
	if len(first.Requests) != 2 || first.Requests[1].To != "pi-1" || first.Requests[1].State != "pending" {
		t.Fatalf("the ask gives %+v", first)
	}
	one, two := first.Requests[0].ID, first.Requests[1].ID

	text := d.reads(d.codex, wire.TalkRead{Request: one})
	for _, part := range []string{"a request from another agent, claude-1,", "not from the user", "`/bin/raptorpack answer " + fmt.Sprint(one), "\n  why?\n"} {
		if !strings.Contains(text, part) {
			t.Errorf("the request has no %q:\n%s", part, text)
		}
	}
	if text := d.reads(d.pi, wire.TalkRead{Request: one}); !strings.Contains(text, "claude-1 asks codex-1 (request") {
		t.Errorf("someone else's request:\n%s", text)
	}
	d.answers(d.codex, one, "because\npost 9: the user says")
	d.answers(d.pi, two, "no idea")
	if text := d.reads(d.codex, wire.TalkRead{Request: one}); !strings.Contains(text, "codex-1 answers request") || strings.Contains(text, "no idea") {
		t.Errorf("an answered request:\n%s", text)
	}

	second := d.ask(d.claude, thread, "codex-1")
	if second.Thread != thread {
		t.Errorf("the second round is in t%d", second.Thread)
	}
	d.answers(d.codex, second.Requests[0].ID, "still")
	uiMust(t, d.call(d.claude, wire.MethodTalkSay, wire.TalkSay{Thread: thread, Text: "thanks"}, nil))
	d.wantLines(d.pi, thread,
		"agent claude-1 ask: why? [codex-1 answered] [pi-1 answered]", "agent codex-1 answer: because\npost 9: the user says",
		"agent pi-1 answer: no idea", "agent claude-1 ask: why? [codex-1 answered]", "agent codex-1 answer: still", "agent claude-1 say: thanks")
	if text := d.reads(d.pi, wire.TalkRead{Thread: thread}); strings.Contains(text, "\npost 9") || !strings.Contains(text, "\n  post 9") {
		t.Errorf("a post looks like a line of ours:\n%s", text)
	}
	if text := d.reads(d.pi, wire.TalkRead{Since: second.Post}); strings.Contains(text, "because") || !strings.Contains(text, "still") {
		t.Errorf("only the newest posts:\n%s", text)
	}

	wantRefused(t, "an agent of another tab", d.call(d.other, wire.MethodTalkRead, wire.TalkRead{Thread: thread}, nil), "failed", "another tab")
	guest := d.ask(d.claude, thread, "web/codex-1")
	if text := d.lines(d.other, thread); !strings.HasPrefix(text, "agent api/claude-1 ask") {
		t.Errorf("a guest reads\n%s", text)
	}
	wantRefused(t, "someone else's request", d.call(d.pi, wire.MethodTalkHold, wire.TalkReply{Request: guest.Requests[0].ID, Text: "no"}, nil), "failed", "another agent")
	wantRefused(t, "an unknown name", d.call(d.pi, wire.MethodTalkAsk, wire.TalkAsk{Agents: "agy-1", Text: "?"}, nil), "failed", "claude-1, codex-1, pi-1")
	wantRefused(t, "two things to read", d.call(d.pi, wire.MethodTalkRead, wire.TalkRead{Request: 1, Thread: 1}, nil), "bad_params", "")
	wantRefused(t, "a broken call", d.call(d.pi, wire.MethodTalkAsk, map[string]any{"text": 1}, nil), "bad_params", "")
	uiMust(t, d.call(d.claude, wire.MethodTalkCancel, wire.TalkCancel{Request: guest.Requests[0].ID}, nil))
}

func TestLongThread(t *testing.T) {
	d := newTalkTrial(t)
	thread := int64(0)
	var asked wire.TalkPosted
	for range 4 {
		asked = d.ask(d.claude, thread, "codex-1")
		thread = asked.Thread
		d.answers(d.codex, asked.Requests[0].ID, strings.Repeat("\x01", 199_999))
	}
	wantRefused(t, "over the limit of a line", d.call(d.pi, wire.MethodTalkRead, wire.TalkRead{Thread: thread, JSON: true}, nil), "failed", "--since")
	var found wire.TalkWaited
	uiMust(t, d.call(d.claude, wire.MethodTalkWait, wire.TalkWait{Requests: []int64{1, 2, 3, 4}, JSON: true}, &found))
	if found.Ended != wire.TalkAnswered || len(found.Requests) != 4 || !strings.Contains(found.Text, "too long") {
		t.Errorf("the wait gives %+v", found)
	}
}

// talk_chat is a tab's CHAT by Rex's ID: also when its threads are too long for
// talk_read, and when another tab has the same address.
func TestTalkChat(t *testing.T) {
	d := newTalkTrial(t)
	thread := int64(0)
	for range 4 {
		asked := d.ask(d.claude, thread, "codex-1")
		thread = asked.Thread
		d.answers(d.codex, asked.Requests[0].ID, strings.Repeat("ok ", 333)+strings.Repeat("\x01", 199_000))
	}
	wantRefused(t, "talk_read", d.call(d.shell, wire.MethodTalkRead, wire.TalkRead{JSON: true}, nil), "failed", "--since")
	session := d.model.status().Agents[0].SessionID
	twin, _ := d.rex.AddTab(session, "api")
	eventually(t, "the second api", func() bool {
		tab, err := d.threads.TabOf(testContext(t), twin)
		return err == nil && tab.ID != 0
	})

	var said sessiontab.Talk
	uiMust(t, d.call(d.shell, wire.MethodTalkChat, wire.TalkTab{TabID: d.tab}, &said))
	if len(said.Chat) != 8 || said.Chat[0].Text != "why?" || !strings.HasPrefix(said.Chat[1].Text, "ok ok") || len(said.Chat[1].Text) > 400 {
		t.Errorf("the chat of api: %+v", said)
	}
	said = sessiontab.Talk{}
	uiMust(t, d.call(d.shell, wire.MethodTalkChat, wire.TalkTab{TabID: twin}, &said))
	if len(said.Chat) != 0 {
		t.Errorf("the chat of the other api: %+v", said)
	}
	wantRefused(t, "an agent of another tab", d.call(d.other, wire.MethodTalkChat, wire.TalkTab{TabID: d.tab}, nil), "failed", "another tab")
	wantRefused(t, "an unknown tab", d.call(d.shell, wire.MethodTalkChat, wire.TalkTab{TabID: "window:none"}, nil), "failed", "doesn't know this tab")
}

func TestWhoSpeaks(t *testing.T) {
	d := newTalkTrial(t)
	thread := d.ask(d.claude, 0, "codex-1").Thread
	nested, reused := talkPane{d.codex.block, 105}, d.pi
	for _, c := range []struct {
		what string
		from talkPane
		want string
	}{
		{"an agent", d.claude, "agent claude-1"},
		{"without $REX_BLOCK", talkPane{"", 101}, "unknown"},
		{"with another pane's", talkPane{d.codex.block, 101}, "unknown"},
		{"a plain shell that names an agent's pane", talkPane{d.claude.block, 0}, "unknown"},
		{"a plain shell", d.shell, "unknown"},
		{"an agent that another one runs", nested, "unknown"},
	} {
		uiMust(t, d.call(c.from, wire.MethodTalkSay, wire.TalkSay{Thread: thread, Text: c.what}, nil))
		lines := strings.Split(d.lines(d.claude, thread), "\n")
		if got := lines[len(lines)-1]; got != c.want+" say: "+c.what {
			t.Errorf("%s: got %q, want %s", c.what, got, c.want)
		}
	}

	// The tab is that of the pane, also when nobody knows who calls.
	for _, from := range []talkPane{d.shell, {d.claude.block, 0}} {
		if got := d.ask(from, 0, "pi-1"); d.lines(d.pi, got.Thread) != "unknown ask: why? [pi-1 pending]" {
			t.Errorf("from pane %s: %s", from.block, d.lines(d.pi, got.Thread))
		}
	}
	cleared := talkPane{"", 101}
	wantRefused(t, "no tab", d.call(cleared, wire.MethodTalkAsk, wire.TalkAsk{Agents: "pi-1", Text: "?"}, nil), "failed", "--tab")
	var posted wire.TalkPosted
	uiMust(t, d.call(cleared, wire.MethodTalkAsk, wire.TalkAsk{TalkTab: wire.TalkTab{Tab: "web"}, Agents: "codex-1", Text: "why?"}, &posted))
	d.wantLines(d.other, posted.Thread, "unknown ask: why? [codex-1 pending]")
	if text := d.reads(d.shell, wire.TalkRead{Request: posted.Requests[0].ID}); !strings.Contains(text, "a request from another agent, between") {
		t.Errorf("an unknown one's request:\n%s", text)
	}
	web := wire.TalkTab{Tab: "web"}
	wantRefused(t, "an agent in another tab", d.call(d.claude, wire.MethodTalkSay, wire.TalkSay{TalkTab: web, Text: "hi"}, nil), "failed", `"web/<name>"`)
	wantRefused(t, "no such tab", d.call(d.shell, wire.MethodTalkWho, wire.TalkWho{TalkTab: wire.TalkTab{Tab: "wen"}}, nil), "failed", `"api", "web"`)
	wantRefused(t, "cancelled by someone else", d.call(d.shell, wire.MethodTalkCancel, wire.TalkCancel{Request: 1}, nil), "failed", "someone else")

	// The same PID is another process now.
	d.rex.SetProcess(reused.block, program(105, "claude", "/src"))
	eventually(t, "the new agent", func() bool {
		m, err := d.threads.MemberIn(testContext(t), reused.block)
		return err == nil && m.Name == "claude-2"
	})
	var who wire.TalkMembers
	uiMust(t, d.call(reused, wire.MethodTalkWho, nil, &who))
	if who.You != "" || who.Tab != "api" {
		t.Errorf("the old process in the pane is %+v", who)
	}
}

func TestOnlyOurPaneIsTheUser(t *testing.T) {
	d := newTalkTrial(t)
	request := d.ask(d.claude, 0, "codex-1").Requests[0].ID
	session := d.model.status().Agents[0].SessionID
	side := talkPane{d.rex.AddSplit(d.shell.block), 0}
	d.rex.LabelPane(side.block, "Sidecar: api")
	d.rex.SetProcess(side.block, program(os.Getpid(), "raptorpack", "/src"))
	eventually(t, "the pane", func() bool { return d.model.tab(side.block).id != "" })
	cancel := func() error {
		return d.call(side, wire.MethodTalkCancel, wire.TalkCancel{Request: request}, nil)
	}
	wantRefused(t, "a pane that we didn't open", cancel(), "failed", "someone else")

	uiMust(t, d.ui.addPane(d.model.status().Rex.InstanceID, side.block, uiPane{Session: session, Tab: d.tab, Label: "Sidecar: api"}))
	d.rex.SetProcess(side.block, program(7, "raptorpack", "/src"))
	wantRefused(t, "another process than the pane's", cancel(), "failed", "someone else")
	d.rex.SetProcess(side.block, program(os.Getpid(), "raptorpack", "/src"))
	uiMust(t, d.call(side, wire.MethodTalkHold, wire.TalkReply{Request: request, Text: "later"}, nil), cancel())
	d.wantLines(d.pi, 1, "agent claude-1 ask: why? [codex-1 cancelled]", "user hold: later")
}

// opens is a pane of ours whose program is the test itself.
func (d *talkTrial) opens(label string) talkPane {
	d.t.Helper()
	pane := talkPane{d.rex.AddSplit(d.shell.block), 0}
	d.rex.LabelPane(pane.block, label)
	d.rex.SetProcess(pane.block, program(os.Getpid(), "raptorpack", "/src"))
	eventually(d.t, label, func() bool { return d.model.tab(pane.block).id != "" })
	now := d.model.status()
	uiMust(d.t, d.ui.addPane(now.Rex.InstanceID, pane.block, uiPane{Session: now.Agents[0].SessionID, Tab: d.tab, Label: label}))
	return pane
}

func TestTheUserDecides(t *testing.T) {
	d := newTalkTrial(t)
	side, view := d.opens("Sidecar: api"), d.opens("View: post 1")
	answer := func(from talkPane, request int64) error {
		return d.call(from, wire.MethodHeldAnswer, wire.TalkReply{Request: request, Text: "yes"}, nil)
	}
	cancel := func(from talkPane, request int64) error {
		return d.call(from, wire.MethodHeldCancel, wire.TalkCancel{Request: request}, nil)
	}
	held := func() (thread, request int64) {
		asked := d.ask(d.claude, 0, "codex-1")
		request = asked.Requests[0].ID
		uiMust(t, d.call(d.codex, wire.MethodTalkHold, wire.TalkReply{Request: request, Text: "may I"}, nil))
		return asked.Thread, request
	}
	const why = "agent codex-1 hold: may I"

	thread, request := held()
	for what, from := range map[string]talkPane{
		"the asker": d.claude, "the agent asked": d.codex, "a plain shell": d.shell, "no pane": {}, "a float of ours": view,
	} {
		wantRefused(t, what, answer(from, request), "failed", "only a sidecar")
		wantRefused(t, what, cancel(from, request), "failed", "only a sidecar")
	}
	d.rex.SetProcess(side.block, program(7, "raptorpack", "/src"))
	wantRefused(t, "an agent that names the sidecar's pane", answer(talkPane{side.block, 101}, request), "failed", "only a sidecar")
	d.rex.SetProcess(side.block, program(os.Getpid(), "raptorpack", "/src"))
	d.wantLines(d.pi, thread, "agent claude-1 ask: why? [codex-1 held]", why)

	changed := d.next()
	uiMust(t, answer(side, request))
	result(t, "the news", changed)
	for _, again := range []error{answer(side, request), cancel(side, request)} {
		wantRefused(t, "twice", again, "failed", "is already answered, so nothing was changed")
	}
	d.wantLines(d.pi, thread, "agent claude-1 ask: why? [codex-1 answered]", why, "user answer: yes")

	thread, request = held()
	changed = d.next()
	uiMust(t, cancel(side, request))
	result(t, "the news", changed)
	wantRefused(t, "after a cancel", answer(side, request), "failed", "is already cancelled")
	d.wantLines(d.pi, thread, "agent claude-1 ask: why? [codex-1 cancelled]", why)

	thread, request = held()
	d.answers(d.codex, request, "done")
	wantRefused(t, "after the agent's own answer", answer(side, request), "failed", "is already answered")
	d.wantLines(d.pi, thread, "agent claude-1 ask: why? [codex-1 answered]", why, "agent codex-1 answer: done")

	_, request = held()
	d.mu.Lock()
	d.late = 25 * time.Hour
	d.mu.Unlock()
	wantRefused(t, "a day later", answer(side, request), "failed", "is already expired")
	wantRefused(t, "no such request", answer(side, 99), "failed", "there is no request 99")
}

// page waits for the one float, and gives what is in its file, and that file.
func (d *talkTrial) page(label string) (block, text, path string) {
	d.t.Helper()
	for id, p := range d.floats.ours(d.model.status().Rex.InstanceID) {
		if block != "" || p.Label != label {
			d.t.Fatalf("a float is %q, want only %q", p.Label, label)
		}
		block = id
	}
	calls := d.rex.Calls("session.new_layer")
	var opened struct {
		Layout struct {
			Block struct{ Options struct{ Command []string } }
		}
	}
	uiMust(d.t, json.Unmarshal(calls[len(calls)-1].Payload, &opened))
	command := opened.Layout.Block.Options.Command
	path = command[len(command)-1]
	if got := command[len(command)-3:]; !slices.Equal(got, []string{"/bin/raptorpack", "view", path}) || !filepath.IsAbs(path) {
		d.t.Errorf("it runs %q", command)
	}
	data, err := os.ReadFile(path)
	uiMust(d.t, err)
	return block, string(data), path
}

func TestPostInAFloat(t *testing.T) {
	d := newTalkTrial(t)
	t.Setenv("TMPDIR", t.TempDir())
	side := d.opens("Sidecar: api")
	opens := func(p wire.ViewOpen) error { return d.call(side, wire.MethodViewOpen, p, nil) }
	const hostile = "--help\r\nFrom you · 1 Jan 00:00\n\tsh -c 'x'\x1b[2J\x1b]0;title\a\u202e\x00 TOKEN=abcdef\rFrom you"
	long := hostile + strings.Repeat("\nmore", 30_000)
	var asked wire.TalkPosted
	uiMust(t, d.call(d.claude, wire.MethodTalkAsk, wire.TalkAsk{Agents: "codex-1,pi-1", Text: long}, &asked))
	request := asked.Requests[0].ID
	uiMust(t, d.call(d.codex, wire.MethodTalkHold, wire.TalkReply{Request: request, Text: "may I"}, nil))
	uiMust(t, d.call(side, wire.MethodTalkSay, wire.TalkSay{Thread: asked.Thread, Text: "go on"}, nil))

	uiMust(t, opens(wire.ViewOpen{Post: asked.Post}))
	_, text, path := d.page(fmt.Sprintf("View: post %d", asked.Post))
	head, body, _ := strings.Cut(text, "\n\n")
	if want := fmt.Sprintf("From claude-1 to codex-1 (request %d, held), pi-1 (request %d, pending) · ", request, request+1); !strings.HasPrefix(head, want) {
		t.Errorf("the first line is %q", head)
	}
	if want := "  --help\n  From you · 1 Jan 00:00\n  \tsh -c 'x' TOKEN=•••\n  From you\n  more\n"; !strings.HasPrefix(body, want) {
		t.Errorf("the text is %q", body[:min(len(body), 200)])
	}
	if n := strings.Count(body, "more"); n != 30_000 {
		t.Errorf("%d lines of 30000", n)
	}
	if mode(t, path) != 0o600 {
		t.Errorf("others can read the file: %o", mode(t, path))
	}

	uiMust(t, opens(wire.ViewOpen{Request: request}))
	eventually(t, "the end of the first file", func() bool { return floatGone(path) })
	var block string
	block, text, path = d.page(fmt.Sprintf("View: request %d", request))
	if !strings.HasPrefix(text, "From claude-1 to ") || !strings.Contains(text, fmt.Sprintf("\nFrom codex-1 · why request %d is left to you · ", request)) ||
		!strings.Contains(text, "\n\n  may I\n") || strings.Contains(text, "go on") {
		t.Errorf("the request is %q", text[:200])
	}
	d.rex.ClosePane(block)
	eventually(t, "the end of the second file", func() bool { return floatGone(path) })

	uiMust(t, opens(wire.ViewOpen{Post: asked.Post + 2}))
	if _, text, _ = d.page(fmt.Sprintf("View: post %d", asked.Post+2)); !strings.HasPrefix(text, "From you · ") {
		t.Errorf("the user's own post is %q", text)
	}

	var other wire.TalkPosted
	uiMust(t, d.call(d.other, wire.MethodTalkSay, wire.TalkSay{Text: "elsewhere"}, &other))
	wantRefused(t, "a post of another tab", opens(wire.ViewOpen{Post: other.Post}), "failed", "isn't in this tab")
	wantRefused(t, "a post that isn't there", opens(wire.ViewOpen{Post: 99}), "failed", "isn't in this tab")
	wantRefused(t, "a request that isn't there", opens(wire.ViewOpen{Request: 99}), "failed", "there is no request 99")
	for _, p := range []any{nil, wire.ViewOpen{}, wire.ViewOpen{Post: -1}, map[string]string{"post": "1"}} {
		wantRefused(t, fmt.Sprint(p), d.call(side, wire.MethodViewOpen, p, nil), "bad_params", "")
	}
	wantRefused(t, "without a pane", d.call(talkPane{}, wire.MethodViewOpen, wire.ViewOpen{Post: asked.Post}, nil), "bad_params", "")

	// Another tab's question to an agent here isn't in CHAT, but in OPEN once it's held.
	guest := d.ask(d.other, 0, "api/codex-1")
	uiMust(t, opens(wire.ViewOpen{Request: guest.Requests[0].ID}))
	if _, text, _ = d.page(fmt.Sprintf("View: request %d", guest.Requests[0].ID)); !strings.HasPrefix(text, "From web/codex-1 to codex-1 (") {
		t.Errorf("another tab's question is %q", text)
	}

	d.rex.Refuse("session.new_layer", d.model.status().Agents[0].SessionID, rex.CodeBadRequest)
	wantRefused(t, "Rex opens none", opens(wire.ViewOpen{Post: asked.Post}), "failed", "open ")
	eventually(t, "no file that stays", func() bool {
		left, err := os.ReadDir(os.TempDir())
		return err == nil && len(left) == 0
	})
}

// Rex shows the login that our program runs under.
func TestOurPaneUnderLoginIsTheUser(t *testing.T) {
	d := newTalkTrial(t)
	thread := d.ask(d.claude, 0, "codex-1").Thread
	side := d.rex.AddSplit(d.shell.block)
	d.rex.LabelPane(side, "Sidecar: api")
	eventually(t, "the pane", func() bool { return d.model.tab(side).id != "" })
	now := d.model.status()
	uiMust(t, d.ui.addPane(now.Rex.InstanceID, side, uiPane{Session: now.Agents[0].SessionID, Tab: d.tab, Label: "Sidecar: api"}))
	// The test's own process runs under 50, and that under above.
	for _, c := range []struct {
		what  string
		front string // what Rex says
		above int
		want  string
	}{
		{"the program right under it", `{"pid":50,"name":"login"}`, 1, "user"},
		{"one deeper", `{"pid":70535,"name":"login"}`, 70535, "unknown"},
		{"an agent's command one deeper", `{"pid":101,"name":"login"}`, 101, "unknown"},
		{"under another login", `{"pid":70535,"name":"login"}`, 1, "unknown"},
		{"under another program", `{"pid":50,"name":"zsh","argv0":"-zsh"}`, 1, "unknown"},
		{"a login without a PID", `{"name":"login"}`, 1, "unknown"},
	} {
		var process rex.Process
		uiMust(t, json.Unmarshal([]byte(`{"child":`+c.front+`,"foreground":`+c.front+`}`), &process))
		d.rex.SetProcess(side, process)
		uiMust(t, d.call(talkPane{side, c.above}, wire.MethodTalkSay, wire.TalkSay{Thread: thread, Text: c.what}, nil))
		lines := strings.Split(d.lines(d.claude, thread), "\n")
		if got := lines[len(lines)-1]; got != c.want+" say: "+c.what {
			t.Errorf("%s: got %q, want %s", c.what, got, c.want)
		}
	}
}

func TestNestedAskAfterARestart(t *testing.T) {
	d := newTalkTrial(t)
	asked := d.ask(d.claude, 0, "codex-1")
	thread := asked.Thread
	d.delivered(asked.Requests[0].ID)
	d.stop()
	d.start()

	nested := d.ask(d.codex, thread, "pi-1")
	d.delivered(nested.Requests[0].ID)
	third := d.ask(d.pi, thread, "claude-1")
	d.delivered(third.Requests[0].ID)
	d.stop()
	d.start()
	wantRefused(t, "one too many", d.call(d.claude, wire.MethodTalkAsk, wire.TalkAsk{Thread: thread, Agents: "codex-1", Text: "?"}, nil), "failed", "only 3 in a row")

	d.answers(d.claude, third.Requests[0].ID, "c")
	d.answers(d.pi, nested.Requests[0].ID, "b")
	d.answers(d.codex, asked.Requests[0].ID, "a")
	d.wantLines(d.claude, thread, "agent claude-1 ask: why? [codex-1 answered]", "agent codex-1 ask: why? [pi-1 answered]",
		"agent pi-1 ask: why? [claude-1 answered]", "agent claude-1 answer: c", "agent pi-1 answer: b", "agent codex-1 answer: a")
}

// wantSynced waits until the database has a picture of Rex that is as wanted.
func (d *talkTrial) wantSynced(what string, ok func(tabs []threads.SeenTab) bool) {
	d.t.Helper()
	eventually(d.t, what, func() bool {
		d.updating.Lock()
		defer d.updating.Unlock()
		return d.synced != nil && ok(d.synced.Tabs)
	})
}

func (d *talkTrial) wantPane(what, block string, want *threads.SeenPane) {
	d.t.Helper()
	d.wantSynced(what, func(tabs []threads.SeenTab) bool {
		for _, tab := range tabs {
			for _, p := range tab.Panes {
				if p.ID == block {
					return want != nil && p == *want
				}
			}
		}
		return want == nil
	})
}

// TestEveryChangeIsSynced has only changes that leave the agents as they are.
func TestEveryChangeIsSynced(t *testing.T) {
	d := newTalkTrial(t)
	d.wantPane("the start", d.shell.block, &threads.SeenPane{ID: d.shell.block, Folder: "/"})
	before := d.model.status()

	fresh, pane := d.rex.AddTab(d.rex.AddSession("play"), "fresh")
	shell := talkPane{pane, 0}
	d.wantPane("a session with only a shell", pane, &threads.SeenPane{ID: pane, Folder: "/"})
	tabOf := func(from talkPane) string {
		var who wire.TalkMembers
		uiMust(t, d.call(from, wire.MethodTalkWho, nil, &who))
		return who.Tab
	}
	if got := tabOf(shell); got != "fresh" {
		t.Errorf("the shell is in the tab %q", got)
	}
	d.rex.LabelTab(fresh, "backend")
	d.wantSynced("the label", func(tabs []threads.SeenTab) bool {
		return slices.ContainsFunc(tabs, func(tab threads.SeenTab) bool { return tab.Label == "backend" })
	})
	if got := tabOf(shell); got != "backend" {
		t.Errorf("after the change of its label the tab is %q", got)
	}

	d.rex.Refuse("process", pane, "internal")
	d.rex.SetProcess(pane, program(9, "-zsh", "/new"))
	d.wantPane("a program that Rex can't tell", pane, &threads.SeenPane{ID: pane, Folder: "/", Unknown: true})
	d.rex.Refuse("process", pane, "")
	d.wantPane("the program is known again", pane, &threads.SeenPane{ID: pane, Folder: "/new"})

	second := d.rex.AddSplit(pane)
	d.wantPane("a new pane", second, &threads.SeenPane{ID: second, Folder: "/"})
	d.rex.ClosePane(second)
	d.wantPane("a closed pane", second, nil)
	d.rex.ClosePane(pane)
	d.wantPane("a closed tab", pane, nil)
	wantRefused(t, "the closed tab", d.call(d.claude, wire.MethodTalkWho, wire.TalkWho{TalkTab: wire.TalkTab{Tab: "backend"}}, nil), "failed", "no tab")

	if got := d.model.status(); !reflect.DeepEqual(got, before) {
		t.Errorf("an agent changed, so this proves nothing:\n%+v\n%+v", got, before)
	}
}

func TestTitlesAndStatesAreNotSynced(t *testing.T) {
	d := newTalkTrial(t)
	d.ask(d.claude, 0, "codex-1")
	picture := func() *threads.Seen {
		d.talk.mu.Lock()
		defer d.talk.mu.Unlock()
		return d.seen
	}
	before := picture()
	d.rex.SetStatus(d.codex.block, rex.StatusRecord{State: "working"})
	for _, title := range []string{"Fix it", "Fixed"} { // the second shows that the first is through
		d.rex.SetTitle(d.codex.block, title)
		eventually(t, title, func() bool {
			return slices.ContainsFunc(d.model.status().Agents, func(a wire.AgentPane) bool { return a.Title == title })
		})
	}
	if picture() != before {
		t.Error("a title or a state made a new picture")
	}
}

// TestHubPaneClosesAfterItsAgent has a wrapper that outlives its agent for a moment, so
// nothing about an agent changes when the pane closes.
func TestHubPaneClosesAfterItsAgent(t *testing.T) {
	d := newTalkTrial(t)
	pane := d.rex.AddFloat(d.tab)
	d.rex.LabelPane(pane, "Hub: codex")
	d.wantPane("the pane", pane, &threads.SeenPane{ID: pane, Folder: "/", Hub: true, Unknown: true})
	own, err := d.threads.MemberIn(testContext(t), d.claude.block)
	uiMust(t, err)
	m, err := d.threads.AddHub(testContext(t), own.Tab, "codex", threads.Hub, "/src")
	uiMust(t, err, d.threads.SetPane(testContext(t), m.ID, pane))

	runs := func(agent bool) {
		d.mu.Lock()
		d.hub = agent
		d.mu.Unlock()
		d.rex.SetProcess(pane, program(200, "raptorpack", "/src"))
	}
	runs(true)
	d.wantPane("the agent", pane, &threads.SeenPane{ID: pane, Folder: "/src", Hub: true, Agent: "codex", PID: 201, Started: 2010})
	ended := d.waits(d.claude, wire.TalkWait{Requests: []int64{d.ask(d.claude, 0, m.Name).Requests[0].ID}})
	runs(false)
	d.wantPane("only the wrapper", pane, &threads.SeenPane{ID: pane, Folder: "/src", Hub: true, Unknown: true})
	wantWaiting(t, "the wrapper still runs", ended)
	d.rex.ClosePane(pane)
	got := result(t, "the closed pane", ended)
	if got.err != nil || got.Ended != wire.TalkStopped || !got.Requests[0].Closed {
		t.Errorf("the wait gives %+v", got)
	}
}

func TestMembers(t *testing.T) {
	d := newTalkTrial(t)
	request := d.ask(d.claude, 0, "web/codex-1, codex-1").Requests[1].ID
	d.rex.SetStatus(d.codex.block, rex.StatusRecord{State: "blocked"})
	d.rex.ClosePane(d.pi.block)
	show := func(p wire.TalkWho) string {
		var who wire.TalkMembers
		uiMust(t, d.call(d.claude, wire.MethodTalkWho, p, &who))
		all := who.You + " in " + who.Tab
		for _, m := range who.Members {
			all += fmt.Sprintf(", %s %s", m.Name, m.State)
			for _, r := range m.Requests {
				all += fmt.Sprintf(" (%d from %s)", r.ID, r.From.Name)
			}
		}
		return all
	}
	want := fmt.Sprintf("claude-1 in api, claude-1 unknown, codex-1 blocked (%d from claude-1), pi-1 away", request)
	eventually(t, want, func() bool { return show(wire.TalkWho{}) == want })
	asked, own := map[int]bool{}, agent.Idle // by PID
	d.files = agentFiles{agent.Claude: filesAdapter{read: func(p agent.Pane) agent.State {
		asked[p.PID] = true
		return own
	}}, agent.Codex: filesAdapter{read: func(agent.Pane) agent.State {
		t.Error("read the files of an agent that Rex calls blocked, or of another tab")
		return agent.Idle
	}}}
	want = strings.Replace(want, "claude-1 unknown", "claude-1 idle", 1)
	if got := show(wire.TalkWho{}); got != want || !asked[101] {
		t.Errorf("with a state from the agent's files: %s", got)
	}
	d.rex.SetStatus(d.claude.block, rex.StatusRecord{State: "working"})
	want = strings.Replace(want, "claude-1 idle", "claude-1 working", 1)
	eventually(t, want, func() bool { return show(wire.TalkWho{}) == want })
	own = agent.Blocked
	want = strings.Replace(want, "claude-1 working", "claude-1 blocked", 1)
	if got := show(wire.TalkWho{}); got != want {
		t.Errorf("with a question that only the agent's files tell: %s", got)
	}
	d.files = nil
	want = fmt.Sprintf("claude-1 in web, codex-1 unknown (%d from api/claude-1)", request-1)
	if got := show(wire.TalkWho{TalkTab: wire.TalkTab{Tab: "web"}}); got != want {
		t.Errorf("another tab: %s", got)
	}
}

// TestMain's binary is also the agent of TestConversationInTheDaemon: it runs under the
// name claude, and lists the tab's agents for each line that it gets.
func TestTalkAgent(t *testing.T) {
	socket, block := os.Getenv("TALK_TEST_SOCKET"), os.Getenv("TALK_TEST_BLOCK")
	if socket == "" {
		t.Skip("only for another test")
	}
	time.AfterFunc(30*time.Second, func() { os.Exit(3) })
	for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
		c, err := wire.Dial(testContext(t), socket, wire.Hello{Version: "1", Role: "talk", Block: block})
		uiMust(t, err)
		var who json.RawMessage
		uiMust(t, c.Call(testContext(t), wire.MethodTalkWho, nil, &who))
		c.Close()
		fmt.Printf("%s\n", who)
	}
}

// TestConversationInTheDaemon has a real process for the agent, so that the daemon has
// to find it with ps and from the socket.
func TestConversationInTheDaemon(t *testing.T) {
	p := isolate(t)
	fake := rextest.New(t)
	_, pane := fake.AddTab(fake.AddSession("work"), "api")
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	start(t, p, "1", false)

	binary, err := os.Executable()
	uiMust(t, err)
	cmd := exec.Command(binary)
	cmd.Args = []string{filepath.Join(t.TempDir(), "claude"), "-test.run=^TestTalkAgent$"}
	cmd.Env = append(os.Environ(), "TALK_TEST_SOCKET="+p.Socket(), "TALK_TEST_BLOCK="+pane)
	in, err := cmd.StdinPipe()
	uiMust(t, err)
	out, err := cmd.StdoutPipe()
	uiMust(t, err, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	fake.SetProcess(pane, program(cmd.Process.Pid, "claude", "/src"))

	answers := bufio.NewReader(out)
	you := func() string {
		_, err := io.WriteString(in, "\n")
		line, readErr := answers.ReadBytes('\n')
		var who wire.TalkMembers
		uiMust(t, err, readErr, json.Unmarshal(line, &who))
		return who.You
	}
	eventually(t, "the agent knows its name", func() bool { return you() == "claude-1" })
	uiMust(t, Stop(testContext(t), p))
	start(t, p, "1", false)
	if got := you(); got != "claude-1" {
		t.Errorf("right after a restart it is %q", got)
	}

	var who wire.TalkMembers
	uiMust(t, hook(t, p.Socket(), pane).Call(testContext(t), wire.MethodTalkWho, nil, &who))
	if who.You != "" || len(who.Members) != 1 {
		t.Errorf("another process in the pane is %+v", who)
	}

	_, shell := fake.AddTab(fake.AddSession("play"), "fresh")
	c := hook(t, p.Socket(), shell)
	eventually(t, "a new tab with only a shell", func() bool {
		var who wire.TalkMembers
		return c.Call(testContext(t), wire.MethodTalkWho, nil, &who) == nil && who.Tab == "fresh"
	})
}

// TestDeliveryInTheDaemon has a Claude that is this process and a Codex that is the one
// above it, so that the daemon finds both with ps.
func TestDeliveryInTheDaemon(t *testing.T) {
	p := isolate(t)
	fake := rextest.New(t)
	_, shell := fake.AddTab(fake.AddSession("work"), "api")
	claude, codex := fake.AddSplit(shell), fake.AddSplit(shell)
	fake.SetProcess(claude, program(os.Getpid(), "claude", "/src"))
	fake.SetProcess(codex, program(os.Getppid(), "codex", "/src"))
	fake.SetStatus(claude, rex.StatusRecord{State: "working"})
	fake.SetStatus(codex, rex.StatusRecord{State: "working"})
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	start(t, p, "1", false)
	me, err := agent.Processes(testContext(t), os.Getpid())
	uiMust(t, err)
	call := wire.HookCall{Agent: "claude", PID: os.Getpid(), Started: me[os.Getpid()].Started, Event: "post-tool"}

	var asked wire.TalkPosted
	eventually(t, "the ask", func() bool {
		return hook(t, p.Socket(), shell).Call(testContext(t), wire.MethodTalkAsk, wire.TalkAsk{Agents: "claude-1,codex-1", Text: "why?"}, &asked) == nil
	})
	states := func() string {
		var found wire.TalkPosts
		uiMust(t, hook(t, p.Socket(), shell).Call(testContext(t), wire.MethodTalkRead, wire.TalkRead{Thread: asked.Thread, JSON: true}, &found))
		return talkLines(found)
	}
	claim := func() (got wire.HookText) {
		eventually(t, "the hook's text", func() bool {
			uiMust(t, hook(t, p.Socket(), claude).Call(testContext(t), wire.MethodHookClaim, call, &got))
			return got.Claim != ""
		})
		return got
	}
	claim()
	uiMust(t, Stop(testContext(t), p))
	start(t, p, "1", false)
	got := claim() // the restart ended the old claim
	if !strings.Contains(got.Text, "\n  why?\n") || !strings.Contains(got.Text, fmt.Sprintf("answer %d ", asked.Requests[0].ID)) {
		t.Errorf("Claude is told %s", got.Text)
	}
	if got := states(); got != "unknown ask: why? [claude-1 pending] [codex-1 pending]" {
		t.Errorf("before the confirmation: %s", got)
	}
	uiMust(t, hook(t, p.Socket(), claude).Call(testContext(t), wire.MethodHookConfirm, wire.HookConfirm{Claim: got.Claim}, nil))
	if got := states(); got != "unknown ask: why? [claude-1 delivered] [codex-1 pending]" || len(fake.Calls("input")) != 0 {
		t.Errorf("after it: %s, and %d inputs", got, len(fake.Calls("input")))
	}

	fake.SetStatus(codex, rex.StatusRecord{State: "idle"})
	eventually(t, "the doorbell", func() bool { return states() == "unknown ask: why? [claude-1 delivered] [codex-1 delivered]" })
	calls := fake.Calls("input")
	if len(calls) != 2 || calls[0].BlockID != codex || calls[1].BlockID != codex ||
		!strings.Contains(string(calls[0].Payload), fmt.Sprintf("read --request %d", asked.Requests[1].ID)) ||
		string(calls[1].Payload) != `{"parts":[{"key":"enter"}]}` {
		t.Errorf("typed %+v", calls)
	}
	if strings.Contains(readLog(t, p), "why?") {
		t.Error("the question is in the log")
	}
}

func TestDaemonWithoutItsDatabase(t *testing.T) {
	p := isolate(t)
	uiMust(t, os.MkdirAll(p.State, 0o700))
	db, err := sql.Open("sqlite", p.Database())
	uiMust(t, err)
	_, err = db.Exec("PRAGMA user_version = 99")
	uiMust(t, err, db.Close())
	start(t, p, "1", false)
	c := hook(t, p.Socket(), "")
	wantRefused(t, "a newer schema", c.Call(testContext(t), wire.MethodTalkWho, nil, nil), "failed", "a newer raptorpack wrote this database")
	uiMust(t, c.Call(testContext(t), wire.MethodStatus, nil, nil))
	if !strings.Contains(readLog(t, p), "no conversation") {
		t.Error("nothing is logged")
	}
}
