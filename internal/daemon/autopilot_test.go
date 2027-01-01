package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	pilotAll = "autopilot.all = true\n"
	redByIt  = "Red (Recommended)"
)

var recommendsRed = []wire.Question{{Text: "Which colour?", Options: []wire.QuestionOption{{Label: "Blue"}, {Label: redByIt}}}}

// pilotTrial is a questionTrial whose Claude is in a pane without the focus, with Autopilot
// on for all agents and a wait of 10 seconds.
type pilotTrial struct {
	*questionTrial

	mu     sync.Mutex
	pane   wire.AgentPane
	gone   bool // the pane
	noRex  bool
	asleep time.Duration // so far
}

// newPilotAsks has Autopilot on for all agents.
func newPilotAsks(t *testing.T, files agentFiles, status func() wire.Status) *questions {
	q := newQuestions(files, status)
	q.auto = pilotForAll(t)
	return q
}

func pilotForAll(t *testing.T) *autopilot {
	folder := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	path := filepath.Join(folder, "settings.toml")
	uiMust(t, os.WriteFile(path, []byte(pilotAll), 0o600))
	auto := newAutopilot(&settings{path: path, log: log, level: &slog.LevelVar{}}, uiLoad(t, filepath.Join(folder, "ui.json")), log)
	auto.settings.load()
	return auto
}

// secretChoice has two questions with a credential in the first one and in its answer.
var secretChoice = []wire.Question{
	{Text: "Is TOKEN=abc right?", Options: []wire.QuestionOption{{Label: "No"}, {Label: "TOKEN=xyz (Recommended)"}}},
	{Text: "Which color?", Options: []wire.QuestionOption{{Label: "Red (Recommended)"}}},
}

func newPilotTrial(t *testing.T) *pilotTrial {
	d := &pilotTrial{questionTrial: newQuestionTrial(t)}
	d.pane = wire.AgentPane{BlockID: d.who.Block, Agent: "claude", PID: d.who.Agent.PID, Started: d.who.Agent.Started}
	auto := pilotForAll(t)
	auto.wall = func() time.Time {
		d.mu.Lock()
		defer d.mu.Unlock()
		return time.Now().Round(0).Add(d.asleep)
	}
	d.questions.mu.Lock()
	d.auto, d.status = auto, func() wire.Status {
		d.mu.Lock()
		defer d.mu.Unlock()
		s := wire.Status{Rex: wire.RexStatus{Connected: !d.noRex, InstanceID: "rex:1"}}
		if !d.gone {
			s.Agents = []wire.AgentPane{d.pane}
		}
		return s
	}
	d.questions.mu.Unlock()
	return d
}

func (d *pilotTrial) writes(settings string) {
	d.t.Helper()
	uiMust(d.t, os.WriteFile(d.auto.settings.path, []byte(settings), 0o600))
}

// changes is a change that the model sees.
func (d *pilotTrial) changes(change func()) {
	d.mu.Lock()
	change()
	d.mu.Unlock()
	d.focusChanged()
	synctest.Wait()
}

func (d *pilotTrial) focus(on bool) { d.changes(func() { d.pane.Focused = on }) }

// asksRed has the question in the transcript too, as Claude does before its hook runs.
func (d *pilotTrial) asksRed(id string) <-chan wire.HookAnswers {
	d.t.Helper()
	d.records(callOf(id, recommendsRed))
	return d.hooks(d.t.Context(), id, recommendsRed)
}

func (d *pilotTrial) hooks(ctx context.Context, id string, asked []wire.Question) <-chan wire.HookAnswers {
	got := make(chan wire.HookAnswers, 1)
	go func() {
		if a, err := d.hold(ctx, d.who, wire.HookQuestion{ID: id, Questions: asked}, time.Now().Unix()); err == nil {
			got <- a
		}
	}()
	synctest.Wait()
	return got
}

// clockOf is the clock of this agent's question, or nil.
func (q *questions) clockOf(who process) *clock {
	q.mu.Lock()
	defer q.mu.Unlock()
	if one := q.held[who]; one != nil {
		return one.clock
	}
	return nil
}

// clockIs checks what is left of the clock, or that none runs with 0.
func (d *pilotTrial) clockIs(what string, want time.Duration) {
	d.t.Helper()
	synctest.Wait()
	left := time.Duration(0)
	if c := d.clockOf(d.who); c != nil {
		left = time.Until(c.ends)
	}
	if left != want {
		d.t.Errorf("%s: the clock has %v left, want %v", what, left, want)
	}
}

func (d *pilotTrial) isOn(what string, want bool) {
	d.t.Helper()
	if got := d.autopilotOf(d.who).on; got != want {
		d.t.Errorf("%s: on is %t", what, got)
	}
}

// silent is that nothing answers for this long.
func (d *pilotTrial) silent(what string, hook <-chan wire.HookAnswers, wait time.Duration) {
	d.t.Helper()
	time.Sleep(wait)
	synctest.Wait()
	select {
	case got := <-hook:
		d.t.Errorf("%s: the hook got %+v", what, got)
	default:
	}
}

func (d *pilotTrial) answers(what string, hook <-chan wire.HookAnswers, want string) {
	d.t.Helper()
	synctest.Wait()
	select {
	case got := <-hook:
		if got.Over || got.Answers["Which colour?"] != want {
			d.t.Errorf("%s: the hook got %+v, want %q", what, got, want)
		}
	default:
		d.t.Errorf("%s: the hook still waits", what)
	}
}

// never is that Autopilot leaves the question to the user.
func (d *pilotTrial) never(what string, hook <-chan wire.HookAnswers) {
	d.t.Helper()
	d.clockIs(what, 0)
	d.silent(what, hook, time.Minute)
	d.wants(what, "q", wire.QuestionOpen)
}

func inPilotTrial(t *testing.T, name string, run func(t *testing.T, d *pilotTrial)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { run(t, newPilotTrial(t)) })
	})
}

func TestAutopilotAnswers(t *testing.T) {
	inPilotTrial(t, "after the full time", func(t *testing.T, d *pilotTrial) {
		var told atomic.Int64
		go d.watch(t.Context(), func() { told.Add(1) })
		synctest.Wait()
		hook := d.asksRed("q")
		d.clockIs("asked", 10*time.Second)
		if got := d.clockOf(d.who).short; !slices.Equal(got, []string{"Red"}) {
			t.Errorf("the panels show %q", got)
		}
		started := told.Load()
		d.silent("before the end", hook, 10*time.Second-time.Millisecond)
		if now := told.Load(); now != started {
			t.Errorf("the panels were woken %d times while the clock ran", now-started)
		}
		time.Sleep(time.Millisecond)
		d.answers("at the end", hook, redByIt)
		d.clockIs("answered", 0)
		if got := d.autopilotOf(d.who).given; got != nil {
			t.Errorf("given before the hook confirmed: %+v", got)
		}
		d.confirm("q")
		d.wants("confirmed", "q", wire.QuestionAnswered)
		if got := d.autopilotOf(d.who).given; len(got) != 1 || got[0] != (sessiontab.Given{At: time.Now(), Question: "Which colour?", Answer: "Red"}) {
			t.Errorf("given %+v", got)
		}
		d.isOn("afterwards", true)
		wantError(t, "a late answer", <-d.picks("q", 1), "answered already")

		d.toolRan(d.who, askTool)
		d.records(resultOf("q"))
		hook = d.asksRed("next")
		time.Sleep(10 * time.Second)
		d.answers("the next one", hook, redByIt)
		d.confirm("next")
		synctest.Wait()
		if got := d.autopilotOf(d.who).given; len(got) != 2 {
			t.Errorf("given %+v", got)
		}
	})
	inPilotTrial(t, "without a recommendation", func(t *testing.T, d *pilotTrial) {
		d.records(callOf("q", plainColour))
		hook := d.hooks(t.Context(), "q", plainColour)
		time.Sleep(10 * time.Second)
		d.answers("at the end", hook, decideYourself)
		d.confirm("q")
		synctest.Wait()
		if got := d.autopilotOf(d.who).given; len(got) != 1 || got[0].Answer != "decides itself" {
			t.Errorf("given %+v", got)
		}
	})
}

func TestAutopilotForThePanels(t *testing.T) {
	inPilotTrial(t, "the clock", func(t *testing.T, d *pilotTrial) {
		wants := func(what string, ends int64, answer string) {
			t.Helper()
			synctest.Wait()
			if ask, _ := d.ask(d.who); ask == nil || ask.Ends != ends || ask.Answer != answer {
				t.Errorf("%s: %+v, want %q at %d", what, ask, answer, ends)
			}
		}
		d.hooks(t.Context(), "plain", append(slices.Clone(plainColour), recommendsRed...))
		wants("no recommendation for one", time.Now().Unix()+10, "decides itself")
		d.focus(true)
		wants("the user came", 0, "")
		uiMust(t, d.switchAutopilot(d.who, true))
		d.focus(false)
		d.hooks(t.Context(), "both", append(slices.Clone(secretChoice[1:]), recommendsRed...))
		wants("two answers", time.Now().Unix()+10, "Red; Red")
		d.records(callOf("secret", secretChoice))
		d.hooks(t.Context(), "secret", secretChoice)
		wants("a credential in one", time.Now().Unix()+10, "TOKEN=••• Red")
		time.Sleep(10 * time.Second)
		wants("the answer is on its way", 0, "")
	})
	inPilotTrial(t, "only the latest answers stay", func(t *testing.T, d *pilotTrial) {
		d.questions.mu.Lock()
		for range maxGiven {
			d.auto.given[d.who] = append(d.auto.given[d.who], sessiontab.Given{Question: "Old?"})
		}
		d.questions.mu.Unlock()
		d.asksRed("q")
		time.Sleep(10 * time.Second)
		synctest.Wait()
		d.confirm("q")
		synctest.Wait()
		if got := d.autopilotOf(d.who).given; len(got) != maxGiven || got[maxGiven-1].Answer != "Red" {
			t.Errorf("%d kept, the last %+v", len(got), got[len(got)-1])
		}
	})
}

func TestRecommended(t *testing.T) {
	options := func(labels ...string) (all []wire.QuestionOption) {
		for _, label := range labels {
			all = append(all, wire.QuestionOption{Label: label})
		}
		return all
	}
	one := wire.Question{Text: "One?", Options: options("Fig", "Plum (Recommended)", "Kiwi (Recommended)")}
	many := wire.Question{Text: "Many?", MultiSelect: true, Options: options("Fig (Recommended) ", "Plum", "Kiwi (Recommended)")}
	none := wire.Question{Text: "None?", Options: options("Fig", "(Recommended) Plum", "Recommended")}
	for what, c := range map[string]struct {
		asked []wire.Question
		want  map[string]string
		short []string
	}{
		"the first, or all of a multiple choice": {
			[]wire.Question{one, many},
			map[string]string{"One?": "Plum (Recommended)", "Many?": "Fig (Recommended) , Kiwi (Recommended)"},
			[]string{"Plum", "Fig, Kiwi"},
		},
		"one has none": {
			[]wire.Question{one, none},
			map[string]string{"One?": decideYourself, "None?": decideYourself},
			[]string{decidesItself, decidesItself},
		},
		"no options": {[]wire.Question{{Text: "Any?"}}, map[string]string{"Any?": decideYourself}, []string{decidesItself}},
	} {
		if got, short := recommended(c.asked); !maps.Equal(got, c.want) || !slices.Equal(short, c.short) {
			t.Errorf("%s: %q, in short %q", what, got, short)
		}
	}
}

func TestAutopilotSwitches(t *testing.T) {
	inPilotTrial(t, "off without a setting", func(_ *testing.T, d *pilotTrial) {
		d.writes("")
		d.never("off", d.asksRed("q"))
		d.isOn("off", false)
	})
	inPilotTrial(t, "the agent's own switch on", func(t *testing.T, d *pilotTrial) {
		d.writes("")
		hook := d.asksRed("q")
		time.Sleep(3300 * time.Millisecond)
		uiMust(t, d.switchAutopilot(d.who, true))
		d.clockIs("switched on", 10*time.Second)
		d.isOn("switched on", true)
		time.Sleep(10 * time.Second)
		d.answers("at the end", hook, redByIt)
	})
	inPilotTrial(t, "the agent's own switch off", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(9900 * time.Millisecond)
		uiMust(t, d.switchAutopilot(d.who, false))
		d.isOn("switched off", false)
		d.never("switched off", hook)
		uiMust(t, d.switchAutopilot(d.who, true))
		d.isOn("on again", true)
		d.clockIs("on again", 10*time.Second)
	})
	t.Run("off before the next look", func(t *testing.T) {
		who := claude(1)
		pane := wire.AgentPane{BlockID: who.Block, Agent: "claude", PID: who.Agent.PID, Started: who.Agent.Started}
		q := newPilotAsks(t, nil, func() wire.Status {
			return wire.Status{Rex: wire.RexStatus{Connected: true, InstanceID: "rex:1"}, Agents: []wire.AgentPane{pane}}
		})
		q.held[who] = &question{id: "q", texts: recommendsRed, state: wire.QuestionOpen, hooks: 1}
		q.clocks(t.Context(), nil)
		if q.clockOf(who) == nil {
			t.Fatal("no clock runs")
		}
		uiMust(t, q.switchAutopilot(who, false))
		if q.clockOf(who) != nil {
			t.Error("the panels still show a clock")
		}
	})
	inPilotTrial(t, "of another process", func(t *testing.T, d *pilotTrial) {
		uiMust(t, d.switchAutopilot(claude(2), false))
		d.asksRed("q")
		d.clockIs("asked", 10*time.Second)
		if codex := (process{Agent: agent.Identity{Kind: agent.Codex}}); d.autopilotOf(codex).on {
			t.Error("on for a Codex")
		}
	})
	inPilotTrial(t, "the settings while a question is held", func(_ *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(9900 * time.Millisecond)
		d.writes("") // nobody tells the daemon
		d.silent("off", hook, time.Minute)
		d.clockIs("off", 0)
		d.writes(pilotAll + "autopilot.seconds = 30\n")
		time.Sleep(time.Second)
		d.silent("on again", hook, 29*time.Second)
		d.writes(pilotAll + "autopilot.seconds = 5\n")
		d.silent("a shorter wait", hook, 5*time.Second)
		time.Sleep(time.Second)
		d.answers("at the end", hook, redByIt)
	})
	inPilotTrial(t, "a broken file", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		uiMust(t, d.switchAutopilot(d.who, true))
		time.Sleep(9900 * time.Millisecond)
		d.writes(pilotAll + "autopilot.seconds = 1\n")
		d.silent("broken", hook, time.Second)
		d.never("broken", hook)
		d.isOn("broken", false)
	})
	var none *questions
	if got := none.autopilotOf(claude(1)); got.on || got.given != nil || newQuestions(nil, nil).autopilotOf(claude(1)).on {
		t.Errorf("without questions: %+v", got)
	}
}

func TestUserTakesOver(t *testing.T) {
	last := 10*time.Second - time.Millisecond
	inPilotTrial(t, "with the float", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(last)
		d.opened("other")
		d.clockIs("another question's float", time.Millisecond)
		d.opened("q")
		d.isOn("opened", false)
		d.never("opened", hook)
		if on, switched := uiLoad(t, d.auto.ui.path).autopilot("rex:1", d.who); on || !switched {
			t.Error("a new daemon doesn't know that it's off")
		}
		uiMust(t, d.switchAutopilot(d.who, true))
		d.never("switched on again", hook)
		d.opened("q")
		d.isOn("opened again", true)
	})
	inPilotTrial(t, "before the first connection to Rex", func(t *testing.T, d *pilotTrial) {
		uiMust(t, d.auto.ui.addPane("rex:1", "block:9", uiPane{Label: "Sidecar: api"}), d.switchAutopilot(claude(2), true))
		before, err := os.ReadFile(d.auto.ui.path)
		uiMust(t, err)
		d.questions.mu.Lock()
		connected := d.status
		d.status = func() wire.Status { return wire.Status{} }
		d.questions.mu.Unlock()
		hook := d.asksRed("q")
		d.opened("q")
		after, err := os.ReadFile(d.auto.ui.path)
		uiMust(t, err)
		if string(after) != string(before) {
			t.Errorf("ui.json is now %s", after)
		}
		d.questions.mu.Lock()
		d.status = connected
		d.questions.mu.Unlock()
		d.never("connected", hook)
	})
	inPilotTrial(t, "with the focus", func(_ *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(last)
		d.focus(true)
		d.focus(false) // a short visit
		d.isOn("visited", false)
		d.never("visited", hook)
	})
	inPilotTrial(t, "the focus that nobody told yet", func(_ *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(last)
		d.mu.Lock()
		d.pane.Focused = true
		d.mu.Unlock()
		time.Sleep(time.Millisecond)
		d.never("at the end", hook)
		d.isOn("at the end", false)
	})
	inPilotTrial(t, "not with the focus from before", func(_ *testing.T, d *pilotTrial) {
		d.focus(true)
		hook := d.asksRed("q")
		time.Sleep(5 * time.Second)
		d.changes(func() { d.pane.State = "blocked" })
		d.clockIs("still there", 5*time.Second)
		d.focus(false)
		d.clockIs("left", 5*time.Second)
		d.focus(true)
		d.isOn("back", false)
		d.never("back", hook)
	})
	inPilotTrial(t, "by going to its pane, which has the focus of its own session", func(_ *testing.T, d *pilotTrial) {
		d.focus(true)
		hook := d.asksRed("q")
		time.Sleep(last)
		d.visited("block:other")
		d.clockIs("another pane", time.Millisecond)
		d.visited(d.who.Block)
		d.isOn("visited", false)
		d.never("visited", hook)
	})
	inPilotTrial(t, "while it's off", func(t *testing.T, d *pilotTrial) {
		d.writes("")
		hook := d.asksRed("q")
		d.focus(true)
		if _, switched := d.auto.ui.autopilot("rex:1", d.who); switched {
			t.Error("it was off, but was switched off")
		}
		d.writes(pilotAll)
		d.never("on later", hook)
	})
	inPilotTrial(t, "with an answer of its own", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(last)
		sent := d.picks("q", 1)
		d.answers("the user's", hook, "Blue")
		wantError(t, "without the hook", <-sent, "in time")
		d.never("a failed answer of the user", d.hooks(t.Context(), "q", recommendsRed))
	})
	inPilotTrial(t, "while the answer is on its way", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(last)
		d.questions.mu.Lock()
		one := d.held[d.who]
		_, err := d.send(one, map[string]string{"Which colour?": redByIt}, true)
		uiMust(t, err)
		d.takeOver(d.who, one) // before the hook could take it
		d.questions.mu.Unlock()
		d.never("taken over", hook)
		sent := d.picks("q", 1)
		d.answers("the user's", hook, "Blue")
		d.confirm("q")
		uiMust(t, <-sent)
	})
}

func TestAutopilotAnswerTakenBack(t *testing.T) {
	inPilotTrial(t, "switched off before the hook took it", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(time.Second)
		d.questions.mu.Lock()
		one := d.held[d.who]
		d.answerItself(t.Context(), d.who, one)
		uiMust(t, d.auto.ui.setAutopilot("rex:1", d.who, false))
		d.questions.mu.Unlock()
		d.never("switched off", hook)
	})
	for what, off := range map[string]func(*pilotTrial){
		"by the agent's switch": func(d *pilotTrial) { uiMust(d.t, d.switchAutopilot(d.who, false)) },
		"for all agents":        func(d *pilotTrial) { d.writes("") }, // nobody tells the daemon
		"by the float":          func(d *pilotTrial) { d.opened("q") },
		"by the float, before Rex is known": func(d *pilotTrial) {
			d.questions.mu.Lock()
			d.status = func() wire.Status { return wire.Status{} }
			d.questions.mu.Unlock()
			d.opened("q")
		},
		"without Rex":      func(d *pilotTrial) { d.changes(func() { d.noRex = true }) },
		"without its pane": func(d *pilotTrial) { d.changes(func() { d.gone = true }) },
		"by the focus that nobody told yet": func(d *pilotTrial) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.pane.Focused = true
		},
	} {
		inPilotTrial(t, "stopped "+what+" while the hook is away", func(t *testing.T, d *pilotTrial) {
			d.answers("at the end", func() <-chan wire.HookAnswers {
				hook := d.asksRed("q")
				time.Sleep(10 * time.Second)
				return hook
			}(), redByIt)
			off(d) // the connection was lost, so Claude doesn't have it
			hook := d.hooks(t.Context(), "q", recommendsRed)
			d.silent("back", hook, time.Second)
			sent := d.picks("q", 1)
			d.answers("the user's, at once", hook, "Blue")
			d.confirm("q")
			uiMust(t, <-sent)
			d.wantNothingGiven("the user's answer")
		})
	}
	inPilotTrial(t, "not while it's on", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(10 * time.Second)
		d.answers("at the end", hook, redByIt)
		d.answers("back", d.hooks(t.Context(), "q", recommendsRed), redByIt)
	})
}

func TestAutopilotsWallClock(t *testing.T) {
	// Go's monotonic clock stands still while the Mac sleeps.
	if w := newAutopilot(nil, nil, nil).wall(); w != w.Round(0) {
		t.Errorf("%v has a monotonic reading", w)
	}
}

func TestAutopilotClockStartsAgain(t *testing.T) {
	sleeps := func(d *pilotTrial, by time.Duration) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.asleep += by
	}
	inPilotTrial(t, "after a sleep", func(_ *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(4500 * time.Millisecond)
		sleeps(d, 9*time.Second)
		time.Sleep(time.Second)
		d.clockIs("a short one", 4500*time.Millisecond)
		time.Sleep(4400 * time.Millisecond)
		sleeps(d, 11*time.Second)
		time.Sleep(100 * time.Millisecond) // the end
		d.clockIs("a long one", 10*time.Second)
		time.Sleep(500 * time.Millisecond)
		sleeps(d, -time.Hour)
		time.Sleep(500 * time.Millisecond)
		d.clockIs("the Mac's clock went back", 10*time.Second)
		d.silent("before the end", hook, 9*time.Second)
		time.Sleep(time.Second)
		d.answers("at the end", hook, redByIt)
	})
	inPilotTrial(t, "after a restart of the daemon", func(t *testing.T, d *pilotTrial) {
		ctx, cancel := context.WithCancel(t.Context())
		d.records(callOf("q", recommendsRed))
		d.hooks(ctx, "q", recommendsRed)
		time.Sleep(9 * time.Second)
		cancel()
		synctest.Wait()
		d.questions.mu.Lock()
		clear(d.held)
		d.questions.mu.Unlock()
		d.changes(func() { d.noRex, d.gone = true, true })
		hook := d.hooks(t.Context(), "q", recommendsRed)
		d.silent("Rex isn't known yet", hook, 20*time.Second)
		d.clockIs("Rex isn't known yet", 0)
		d.changes(func() { d.noRex, d.gone, d.pane.Focused = false, false, true })
		time.Sleep(time.Second)
		d.silent("the pane had the focus", hook, 9*time.Second)
		time.Sleep(time.Second)
		d.answers("at the end", hook, redByIt)
	})
	inPilotTrial(t, "after Rex was away", func(_ *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(9900 * time.Millisecond)
		d.changes(func() { d.noRex = true })
		d.silent("away", hook, time.Minute)
		d.clockIs("away", 0)
		d.changes(func() { d.noRex, d.pane.Focused = false, true })
		d.never("the user came meanwhile", hook)
	})
	inPilotTrial(t, "after the hook was away", func(t *testing.T, d *pilotTrial) {
		ctx, cancel := context.WithCancel(t.Context())
		d.records(callOf("q", recommendsRed))
		d.hooks(ctx, "q", recommendsRed)
		time.Sleep(9900 * time.Millisecond)
		cancel()
		time.Sleep(time.Second)
		d.clockIs("away", 0)
		d.hooks(t.Context(), "q", recommendsRed)
		d.clockIs("back", 10*time.Second)
	})
}

func TestAutopilotAnswerThatFailed(t *testing.T) {
	inPilotTrial(t, "not again", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(10 * time.Second)
		d.answers("at the end", hook, redByIt)
		time.Sleep(11 * time.Second) // it never confirms
		hook = d.hooks(t.Context(), "q", recommendsRed)
		d.never("the hook is back", hook)
		if got := d.autopilotOf(d.who); got.given != nil || !got.on {
			t.Errorf("after it failed: %+v", got)
		}
		sent := d.picks("q", 1)
		d.answers("the user's", hook, "Blue")
		d.confirm("q")
		uiMust(t, <-sent)
		if got := d.autopilotOf(d.who).given; got != nil {
			t.Errorf("the user's answer counts as Autopilot's: %+v", got)
		}
	})
}

func TestQuestionOverBeforeAutopilot(t *testing.T) {
	const soon = 1100 * time.Millisecond
	inPilotTrial(t, "an answer in the terminal", func(_ *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(10*time.Second - time.Millisecond)
		d.toolRan(d.who, askTool)
		d.wantOver("in the last moment", "q", hook)
		time.Sleep(soon)
		d.wantNothingGiven("in the last moment")
	})
	inPilotTrial(t, "Esc", func(_ *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(10*time.Second - time.Millisecond) // after the last look at the transcript
		d.records(resultOf("q"), interrupts)
		time.Sleep(time.Millisecond)
		d.wantOver("in the last moment", "q", hook)
		d.wantNothingGiven("in the last moment")
	})
	inPilotTrial(t, "an answer in the terminal while the daemon is down", func(t *testing.T, d *pilotTrial) {
		ctx, cancel := context.WithCancel(t.Context())
		asked := time.Now().Unix()
		d.records(callOf("q", plainColour))
		d.holds(ctx, "q", asked)
		time.Sleep(5 * time.Second)
		cancel()
		synctest.Wait()
		d.questions.mu.Lock()
		clear(d.held)
		d.questions.mu.Unlock()
		time.Sleep(soon) // so that the look forgets the question too
		d.records(resultOf("q"))
		time.Sleep(5 * time.Second)
		hook := d.holds(t.Context(), "q", asked)
		time.Sleep(time.Minute)
		d.wantOver("the hook is back", "q", hook)
		d.wantNothingGiven("the hook is back")
	})
	inPilotTrial(t, "not in the transcript", func(t *testing.T, d *pilotTrial) {
		hook := d.hooks(t.Context(), "q", recommendsRed)
		d.silent("without its call", hook, time.Minute)
		d.records(callOf("q", recommendsRed))
		time.Sleep(soon)
		d.answers("with its call", hook, redByIt)
	})
	inPilotTrial(t, "nobody can tell", func(t *testing.T, d *pilotTrial) {
		hook := d.asksRed("q")
		time.Sleep(5 * time.Second)
		uiMust(t, os.Rename(d.path, d.path+".away"))
		d.silent("without its transcript", hook, time.Minute)
		uiMust(t, os.Rename(d.path+".away", d.path))
		time.Sleep(soon)
		d.answers("with it again", hook, redByIt)
	})
}

func (d *pilotTrial) wantNothingGiven(what string) {
	d.t.Helper()
	synctest.Wait()
	if got := d.autopilotOf(d.who).given; got != nil {
		d.t.Errorf("%s: Autopilot gave %+v", what, got)
	}
}

func TestQuestionFloatStopsAutopilot(t *testing.T) {
	d := newRoutineTrial(t)
	q, _ := d.serves()
	folder := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auto := newAutopilot(&settings{path: filepath.Join(folder, "settings.toml"), log: log, level: &slog.LevelVar{}}, d.h.ui, log)
	uiMust(t, os.WriteFile(auto.settings.path, []byte(pilotAll), 0o600))
	one := &question{id: "q", texts: recommendsRed, state: wire.QuestionOpen, clock: &clock{}}
	q.mu.Lock()
	q.auto, q.held[claude(1)] = auto, one
	q.mu.Unlock()
	ask := func(from talkPane) error {
		return d.asks(from, wire.MethodQuestionAsk, wire.QuestionAsk{QuestionName: wire.QuestionName{ID: "q"}}, nil)
	}
	wantRefused(t, "an agent", ask(d.claude), wire.CodeFailed, "only the user")
	if q.clockOf(claude(1)) == nil {
		t.Error("an agent stopped the clock")
	}
	uiMust(t, ask(d.shell))
	if got := q.autopilotOf(claude(1)); got.on || q.clockOf(claude(1)) != nil {
		t.Errorf("after the user opened the float: %+v", got)
	}
}

func TestSwitchAutopilot(t *testing.T) {
	d := newRoutineTrial(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	var noRex atomic.Bool
	q := newQuestions(nil, func() wire.Status {
		if noRex.Load() {
			return wire.Status{}
		}
		return d.model.status()
	})
	q.auto = newAutopilot(&settings{path: filepath.Join(t.TempDir(), "settings.toml"), log: log, level: &slog.LevelVar{}}, d.h.ui, log)
	s := newServer("1", log)
	q.handleAutopilot(s, d.talk, d.r.asAgent)
	d.socket = filepath.Join(d.p.State, "autopilot.sock")
	listener, err := listen(d.socket)
	uiMust(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() { defer close(served); _ = s.serve(ctx, listener) }()
	t.Cleanup(func() { cancel(); <-served })

	writes := func(text string) { uiMust(t, os.WriteFile(q.auto.settings.path, []byte(text), 0o600)) }
	flips := func(from talkPane, block string, on *bool) error {
		return d.asks(from, wire.MethodQuestionAutopilot, wire.QuestionAutopilot{Agent: block, On: on}, nil)
	}
	allowed := func(from talkPane) error { return d.asks(from, wire.MethodAutopilotAllowed, nil, nil) }
	i := slices.IndexFunc(d.model.status().Agents, func(a wire.AgentPane) bool { return a.BlockID == d.claude.block })
	who := processIn(d.model.status().Agents[i])
	isOn := func(what string, want bool) {
		t.Helper()
		if got := q.autopilotOf(who).on; got != want {
			t.Errorf("%s: on is %t", what, got)
		}
	}

	for what, from := range map[string]talkPane{"an agent": d.claude, "from under an agent": {"", 102}} {
		wantRefused(t, what, flips(from, d.claude.block, new(true)), wire.CodeFailed, "only the user")
		wantRefused(t, what, allowed(from), wire.CodeFailed, "only the user")
	}
	wantRefused(t, "a Codex", flips(d.shell, d.codex.block, new(true)), wire.CodeFailed, "this agent is codex")
	wantRefused(t, "a shell", flips(d.shell, d.shell.block, new(true)), wire.CodeFailed, errNoAgentPane.Error())
	isOn("refused", false)
	uiMust(t, allowed(d.shell))

	writes(pilotAll)
	uiMust(t, flips(d.shell, d.claude.block, nil))
	isOn("toggled when all are on", false)
	writes("")

	for _, c := range []struct {
		what string
		on   *bool
		want bool
	}{{"on", new(true), true}, {"on again", new(true), true}, {"toggled", nil, false}, {"toggled back", nil, true}, {"off", new(false), false}} {
		uiMust(t, flips(d.shell, d.claude.block, c.on))
		isOn(c.what, c.want)
	}

	uiMust(t, flips(d.shell, d.claude.block, new(true)))
	writes("[broken\n")
	wantRefused(t, "on with a broken file", flips(d.shell, d.claude.block, new(true)), wire.CodeFailed, "the settings file has an error")
	wantRefused(t, "toggled with a broken file", flips(d.shell, d.claude.block, nil), wire.CodeFailed, "the settings file has an error")
	uiMust(t, flips(d.shell, d.claude.block, new(false)))
	writes(pilotAll)
	q.auto.settings.load()
	isOn("switched off with a broken file", false)

	d.rex.SetPlugins(rex.Plugin{Name: "raptorpack", PID: pluginPID})
	d.runBy(pluginPID, noTerminal)
	for label, flavor := range map[string]string{"Sidecar: api": sidecarFlavor, "Dashboard": dashboardFlavor} {
		panel := d.talkTrial.opens(label, flavor)
		uiMust(t, allowed(panel), flips(panel, d.claude.block, new(false)), flips(panel, d.claude.block, nil))
		isOn(label, true)
	}

	noRex.Store(true)
	wantRefused(t, "before the first connection", flips(d.shell, d.claude.block, new(true)), wire.CodeFailed, errNoRex.Error())
}

func TestDaemonSeesTheUserCome(t *testing.T) {
	p := isolate(t)
	uiMust(t, os.MkdirAll(filepath.Dir(p.Settings()), 0o700), os.WriteFile(p.Settings(), []byte(pilotAll+"autopilot.seconds = 600\n"), 0o600))
	s := rextest.New(t)
	_, pane := s.AddTab(s.AddSession("work"), "api")
	other := s.AddSplit(pane)
	s.SetProcess(pane, program(os.Getpid(), "claude", "/src"))
	s.Focus(other)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	start(t, p, "1", false)
	status := func() (found wire.AgentPane) {
		var got wire.Status
		uiMust(t, hook(t, p.Socket(), "").Call(testContext(t), wire.MethodStatus, nil, &got))
		if len(got.Agents) == 1 {
			found = got.Agents[0]
		}
		return found
	}
	eventually(t, "the agent", func() bool { a := status(); return a.PID == os.Getpid() && !a.Focused })
	call := wire.HookCall{Agent: "claude", PID: os.Getpid(), Started: status().Started, Event: "question"}
	c := hook(t, p.Socket(), pane)
	go func() {
		_ = c.Call(testContext(t), wire.MethodHookQuestion, wire.HookQuestion{HookCall: call, ID: "q", Questions: recommendsRed}, nil)
	}()
	eventually(t, "the question", func() bool {
		var shown wire.QuestionShown
		err := hook(t, p.Socket(), "").Call(testContext(t), wire.MethodQuestionShow, wire.QuestionName{ID: "q"}, &shown)
		return err == nil && shown.State == wire.QuestionOpen
	})
	// A visit so short that only the change can tell of it, not the look each second.
	s.Focus(pane)
	eventually(t, "the visit", func() bool { return status().Focused })
	s.Focus(other)
	eventually(t, "the switch", func() bool {
		data, _ := os.ReadFile(p.UI())
		var saved uiData
		return json.Unmarshal(data, &saved) == nil && len(saved.Switches) == 1 && !saved.Switches[0].On &&
			strings.Contains(string(data), fmt.Sprintf(`"block_id": %q`, pane))
	})
}
