package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// askTool is Claude's tool that asks the user.
const askTool = "AskUserQuestion"

var errQuestionOver = errors.New("this question is over, so nothing was sent")

// questions has the last question of each Claude process, which its hook holds open. They
// are private, so they never go into a log.
type questions struct {
	files     agentFiles
	status    func() wire.Status
	processes func(context.Context, int) (map[int]agent.Process, error)
	limit     time.Duration // for a hook to confirm an answer, or to come back
	every     time.Duration // between two looks at the transcripts
	began     time.Time
	woken     chan struct{}
	auto      *autopilot // nil in most tests

	mu   sync.Mutex
	held map[process]*question
	news chan struct{} // closed at the next change

	read map[*question]*reading // only for the goroutine of run
}

type question struct {
	id    string
	asked int64 // when its hook started, in seconds since 1970
	texts []wire.Question
	state string // a wire.Question… state

	hooks int       // that hold it now: none for a moment after a lost connection
	left  time.Time // when the last one went
	lost  bool      // none came back in time. One that still does opens it again

	sent *sent // the latest answers, or nil

	clock *clock // Autopilot's, or nil
	users bool   // it's the user's, so Autopilot doesn't answer
	away  bool   // its pane was without the focus at the last look
}

// sent is the answers on their way to a question's hook.
type sent struct {
	answers map[string]string
	until   time.Time // when they end without a confirmation
	auto    bool      // from Autopilot, which gives them only once
}

func newQuestions(files agentFiles, status func() wire.Status) *questions {
	return &questions{
		files: files, status: status, processes: agent.Processes, limit: 10 * time.Second, every: readIdle, began: time.Now(),
		woken: make(chan struct{}, 1), held: map[process]*question{}, news: make(chan struct{}), read: map[*question]*reading{},
	}
}

// handle adds the methods. asAgent names the agent that calls, or is empty for the user.
func (q *questions) handle(s *server, t *talk, asAgent func(context.Context, talker) (string, error)) {
	s.handleClient(wire.MethodHookQuestion, func(ctx context.Context, c *client, params json.RawMessage) (any, *wire.Error) {
		who, _, failed := hookCall(c.hello, params)
		if failed != nil {
			return nil, failed
		}
		var p wire.HookQuestion
		if json.Unmarshal(params, &p) != nil || p.ID == "" || len(p.Questions) == 0 ||
			slices.ContainsFunc(p.Questions, func(one wire.Question) bool { return one.Text == "" }) {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a question needs its ID and its texts"}
		}
		got, err := q.hold(ctx, who, p, q.startOf(ctx, c.pid))
		if err != nil {
			return nil, &wire.Error{Code: "stopping", Message: "the daemon is stopping"}
		}
		return got, nil
	})
	s.handle(wire.MethodHookQuestionDone, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.HookQuestionDone
		if json.Unmarshal(params, &p) != nil || p.ID == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "a confirmation needs the question's ID"}
		}
		q.confirm(p.ID)
		return nil, nil
	})
	s.handle(wire.MethodQuestionShow, func(_ context.Context, _ wire.Hello, params json.RawMessage) (any, *wire.Error) {
		var p wire.QuestionName
		if json.Unmarshal(params, &p) != nil || p.ID == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "the question's ID is needed"}
		}
		shown, err := q.show(p.ID)
		if err != nil {
			return nil, &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
		return shown, nil
	})
	t.serve(s, map[string]talkMethod{
		wire.MethodQuestionAnswer: taking(func(ctx context.Context, who talker, p wire.QuestionAnswer) (any, error) {
			if err := notAnAgent(ctx, asAgent, who, "only the user may answer this question, so nothing was sent"); err != nil {
				return nil, err
			}
			return nil, q.answer(ctx, p)
		}),
	})
}

// notAnAgent refuses an agent that calls, for this reason.
func notAnAgent(ctx context.Context, asAgent func(context.Context, talker) (string, error), who talker, why string) error {
	by, err := asAgent(ctx, who)
	if err == nil && by != "" {
		err = errors.New(why)
	}
	return err
}

// startOf is when a hook's process started. That tells which of two questions is the newer
// one, also after a restart of the daemon, when the hooks come back in any order.
func (q *questions) startOf(ctx context.Context, pid int) int64 {
	if pid > 0 {
		if running, err := q.processes(ctx, pid); err == nil && running[pid].Started != 0 {
			return running[pid].Started
		}
	}
	return time.Now().Unix()
}

// tell needs the lock.
func (q *questions) tell() {
	close(q.news)
	q.news = make(chan struct{})
}

func (q *questions) next() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.news
}

// watch calls changed after each change, until ctx ends.
func (q *questions) watch(ctx context.Context, changed func()) {
	for news := q.next(); ; {
		select {
		case <-ctx.Done():
			return
		case <-news:
			news = q.next() // before the call, so that no change is missed
			changed()
		}
	}
}

// ask is the open question of this process for the panels, with the texts of all its
// questions as they came, or nil. A nil q has none.
func (q *questions) ask(who process) (*sessiontab.Ask, []string) {
	if q == nil {
		return nil, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	one := q.held[who]
	if one == nil || one.state != wire.QuestionOpen || one.lost {
		return nil, nil
	}
	var texts []string
	for _, text := range one.texts {
		texts = append(texts, text.Text)
	}
	ask := sessiontab.NewAsk(one.id, texts)
	if one.clock != nil {
		ask.SetClock(one.clock.ends, one.clock.inShort())
	}
	return ask, texts
}

// hold keeps the question until it has an answer or is over, or ctx ends.
func (q *questions) hold(ctx context.Context, who process, p wire.HookQuestion, asked int64) (wire.HookAnswers, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	one := q.held[who]
	if one == nil || one.id != p.ID {
		// The one without an ID is over since then, see toolRan.
		if one != nil && (asked < one.asked || one.id == "" && asked == one.asked) {
			return wire.HookAnswers{Over: true}, nil
		}
		maps.DeleteFunc(q.held, func(p process, _ *question) bool { return ended(p) })
		if one != nil {
			q.end(one)
		}
		one = &question{id: p.ID, asked: asked, texts: p.Questions, state: wire.QuestionOpen}
		q.held[who] = one
		q.lookAtFocus()
	}
	one.hooks++
	one.lost = false
	defer func() { one.hooks, one.left = one.hooks-1, time.Now() }()
	q.tell()
	wake(q.woken)
	for {
		switch {
		case ctx.Err() != nil:
			return wire.HookAnswers{}, ctx.Err()
		case one.state != wire.QuestionOpen:
			return wire.HookAnswers{Over: true}, nil
		case one.sent != nil && time.Now().Before(one.sent.until):
			if !one.sent.auto || q.stillAllowed(who, one) {
				return wire.HookAnswers{Answers: one.sent.answers}, nil
			}
			// A hook that asks doesn't have them, so the user can answer at once.
			one.sent, one.users = nil, true
			q.tell()
		}
		news := q.news
		q.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-news:
		}
		q.mu.Lock()
	}
}

func ended(p process) bool { return errors.Is(syscall.Kill(p.Agent.PID, 0), syscall.ESRCH) }

// end needs the lock.
func (q *questions) end(one *question) {
	if one.state == wire.QuestionOpen {
		one.state = wire.QuestionOver
		q.tell()
	}
}

// confirm also counts after the answer's time is up, since Claude has it.
func (q *questions) confirm(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if one := q.find(id); one != nil && one.state == wire.QuestionOpen && one.sent != nil {
		one.state = wire.QuestionAnswered
		q.tell()
	}
}

// find needs the lock.
func (q *questions) find(id string) *question {
	for _, one := range q.held {
		if one.id == id {
			return one
		}
	}
	return nil
}

// toolRan ends the question that the user answered in Claude's own dialog.
func (q *questions) toolRan(who process, tool string) {
	if tool != askTool || who.Agent.Kind != agent.Claude {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if one := q.held[who]; one != nil {
		q.end(one)
		return
	}
	// After a restart of the daemon its hook may still come back.
	q.held[who] = &question{asked: time.Now().Unix(), state: wire.QuestionOver}
}

func (q *questions) show(id string) (wire.QuestionShown, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	shown := wire.QuestionShown{ID: id, State: wire.QuestionOver}
	one := q.find(id)
	if one == nil {
		if time.Since(q.began) < q.limit {
			return shown, errors.New("the daemon has just started and doesn't know this question yet, so try again")
		}
		return shown, nil
	}
	if !one.lost {
		shown.State = one.state
	}
	for _, text := range one.texts {
		text.Header, text.Text = ui.Clean(text.Header), ui.Clean(text.Text)
		text.Options = append([]wire.QuestionOption{}, text.Options...) // never null, which the float can't read
		for i, o := range text.Options {
			text.Options[i] = wire.QuestionOption{Label: ui.Clean(o.Label), Description: ui.Clean(o.Description)}
		}
		shown.Questions = append(shown.Questions, text)
	}
	return shown, nil
}

// answer returns once the question's hook has passed the user's answers on.
func (q *questions) answer(ctx context.Context, p wire.QuestionAnswer) error {
	q.mu.Lock()
	one := q.find(p.ID)
	q.mu.Unlock()
	if one == nil {
		return errQuestionOver
	}
	answers, err := answersTo(one.texts, p.Answers)
	if err != nil {
		return err
	}
	q.mu.Lock()
	mine, err := q.send(one, answers, false)
	q.mu.Unlock()
	if err != nil {
		return err
	}
	return q.arrives(ctx, one, mine)
}

// answersTo gives the answers by the questions' texts, with the labels as Claude wrote them.
func answersTo(asked []wire.Question, picks []wire.QuestionPick) (map[string]string, error) {
	if len(picks) != len(asked) {
		return nil, fmt.Errorf("there are %d questions, but %d are answered", len(asked), len(picks))
	}
	answers := map[string]string{}
	for i, pick := range picks {
		one, text := asked[i], strings.TrimSpace(hub.Plain(pick.Text))
		switch {
		case (text == "") == (len(pick.Options) == 0):
			return nil, fmt.Errorf("question %d needs either options or a text", i+1)
		case len(pick.Options) > 1 && !one.MultiSelect:
			return nil, fmt.Errorf("question %d takes only one option", i+1)
		}
		var labels []string
		for _, place := range slices.Compact(slices.Sorted(slices.Values(pick.Options))) {
			if place < 1 || place > len(one.Options) {
				return nil, fmt.Errorf("question %d has no option %d", i+1, place)
			}
			labels = append(labels, one.Options[place-1].Label)
		}
		if labels != nil {
			text = strings.Join(labels, ", ")
		}
		answers[one.Text] = text
	}
	return answers, nil
}

// send needs the lock. auto is for Autopilot's answers.
func (q *questions) send(one *question, answers map[string]string, auto bool) (*sent, error) {
	switch {
	case one.state == wire.QuestionAnswered:
		return nil, errors.New("this question is answered already, so nothing was sent")
	case one.state == wire.QuestionOver || one.lost:
		return nil, errQuestionOver
	case one.sent != nil && time.Now().Before(one.sent.until):
		return nil, errors.New("another answer to this question is on its way, so nothing was sent")
	}
	one.sent = &sent{answers: answers, until: time.Now().Add(q.limit), auto: auto}
	one.users, one.clock = one.users || !auto, nil
	q.tell()
	return one.sent, nil
}

// arrives waits until the hook has passed on these answers.
func (q *questions) arrives(ctx context.Context, one *question, mine *sent) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	timer, timeUp := time.After(q.limit), false
	for {
		switch {
		case one.state == wire.QuestionAnswered && one.sent == mine:
			return nil
		case one.state == wire.QuestionOver:
			return errors.New("the question ended in Claude's own pane before this answer came")
		case timeUp || one.sent != mine:
			return errors.New("the answer didn't reach Claude in time. Try again, or answer in its pane")
		}
		news := q.news
		q.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-news:
		case <-timer:
			timeUp = true
		}
		q.mu.Lock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// run ends the questions of which only a transcript or the end of a process tells, and
// has Autopilot's clocks.
func (q *questions) run(ctx context.Context) {
	for ctx.Err() == nil {
		var next <-chan time.Time
		if open := q.look(ctx); len(open) > 0 {
			next = time.After(q.clocks(ctx, open))
		}
		select {
		case <-ctx.Done():
		case <-q.woken:
		case <-next:
		}
	}
}

// look gives the open questions, for which the next look is needed, with whether the
// transcript could be read and doesn't tell that they are over.
func (q *questions) look(ctx context.Context) map[*question]bool {
	open := map[*question]process{}
	q.mu.Lock()
	for who, one := range q.held {
		switch {
		case one.state != wire.QuestionOpen || one.lost:
		case ended(who):
			q.end(one)
		case one.hooks == 0 && time.Since(one.left) >= q.limit:
			one.lost = true
			q.tell()
		default:
			open[one] = who
		}
	}
	q.mu.Unlock()
	maps.DeleteFunc(q.read, func(one *question, _ *reading) bool { _, still := open[one]; return !still })
	looked := map[*question]bool{}
	for one, who := range open {
		r := q.read[one]
		if r == nil {
			r = &reading{}
			q.read[one] = r
		}
		read := r.read(ctx, q.transcriptOf(ctx, who))
		over := read && r.over(one)
		looked[one] = read && !over // Claude writes a question's call only with its answer, so it may be missing
		if over {
			q.mu.Lock()
			q.end(one)
			q.mu.Unlock()
		}
	}
	return looked
}

// transcriptOf is empty when it isn't known.
func (q *questions) transcriptOf(ctx context.Context, who process) string {
	ctx, cancel := context.WithTimeout(ctx, sourceLimit)
	defer cancel()
	pane := wire.AgentPane{BlockID: who.Block, Agent: string(who.Agent.Kind), PID: who.Agent.PID, Started: who.Agent.Started}
	agents := q.status().Agents
	if i := slices.IndexFunc(agents, func(a wire.AgentPane) bool { return processIn(a) == who }); i >= 0 {
		pane = agents[i]
	}
	if found := q.files.session(ctx, pane); found != nil {
		return found.Transcript
	}
	return ""
}

// reading is what the transcript tells about a held question.
type reading struct {
	path   string
	reader *transcript.Reader
	seen   *transcript.State // the one that had the question open, or nil
	turn   *int64            // its Turn.MS then: a notice can wake Claude after the end of a turn
}

// read is false while the transcript can't be read to its end.
func (r *reading) read(ctx context.Context, path string) bool {
	if path != "" && path != r.path {
		r.path, r.reader = path, transcript.NewReader(path, string(agent.Claude))
	}
	for r.reader != nil && ctx.Err() == nil {
		left, err := r.reader.Read()
		if err != nil {
			return false
		}
		if left <= 0 {
			return true
		}
	}
	return false
}

// over compares times only for a question that the transcript doesn't have open and never
// had: it isn't there yet, or it ended before the first look.
func (r *reading) over(one *question) bool {
	state := r.reader.State
	turn := state.Turn
	switch {
	case !isOpen(state, one.texts):
		at, _ := time.Parse(time.RFC3339, state.At)
		return r.seen != nil || state.LastAsked.Done >= one.asked && sameTexts(state.LastAsked.Questions, one.texts) ||
			turn.At > one.asked || turn.MS != nil && at.Unix() > one.asked ||
			turn.Stopped && turn.At+*turn.MS/1000 >= one.asked // also after Esc in the same second
	case r.seen != state:
		r.seen, r.turn = state, turn.MS
		return false
	}
	return turn.MS != nil && turn.MS != r.turn
}

func isOpen(state *transcript.State, asked []wire.Question) bool {
	for id := range state.Waiting {
		tool := state.Tools[id]
		if tool.Name == askTool && sameTexts(tool.Input.Questions, asked) {
			return true
		}
	}
	return false
}

func sameTexts(call []transcript.Question, asked []wire.Question) bool {
	return slices.EqualFunc(call, asked, func(a transcript.Question, b wire.Question) bool { return a.Question == b.Text })
}
