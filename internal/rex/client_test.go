package rex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

type object map[string]any

const welcome = `{"type":"welcome","protocol":"rex.control.v1","limits":{"max_message_bytes":1000},
	"client":{"id":"client:1","reconnect_token":"secret-1"}}`

func setup(t *testing.T) context.Context {
	testenv.Isolate(t)
	rex.Tune(t, 5*time.Millisecond, 100)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func dial(ctx context.Context, t *testing.T, socket string) *rex.Client {
	t.Helper()
	c, err := rex.Dial(ctx, socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func next(ctx context.Context, t *testing.T, c *rex.Client) rex.Event {
	t.Helper()
	select {
	case e, ok := <-c.Events():
		if !ok {
			t.Fatal("no more events")
		}
		return e
	case <-ctx.Done():
		t.Fatal("no event came")
	}
	return rex.Event{}
}

// waitFor skips the events before one of a type.
func waitFor(ctx context.Context, t *testing.T, c *rex.Client, typ string) rex.Event {
	t.Helper()
	for {
		if e := next(ctx, t, c); e.Type == typ {
			return e
		}
	}
}

func bootstrap(ctx context.Context, t *testing.T, c *rex.Client, sessions ...string) rex.Bootstrap {
	t.Helper()
	var b rex.Bootstrap
	ids := append([]string{}, sessions...) // with null, Rex attaches one it picks
	if _, err := c.Call(ctx, "session.bootstrap", object{"event_scope": "all", "attach_session_ids": ids}, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// serve is a server that says what f says, for what rextest never does. f gets
// the number of the connection, from 1.
func serve(t *testing.T, f func(n int, ws *websocket.Conn)) string {
	t.Helper()
	var n atomic.Int64
	return serveHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1"}})
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		f(int(n.Add(1)), ws)
	})
}

func serveHTTP(t *testing.T, f http.HandlerFunc) string {
	t.Helper()
	dir, err := os.MkdirTemp(os.Getenv("RAPTORPACK_HOME"), "") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "rex.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(f)
	_ = server.Listener.Close()
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return socket
}

func say(ws *websocket.Conn, message string) {
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(message))
}

func hear(ws *websocket.Conn) ([]byte, error) {
	_, data, err := ws.Read(context.Background())
	return data, err
}

func TestCalls(t *testing.T) {
	ctx := setup(t)
	s := rextest.New(t)
	session := s.AddSession("work")
	_, pane := s.AddTab(session, "editor")
	c := dial(ctx, t, s.Socket)

	var refusal *rex.Error
	if _, err := c.Call(ctx, "session.view", object{"session_id": session}, nil); !errors.As(err, &refusal) || refusal.Code != rex.CodeConflict {
		t.Errorf("a view before attach: %v", err)
	}
	var attached rex.Attached
	if _, err := c.Call(ctx, "session.attach", object{"session_id": session}, &attached); err != nil || attached.View.Label != "work" {
		t.Errorf("attach: %+v, %v", attached, err)
	}
	var process rex.Process
	if _, err := c.Block(ctx, session, pane, "process", nil, &process); err != nil || process.Foreground == nil {
		t.Errorf("process: %+v, %v", process, err)
	}
	if _, err := c.Block(ctx, session, pane, "input", object{"parts": []object{{"key": "enter"}}}, nil); err != nil {
		t.Error(err)
	}
	if got := s.Calls("input"); len(got) != 1 || got[0].BlockID != pane || string(got[0].Payload) != `{"parts":[{"key":"enter"}]}` {
		t.Errorf("input arrived as %+v", got)
	}
	if state := c.State(); !state.Connected || state.Err != nil {
		t.Errorf("state %+v", state)
	}
}

func TestServerStatusListsPlugins(t *testing.T) {
	ctx := setup(t)
	s := rextest.New(t)
	s.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 42})
	var status rex.ServerStatus
	if _, err := dial(ctx, t, s.Socket).Call(ctx, "server.status", nil, &status); err != nil ||
		len(status.Plugins) != 1 || status.Plugins[0].PID != 42 {
		t.Errorf("status %+v, %v", status, err)
	}
}

func TestReloadAndRestart(t *testing.T) {
	ctx := setup(t)
	s := rextest.New(t)
	s.SetPlugins(rex.Plugin{Name: "raptorpack", PID: 42})
	c := dial(ctx, t, s.Socket)

	if err := c.PluginRestart(ctx, "raptorpack"); err != nil {
		t.Error(err)
	}
	if err := c.ConfigReload(ctx); err != nil {
		t.Error(err)
	}
	var refusal *rex.Error
	if err := c.PluginRestart(ctx, "gone"); !errors.As(err, &refusal) || refusal.Code != rex.CodePluginNotFound {
		t.Errorf("an unknown plugin: %v", err)
	}
	s.FailReload("module nope not found")
	if err := c.ConfigReload(ctx); err == nil || !strings.Contains(err.Error(), "module nope not found") {
		t.Errorf("a broken configuration: %v", err)
	}
	s.Refuse("server.config_reload", "", rex.CodeNotSupported)
	if err := c.ConfigReload(ctx); !errors.As(err, &refusal) || refusal.Code != rex.CodeNotSupported {
		t.Errorf("a refused reload: %v", err)
	}
}

func TestReloadDiagnostics(t *testing.T) {
	ctx := setup(t)
	reload := func(diagnostics string) error {
		t.Helper()
		socket := serve(t, func(_ int, ws *websocket.Conn) {
			_, _ = hear(ws)
			say(ws, welcome)
			_, _ = hear(ws)
			say(ws, `{"type":"response","id":"1","seq":0,"payload":{"generation":2,"diagnostics":`+diagnostics+`}}`)
			_, _ = hear(ws)
		})
		return dial(ctx, t, socket).ConfigReload(ctx)
	}
	warning := `{"severity":"warning","source":"init.lua:1","message":"odd"}`
	for _, fine := range []string{"null", "[]", "[" + warning + "]"} {
		if err := reload(fine); err != nil {
			t.Errorf("%s: %v", fine, err)
		}
	}
	err := reload(`[` + warning + `,{"severity":"error","source":"init.lua:2","message":"no nope"},{"severity":"error","message":"boom"}]`)
	if want := "Rex's configuration has errors: init.lua:2: no nope; boom"; err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
}

func TestEventsDuringCall(t *testing.T) {
	ctx := setup(t)
	s := rextest.New(t)
	session := s.AddSession("work")
	_, pane := s.AddTab(session, "editor")
	c := dial(ctx, t, s.Socket)
	bootstrap(ctx, t, c, session)

	s.BeforeAnswer("session.view", func() {
		for i := range 3 {
			s.SetTitle(pane, fmt.Sprint(i))
		}
	})
	// Nobody reads the events until the answer is here.
	seq, err := c.Call(ctx, "session.view", object{"session_id": session}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		e := waitFor(ctx, t, c, "title_changed")
		want := rex.Event{
			Seq: seq + uint64(i) + 1, Type: "title_changed", SessionID: session, BlockID: pane,
			Payload: json.RawMessage(fmt.Sprintf(`{"title":"%d"}`, i)),
		}
		if !reflect.DeepEqual(e, want) {
			t.Errorf("got %+v, want %+v", e, want)
		}
	}
}

func TestCancelledCallKeepsConnection(t *testing.T) {
	ctx := setup(t)
	s := rextest.New(t)
	c := dial(ctx, t, s.Socket)
	arrived, finish := make(chan struct{}), make(chan struct{})
	s.BeforeAnswer("session.list", func() { close(arrived); <-finish })
	short, cancel := context.WithCancel(ctx)
	go func() { <-arrived; cancel() }()
	if _, err := c.Call(short, "session.list", nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	close(finish)
	if _, err := c.Call(ctx, "server.status", nil, nil); err != nil {
		t.Error(err)
	}
}

func TestRefused(t *testing.T) {
	ctx := setup(t)
	answer := func(message string) func(int, *websocket.Conn) {
		return func(_ int, ws *websocket.Conn) {
			_, _ = hear(ws)
			say(ws, message)
			_, _ = hear(ws)
		}
	}
	refuse := func(want, socket string) {
		t.Helper()
		c, err := rex.Dial(ctx, socket)
		if err == nil {
			c.Close()
			t.Errorf("no error, want %q", want)
		} else if text := fmt.Sprintf("%v %+v %#v", err, err, err); !strings.Contains(text, want) || strings.Contains(text, "secret") {
			t.Errorf("got %s, want %q", text, want)
		}
	}
	refuse("no such file", filepath.Join(t.TempDir(), "none"))
	refuse("403", serveHTTP(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	refuse("doesn't speak", serveHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if ws, err := websocket.Accept(w, r, nil); err == nil {
			_, _ = hear(ws)
		}
	}))
	refuse("no common API revision", serve(t, func(_ int, ws *websocket.Conn) {
		_, _ = hear(ws)
		_ = ws.Close(websocket.StatusPolicyViolation, "no common API revision: update the client")
	}))
	refuse("welcome", serve(t, answer(strings.Replace(welcome, "control.v1", "control.v2", 1))))
	refuse("welcome", serve(t, answer(`{"type":"event","payload":"secret"}`)))
	refuse("welcome", serve(t, answer(`{"type":"welcome","client":{"reconnect_token":"secret`)))
}

func TestSilentServer(t *testing.T) {
	ctx := setup(t)
	rex.TuneHandshake(t, 20*time.Millisecond)
	socket := serve(t, func(_ int, ws *websocket.Conn) {
		_, _ = hear(ws)
		_, _ = hear(ws)
	})
	if _, err := rex.Dial(ctx, socket); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Errorf("got %v", err)
	}
}

func TestMessageLimit(t *testing.T) {
	ctx := setup(t)
	socket := serve(t, func(n int, ws *websocket.Conn) {
		_, _ = hear(ws)
		say(ws, welcome)
		for {
			data, err := hear(ws)
			if err != nil {
				return
			}
			var request struct{ ID, Method string } // Rex only takes a string as ID
			if err := json.Unmarshal(data, &request); err != nil {
				t.Error(err)
			}
			filler := ""
			if request.Method == "long" {
				filler = strings.Repeat("x", 1000)
			}
			say(ws, fmt.Sprintf(`{"type":"response","id":%q,"seq":%d,"payload":{"filler":%q}}`, request.ID, n, filler))
		}
	})
	c := dial(ctx, t, socket)

	if _, err := c.Call(ctx, "short", strings.Repeat("x", 1000), nil); err == nil || errors.Is(err, rex.ErrDisconnected) {
		t.Errorf("a long request: %v", err)
	}
	if seq, err := c.Call(ctx, "short", nil, nil); err != nil || seq != 1 {
		t.Errorf("on connection %d: %v", seq, err)
	}
	_, err := c.Call(ctx, "long", nil, nil)
	if !errors.Is(err, rex.ErrDisconnected) || !errors.Is(err, websocket.ErrMessageTooBig) {
		t.Errorf("a long answer: %v", err)
	}
	waitFor(ctx, t, c, rex.EventReconnected)
	if seq, err := c.Call(ctx, "short", nil, nil); err != nil || seq != 2 {
		t.Errorf("on connection %d: %v", seq, err)
	}
}

func TestReconnect(t *testing.T) {
	ctx := setup(t)
	s := rextest.New(t)
	session := s.AddSession("work")
	_, pane := s.AddTab(session, "editor")
	c := dial(ctx, t, s.Socket)
	before := bootstrap(ctx, t, c, session)

	s.SetTitle(pane, "last")
	waitFor(ctx, t, c, "title_changed")
	s.BeforeAnswer("session.view", s.Restart)
	if _, err := c.Call(ctx, "session.view", object{"session_id": session}, nil); !errors.Is(err, rex.ErrDisconnected) {
		t.Errorf("a call in flight: %v", err)
	}
	for _, want := range []string{rex.EventLost, rex.EventReconnected} {
		if e := next(ctx, t, c); !reflect.DeepEqual(e, rex.Event{Type: want}) {
			t.Errorf("got %+v, want %s", e, want)
		}
	}

	var refusal *rex.Error
	if _, err := c.Call(ctx, "session.view", object{"session_id": session}, nil); !errors.As(err, &refusal) || refusal.Code != rex.CodeConflict {
		t.Errorf("a view before bootstrap: %v", err)
	}
	after := bootstrap(ctx, t, c, session)
	if after.ServerStatus.InstanceID == before.ServerStatus.InstanceID || after.ClientID == before.ClientID {
		t.Errorf("still %+v", after)
	}
	s.SetTitle(pane, "new")
	if e := waitFor(ctx, t, c, "title_changed"); string(e.Payload) != `{"title":"new"}` {
		t.Errorf("got %s", e.Payload)
	}
}

func TestReconnectKeepsTrying(t *testing.T) {
	ctx := setup(t)
	retry := make(chan struct{})
	socket := serve(t, func(n int, ws *websocket.Conn) {
		_, _ = hear(ws)
		switch n {
		case 1:
			say(ws, welcome)
		case 2, 3:
			_ = ws.Close(websocket.StatusPolicyViolation, "not yet")
		case 4:
			<-retry
			say(ws, welcome)
			_, _ = hear(ws)
		}
	})
	c := dial(ctx, t, socket)
	if e := next(ctx, t, c); e.Type != rex.EventLost {
		t.Errorf("got %+v", e)
	}
	for !strings.Contains(fmt.Sprint(c.State().Err), "not yet") {
		if ctx.Err() != nil {
			t.Fatalf("state %+v", c.State())
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := c.Call(ctx, "server.status", nil, nil); c.State().Connected || !errors.Is(err, rex.ErrDisconnected) {
		t.Errorf("%+v, a call gave %v", c.State(), err)
	}
	close(retry)
	if e := next(ctx, t, c); e.Type != rex.EventReconnected || !c.State().Connected {
		t.Errorf("got %+v, %+v", e, c.State())
	}
}

func TestSlowReceiver(t *testing.T) {
	ctx := setup(t)
	rex.Tune(t, 5*time.Millisecond, 10)
	s := rextest.New(t)
	session := s.AddSession("work")
	_, pane := s.AddTab(session, "editor")
	c := dial(ctx, t, s.Socket)
	bootstrap(ctx, t, c)

	for i := range 50 {
		s.SetTitle(pane, fmt.Sprint(i))
	}
	for len(c.Events()) < 11 { // the limit, and the loss
		if ctx.Err() != nil {
			t.Fatalf("%d events wait", len(c.Events()))
		}
		time.Sleep(time.Millisecond)
	}
	for i := range 10 {
		if e, want := next(ctx, t, c), fmt.Sprintf(`{"title":"%d"}`, i); string(e.Payload) != want {
			t.Fatalf("got %+v, want %s", e, want)
		}
	}
	for _, want := range []string{rex.EventLost, rex.EventReconnected} {
		if e := next(ctx, t, c); e.Type != want {
			t.Errorf("got %+v, want %s", e, want)
		}
	}
	bootstrap(ctx, t, c)
	s.SetTitle(pane, "new")
	if e := next(ctx, t, c); string(e.Payload) != `{"title":"new"}` {
		t.Errorf("got %+v", e)
	}
}

func TestClose(t *testing.T) {
	ctx := setup(t)
	goodbye := make(chan error, 1)
	socket := serve(t, func(_ int, ws *websocket.Conn) {
		_, _ = hear(ws)
		say(ws, welcome)
		_, err := hear(ws)
		goodbye <- err
	})
	c := dial(ctx, t, socket)
	c.Close()
	if err := <-goodbye; websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("the server heard %v", err)
	}
	if e, ok := <-c.Events(); ok {
		t.Errorf("got %+v", e)
	}
	if _, err := c.Call(ctx, "server.status", nil, nil); c.State().Connected || !errors.Is(err, rex.ErrDisconnected) {
		t.Errorf("%+v, a call gave %v", c.State(), err)
	}
	if text := fmt.Sprintf("%+v", c); strings.Contains(text, "secret") {
		t.Error("the client keeps the reconnect token")
	}
}

func TestInput(t *testing.T) {
	ctx := setup(t)
	s := rextest.New(t)
	session := s.AddSession("work")
	_, pane := s.AddTab(session, "editor")
	typed := func(c *rex.Client) error {
		_, err := c.Block(ctx, session, pane, "input", object{"parts": []any{object{"key": "enter"}}}, nil)
		return err
	}

	c := dial(ctx, t, s.Socket)
	bootstrap(ctx, t, c, session)
	if c.State().NoInput {
		t.Error("Rex Server 1.0.2 has input")
	}
	if err := typed(c); err != nil {
		t.Fatal(err)
	}

	// Rex's help document leaves input out.
	s.BeRex101()
	old := dial(ctx, t, s.Socket)
	bootstrap(ctx, t, old, session)
	if !old.State().NoInput {
		t.Error("Rex Server 1.0.1 has no input")
	}
	if err := typed(old); !errors.Is(err, rex.ErrNoInput) {
		t.Errorf("got %v", err)
	}
	if got := len(s.Calls("input")); got != 1 {
		t.Errorf("%d input calls, want only the first client's", got)
	}
}

// A help document that says nothing about input leaves it to the first call.
func TestInputRefused(t *testing.T) {
	ctx := setup(t)
	s := rextest.New(t)
	session := s.AddSession("work")
	_, pane := s.AddTab(session, "editor")
	c := dial(ctx, t, s.Socket)
	bootstrap(ctx, t, c, session)
	s.Refuse("input", pane, rex.CodeMethodNotFound)
	for range 2 {
		if _, err := c.Block(ctx, session, pane, "input", nil, nil); !errors.Is(err, rex.ErrNoInput) {
			t.Errorf("got %v", err)
		}
	}
	if got := len(s.Calls("input")); got != 1 || !c.State().NoInput {
		t.Errorf("%d input calls, NoInput %v: want 1 and true", got, c.State().NoInput)
	}
	if _, err := c.Block(ctx, session, pane, "title", nil, nil); err != nil {
		t.Errorf("other methods: %v", err)
	}

	s.Refuse("input", pane, "")
	s.DropConnections()
	waitFor(ctx, t, c, rex.EventReconnected)
	if c.State().NoInput {
		t.Error("another connection tries again")
	}
}
