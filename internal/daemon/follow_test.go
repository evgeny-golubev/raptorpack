package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// followAdapter knows sessions by the agent's PID.
type followAdapter struct {
	mu        sync.Mutex
	sessions  map[int]agent.Session
	errs      map[int]error
	slow      map[int]bool // answer only at the time limit
	subagents []agent.Subagent
	failed    error // of Subagents
	asked     int
}

func (a *followAdapter) Session(ctx context.Context, p agent.Pane) (*agent.Session, error) {
	a.mu.Lock()
	a.asked++
	s, found := a.sessions[p.PID]
	err, slow := a.errs[p.PID], a.slow[p.PID]
	a.mu.Unlock()
	if slow {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err != nil || !found {
		return nil, err
	}
	return &s, nil
}

func (a *followAdapter) Subagents(context.Context, *agent.Session, map[string]bool) ([]agent.Subagent, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.subagents, a.failed
}

func (a *followAdapter) ResumeArgv(*agent.Session) []string { return nil }

func (a *followAdapter) set(change func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	change()
}

type followSent struct {
	sessiontab.Snapshot
	at time.Time
}

// followTrial is a follower of the pane "side" with everything around it faked.
// In a synctest bubble its time is fake too.
type followTrial struct {
	t       *testing.T
	folder  string
	adapter *followAdapter
	model   *model
	talk    *talk
	from    *sources
	config  func() config.Config // the daemon's settings
	asks    *questions
	stop    context.CancelFunc

	mu      sync.Mutex
	sent    []followSent
	psRuns  []time.Time
	running map[int]agent.Process
}

func followModel() *model {
	return newModel("1", slog.New(slog.NewTextHandler(io.Discard, nil)), func() {})
}

func newFollowTrial(t *testing.T, m *model) *followTrial {
	t.Helper()
	trial := &followTrial{
		t: t, folder: t.TempDir(), model: m, config: config.Defaults,
		adapter: &followAdapter{sessions: map[int]agent.Session{}, errs: map[int]error{}, slow: map[int]bool{}},
	}
	trial.talk = newTalk(context.Background(), filepath.Join(t.TempDir(), "raptorpack.db"), m, nil, "")
	uiMust(t, trial.talk.broken)
	trial.talk.answerFile = func(run string) string { return filepath.Join(trial.folder, run+".md") }
	t.Cleanup(trial.talk.close)
	trial.from = &sources{
		adapters: map[agent.Kind]agent.Adapter{agent.Claude: trial.adapter, agent.Codex: trial.adapter},
		git:      func(context.Context, string) (string, error) { return "", errors.New("no repository") },
		processes: func(context.Context, int) (map[int]agent.Process, error) {
			trial.mu.Lock()
			defer trial.mu.Unlock()
			trial.psRuns = append(trial.psRuns, time.Now())
			return maps.Clone(trial.running), nil
		},
	}
	return trial
}

// follow follows the window of the pane block, as the model knows it now.
func (f *followTrial) follow(block string) *follower {
	return f.followWindow(f.model.tab(block).id)
}

func (f *followTrial) followWindow(window string) *follower {
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	follower := newFollower(f.model, f.talk, f.from, window, f.config, func(data json.RawMessage) {
		sent := followSent{at: time.Now()}
		if err := json.Unmarshal(data, &sent.Snapshot); err != nil {
			f.t.Error(err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.sent = append(f.sent, sent)
	})
	f.stop = func() { cancel(); <-ended }
	follower.asks = f.asks
	go func() { follower.run(ctx); close(ended) }()
	f.t.Cleanup(f.stop)
	return follower
}

func (f *followTrial) all() []followSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]followSent(nil), f.sent...)
}

// last is the latest snapshot, or an empty one.
func (f *followTrial) last() followSent {
	if all := f.all(); len(all) > 0 {
		return all[len(all)-1]
	}
	return followSent{}
}

// expect checks what is shown by the selected pane and the last line of its log.
func (f *followTrial) expect(what, selected, log string) {
	f.t.Helper()
	got, text := f.last(), ""
	if n := len(got.Log); n > 0 {
		text = got.Log[n-1].Text
	}
	if got.Selected != selected || text != log {
		f.t.Errorf("%s: %q shows %q, want %q with %q", what, got.Selected, text, selected, log)
	}
}

func (f *followTrial) write(name string, lines ...string) string {
	f.t.Helper()
	path := filepath.Join(f.folder, name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		f.t.Fatal(err)
	}
	_, err = file.WriteString(strings.Join(lines, "\n") + "\n")
	if err = errors.Join(err, file.Close()); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// session gives the agent with this PID a session whose transcript has a prompt.
func (f *followTrial) session(pid int, prompt string) string {
	f.t.Helper()
	path := f.write(fmt.Sprintf("%d.jsonl", pid), followPrompt(prompt))
	f.adapter.set(func() { f.adapter.sessions[pid] = agent.Session{ID: prompt, Transcript: path, Folder: "/src/app"} })
	return path
}

func followStamp() string { return time.Now().UTC().Format(time.RFC3339) }

func followPrompt(text string) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":%q}}`, followStamp(), text)
}

func followReply(text string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m1","role":"assistant","model":"claude-test","stop_reason":"end_turn","content":[{"type":"text","text":%q}]}}`, followStamp(), text)
}

func followAgent(block string, pid int) wire.AgentPane {
	return wire.AgentPane{BlockID: block, Agent: "claude", PID: pid, Started: 1, Folder: "/src/app", State: rex.PaneUnknown}
}

// tab is what the model then knows of the tab "work".
func (f *followTrial) tab(active bool, focused string, agents ...wire.AgentPane) {
	f.model.setTabs(map[string]tab{"side": {id: "t", label: "work", active: active, focused: focused, agents: agents}})
}

// followWait lets time pass, in a bubble.
func followWait(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func inBubble(t *testing.T, test func(*testing.T, *followTrial)) {
	t.Helper()
	isolate(t)
	synctest.Test(t, func(t *testing.T) { test(t, newFollowTrial(t, followModel())) })
}

func TestFollowFocusAndPin(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "task a")
		f.session(2, "task b")
		a, b := followAgent("a", 1), followAgent("b", 2)
		diff := followAgent("diff", 3)
		diff.Label = "Diff: a.go"
		f.tab(true, "b", a, b, diff)
		follower := f.follow("side")
		followWait(time.Second)
		f.expect("at the start", "b", "› task b")
		if got := f.last(); len(got.Members) != 2 || got.Tab != "work" || got.Agent != agent.Claude {
			t.Errorf("got members %+v in tab %q of %q", got.Members, got.Tab, got.Agent)
		}

		f.tab(true, "a", a, b)
		followWait(sendEvery)
		f.expect("focus moved", "a", "› task a")
		f.tab(true, "shell", a, b)
		followWait(sendEvery)
		f.expect("focus on no agent", "a", "› task a")

		f.tab(true, "a", a, b)
		follower.pin("b")
		followWait(sendEvery)
		f.expect("pinned while another is focused", "b", "› task b")
		follower.pin("")
		followWait(sendEvery)
		f.expect("unpinned", "a", "› task a")

		follower.pin("b")
		followWait(sendEvery)
		f.tab(true, "a", a)
		followWait(sendEvery)
		f.expect("the pinned one left", "a", "› task a")
		f.tab(true, "a", a, b)
		followWait(sendEvery)
		f.expect("it came back", "a", "› task a")

		f.session(5, "task c")
		c := followAgent("c", 5)
		f.tab(true, "a", a, b, c)
		follower.pin("b")
		followWait(sendEvery)
		f.expect("pinned again", "b", "› task b")
		f.tab(true, "c", a, b, c)
		followWait(sendEvery)
		f.expect("the focus moved to a third pane", "c", "› task c")
		f.tab(true, "a", a, b, c)
		followWait(sendEvery)
		f.expect("the pin stays gone", "a", "› task a")

		follower.pin("b")
		followWait(sendEvery)
		f.tab(true, "b", a, b, c)
		followWait(sendEvery)
		f.expect("the focus moved to the pinned pane", "b", "› task b")
		f.tab(true, "a", a, b, c)
		followWait(sendEvery)
		f.expect("the pin ended with that move", "a", "› task a")

		follower.pin("b")
		followWait(sendEvery)
		f.tab(true, "shell")
		followWait(sendEvery)
		f.tab(true, "a", a, b, c)
		followWait(sendEvery)
		f.expect("the pin ended while the tab had no agents", "a", "› task a")

		follower.pin("nope")
		followWait(sendEvery)
		f.expect("a pin of a block not in the tab", "a", "› task a")
		follower.mu.Lock()
		pinned := follower.pinned
		follower.mu.Unlock()
		if pinned != "" {
			t.Errorf("the pin of a block not in the tab stays: %q", pinned)
		}

	})
}

func TestFollowReplacedAgent(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "old")
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(time.Second)
		f.expect("the first", "a", "› old")

		f.tab(true, "a")
		followWait(5 * time.Second)
		f.expect("it left, so the last one stays", "a", "› old")
		if n := len(f.last().Members); n != 0 {
			t.Errorf("%d members after the last one left", n)
		}

		f.tab(true, "a", followAgent("a", 2))
		followWait(2 * time.Second)
		f.expect("another without a session", "a", "")
		f.session(2, "new")
		followWait(3 * time.Second)
		f.expect("another with one", "a", "› new")

		f.tab(true, "a", followAgent("a", 5))
		followWait(2 * time.Second)
		f.expect("replaced between two looks", "a", "")

		f.session(3, "codex")
		next := followAgent("a", 3)
		next.Agent = "codex"
		f.tab(true, "a", next)
		followWait(time.Second)
		if got := f.last(); got.Agent != agent.Codex {
			t.Errorf("another kind: got %q", got.Agent)
		}
	})
}

func TestFollowHeldQuestion(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		texts := []wire.Question{{Text: "Is TOKEN=abc right?"}, {Text: "Which color?"}}
		f.asks = newQuestions(nil, nil)
		path := f.session(os.Getpid(), "paint it")
		f.write(filepath.Base(path), fmt.Sprintf(`{"timestamp":%q,%s}`, followStamp(), callOf("a", texts)))
		a, b := followAgent("a", os.Getpid()), followAgent("b", 2)
		f.tab(true, "a", a, b)
		follower := f.follow("side")
		go f.asks.watch(t.Context(), func() { wake(follower.woken) })
		// Not at a time when the follower looks anyway.
		followWait(5*time.Second + 300*time.Millisecond)
		wants := func(what string, ask *sessiontab.Ask, questions string) {
			t.Helper()
			if got := f.last(); !reflect.DeepEqual(got.Ask, ask) || strings.Join(got.Questions, "|") != questions {
				t.Errorf("%s: %+v and %q, want %+v and %q", what, got.Ask, got.Questions, ask, questions)
			}
		}
		const open = "Is TOKEN=••• right?|Which color?"
		wants("without a hook", nil, open)

		held := &sessiontab.Ask{ID: "q", Text: "Is TOKEN=••• right?", Count: 2}
		go func() {
			_, _ = f.asks.hold(t.Context(), processIn(a), wire.HookQuestion{ID: "q", Questions: texts}, time.Now().Unix())
		}()
		synctest.Wait()
		wants("held", held, "")
		f.tab(true, "b", a, b)
		followWait(sendEvery)
		wants("another agent", nil, "")
		f.tab(true, "a", a, b)
		followWait(time.Second + 300*time.Millisecond)
		wants("the first one again", held, "")
		f.asks.toolRan(processIn(a), askTool)
		synctest.Wait()
		wants("over, but not in the transcript yet", nil, open)
	})
}

func TestFollowAutopilot(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		a, b, codex := followAgent("a", os.Getpid()), followAgent("b", 2), followAgent("codex", 3)
		codex.Agent = "codex"
		f.asks = newPilotAsks(t, agentFiles{agent.Claude: f.adapter}, func() wire.Status {
			return wire.Status{Rex: wire.RexStatus{Connected: true, InstanceID: "i1"}, Agents: []wire.AgentPane{a, b, codex}}
		})
		path := f.session(os.Getpid(), "paint it")
		f.tab(true, "a", a, b, codex)
		follower := f.follow("side")
		go f.asks.watch(t.Context(), func() { wake(follower.woken) })
		go f.asks.run(t.Context())
		// Not at a time when the follower looks anyway.
		followWait(5*time.Second + 300*time.Millisecond)
		wants := func(what string, shown bool, members string) {
			t.Helper()
			synctest.Wait()
			got, on := f.last(), []string{}
			for _, m := range got.Members {
				if m.Autopilot {
					on = append(on, m.Block)
				}
			}
			if got.Autopilot != shown || strings.Join(on, " ") != members {
				t.Errorf("%s: %t for the shown one, and on for %q", what, got.Autopilot, on)
			}
		}
		wants("on for all", true, "a b")
		uiMust(t, f.asks.switchAutopilot(processIn(a), new(false)))
		wants("off for the shown one", false, "b")
		uiMust(t, f.asks.switchAutopilot(processIn(a), nil))
		followWait(sendEvery)
		wants("on again", true, "a b")

		f.write(filepath.Base(path), fmt.Sprintf(`{"timestamp":%q,%s}`, followStamp(), callOf("q", secretChoice)))
		followWait(time.Second + 300*time.Millisecond)
		go func() {
			_, _ = f.asks.hold(t.Context(), processIn(a), wire.HookQuestion{ID: "q", Questions: secretChoice}, time.Now().Unix())
		}()
		ends := time.Now().Add(10 * time.Second)
		followWait(sendEvery)
		held := sessiontab.Ask{ID: "q", Text: "Is TOKEN=••• right?", Count: 2, Ends: ends.Unix(), Answer: "TOKEN=••• Red"}
		if got := f.last().Ask; got == nil || *got != held {
			t.Errorf("a clock: %+v, want %+v", got, held)
		}
		sent := len(f.all())
		followWait(9 * time.Second)
		if n := len(f.all()) - sent; n != 0 {
			t.Errorf("%d snapshots while the clock ran", n)
		}
		followWait(time.Until(ends) + sendEvery)
		held.Ends, held.Answer = 0, ""
		if got := f.last().Ask; got == nil || *got != held {
			t.Errorf("its end: %+v, want %+v", got, held)
		}
		f.asks.confirm("q")
		followWait(sendEvery)
		got := f.last()
		var log []string
		for _, e := range got.Log[max(0, len(got.Log)-2):] {
			log = append(log, e.Text)
		}
		if want := []string{"autopilot answered: Is TOKEN=••• right? → TOKEN=•••", "autopilot answered: Which color? → Red"}; got.Ask != nil || !slices.Equal(log, want) {
			t.Errorf("answered: %+v, and LOG ends with %q", got.Ask, log)
		}
		f.tab(true, "b", a, b, codex)
		followWait(sendEvery)
		if got := f.last(); len(got.Log) != 0 || !got.Autopilot {
			t.Errorf("another agent: %t with LOG %+v", got.Autopilot, got.Log)
		}
	})
}

func TestFollowHiddenTab(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "one")
		a := followAgent("a", 1)
		f.tab(false, "a", a)
		f.follow("side")
		followWait(time.Minute)
		// One snapshot without members, so the sidecar's files exist.
		if all := f.all(); f.adapter.asked != 0 || len(all) != 1 || all[0].Tab != "work" || len(all[0].Members) != 0 {
			t.Fatalf("hidden from the start: %d readings, snapshots %+v", f.adapter.asked, all)
		}
		f.tab(true, "a", a)
		synctest.Wait()
		followWait(time.Second)
		f.expect("shown", "a", "› one")

		f.tab(false, "a", a)
		synctest.Wait()
		asked, sent := f.adapter.asked, len(f.all())
		f.write("1.jsonl", followPrompt("two"))
		a.State = rex.PaneWorking
		f.tab(false, "a", a)
		followWait(time.Minute)
		if f.adapter.asked != asked || len(f.all()) != sent {
			t.Errorf("hidden: %d more readings, %d more snapshots", f.adapter.asked-asked, len(f.all())-sent)
		}
		f.tab(true, "a", a)
		synctest.Wait()
		f.expect("shown again, at once", "a", "› two")
	})
}

func TestFollowGrowingTranscript(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "go")
		a := followAgent("a", 1)
		a.State = rex.PaneWorking
		f.tab(true, "a", a)
		f.follow("side")
		followWait(time.Second)
		before := len(f.all())
		for i := range 100 {
			f.write("1.jsonl", fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"content":"prompt %d"}}`, followStamp(), i))
			time.Sleep(20 * time.Millisecond)
		}
		all := f.all()
		if n := len(all) - before; n < 8 || n > 11 {
			t.Errorf("%d snapshots in 2 seconds", n)
		}
		for i := 1; i < len(all); i++ {
			if gap := all[i].at.Sub(all[i-1].at); gap < sendEvery {
				t.Errorf("snapshot %d came %v after the one before", i, gap)
			}
		}

		// A change that has just been sent doesn't hold up the end of the turn.
		followWait(time.Second)
		a.State = rex.PaneBlocked
		f.tab(true, "a", a)
		followWait(10 * time.Millisecond)
		f.write("1.jsonl", followReply("Done."))
		a.State = rex.PaneIdle
		f.tab(true, "a", a)
		synctest.Wait()
		if turn := f.last().Turn; turn.At == 0 || turn.MS == nil {
			t.Errorf("the turn's end wasn't sent at once: %+v", turn)
		}

		sent := len(f.all())
		followWait(time.Minute)
		if n := len(f.all()) - sent; n != 0 {
			t.Errorf("%d snapshots without a change", n)
		}
	})
}

func TestFollowLongTranscript(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		path := f.session(1, "first")
		line := `{"type":"system","note":"` + strings.Repeat("x", 64<<10) + `"}`
		for range 80 { // 5 MiB
			f.write("1.jsonl", line)
		}
		f.write("1.jsonl", followPrompt("last"))
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(time.Second)
		first := f.all()[0]
		if first.Reading == nil || *first.Reading <= 0 || *first.Reading >= 100 || len(first.Log) != 0 || first.Selected != "a" {
			t.Errorf("while it's read: %+v", first.Snapshot)
		}
		f.expect("read whole", "a", "› last")
		if f.last().Reading != nil {
			t.Error("still reading at the end")
		}

		v := newView(agent.Claude, &agent.Session{Transcript: path})
		steps, percent := 1, 0
		for more, _ := v.read(); more; more, _ = v.read() {
			if steps++; v.percent <= percent || v.state != nil {
				t.Errorf("step %d: %d%% after %d%%", steps, v.percent, percent)
			}
			percent = v.percent
		}
		if steps != 6 {
			t.Errorf("read in %d steps", steps)
		}
	})
}

func TestFollowStates(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		used := 40.0
		f.adapter.sessions[1] = agent.Session{State: agent.Working, Title: "Fix it", Model: "claude-opus-5-5", Effort: "high", Used: &used}
		f.adapter.sessions[2] = agent.Session{State: agent.Idle, Model: "claude-sonnet-5-1", ModelLabel: " "}
		f.adapter.sessions[3] = agent.Session{State: agent.Working}
		blocked := followAgent("c", 3)
		blocked.State = rex.PaneBlocked
		f.tab(true, "a", followAgent("a", 1), followAgent("b", 2), blocked, followAgent("d", 4))
		f.follow("side")
		followWait(time.Second)
		got := f.last().Members
		for i, want := range []string{rex.PaneWorking, rex.PaneIdle, rex.PaneBlocked, rex.PaneUnknown} {
			if got[i].State != want {
				t.Errorf("%s is %s, want %s", got[i].Block, got[i].State, want)
			}
		}
		if m := got[0]; m.Title != "Fix it" || m.Model != "Opus 5.5" || m.Effort != "high" || m.Used == nil || *m.Used != used {
			t.Errorf("got %+v", m)
		}
		if m := got[1]; m.Model != "Sonnet 5.1" {
			t.Errorf("a blank label: got %+v", m)
		}
		if got[1].Effort != "" || got[3].Effort != "" {
			t.Errorf("effort without one in the session, or without a session: %+v", got)
		}
	})
}

func TestFollowAsks(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "go")
		f.session(2, "go")
		f.write("1.jsonl", followReply("Done. Commit it?"))
		f.write("2.jsonl", followReply("Done. Push it?"))
		a, b := followAgent("a", 1), followAgent("b", 2)
		b.State = rex.PaneDone
		asking := func() string {
			var blocks []string
			for _, m := range f.last().Members {
				if m.Asks {
					blocks = append(blocks, m.Block)
				}
			}
			return strings.Join(blocks, " ")
		}
		expect := func(what, want string) {
			t.Helper()
			if got := asking(); got != want {
				t.Errorf("%s: %q asks, want %q", what, got, want)
			}
		}
		f.tab(true, "a", a, b)
		f.follow("side")
		followWait(time.Second)
		expect("only the selected one", "a")
		f.tab(true, "b", a, b)
		followWait(time.Second)
		expect("the other one", "b")

		b.State = rex.PaneBlocked
		f.tab(true, "b", a, b)
		followWait(time.Second)
		expect("while it's blocked", "")
		b.State = rex.PaneIdle
		f.tab(true, "b", a, b)
		f.adapter.set(func() {
			s := f.adapter.sessions[2]
			s.State = agent.Blocked
			f.adapter.sessions[2] = s
		})
		followWait(3 * time.Second)
		expect("while only its session says that it's blocked", "")
		f.adapter.set(func() {
			s := f.adapter.sessions[2]
			s.State = agent.Idle
			f.adapter.sessions[2] = s
		})
		followWait(3 * time.Second)
		expect("idle again", "b")
		f.write("2.jsonl", followPrompt("yes"))
		followWait(2 * time.Second)
		expect("a new turn", "")
		f.write("2.jsonl", followReply("Pushed."))
		followWait(2 * time.Second)
		expect("a turn that ends without a question", "")
	})
}

func TestFollowFailures(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		path := f.session(1, "one")
		f.session(2, "two")
		f.adapter.slow[2] = true
		f.tab(true, "a", followAgent("a", 1), followAgent("b", 2))
		f.follow("side")
		followWait(time.Second)
		f.expect("beside a slow one", "a", "› one")

		f.adapter.set(func() { f.adapter.errs[1] = errors.New("state.db: locked") })
		followWait(pollEvery)
		if got := f.last(); got.Error != "" {
			t.Errorf("a single failure shows %q", got.Error)
		}
		followWait(pollEvery)
		if got := f.last(); got.Error != "state.db: locked" || len(got.Log) == 0 {
			t.Errorf("after two failures: %q with %d lines of log", got.Error, len(got.Log))
		}
		f.adapter.set(func() { delete(f.adapter.errs, 1) })
		followWait(pollEvery)
		if got := f.last(); got.Error != "" {
			t.Errorf("after it worked again: %q", got.Error)
		}

		if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
			t.Fatal(err)
		}
		followWait(pollEvery)
		if got := f.last(); got.Error != "1.jsonl: not a file" || len(got.Log) == 0 {
			t.Errorf("a transcript that can't be read: %q", got.Error)
		}

		f.tab(true, "b", followAgent("a", 1), followAgent("b", 2))
		followWait(sourceLimit + time.Second)
		if got := f.last(); got.Selected != "b" || got.Error != "that took too long" {
			t.Errorf("the slow one: %q with %q", got.Selected, got.Error)
		}
	})
}

func TestFollowNewSessionWithoutATranscript(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "old")
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(time.Second)
		f.expect("the first", "a", "› old")

		old := f.adapter.sessions[1]
		f.adapter.set(func() { delete(f.adapter.sessions, 1) })
		followWait(5 * pollEvery)
		f.expect("no answer which session it is", "a", "› old")
		f.adapter.set(func() { f.adapter.sessions[1] = agent.Session{ID: "new", Title: "New one"} })
		followWait(2 * pollEvery)
		f.expect("a new session", "a", "")
		if got := f.last(); got.Session != "new" || got.Title != "New one" || got.Turn.At != 0 {
			t.Errorf("got %+v", got.Snapshot)
		}
		f.adapter.set(func() { f.adapter.sessions[1] = old })
		followWait(2 * pollEvery)
		f.expect("the first one resumed", "a", "› old")
		f.adapter.set(func() { f.adapter.sessions[1] = agent.Session{} })
		followWait(2 * pollEvery)
		f.expect("another agent's now", "a", "")
	})
}

func TestFollowMissingTranscript(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.adapter.sessions[1] = agent.Session{ID: "s", Transcript: filepath.Join(f.folder, "1.jsonl")}
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(2 * pollEvery)
		if got := f.last(); got.Error != "" || got.Selected != "a" {
			t.Errorf("before the first message: %+v", got.Snapshot)
		}
		f.write("1.jsonl", followPrompt("hello"))
		followWait(readIdle)
		f.expect("with one", "a", "› hello")
	})
}

func TestFollowSubagentFailures(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "go")
		f.adapter.sessions[1] = agent.Session{ID: "s", Transcript: f.adapter.sessions[1].Transcript, State: agent.Working}
		f.adapter.subagents = []agent.Subagent{{ID: "x", Description: "one"}}
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(time.Second)
		f.adapter.set(func() { f.adapter.failed = errors.New("state.db: locked") })
		followWait(pollEvery)
		if got := f.last(); got.Error != "" {
			t.Errorf("a single failure shows %q", got.Error)
		}
		followWait(pollEvery)
		if got := f.last(); got.Error != "subagents: state.db: locked" || len(got.Agents) != 1 {
			t.Errorf("after two: %q with %d subagents", got.Error, len(got.Agents))
		}
		f.adapter.set(func() { f.adapter.failed = nil })
		followWait(pollEvery)
		if got := f.last(); got.Error != "" {
			t.Errorf("after it worked again: %q", got.Error)
		}

		// It crashed before its first line.
		if !sessiontab.AgentRunning(f.last().Agents[0], time.Now()) {
			t.Error("a new subagent doesn't run")
		}
		followWait(6 * time.Minute)
		if sessiontab.AgentRunning(f.last().Agents[0], time.Now()) {
			t.Error("a subagent that never wrote a line runs forever")
		}
	})
}

func TestFollowTooLargeSnapshot(t *testing.T) {
	old := snapshotLimit
	t.Cleanup(func() { snapshotLimit = old })
	snapshotLimit = 1800
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "go")
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(time.Second)
		f.expect("a small one", "a", "› go")
		before := len(f.all())
		for i := range 20 {
			f.write("1.jsonl", followPrompt(fmt.Sprint(i, strings.Repeat("x", 200))))
		}
		followWait(time.Minute)
		if got := f.last(); got.Error != "this session has too much to show" || got.Selected != "a" || len(f.all()) != before+1 {
			t.Errorf("%d more snapshots, the last with %q", len(f.all())-before, got.Error)
		}
		if got := settingValues(f.last().Snapshot); got != "sidecar.auto_show=true sidecar.width=30 plugins.changes=false plugins.tasks=false plugins.reminders=false plugins.prompts=false prompts.storage=sqlite dashboard.open=float pond.auto_show=true resume.enabled=true resume.mode=allow_full autopilot.all=false autopilot.seconds=10" {
			t.Errorf("the settings of a too large one: %s", got)
		}
	})
}

// settingValues are the snapshot's settings as key=value.
func settingValues(s sessiontab.Snapshot) string {
	var values []string
	for _, item := range s.Settings {
		values = append(values, fmt.Sprintf("%s=%v", item.Key, item.Value))
	}
	return strings.Join(values, " ")
}

func TestFollowSettings(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		path := filepath.Join(t.TempDir(), "config.toml")
		uiMust(t, os.WriteFile(path, []byte("[sidecar]\nwidth = 40\n"), 0o600))
		current := &settings{path: path, log: f.model.log, level: &slog.LevelVar{}}
		f.config = current.cached
		f.tab(true, "shell")
		f.follow("side")
		followWait(time.Second)
		if got := settingValues(f.last().Snapshot); got != "sidecar.auto_show=true sidecar.width=40 plugins.changes=false plugins.tasks=false plugins.reminders=false plugins.prompts=false prompts.storage=sqlite dashboard.open=float pond.auto_show=true resume.enabled=true resume.mode=allow_full autopilot.all=false autopilot.seconds=10" {
			t.Errorf("without an agent: %s", got)
		}

		// A hand edit, which the daemon's own loop loads.
		before := len(f.all())
		uiMust(t, os.WriteFile(path, []byte("[sidecar]\nwidth = 55\n"), 0o600))
		current.load()
		followWait(pollEvery)
		if got := settingValues(f.last().Snapshot); got != "sidecar.auto_show=true sidecar.width=55 plugins.changes=false plugins.tasks=false plugins.reminders=false plugins.prompts=false prompts.storage=sqlite dashboard.open=float pond.auto_show=true resume.enabled=true resume.mode=allow_full autopilot.all=false autopilot.seconds=10" || len(f.all()) != before+1 {
			t.Errorf("after a hand edit, %d more snapshots: %s", len(f.all())-before, got)
		}

		f.session(1, "go")
		f.tab(true, "a", followAgent("a", 1))
		followWait(time.Second)
		f.expect("with an agent", "a", "› go")
		if got := settingValues(f.last().Snapshot); got != "sidecar.auto_show=true sidecar.width=55 plugins.changes=false plugins.tasks=false plugins.reminders=false plugins.prompts=false prompts.storage=sqlite dashboard.open=float pond.auto_show=true resume.enabled=true resume.mode=allow_full autopilot.all=false autopilot.seconds=10" {
			t.Errorf("with an agent: %s", got)
		}
	})
}

const followStarted = `{"type":"assistant","timestamp":%[1]q,"message":{"role":"assistant","content":[{"type":"tool_use","id":"u1","name":"Bash","input":{"command":"npm test","run_in_background":true}}]}}
{"type":"user","timestamp":%[1]q,"toolUseResult":{"backgroundTaskId":"b1"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"u1","content":"started"}]}}`

func TestFollowBackgroundTest(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "test it")
		f.write("1.jsonl", fmt.Sprintf(followStarted, followStamp()))
		f.running = map[int]agent.Process{50: {Parent: 1, Started: time.Now().Unix(), Argv0: "/bin/zsh"}}
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		f.model.setTabs(map[string]tab{
			"side":  f.model.tab("side"),
			"other": {id: "t2", active: true, focused: "a", agents: []wire.AgentPane{followAgent("a", 1)}},
		})
		f.follow("other")
		followWait(20 * time.Second)
		if got := f.last(); len(got.Processes) != 1 || got.Processes[0].Name != "npm test" {
			t.Fatalf("while it runs: %+v", got.Processes)
		}

		f.mu.Lock()
		f.running = nil
		f.mu.Unlock()
		followWait(2 * pollEvery)
		got := f.last()
		if len(got.Processes) != 0 || got.TestsPassed+got.TestsFailed != 0 {
			t.Errorf("its shell ended: %+v, %d passed", got.Processes, got.TestsPassed)
		}
		runs := len(f.psRuns)
		followWait(time.Minute)
		if n := len(f.psRuns) - runs; n != 0 {
			t.Errorf("ps ran %d times for an ended task", n)
		}
		for i := 1; i < runs; i++ {
			if gap := f.psRuns[i].Sub(f.psRuns[i-1]); gap < processesEvery {
				t.Errorf("ps ran again after %v", gap)
			}
		}

		f.write("1.jsonl", followPrompt(`<task-notification><task-id>b1</task-id><status>completed</status><summary>Background command "npm test" completed (exit code 0)</summary></task-notification>`))
		followWait(2 * time.Second)
		if got := f.last(); got.TestsPassed != 1 {
			t.Errorf("after its notice %d tests passed", got.TestsPassed)
		}
	})
}

func TestFollowEndsInTheMiddle(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.adapter.slow[1] = true
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		synctest.Wait()
		f.stop()
		if n := len(f.model.watchers); n != 0 {
			t.Errorf("%d watchers left", n)
		}
	})
}

// The whole way from Rex to the snapshot.
func TestFollowThroughRex(t *testing.T) {
	s := rextest.New(t)
	rexSession := s.AddSession("work")
	one, a := s.AddTab(rexSession, "one")
	b, side, float := s.AddSplit(a), s.AddSplit(a), s.AddFloat(one)
	_, other := s.AddTab(rexSession, "two")
	for pid, pane := range map[int]string{1: a, 2: b, 3: float} {
		s.SetProcess(pane, program(pid, "claude", "/src"))
	}
	s.Focus(other)
	m, _ := followed(t, s, nil, nil)
	f := newFollowTrial(t, m)
	f.session(1, "task a")
	f.session(2, "task b")
	f.followWindow(one)
	shows := func(pane, log string) func() bool {
		return func() bool {
			got := f.last()
			return got.Selected == pane && len(got.Log) == 1 && got.Log[0].Text == log
		}
	}
	eventually(t, "the model has the agents", func() bool { return len(m.tab(side).agents) == 3 })
	if m.tab(side).active || f.last().Selected != "" {
		t.Fatal("the tab behind is shown")
	}
	s.Focus(a)
	eventually(t, "a is shown", shows(a, "› task a"))
	if got := f.last().Members; len(got) != 3 || got[2].Block != float {
		t.Errorf("a float isn't last: %+v", got)
	}
	s.Focus(b)
	eventually(t, "b is shown", shows(b, "› task b"))
	// Neither tab has a focused agent here, so the daemon's status stays the same.
	s.Focus(side)
	eventually(t, "the sidecar has focus", func() bool { return m.tab(side).focused == side })
	s.Focus(other)
	eventually(t, "the tab is behind", func() bool { return !m.tab(side).active })
	if tab := m.tab("unknown"); tab.id != "" || tab.active {
		t.Errorf("an unknown pane has tab %+v", tab)
	}
}

// followTalk puts the tab "work" with claude-1 and codex-1 into the database, and gives
// its ID there.
func (f *followTrial) followTalk() int64 {
	f.t.Helper()
	seen := threads.Seen{Connected: true, Instance: "i", Tabs: []threads.SeenTab{{ID: "t", Label: "work", Panes: []threads.SeenPane{
		{ID: "a", Agent: "claude", PID: 1, Started: 1}, {ID: "b", Agent: "codex", PID: 2, Started: 1},
	}}}}
	uiMust(f.t, f.talk.threads.Sync(f.t.Context(), seen, time.Now()))
	f.talk.tell()
	tab, err := f.talk.threads.TabOf(f.t.Context(), "t")
	uiMust(f.t, err)
	return tab.ID
}

// chat has one part for each line of CHAT.
func (s followSent) chat() string {
	var all []string
	for _, l := range s.Talk.Chat {
		all = append(all, strings.Join(strings.Fields(fmt.Sprint(l.From, " ", l.State, " ", l.Text)), " "))
	}
	return strings.Join(all, " | ")
}

func TestFollowConversation(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "task a")
		f.session(2, "task b")
		a, b := followAgent("a", 1), followAgent("b", 2)
		b.Agent = "codex"
		f.tab(true, "a", a, b)
		f.follow("side")
		followWait(5 * time.Second)
		if got := f.last(); got.Talk.Chat != nil || got.Members[0].Name != "claude-1" || got.Members[1].Name != "codex-1" || len(got.Members) != 2 {
			t.Errorf("a tab that isn't in the database yet: %+v", got.Snapshot)
		}

		tabID := f.followTalk()
		user := threads.Caller{Author: threads.User, Tab: tabID}
		ctx, now := t.Context(), time.Now()
		followWait(sendEvery)
		if got := f.last().Members; got[0].Name != "claude-1" || got[1].Name != "codex-1" {
			t.Errorf("the names are %+v", got)
		}

		followWait(5 * time.Second)
		asked, err := f.talk.threads.Ask(ctx, user, 0, []string{"codex-1", "claude-1"}, "why?", now)
		uiMust(t, err)
		f.talk.tell()
		followWait(sendEvery)
		if got := f.last(); got.chat() != "you why? | codex-1 pending | claude-1 pending" || got.Members[1].Asked != 1 {
			t.Errorf("after the ask: %s, %+v", got.chat(), got.Members)
		}

		// The next reading comes only a second after the last one.
		_, err = f.talk.threads.Answer(ctx, user, asked.Requests[1].ID, strings.Repeat("x ", 99_999), now)
		uiMust(t, err)
		_, err = f.talk.threads.Hold(ctx, user, asked.Requests[0].ID, "may I\nTOKEN=abc", now)
		uiMust(t, err)
		f.talk.tell()
		followWait(sendEvery)
		if got := f.last(); len(got.Talk.Held) != 0 {
			t.Errorf("read again after %v", sendEvery)
		}
		followWait(talkWait)
		got := f.last()
		if want := (sessiontab.Held{Request: asked.Requests[0].ID, Name: "codex-1", From: "you", Why: "may I TOKEN=•••"}); len(got.Talk.Held) != 1 || got.Talk.Held[0] != want {
			t.Errorf("held is %+v, want %+v", got.Talk.Held, want)
		}
		if got.Members[0].Asked != 0 || got.Members[1].Asked != 1 || len(got.chat()) > 1000 {
			t.Errorf("after an answer: %+v and %d bytes of chat", got.Members, len(got.chat()))
		}

		sent := len(f.all())
		for range 100 {
			f.talk.tell()
			followWait(100 * time.Millisecond)
		}
		if n := len(f.all()) - sent; n != 0 {
			t.Errorf("%d snapshots without a change", n)
		}

		f.tab(false, "a", a, b)
		synctest.Wait()
		_, err = f.talk.threads.Say(ctx, user, 0, "later", now)
		uiMust(t, err)
		f.talk.tell()
		followWait(time.Minute)
		if n := len(f.all()) - sent; n != 0 {
			t.Errorf("%d snapshots while hidden", n)
		}
		f.tab(true, "a", a, b)
		followWait(sendEvery)
		if got := f.last().chat(); !strings.HasSuffix(got, " | you later") {
			t.Errorf("shown again: %s", got)
		}

		// The window is followed, not the pane that started it.
		f.model.setTabs(map[string]tab{"a": {id: "t", label: "work", active: true, focused: "a", agents: []wire.AgentPane{a, b}}})
		_, err = f.talk.threads.Say(ctx, user, 0, "still", now)
		uiMust(t, err)
		f.talk.tell()
		followWait(talkWait)
		if got := f.last().chat(); !strings.HasSuffix(got, " | you still") {
			t.Errorf("without the pane that started it: %s", got)
		}
	})
}

// followRex only knows the floats of its one tab.
type followRex struct {
	rex.API
	mu     sync.Mutex
	asked  int
	layers []rex.Layer
}

func (r *followRex) Call(_ context.Context, method string, _, out any) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked++
	view, ok := out.(*rex.View)
	if !ok || method != "session.view" {
		return 0, fmt.Errorf("%s was called", method)
	}
	view.Windows = []rex.Window{{WindowID: "t", Layers: slices.Clone(r.layers)}}
	return 0, nil
}

// has puts each pane into a layer of its own.
func (r *followRex) has(layers ...rex.Layer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.layers = layers
}

func followFloat(block, state string) rex.Layer {
	return rex.Layer{Kind: rex.LayerFloating, State: state, Blocks: []rex.Block{{BlockID: block}}}
}

// opens saves a run in the tab, opened by the agent in a pane.
func (f *followTrial) opens(tab int64, opener string, run hub.Run) {
	f.t.Helper()
	runs, block := hub.NewRuns(f.talk.store, f.folder), run.Block
	run.Tab, run.OpenerBlock, run.Started = tab, opener, time.Now().Unix()
	run.Instance = cmp.Or(run.Instance, "i")
	uiMust(f.t, runs.Add(f.t.Context(), run), runs.SetPane(f.t.Context(), run.ID, block))
}

func (f *followTrial) ends(run string, status hub.Status) {
	f.t.Helper()
	_, err := hub.NewRuns(f.talk.store, f.folder).End(f.t.Context(), run, hub.End{Status: status, At: time.Now().Unix()})
	uiMust(f.t, err)
	f.talk.tell()
}

// runs has one part for each run, the oldest first.
func (s followSent) runs() string {
	var all []string
	for _, r := range s.Runs {
		text := r.ID + " " + string(r.State)
		for word, set := range map[string]bool{
			"external": r.External, "blocked": r.Blocked, "open": r.Open, "docked": r.Docked, "minimized": r.Minimized, "answer": r.Answer,
		} {
			if set {
				text += " " + word
			}
		}
		words := strings.Fields(text)
		slices.Sort(words[2:])
		all = append(all, strings.Join(words, " "))
	}
	return strings.Join(all, " | ")
}

func TestFollowHubRuns(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		api := &followRex{}
		f.model.rex, f.model.shown.Rex = api, wire.RexStatus{Connected: true, InstanceID: "i"}
		f.session(1, "task a")
		a, b, p := followAgent("a", 1), followAgent("b", 2), followAgent("p", 3)
		b.Agent, b.Label, p.Label = "codex", "Hub: codex · fix", "Hub: claude"
		tabID := f.followTalk()
		f.opens(tabID, "a", hub.Run{ID: "agy-old", Agent: agent.Agy, Mode: hub.Oneshot, Block: "b", Instance: "before"})
		f.ends("agy-old", hub.Done)
		f.opens(tabID, "a", hub.Run{ID: "codex-1", Agent: agent.Codex, Mode: hub.Interactive, Block: "b", Task: "fix TOKEN=abc"})
		f.opens(tabID, "a", hub.Run{ID: "claude-1", Agent: agent.Claude, Mode: hub.Partner, Block: "p"})
		f.opens(tabID, "elsewhere", hub.Run{ID: "pi-1", Agent: agent.Pi, Mode: hub.Oneshot, Block: "x"})
		api.has(followFloat("b", "minimized"), followFloat("p", ""))
		f.tab(true, "a", a, b, p)
		follower := f.follow("side")
		wants := func(what, want string) {
			t.Helper()
			if got := f.last().runs(); got != want {
				t.Errorf("%s:\n%s\nwant\n%s", what, got, want)
			}
		}
		followWait(time.Second)
		wants("at the start", "agy-old done external | codex-1 running minimized open | claude-1 running open")
		if got := f.last(); got.Runs[1].Task != "fix TOKEN=•••" || got.Members[0].Hub || !got.Members[1].Hub || got.Members[2].Name != "claude-2" {
			t.Errorf("the task is %q, the members %+v", got.Runs[1].Task, got.Members)
		}

		b.State = rex.PaneBlocked
		f.tab(true, "a", a, b, p)
		followWait(sendEvery)
		wants("it waits for the user", "agy-old done external | codex-1 running blocked minimized open | claude-1 running open")
		// Some agents tell a question to the user only in their files.
		b.State = rex.PaneWorking
		f.adapter.set(func() { f.adapter.sessions[2] = agent.Session{State: agent.Blocked} })
		f.tab(true, "a", a, b, p)
		followWait(pollEvery + sendEvery)
		wants("its files say so", "agy-old done external | codex-1 running blocked minimized open | claude-1 running open")

		// The user moves them, which nobody tells.
		followWait(5 * time.Second)
		api.has(rex.Layer{Kind: rex.LayerTiled, Blocks: []rex.Block{{BlockID: "b"}}}, followFloat("p", "minimized"))
		followWait(pollEvery + sendEvery)
		wants("moved", "agy-old done external | codex-1 running blocked docked open | claude-1 running minimized open")

		follower.pin("p") // its float's focus wouldn't select it
		followWait(sendEvery)
		wants("another agent is selected", "codex-1 running blocked docked open | claude-1 running minimized open")
		follower.pin("")
		followWait(sendEvery)

		f.tab(false, "a", a, b, p)
		synctest.Wait()
		asked, sent := api.asked, len(f.all())
		f.write("codex-1.err", "Reading", "no access, TOKEN=abc")
		f.ends("codex-1", hub.Failed)
		api.has(followFloat("p", "minimized"))
		followWait(time.Minute)
		if api.asked != asked || len(f.all()) != sent {
			t.Errorf("hidden: %d more questions to Rex, %d more snapshots", api.asked-asked, len(f.all())-sent)
		}
		f.tab(true, "a", a, p)
		followWait(time.Second)
		wants("shown again", "agy-old done external | codex-1 failed external | claude-1 running minimized open")
		if got := f.last().Runs[1].Output; got != "no access, TOKEN=•••" {
			t.Errorf("a failed run says %q", got)
		}

		f.opens(tabID, "a", hub.Run{ID: "agy-2", Agent: agent.Agy, Mode: hub.Oneshot, Block: "c"})
		f.write("agy-2.md", "All good.", "Ship it.")
		f.ends("agy-2", hub.Done)
		f.ends("claude-1", hub.Done)
		f.tab(true, "a", a)
		followWait(2 * talkWait)
		wants("done", "agy-old done external | codex-1 failed external | agy-2 done answer external")
		if got := f.last().Runs[2].Output; got != "All good. Ship it." {
			t.Errorf("an answer starts with %q", got)
		}

		quiet := len(f.all())
		followWait(time.Minute)
		if n := len(f.all()) - quiet; n != 0 {
			t.Errorf("%d snapshots without a change", n)
		}

		// The tab went behind another one while the conversation was read.
		f.stop()
		asked = api.asked
		follower.tab.active = false
		follower.findPlaces(t.Context())
		synctest.Wait()
		if api.asked != asked {
			t.Error("Rex was asked for a hidden tab")
		}
	})
}

// The agent of a Hub run says the same in MEMBERS and in its run, also while another one is
// selected.
func TestFollowReports(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.model.shown.Rex = wire.RexStatus{Connected: true, InstanceID: "i"}
		f.session(1, "Fix the typo\n\n"+hub.ReportLines)
		f.session(2, "fix it")
		f.session(3, "look")
		f.write("3.jsonl", followReply("RESULT good: Looked."))
		a, b, c := followAgent("a", 1), followAgent("b", 2), followAgent("c", 3)
		a.State, b.State, b.Label = rex.PaneWorking, rex.PaneWorking, "Hub: claude"
		f.opens(f.followTalk(), "a", hub.Run{ID: "claude-1", Agent: agent.Claude, Mode: hub.Interactive, Block: "b", Reported: true})
		f.tab(true, "a", a, b, c)
		f.follow("side")
		said := func(r transcript.Report) string { return strings.TrimSpace(r.Kind + " " + r.Text) }
		wants := func(what, own, member, other string) {
			t.Helper()
			got := f.last()
			if len(got.Members) != 3 || len(got.Runs) != 1 {
				t.Fatalf("%s: %+v", what, got)
			}
			for i, want := range []string{own, member, other} {
				if m := got.Members[i]; said(m.Stage)+"|"+said(m.Result) != want {
					t.Errorf("%s: member %d says %+v, want %q", what, i, m, want)
				}
			}
			if r := got.Runs[0]; said(r.Stage)+"|"+said(r.Result) != member {
				t.Errorf("%s: the run says %+v, want %q", what, r, member)
			}
		}
		followWait(2 * time.Second)
		wants("at the start", "|", "|", "|")
		f.expect("the log has only the task", "a", "› Fix the typo")

		f.write("1.jsonl", followReply("STAGE planning: Set password=hunter22"))
		f.write("2.jsonl", followReply("STAGE implementing: Set password=hunter22"))
		followWait(2 * time.Second)
		wants("stages in a turn", "planning Set password=•••|", "implementing Set password=•••|", "|")

		sent := len(f.all())
		f.write("2.jsonl", followReply("More."))
		followWait(5 * time.Second)
		if n := len(f.all()) - sent; n != 0 {
			t.Errorf("%d snapshots for a text without a stage", n)
		}

		f.write("2.jsonl", followReply("RESULT bad: Set password=hunter22"))
		b.State = rex.PaneIdle
		f.tab(true, "a", a, b, c)
		followWait(2 * time.Second)
		wants("the end of a turn", "planning Set password=•••|", "|bad Set password=•••", "|")
		f.tab(true, "c", a, b, c)
		followWait(2 * time.Second)
		wants("another one is selected", "|", "|bad Set password=•••", "|good Looked.")
		b.State = rex.PaneWorking
		f.write("2.jsonl", followPrompt("go on"))
		f.tab(true, "c", a, b, c)
		followWait(2 * time.Second)
		wants("a new turn", "|", "|", "|good Looked.")
	})
}

// A long history costs no more readings of files than AGENTS has rows.
func TestFollowManyHubRuns(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.model.shown.Rex = wire.RexStatus{Connected: true, InstanceID: "i"}
		tabID := f.followTalk()
		for i := range 30 {
			id := fmt.Sprintf("agy-%d", i)
			f.opens(tabID, "a", hub.Run{ID: id, Agent: agent.Agy, Mode: hub.Oneshot})
			f.write(id+".md", "Answer.")
			f.ends(id, hub.Done)
		}
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(time.Second)
		answers, runs := 0, f.last().Runs
		for _, r := range runs {
			if r.Answer {
				answers++
			}
		}
		if len(runs) != 20 || runs[19].ID != "agy-29" || answers != hubOutputs || !runs[19].Answer {
			t.Errorf("%d runs with %d answers: %+v", len(runs), answers, runs)
		}

		// Running oneshots count with them.
		for i := range 6 {
			id := fmt.Sprintf("claude-%d", i)
			f.opens(tabID, "a", hub.Run{ID: id, Agent: agent.Claude, Mode: hub.Oneshot})
			f.write(id+".md", "So far.")
		}
		f.talk.tell()
		followWait(time.Second)
		answers, outputs := 0, []string{}
		for _, r := range f.last().Runs {
			if r.Answer {
				answers++
			}
			if r.Running() && r.Output != "" {
				outputs = append(outputs, r.ID)
			}
		}
		if got := strings.Join(outputs, " "); answers != 0 || got != "claude-1 claude-2 claude-3 claude-4 claude-5" {
			t.Errorf("%d answers, outputs of %s", answers, got)
		}
	})
}

// A running oneshot's output grows without anybody telling, so it's read again.
func TestFollowRunningOneshot(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.model.shown.Rex = wire.RexStatus{Connected: true, InstanceID: "i"}
		tabID := f.followTalk()
		f.opens(tabID, "a", hub.Run{ID: "claude-r", Agent: agent.Claude, Mode: hub.Oneshot})
		f.opens(tabID, "a", hub.Run{ID: "codex-i", Agent: agent.Codex, Mode: hub.Interactive, Block: "x"})
		f.opens(tabID, "a", hub.Run{ID: "claude-p", Agent: agent.Claude, Mode: hub.Partner, Block: "y"})
		f.write("claude-r.md", "line 1")
		f.write("codex-i.md", "screen")
		f.write("claude-p.md", "screen")
		partner := followAgent("y", 2)
		partner.Label = "Hub: claude"
		f.tab(true, "a", followAgent("a", 1), partner)
		f.follow("side")
		followWait(time.Second)
		output := func() string {
			var all []string
			for _, r := range f.last().Runs {
				all = append(all, fmt.Sprintf("%s %q %v", r.ID, r.Output, r.Answer))
			}
			return strings.Join(all, " | ")
		}
		if got, want := output(), `claude-r "line 1" false | codex-i "" false | claude-p "" false`; got != want {
			t.Errorf("at the start: %s, want %s", got, want)
		}
		f.write("claude-r.md", "line 2")
		followWait(2*pollEvery + sendEvery)
		if got, want := output(), `claude-r "line 2" false | codex-i "" false | claude-p "" false`; got != want {
			t.Errorf("grown: %s, want %s", got, want)
		}
		f.ends("claude-r", hub.Done)
		followWait(talkWait + sendEvery)
		if got, want := output(), `claude-r "line 1 line 2" true | codex-i "" false | claude-p "" false`; got != want {
			t.Errorf("done: %s, want %s", got, want)
		}
	})
}

func TestFollowNoRunningOneshot(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.model.shown.Rex = wire.RexStatus{Connected: true, InstanceID: "i"}
		tabID := f.followTalk()
		f.opens(tabID, "a", hub.Run{ID: "codex-i", Agent: agent.Codex, Mode: hub.Interactive, Block: "x"})
		f.opens(tabID, "a", hub.Run{ID: "agy-1", Agent: agent.Agy, Mode: hub.Oneshot})
		f.ends("agy-1", hub.Done)
		f.tab(true, "a", followAgent("a", 1))
		follower := f.follow("side")
		followWait(3 * pollEvery)
		f.stop()
		if follower.news == nil {
			t.Error("the conversation is read again without a running oneshot")
		}
	})
}

func TestShownRun(t *testing.T) {
	run := func(id string, mode hub.Mode, opener string) tabRun {
		return tabRun{Run: sessiontab.Run{ID: id, Kind: mode, State: hub.Running, Block: "r"}, opener: opener}
	}
	in := &member{pane: wire.AgentPane{BlockID: "r", State: rex.PaneWorking}}
	blocked := &member{pane: wire.AgentPane{BlockID: "r", State: rex.PaneBlocked}}
	asks := &member{pane: wire.AgentPane{BlockID: "r", State: rex.PaneWorking}, session: &agent.Session{State: agent.Blocked}}
	for _, c := range []struct {
		what  string
		r     tabRun
		shown string
		in    *member
		place runPlace
		open  bool
		want  string
	}{
		{"a oneshot of the shown agent", run("o", hub.Oneshot, "a"), "a", nil, runPlace{}, false, "external"},
		{"nothing shown", run("o", hub.Oneshot, "a"), "", nil, runPlace{}, false, "-"},
		{"a partner without its pane", run("p", hub.Partner, "a"), "a", nil, runPlace{}, false, "-"},
		{"a partner in a member's pane", run("p", hub.Partner, "a"), "a", in, runPlace{}, true, "open"},
		{"another member's run", run("o", hub.Oneshot, "b"), "a", nil, runPlace{}, false, "-"},
		{"another member's run in a pane", run("i", hub.Interactive, "b"), "a", in, runPlace{docked: true}, true, "docked open"},
		{"docked", run("i", hub.Interactive, "a"), "a", in, runPlace{docked: true}, true, "docked open"},
		{"minimized", run("i", hub.Interactive, "a"), "a", in, runPlace{minimized: true}, true, "minimized open"},
		{"a oneshot in a member's pane", run("o", hub.Oneshot, "a"), "a", in, runPlace{}, true, "external open"},
		{"closed", run("i", hub.Interactive, "a"), "a", nil, runPlace{}, false, "external"},
		{"blocked by Rex", run("i", hub.Interactive, "a"), "a", blocked, runPlace{}, true, "blocked open"},
		{"blocked by its files", run("i", hub.Interactive, "a"), "a", asks, runPlace{}, true, "blocked open"},
	} {
		got, ok := shownRun(c.r, c.shown, c.in, c.place, c.open)
		text := "-"
		if ok {
			var words []string
			for word, set := range map[string]bool{
				"external": got.External, "blocked": got.Blocked, "open": got.Open, "docked": got.Docked, "minimized": got.Minimized,
			} {
				if set {
					words = append(words, word)
				}
			}
			slices.Sort(words)
			text = strings.Join(words, " ")
		}
		if text != c.want {
			t.Errorf("%s: %q, want %q", c.what, text, c.want)
		}
	}
}

func TestFollowHeldInAnotherTabsThread(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		ctx, now := t.Context(), time.Now()
		seen := threads.Seen{Connected: true, Instance: "i", Tabs: []threads.SeenTab{
			{ID: "t", Label: "work", Panes: []threads.SeenPane{{ID: "a", Agent: "claude", PID: 1, Started: 1}}},
			{ID: "t2", Label: "web", Panes: []threads.SeenPane{{ID: "b", Agent: "codex", PID: 2, Started: 1}}},
		}}
		uiMust(t, f.talk.threads.Sync(ctx, seen, now))
		codex, err := f.talk.threads.MemberIn(ctx, "b")
		uiMust(t, err)
		asked, err := f.talk.threads.Ask(ctx, threads.Caller{Author: threads.Agent, Member: codex.ID, Tab: codex.Tab}, 0, []string{"work/claude-1"}, "why?", now)
		uiMust(t, err)
		_, err = f.talk.threads.Hold(ctx, threads.Caller{Author: threads.Unknown}, asked.Requests[0].ID, "may I", now)
		uiMust(t, err)
		f.talk.tell()
		followWait(2 * talkWait)
		got := f.last()
		if want := (sessiontab.Held{Request: asked.Requests[0].ID, Name: "claude-1", From: "web/codex-1", Why: "may I"}); len(got.Talk.Held) != 1 || got.Talk.Held[0] != want {
			t.Errorf("held is %+v, want %+v", got.Talk.Held, want)
		}
		if got.Members[0].Asked != 1 || got.Talk.Chat != nil {
			t.Errorf("got %+v and %+v", got.Members, got.Talk.Chat)
		}
	})
}

func TestFollowWithoutTheDatabase(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "task a")
		f.followTalk()
		f.tab(true, "a", followAgent("a", 1))
		f.follow("side")
		followWait(time.Second)
		f.talk.close()
		f.talk.tell()
		followWait(2 * talkWait)
		f.expect("after a failed reading", "a", "› task a")
		if got := f.last(); got.Talk.Error == "" || got.Members[0].Name != "claude-1" {
			t.Errorf("a failed reading shows %q and %+v", got.Talk.Error, got.Members)
		}
		sent := len(f.all())
		followWait(time.Minute)
		if n := len(f.all()) - sent; n != 0 {
			t.Errorf("%d snapshots for the same failure", n)
		}
		f.stop()

		f.talk = newTalk(t.Context(), filepath.Join(f.folder, "missing", "raptorpack.db"), f.model, nil, "")
		f.follow("side")
		followWait(time.Second)
		f.expect("without a database", "a", "› task a")
		if got := f.last().Talk.Error; got != "Not available: run raptorpack who" {
			t.Errorf("without a database it shows %q", got)
		}
	})
}

// The whole way from a command to the sidecar's snapshot file.
func TestFollowConversationInTheDaemon(t *testing.T) {
	p := isolate(t)
	fake := rextest.New(t)
	tab, shell := fake.AddTab(fake.AddSession("work"), "api")
	claude := fake.AddSplit(shell)
	fake.SetProcess(claude, program(os.Getpid(), "claude", "/src"))
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	start(t, p, "1", false)

	eventually(t, "the ask", func() bool {
		return hook(t, p.Socket(), shell).Call(testContext(t), wire.MethodTalkAsk, wire.TalkAsk{Agents: "claude-1", Text: "why?"}, nil) == nil
	})
	file := filepath.Join(p.Snap(), snap.FileName(tab)+".json")
	eventually(t, "the conversation in the snapshot", func() bool {
		var got followSent
		data, err := os.ReadFile(file)
		var e snap.Envelope
		if err != nil || json.Unmarshal(data, &e) != nil || json.Unmarshal(e.Data, &got.Snapshot) != nil {
			return false
		}
		return strings.HasPrefix(got.chat(), "unknown why? | claude-1 ")
	})
}

func TestMemberNames(t *testing.T) {
	members := []threads.Member{
		{Name: "claude-1", Agent: "claude", Number: 1, State: threads.Here, Block: "a"},
		{Name: "agy-1", Agent: "agy", Number: 1, State: threads.Away, Block: "gone"},
		{Name: "agy-2", Agent: "agy", Number: 2, State: threads.Away, Block: "hub"},
	}
	agents := []wire.AgentPane{
		{BlockID: "a", Agent: "claude"},
		{BlockID: "oneshot", Agent: "agy", Label: "Hub: agy · review"},
		{BlockID: "hub", Agent: "agy"},
		{BlockID: "new", Agent: "claude"},
	}
	got := memberNames(members, agents)
	want := map[string]string{"a": "claude-1", "oneshot": "agy-3", "hub": "agy-2", "new": "claude-2"}
	if !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := memberNames(nil, agents[1:2]); got["oneshot"] != "agy-1" {
		t.Errorf("without the conversation: %v", got)
	}
}

// A Hub float that gets the focus, such as one the sidecar toggled, keeps the details.
func TestFollowFocusOnAHubFloat(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		api := &followRex{}
		f.model.rex, f.model.shown.Rex = api, wire.RexStatus{Connected: true, InstanceID: "i"}
		f.session(1, "task a")
		f.session(2, "task b")
		a, b, i, d, j := followAgent("a", 1), followAgent("b", 2), followAgent("i", 3), followAgent("d", 4), followAgent("j", 5)
		b.Agent, i.Agent = "codex", "codex"
		i.Label, d.Label, j.Label = "Hub: codex · stay", "Hub: claude · dock", "Hub: claude"
		tabID := f.followTalk()
		f.opens(tabID, "a", hub.Run{ID: "codex-i", Agent: agent.Codex, Mode: hub.Interactive, Block: "i"})
		f.opens(tabID, "a", hub.Run{ID: "claude-d", Agent: agent.Claude, Mode: hub.Interactive, Block: "d"})
		api.has(followFloat("i", ""), rex.Layer{Kind: rex.LayerTiled, Blocks: []rex.Block{{BlockID: "d"}}})
		focus := func(block string) {
			f.tab(true, block, a, b, i, d, j)
			followWait(sendEvery)
		}
		wants := func(what, selected, runs string) {
			t.Helper()
			if got := f.last(); got.Selected != selected || got.runs() != runs {
				t.Errorf("%s: %q with %q, want %q with %q", what, got.Selected, got.runs(), selected, runs)
			}
		}
		f.tab(true, "a", a, b, i, d, j)
		follower := f.follow("side")
		followWait(time.Second)
		both := "codex-i running open | claude-d running docked open"
		wants("at the start", "a", both)

		focus("i")
		wants("the run's float has the focus", "a", both)
		focus("shell")
		wants("the focus went back to a shell", "a", both)

		focus("a")
		focus("i")
		follower.pin("b")
		followWait(sendEvery)
		wants("pinned while a Hub float has the focus", "b", "codex-i running open | claude-d running docked open")
		focus("j")
		wants("another Hub float has the focus", "b", "codex-i running open | claude-d running docked open")
		focus("a")
		wants("the focus went back to the kept pane", "b", "codex-i running open | claude-d running docked open")
		focus("shell")
		focus("a")
		wants("a plain pane had the focus", "a", both)

		focus("d")
		wants("a docked Hub pane has the focus", "d", "codex-i running open | claude-d running docked open")
		focus("b")
		wants("a plain agent pane has the focus", "b", "codex-i running open | claude-d running docked open")

		focus("a")
		focus("i")
		f.ends("codex-i", hub.Stopped)
		followWait(talkWait + sendEvery)
		wants("stopped from the sidecar", "a", "codex-i stopped external open | claude-d running docked open")
	})
}

func TestFollowFocusOnAQuestionFloat(t *testing.T) {
	inBubble(t, func(t *testing.T, f *followTrial) {
		f.session(1, "task a")
		f.session(2, "task b")
		agents := []wire.AgentPane{followAgent("a", 1), followAgent("b", 2)}
		focus := func(block string, floats ...paneInfo) {
			f.model.setTabs(map[string]tab{"side": {id: "t", label: "work", active: true, focused: block, agents: agents, panes: floats}})
			followWait(sendEvery)
		}
		wants := func(what, selected string) {
			t.Helper()
			if got := f.last().Selected; got != selected {
				t.Errorf("%s: %q is selected, want %q", what, got, selected)
			}
		}
		float := paneInfo{block: "q", label: questionFormLabel("AAAAAAAAA")}
		focus("b")
		follower := f.follow("side")
		followWait(time.Second)
		wants("at the start", "b")
		follower.pin("a")
		followWait(sendEvery)
		focus("q", float)
		wants("the question's float is open", "a")
		focus("b")
		wants("it closed", "a")
		focus("shell")
		focus("b")
		wants("a plain pane had the focus", "b")

		focus("q", float)
		follower.pin("a")
		followWait(sendEvery)
		wants("selected while the float is open", "a")
		focus("b")
		wants("that float closed", "a")
	})
}
