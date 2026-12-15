package rextest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

type frame struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Seq     uint64          `json:"seq"`
	Payload json.RawMessage `json:"payload"`
	Error   *rex.Error      `json:"error"`
}

type client struct {
	t      *testing.T
	ws     *websocket.Conn
	id     string
	lastID string
	events []rex.Event // not yet looked at
}

type object map[string]any

func connect(t *testing.T, s *rextest.Server) *client {
	t.Helper()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", s.Socket)
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://rex/api/control", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: transport}, Subprotocols: []string{"rex.control.v1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	ws.SetReadLimit(1 << 20)
	c := &client{t: t, ws: ws}
	c.write(object{"type": "hello", "api_revision": 37, "client": object{"name": "test", "label": "test"}})
	var welcome struct {
		Type   string
		Client struct{ ID string }
	}
	if err := c.read(&welcome); err != nil || welcome.Type != "welcome" || welcome.Client.ID == "" {
		t.Fatalf("welcome %+v, %v", welcome, err)
	}
	c.id = welcome.Client.ID
	return c
}

func (c *client) write(v any) {
	c.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := c.ws.Write(c.t.Context(), websocket.MessageText, data); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) read(v any) error {
	ctx, cancel := context.WithTimeout(c.t.Context(), 10*time.Second)
	defer cancel()
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// next returns the next answer, or nil after it kept an event.
func (c *client) next() *frame {
	c.t.Helper()
	var f frame
	if err := c.read(&f); err != nil {
		c.t.Fatal(err)
	}
	if f.Type == "response" {
		return &f
	}
	e, err := rex.DecodeEvent(f.Seq, f.Payload)
	if err != nil || f.Type != "event" {
		c.t.Fatalf("frame %+v, %v", f, err)
	}
	c.events = append(c.events, e)
	return nil
}

func (c *client) send(method string, payload any) {
	c.t.Helper()
	c.lastID += "x"
	c.write(object{"type": "request", "id": c.lastID, "method": method, "payload": payload})
}

// call returns the answer's seq, and the error's code or an empty one.
func (c *client) call(method string, payload, out any) (uint64, string) {
	c.t.Helper()
	c.send(method, payload)
	f := c.next()
	for f == nil {
		f = c.next()
	}
	if f.ID != c.lastID {
		c.t.Fatalf("answer to %s, want %s", f.ID, c.lastID)
	}
	if f.Error != nil {
		return f.Seq, f.Error.Code
	}
	if out != nil {
		if err := json.Unmarshal(f.Payload, out); err != nil {
			c.t.Fatal(err)
		}
	}
	return f.Seq, ""
}

func (c *client) must(method string, payload, out any) uint64 {
	c.t.Helper()
	seq, code := c.call(method, payload, out)
	if code != "" {
		c.t.Fatalf("%s: %s", method, code)
	}
	return seq
}

// types returns the events since the last time, with the server's answer to
// another call as the mark that all of them are here.
func (c *client) types() []string {
	c.t.Helper()
	c.must("server.status", nil, nil)
	var types []string
	for _, e := range c.events {
		types = append(types, e.Type)
	}
	c.events = nil
	return types
}

func TestAttachRules(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	work := s.AddSession("work")
	_, pane := s.AddTab(work, "editor")
	c := connect(t, s)

	var list struct{ Sessions []rex.Session }
	c.must("session.list", nil, &list)
	if !slices.Equal(list.Sessions, []rex.Session{{SessionID: work, Label: "work"}}) {
		t.Errorf("sessions %+v", list.Sessions)
	}
	refused := func(method string, payload object, want string) {
		t.Helper()
		if _, code := c.call(method, payload, nil); code != want {
			t.Errorf("%s gave %q, want %q", method, code, want)
		}
	}
	process := object{"session_id": work, "block_id": pane, "method": "process"}
	refused("session.view", object{"session_id": work}, rex.CodeConflict)
	refused("block.method", process, rex.CodeConflict)
	refused("session.attach", object{"session_id": "nope"}, rex.CodeSessionNotFound)

	var attached rex.Attached
	c.must("session.attach", object{"session_id": work}, &attached)
	if attached.ClientID != c.id || attached.View.Windows[0].FocusedBlockID != pane {
		t.Errorf("attached %+v", attached)
	}
	c.must("session.view", object{"session_id": work}, nil)
	c.must("block.method", process, nil)
	refused("block.method", object{"session_id": work, "block_id": "nope", "method": "process"}, rex.CodeNotFound)
	refused("block.method", object{"session_id": work, "block_id": pane, "method": "nope"}, rex.CodeMethodNotFound)
	refused("nope", nil, rex.CodeMethodNotFound)

	// A connection that only attached hears nothing of other sessions.
	c.types()
	other := s.AddSession("other")
	s.AddTab(other, "")
	s.SetTitle(pane, "hi")
	if got := c.types(); !slices.Equal(got, []string{"title_changed"}) {
		t.Errorf("events %v", got)
	}
}

func TestBootstrap(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	first := s.AddSession("first")
	second := s.AddSession("second")

	var got rex.Bootstrap
	c := connect(t, s)
	c.must("session.bootstrap", object{"event_scope": "all", "attach_session_ids": []string{second, "gone"}}, &got)
	if len(got.AttachAll.Sessions) != 2 || len(got.AttachedSessions) != 1 ||
		got.AttachedSessions[0].View.SessionID != second || got.SelectedSession != nil || got.ServerStatus.InstanceID == "" {
		t.Errorf("bootstrap %+v", got)
	}

	// It hears of a new session, and must still attach to it.
	third := s.AddSession("third")
	if got := c.types(); !slices.Equal(got, []string{"client_connected", "session_created"}) {
		t.Errorf("events %v", got)
	}
	if _, code := c.call("session.view", object{"session_id": third}, nil); code != rex.CodeConflict {
		t.Errorf("view before attach gave %q", code)
	}

	got = rex.Bootstrap{}
	connect(t, s).must("session.bootstrap", object{"event_scope": "all"}, &got)
	if got.SelectedSession == nil || got.SelectedSession.Session.SessionID != first || got.AttachedSessions != nil {
		t.Errorf("without IDs the server picks one: %+v", got)
	}
}

func TestNumberAsID(t *testing.T) {
	testenv.Isolate(t)
	c := connect(t, rextest.New(t))
	c.write(object{"type": "request", "id": 1, "method": "server.status"})
	if err := c.read(&frame{}); websocket.CloseStatus(err) != -1 || err == nil {
		t.Errorf("got %v, want a dropped connection", err)
	}
}

func follow(t *testing.T, s *rextest.Server, sessions ...string) *client {
	t.Helper()
	c := connect(t, s)
	c.must("session.bootstrap", object{"event_scope": "all", "attach_session_ids": sessions}, nil)
	c.types()
	return c
}

func TestEvents(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	work := s.AddSession("work")
	tab, pane := s.AddTab(work, "editor")
	c := follow(t, s, work)
	heard := func(what string, want ...string) {
		t.Helper()
		if got := c.types(); !slices.Equal(got, want) {
			t.Errorf("%s: events %v, want %v", what, got, want)
		}
	}

	tab2, pane2 := s.AddTab(work, "logs")
	heard("tab", "window_created", "block_created", "active_window_changed", "session_view_changed")
	split := s.AddSplit(pane)
	heard("split", "block_created", "session_view_changed")
	float := s.AddFloat(tab)
	heard("float", "block_created", "session_view_changed")
	s.Focus(split)
	heard("focus", "active_window_changed", "session_view_changed")
	s.LabelSession(work, "home")
	heard("session label", "session_label_changed", "session_view_changed")
	s.LabelTab(tab, "code")
	heard("tab label", "window_label_changed", "session_view_changed")
	s.LabelPane(pane, "main")
	heard("pane label", "session_view_changed")
	s.SetProcess(pane, rex.Process{Foreground: &rex.Proc{PID: 5, Name: "claude"}})
	heard("process", "process_changed")
	s.SetStatus(pane, rex.StatusRecord{State: "working"}, rex.StatusRecord{ID: "a", State: "working"})
	heard("status", "program_status_changed", "program_status_changed")
	s.SetStatus(pane, rex.StatusRecord{State: "working"})
	heard("status removed", "program_status_removed")

	var view rex.View
	c.must("session.view", object{"session_id": work}, &view)
	if w := view.Windows[0]; view.Label != "home" || view.ActiveWindowID != tab || w.Label != "code" ||
		w.FocusedBlockID != split || len(w.Layers) != 2 || w.Layers[1].Blocks[0].BlockID != float ||
		w.Layers[0].Blocks[0].Label != "main" || w.Layers[0].Blocks[1].BlockID != split {
		t.Errorf("view %+v", view)
	}

	s.MovePane(split, tab2)
	heard("move", "session_view_changed")
	s.ClosePane(float)
	heard("close", "block_closed", "session_view_changed")
	s.ClosePane(pane)
	heard("last of the tab", "block_closed", "window_closed", "active_window_changed", "session_view_changed")
	view = rex.View{}
	c.must("session.view", object{"session_id": work}, &view)
	if len(view.Windows) != 1 || view.ActiveWindowID != tab2 || view.Windows[0].FocusedBlockID != pane2 ||
		len(view.Windows[0].Layers[0].Blocks) != 2 {
		t.Errorf("view %+v", view)
	}
	s.RemoveSession(work)
	heard("session ends", "block_closed", "block_closed", "session_destroyed")
}

func TestSeq(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	work := s.AddSession("work")
	_, pane := s.AddTab(work, "")
	c := connect(t, s)

	// The change comes after the answer was made and arrives before it.
	s.BeforeAnswer("session.bootstrap", func() { s.SetTitle(pane, "new") })
	seq := c.must("session.bootstrap", object{"event_scope": "all", "attach_session_ids": []string{work}}, nil)
	if len(c.events) != 2 || c.events[0].Seq != seq || c.events[1].Seq != seq+1 || c.events[1].Type != "title_changed" {
		t.Errorf("answer %d, events %+v", seq, c.events)
	}
	if next := c.must("server.status", nil, nil); next != seq+1 {
		t.Errorf("a later answer has seq %d", next)
	}

	// A held answer doesn't hold up the others.
	release := make(chan struct{})
	s.BeforeAnswer("session.list", func() { <-release })
	c.send("session.list", nil)
	held := c.lastID
	c.must("server.status", nil, nil)
	close(release)
	if f := c.next(); f == nil || f.ID != held {
		t.Errorf("held answer %+v", f)
	}
}

func TestTerminal(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	work := s.AddSession("work")
	_, pane := s.AddTab(work, "")
	c := follow(t, s, work)
	block := func(method string, args, out any) {
		t.Helper()
		c.must("block.method", object{"session_id": work, "block_id": pane, "method": method, "args": args}, out)
	}

	process := rex.Process{Foreground: &rex.Proc{PID: 5, Name: "claude"}, Ancestors: []rex.Proc{{PID: 4, Name: "zsh"}}}
	s.SetProcess(pane, process)
	s.SetStatus(pane, rex.StatusRecord{State: "blocked", Kind: "question"})
	s.SetTitle(pane, "✳ Fix it")
	s.SetScreen(pane, "$ claude\n")

	var gotProcess rex.Process
	block("process", nil, &gotProcess)
	if !reflect.DeepEqual(gotProcess, process) {
		t.Errorf("process %+v", gotProcess)
	}
	var status rex.ProgramStatus
	block("program_status", nil, &status)
	if got := rex.PaneState(status.Records); got != (rex.PaneStatus{State: "blocked", Kind: "question"}) {
		t.Errorf("status %+v", got)
	}
	var text struct{ Title, Content string }
	block("title", nil, &text)
	block("format", object{"trim": true}, &text)
	if text.Title != "✳ Fix it" || text.Content != "$ claude\n" {
		t.Errorf("title and screen %+v", text)
	}

	block("input", object{"parts": []object{{"paste": "hi"}}}, nil)
	want := []rextest.Call{{
		Method: "input", SessionID: work, BlockID: pane, Payload: json.RawMessage(`{"parts":[{"paste":"hi"}]}`),
	}}
	if got := s.Calls("input"); !reflect.DeepEqual(got, want) {
		t.Errorf("calls %+v", got)
	}
}

type failures struct {
	testing.TB
	texts []string
}

func (f *failures) Errorf(format string, args ...any) {
	f.texts = append(f.texts, fmt.Sprintf(format, args...))
}

func TestOwnership(t *testing.T) {
	testenv.Isolate(t)
	failed := &failures{TB: t}
	s := rextest.New(failed)
	work := s.AddSession("work")
	tab, pane := s.AddTab(work, "")
	c := follow(t, s, work)
	layout := object{"block": object{"flavor": "com.superlogical.terminal.shell", "label": "mine"}}

	var split, float struct {
		BlockIDs []string `json:"block_ids"`
	}
	c.must("session.new_split", object{
		"session_id": work, "anchor_id": pane, "direction": "horizontal", "side": "before", "layout": layout, "focus": true,
	}, &split)
	c.must("session.new_layer", object{
		"session_id": work, "window_id": tab, "bounds": []float64{0, 0, 1, 1}, "layout": layout,
	}, &float)
	owners := func() map[string]string {
		var v rex.View
		c.must("session.view", object{"session_id": work}, &v)
		owners := map[string]string{}
		for _, l := range v.Windows[0].Layers {
			for _, b := range l.Blocks {
				owners[b.BlockID] = b.Owner
			}
		}
		if v.Windows[0].Layers[0].Blocks[0].BlockID != split.BlockIDs[0] || v.Windows[0].FocusedBlockID != split.BlockIDs[0] {
			t.Errorf("the split isn't first and focused: %+v", v)
		}
		return owners
	}
	if got := owners(); !reflect.DeepEqual(got, map[string]string{pane: "", split.BlockIDs[0]: c.id, float.BlockIDs[0]: c.id}) {
		t.Errorf("owners %v", got)
	}

	c.types()
	c.must("session.disown_block", object{"session_id": work, "block_ids": split.BlockIDs}, nil)
	if got := c.types(); !slices.Equal(got, []string{"block_owner_changed", "session_view_changed"}) {
		t.Errorf("events %v", got)
	}
	if got := owners(); got[split.BlockIDs[0]] != "" || got[float.BlockIDs[0]] != c.id {
		t.Errorf("owners after disown %v", got)
	}

	if len(failed.texts) != 0 {
		t.Errorf("failed the test early: %v", failed.texts)
	}
	c.call("session.disown_block", object{"session_id": work, "block_ids": []string{}}, nil)
	if len(failed.texts) != 1 || !strings.Contains(failed.texts[0], "disown_block") {
		t.Errorf("an empty list must fail the test: %v", failed.texts)
	}
}

func TestClients(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	app := s.AddApp()
	c := connect(t, s)

	ids := func(payload object) (ids []string) {
		var list struct {
			Clients []struct {
				ClientID string `json:"client_id"`
			}
		}
		c.must("client.list", payload, &list)
		for _, client := range list.Clients {
			ids = append(ids, client.ClientID)
		}
		return ids
	}
	if got := ids(nil); !slices.Equal(got, []string{app, c.id}) {
		t.Errorf("clients %v", got)
	}
	if got := ids(object{"kinds": []string{"app"}}); !slices.Equal(got, []string{app}) {
		t.Errorf("apps %v", got)
	}

	perform := object{"client_id": app, "action": "session.select", "args": object{"session_id": "s"}}
	c.must("client.perform", perform, nil)
	if calls := s.Calls("client.perform"); len(calls) != 1 || !strings.Contains(string(calls[0].Payload), "session.select") {
		t.Errorf("calls %+v", calls)
	}
	if _, code := c.call("client.perform", object{"client_id": "gone", "action": "x"}, nil); code != rex.CodeNotFound {
		t.Errorf("an unknown client gave %q", code)
	}
}

func TestRestart(t *testing.T) {
	testenv.Isolate(t)
	s := rextest.New(t)
	work := s.AddSession("work")
	c := follow(t, s, work)
	instance := func(c *client) string {
		var status rex.ServerStatus
		c.must("server.status", nil, &status)
		return status.InstanceID
	}
	before := instance(c)

	s.DropConnections()
	if err := c.read(&frame{}); err == nil {
		t.Fatal("the connection is still open")
	}
	c = connect(t, s)
	if got := instance(c); got != before {
		t.Errorf("instance %s became %s without a restart", before, got)
	}
	if _, code := c.call("session.view", object{"session_id": work}, nil); code != rex.CodeConflict {
		t.Errorf("a new connection is still attached: %q", code)
	}

	s.Restart()
	if err := c.read(&frame{}); err == nil {
		t.Fatal("the connection is still open")
	}
	c = follow(t, s, work)
	if instance(c) == before {
		t.Error("the same instance after a restart")
	}
}
