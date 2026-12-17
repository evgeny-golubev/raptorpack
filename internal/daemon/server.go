package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	clientQueue  = 64 // lines
	flushTimeout = time.Second
	endTimeout   = 2 * time.Second
)

// handler answers one request. It may block: each call has its own goroutine,
// and ctx ends when the client leaves or the daemon stops.
type handler func(ctx context.Context, hello wire.Hello, params json.RawMessage) (any, *wire.Error)

// clientHandler is a handler that needs to know more of the connection.
type clientHandler func(ctx context.Context, c *client, params json.RawMessage) (any, *wire.Error)

// orderedHandler answers a request about the connection itself before the next
// one is read, so it must not block. ctx ends as for a handler.
type orderedHandler func(ctx context.Context, c *client, params json.RawMessage) (any, *wire.Error)

type server struct {
	version  string
	log      *slog.Logger
	handlers map[string]handler
	clients  map[string]clientHandler
	ordered  map[string]orderedHandler

	mu          sync.Mutex
	subscribers map[string]map[*client]bool
}

func newServer(version string, log *slog.Logger) *server {
	return &server{
		version:     version,
		log:         log,
		handlers:    map[string]handler{},
		clients:     map[string]clientHandler{},
		ordered:     map[string]orderedHandler{},
		subscribers: map[string]map[*client]bool{},
	}
}

// handle adds a method. All of them are added before serve.
func (s *server) handle(method string, h handler) { s.handlers[method] = h }

func (s *server) handleClient(method string, h clientHandler) { s.clients[method] = h }

func (s *server) handleInOrder(method string, h orderedHandler) { s.ordered[method] = h }

// publish sends an event to its subscribers and never waits for them.
func (s *server) publish(event string, data any) {
	raw, err := json.Marshal(data)
	var line []byte
	if err == nil {
		line, err = wire.Encode(wire.Message{Event: event, Data: raw})
	}
	if err != nil {
		s.log.Error("event not sent", "event", event, "err", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.subscribers[event] {
		c.send(line)
	}
}

func (s *server) subscribe(c *client, params json.RawMessage) *wire.Error {
	var sub wire.Subscription
	if err := json.Unmarshal(params, &sub); err != nil || sub.Event == "" {
		return &wire.Error{Code: wire.CodeBadParams, Message: "subscribe needs an event"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subscribers[sub.Event] == nil {
		s.subscribers[sub.Event] = map[*client]bool{}
	}
	s.subscribers[sub.Event][c] = true
	return nil
}

// paneConnected tells whether a subscriber runs in this pane.
func (s *server) paneConnected(block string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, clients := range s.subscribers {
		for c := range clients {
			if c.hello.Block == block {
				return true
			}
		}
	}
	return false
}

func (s *server) unsubscribe(c *client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for event, clients := range s.subscribers {
		delete(clients, c)
		if len(clients) == 0 {
			delete(s.subscribers, event)
		}
	}
}

// serve runs until ctx ends, and then gives the open calls 2 seconds to end.
func (s *server) serve(ctx context.Context, listener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() { _ = listener.Close() }()
	context.AfterFunc(ctx, func() { _ = listener.Close() })

	var clients sync.WaitGroup
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				err = nil
			}
			cancel()
			if !waitFor(&clients, endTimeout) {
				s.log.Warn("some calls didn't end in time")
			}
			return err
		}
		clients.Go(func() { s.serveClient(ctx, conn) })
	}
}

func waitFor(group *sync.WaitGroup, limit time.Duration) bool {
	done := make(chan struct{})
	go func() { group.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(limit):
		return false
	}
}

func (s *server) serveClient(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Ends the reading, but answers can still be written.
	context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Now()) })

	pid := peerPID(conn)
	reader := wire.NewReader(conn)
	m, err := reader.Read()
	if err != nil || m.Hello == nil {
		return
	}
	c := &client{hello: *m.Hello, pid: pid, conn: conn, log: s.log, queue: make(chan []byte, clientQueue)}
	c.sendMessage(wire.Message{Welcome: &wire.Welcome{Version: s.version}})

	finished, written := make(chan struct{}), make(chan struct{})
	go func() { c.write(finished); close(written) }()

	for {
		m, err := reader.Read()
		if err != nil {
			break
		}
		switch {
		case m.ID == 0 || m.Method == "":
		case m.Method == wire.MethodSubscribe:
			// Not in a goroutine, so the client's next call already has it.
			c.sendMessage(wire.Message{ID: m.ID, Error: s.subscribe(c, m.Params)})
		case s.ordered[m.Method] != nil:
			result, failed := s.ordered[m.Method](ctx, c, m.Params)
			c.sendMessage(answerTo(m, result, failed))
		default:
			c.calls.Go(func() { c.sendMessage(s.call(ctx, c, m)) })
		}
	}
	cancel()
	s.unsubscribe(c)
	c.calls.Wait()
	_ = conn.SetWriteDeadline(time.Now().Add(flushTimeout))
	close(finished)
	<-written
}

// peerPID is the process at the other end, which can't be forged as the hello can. It's
// 0 when that has ended already.
func peerPID(conn net.Conn) (pid int) {
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return 0
	}
	if raw.Control(func(fd uintptr) { pid, err = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID) }) != nil || err != nil {
		return 0
	}
	return pid
}

func (s *server) call(ctx context.Context, c *client, m wire.Message) wire.Message {
	if h := s.clients[m.Method]; h != nil {
		result, failed := h(ctx, c, m.Params)
		return answerTo(m, result, failed)
	}
	h := s.handlers[m.Method]
	if h == nil {
		return answerTo(m, nil, &wire.Error{Code: "unknown_method", Message: "the daemon doesn't know " + m.Method})
	}
	result, failed := h(ctx, c.hello, m.Params)
	return answerTo(m, result, failed)
}

func answerTo(m wire.Message, result any, failed *wire.Error) wire.Message {
	answer := wire.Message{ID: m.ID}
	if failed != nil {
		answer.Error = failed
		return answer
	}
	raw, err := json.Marshal(result)
	if err != nil {
		answer.Error = &wire.Error{Code: "bad_result", Message: err.Error()}
		return answer
	}
	answer.Result = raw
	return answer
}

type client struct {
	hello wire.Hello
	pid   int // of the process that connected, or 0
	conn  net.Conn
	log   *slog.Logger
	queue chan []byte
	drop  sync.Once
	calls sync.WaitGroup // all that runs for it

	follower *follower // only for ordered handlers
}

// sendEvent sends an event to this client alone.
func (c *client) sendEvent(event string, data json.RawMessage) {
	line, err := wire.Encode(wire.Message{Event: event, Data: data})
	if err != nil {
		c.log.Error("event not sent", "event", event, "err", err)
		return
	}
	c.send(line)
}

func (c *client) sendMessage(m wire.Message) {
	line, err := wire.Encode(m)
	if err != nil {
		// The caller still needs an answer.
		line, err = wire.Encode(wire.Message{ID: m.ID, Error: &wire.Error{Code: "bad_result", Message: err.Error()}})
	}
	if err != nil {
		c.log.Error("answer not sent", "err", err)
		return
	}
	c.send(line)
}

// send never waits: a client with a full queue is dropped.
func (c *client) send(line []byte) {
	select {
	case c.queue <- line:
	default:
		c.drop.Do(func() {
			c.log.Warn("dropped a client that doesn't read", "role", c.hello.Role, "block", c.hello.Block)
			_ = c.conn.Close()
		})
	}
}

// write sends the queue until finished is closed, and then what is left in it.
func (c *client) write(finished <-chan struct{}) {
	for {
		select {
		case line := <-c.queue:
			if !c.writeLine(line) {
				return
			}
		case <-finished:
			for {
				select {
				case line := <-c.queue:
					if !c.writeLine(line) {
						return
					}
				default:
					return
				}
			}
		}
	}
}

func (c *client) writeLine(line []byte) bool {
	if _, err := c.conn.Write(line); err != nil {
		_ = c.conn.Close()
		return false
	}
	return true
}
