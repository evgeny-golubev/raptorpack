// Package rextest is a fake Rex Server for tests. It knows sessions, tabs,
// panes, floats and the shares of splits, and does what Rex's documentation says.
package rextest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

const maxMessage = 1 << 20

// Server's methods that build or change something send the events Rex would.
type Server struct {
	Socket string

	t        testing.TB
	stop     context.CancelFunc
	handlers sync.WaitGroup

	mu       sync.Mutex
	stopped  bool
	lastID   int
	instance string
	started  time.Time
	sessions []*rex.View
	panes    map[string]*pane
	focused  []string // every pane that got the focus, the latest last
	apps     []string
	conns    []*conn
	calls    []Call
	before   map[string]func()
	refusals map[refused]string
	unloaded bool // our Lua, and so its block types
	answers  map[string][]any
	noInput  bool
	plugins  []rex.Plugin
	reload   string // the error in the configuration, or empty
}

type refused struct{ method, id string }

type pane struct {
	process       rex.Process
	status        []rex.StatusRecord
	ports         []rex.Port
	title, screen string
}

// Call is a request the server got, also one it refused.
type Call struct {
	Method    string // for a terminal's method its name, such as "input"
	SessionID string
	BlockID   string
	Payload   json.RawMessage // for a terminal's method its args
}

type conn struct {
	id       string
	label    string
	revision int // of the API, from the hello
	out      chan []byte
	drop     context.CancelFunc
	seq      uint64 // of the last event
	all      bool
	attached map[string]bool
}

// New starts a server that stops with the test.
func New(t testing.TB) *Server {
	t.Helper()
	// A Unix socket path is limited to 104 bytes, and t.TempDir is too long.
	dir, err := os.MkdirTemp("/tmp", "rextest-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	s := &Server{
		Socket:   filepath.Join(dir, "rex.sock"),
		t:        t,
		panes:    map[string]*pane{},
		before:   map[string]func(){},
		refusals: map[refused]string{},
		answers:  map[string][]any{},
		plugins:  []rex.Plugin{},
	}
	s.instance = s.newID("instance")

	listener, err := net.Listen("unix", s.Socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/control", func(w http.ResponseWriter, r *http.Request) { s.accept(ctx, w, r) })
	mux.HandleFunc("GET /api/help", s.help)
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		s.mu.Lock()
		s.stopped = true
		s.mu.Unlock()
		_ = server.Close()
		s.stop()
		s.handlers.Wait()
	})
	return s
}

// Calls returns the calls so far, or only those of the given methods.
func (s *Server) Calls(methods ...string) []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	var calls []Call
	for _, c := range s.calls {
		if len(methods) == 0 || slices.Contains(methods, c.Method) {
			calls = append(calls, c)
		}
	}
	return calls
}

// BeforeAnswer runs f once, when the next call of a method has its answer but
// hasn't sent it. Events that f causes arrive before the answer with a higher
// seq, and the connection's other calls go on while f blocks.
func (s *Server) BeforeAnswer(method string, f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.before[method] = f
}

// Refuse fails every call of a method about a session or pane with this code,
// or about nothing with an empty id, until the code is empty.
func (s *Server) Refuse(method, id, code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusals[refused{method, id}] = code
}

// Unload makes opening a block fail, as before Rex has loaded our Lua, or ends that.
func (s *Server) Unload(unloaded bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unloaded = unloaded
}

// Answer gives the next calls of a method these results, one each. Without any left it
// answers as before.
func (s *Server) Answer(method string, results ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[method] = append(s.answers[method], results...)
}

// BeRex101 makes the server answer as Rex Server 1.0.1, which has no terminal
// method input, to the connections made after.
func (s *Server) BeRex101() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noInput = true
}

// SetPlugins sets the Lua plugins that server.status lists from now on.
func (s *Server) SetPlugins(plugins ...rex.Plugin) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plugins = append([]rex.Plugin{}, plugins...)
}

// FailReload makes every later server.config_reload find this error in the
// configuration, until the text is empty. As in Rex, the call itself succeeds.
func (s *Server) FailReload(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload = text
}

// SetStarted sets the start time that server.status gives from now on.
func (s *Server) SetStarted(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = at
}

// help has the server's methods and the terminal's, in the shape of Rex's
// help document.
func (s *Server) help(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	terminal := []string{"process", "program_status", "title", "ports", "format", "write"}
	if !s.noInput {
		terminal = append(terminal, "input")
	}
	s.mu.Unlock()
	named := func(names ...string) []object {
		var list []object
		for _, n := range names {
			list = append(list, object{"name": n})
		}
		return list
	}
	_ = json.NewEncoder(w).Encode(object{
		"methods": named("server.status", "server.version", "server.config_reload", "server.plugin_restart", "session.list", "session.bootstrap", "session.attach",
			"session.view", "session.new_split", "session.new_layer", "session.resize_pane", "session.close_layer",
			"session.disown_block", "block.close", "block.method", "client.list", "client.perform"),
		"block_types": []object{{"name": "terminal", "methods": named(terminal...)}},
		"http":        object{"help_path": "/api/help", "control_path": "/api/control"},
	})
}

// DropConnections cuts every connection without a goodbye.
func (s *Server) DropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropAll()
}

// Restart cuts every connection and gives the server a new instance_id. The
// sessions stay, with no owners and a later revision.
func (s *Server) Restart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropAll()
	s.instance = s.newID("instance")
	for _, v := range s.sessions {
		v.Revision += 1000
		for w := range v.Windows {
			for l := range v.Windows[w].Layers {
				blocks := v.Windows[w].Layers[l].Blocks
				for b := range blocks {
					blocks[b].Owner = ""
				}
			}
		}
	}
}

func (s *Server) revision() int {
	if s.noInput {
		return 31
	}
	return 77
}

func (s *Server) newID(kind string) string {
	s.lastID++
	return fmt.Sprintf("%s:%d", kind, s.lastID)
}

func (s *Server) dropAll() {
	for _, c := range slices.Clone(s.conns) {
		s.forget(c)
	}
}

func (s *Server) forget(c *conn) {
	s.conns = slices.DeleteFunc(s.conns, func(other *conn) bool { return other == c })
	c.drop()
}

func (s *Server) accept(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.handlers.Add(1)
	s.mu.Unlock()
	defer s.handlers.Done()

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1"}})
	if err != nil {
		return
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(maxMessage)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var hello struct {
		Type     string `json:"type"`
		Revision int    `json:"api_revision"`
		Client   struct {
			Label string `json:"label"`
		} `json:"client"`
	}
	_, data, err := ws.Read(ctx)
	if err != nil {
		return
	}
	if json.Unmarshal(data, &hello) != nil || hello.Type != "hello" || hello.Revision < 8 ||
		ws.Subprotocol() != "rex.control.v1" {
		_ = ws.Close(websocket.StatusPolicyViolation, "expected a hello for rex.control.v1")
		return
	}

	c := &conn{label: hello.Client.Label, revision: hello.Revision, out: make(chan []byte, 8192), drop: cancel, attached: map[string]bool{}}
	s.mu.Lock()
	c.id = s.newID("client")
	s.conns = append(s.conns, c)
	s.send(c, s.encode(object{
		"type": "welcome", "protocol": "rex.control.v1", "api_revision": hello.Revision, "api_server_revision": s.revision(),
		"limits": object{"max_message_bytes": maxMessage},
		"client": object{"id": c.id, "reconnect_token": "secret-" + c.id},
	}))
	s.mu.Unlock()

	s.handlers.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case message := <-c.out:
				if ws.Write(ctx, websocket.MessageText, message) != nil {
					cancel()
				}
			}
		}
	})
	for {
		_, data, err := ws.Read(ctx)
		if err != nil || !s.serve(c, data) {
			break
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forget(c)
}

type object map[string]any

func (s *Server) encode(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		s.t.Errorf("rextest: %v", err)
	}
	return data
}

// send drops a connection that stopped reading, as Rex does.
func (s *Server) send(c *conn, message []byte) {
	select {
	case c.out <- message:
	default:
		s.forget(c)
	}
}

func (s *Server) sendEvent(c *conn, payload any) {
	c.seq++
	s.send(c, s.encode(object{"type": "event", "seq": c.seq, "payload": payload}))
}

func (s *Server) serverEvent(name string, payload any) {
	for _, c := range slices.Clone(s.conns) {
		if c.all {
			s.sendEvent(c, object{"type": name, "payload": payload})
		}
	}
}

func (s *Server) sessionEvent(session, name string, payload any) {
	for _, c := range slices.Clone(s.conns) {
		if c.all || c.attached[session] {
			s.sendEvent(c, object{"type": "session_event", "payload": object{
				"session_id": session, "event": object{"type": name, "payload": payload},
			}})
		}
	}
}

func (s *Server) paneEvent(session, pane, name string, payload any) {
	s.sessionEvent(session, "block_event", object{
		"block_id": pane, "creator_name": "com.superlogical.terminal", "name": name, "payload": payload,
	})
}

func (s *Server) viewChanged(v *rex.View) {
	v.Revision++
	s.sessionEvent(v.SessionID, "session_view_changed", object{"revision": v.Revision})
}

func (s *Server) serve(c *conn, data []byte) bool {
	var req struct {
		Type    string          `json:"type"`
		ID      string          `json:"id"`
		Method  string          `json:"method"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(data, &req) != nil || req.Type != "request" || req.ID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	method, result, refusal := s.answer(c, req.Method, req.Payload)
	response := object{"type": "response", "id": req.ID, "seq": c.seq, "payload": result}
	if refusal != nil {
		delete(response, "payload")
		response["error"] = refusal
	}
	message := s.encode(response)

	f := s.before[method]
	if f == nil {
		s.send(c, message)
		return true
	}
	delete(s.before, method)
	go func() {
		f()
		s.mu.Lock()
		defer s.mu.Unlock()
		if slices.Contains(s.conns, c) { // f can have dropped it
			s.send(c, message)
		}
	}()
	return true
}

type request struct {
	SessionID string          `json:"session_id"`
	BlockID   string          `json:"block_id"`
	Method    string          `json:"method"`
	Name      string          `json:"name"`
	Args      json.RawMessage `json:"args"`

	EventScope string    `json:"event_scope"`
	AttachIDs  *[]string `json:"attach_session_ids"`

	AnchorID string `json:"anchor_id"`
	WindowID string `json:"window_id"`
	LayerID  string `json:"layer_id"`
	Focus    bool   `json:"focus"`
	Layout   struct {
		Block *struct {
			Label  string `json:"label"`
			Flavor string `json:"flavor"`
		} `json:"block"`
	} `json:"layout"`

	Direction string  `json:"direction"`
	Side      string  `json:"side"`
	Ratio     float64 `json:"ratio"`
	BeforeID  string  `json:"before_block_id"`
	AfterID   string  `json:"after_block_id"`
	KeepLast  bool    `json:"keep_last"`

	BlockIDs []string `json:"block_ids"`
	Kinds    []string `json:"kinds"`
	ClientID string   `json:"client_id"`
}

func refuse(code, format string, args ...any) *rex.Error {
	return &rex.Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// answer also records the call, and returns the name it's recorded under.
func (s *Server) answer(c *conn, method string, payload json.RawMessage) (string, any, *rex.Error) {
	var p request
	call := Call{Method: method, Payload: payload}
	var broken error
	if len(payload) > 0 {
		broken = json.Unmarshal(payload, &p)
	}
	call.SessionID, call.BlockID = p.SessionID, p.BlockID
	if method == "block.method" {
		call.Method, call.Payload = p.Method, p.Args
	}
	s.calls = append(s.calls, call)
	if broken != nil {
		return call.Method, nil, refuse(rex.CodeBadRequest, "%v", broken)
	}
	id := p.BlockID
	if id == "" {
		id = p.SessionID
	}
	if s.unloaded && call.Method == "session.new_split" {
		return call.Method, nil, refuse(rex.CodeNotFound, "block flavor not found: %q", "dev.raptorpack.sidecar")
	}
	if code := s.refusals[refused{call.Method, id}]; code != "" {
		return call.Method, nil, refuse(code, "the test refuses %s", call.Method)
	}
	if ready := s.answers[call.Method]; len(ready) > 0 {
		s.answers[call.Method] = ready[1:]
		return call.Method, ready[0], nil
	}
	result, refusal := s.result(c, method, p)
	return call.Method, result, refusal
}

func (s *Server) result(c *conn, method string, p request) (any, *rex.Error) {
	switch method {
	case "server.status":
		return s.serverStatus(c), nil
	case "server.version":
		if s.noInput {
			return rex.ServerVersion{RexVersion: "1.0.1"}, nil
		}
		return rex.ServerVersion{RexVersion: "0.0.0-fake"}, nil
	case "server.config_reload":
		reload := rex.Reload{Diagnostics: []rex.Diagnostic{}}
		if s.reload != "" {
			reload.Diagnostics = append(reload.Diagnostics, rex.Diagnostic{Severity: rex.SeverityError, Message: s.reload})
		}
		return reload, nil
	case "server.plugin_restart":
		if !slices.ContainsFunc(s.plugins, func(plugin rex.Plugin) bool { return plugin.Name == p.Name }) {
			return nil, refuse(rex.CodePluginNotFound, "there is no block plugin named %q", p.Name)
		}
		return object{}, nil
	case "session.list":
		return object{"sessions": s.sessionList()}, nil
	case "session.bootstrap":
		return s.bootstrap(c, p)
	case "client.list":
		return s.clientList(p), nil
	case "client.perform":
		if slices.Contains(s.apps, p.ClientID) {
			return object{"performed_by": p.ClientID}, nil
		}
		if slices.ContainsFunc(s.conns, func(c *conn) bool { return c.id == p.ClientID }) {
			return nil, refuse(rex.CodeNotSupported, "%s performs no actions", p.ClientID)
		}
		return nil, refuse(rex.CodeNotFound, "no client %q", p.ClientID)
	case "session.attach", "session.view", "session.new_split", "session.new_layer", "session.resize_pane",
		"session.close_layer", "session.disown_block", "block.close", "block.method":
	default:
		return nil, refuse(rex.CodeMethodNotFound, "the fake server has no %q", method)
	}

	v := s.session(p.SessionID)
	if v == nil {
		return nil, refuse(rex.CodeSessionNotFound, "no session %q", p.SessionID)
	}
	if method == "session.attach" {
		s.attach(c, v)
		return rex.Attached{ClientID: c.id, View: *v}, nil
	}
	if !c.attached[v.SessionID] {
		return nil, refuse(rex.CodeConflict, "not attached to %s", v.SessionID)
	}
	switch method {
	case "session.view":
		return v, nil
	case "session.new_split", "session.new_layer":
		return s.open(c, v, method, p)
	case "session.resize_pane":
		return s.resize(v, p)
	case "session.close_layer":
		return s.closeLayer(v, p.LayerID)
	case "session.disown_block":
		return s.disown(c, v, p.BlockIDs)
	case "block.close":
		return s.closeBlock(v, p)
	default:
		return s.terminal(v, p)
	}
}

// Rex Server lists plugins only to clients of API revision 44 or later.
func (s *Server) serverStatus(c *conn) object {
	status := object{"instance_id": s.instance, "started_at": s.started, "session_count": len(s.sessions)}
	if c.revision >= 44 {
		status["plugins"] = s.plugins
	}
	return status
}

func (s *Server) sessionList() []rex.Session {
	list := []rex.Session{}
	for _, v := range s.sessions {
		list = append(list, rex.Session{SessionID: v.SessionID, Label: v.Label})
	}
	return list
}

func (s *Server) attach(c *conn, v *rex.View) {
	c.attached[v.SessionID] = true
	s.sessionEvent(v.SessionID, "client_connected", object{"client_id": c.id})
}

func (s *Server) bootstrap(c *conn, p request) (any, *rex.Error) {
	if p.EventScope != "all" {
		return nil, refuse(rex.CodeBadRequest, "the fake server only knows event_scope all, not %q", p.EventScope)
	}
	c.all = true
	attach := func(v *rex.View) object {
		s.attach(c, v)
		return object{"session": rex.Session{SessionID: v.SessionID, Label: v.Label}, "view": v}
	}
	result := object{
		"client_id": c.id, "server_status": s.serverStatus(c),
		"attach_all": object{"sessions": s.sessionList()}, "selected_session": nil,
	}
	if p.AttachIDs == nil {
		if len(s.sessions) > 0 {
			result["selected_session"] = attach(s.sessions[0])
		}
		return result, nil
	}
	attached := []object{}
	for _, id := range *p.AttachIDs {
		if v := s.session(id); v != nil && !c.attached[id] {
			attached = append(attached, attach(v))
		}
	}
	result["attached_sessions"] = attached
	return result, nil
}

func (s *Server) clientList(p request) object {
	clients, sessions := []object{}, []string{}
	for _, v := range s.sessions {
		sessions = append(sessions, v.SessionID)
	}
	for _, id := range s.apps {
		if p.SessionID == "" && (len(p.Kinds) == 0 || slices.Contains(p.Kinds, "app")) {
			clients = append(clients, object{"client_id": id, "info": object{"kind": "app", "name": "Rex.app"}, "session_ids": sessions})
		}
	}
	for _, c := range s.conns {
		if len(p.Kinds) == 0 && (p.SessionID == "" || c.attached[p.SessionID]) {
			clients = append(clients, object{"client_id": c.id, "info": object{"label": c.label}})
		}
	}
	return object{"clients": clients}
}

func (s *Server) open(c *conn, v *rex.View, method string, p request) (any, *rex.Error) {
	if p.Layout.Block == nil {
		return nil, refuse(rex.CodeBadRequest, "the fake server opens one block at a time")
	}
	window := p.WindowID
	if window == "" {
		window = v.ActiveWindowID
	}
	if method == "session.new_layer" {
		w := windowOf(v, window)
		if w == nil {
			return nil, refuse(rex.CodeNotFound, "no window %q", window)
		}
		id, layer := s.addFloat(v, w, rex.Block{Owner: c.id, Label: p.Layout.Block.Label, Flavor: p.Layout.Block.Flavor}, p.Focus)
		return object{"layer_id": layer, "block_ids": []string{id}, "revision": v.Revision}, nil
	}

	anchor := p.AnchorID
	if w := windowOf(v, window); anchor == "" && w != nil {
		anchor = w.FocusedBlockID
	}
	if p.Ratio == 0 {
		p.Ratio = 0.5
	}
	w, l := layerWith(v, anchor)
	switch {
	case l == nil:
		return nil, refuse(rex.CodeNotFound, "no block or split %q", anchor)
	case p.AnchorID != "" && p.WindowID != "":
		return nil, refuse(rex.CodeBadRequest, "both anchor_id and window_id")
	case p.Direction != rex.SplitHorizontal && p.Direction != rex.SplitVertical:
		return nil, refuse(rex.CodeBadRequest, "direction is %q", p.Direction)
	case p.Side != "before" && p.Side != "after":
		return nil, refuse(rex.CodeBadRequest, "side is %q", p.Side)
	case p.Ratio <= 0 || p.Ratio >= 1:
		return nil, refuse(rex.CodeBadRequest, "ratio is %v", p.Ratio)
	}
	where := beside{anchor, p.Direction, p.Side, p.Ratio}
	id := s.addPane(v, w, l, where, rex.Block{Owner: c.id, Label: p.Layout.Block.Label, Flavor: p.Layout.Block.Flavor}, p.Focus)
	return object{"anchor_id": anchor, "block_ids": []string{id}, "revision": v.Revision}, nil
}

func (s *Server) resize(v *rex.View, p request) (any, *rex.Error) {
	if p.BeforeID == p.AfterID || p.Ratio <= 0 || p.Ratio >= 1 {
		return nil, refuse(rex.CodeBadRequest, "blocks %q and %q, ratio %v", p.BeforeID, p.AfterID, p.Ratio)
	}
	before, found := s.find(p.BeforeID)
	after, alsoFound := s.find(p.AfterID)
	if !found || !alsoFound || before.view != v || after.view != v {
		return nil, refuse(rex.CodeNotFound, "no block %q or %q", p.BeforeID, p.AfterID)
	}
	split := border(before.layer.Layout, p)
	if split == nil {
		return nil, refuse(rex.CodeBadRequest, "no %s split with %s before %s", p.Direction, p.BeforeID, p.AfterID)
	}
	split.Ratio = p.Ratio
	s.viewChanged(v)
	return object{"revision": v.Revision}, nil
}

// border is the split between the two blocks of a resize, if it has the
// direction and the sides that p names.
func border(n *rex.Layout, p request) *rex.Split {
	if n == nil || n.Split == nil {
		return nil
	}
	split := n.Split
	if split.Direction == p.Direction && nodeIn(split.Before, p.BeforeID) != nil && nodeIn(split.After, p.AfterID) != nil {
		return split
	}
	if inner := border(split.Before, p); inner != nil {
		return inner
	}
	return border(split.After, p)
}

func (s *Server) closeBlock(v *rex.View, p request) (any, *rex.Error) {
	if p.BlockID == "" || p.WindowID != "" || p.KeepLast {
		return nil, refuse(rex.CodeBadRequest, "the fake server closes only by block_id, without keep_last")
	}
	at, found := s.find(p.BlockID)
	if !found || at.view != v {
		return nil, refuse(rex.CodeNotFound, "no block %q", p.BlockID)
	}
	s.closePane(at, "request")
	s.viewChanged(v)
	return object{"block_id": p.BlockID, "revision": v.Revision}, nil
}

func (s *Server) closeLayer(v *rex.View, id string) (any, *rex.Error) {
	for _, w := range v.Windows {
		for _, l := range w.Layers {
			if l.LayerID != id {
				continue
			}
			if l.Kind == rex.LayerTiled {
				return nil, refuse(rex.CodeBadRequest, "%s is the tiled layer", id)
			}
			for _, block := range blocksIn(l.Layout) {
				s.closePane(s.mustFind(block), "request")
			}
			s.viewChanged(v)
			return object{"revision": v.Revision}, nil
		}
	}
	return nil, refuse(rex.CodeNotFound, "no layer %q", id)
}

func (s *Server) disown(c *conn, v *rex.View, ids []string) (any, *rex.Error) {
	if len(ids) == 0 {
		s.t.Errorf("rextest: session.disown_block without block_ids gives up every block of %s", v.SessionID)
		return nil, refuse(rex.CodeBadRequest, "no block_ids")
	}
	var blocks []*rex.Block
	for _, id := range ids {
		at, found := s.find(id)
		if !found || at.view != v {
			return nil, refuse(rex.CodeBadRequest, "no block %q", id)
		}
		blocks = append(blocks, at.block())
	}
	changed, owners := false, []object{}
	for _, b := range blocks {
		if b.Owner == c.id {
			b.Owner, changed = "", true
			s.sessionEvent(v.SessionID, "block_owner_changed",
				object{"block_id": b.BlockID, "previous": c.id, "reason": "disown"})
		}
		owner := object{"block_id": b.BlockID}
		if b.Owner != "" {
			owner["owner"] = b.Owner
		}
		owners = append(owners, owner)
	}
	if changed {
		s.viewChanged(v)
	}
	return object{"blocks": owners}, nil
}

func (s *Server) terminal(v *rex.View, p request) (any, *rex.Error) {
	if at, found := s.find(p.BlockID); !found || at.view != v {
		return nil, refuse(rex.CodeNotFound, "no block %q", p.BlockID)
	}
	pane := s.panes[p.BlockID]
	switch p.Method {
	case "process":
		return pane.process, nil
	case "program_status":
		return rex.ProgramStatus{Records: append([]rex.StatusRecord{}, pane.status...)}, nil
	case "title":
		return object{"title": pane.title}, nil
	case "ports":
		return object{"status": "ok", "ports": append([]rex.Port{}, pane.ports...)}, nil
	case "format":
		return object{"content": pane.screen}, nil
	case "input":
		if !s.noInput {
			return object{"bytes_written": len(p.Args)}, nil
		}
	}
	return nil, refuse(rex.CodeMethodNotFound, "the fake terminal has no %q", p.Method)
}

// AddSession adds a session without tabs and returns its ID.
func (s *Server) AddSession(label string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newID("session")
	s.addSession(id, label)
	return id
}

// ReopenSession brings a removed session back under its old ID, without tabs.
func (s *Server) ReopenSession(id, label string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addSession(id, label)
}

func (s *Server) addSession(id, label string) {
	s.sessions = append(s.sessions, &rex.View{SessionID: id, Label: label})
	s.serverEvent("session_created", object{"session": rex.Session{SessionID: id, Label: label}})
}

// RemoveSession also detaches every client from the session.
func (s *Server) RemoveSession(id string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.mustSession(id)
	for _, w := range v.Windows {
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				s.closed(v, b, "session")
			}
		}
	}
	s.sessions = slices.DeleteFunc(s.sessions, func(other *rex.View) bool { return other == v })
	for _, c := range s.conns {
		delete(c.attached, id)
	}
	s.serverEvent("session_destroyed", object{"session_id": id})
}

// AddTab adds a tab with one pane at the end and makes it the active one.
func (s *Server) AddTab(session, label string) (tab, pane string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.mustSession(session)
	tab = s.newID("window")
	v.Windows = append(v.Windows, rex.Window{
		WindowID: tab, Label: label, Layers: []rex.Layer{{LayerID: s.newID("layer"), Kind: rex.LayerTiled}},
	})
	w := windowOf(v, tab)
	s.sessionEvent(session, "window_created", object{"window_id": tab, "label": label})
	return tab, s.addPane(v, w, &w.Layers[0], beside{}, rex.Block{}, true)
}

// AddSplit adds a pane to the right of another one, without the focus.
func (s *Server) AddSplit(pane string) string {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	return s.addPane(at.view, at.window, at.layer, rightOf(pane), rex.Block{}, false)
}

// AddFloat adds a float with one pane in front of a tab, without the focus.
func (s *Server) AddFloat(tab string) string {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	v, w := s.mustTab(tab)
	pane, _ := s.addFloat(v, w, rex.Block{}, false)
	return pane
}

// AddApp adds a Rex.app to client.list that has every session open and agrees to every client.perform.
func (s *Server) AddApp() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newID("client")
	s.apps = append(s.apps, id)
	return id
}

// ClosePane ends a pane's program, and closes its tab when it was the last one.
func (s *Server) ClosePane(pane string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	s.closePane(at, "exit")
	s.viewChanged(at.view)
}

// MovePane moves a pane to the right of all others in another tab of its session.
func (s *Server) MovePane(pane, tab string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	if v, w := s.mustTab(tab); v != at.view || w == at.window {
		s.t.Fatalf("rextest: %s isn't another tab of %s's session", tab, pane)
	}
	block := *at.block()
	s.take(at)
	_, w := s.mustTab(tab)
	s.put(&w.Layers[0], block, rightOf(w.Top()))
	s.viewChanged(at.view)
}

func (s *Server) Focus(pane string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	s.focus(at.view, at.window, pane)
	s.viewChanged(at.view)
}

func (s *Server) LabelSession(session, label string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.mustSession(session)
	v.Label = label
	s.sessionEvent(session, "session_label_changed", object{"label": label})
	s.viewChanged(v)
}

func (s *Server) LabelTab(tab, label string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	v, w := s.mustTab(tab)
	w.Label = label
	s.sessionEvent(v.SessionID, "window_label_changed", object{"window_id": tab, "label": label})
	s.viewChanged(v)
}

func (s *Server) LabelPane(pane, label string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	at.block().Label = label
	s.viewChanged(at.view)
}

// FlavorPane gives a pane another block type, as a Lua block has.
func (s *Server) FlavorPane(pane, flavor string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	at.block().Flavor = flavor
	s.viewChanged(at.view)
}

func (s *Server) SetProcess(pane string, process rex.Process) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	s.panes[pane].process = process
	s.paneEvent(at.view.SessionID, pane, "process_changed",
		object{"foreground": process.Foreground, "ancestors": process.Ancestors})
}

// SetStatus replaces a pane's program_status records.
func (s *Server) SetStatus(pane string, records ...rex.StatusRecord) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	session := s.mustFind(pane).view.SessionID
	old := s.panes[pane].status
	s.panes[pane].status = slices.Clone(records)

	var removed []string
	for _, r := range old {
		if !slices.ContainsFunc(records, func(other rex.StatusRecord) bool { return other.ID == r.ID }) {
			removed = append(removed, r.ID)
		}
	}
	if len(removed) > 0 {
		s.paneEvent(session, pane, "program_status_removed", object{"ids": removed, "reason": "clear"})
	}
	for _, r := range records {
		if !slices.Contains(old, r) {
			s.paneEvent(session, pane, "program_status_changed", object{"id": r.ID, "record": r, "reason": "report"})
		}
	}
}

// SetPorts replaces the ports that a pane's programs listen on.
func (s *Server) SetPorts(pane string, ports ...rex.Port) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	s.panes[pane].ports = slices.Clone(ports)
	s.paneEvent(at.view.SessionID, pane, "ports_changed", object{"status": "ok", "ports": append([]rex.Port{}, ports...)})
}

func (s *Server) SetTitle(pane, title string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.mustFind(pane)
	s.panes[pane].title = title
	s.paneEvent(at.view.SessionID, pane, "title_changed", object{"title": title})
}

// SetScreen sets the whole text that format returns.
func (s *Server) SetScreen(pane, text string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mustFind(pane)
	s.panes[pane].screen = text
}

// place is where a pane is. Adding or taking a pane makes it invalid.
type place struct {
	view   *rex.View
	window *rex.Window
	layer  *rex.Layer
	index  int
}

func (p place) block() *rex.Block { return &p.layer.Blocks[p.index] }

func (s *Server) find(pane string) (place, bool) {
	for _, v := range s.sessions {
		for w := range v.Windows {
			window := &v.Windows[w]
			for l := range window.Layers {
				layer := &window.Layers[l]
				for b := range layer.Blocks {
					if layer.Blocks[b].BlockID == pane {
						return place{v, window, layer, b}, true
					}
				}
			}
		}
	}
	return place{}, false
}

func (s *Server) session(id string) *rex.View {
	for _, v := range s.sessions {
		if v.SessionID == id {
			return v
		}
	}
	return nil
}

func windowOf(v *rex.View, id string) *rex.Window {
	for w := range v.Windows {
		if v.Windows[w].WindowID == id {
			return &v.Windows[w]
		}
	}
	return nil
}

func (s *Server) mustFind(pane string) place {
	s.t.Helper()
	at, found := s.find(pane)
	if !found {
		s.t.Fatalf("rextest: no pane %q", pane)
	}
	return at
}

func (s *Server) mustSession(id string) *rex.View {
	s.t.Helper()
	v := s.session(id)
	if v == nil {
		s.t.Fatalf("rextest: no session %q", id)
	}
	return v
}

func (s *Server) mustTab(id string) (*rex.View, *rex.Window) {
	s.t.Helper()
	for _, v := range s.sessions {
		if w := windowOf(v, id); w != nil {
			return v, w
		}
	}
	s.t.Fatalf("rextest: no tab %q", id)
	return nil, nil
}

func (s *Server) addFloat(v *rex.View, w *rex.Window, b rex.Block, focus bool) (pane, layer string) {
	layer = s.newID("layer")
	w.Layers = append(w.Layers, rex.Layer{LayerID: layer, Kind: rex.LayerFloating})
	return s.addPane(v, w, &w.Layers[len(w.Layers)-1], beside{}, b, focus), layer
}

// beside is where a new pane goes: next to a pane or a split, or nowhere in
// particular in an empty layer.
type beside struct {
	anchor, direction, side string
	ratio                   float64
}

func rightOf(anchor string) beside { return beside{anchor, rex.SplitHorizontal, "after", 0.5} }

// put gives a block a part of the anchor's space.
func (s *Server) put(l *rex.Layer, b rex.Block, where beside) {
	added := &rex.Layout{BlockID: b.BlockID}
	if node := nodeIn(l.Layout, where.anchor); node == nil {
		l.Layout = added
	} else {
		old := *node
		split := &rex.Split{
			SplitID: s.newID("split"), Direction: where.direction, Ratio: where.ratio, Before: &old, After: added,
		}
		if where.side == "before" {
			split.Before, split.After = added, &old
		}
		*node = rex.Layout{Split: split}
	}
	l.Blocks = slices.Insert(l.Blocks, slices.Index(blocksIn(l.Layout), b.BlockID), b)
}

// nodeIn finds a pane or a split.
func nodeIn(n *rex.Layout, id string) *rex.Layout {
	switch {
	case n == nil || n.Split == nil && n.BlockID != id:
		return nil
	case n.Split == nil || n.Split.SplitID == id:
		return n
	}
	if found := nodeIn(n.Split.Before, id); found != nil {
		return found
	}
	return nodeIn(n.Split.After, id)
}

// layerWith finds the layer that has a pane or a split.
func layerWith(v *rex.View, id string) (*rex.Window, *rex.Layer) {
	for w := range v.Windows {
		window := &v.Windows[w]
		for l := range window.Layers {
			if nodeIn(window.Layers[l].Layout, id) != nil {
				return window, &window.Layers[l]
			}
		}
	}
	return nil, nil
}

// blocksIn has the IDs in layout order.
func blocksIn(n *rex.Layout) []string {
	switch {
	case n == nil:
		return nil
	case n.Split == nil:
		return []string{n.BlockID}
	}
	return append(blocksIn(n.Split.Before), blocksIn(n.Split.After)...)
}

// without gives the space of a pane to the other part of its split.
func without(n *rex.Layout, pane string) *rex.Layout {
	if n.Split == nil {
		if n.BlockID == pane {
			return nil
		}
		return n
	}
	before, after := without(n.Split.Before, pane), without(n.Split.After, pane)
	switch {
	case before == nil:
		return after
	case after == nil:
		return before
	}
	n.Split.Before, n.Split.After = before, after
	return n
}

func (s *Server) addPane(v *rex.View, w *rex.Window, l *rex.Layer, where beside, b rex.Block, focus bool) string {
	id := s.newID("block")
	b.BlockID = id
	if b.Label == "" {
		b.Label = "shell"
	}
	label, owner := b.Label, b.Owner
	shell := rex.Proc{PID: 1000 + s.lastID, Name: "zsh", Argv0: "-zsh", Cwd: "/"}
	s.panes[id] = &pane{process: rex.Process{Foreground: &shell, Child: &shell}}
	s.put(l, b, where)
	s.sessionEvent(v.SessionID, "block_created", object{"block_id": id, "label": label})
	if owner != "" {
		s.sessionEvent(v.SessionID, "block_owner_changed", object{"block_id": id, "owner": owner, "reason": "create"})
	}
	if focus {
		s.focus(v, w, id)
	}
	s.viewChanged(v)
	return id
}

func (s *Server) focus(v *rex.View, w *rex.Window, pane string) {
	w.FocusedBlockID = pane
	s.focused = append(s.focused, pane)
	s.activate(v, w.WindowID)
}

func (s *Server) activate(v *rex.View, window string) {
	if v.ActiveWindowID != window {
		v.ActiveWindowID = window
		s.sessionEvent(v.SessionID, "active_window_changed", object{"window_id": window})
	}
}

func (s *Server) closePane(at place, reason string) {
	s.closed(at.view, *at.block(), reason)
	s.take(at)
}

func (s *Server) closed(v *rex.View, b rex.Block, reason string) {
	delete(s.panes, b.BlockID)
	s.sessionEvent(v.SessionID, "block_closed", object{"block_id": b.BlockID, "label": b.Label, "reason": reason})
}

// take removes a pane from its tab, with the float or the tab it leaves empty.
func (s *Server) take(at place) {
	v, w, id := at.view, at.window, at.block().BlockID
	at.layer.Blocks = slices.Delete(at.layer.Blocks, at.index, at.index+1)
	at.layer.Layout = without(at.layer.Layout, id)
	w.Layers = slices.DeleteFunc(w.Layers, func(l rex.Layer) bool {
		return l.Kind == rex.LayerFloating && len(l.Blocks) == 0
	})
	if w.FocusedBlockID != id {
		return
	}
	var rest []string
	for _, l := range w.Layers {
		rest = append(rest, blocksIn(l.Layout)...)
	}
	if len(rest) > 0 {
		w.FocusedBlockID = rest[0]
		for _, pane := range slices.Backward(s.focused) {
			if slices.Contains(rest, pane) {
				w.FocusedBlockID = pane
				break
			}
		}
		return
	}

	window := w.WindowID
	i := slices.IndexFunc(v.Windows, func(other rex.Window) bool { return other.WindowID == window })
	v.Windows = slices.Delete(v.Windows, i, i+1)
	s.sessionEvent(v.SessionID, "window_closed", object{"window_id": window})
	switch {
	case len(v.Windows) == 0:
		v.ActiveWindowID = ""
	case v.ActiveWindowID == window:
		s.activate(v, v.Windows[min(i, len(v.Windows)-1)].WindowID)
	}
}
