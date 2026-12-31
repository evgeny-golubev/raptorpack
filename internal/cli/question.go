package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const questionUsage = `Usage: raptorpack question show ID
       raptorpack question answer ID --answers '[{"options":[1,2]},{"text":"..."}]'
       raptorpack question ask ID [--block BLOCK]
       raptorpack question autopilot on|off|toggle --agent PANE
`

// runQuestion is for the Lua of the question's float, which shows its errors to the user.
func runQuestion(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	action := ""
	if len(args) > 0 {
		action = args[0]
	}
	name := "question " + action
	t := &talk{name: name, stdin: stdin, stdout: stdout, stderr: stderr, flags: flag.NewFlagSet(name, flag.ContinueOnError)}
	t.flags.SetOutput(stderr)
	t.flags.Usage = func() { printf(stderr, "%s", questionUsage) }
	switch action {
	case "show":
		return questionShow(t, args[1:])
	case "answer":
		return questionAnswer(t, args[1:])
	case "ask":
		return questionAsk(t, args[1:])
	case "autopilot":
		return questionAutopilot(t, args[1:])
	case "help", "--help", "-h":
		t.flags.Usage()
		return 0
	}
	t.name = "question"
	return t.wrong("say show, answer, ask or autopilot")
}

func questionShow(t *talk, args []string) int {
	id, code, done := t.questionID(args)
	if done {
		return code
	}
	raw, err := questionCall(sidecarTalkLimit, wire.MethodQuestionShow, id)
	if err == nil {
		t.printJSON(raw)
	}
	return exitCode(t.name, err, t.stderr)
}

func questionAnswer(t *talk, args []string) int {
	answers := t.flags.String("answers", "", "")
	id, code, done := t.questionID(args)
	if done {
		return code
	}
	p := wire.QuestionAnswer{QuestionName: id}
	if err := json.Unmarshal([]byte(*answers), &p.Answers); err != nil {
		return t.wrong("--answers needs a JSON list with an answer for each question: %v", err)
	}
	// The daemon itself waits up to 10 s for Claude to take the answers.
	_, err := questionCall(talkLimit, wire.MethodQuestionAnswer, p)
	return exitCode(t.name, err, t.stderr)
}

func questionAsk(t *talk, args []string) int {
	block := t.flags.String("block", "", "")
	id, code, done := t.questionID(args)
	if done {
		return code
	}
	_, err := questionCall(talkLimit, wire.MethodQuestionAsk, wire.QuestionAsk{QuestionName: id, Block: *block})
	return exitCode(t.name, err, t.stderr)
}

func questionAutopilot(t *talk, args []string) int {
	var p wire.QuestionAutopilot
	t.flags.StringVar(&p.Agent, "agent", "", "")
	rest, code, done := t.parse(args)
	if done {
		return code
	}
	switch strings.Join(rest, " ") {
	case "on":
		p.On = new(true)
	case "off":
		p.On = new(false)
	case "toggle":
	default:
		return t.wrong("say on, off or toggle")
	}
	if p.Agent == "" {
		return t.wrong("name the agent's pane with --agent")
	}
	_, err := questionCall(talkLimit, wire.MethodQuestionAutopilot, p)
	return exitCode(t.name, err, t.stderr)
}

func (t *talk) questionID(args []string) (id wire.QuestionName, code int, done bool) {
	rest, code, done := t.parse(args)
	if done {
		return id, code, true
	}
	if len(rest) != 1 || rest[0] == "" {
		return id, t.wrong("name one question by its ID"), true
	}
	return wire.QuestionName{ID: rest[0]}, 0, false
}

// questionCall doesn't start a daemon, as only a running one has questions.
func questionCall(limit time.Duration, method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c, err := talkDial(ctx, false)
	if err != nil {
		return nil, readable(err)
	}
	defer c.Close()
	var raw json.RawMessage
	err = c.Call(ctx, method, params, &raw)
	if err == nil {
		return raw, nil
	}
	if method == wire.MethodQuestionAnswer && (daemonAway(err) || ctx.Err() != nil) {
		return nil, fmt.Errorf("%w. Claude may have the answer all the same, so look at its pane before you try again", readable(err))
	}
	return nil, readable(err)
}
