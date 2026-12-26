package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

const missedAction = "raptorpack_routines_missed"

type asked struct {
	result string
	err    error
}

func startAsk(ctx context.Context, p *prompter, action string, args any, session string) <-chan asked {
	done := make(chan asked, 1)
	go func() {
		result, err := p.ask(ctx, action, args, session)
		done <- asked{string(result), err}
	}()
	return done
}

func missedItems(ids ...string) map[string]any {
	items := []map[string]string{}
	for _, id := range ids {
		items = append(items, map[string]string{"id": id, "title": "Run " + id})
	}
	return map[string]any{"items": items}
}

// The fake Rex has no actions: it holds the call up, and then refuses it.
func TestAskOneAtATime(t *testing.T) {
	s := rextest.New(t)
	session := s.AddSession("work")
	waiting, release := make(chan struct{}), make(chan struct{})
	s.BeforeAnswer("client.action", func() {
		close(waiting)
		<-release
	})
	p := &prompter{socket: s.Socket}
	first := startAsk(testContext(t), p, missedAction, missedItems("a"), session)
	<-waiting
	if _, err := p.ask(testContext(t), missedAction, missedItems("b"), session); !errors.Is(err, errAsking) {
		t.Errorf("a second question: %v", err)
	}
	close(release)
	refused := func(err error) bool {
		refusal, ok := errors.AsType[*rex.Error](err)
		return ok && refusal.Code == rex.CodeMethodNotFound
	}
	if got := <-first; !refused(got.err) {
		t.Errorf("Rex's refusal: %v", got.err)
	}
	if _, err := p.ask(testContext(t), missedAction, missedItems("c"), session); !refused(err) {
		t.Errorf("a question after the first: %v", err)
	}
	other, err := rex.Dial(testContext(t), s.Socket)
	uiMust(t, err)
	defer other.Close()
	testenv.Eventually(t, "the questions' connections are closed", func() bool { return clients(t, other) == 1 })
	calls := s.Calls("client.action")
	if len(calls) != 2 {
		t.Fatalf("%d actions, want 2", len(calls))
	}
	want := `{"action":"raptorpack_routines_missed","args":{"items":[{"id":"a","title":"Run a"}]},"session_id":"` + session + `"}`
	if got := string(calls[0].Payload); got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
}

func clients(t *testing.T, c *rex.Client) int {
	t.Helper()
	var list struct {
		Clients []any `json:"clients"`
	}
	_, err := c.Call(testContext(t), "client.list", nil, &list)
	uiMust(t, err)
	return len(list.Clients)
}

// More events than a client of ours keeps for a receiver come while the user thinks.
func TestAskInABusySession(t *testing.T) {
	s := rextest.New(t)
	session := s.AddSession("work")
	_, shell := s.AddTab(session, "tab")
	s.BeforeAnswer("client.action", func() {
		for i := range 5000 {
			s.SetTitle(shell, strconv.Itoa(i))
			if i%200 == 0 {
				time.Sleep(10 * time.Millisecond) // the fake drops a client that falls behind
			}
		}
	})
	p := &prompter{socket: s.Socket}
	if _, err := p.ask(testContext(t), missedAction, missedItems("a"), session); err == nil || errors.Is(err, rex.ErrDisconnected) {
		t.Errorf("want the fake's refusal: %v", err)
	}
}

func TestAskFails(t *testing.T) {
	s := rextest.New(t)
	p := &prompter{socket: s.Socket}
	if _, err := p.ask(testContext(t), missedAction, nil, "session:none"); err == nil || !strings.Contains(err.Error(), rex.CodeSessionNotFound) {
		t.Errorf("no such session: %v", err)
	}
	ctx, cancel := context.WithCancel(testContext(t))
	cancel()
	if _, err := p.ask(ctx, missedAction, nil, s.AddSession("work")); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled question: %v", err)
	}
	p.socket += ".none"
	if _, err := p.ask(testContext(t), missedAction, nil, "session:none"); err == nil {
		t.Error("asked without Rex")
	}
}

// standIn is a client that Rex takes for its app, which rex.Client can't be.
type standIn struct {
	t      *testing.T
	ws     *websocket.Conn
	events chan standInEvent
	taken  chan struct{} // for each reply that Rex has
}

type standInEvent struct {
	Type    string `json:"type"`
	Payload struct {
		CallID string `json:"call_id"`
		Reason string `json:"reason"`
		Prompt struct {
			Title string              `json:"title"`
			Items []map[string]string `json:"items"`
		} `json:"prompt"`
		TimeoutMS int64 `json:"timeout_ms"`
	} `json:"payload"`
}

func newStandIn(t *testing.T, socket string) *standIn {
	t.Helper()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", socket)
	}}
	ws, _, err := websocket.Dial(testContext(t), "ws://rex/api/control", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: transport}, Subprotocols: []string{"rex.control.v1"},
	})
	uiMust(t, err)
	t.Cleanup(func() { _ = ws.CloseNow() })
	a := &standIn{t: t, ws: ws, events: make(chan standInEvent, 100), taken: make(chan struct{}, 100)}
	a.send(map[string]any{"type": "hello", "api_revision": 64, "client": map[string]any{"kind": "app", "name": "stand-in"}})
	_, _, err = ws.Read(testContext(t)) // the welcome
	uiMust(t, err)
	go a.read()
	return a
}

func (a *standIn) send(message any) {
	a.t.Helper()
	data, err := json.Marshal(message)
	uiMust(a.t, err)
	uiMust(a.t, a.ws.Write(testContext(a.t), websocket.MessageText, data))
}

func (a *standIn) read() {
	defer close(a.events)
	for {
		_, data, err := a.ws.Read(context.Background())
		if err != nil {
			return
		}
		var m struct {
			Type    string       `json:"type"`
			Payload standInEvent `json:"payload"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.Type == "event" {
			a.events <- m.Payload
		} else {
			a.taken <- struct{}{}
		}
	}
}

func (a *standIn) next(event string) standInEvent {
	a.t.Helper()
	select {
	case e := <-a.events:
		if e.Type != event {
			a.t.Fatalf("the app got %+v, want %s", e, event)
		}
		return e
	case <-time.After(20 * time.Second): // the daemon looks for missed starts and asks every 5 s
		a.t.Fatalf("the app got no %s", event)
	}
	return standInEvent{}
}

func (a *standIn) reply(question standInEvent, result any) {
	a.t.Helper()
	a.send(map[string]any{"type": "request", "id": "1", "method": "client.reply", "payload": map[string]any{
		"call_id": question.Payload.CallID, "result": result,
	}})
}

// tools/test-server.sh runs it on a throwaway Rex Server with the plugin.
func TestAskRealRex(t *testing.T) {
	session := os.Getenv("RAPTORPACK_PROMPT_SESSION")
	if session == "" {
		t.Skip("run by tools/test-server.sh")
	}
	socket, err := rex.Endpoint(func(string) string { return os.Getenv("RAPTORPACK_PROMPT_SERVER") }, "")
	uiMust(t, err)
	p := &prompter{socket: socket}
	ask := func(ctx context.Context) <-chan asked {
		return startAsk(ctx, p, missedAction, missedItems("a", "b"), session)
	}
	answered := func(done <-chan asked, want string) {
		t.Helper()
		select {
		case got := <-done:
			if got.err != nil || got.result != want {
				t.Errorf("got %s, %v, want %s", got.result, got.err, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no answer, want %s", want)
		}
	}

	answered(ask(testContext(t)), `{"reason":"no_client"}`)

	app := newStandIn(t, socket)
	done := ask(testContext(t))
	question := app.next("client_prompt_requested")
	prompt := question.Payload.Prompt
	if prompt.Title != "Missed routines" || len(prompt.Items) != 2 || prompt.Items[1]["id"] != "b" || prompt.Items[1]["title"] != "Run b" {
		t.Errorf("the question is %+v", prompt)
	}
	if limit := time.Duration(question.Payload.TimeoutMS) * time.Millisecond; limit < 9*time.Minute || limit >= promptLimit {
		t.Errorf("Rex waits %v for an answer, and ask %v", limit, promptLimit)
	}

	// The daemon's own connection does other things meanwhile, an action too.
	daemon, err := rex.Dial(testContext(t), socket)
	uiMust(t, err)
	defer daemon.Close()
	soon, cancel := context.WithTimeout(testContext(t), 5*time.Second)
	defer cancel()
	_, err = daemon.Call(soon, "session.attach", map[string]any{"session_id": session}, nil)
	uiMust(t, err)
	_, err = daemon.Call(soon, "client.action", map[string]any{
		"action": "raptorpack_sidecar_auto_show", "args": map[string]any{"on": true}, "session_id": session,
	}, nil)
	uiMust(t, err)
	select {
	case got := <-done:
		t.Fatalf("answered before the app did: %+v", got)
	default:
	}

	app.reply(question, map[string]any{"ids": []string{"b"}})
	answered(done, `{"choice":"b"}`)

	done = ask(testContext(t))
	app.reply(app.next("client_prompt_requested"), map[string]any{"cancelled": true})
	answered(done, `{"reason":"cancelled"}`)

	// A daemon that stops takes its question with it.
	ctx, stop := context.WithCancel(testContext(t))
	done = ask(ctx)
	app.next("client_prompt_requested")
	stop()
	if got := <-done; !errors.Is(got.err, context.Canceled) {
		t.Errorf("a cancelled question: %+v", got)
	}
	if ended := app.next("client_prompt_ended"); ended.Payload.Reason != "cancelled" {
		t.Errorf("the app's question ended with %q", ended.Payload.Reason)
	}
}

// tools/test-e2e.sh runs it as the user's Rex app. It answers one question for each line
// of the answers, which are a part of the question's title, a tab and the result.
func TestStandInAnswers(t *testing.T) {
	answers := os.Getenv("RAPTORPACK_STANDIN_ANSWERS")
	if answers == "" {
		t.Skip("run by tools/test-e2e.sh")
	}
	socket, err := rex.Endpoint(func(string) string { return os.Getenv("RAPTORPACK_PROMPT_SERVER") }, "")
	uiMust(t, err)
	app := newStandIn(t, socket)
	uiMust(t, os.WriteFile(os.Getenv("RAPTORPACK_STANDIN_READY"), nil, 0o600))
	for line := range strings.Lines(answers) {
		title, result, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		question := app.next("client_prompt_requested")
		if got := question.Payload.Prompt.Title; !strings.Contains(got, title) {
			t.Fatalf("Rex asks %q, want %q", got, title)
		}
		app.reply(question, json.RawMessage(result))
		<-app.taken // Rex forgets a reply of an app that leaves at once
	}
}
