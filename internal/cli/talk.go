package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf16"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	talkLimit   = 20 * time.Second // of a call, and what a wait has beside its own time
	talkAgain   = 100 * time.Millisecond
	talkMaxWait = 1_000_000 // seconds, far more than a request stays open

	sidecarTalkLimit = 3 * time.Second // the sidecar's Lua waits 5 s, and its block can't draw meanwhile

	exitStopped = 3 // an agent that was asked can't answer now
	exitTimeUp  = 4
)

var talkBack = 10 * time.Second // for a daemon that went away during a wait

// talk is one call of a conversation command.
type talk struct {
	name           string
	stdin          io.Reader
	stdout, stderr io.Writer
	flags          *flag.FlagSet
	tab            wire.TalkTab
	json           bool
	// sidecar is the block of a call for the user, which goes to heldMethod instead when
	// there is one.
	sidecar, heldMethod string
}

func newTalk(name, usage string, stdin io.Reader, stdout, stderr io.Writer) *talk {
	t := &talk{name: name, stdin: stdin, stdout: stdout, stderr: stderr, flags: flag.NewFlagSet(name, flag.ContinueOnError)}
	t.flags.SetOutput(stderr)
	t.flags.Usage = func() {
		printf(stderr, "Usage: raptorpack %s [--tab name] [--json]\n", strings.TrimSpace(name+" "+usage))
		if strings.Contains(usage, `"`) {
			printf(stderr, "Without a text, or with - for it, the text is read from standard input. After -- nothing is an option.\n")
		}
		if strings.Contains(usage, "--sidecar") {
			text := ""
			if strings.Contains(usage, `"`) {
				text = ", and the text is taken as it is"
			}
			printf(stderr, "With --sidecar BLOCK the call is the user's from that sidecar%s.\n", text)
		}
		if strings.Contains(usage, "--wait") {
			printf(stderr, "Exit codes: 0 all answered, 1 the command failed, 2 wrong arguments, 3 the wait ended early, as a request "+
				"is held or ended without an answer, or its agent waits for the user or has closed, 4 the time of --wait is up.\n")
		}
	}
	t.flags.StringVar(&t.tab.Tab, "tab", "", "")
	t.flags.BoolVar(&t.json, "json", false, "")
	return t
}

// sidecarFlag lets a sidecar make the call for the user, through heldMethod when it isn't
// empty.
func (t *talk) sidecarFlag(heldMethod string) {
	t.flags.Func("sidecar", "", func(s string) error {
		if s == "" {
			return errors.New("the block is missing")
		}
		t.sidecar = s
		return nil
	})
	t.heldMethod = heldMethod
}

func (t *talk) number(option string, value *int64, parse func(string) (int64, error)) {
	t.flags.Func(option, "", func(s string) (err error) {
		*value, err = parse(s)
		return err
	})
}

func parseNumber(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%q isn't a number from 1", s)
	}
	return n, nil
}

func parseSeconds(s string) (int64, error) {
	n, err := parseNumber(s)
	return min(n, talkMaxWait), err
}

func parseThread(s string) (int64, error) {
	n, err := parseNumber(strings.TrimPrefix(s, "t"))
	if err != nil {
		return 0, fmt.Errorf("%q isn't a thread such as t7", s)
	}
	return n, nil
}

var looksLikeOption = regexp.MustCompile(`^--?[A-Za-z][\w-]*(=|$)`)

// parse takes the options in any place and gives the other arguments. One such as
// "- first point" or "--fast=1 fixes it" is a text.
func (t *talk) parse(args []string) (rest []string, code int, done bool) {
	for len(args) > 0 {
		if args[0] == "--" {
			return append(rest, args[1:]...), 0, false
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(args[0], "-"), "=")
		option := t.flags.Lookup(name)
		known := option != nil
		if !looksLikeOption.MatchString(args[0]) || !known && strings.ContainsAny(args[0], " \t\n") {
			rest, args = append(rest, args[0]), args[1:]
			continue
		}
		n := 1
		if known && !hasValue && !isBool(option.Value) {
			n = min(2, len(args)) // with its value
		}
		if code, done := parseFlags(t.flags, args[:n]); done {
			return nil, code, true
		}
		args = args[n:]
	}
	return rest, 0, false
}

// isBool tells the options that take no value.
func isBool(v flag.Value) bool {
	b, ok := v.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// wrong is the end of a command with wrong arguments.
func (t *talk) wrong(format string, args ...any) int {
	printf(t.stderr, "raptorpack %s: %s\n", t.name, ui.Clean(fmt.Sprintf(format, args...)))
	t.flags.Usage()
	return 2
}

// text is the argument after the first ones, or standard input.
func (t *talk) text(rest []string, first int) (string, error) {
	switch {
	case len(rest) < first:
		return "", errors.New("an argument is missing")
	case len(rest) > first+1:
		return "", errors.New("too many arguments: put the text in quotes")
	case len(rest) == first+1 && rest[first] != "-":
		return rest[first], nil
	case isTerminal(t.stdin):
		return "", errors.New("the text is missing")
	}
	text, err := io.ReadAll(io.LimitReader(t.stdin, wire.MaxLine)) // the daemon refuses far less
	if err != nil {
		return "", fmt.Errorf("can't read the text from standard input: %w", err)
	}
	if strings.TrimSpace(string(text)) == "" {
		return "", errors.New("the text is missing, also on standard input")
	}
	return string(text), nil
}

func talkDial(ctx context.Context, start bool) (*wire.Client, error) {
	return talkDialAs(ctx, os.Getenv("REX_BLOCK"), start)
}

func talkDialAs(ctx context.Context, block string, start bool) (*wire.Client, error) {
	p, err := paths.New()
	if err != nil {
		return nil, err
	}
	hello := wire.Hello{Version: version, Role: "talk", Block: block}
	c, err := wire.Dial(ctx, p.Socket(), hello)
	if start && errors.Is(err, wire.ErrNotRunning) {
		if err = sidecarStart(ctx, p.Socket()); err == nil {
			c, err = wire.Dial(ctx, p.Socket(), hello)
		}
	}
	return c, err
}

// daemonAway tells that the daemon is ending or restarting.
func daemonAway(err error) bool {
	refusal, ok := errors.AsType[*wire.Error](err)
	return ok && refusal.Code == "stopping" || errors.Is(err, wire.ErrGone) || errors.Is(err, wire.ErrNotRunning)
}

// call tries again while the daemon restarts. A call that changes something isn't sent
// again when it may have been done. The command to look with comes after "raptorpack", and
// is empty for a call that changes nothing.
func (t *talk) call(method string, params any, look string) (json.RawMessage, error) {
	if t.sidecar != "" {
		return t.callOnce(cmp.Or(t.heldMethod, method), params)
	}
	ctx, cancel := context.WithTimeout(context.Background(), talkLimit)
	defer cancel()
	for {
		c, err := talkDial(ctx, true)
		unsure := false
		if err == nil {
			var raw json.RawMessage
			err = c.Call(ctx, method, params, &raw)
			c.Close()
			if err == nil {
				return raw, nil
			}
			// A daemon that says it's stopping has saved no message, but it may have started
			// an agent or typed a text.
			halfDone := strings.HasPrefix(method, "hub_") && daemonAway(err)
			unsure = look != "" && (halfDone || errors.Is(err, wire.ErrGone) || ctx.Err() != nil)
		}
		if unsure {
			return nil, fmt.Errorf("%w. It may have been done all the same, so look with `%s %s` before you try again",
				readable(err), talkProgram(), look)
		}
		if !daemonAway(err) {
			return nil, readable(err)
		}
		select {
		case <-ctx.Done():
			return nil, readable(err)
		case <-time.After(talkAgain):
		}
	}
}

// callOnce is one short round trip, without starting a daemon, as the sidecar's block
// can't draw while it waits.
func (t *talk) callOnce(method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sidecarTalkLimit)
	defer cancel()
	c, err := talkDialAs(ctx, t.sidecar, false)
	if err != nil {
		return nil, readable(err)
	}
	defer c.Close()
	var raw json.RawMessage
	if err := c.Call(ctx, method, params, &raw); err != nil {
		return nil, readable(err)
	}
	return raw, nil
}

func readable(err error) error {
	switch {
	case err == context.DeadlineExceeded:
		return errors.New("the RaptorPack daemon doesn't answer")
	case errors.Is(err, wire.ErrNotRunning):
		return wire.ErrNotRunning // without the socket's path
	case errors.Is(err, wire.ErrGone):
		return wire.ErrGone
	}
	return err
}

// run calls the daemon and prints the result as JSON or with show.
func (t *talk) run(method string, params any, look string, show func(json.RawMessage) error) int {
	raw, err := t.call(method, params, look)
	switch {
	case err != nil:
	case t.json:
		t.printJSON(raw)
	default:
		err = show(raw)
	}
	return exitCode(t.name, err, t.stderr)
}

func (t *talk) printJSON(raw json.RawMessage) {
	var out bytes.Buffer
	_ = json.Indent(&out, raw, "", "  ") // a message from the daemon is valid
	var safe strings.Builder
	for _, r := range out.String() {
		if r == '\n' || strconv.IsGraphic(r) {
			safe.WriteRune(r)
			continue
		}
		for _, unit := range utf16.AppendRune(nil, r) {
			printf(&safe, "\\u%04x", unit)
		}
	}
	printf(t.stdout, "%s\n", safe.String())
}

var plainProgram = regexp.MustCompile(`^[\w./-]+$`)

// talkProgram is raptorpack as the caller ran it, for a command to copy. An agent may not
// have it in its PATH.
func talkProgram() string {
	if plainProgram.MatchString(os.Args[0]) {
		return os.Args[0]
	}
	return "raptorpack"
}

// talkName is for a name that can start with another tab's label, which can say anything.
func talkName(name string) string {
	if name = ui.Clean(name); plainProgram.MatchString(name) {
		return name
	}
	return strconv.Quote(name)
}

func runAsk(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := newTalk("ask", `AGENT[,AGENT] "text" [--wait seconds] [--thread t7]`, stdin, stdout, stderr)
	var p wire.TalkAsk
	var seconds int64
	t.number("thread", &p.Thread, parseThread)
	t.number("wait", &seconds, parseSeconds)
	rest, code, done := t.parse(args)
	if done {
		return code
	}
	var err error
	if p.Text, err = t.text(rest, 1); err != nil {
		return t.wrong("%v", err)
	}
	p.TalkTab, p.Agents = t.tab, rest[0]

	var asked wire.TalkPosted
	raw, err := t.call(wire.MethodTalkAsk, p, "read")
	if err == nil {
		err = json.Unmarshal(raw, &asked)
	}
	if err != nil {
		return exitCode(t.name, err, stderr)
	}
	if t.json && seconds == 0 {
		t.printJSON(raw)
		return 0
	}
	// Before the wait, as an agent's own time limit may end this command.
	out := stdout
	if t.json {
		out = stderr
	}
	printf(out, "Asked in thread t%d:\n%s", asked.Thread, requestLines(asked.Requests))
	wait := wire.TalkWait{TalkTab: t.tab, Seconds: seconds}
	for _, r := range asked.Requests {
		wait.Requests = append(wait.Requests, r.ID)
	}
	if seconds == 0 {
		printf(out, "Wait for the answers with `%s wait %s`.\n", talkProgram(), numbers(wait.Requests))
		return 0
	}
	return t.wait(wait, numbers(wait.Requests))
}

func runWait(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := newTalk("wait", "REQUEST…|t7 [--wait seconds]", stdin, stdout, stderr)
	p := wire.TalkWait{}
	t.number("wait", &p.Seconds, parseSeconds)
	rest, code, done := t.parse(args)
	if done {
		return code
	}
	p.TalkTab = t.tab
	named := strings.FieldsFunc(strings.Join(rest, " "), func(r rune) bool { return r == ' ' || r == ',' })
	if len(named) == 1 && strings.HasPrefix(named[0], "t") {
		var err error
		if p.Thread, err = parseThread(named[0]); err != nil {
			return t.wrong("%v", err)
		}
		return t.wait(p, named[0])
	}
	for _, name := range named {
		id, err := parseNumber(name)
		if err != nil {
			return t.wrong("%v: name requests by their numbers, or one thread such as t7", err)
		}
		p.Requests = append(p.Requests, id)
	}
	if p.Requests == nil {
		return t.wrong("name the requests or a thread")
	}
	return t.wait(p, numbers(p.Requests))
}

// wait prints how a wait ended. The target names it in a command to wait on.
func (t *talk) wait(p wire.TalkWait, target string) int {
	raw, found, err := t.waitFor(p)
	if err != nil {
		if _, refused := errors.AsType[*wire.Error](err); !refused || t.name == "ask" {
			err = fmt.Errorf("%w. What was asked stays open, so don't ask it again. Wait on with `%s wait %s`", readable(err), talkProgram(), target)
		}
		return exitCode(t.name, err, t.stderr)
	}
	if t.json {
		t.printJSON(raw)
	} else {
		t.showWaited(found)
	}
	switch found.Ended {
	case wire.TalkAnswered:
		return 0
	case wire.TalkTimeUp:
		return exitTimeUp
	}
	return exitStopped
}

// waitFor goes on with the time that is left when the daemon restarts. It doesn't start
// one that went away, since the user may have stopped it.
func (t *talk) waitFor(p wire.TalkWait) (raw json.RawMessage, found wire.TalkWaited, err error) {
	p.JSON = t.json
	end, limited := time.Now().Add(time.Duration(p.Seconds)*time.Second), p.Seconds > 0
	connected := false
	var away time.Time
	for {
		if limited {
			p.Seconds = max(1, int64(math.Ceil(time.Until(end).Seconds())))
		}
		now := p
		if p.Thread != 0 {
			now.Seconds = 1 // only to get the numbers of its requests, see below
		}
		var reached bool
		raw, reached, err = waitOnce(now, !connected)
		if reached {
			connected, away = true, time.Time{}
		}
		switch {
		case err == nil:
			found = wire.TalkWaited{}
			if err = json.Unmarshal(raw, &found); err != nil {
				return raw, found, err
			}
			if p.Thread == 0 || found.Ended != wire.TalkTimeUp || limited && !time.Now().Before(end) {
				return raw, found, nil
			}
			// A thread means other requests once some of them are answered, so a wait for
			// it can't go on after a restart.
			p.Thread = 0
			for _, r := range found.Requests {
				p.Requests = append(p.Requests, r.ID)
			}
			continue
		case !daemonAway(err):
			return raw, found, err
		case away.IsZero():
			away = time.Now()
		case time.Since(away) > talkBack:
			return raw, found, err
		}
		time.Sleep(talkAgain)
	}
}

func waitOnce(p wire.TalkWait, start bool) (raw json.RawMessage, reached bool, err error) {
	dialing, cancel := context.WithTimeout(context.Background(), talkLimit)
	defer cancel()
	c, err := talkDial(dialing, start)
	if err != nil {
		return nil, false, err
	}
	defer c.Close()
	ctx := context.Background()
	if p.Seconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(p.Seconds)*time.Second+talkLimit)
		defer cancel()
	}
	err = c.Call(ctx, wire.MethodTalkWait, p, &raw)
	return raw, true, err
}

func (t *talk) showWaited(found wire.TalkWaited) {
	var open, waiting []int64
	for _, r := range found.Requests {
		if !threads.RequestState(r.State).Open() {
			continue
		}
		open = append(open, r.ID)
		if r.State != string(threads.Held) && !r.Closed && !r.Blocked {
			waiting = append(waiting, r.ID)
		}
	}
	head := "All have answered:"
	switch found.Ended {
	case wire.TalkStopped:
		head = "The wait ended early, without every answer:"
	case wire.TalkTimeUp:
		head = "The time is up, and not all have answered yet:"
	}
	printf(t.stdout, "%s\n%s", head, requestLines(found.Requests))
	if open != nil {
		printf(t.stdout, "Still open: %s. Don't ask again. ", numbers(open))
		switch {
		case found.Ended == wire.TalkTimeUp:
			printf(t.stdout, "Wait on with `%s wait %s`.\n", talkProgram(), numbers(open))
		case waiting != nil:
			printf(t.stdout, "Wait for the others with `%s wait %s`.\n", talkProgram(), numbers(waiting))
		default:
			printf(t.stdout, "A new wait ends at once until that changes, so tell the user or go on without it, and try `%s wait %s` later.\n",
				talkProgram(), numbers(open))
		}
	}
	printf(t.stdout, "%s", found.Text)
}

func numbers(ids []int64) string {
	return strings.Trim(fmt.Sprint(ids), "[]")
}

func requestLines(requests []wire.TalkRequest) string {
	var lines strings.Builder
	for _, r := range requests {
		state := ui.Clean(r.State)
		switch {
		case r.State == string(threads.Held):
			state = "on hold until the user decides"
		case r.Blocked:
			state = "its agent is blocked until the user does something in its pane"
		case r.Closed:
			state = "its agent isn't running"
		case r.State == string(threads.Pending):
			state = "no answer yet, and its agent hasn't got it yet"
		case r.State == string(threads.Delivered):
			state = "no answer yet, but its agent has it"
		case r.State == string(threads.Expired):
			state = "expired without an answer"
		case r.State == string(threads.Failed):
			state = "failed, its agent won't come back"
		}
		fmt.Fprintf(&lines, "  request %d to %s: %s\n", r.ID, talkName(r.To), state)
	}
	return lines.String()
}

func runSay(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := newTalk("say", `"text" [--thread t7]`, stdin, stdout, stderr)
	var p wire.TalkSay
	t.number("thread", &p.Thread, parseThread)
	rest, code, done := t.parse(args)
	if done {
		return code
	}
	var err error
	if p.Text, err = t.text(rest, 0); err != nil {
		return t.wrong("%v", err)
	}
	p.TalkTab = t.tab
	return t.run(wire.MethodTalkSay, p, "read", func(raw json.RawMessage) error {
		var posted wire.TalkPosted
		err := json.Unmarshal(raw, &posted)
		if err == nil {
			printf(stdout, "Said in thread t%d. This wakes nobody.\n", posted.Thread)
		}
		return err
	})
}

func runAnswer(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := newTalk("answer", `REQUEST "text" [--sidecar BLOCK]`, stdin, stdout, stderr)
	t.sidecarFlag(wire.MethodHeldAnswer)
	return t.reply(args, wire.MethodTalkAnswer, "Request %d is answered.\n")
}

func runHold(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := newTalk("hold", `REQUEST "why"`, stdin, stdout, stderr)
	return t.reply(args, wire.MethodTalkHold, "Request %d is on hold until the user decides.\n")
}

func (t *talk) reply(args []string, method, result string) int {
	rest, code, done := t.parse(args)
	if done {
		return code
	}
	if len(rest) == 0 {
		return t.wrong("the number of the request is missing")
	}
	p := wire.TalkReply{TalkTab: t.tab}
	var err error
	if p.Request, err = parseNumber(rest[0]); err != nil {
		return t.wrong("%v: name the request by its number", err)
	}
	switch {
	case t.sidecar == "":
		p.Text, err = t.text(rest, 1)
	case len(rest) < 2:
		err = errors.New("the text is missing")
	case len(rest) > 2:
		err = errors.New("too many arguments: put the text in quotes")
	default:
		p.Text = rest[1]
	}
	if err != nil {
		return t.wrong("%v", err)
	}
	return t.run(method, p, "read", func(json.RawMessage) error {
		printf(t.stdout, result, p.Request)
		return nil
	})
}

func runCancel(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := newTalk("cancel", "REQUEST [--sidecar BLOCK]", stdin, stdout, stderr)
	t.sidecarFlag(wire.MethodHeldCancel)
	rest, code, done := t.parse(args)
	if done {
		return code
	}
	if len(rest) != 1 {
		return t.wrong("name one request by its number")
	}
	p := wire.TalkCancel{TalkTab: t.tab}
	var err error
	if p.Request, err = parseNumber(rest[0]); err != nil {
		return t.wrong("%v: name the request by its number", err)
	}
	return t.run(wire.MethodTalkCancel, p, "read", func(json.RawMessage) error {
		printf(stdout, "Request %d is cancelled.\n", p.Request)
		return nil
	})
}

func runRead(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := newTalk("read", "[--thread t7 | --request 42] [--since post]", stdin, stdout, stderr)
	var p wire.TalkRead
	t.number("thread", &p.Thread, parseThread)
	t.number("request", &p.Request, parseNumber)
	t.number("since", &p.Since, parseNumber)
	rest, code, done := t.parse(args)
	switch {
	case done:
		return code
	case len(rest) > 0:
		return t.wrong("name a thread with --thread, or a request with --request")
	case p.Request != 0 && (p.Thread != 0 || p.Since != 0):
		return t.wrong("--request goes without --thread and --since")
	}
	p.TalkTab, p.JSON = t.tab, t.json
	return t.run(wire.MethodTalkRead, p, "", func(raw json.RawMessage) error {
		var posts wire.TalkPosts
		err := json.Unmarshal(raw, &posts)
		switch {
		case err != nil:
		case posts.Text != "":
			printf(stdout, "%s", posts.Text)
		case p.Since != 0:
			printf(stdout, "No messages after post %d\n", p.Since)
		default:
			printf(stdout, "No messages\n")
		}
		return err
	})
}

func runWho(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := newTalk("who", "", stdin, stdout, stderr)
	rest, code, done := t.parse(args)
	if done {
		return code
	}
	if len(rest) > 0 {
		return t.wrong("name another tab with --tab")
	}
	return t.run(wire.MethodTalkWho, wire.TalkWho{TalkTab: t.tab}, "", func(raw json.RawMessage) error {
		var found wire.TalkMembers
		err := json.Unmarshal(raw, &found)
		if err == nil {
			showMembers(stdout, found)
		}
		return err
	})
}

func showMembers(w io.Writer, found wire.TalkMembers) {
	if found.You != "" {
		printf(w, "You are %s.\n", talkName(found.You))
	} else {
		printf(w, "RaptorPack can't tell which agent you are, so the others see you as an unknown agent.\n")
	}
	tab := talkName(found.Tab)
	if len(found.Members) == 0 {
		printf(w, "No agents in the tab %s\n", tab)
	} else {
		printf(w, "Agents in the tab %s:\n\n", tab)
		table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		printf(table, "NAME\tSTATE\tOPEN REQUESTS TO IT\n")
		for _, m := range found.Members {
			var open []string
			for _, r := range m.Requests {
				from := "an unknown agent"
				switch {
				case r.From.Name != "":
					from = talkName(r.From.Name)
				case r.From.Author == string(threads.User):
					from = "the user"
				case r.From.Author == string(threads.Raptorpack):
					from = "a routine"
				}
				open = append(open, fmt.Sprintf("%d from %s (%s)", r.ID, from, ui.Clean(r.State)))
			}
			if open == nil {
				open = []string{"-"}
			}
			printf(table, "%s\t%s\t%s\n", talkName(m.Name), ui.Clean(m.State), strings.Join(open, ", "))
		}
		_ = table.Flush()
	}
	printf(w, "\nAsk one with `%[1]s ask NAME \"text\"`, or one in another tab as TAB/NAME. `%[1]s who --tab TAB` lists that tab's agents.\n", talkProgram())
}
