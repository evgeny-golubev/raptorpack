package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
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
	asking  func() // before each answer
}

func (r *dashRex) Call(context.Context, string, any, any) (uint64, error) {
	return 0, errors.New("not in this test")
}

func (r *dashRex) Block(_ context.Context, _, block, method string, _, out any) (uint64, error) {
	if r.asking != nil {
		r.asking()
	}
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

// dashTrial is the daemon's Dashboard data with a fake Rex and fake adapters.
type dashTrial struct {
	*dashboards
	t       *testing.T
	folder  string
	adapter *followAdapter
	rex     *dashRex

	mu  sync.Mutex
	got []dashboard.Snapshot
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
		agent.Claude: adapter, agent.Codex: adapter, agent.OpenCode: adapter, agent.Cursor: adapter,
	}}
	return &dashTrial{dashboards: newDashboards(m, conversation, from), t: t, folder: t.TempDir(), adapter: adapter, rex: api}
}

func (d *dashTrial) agents(panes ...wire.AgentPane) {
	d.model.mu.Lock()
	defer d.model.mu.Unlock()
	d.model.shown.Agents = panes
}

// follow is a Dashboard that keeps what it gets.
func (d *dashTrial) follow() *client {
	c := &client{}
	d.join(c, func(event string, data json.RawMessage) {
		var s dashboard.Snapshot
		if err := json.Unmarshal(data, &s); err != nil || event != wire.EventDashboardSnapshot {
			d.t.Errorf("got %s: %v", event, err)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.got = append(d.got, s)
	})
	return c
}

func (d *dashTrial) snapshots() []dashboard.Snapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]dashboard.Snapshot(nil), d.got...)
}

func (d *dashTrial) last() dashboard.Snapshot {
	all := d.snapshots()
	if len(all) == 0 {
		d.t.Fatal("no snapshot")
	}
	return all[len(all)-1]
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
	closed := dashPane(agent.Claude, "closed", 4, "t1")
	oc, cur := dashPane(agent.OpenCode, "o", 5, "t2"), dashPane(agent.Cursor, "u", 6, "t2")
	run := dashPane(agent.Claude, "h", 7, "t1")
	run.Label = "Hub: claude · Review the plan"
	d := newDashTrial(t, claude, side, codex, closed, oc, cur, run)

	d.status("a", fmt.Sprintf(`{"state":"working","msg":"Reading","updated_at":%q}`, dashStamp(5*time.Minute)))
	d.status("side", `{"state":"working"}`)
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
	curLog := d.write("cursor.jsonl", fmt.Sprintf(`{"rexAt":%d,"role":"user","content":"Write the docs"}`, time.Now().Add(-20*time.Minute).Unix()))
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

	d.follow()
	d.collect(ctx)
	all := d.snapshots()
	if len(all) != 2 || all[0].RunsRead || !all[1].RunsRead || len(all[0].Agents[0].Runs) != 0 {
		t.Fatalf("got %d snapshots, want one before and one after the transcripts were read: %+v", len(all), all)
	}
	var order []string
	for _, a := range d.last().Agents {
		order = append(order, a.BlockID+" "+a.State)
	}
	if got := strings.Join(order, ", "); got != "c blocked, a working, o working, u idle, h idle" {
		t.Errorf("got %s", got)
	}
	if d.rex.times() != 6 {
		t.Errorf("Rex was asked %d times, want once for each pane but the sidecar's", d.rex.times())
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
	if u := d.find("u"); u.Agent != agent.Cursor || runTexts(u) != "Write the docs" || u.Folder != "/src/pane" {
		t.Errorf("Cursor: %+v", u)
	}

	reader := d.readers[claudeLog]
	d.write("claude.jsonl", claudePrompt("Next work", time.Minute))
	d.adapter.set(func() { d.adapter.errs[1] = errors.New("locked") })
	d.collect(ctx)
	if n := len(d.snapshots()); n != 3 {
		t.Errorf("%d snapshots after one more look, want 3", n)
	}
	if a := d.find("a"); runTexts(a) != "Recent work, Next work" || a.Title != "full" || d.readers[claudeLog] != reader {
		t.Errorf("read on, with the session from before a failure: %+v", a)
	}

	d.adapter.set(func() { delete(d.adapter.errs, 1); delete(d.adapter.sessions, 1) })
	d.collect(ctx)
	if n := len(d.snapshots()); n != 3 || d.readers[claudeLog] != reader {
		t.Errorf("%d snapshots when the session isn't found for a moment, want 3 and the same transcript", n)
	}
	joined := dashPane(agent.Claude, "n", 8, "t1")
	d.status("n", `{"state":"idle"}`)
	joinedLog := d.write("joined.jsonl", claudePrompt("Joined", time.Minute))
	d.adapter.set(func() { d.adapter.sessions[8] = agent.Session{Transcript: joinedLog} })
	d.agents(claude, codex, joined)
	d.collect(ctx)
	if all := d.snapshots()[3:]; len(all) != 2 || all[0].RunsRead || runTexts(all[0].Agents[1]) != "Recent work, Next work" {
		t.Errorf("before a new transcript is read, the others keep their runs: %+v", all)
	}
	if n := d.find("n"); runTexts(n) != "Joined" {
		t.Errorf("then it has its own: %+v", n)
	}

	d.agents(codex)
	d.collect(ctx)
	if len(d.last().Agents) != 1 || len(d.readers) != 0 || len(d.sessions) != 1 {
		t.Errorf("agents that closed stay: %+v, %d transcripts", d.last().Agents, len(d.readers))
	}
}

func TestDashboardWithoutRex(t *testing.T) {
	isolate(t)
	pane := dashPane(agent.Claude, "a", 1, "t1")
	pane.State = rex.PaneBlocked
	d := newDashTrial(t, pane)
	d.model.rex = nil
	d.follow()
	d.collect(testContext(t))
	if a := d.last().Agents[0]; a.State != rex.PaneBlocked || a.Chat != "" {
		t.Errorf("the model's state stands in: %+v", a)
	}
}

func TestDashboardOnlyWhileOpen(t *testing.T) {
	isolate(t)
	synctest.Test(t, func(t *testing.T) {
		d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"))
		d.status("a", `{"state":"idle"}`)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ended := make(chan struct{})
		go func() { d.run(ctx); close(ended) }()
		defer func() { cancel(); <-ended }()

		followWait(time.Minute)
		if d.sessionsAsked() != 0 || d.rex.times() != 0 {
			t.Fatal("read without a Dashboard")
		}
		first := d.follow()
		synctest.Wait()
		if len(d.snapshots()) != 1 || d.sessionsAsked() != 1 {
			t.Fatalf("at the start: %d snapshots, %d readings", len(d.snapshots()), d.sessionsAsked())
		}
		followWait(dashboardEvery)
		if d.sessionsAsked() != 2 || d.rex.times() != 2 {
			t.Errorf("after 3 seconds: %d readings", d.sessionsAsked())
		}
		second := d.follow()
		synctest.Wait()
		// The same snapshot again, which both Dashboards keep here.
		if len(d.snapshots()) != 3 || d.sessionsAsked() != 3 {
			t.Errorf("a second Dashboard gets one at once: %d snapshots", len(d.snapshots()))
		}
		d.leave(first)
		d.leave(second)
		followWait(time.Minute)
		if d.sessionsAsked() != 3 || d.rex.times() != 3 {
			t.Errorf("read after the Dashboards closed: %d readings", d.sessionsAsked())
		}
	})
}

func TestDashboardFollow(t *testing.T) {
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"))
	d.status("a", `{"state":"idle"}`)
	_, socket := serve(t, io.Discard, d.handle)
	ctx, cancel := context.WithCancel(testContext(t))
	ended := make(chan struct{})
	go func() { d.run(ctx); close(ended) }()
	defer func() { cancel(); <-ended }()

	c := dial(t, socket, "pane")
	uiMust(t, c.Call(testContext(t), wire.MethodDashboardFollow, nil, nil))
	uiMust(t, c.Call(testContext(t), wire.MethodDashboardFollow, nil, nil))
	select {
	case e := <-c.Events():
		var s dashboard.Snapshot
		if err := json.Unmarshal(e.Data, &s); err != nil || e.Name != wire.EventDashboardSnapshot || len(s.Agents) != 1 {
			t.Errorf("got %s %s: %v", e.Name, e.Data, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no snapshot")
	}
	if !d.open() {
		t.Error("not followed")
	}
	c.Close()
	eventually(t, "the Dashboard left", func() bool { return !d.open() })
}

// logged gives the trial's log, from now on.
func (d *dashTrial) logged() *syncBuffer {
	log := &syncBuffer{}
	d.model.log = slog.New(slog.NewTextHandler(log, nil))
	return log
}

func TestDashboardTooLarge(t *testing.T) {
	isolate(t)
	old := snapshotLimit
	t.Cleanup(func() { snapshotLimit = old })
	snapshotLimit = 1000
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"), dashPane(agent.Claude, "b", 2, "t1"))
	log := d.logged()
	var prompts []string
	for i := range 20 {
		prompts = append(prompts, claudePrompt(fmt.Sprintf("Prompt %d with a long text to fill the line", i), time.Minute))
	}
	path := d.write("claude.jsonl", prompts...)
	d.adapter.set(func() { d.adapter.sessions[1] = agent.Session{Transcript: path} })
	d.status("a", `{"state":"idle"}`)
	d.status("b", `{"state":"idle"}`)
	d.follow()
	ctx := testContext(t)
	d.collect(ctx)
	d.collect(ctx)
	if got := d.last(); len(got.Agents) != 2 || len(got.Agents[0].Runs)+len(got.Agents[1].Runs) != 0 || !got.RunsCut {
		t.Errorf("sent %+v, want both agents without runs", got)
	}
	if n := strings.Count(log.String(), "too large"); n != 1 {
		t.Errorf("logged %d times, want once while it stays the same:\n%s", n, log)
	}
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
	d.follow()
	ctx := testContext(t)
	d.collect(ctx)
	if a := d.find("a"); a.State != rex.PaneWorking || runTexts(a) != "Work" {
		t.Errorf("the model's state stands in: %+v", a)
	}
	d.collect(ctx)
	if b := d.find("b"); d.last().RunsRead || b.Runs != nil {
		t.Errorf("a transcript that can't be read: %+v", d.last())
	}
	if n := strings.Count(log.String(), "can't read a transcript"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, log)
	}
	uiMust(t, os.Chmod(locked, 0o600))
	d.collect(ctx)
	if b := d.find("b"); !d.last().RunsRead || runTexts(b) != "Locked" {
		t.Errorf("once it can be read: %+v", d.last())
	}
	d.agents(pane)

	// Another agent in the same pane gets nothing of the one before.
	pane.PID = 9
	d.agents(pane)
	d.adapter.set(func() { d.adapter.errs[9] = errors.New("locked") })
	d.collect(ctx)
	if a := d.find("a"); a.Title != "" || a.Runs != nil {
		t.Errorf("a new agent with the old one's session: %+v", a)
	}

	seen := threads.Seen{Connected: true, Instance: "i1", Tabs: []threads.SeenTab{{
		ID: "t1", Label: "api", SessionID: "s1", Session: "work",
		Panes: []threads.SeenPane{{ID: "a", Agent: "claude", PID: 9, Started: 1}},
	}}}
	uiMust(t, d.talk.threads.Sync(ctx, seen, time.Now()))
	d.collect(ctx)
	if a := d.find("a"); a.Name != "claude-1" || a.Chat != "api" {
		t.Errorf("with its conversation: %+v", a)
	}
	d.talk.close()
	d.collect(ctx)
	d.collect(ctx)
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
	d.follow()
	ctx := testContext(t)
	d.collect(ctx)
	d.collect(ctx)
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
	d.follow()
	ctx, cancel := context.WithCancel(testContext(t))
	cancel()
	d.collect(ctx)
	if got := d.last(); got.RunsRead || len(got.Agents) != 1 {
		t.Errorf("a reading that was cut off: %+v", got)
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
	d.follow()
	d.collect(testContext(t))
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
	d.follow()
	ctx := testContext(t)
	d.collect(ctx)
	if !d.last().RunsRead {
		t.Errorf("a transcript that isn't there yet has no runs: %+v", d.last())
	}
	uiMust(t, os.Remove(path))
	d.collect(ctx)
	d.collect(ctx)
	if a := d.find("a"); d.last().RunsRead || runTexts(a) != "Work" {
		t.Errorf("a transcript that is gone keeps its runs and isn't read: %+v", d.last())
	}
	if n := strings.Count(log.String(), "can't read a transcript"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, log)
	}
}

func TestDashboardLastOneLeaves(t *testing.T) {
	isolate(t)
	d := newDashTrial(t, dashPane(agent.Claude, "a", 1, "t1"), dashPane(agent.Claude, "b", 2, "t1"))
	first, second := d.write("a.jsonl", claudePrompt("Work", time.Minute)), d.write("b.jsonl", claudePrompt("More", time.Minute))
	d.adapter.set(func() {
		d.adapter.sessions[1] = agent.Session{Transcript: first}
		d.adapter.sessions[2] = agent.Session{Transcript: second}
	})
	d.status("a", `{"state":"idle"}`)
	d.status("b", `{"state":"idle"}`)
	c := d.follow()
	d.rex.asking = func() { d.leave(c) }
	d.collect(testContext(t))
	if len(d.readers) != 2 {
		t.Fatalf("%d transcripts, want both", len(d.readers))
	}
	for path, r := range d.readers {
		if r.State.Seq != 0 {
			t.Errorf("read %s after the last Dashboard closed", path)
		}
	}
}
