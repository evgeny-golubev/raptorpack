package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var asksColour = []wire.Question{{Header: "Colour", Text: "Which\x1b[31m colour?\n", Options: []wire.QuestionOption{
	{Label: "Red\x1b[0m (Recommended)", Description: "warm\a"}, {Label: "Blue"},
}}}

type transcriptAdapter struct {
	agent.Adapter
	path string
}

func (a transcriptAdapter) Session(context.Context, agent.Pane) (*agent.Session, error) {
	return &agent.Session{ID: "s", Transcript: a.path}, nil
}

// questionTrial has the questions of one Claude, with its transcript. It runs in a synctest.
type questionTrial struct {
	*questions
	t    *testing.T
	who  process
	path string
}

func newQuestionTrial(t *testing.T) *questionTrial {
	d := &questionTrial{t: t, who: claude(1), path: filepath.Join(t.TempDir(), "s.jsonl")}
	d.questions = newQuestions(agentFiles{agent.Claude: transcriptAdapter{path: d.path}}, func() wire.Status { return wire.Status{} })
	d.records(`"type":"user","message":{"content":"paint it"}`)
	go d.run(t.Context())
	time.Sleep(d.limit) // as unknown IDs count as over only then
	return d
}

// records adds lines with the time of now to the transcript.
func (d *questionTrial) records(lines ...string) {
	d.t.Helper()
	f, err := os.OpenFile(d.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	uiMust(d.t, err)
	for _, line := range lines {
		_, err := fmt.Fprintf(f, "{\"timestamp\":%q,%s}\n", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), line)
		uiMust(d.t, err)
	}
	uiMust(d.t, f.Close())
}

func callOf(id string, asked []wire.Question) string {
	input, _ := json.Marshal(map[string]any{"questions": asked})
	return fmt.Sprintf(`"type":"assistant","message":{"content":[{"type":"tool_use","id":%q,"name":"AskUserQuestion","input":%s}]}`, id, input)
}

func resultOf(id string) string {
	return fmt.Sprintf(`"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q,"content":"x"}]}`, id)
}

const (
	endsTurn   = `"type":"assistant","message":{"id":"m","stop_reason":"end_turn","content":[{"type":"text","text":"done"}]}`
	interrupts = `"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}`
)

var plainColour = []wire.Question{{Text: "Which colour?", Options: []wire.QuestionOption{{Label: "Red"}, {Label: "Blue"}}}}

// holds is a hook's call at this start time.
func (d *questionTrial) holds(ctx context.Context, id string, asked int64) <-chan wire.HookAnswers {
	got := make(chan wire.HookAnswers, 1)
	go func() {
		if a, err := d.hold(ctx, d.who, wire.HookQuestion{ID: id, Questions: plainColour}, asked); err == nil {
			got <- a
		}
		close(got)
	}()
	synctest.Wait()
	return got
}

func (d *questionTrial) asks(id string) <-chan wire.HookAnswers {
	return d.holds(d.t.Context(), id, time.Now().Unix())
}

func (d *questionTrial) wants(what, id, state string) {
	d.t.Helper()
	synctest.Wait()
	if got, err := d.show(id); err != nil || got.State != state {
		d.t.Errorf("%s: %s is %q, %v, want %q", what, id, got.State, err, state)
	}
}

func (d *questionTrial) wantOver(what, id string, hook <-chan wire.HookAnswers) {
	d.t.Helper()
	d.wants(what, id, wire.QuestionOver)
	select {
	case got := <-hook:
		if !got.Over {
			d.t.Errorf("%s: the hook got %+v", what, got)
		}
	default:
		d.t.Errorf("%s: the hook still waits", what)
	}
}

// picks answers with the option at this place.
func (d *questionTrial) picks(id string, place int) <-chan error {
	ended := make(chan error, 1)
	go func() {
		ended <- d.answer(d.t.Context(), wire.QuestionAnswer{
			QuestionName: wire.QuestionName{ID: id}, Answers: []wire.QuestionPick{{Options: []int{place}}},
		})
	}()
	synctest.Wait()
	return ended
}

func wantError(t *testing.T, what string, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("%s: got %v, want %q", what, err, part)
	}
}

func inQuestionTrial(t *testing.T, name string, run func(t *testing.T, d *questionTrial)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { run(t, newQuestionTrial(t)) })
	})
}

func TestAnswerAndTerminal(t *testing.T) {
	inQuestionTrial(t, "the answer first", func(t *testing.T, d *questionTrial) {
		hook := d.asks("q")
		d.wants("asked", "q", wire.QuestionOpen)
		sent := d.picks("q", 2)
		if got := <-hook; got.Answers["Which colour?"] != "Blue" || got.Over {
			t.Errorf("the hook got %+v", got)
		}
		wantError(t, "a second answer", <-d.picks("q", 1), "on its way")
		select {
		case err := <-sent:
			t.Fatalf("it returned before the hook confirmed: %v", err)
		default:
		}
		d.confirm("q")
		uiMust(t, <-sent)
		d.toolRan(d.who, askTool)
		d.wants("answered", "q", wire.QuestionAnswered)
		wantError(t, "a late answer", <-d.picks("q", 1), "answered already")
	})
	inQuestionTrial(t, "the terminal first", func(t *testing.T, d *questionTrial) {
		hook := d.asks("q")
		d.toolRan(d.who, "Read")
		d.toolRan(claude(2), askTool)
		d.wants("another tool and another Claude", "q", wire.QuestionOpen)
		d.toolRan(d.who, askTool)
		d.wantOver("answered in the terminal", "q", hook)
		wantError(t, "a late answer", <-d.picks("q", 1), "is over")
		d.confirm("q")
		d.wantOver("a hook that comes back", "q", d.holds(t.Context(), "q", time.Now().Unix()))
	})
	inQuestionTrial(t, "the terminal while the answer is on its way", func(t *testing.T, d *questionTrial) {
		d.asks("q")
		sent := d.picks("q", 1)
		d.toolRan(d.who, askTool)
		wantError(t, "the answer", <-sent, "ended in Claude's own pane")
	})
}

func TestAskForThePanels(t *testing.T) {
	inQuestionTrial(t, "each change", func(t *testing.T, d *questionTrial) {
		changes := 0
		go d.watch(t.Context(), func() { changes++ })
		synctest.Wait()
		wants := func(what, id string) {
			t.Helper()
			synctest.Wait()
			got := ""
			if ask, texts := d.ask(d.who); ask != nil {
				got = ask.ID
				if ask.Count != 1 || len(texts) != 1 || texts[0] != "Which colour?" {
					t.Errorf("%s: %+v, %q", what, ask, texts)
				}
			}
			if got != id || changes == 0 {
				t.Errorf("%s: %q after %d changes, want %q", what, got, changes, id)
			}
			changes = 0
		}
		ctx, cancel := context.WithCancel(t.Context())
		d.holds(ctx, "q", time.Now().Unix())
		wants("held", "q")
		if ask, _ := d.ask(claude(2)); ask != nil {
			t.Errorf("another process has %+v", ask)
		}
		cancel()
		time.Sleep(d.limit + 2*time.Second)
		wants("without its hook", "")
		d.asks("q")
		wants("its hook is back", "q")
		sent := d.picks("q", 1)
		wants("the answer is on its way", "q")
		d.confirm("q")
		uiMust(t, <-sent)
		wants("answered", "")
		d.asks("next")
		wants("a newer one", "next")
		d.toolRan(d.who, askTool)
		wants("answered in the terminal", "")
	})
	var none *questions
	if ask, texts := none.ask(claude(1)); ask != nil || texts != nil {
		t.Errorf("without questions: %+v, %q", ask, texts)
	}
}

func TestAnswerWithoutConfirmation(t *testing.T) {
	inQuestionTrial(t, "the hook is gone", func(t *testing.T, d *questionTrial) {
		d.asks("q")
		start := time.Now()
		wantError(t, "the answer", <-d.picks("q", 1), "in time")
		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("it took %v", took)
		}
		time.Sleep(2 * time.Second)
		d.wants("without a hook", "q", wire.QuestionOver)
		wantError(t, "another answer", <-d.picks("q", 1), "is over")

		hook := d.asks("q")
		d.wants("the hook is back", "q", wire.QuestionOpen)
		sent := d.picks("q", 2)
		if got := <-hook; got.Answers["Which colour?"] != "Blue" {
			t.Errorf("the hook got %+v", got)
		}
		d.confirm("q")
		uiMust(t, <-sent)
	})
	inQuestionTrial(t, "the connection is lost", func(t *testing.T, d *questionTrial) {
		ctx, cancel := context.WithCancel(t.Context())
		d.holds(ctx, "q", time.Now().Unix())
		cancel()
		time.Sleep(time.Second)
		d.wants("for a moment", "q", wire.QuestionOpen)
		sent := d.picks("q", 1)
		if got := <-d.asks("q"); got.Answers["Which colour?"] != "Red" {
			t.Errorf("the hook that came back got %+v", got)
		}
		d.confirm("q")
		uiMust(t, <-sent)
	})
}

func TestTranscriptEndsAQuestion(t *testing.T) {
	const soon = 1100 * time.Millisecond
	inQuestionTrial(t, "Esc", func(_ *testing.T, d *questionTrial) {
		hook := d.asks("q")
		time.Sleep(soon)
		d.wants("not in the transcript yet", "q", wire.QuestionOpen)
		d.records(callOf("a", plainColour))
		time.Sleep(soon)
		d.wants("in the transcript", "q", wire.QuestionOpen)
		d.records(`"type":"attachment","attachment":{"type":"queued_command","prompt":"and the door"}`)
		time.Sleep(soon)
		d.wants("a queued prompt", "q", wire.QuestionOpen)
		d.records(resultOf("a"), interrupts)
		time.Sleep(soon)
		d.wantOver("Esc", "q", hook)
	})
	inQuestionTrial(t, "answered before the first look", func(_ *testing.T, d *questionTrial) {
		hook := d.asks("q")
		time.Sleep(500 * time.Millisecond)
		d.records(callOf("a", plainColour), resultOf("a"))
		time.Sleep(700 * time.Millisecond)
		d.wantOver("the turn goes on", "q", hook)
	})
	inQuestionTrial(t, "other or earlier calls", func(_ *testing.T, d *questionTrial) {
		d.records(callOf("a", plainColour), resultOf("a"))
		time.Sleep(soon)
		d.asks("q")
		time.Sleep(soon)
		d.wants("the same texts before it", "q", wire.QuestionOpen)
		d.records(callOf("b", asksColour), resultOf("b"))
		time.Sleep(soon)
		d.wants("other texts after it", "q", wire.QuestionOpen)
	})
	inQuestionTrial(t, "Esc in the second of the question", func(_ *testing.T, d *questionTrial) {
		hook := d.asks("q")
		d.records(callOf("a", plainColour), resultOf("a"), interrupts)
		time.Sleep(soon)
		d.wantOver("Esc", "q", hook)
	})
	inQuestionTrial(t, "Esc without a result before the first look", func(_ *testing.T, d *questionTrial) {
		hook := d.asks("q")
		d.records(callOf("a", plainColour), interrupts)
		time.Sleep(soon)
		d.wantOver("Esc", "q", hook)
	})
	inQuestionTrial(t, "asked after an earlier Esc", func(_ *testing.T, d *questionTrial) {
		d.records(callOf("a", plainColour), interrupts)
		time.Sleep(5 * time.Second)
		d.asks("q")
		time.Sleep(soon)
		d.wants("not in the transcript yet", "q", wire.QuestionOpen)
	})
	inQuestionTrial(t, "over while the daemon was away", func(_ *testing.T, d *questionTrial) {
		asked := time.Now().Unix()
		d.records(callOf("a", plainColour))
		time.Sleep(5 * time.Second)
		d.records(resultOf("a"), `"type":"user","message":{"content":"go on"}`)
		time.Sleep(5 * time.Second)
		hook := d.holds(d.t.Context(), "q", asked)
		time.Sleep(soon)
		d.wantOver("a later prompt", "q", hook)
	})
	inQuestionTrial(t, "asked after the end of a turn", func(_ *testing.T, d *questionTrial) {
		d.records(endsTurn)
		time.Sleep(5 * time.Second)
		hook := d.asks("q")
		time.Sleep(soon)
		d.wants("not in the transcript yet", "q", wire.QuestionOpen)
		d.records(callOf("a", plainColour))
		time.Sleep(soon)
		d.wants("in the transcript", "q", wire.QuestionOpen)
		d.records(callOf("b", asksColour))
		time.Sleep(soon)
		d.wants("another call", "q", wire.QuestionOpen)
		d.records(`"type":"user","message":{"content":"stop"}`)
		time.Sleep(soon)
		d.wantOver("a new prompt", "q", hook)
	})
	inQuestionTrial(t, "the end of the turn", func(_ *testing.T, d *questionTrial) {
		hook := d.asks("q")
		d.records(callOf("a", plainColour))
		time.Sleep(soon)
		d.records(interrupts)
		time.Sleep(soon)
		d.wantOver("without a result of the call", "q", hook)
	})
}

func TestNewerQuestion(t *testing.T) {
	inQuestionTrial(t, "one after the other", func(t *testing.T, d *questionTrial) {
		first := d.asks("one")
		time.Sleep(time.Second)
		second := d.asks("two")
		d.wantOver("replaced", "one", first)
		d.wants("the newer one", "two", wire.QuestionOpen)
		d.wantOver("the old hook comes back", "one", d.holds(t.Context(), "one", time.Now().Unix()-1))
		d.wants("still", "two", wire.QuestionOpen)
		select {
		case got := <-second:
			t.Errorf("the newer hook got %+v", got)
		default:
		}
	})
	inQuestionTrial(t, "answered before its hook came back", func(_ *testing.T, d *questionTrial) {
		asked := time.Now().Unix()
		time.Sleep(3 * time.Second)
		d.toolRan(d.who, askTool)
		time.Sleep(time.Second)
		d.wantOver("the old one", "old", d.holds(d.t.Context(), "old", asked))
		d.wantOver("one of the same second", "late", d.holds(d.t.Context(), "late", asked+3))
		d.asks("new")
		d.wants("the next one", "new", wire.QuestionOpen)
	})
}

func TestQuestionOfAnEndedClaude(t *testing.T) {
	inQuestionTrial(t, "ended", func(t *testing.T, d *questionTrial) {
		d.who.Agent.PID = 1 << 30 // over the highest PID
		d.wantOver("its process is gone", "q", d.asks("q"))
		d.who = claude(1)
		d.asks("next")
		if len(d.held) != 1 {
			t.Errorf("%d are kept", len(d.held))
		}
	})
}

func TestShowQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newQuestions(nil, nil)
		if _, err := q.show("q"); err == nil {
			t.Error("a daemon that has just started knows that the question is over")
		}
		time.Sleep(10 * time.Second)
		if got, err := q.show("q"); err != nil || got.State != wire.QuestionOver {
			t.Errorf("an unknown one: %+v, %v", got, err)
		}
		q.held[claude(1)] = &question{id: "q", texts: asksColour, state: wire.QuestionOpen}
		got, err := q.show("q")
		uiMust(t, err)
		if one := got.Questions[0]; one.Text != "Which colour? " || one.Options[0] != (wire.QuestionOption{Label: "Red (Recommended)", Description: "warm"}) {
			t.Errorf("shown %+v", one)
		}
		q.held[claude(2)] = &question{id: "free", texts: []wire.Question{{Text: "Why?"}}, state: wire.QuestionOpen}
		got, err = q.show("free")
		uiMust(t, err)
		if raw, err := json.Marshal(got); err != nil || !strings.Contains(string(raw), `"options":[]`) {
			t.Errorf("without options: %s, %v", raw, err)
		}
		answers, err := answersTo(asksColour, []wire.QuestionPick{{Options: []int{1}}})
		uiMust(t, err)
		if want := map[string]string{"Which\x1b[31m colour?\n": "Red\x1b[0m (Recommended)"}; !maps.Equal(answers, want) {
			t.Errorf("the answers are %q, want %q", answers, want)
		}
	})
}

func TestAnswersTo(t *testing.T) {
	options := []wire.QuestionOption{{Label: "Apple"}, {Label: "Plum"}, {Label: "Fig"}}
	asked := []wire.Question{{Text: "Which?", MultiSelect: true, Options: options}, {Text: "When?", Options: options}}
	one := wire.QuestionPick{Options: []int{1}}
	got, err := answersTo(asked, []wire.QuestionPick{{Options: []int{2, 1, 2}}, {Text: " in\r\nMay\x1b[31m "}})
	if want := map[string]string{"Which?": "Apple, Plum", "When?": "in\nMay"}; err != nil || !maps.Equal(got, want) {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
	for what, c := range map[string]struct {
		picks []wire.QuestionPick
		want  string
	}{
		"one is missing":              {[]wire.QuestionPick{one}, "2 questions, but 1"},
		"an empty one":                {[]wire.QuestionPick{one, {}}, "question 2 needs either"},
		"a blank text":                {[]wire.QuestionPick{{Text: " \x1b[0m\n"}, one}, "question 1 needs either"},
		"both":                        {[]wire.QuestionPick{one, {Options: []int{1}, Text: "x"}}, "question 2 needs either"},
		"two of a single choice":      {[]wire.QuestionPick{one, {Options: []int{1, 2}}}, "question 2 takes only one"},
		"a place over the last":       {[]wire.QuestionPick{{Options: []int{1, 4}}, one}, "question 1 has no option 4"},
		"a place below the first":     {[]wire.QuestionPick{{Options: []int{0}}, one}, "question 1 has no option 0"},
		"a single choice's bad place": {[]wire.QuestionPick{one, {Options: []int{-1}}}, "question 2 has no option -1"},
	} {
		if got, err := answersTo(asked, c.picks); got != nil {
			t.Errorf("%s gives %q", what, got)
		} else {
			wantError(t, what, err, c.want)
		}
	}
}

// serves puts the questions of a new daemon on a socket, as Run does.
func (d *routineTrial) serves() (q *questions, stop func()) {
	d.t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, in := newServer("1", log), newInbox()
	q = newQuestions(nil, d.model.status)
	q.handle(s, d.talk, d.r.asAgent)
	q.handleAsk(s, d.h, d.r.asAgent)
	in.toolRan = q.toolRan
	in.handle(s, d.model.status, nil)
	d.socket = filepath.Join(d.p.State, "question.sock")
	listener, err := listen(d.socket)
	uiMust(d.t, err)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() { defer close(served); _ = s.serve(ctx, listener) }()
	stop = func() { cancel(); <-served }
	d.t.Cleanup(stop)
	return q, stop
}

func TestQuestionMethods(t *testing.T) {
	d := newRoutineTrial(t)
	_, stop := d.serves()
	call := wire.HookCall{Agent: "claude", PID: os.Getpid(), Started: 5, Event: "question"}
	asked := wire.HookQuestion{HookCall: call, ID: "q", Questions: asksColour}
	type held struct {
		wire.HookAnswers
		err error
	}
	opens := func(method string, params any) <-chan held {
		c, got := hook(t, d.socket, d.claude.block), make(chan held, 1)
		go func() {
			var h held
			h.err = c.Call(testContext(t), method, params, &h.HookAnswers)
			got <- h
		}()
		return got
	}
	state := func(id string) string {
		var shown wire.QuestionShown
		if err := d.asks(d.shell, wire.MethodQuestionShow, wire.QuestionName{ID: id}, &shown); err != nil {
			return err.Error()
		}
		return shown.State
	}
	open := func() bool { return state("q") == wire.QuestionOpen }

	for what, bad := range map[string]wire.HookQuestion{
		"no ID":    {HookCall: call, Questions: asksColour},
		"no texts": {HookCall: call, ID: "q"},
		"a blank":  {HookCall: call, ID: "q", Questions: []wire.Question{{}}},
		"no agent": {ID: "q", Questions: asksColour},
	} {
		wantRefused(t, what, result(t, what, opens(wire.MethodHookQuestion, bad)).err, wire.CodeBadParams, "")
	}
	wantRefused(t, "show without an ID", d.asks(d.shell, wire.MethodQuestionShow, nil, nil), wire.CodeBadParams, "")

	first := opens(wire.MethodHookQuestion, asked)
	eventually(t, "the question", open)
	stop()
	if got := result(t, "the end of the daemon", first); got.err == nil {
		t.Errorf("the daemon stopped, but the hook got %+v", got)
	}

	for _, waitFirst := range []bool{true, false} {
		q, stop := d.serves()
		var again <-chan held
		if waitFirst {
			opens(wire.MethodHookWait, call)
			again = opens(wire.MethodHookQuestion, asked)
			eventually(t, "the question again", open)
		} else {
			again = opens(wire.MethodHookQuestion, asked)
			eventually(t, "the question again", open)
			opens(wire.MethodHookWait, call)
		}
		uiMust(t, hook(t, d.socket, d.claude.block).Call(testContext(t), wire.MethodHookClaim,
			wire.HookCall{Agent: "claude", PID: call.PID, Started: 5, Event: "post-tool", Tool: "Bash"}, nil))
		if !open() {
			t.Error("the tool or the wait ended the question")
		}

		answer := wire.QuestionAnswer{QuestionName: wire.QuestionName{ID: "q"}, Answers: []wire.QuestionPick{{Options: []int{1}}}}
		wantRefused(t, "from an agent", d.asks(d.claude, wire.MethodQuestionAnswer, answer, nil), wire.CodeFailed, "only the user")
		wantRefused(t, "from under an agent", d.asks(talkPane{"", 102}, wire.MethodQuestionAnswer, answer, nil), wire.CodeFailed, "only the user")
		wantRefused(t, "an unknown ID", d.asks(d.shell, wire.MethodQuestionAnswer, wire.QuestionAnswer{}, nil), wire.CodeFailed, "is over")

		if !waitFirst {
			uiMust(t, hook(t, d.socket, d.claude.block).Call(testContext(t), wire.MethodHookClaim,
				wire.HookCall{Agent: "claude", PID: call.PID, Started: 5, Event: "post-tool", Tool: askTool}, nil))
			if got := result(t, "the terminal's answer", again); got.err != nil || !got.Over || state("q") != wire.QuestionOver {
				t.Errorf("after an answer in the terminal the hook got %+v, and it is %s", got, state("q"))
			}
			stop()
			continue
		}
		sent := make(chan error, 2)
		for range 2 { // two at once, of which one wins
			c := hook(t, d.socket, d.shell.block)
			go func() { sent <- c.Call(testContext(t), wire.MethodQuestionAnswer, answer, nil) }()
		}
		if got := result(t, "the answer", again); got.err != nil || got.Answers[asksColour[0].Text] != "Red\x1b[0m (Recommended)" {
			t.Errorf("the hook got %+v", got)
		}
		wantRefused(t, "the second answer", result(t, "the second answer", sent), wire.CodeFailed, "on its way")
		uiMust(t, d.asks(d.shell, wire.MethodHookQuestionDone, wire.HookQuestionDone{ID: "q"}, nil))
		uiMust(t, result(t, "the first answer", sent))
		if state("q") != wire.QuestionAnswered {
			t.Errorf("it is %s", state("q"))
		}

		q.processes = func(context.Context, int) (map[int]agent.Process, error) {
			return map[int]agent.Process{7: {Started: 70}}, nil
		}
		if got := q.startOf(t.Context(), 7); got != 70 {
			t.Errorf("the hook started at %d", got)
		}
		q.processes = func(context.Context, int) (map[int]agent.Process, error) { return nil, errors.New("no ps") }
		if got := time.Now().Unix() - q.startOf(t.Context(), 7); got < 0 || got > 5 {
			t.Errorf("without ps the start is %d seconds ago", got)
		}
		stop()
	}
}
