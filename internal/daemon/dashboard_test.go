package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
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

// dashRex answers program_status with each pane's records, which rextest can't give
// the time of their report. A pane without records is gone.
type dashRex struct {
	mu      sync.Mutex
	records map[string]string // JSON, by block ID
	asked   map[string]int
}

func (r *dashRex) Call(context.Context, string, any, any) (uint64, error) {
	return 0, errors.New("not in this test")
}

func (r *dashRex) Block(_ context.Context, _, block, method string, _, out any) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked[block]++
	raw, found := r.records[block]
	if !found || method != "program_status" {
		return 0, &rex.Error{Code: rex.CodeNotFound, Message: "no such pane"}
	}
	return 0, json.Unmarshal([]byte(raw), out)
}

func (r *dashRex) Events() <-chan rex.Event { return nil }
func (r *dashRex) State() rex.State         { return rex.State{Connected: true} }

func (r *dashRex) times() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, times := range r.asked {
		n += times
	}
	return n
}

// dashTrial is the daemon's Dashboard reading with a fake Rex, fake adapters and a
// fake opener.
type dashTrial struct {
	*dashboards
	t       *testing.T
	folder  string
	snaps   string
	adapter *followAdapter
	rex     *dashRex

	mu       sync.Mutex
	open     bool
	startTab string
	failed   error
}

func newDashTrial(t *testing.T, panes ...wire.AgentPane) *dashTrial {
	t.Helper()
	m := followModel()
	api := &dashRex{records: map[string]string{}, asked: map[string]int{}}
	m.rex = api
	m.shown = wire.Status{Rex: wire.RexStatus{Connected: true, InstanceID: "i1"}, Agents: panes}
	conversation := newTalk(context.Background(), filepath.Join(t.TempDir(), "raptorpack.db"), m, nil, "")
	uiMust(t, conversation.broken)
	t.Cleanup(conversation.close)
	adapter := &followAdapter{sessions: map[int]agent.Session{}, errs: map[int]error{}, slow: map[int]bool{}}
	from := &sources{adapters: map[agent.Kind]agent.Adapter{
		agent.Claude: adapter, agent.Codex: adapter, agent.OpenCode: adapter, agent.Grok: adapter,
	}}
	snaps := t.TempDir()
	writer, err := snap.New(snaps, time.Now)
	uiMust(t, err)
	d := &dashTrial{t: t, folder: t.TempDir(), snaps: snaps, adapter: adapter, rex: api, open: true}
	d.dashboards = newDashboards(m, conversation, from, writer, config.Defaults, d.opened)
	return d
}

func (d *dashTrial) opened() (string, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.startTab, d.open, d.failed
}

func (d *dashTrial) set(open bool, startTab string, failed error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.open, d.startTab, d.failed = open, startTab, failed
}

func (d *dashTrial) agents(panes ...wire.AgentPane) {
	d.model.mu.Lock()
	defer d.model.mu.Unlock()
	d.model.shown.Agents = panes
}

// file is snap/dashboard.json, if it is there.
func (d *dashTrial) file() (snap.Envelope, dashboard.Snapshot, bool) {
	return readDashboard(d.t, d.snaps)
}

func readDashboard(t *testing.T, snaps string) (snap.Envelope, dashboard.Snapshot, bool) {
	t.Helper()
	var e snap.Envelope
	var data dashboard.Snapshot
	raw, err := os.ReadFile(filepath.Join(snaps, dashboardName+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return e, data, false
	}
	uiMust(t, err, json.Unmarshal(raw, &e), json.Unmarshal(e.Data, &data))
	return e, data, true
}

func (d *dashTrial) last() dashboard.Snapshot {
	d.t.Helper()
	_, data, ok := d.file()
	if !ok {
		d.t.Fatal("no snapshot")
	}
	return data
}

func (d *dashTrial) seq() int64 {
	d.t.Helper()
	e, _, _ := d.file()
	return e.Seq
}

func (d *dashTrial) sessionsAsked() int {
	n := 0
	d.adapter.set(func() { n = d.adapter.asked })
	return n
}

func (d *dashTrial) status(block, records string) {
	d.rex.mu.Lock()
	defer d.rex.mu.Unlock()
	d.rex.records[block] = `{"records":[` + records + `]}`
}

func (d *dashTrial) write(name string, lines ...string) string {
	d.t.Helper()
	path := filepath.Join(d.folder, name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	uiMust(d.t, err)
	_, err = file.WriteString(strings.Join(lines, "\n") + "\n")
	uiMust(d.t, err, file.Close())
	return path
}

// logged gives the trial's log, from now on.
func (d *dashTrial) logged() *syncBuffer {
	log := &syncBuffer{}
	d.model.log = slog.New(slog.NewTextHandler(log, nil))
	return log
}

func dashPane(kind agent.Kind, block string, pid int, tab string) wire.AgentPane {
	return wire.AgentPane{
		SessionID: "s1", Session: "work", TabID: tab, Tab: tab, BlockID: block,
		Agent: string(kind), PID: pid, Started: 1, Folder: "/src/pane", State: rex.PaneUnknown,
	}
}

func dashStamp(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }

func claudePrompt(text string, ago time.Duration) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":%q}}`, dashStamp(ago), text)
}

func claudeTurnEnd(ago time.Duration) string {
	return fmt.Sprintf(`{"type":"system","subtype":"turn_duration","durationMs":1000,"timestamp":%q}`, dashStamp(ago))
}

func (d *dashTrial) find(block string) dashboard.Agent {
	d.t.Helper()
	for _, a := range d.last().Agents {
		if a.BlockID == block {
			return a
		}
	}
	d.t.Fatalf("no agent in %s", block)
	return dashboard.Agent{}
}

func runTexts(a dashboard.Agent) string {
	var texts []string
	for _, r := range a.Runs {
		texts = append(texts, r.Text)
	}
	return strings.Join(texts, ", ")
}

func TestDashboardAgents(t *testing.T) {
	isolate(t)
	ctx := testContext(t)
	claude, codex := dashPane(agent.Claude, "a", 1, "t1"), dashPane(agent.Codex, "c", 3, "t1")
	side := dashPane(agent.Claude, "side", 2, "t1")
	side.Label = "Sidecar: app"
	crabs := dashPane(agent.Claude, "crabs", 9, "t1")
	crabs.Label = "Crabs"
	ours := dashPane(agent.Claude, "dash", 10, "t1")
	ours.Label = dashboardLabel
	closed := dashPane(agent.Claude, "closed", 4, "t1")
	oc, cur := dashPane(agent.OpenCode, "o", 5, "t2"), dashPane(agent.Grok, "u", 6, "t2")
	run := dashPane(agent.Claude, "h", 7, "t1")
	run.Label = "Hub: claude · Review the plan"
	d := newDashTrial(t, claude, side, crabs, ours, codex, closed, oc, cur, run)

	d.status("a", fmt.Sprintf(`{"state":"working","msg":"Reading","updated_at":%q}`, dashStamp(5*time.Minute)))
	d.status("side", `{"state":"working"}`)
	d.status("crabs", `{"state":"working"}`)
	d.status("dash", `{"state":"working"}`)
	d.status("c", `{"state":"working","msg":"Root"},{"id":"a","state":"blocked","kind":"permission","msg":"Allow?"}`)
	d.status("o", "")
	d.status("u", `{"state":"idle"}`)
	d.status("h", `{"state":"working","msg":"Child of nothing","id":"x"}`)
	used := 40.0
	claudeLog := d.write("claude.jsonl",
		claudePrompt("Old work", 2*time.Hour), claudeTurnEnd(2*time.Hour-time.Minute),
		claudePrompt("Recent work", 10*time.Minute), claudeTurnEnd(9*time.Minute))
	ocLog := d.write("opencode.jsonl", fmt.Sprintf(
		`{"type":"user","seq":1,"id":"m1","data":{"text":"Fix the parser","time":{"created":%d}},"parts":[]}`,
		time.Now().Add(-2*time.Minute).UnixMilli()))
	curLog := d.write("grok.jsonl", fmt.Sprintf(`{"rexAt":%d,"role":"user","content":"Write the docs"}`, time.Now().Add(-20*time.Minute).Unix()))
	d.adapter.set(func() {
		d.adapter.sessions[1] = agent.Session{Title: "full", Model: "claude-opus-5-5", Used: &used, Folder: "/src/app", Transcript: claudeLog}
		d.adapter.sessions[5] = agent.Session{Title: "parser", State: agent.Working, Transcript: ocLog}
		d.adapter.sessions[6] = agent.Session{State: agent.Idle, Transcript: curLog}
	})

	seen := threads.Seen{Connected: true, Instance: "i1", Tabs: []threads.SeenTab{{
		ID: "t1", Label: "api", SessionID: "s1", Session: "work",
		Panes: []threads.SeenPane{{ID: "a", Agent: "claude", PID: 1, Started: 1}, {ID: "c", Agent: "codex", PID: 3, Started: 1}},
	}}}
	uiMust(t, d.talk.threads.Sync(ctx, seen, time.Now()))
	tab, err := d.talk.threads.TabOf(ctx, "t1")
	uiMust(t, err)
	runs := hub.NewRuns(d.talk.store, d.folder)
	review := hub.Run{ID: "claude-review", Tab: tab.ID, Agent: agent.Claude, Mode: hub.Oneshot, Task: "Review the plan in full at https://bot:" + strings.Repeat("s", 300) + "@git.example", Instance: "i1", Started: time.Now().Unix()}
	uiMust(t, runs.Add(ctx, review), runs.SetPane(ctx, review.ID, "h"))

	d.collect(ctx, "t1")
	e, got, _ := d.file()
	if e.Kind != dashboardKind || !got.RunsRead || got.StartTab != "t1" {
		t.Fatalf("got %s %+v", e.Kind, got)
	}
	var order []string
	for _, a := range got.Agents {
		order = append(order, a.BlockID+" "+a.State)
	}
	if got := strings.Join(order, ", "); got != "a working, c blocked, o working, u idle, h idle" {
		t.Errorf("got %s", got)
	}
	if d.rex.times() != 6 {
		t.Errorf("Rex was asked %d times, want once for each pane but ours", d.rex.times())
	}

	a := d.find("a")
	if a.Msg != "Reading" || a.Title != "full" || *a.Used != 40 || a.Folder != "/src/app" || a.Model != "Opus 5.5" || a.Name != "claude-1" || a.Chat != "api" {
		t.Errorf("Claude: %+v", a)
	}
	if got := runTexts(a); got != "Recent work" {
		t.Errorf("Claude's runs: %s, want only the one of the last hour", got)
	}
	if c := d.find("c"); c.Msg != "Allow?" || c.State != rex.PaneBlocked || c.Name != "codex-1" {
		t.Errorf("a blocked child raises the agent: %+v", c)
	}
	if h := d.find("h"); !h.Hub || !strings.HasPrefix(h.Task, "Review the plan in full at https://") || strings.Contains(h.Task, "sss") || h.Msg != "" || h.Name != "claude-3" {
		t.Errorf("a Hub run: %+v", h)
	}
	if o := d.find("o"); o.Title != "parser" || o.Chat != "" || runTexts(o) != "Fix the parser" || o.Runs[0].MS != nil {
		t.Errorf("OpenCode, working without a record: %+v", o)
	}
	if u := d.find("u"); u.Agent != agent.Grok || runTexts(u) != "Write the docs" || u.Folder != "/src/pane" {
		t.Errorf("Grok: %+v", u)
	}

	seq := d.seq()
	reader := d.readers[claudeLog]
	d.write("claude.jsonl", claudePrompt("Next work", time.Minute))
	d.adapter.set(func() { d.adapter.errs[1] = errors.New("locked") })
	d.collect(ctx, "t1")
	if got := d.seq(); got != seq+1 {
		t.Errorf("seq %d after one more look, want %d", got, seq+1)
	}
	if a := d.find("a"); runTexts(a) != "Recent work, Next work" || a.Title != "full" || d.readers[claudeLog] != reader {
		t.Errorf("read on, with the session from before a failure: %+v", a)
	}

	seq = d.seq()
	d.adapter.set(func() { delete(d.adapter.errs, 1); delete(d.adapter.sessions, 1) })
	d.collect(ctx, "t1")
	if got := d.seq(); got != seq || d.readers[claudeLog] != reader {
		t.Errorf("seq %d when the session isn't found for a moment, want %d and the same transcript", got, seq)
	}
	joined := dashPane(agent.Claude, "n", 8, "t1")
	d.status("n", `{"state":"idle"}`)
	joinedLog := d.write("joined.jsonl", claudePrompt("Joined", time.Minute))
	d.adapter.set(func() { d.adapter.sessions[8] = agent.Session{Transcript: joinedLog} })
	d.agents(claude, codex, joined)
	d.collect(ctx, "t1")
	if got := d.seq(); got != seq+2 {
		t.Errorf("seq %d, want %d: once before a new transcript is read, once after", got, seq+2)
	}
	if n, a := d.find("n"), d.find("a"); runTexts(n) != "Joined" || runTexts(a) != "Recent work, Next work" {
		t.Errorf("each with its own runs: %+v, %+v", n, a)
	}

	d.agents(codex)
	d.collect(ctx, "t1")
	if len(d.last().Agents) != 1 || len(d.readers) != 0 || len(d.sessions) != 1 {
		t.Errorf("agents that closed stay: %+v, %d transcripts", d.last().Agents, len(d.readers))
	}
}

func TestDashboardAsks(t *testing.T) {
	isolate(t)
	ctx := testContext(t)
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"), dashPane(agent.Claude, "b", 2, "t1"))
	d.status("a", `{"state":"done"}`)
	d.status("b", `{"state":"blocked"}`)
	question := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m1","stop_reason":"end_turn","content":[{"type":"text","text":"Commit it?"}]}}`, dashStamp(time.Minute))
	first := d.write("a.jsonl", claudePrompt("Fix it", 2*time.Minute), question)
	second := d.write("b.jsonl", claudePrompt("Fix it", 2*time.Minute), question)
	d.adapter.set(func() {
		d.adapter.sessions[1], d.adapter.sessions[2] = agent.Session{Transcript: first}, agent.Session{Transcript: second}
	})
	d.collect(ctx, "t1")
	if !d.find("a").Asks || d.find("b").Asks {
		t.Errorf("only the agent that isn't blocked asks: %+v", d.last().Agents)
	}
	d.write("a.jsonl", claudePrompt("Yes", 0))
	d.collect(ctx, "t1")
	if d.find("a").Asks {
		t.Error("it still asks in a new turn")
	}
}

func TestDashboardReports(t *testing.T) {
	isolate(t)
	ctx := testContext(t)
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"))
	path := d.write("a.jsonl", claudePrompt("Fix it", 2*time.Minute), followReply("STAGE planning: Set password=hunter22\nRESULT good: Set password=hunter22"))
	d.adapter.set(func() { d.adapter.sessions[1] = agent.Session{Transcript: path} })
	none := transcript.Report{}
	wants := func(state string, stage, result transcript.Report) {
		t.Helper()
		d.status("a", `{"state":"`+state+`"}`)
		d.collect(ctx, "t1")
		if got := d.find("a"); got.Stage != stage || got.Result != result {
			t.Errorf("%s: %+v", state, got)
		}
	}
	stage, result := transcript.Report{Kind: "planning", Text: "Set password=•••"}, transcript.Report{Kind: "good", Text: "Set password=•••"}
	wants("working", stage, none)
	wants("done", none, result)
	d.write("a.jsonl", claudePrompt("Go on", 0))
	wants("working", none, none)
}

// Both panels count the same open requests, and the agent's own state stays.
func TestDashboardAsked(t *testing.T) {
	isolate(t)
	ctx := testContext(t)
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"), dashPane(agent.Codex, "b", 2, "t1"))
	d.status("a", `{"state":"idle"}`)
	d.status("b", `{"state":"idle"}`)
	uiMust(t, d.talk.threads.Sync(ctx, threads.Seen{Connected: true, Instance: "i1", Tabs: []threads.SeenTab{{
		ID: "t1", Label: "api", SessionID: "s1", Session: "work",
		Panes: []threads.SeenPane{{ID: "a", Agent: "claude", PID: 1, Started: 1}, {ID: "b", Agent: "codex", PID: 2, Started: 1}},
	}}}, time.Now()))
	tab, err := d.talk.threads.TabOf(ctx, "t1")
	uiMust(t, err)
	d.talk.answerFile = func(run string) string { return filepath.Join(d.folder, run) }
	user := threads.Caller{Author: threads.User, Tab: tab.ID}
	wants := func(what string, a, b int) {
		t.Helper()
		d.collect(ctx, "t1")
		sidecar, err := d.talk.inTab(ctx, "t1", nil)
		uiMust(t, err)
		for block, want := range map[string]int{"a": a, "b": b} {
			if got := d.find(block); got.Asked != want || got.State != rex.PaneIdle || sidecar.asked[block] != want {
				t.Errorf("%s: %+v, and %d in the sidecar, want %d", what, got, sidecar.asked[block], want)
			}
		}
	}
	wants("nothing asked", 0, 0)
	first, err := d.talk.threads.Ask(ctx, user, 0, []string{"claude-1", "codex-1"}, "why?", time.Now())
	uiMust(t, err)
	_, err = d.talk.threads.Ask(ctx, user, 0, []string{"claude-1"}, "when?", time.Now())
	uiMust(t, err)
	wants("asked", 2, 1)
	_, err = d.talk.threads.Hold(ctx, user, first.Requests[0].ID, "may I", time.Now())
	uiMust(t, err)
	_, err = d.talk.threads.Answer(ctx, user, first.Requests[1].ID, "so", time.Now())
	uiMust(t, err)
	wants("one held and one answered", 2, 0)
}

func TestDashboardHeldQuestion(t *testing.T) {
	isolate(t)
	synctest.Test(t, func(t *testing.T) {
		a, b := dashPane(agent.Claude, "a", os.Getpid(), "t1"), dashPane(agent.Claude, "b", 2, "t1")
		d := newDashTrial(t, a, b)
		d.status("a", `{"state":"blocked"}`)
		d.status("b", `{"state":"idle"}`)
		d.asks, d.every = newQuestions(nil, nil), time.Hour
		go d.run(t.Context())
		go d.asks.watch(t.Context(), func() { wake(d.woken) })
		synctest.Wait()
		if got := d.find("a").Ask; got != nil {
			t.Errorf("without a hook: %+v", got)
		}
		question := wire.HookQuestion{ID: "q", Questions: []wire.Question{{Text: "Is TOKEN=abc\nright?"}, {Text: "When?"}}}
		go func() { _, _ = d.asks.hold(t.Context(), processIn(a), question, time.Now().Unix()) }()
		synctest.Wait()
		want := sessiontab.Ask{ID: "q", Text: "Is TOKEN=••• right?", Count: 2}
		if got := d.find("a").Ask; got == nil || *got != want {
			t.Errorf("held: %+v, want %+v", got, want)
		}
		if got := d.find("b").Ask; got != nil {
			t.Errorf("the other agent: %+v", got)
		}
		d.asks.toolRan(processIn(a), askTool)
		synctest.Wait()
		if got := d.find("a").Ask; got != nil {
			t.Errorf("over: %+v", got)
		}
	})
}

func TestDashboardAutopilot(t *testing.T) {
	isolate(t)
	synctest.Test(t, func(t *testing.T) {
		a, b := dashPane(agent.Claude, "a", os.Getpid(), "t1"), dashPane(agent.Codex, "b", 2, "t1")
		d := newDashTrial(t, a, b)
		d.status("a", `{"state":"blocked"}`)
		d.status("b", `{"state":"idle"}`)
		path := d.write("a.jsonl", claudePrompt("paint it", 0), fmt.Sprintf(`{"timestamp":%q,%s}`, dashStamp(0), callOf("q", secretChoice)))
		d.adapter.set(func() { d.adapter.sessions[os.Getpid()] = agent.Session{ID: "s", Transcript: path} })
		d.asks, d.every = newPilotAsks(t, agentFiles{agent.Claude: d.adapter}, d.model.status), time.Hour
		go d.run(t.Context())
		go d.asks.run(t.Context())
		go d.asks.watch(t.Context(), func() { wake(d.woken) })
		synctest.Wait()
		if !d.find("a").Autopilot || d.find("b").Autopilot {
			t.Error("not only on for Claude")
		}
		go func() {
			_, _ = d.asks.hold(t.Context(), processIn(a), wire.HookQuestion{ID: "q", Questions: secretChoice}, time.Now().Unix())
		}()
		synctest.Wait()
		want := sessiontab.Ask{ID: "q", Text: "Is TOKEN=••• right?", Count: 2, Ends: time.Now().Unix() + 10, Answer: "TOKEN=••• Red"}
		if got := d.find("a").Ask; got == nil || *got != want {
			t.Errorf("a clock: %+v, want %+v", got, want)
		}
		uiMust(t, d.asks.switchAutopilot(processIn(a), new(false)))
		synctest.Wait()
		want.Ends, want.Answer = 0, ""
		if got := d.find("a"); got.Autopilot || got.Ask == nil || *got.Ask != want {
			t.Errorf("off: %t, %+v", got.Autopilot, got.Ask)
		}
	})
}

func TestDashboardWithoutRex(t *testing.T) {
	isolate(t)
	pane := dashPane(agent.Claude, "a", 1, "t1")
	pane.State = rex.PaneBlocked
	d := newDashTrial(t, pane)
	d.model.rex = nil
	d.collect(testContext(t), "")
	if a := d.last().Agents[0]; a.State != rex.PaneBlocked || a.Chat != "" {
		t.Errorf("the model's state stands in: %+v", a)
	}
}

func TestDashboardOnlyWhileOpen(t *testing.T) {
	isolate(t)
	synctest.Test(t, func(t *testing.T) {
		d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"))
		d.status("a", `{"state":"idle"}`)
		d.set(false, "", nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ended := make(chan struct{})
		go func() { d.run(ctx); close(ended) }()
		go d.writer.Run(ctx)
		defer func() { cancel(); <-ended }()

		followWait(time.Minute)
		if _, _, there := d.file(); there || d.sessionsAsked() != 0 || d.rex.times() != 0 {
			t.Fatal("read without a Dashboard")
		}
		d.set(true, "t9", nil)
		wake(d.woken) // as the opener does after an open
		synctest.Wait()
		e, data, there := d.file()
		if !there || e.Kind != dashboardKind || data.StartTab != "t9" || len(data.Agents) != 1 || d.sessionsAsked() != 1 {
			t.Fatalf("at once: %+v %+v, %d readings", e, data, d.sessionsAsked())
		}
		followWait(dashboardEvery)
		if d.sessionsAsked() != 2 || d.rex.times() != 2 || d.seq() != e.Seq {
			t.Errorf("after 3 seconds: %d readings, seq %d after %d", d.sessionsAsked(), d.seq(), e.Seq)
		}

		d.set(false, "", errNoRex)
		followWait(dashboardEvery)
		if _, _, there := d.file(); !there || d.sessionsAsked() != 2 {
			t.Errorf("when it can't be told: file there %v, %d readings", there, d.sessionsAsked())
		}

		d.set(false, "", nil)
		followWait(dashboardEvery)
		followWait(2 * time.Second) // with a heartbeat or two
		for _, name := range []string{dashboardName + ".json", dashboardName + ".seq"} {
			if _, err := os.Stat(filepath.Join(d.snaps, name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s after the last Dashboard closed: %v", name, err)
			}
		}
		followWait(time.Minute)
		if d.sessionsAsked() != 2 || d.rex.times() != 2 {
			t.Errorf("read after the Dashboard closed: %d readings", d.sessionsAsked())
		}
	})
}

func TestDashboardFailures(t *testing.T) {
	isolate(t)
	pane := dashPane(agent.Claude, "a", 1, "t1")
	pane.State = rex.PaneWorking
	other := dashPane(agent.Claude, "b", 2, "t1")
	d := newDashTrial(t, pane, other)
	log := d.logged()
	path := d.write("claude.jsonl", claudePrompt("Work", time.Minute))
	locked := d.write("locked.jsonl", claudePrompt("Locked", time.Minute))
	uiMust(t, os.Chmod(locked, 0))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })
	d.adapter.set(func() {
		d.adapter.sessions[1] = agent.Session{Title: "full", Transcript: path}
		d.adapter.sessions[2] = agent.Session{Transcript: locked}
	})
	d.rex.records["a"] = "not JSON" // an answer that fails, but not as a gone pane
	d.status("b", `{"state":"idle"}`)
	ctx := testContext(t)
	d.collect(ctx, "")
	if a := d.find("a"); a.State != rex.PaneWorking || runTexts(a) != "Work" {
		t.Errorf("the model's state stands in: %+v", a)
	}
	d.collect(ctx, "")
	if b := d.find("b"); d.last().RunsRead || b.Runs != nil {
		t.Errorf("a transcript that can't be read: %+v", d.last())
	}
	if n := strings.Count(log.String(), "can't read a transcript"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, log)
	}
	uiMust(t, os.Chmod(locked, 0o600))
	d.collect(ctx, "")
	if b := d.find("b"); !d.last().RunsRead || runTexts(b) != "Locked" {
		t.Errorf("once it can be read: %+v", d.last())
	}

	// Another agent in the same pane gets nothing of the one before.
	pane.PID = 9
	d.agents(pane)
	d.adapter.set(func() { d.adapter.errs[9] = errors.New("locked") })
	d.collect(ctx, "")
	if a := d.find("a"); a.Title != "" || a.Runs != nil {
		t.Errorf("a new agent with the old one's session: %+v", a)
	}

	seen := threads.Seen{Connected: true, Instance: "i1", Tabs: []threads.SeenTab{{
		ID: "t1", Label: "api", SessionID: "s1", Session: "work",
		Panes: []threads.SeenPane{{ID: "a", Agent: "claude", PID: 9, Started: 1}},
	}}}
	uiMust(t, d.talk.threads.Sync(ctx, seen, time.Now()))
	d.collect(ctx, "")
	if a := d.find("a"); a.Name != "claude-1" || a.Chat != "api" {
		t.Errorf("with its conversation: %+v", a)
	}
	d.talk.close()
	d.collect(ctx, "")
	d.collect(ctx, "")
	if a := d.find("a"); a.Name != "claude-1" || a.Chat != "" {
		t.Errorf("without its conversation: %+v", a)
	}
	if n := strings.Count(log.String(), "can't read the conversation"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, log)
	}
}

func TestDashboardUnknownFormat(t *testing.T) {
	isolate(t)
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"))
	log := d.logged()
	path := d.write("claude.jsonl", "not JSON", "nor this")
	d.adapter.set(func() { d.adapter.sessions[1] = agent.Session{Transcript: path} })
	d.status("a", `{"state":"idle"}`)
	ctx := testContext(t)
	d.collect(ctx, "")
	d.collect(ctx, "")
	if d.last().RunsRead {
		t.Errorf("a transcript without a line of JSON counts as read: %+v", d.last())
	}
	if n := strings.Count(log.String(), "can't read a transcript"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, log)
	}
}

func TestDashboardCancelled(t *testing.T) {
	isolate(t)
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"))
	d.status("a", `{"state":"idle"}`)
	path := d.write("claude.jsonl", claudePrompt("Work", time.Minute))
	d.adapter.set(func() { d.adapter.sessions[1] = agent.Session{Transcript: path} })
	d.collect(testContext(t), "")
	seq := d.seq()
	ctx, cancel := context.WithCancel(testContext(t))
	cancel()
	d.collect(ctx, "")
	if got := d.last(); d.seq() != seq || !got.RunsRead || runTexts(d.find("a")) != "Work" {
		t.Errorf("a reading that was cut off replaced the last one: %+v", got)
	}
}

func codexTokens(input, window int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d},"model_context_window":%d}}}`,
		dashStamp(time.Minute), input, window)
}

func TestDashboardContextFromTranscript(t *testing.T) {
	isolate(t)
	d := newDashTrial(t, dashPane(agent.Codex, "a", 1, "t1"), dashPane(agent.Codex, "b", 2, "t1"),
		dashPane(agent.Codex, "c", 3, "t1"), dashPane(agent.Codex, "d", 4, "t1"))
	used := 40.0
	recorded, bare := d.write("a.jsonl", codexTokens(25000, 100000)), d.write("b.jsonl", codexTokens(25000, 0))
	d.adapter.set(func() {
		d.adapter.sessions[1] = agent.Session{Transcript: recorded}
		d.adapter.sessions[2] = agent.Session{Transcript: bare, Status: transcript.Status{Window: 50000}}
		d.adapter.sessions[3] = agent.Session{Transcript: recorded, Used: &used}
		d.adapter.sessions[4] = agent.Session{Transcript: bare}
	})
	for _, block := range []string{"a", "b", "c", "d"} {
		d.status(block, `{"state":"idle"}`)
	}
	d.collect(testContext(t), "")
	for _, c := range []struct {
		block string
		want  float64
	}{{"a", 25}, {"b", 50}, {"c", 40}} {
		if got := d.find(c.block).Used; got == nil || *got != c.want {
			t.Errorf("%s: used %v, want %v", c.block, got, c.want)
		}
	}
	if got := d.find("d").Used; got != nil {
		t.Errorf("without a window: used %v, want none", *got)
	}
}

func TestDashboardTranscriptGone(t *testing.T) {
	isolate(t)
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"), dashPane(agent.Claude, "b", 2, "t1"))
	log := d.logged()
	path := d.write("claude.jsonl", claudePrompt("Work", time.Minute))
	d.adapter.set(func() {
		d.adapter.sessions[1] = agent.Session{Transcript: path}
		d.adapter.sessions[2] = agent.Session{Transcript: filepath.Join(d.folder, "not-yet.jsonl")}
	})
	d.status("a", `{"state":"idle"}`)
	d.status("b", `{"state":"idle"}`)
	ctx := testContext(t)
	d.collect(ctx, "")
	if !d.last().RunsRead {
		t.Errorf("a transcript that isn't there yet has no runs: %+v", d.last())
	}
	uiMust(t, os.Remove(path))
	d.collect(ctx, "")
	d.collect(ctx, "")
	if a := d.find("a"); d.last().RunsRead || runTexts(a) != "Work" {
		t.Errorf("a transcript that is gone keeps its runs and isn't read: %+v", d.last())
	}
	if n := strings.Count(log.String(), "can't read a transcript"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, log)
	}
}

// readingTrial is the reading of an openDashTrial's Rex, run by a dashOpener of its own.
type readingTrial struct {
	*openDashTrial
	opener  *dashOpener
	current *settings
	feed    *snapfeed
	snaps   string
}

func newReadingTrial(t *testing.T, every time.Duration) *readingTrial {
	t.Helper()
	d := &readingTrial{openDashTrial: newOpenDash(t), snaps: t.TempDir()}
	d.current = &settings{path: d.p.Settings(), log: d.h.log, level: &slog.LevelVar{}}
	d.current.load()
	d.opener = newDashOpener(d.h, d.current)
	writer, err := snap.New(d.snaps, time.Now)
	uiMust(t, err)
	reading := newDashboards(d.h.model, d.talk, &sources{adapters: map[agent.Kind]agent.Adapter{}}, writer, d.current.cached, d.opener.opened)
	reading.every = every
	d.feed = &snapfeed{dashboard: reading.woken}
	d.opener.woken = reading.woken
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { reading.run(ctx) })
	t.Cleanup(func() { cancel(); running.Wait() })
	return d
}

func (d *readingTrial) written() (dashboard.Snapshot, bool) {
	_, data, there := readDashboard(d.t, d.snaps)
	return data, there
}

// The opener wakes the reading, which follows it without waiting for its period.
func TestDashboardReadingFollowsTheOpener(t *testing.T) {
	d := newReadingTrial(t, time.Hour)
	if _, there := d.written(); there {
		t.Fatal("written without a Dashboard")
	}
	ctx := testContext(t)
	asked := len(d.rex.Calls("session.list", "session.view"))
	if _, open, err := d.opener.opened(); open || err != nil || len(d.rex.Calls("session.list", "session.view")) != asked {
		t.Errorf("without a Dashboard: open %v, %v, or Rex was asked", open, err)
	}
	uiMust(t, d.opener.open(ctx, wire.DashboardOpen{For: d.claude.block}))
	var data dashboard.Snapshot
	eventually(t, "the snapshot", func() bool {
		var there bool
		data, there = d.written()
		return there
	})
	if data.StartTab != d.tab {
		t.Errorf("start_tab %q, want %q", data.StartTab, d.tab)
	}
	uiMust(t, d.opener.closeOne(ctx, d.one(), false))
	eventually(t, "the snapshot removed", func() bool {
		_, there := d.written()
		return !there
	})
}

// Changed settings are sent at once, not after the reading's period.
func TestDashboardSettings(t *testing.T) {
	d := newReadingTrial(t, time.Hour)
	uiMust(t, d.opener.open(testContext(t), wire.DashboardOpen{For: d.claude.block}))
	shows := func(open string) func() bool {
		return func() bool {
			data, _ := d.written()
			for _, item := range data.Settings {
				if item.Key == "dashboard.open" {
					return item.Value == open
				}
			}
			return false
		}
	}
	eventually(t, "the settings", shows("float"))
	if data, _ := d.written(); len(data.Settings) != len(config.Items(config.Defaults())) {
		t.Errorf("not all settings: %+v", data.Settings)
	}
	uiMust(t, config.Set(d.p.Settings(), "dashboard.open", "tab"))
	d.current.load()
	d.feed.refresh()
	eventually(t, "the changed setting", shows("tab"))
}

// A Dashboard that Rex brought back gets its data with nobody opening it.
func TestDashboardRestoredGetsData(t *testing.T) {
	d := newReadingTrial(t, 20*time.Millisecond)
	restored := d.rex.AddFloat(d.tab)
	d.rex.LabelPane(restored, dashboardLabel)
	d.rex.FlavorPane(restored, dashboardFlavor)
	var data dashboard.Snapshot
	eventually(t, "the snapshot", func() bool {
		var there bool
		data, there = d.written()
		return there
	})
	if got := d.one(); got != restored || data.StartTab != "" {
		t.Errorf("adopted %s, want %s; start_tab %q", got, restored, data.StartTab)
	}
}

func TestDashboardChats(t *testing.T) {
	isolate(t)
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"), dashPane(agent.Codex, "b", 2, "t2"), dashPane(agent.Codex, "c", 3, "t3"))
	for _, block := range []string{"a", "b", "c"} {
		d.status(block, `{"state":"idle"}`)
	}
	ctx := testContext(t)
	seen := threads.Seen{Connected: true, Instance: "i1", Tabs: []threads.SeenTab{
		{ID: "t1", Label: "api", Panes: []threads.SeenPane{{ID: "a", Agent: "claude", PID: 1, Started: 1}}},
		{ID: "t2", Label: "web", Panes: []threads.SeenPane{{ID: "b", Agent: "codex", PID: 2, Started: 1}}},
	}}
	uiMust(t, d.talk.threads.Sync(ctx, seen, time.Now()))
	tab, err := d.talk.threads.TabOf(ctx, "t1")
	uiMust(t, err)
	user := threads.Caller{Author: threads.User, Tab: tab.ID}
	thread := int64(0)
	for i := range 32 {
		posted, err := d.talk.threads.Say(ctx, user, thread, fmt.Sprintf("post %d %s", i+1, strings.Repeat("word ", 80)), time.Now())
		uiMust(t, err)
		thread = posted.Thread
	}

	d.collect(ctx, "")
	chats := d.last().Chats
	chat := chats["t1"]
	if len(chat.Chat) != 30 || chat.Earlier != 2 {
		t.Fatalf("%d lines and %d earlier, want the newest 30 and 2", len(chat.Chat), chat.Earlier)
	}
	last := chat.Chat[29]
	if last.From != "you" || !strings.HasPrefix(last.Text, "post 32 word") || len(strings.TrimSuffix(last.Text, "…")) != 300 {
		t.Errorf("the last line: %+v", last)
	}
	if want := "post 32 " + strings.TrimSpace(strings.Repeat("word ", 80)); last.Full != want {
		t.Errorf("its whole text: %q, want %q", last.Full, want)
	}
	if web, known := chats["t2"]; !known || web.Chat != nil {
		t.Errorf("a tab without posts: %+v, known %v", web, known)
	}
	if _, known := chats["t3"]; known {
		t.Error("a chat of a tab that the conversation doesn't know")
	}
}

func TestDashboardSizeCut(t *testing.T) {
	isolate(t)
	d := newDashTrial(t)
	log := d.logged()
	large := strings.Repeat("x", dashboardLimit)
	write := func(run, chat string) dashboard.Snapshot {
		d.dashboards.write(dashboard.Snapshot{
			Agents: []dashboard.Agent{{BlockID: "a", Runs: []dashboard.Run{{At: 1, Text: run}}}},
			Chats:  map[string]sessiontab.Talk{"t1": {Chat: []sessiontab.ChatLine{{Text: chat}}}},
		})
		return d.last()
	}
	if got := write("run", "chat"); got.RunsCut || got.Agents[0].Runs == nil || got.Chats == nil {
		t.Errorf("one that fits: %+v", got)
	}
	for _, chat := range []string{"chat", "another"} {
		if got := write(large, chat); !got.RunsCut || got.Agents[0].Runs != nil || got.Chats["t1"].Chat[0].Text != chat {
			t.Errorf("too large with its runs: cut %v, %d chats", got.RunsCut, len(got.Chats))
		}
	}
	if n := strings.Count(log.String(), "too large"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, log)
	}
	if got := write("run", large); !got.RunsCut || got.Agents[0].Runs != nil || got.Chats != nil || len(got.Agents) != 1 {
		t.Errorf("too large without its runs: cut %v, %d chats", got.RunsCut, len(got.Chats))
	}
}

func TestDashboardSizeWithoutFull(t *testing.T) {
	isolate(t)
	d := newDashTrial(t)
	log := d.logged()
	chats := map[string]sessiontab.Talk{"t1": {Chat: []sessiontab.ChatLine{{Text: "chat…", Full: "small"}}}}
	write := func(run string) dashboard.Snapshot {
		d.dashboards.write(dashboard.Snapshot{
			Agents: []dashboard.Agent{{BlockID: "a", Runs: []dashboard.Run{{At: 1, Text: run}}}},
			Chats:  chats,
		})
		return d.last()
	}
	if got := write("run"); got.Chats["t1"].Chat[0].Full != "small" {
		t.Errorf("one that fits: %+v", got)
	}
	large := strings.Repeat("x", dashboardLimit)
	chats["t1"].Chat[0].Full = large
	got := write("run")
	if line := got.Chats["t1"].Chat[0]; line.Full != "" || line.Text != "chat…" || got.RunsCut || got.Agents[0].Runs == nil {
		t.Errorf("too large with whole posts: cut %v, %d bytes of the post", got.RunsCut, len(line.Full))
	}
	if chats["t1"].Chat[0].Full != large {
		t.Error("the caller's chats were changed")
	}
	if !strings.Contains(log.String(), `left_out="whole posts"`) {
		t.Errorf("the log doesn't say what was left out:\n%s", log)
	}
	if got := write(large); !got.RunsCut || got.Chats["t1"].Chat[0].Text != "chat…" || got.Chats["t1"].Chat[0].Full != "" {
		t.Errorf("too large with its runs too: cut %v, %d chats", got.RunsCut, len(got.Chats))
	}
}
