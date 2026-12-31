package cli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func TestQuestion(t *testing.T) {
	testenv.Isolate(t)
	sidecarStub(t, func() { t.Error("started") })
	t.Setenv("REX_BLOCK", "block:1")
	show := []string{"question", "show", "q1"}
	answer := []string{"question", "answer", "q1", "--answers", `[{"options":[1,3]},{"text":"a \"plum\""}]`}
	ask := []string{"question", "ask", "q1", "--block", "block:2"}
	toggle := []string{"question", "autopilot", "toggle", "--agent", "block:2"}
	for _, args := range [][]string{show, answer, ask, toggle} {
		talkHere("", args...).want(t, "no daemon", 1, "raptorpack question "+args[1]+": the RaptorPack daemon isn't running\n")
	}

	s := newTalkStub(t, nil)
	fails := func(code, message string) {
		s.set(func(int, string) (any, *wire.Error, bool) {
			return nil, &wire.Error{Code: code, Message: message}, false
		})
	}
	for _, shown := range []wire.QuestionShown{
		{ID: "q1", State: wire.QuestionOpen, Questions: []wire.Question{
			{Header: "Fruit", Text: "Which?", MultiSelect: true, Options: []wire.QuestionOption{{Label: "Apple", Description: "red"}}},
		}},
		{ID: "q1", State: wire.QuestionOver},
	} {
		s.set(func(int, string) (any, *wire.Error, bool) { return shown, nil, false })
		got := talkHere("", show...)
		got.want(t, "show", 0)
		var printed wire.QuestionShown
		if err := json.Unmarshal([]byte(got.Stdout), &printed); err != nil || !reflect.DeepEqual(printed, shown) {
			t.Errorf("show prints %q, %v", got.Stdout, err)
		}
		s.wantBlocks(t, "show", "block:1")
		s.want(t, "show", `question_show {"id":"q1"}`)
	}

	// A daemon that has just started doesn't know the ID yet, which isn't the question's end.
	fails(wire.CodeFailed, "the daemon has just started, so try again")
	got := talkHere("", show...)
	got.want(t, "an unknown ID", 1, "raptorpack question show: the daemon has just started, so try again\n")
	if got.Stdout != "" {
		t.Errorf("an unknown ID prints %q", got.Stdout)
	}
	s.want(t, "an unknown ID", "question_show")

	s.set(func(int, string) (any, *wire.Error, bool) { return nil, nil, false })
	if got := talkHere("", answer...); got != (talkResult{}) {
		t.Errorf("answer gives %+v", got)
	}
	s.wantBlocks(t, "answer", "block:1")
	s.want(t, "answer", `question_answer {"id":"q1","answers":[{"options":[1,3]},{"text":"a \"plum\""}]}`)

	fails(wire.CodeFailed, "this question is over, so nothing was sent")
	got = talkHere("", answer...)
	if want := "raptorpack question answer: this question is over, so nothing was sent\n"; got.Code != 1 || got.Stderr != want {
		t.Errorf("a question that is over gives %+v", got)
	}
	s.want(t, "a question that is over", "question_answer")

	// The answer may have arrived, so it isn't sent again.
	const unsure = "Claude may have the answer all the same, so look at its pane before you try again\n"
	fails(stubStopping.Code, stubStopping.Message)
	talkHere("", answer...).want(t, "a daemon that stops", 1, "raptorpack question answer: the daemon is stopping. "+unsure)
	s.want(t, "a daemon that stops", "question_answer")
	s.set(func(int, string) (any, *wire.Error, bool) { return nil, nil, true })
	talkHere("", answer...).want(t, "a lost answer", 1, "raptorpack question answer: "+wire.ErrGone.Error()+". "+unsure)
	s.want(t, "a lost answer", "question_answer")

	s.set(func(int, string) (any, *wire.Error, bool) { return nil, nil, false })
	if got := talkHere("", ask...); got != (talkResult{}) {
		t.Errorf("ask gives %+v", got)
	}
	s.wantBlocks(t, "ask", "block:1")
	s.want(t, "ask", `question_ask {"id":"q1","block_id":"block:2"}`)
	fails(wire.CodeFailed, "this question is over")
	talkHere("", ask...).want(t, "ask for one that is over", 1, "raptorpack question ask: this question is over\n")
	s.want(t, "ask for one that is over", "question_ask")

	s.set(func(int, string) (any, *wire.Error, bool) { return nil, nil, false })
	for _, c := range []struct{ word, params string }{
		{"on", `{"agent":"block:2","on":true}`}, {"off", `{"agent":"block:2","on":false}`}, {"toggle", `{"agent":"block:2"}`},
	} {
		if got := talkHere("", "question", "autopilot", c.word, "--agent", "block:2"); got != (talkResult{}) {
			t.Errorf("autopilot %s gives %+v", c.word, got)
		}
		s.wantBlocks(t, c.word, "block:1")
		s.want(t, c.word, "question_autopilot "+c.params)
	}
	fails(wire.CodeFailed, "only Claude")
	talkHere("", toggle...).want(t, "a refused switch", 1, "raptorpack question autopilot: only Claude\n")
	s.want(t, "a refused switch", "question_autopilot")
}

// With the real daemon.
func TestAutopilotIsTheUsers(t *testing.T) {
	testenv.Isolate(t)
	fake := rextest.New(t)
	_, first := fake.AddTab(fake.AddSession("work"), "api")
	shell := fake.AddSplit(first)
	t.Setenv("REX_SERVER", "unix://"+fake.Socket)
	p := talkPaths(t)
	const before = "[sidecar]\nauto_show = false\n"
	pluginWrite(t, p.Settings(), before, 0o600)
	talkDaemon(t, p)
	claude := newTalkAgent(t, fake, first, "claude")
	testenv.Eventually(t, "the agent is known", func() bool { return strings.Contains(claude.run("who").Stdout, "You are claude-1.") })
	user := newTalkUser(t, shell)

	const refused = "only the user may change Autopilot, so nothing was changed\n"
	for _, args := range [][]string{
		{"question", "autopilot", "on", "--agent", first},
		{"settings", "set", "autopilot.all", "on"},
		{"settings", "set", "autopilot.all", "off"},
		{"settings", "set", "autopilot.seconds", "3"},
	} {
		claude.run(args...).want(t, "an agent: "+strings.Join(args, " "), 1, refused)
	}
	if got := readFile(t, p.Settings()); got != before {
		t.Errorf("an agent changed the settings to %q", got)
	}
	claude.run("settings", "set", "sidecar.width", "35").want(t, "an agent sets another one", 0, `"value":35`)

	user.run("question", "autopilot", "on", "--agent", first).want(t, "the user switches", 0)
	if got := readFile(t, p.UI()); !strings.Contains(got, `"autopilot"`) {
		t.Errorf("ui.json has no switch: %s", got)
	}
	user.run("settings", "set", "autopilot.all", "on").want(t, "the user, for all", 0, `"value":true`)
	user.run("settings", "set", "autopilot.seconds", "30").want(t, "the user's wait", 0, `"value":30`)
	user.run("settings", "get", "autopilot.all").want(t, "afterwards", 0, `"value":true`)
}

func TestQuestionArguments(t *testing.T) {
	testenv.Isolate(t)
	s := newTalkStub(t, nil)
	talkHere("", "question", "--help").want(t, "help", 0, "Usage: raptorpack question show ID")
	talkHere("", "question", "answer", "--help").want(t, "help", 0, "Usage: raptorpack question show ID")
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "raptorpack question: say show, answer, ask or autopilot\n"},
		{[]string{"end", "q1"}, "raptorpack question: say show, answer, ask or autopilot\n"},
		{[]string{"show"}, "name one question by its ID"},
		{[]string{"show", ""}, "name one question by its ID"},
		{[]string{"show", "q1", "q2"}, "name one question by its ID"},
		{[]string{"show", "q1", "--answers", "[]"}, "not defined: -answers"},
		{[]string{"ask", "--block", "block:2"}, "name one question by its ID"},
		{[]string{"autopilot", "--agent", "block:2"}, "say on, off or toggle"},
		{[]string{"autopilot", "maybe", "--agent", "block:2"}, "say on, off or toggle"},
		{[]string{"autopilot", "on", "off", "--agent", "block:2"}, "say on, off or toggle"},
		{[]string{"autopilot", "on"}, "name the agent's pane with --agent"},
		{[]string{"answer", "--answers", "[]"}, "name one question by its ID"},
		{[]string{"answer", "q1"}, "--answers needs a JSON list"},
		{[]string{"answer", "q1", "--answers", "Apple"}, "--answers needs a JSON list"},
		{[]string{"answer", "q1", "--answers", `[{"options":["Apple"]}]`}, "--answers needs a JSON list"},
	} {
		talkHere("", append([]string{"question"}, c.args...)...).want(t, strings.Join(c.args, " "), 2, c.want, "Usage: raptorpack question show ID")
	}
	s.want(t, "wrong arguments")
}
