package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	recommendedMark = "(Recommended)" // Claude's own, at the end of an option's label

	decideYourself = "Autopilot answers here, and the user hasn't seen this question. Decide it yourself, and say in one " +
		"sentence what you chose and why. This approves no merge, push, post, delete, release or deploy, nor anything " +
		"else that needs the user's yes."
	decidesItself = "decides itself" // decideYourself for the panels

	clockGap = 10 * time.Second // of wall clock between two looks, after which the clocks start again

	maxGiven = 50 // the answers kept of each agent, the latest
)

// autopilot answers a held question with what Claude recommends once its clock runs out.
// The lock of the questions also guards it.
type autopilot struct {
	settings *settings
	ui       *uiState
	log      *slog.Logger
	wall     func() time.Time // also goes on while the Mac sleeps, unlike Go's own
	looked   time.Time
	given    map[process][]sessiontab.Given
}

// clock never changes once it runs.
type clock struct {
	wait    config.Seconds
	ends    time.Time
	answers map[string]string
	short   []string // the answer to each question for the panels, not masked
}

// inShort is the answers to all the questions in one text.
func (c *clock) inShort() string {
	if c.short[0] == decidesItself {
		return decidesItself // which then counts for all of them
	}
	return strings.Join(c.short, "; ")
}

func newAutopilot(s *settings, ui *uiState, log *slog.Logger) *autopilot {
	return &autopilot{
		settings: s, ui: ui, log: log, given: map[process][]sessiontab.Given{},
		wall: func() time.Time { return time.Now().Round(0) },
	}
}

// autopilotShown is what the panels show of an agent's Autopilot.
type autopilotShown struct {
	on    bool
	given []sessiontab.Given
}

// autopilotOf is off for a nil q.
func (q *questions) autopilotOf(who process) autopilotShown {
	if q == nil || q.auto == nil {
		return autopilotShown{}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	shown := autopilotShown{given: slices.Clone(q.auto.given[who])}
	_, shown.on = q.autopilotOn(who)
	return shown
}

func (q *questions) handleAutopilot(s *server, t *talk, asAgent func(context.Context, talker) (string, error)) {
	userOnly := func(ctx context.Context, who talker) error {
		return notAnAgent(ctx, asAgent, who, "only the user may change Autopilot, so nothing was changed")
	}
	t.serve(s, map[string]talkMethod{
		wire.MethodQuestionAutopilot: taking(func(ctx context.Context, who talker, p wire.QuestionAutopilot) (any, error) {
			if err := userOnly(ctx, who); err != nil {
				return nil, err
			}
			return nil, q.userSwitches(p)
		}),
		wire.MethodAutopilotAllowed: taking(func(ctx context.Context, who talker, _ struct{}) (any, error) {
			return nil, userOnly(ctx, who)
		}),
	})
}

func (q *questions) userSwitches(p wire.QuestionAutopilot) error {
	status := q.status()
	if status.Rex.InstanceID == "" {
		return errNoRex
	}
	i := slices.IndexFunc(status.Agents, func(a wire.AgentPane) bool { return a.BlockID == p.Agent })
	if i < 0 {
		return errNoAgentPane
	}
	who := processIn(status.Agents[i])
	if who.Agent.Kind != agent.Claude {
		return fmt.Errorf("only Claude can be on Autopilot, and this agent is %s", who.Agent.Kind)
	}
	q.auto.settings.load() // the user may have edited the file
	on := !q.autopilotOf(who).on
	if p.On != nil {
		on = *p.On
	}
	if _, err := q.auto.settings.autopilot(); on && err != nil {
		return fmt.Errorf("the settings file has an error, and Autopilot stays off until that is fixed: %w", err)
	}
	return q.switchAutopilot(who, on)
}

// switchAutopilot saves the user's switch for this agent.
func (q *questions) switchAutopilot(who process, on bool) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	instance := q.status().Rex.InstanceID
	if instance == "" {
		return errNoRex
	}
	err := q.auto.ui.setAutopilot(instance, who, on)
	if one := q.held[who]; one != nil && !on {
		one.clock = nil
	}
	q.tell()
	wake(q.woken)
	return err
}

// autopilotOn needs the lock. Nobody can tell what a broken settings file means, so with
// one Autopilot is off, also for an agent that the user switched on.
func (q *questions) autopilotOn(who process) (config.Seconds, bool) {
	if who.Agent.Kind != agent.Claude {
		return 0, false
	}
	set, err := q.auto.settings.autopilot()
	if err != nil {
		return 0, false
	}
	on, switched := q.auto.ui.autopilot(q.status().Rex.InstanceID, who)
	return set.Seconds, on || !switched && set.All
}

// clockFor needs the lock. It is how long the question waits for the user, and false when
// Autopilot must not answer it.
func (q *questions) clockFor(who process, one *question) (config.Seconds, bool) {
	if one.state != wire.QuestionOpen || one.lost || one.hooks == 0 || one.users || one.sent != nil {
		return 0, false
	}
	return q.autopilotMay(who)
}

// autopilotMay needs the lock. Without Rex, nobody can tell whether the user came to the pane.
func (q *questions) autopilotMay(who process) (config.Seconds, bool) {
	status := q.status()
	if !status.Rex.Connected || !slices.ContainsFunc(status.Agents, func(a wire.AgentPane) bool { return processIn(a) == who }) {
		return 0, false
	}
	return q.autopilotOn(who)
}

// stillAllowed needs the lock. It tells whether Autopilot's answers may still go to the
// hook, which could have been away since they were sent.
func (q *questions) stillAllowed(who process, one *question) bool {
	q.auto.settings.load() // the user may have edited the file
	q.lookAtFocus()
	_, may := q.autopilotMay(who)
	return may && !one.users
}

// clocks starts and stops the clocks, and answers the questions whose time is up. It
// returns when to look again. current has the questions that the transcript, just read,
// doesn't tell to be over.
func (q *questions) clocks(ctx context.Context, current map[*question]bool) time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	next, a := q.every, q.auto
	if a == nil {
		return next
	}
	a.settings.load() // the user may have edited the file
	now := a.wall()
	gap := now.Sub(a.looked)
	a.looked = now
	q.lookAtFocus()
	changed := false
	for who, one := range q.held {
		wait, on := q.clockFor(who, one)
		if !on {
			changed = changed || one.clock != nil
			one.clock = nil
			continue
		}
		if one.clock == nil || one.clock.wait != wait || gap < 0 || gap > clockGap {
			answers, short := recommended(one.texts)
			one.clock = &clock{wait: wait, ends: time.Now().Add(time.Duration(wait) * time.Second), answers: answers, short: short}
			changed = true
		}
		left := time.Until(one.clock.ends)
		switch {
		case left > 0:
			next = min(next, left)
		case current[one]:
			q.answerItself(ctx, who, one)
		}
	}
	if changed {
		q.tell()
	}
	return next
}

// answerItself needs the lock, held since clockFor allowed it.
func (q *questions) answerItself(ctx context.Context, who process, one *question) {
	c := one.clock
	mine, err := q.send(one, c.answers, true)
	if err != nil {
		q.auto.log.Warn("Autopilot's answer not sent", "pane", who.Block, "err", err)
		return
	}
	go func() {
		err := q.arrives(ctx, one, mine)
		if err != nil {
			q.auto.log.Warn("Autopilot's answer failed", "pane", who.Block, "err", err)
			return
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		maps.DeleteFunc(q.auto.given, func(p process, _ []sessiontab.Given) bool { return ended(p) })
		given := q.auto.given[who]
		for i, text := range one.texts {
			given = append(given, sessiontab.Given{At: time.Now(), Question: text.Text, Answer: c.short[i]})
		}
		q.auto.given[who] = slices.Delete(given, 0, max(0, len(given)-maxGiven))
		q.tell()
	}()
}

// recommended gives the answers by the questions' texts, and in short for the panels.
// Claude decides all of them itself unless each has an option that it recommends.
func recommended(asked []wire.Question) (answers map[string]string, short []string) {
	answers = map[string]string{}
	for _, one := range asked {
		var labels, names []string
		for _, option := range one.Options {
			name, marked := strings.CutSuffix(strings.TrimSpace(option.Label), recommendedMark)
			if marked && (one.MultiSelect || labels == nil) {
				labels, names = append(labels, option.Label), append(names, strings.TrimSpace(name))
			}
		}
		if labels == nil {
			for _, each := range asked {
				answers[each.Text] = decideYourself
			}
			return answers, slices.Repeat([]string{decidesItself}, len(asked))
		}
		answers[one.Text] = strings.Join(labels, ", ")
		short = append(short, strings.Join(names, ", "))
	}
	return answers, short
}

// opened is for the user who opens this question's float.
func (q *questions) opened(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for who, one := range q.held {
		if one.id == id {
			q.takeOver(who, one)
		}
	}
}

// visited is for the user who goes to this pane. Its focus may not change, as each session
// has its own.
func (q *questions) visited(block string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for who, one := range q.held {
		if who.Block == block {
			q.takeOver(who, one)
		}
	}
}

// focusChanged is called after each change of the panes, so that not even a short visit of
// the user is missed.
func (q *questions) focusChanged() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.lookAtFocus()
}

// lookAtFocus needs the lock.
func (q *questions) lookAtFocus() {
	if q.auto == nil || len(q.held) == 0 {
		return
	}
	for _, a := range q.status().Agents {
		who := processIn(a)
		one := q.held[who]
		if one == nil {
			continue
		}
		if a.Focused && one.away {
			q.takeOver(who, one)
		}
		one.away = !a.Focused
	}
}

// takeOver needs the lock. The question is the user's from now on, and so are the agent's
// next ones until the user switches Autopilot on again.
func (q *questions) takeOver(who process, one *question) {
	if q.auto == nil || one.users || one.state != wire.QuestionOpen {
		return
	}
	one.users, one.clock = true, nil
	q.auto.settings.load()
	// Before the first connection to Rex, a save would empty ui.json.
	instance := q.status().Rex.InstanceID
	if _, on := q.autopilotOn(who); on && instance != "" {
		if err := q.auto.ui.setAutopilot(instance, who, false); err != nil {
			q.auto.log.Warn("ui.json not saved", "pane", who.Block, "err", err)
		}
	}
	q.tell()
}
