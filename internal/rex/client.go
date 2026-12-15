package rex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	protocol         = "rex.control.v1"
	apiRevision      = 37
	defaultLimit     = 1 << 20
	handshakeTimeout = 5 * time.Second
	writeTimeout     = 5 * time.Second
)

// Variables for the tests.
var (
	minRetry  = time.Second
	maxRetry  = 30 * time.Second
	maxEvents = 4096 // waiting for the receiver
)

// Client is the API over Rex Server's control connection.
type Client struct {
	socket  string
	stop    context.CancelFunc
	running sync.WaitGroup
	events  chan Event
	wake    chan struct{}

	mu      sync.Mutex
	link    *link // nil without a connection
	err     error // why there is none
	waiting []Event
}

var _ API = (*Client)(nil)

// Dial connects to the socket that Endpoint gave. ctx is only for this first
// connection, and its failure isn't retried. Later ones are, until Close.
func Dial(ctx context.Context, socket string) (*Client, error) {
	l, err := connect(ctx, socket)
	if err != nil {
		return nil, err
	}
	running, stop := context.WithCancel(context.Background())
	c := &Client{socket: socket, stop: stop, events: make(chan Event), wake: make(chan struct{}, 1), link: l}
	c.running.Go(func() { c.run(running, l) })
	c.running.Go(func() { c.deliver(running) })
	return c, nil
}

// Close ends the connection for good and closes Events.
func (c *Client) Close() {
	c.stop()
	c.running.Wait()
}

func (c *Client) Events() <-chan Event { return c.events }

func (c *Client) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := State{Connected: c.link != nil, Err: c.err}
	if c.link != nil {
		s.Revision = c.link.revision
	}
	return s
}

func (c *Client) Call(ctx context.Context, method string, payload, out any) (uint64, error) {
	c.mu.Lock()
	l, err := c.link, c.err
	c.mu.Unlock()
	if l == nil {
		return 0, fmt.Errorf("%w: %w", ErrDisconnected, err)
	}
	return l.call(ctx, method, payload, out)
}

func (c *Client) Block(ctx context.Context, session, block, method string, args, out any) (uint64, error) {
	return c.Call(ctx, "block.method", struct {
		SessionID string `json:"session_id"`
		BlockID   string `json:"block_id"`
		Method    string `json:"method"`
		Args      any    `json:"args,omitempty"`
	}{session, block, method, args}, out)
}

func (c *Client) run(ctx context.Context, l *link) {
	defer c.change(nil, net.ErrClosed, "")
	retry := minRetry
	for {
		started := time.Now()
		err := l.serve(ctx, c.push)
		if ctx.Err() != nil {
			return
		}
		c.change(nil, err, EventLost)
		// Not after every connection, or one that always breaks at once would
		// be tried every second.
		if time.Since(started) > maxRetry {
			retry = minRetry
		}
		for l = nil; l == nil; retry = min(2*retry, maxRetry) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(retry):
			}
			if l, err = connect(ctx, c.socket); err != nil {
				c.change(nil, err, "")
			}
		}
		c.change(l, nil, EventReconnected)
	}
}

// change announces the new state in the same step, so the receiver of
// EventReconnected can make calls.
func (c *Client) change(l *link, err error, event string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.link, c.err = l, err
	if event != "" {
		c.add(Event{Type: event})
	}
}

// push never waits for the receiver: that would also hold up the answers, and
// a receiver that makes a call would never get its own.
func (c *Client) push(e Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.waiting) >= maxEvents {
		return errors.New("too many Rex events wait to be handled")
	}
	c.add(e)
	return nil
}

func (c *Client) add(e Event) {
	c.waiting = append(c.waiting, e)
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Client) next() (Event, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.waiting) == 0 {
		return Event{}, false
	}
	e := c.waiting[0]
	c.waiting[0] = Event{}
	c.waiting = c.waiting[1:]
	return e, true
}

func (c *Client) deliver(ctx context.Context) {
	defer close(c.events)
	for {
		e, ok := c.next()
		if !ok {
			select {
			case <-c.wake:
				continue
			case <-ctx.Done():
				return
			}
		}
		select {
		case c.events <- e:
		case <-ctx.Done():
			return
		}
	}
}

// link is one connection. ctx ends with it, and its cause says why.
type link struct {
	ws       *websocket.Conn
	limit    int
	revision int
	requests chan []byte
	ctx      context.Context
	cancel   context.CancelCauseFunc

	mu     sync.Mutex
	lastID uint64
	calls  map[string]chan<- response
}

type request struct {
	Type    string `json:"type"`
	ID      string `json:"id"` // Rex closes the connection over a number
	Method  string `json:"method"`
	Payload any    `json:"payload"`
}

type response struct {
	Seq     uint64
	Payload json.RawMessage
	Error   *Error
}

func connect(ctx context.Context, socket string) (*link, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	ws, _, err := websocket.Dial(ctx, "ws://rex/api/control", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: transport}, Subprotocols: []string{protocol},
	})
	if err != nil {
		return nil, fmt.Errorf("connect to Rex: %w", err)
	}
	limit, revision, err := handshake(ctx, ws)
	if err != nil {
		_ = ws.CloseNow()
		return nil, fmt.Errorf("connect to Rex: %w", err)
	}
	ws.SetReadLimit(int64(limit))
	l := &link{
		ws: ws, limit: limit, revision: revision,
		requests: make(chan []byte), calls: map[string]chan<- response{},
	}
	l.ctx, l.cancel = context.WithCancelCause(context.Background())
	return l, nil
}

// handshake returns the size limit of messages and Rex's API revision. The
// welcome also has a reconnect token, a secret: it isn't decoded, and no error
// quotes the message.
func handshake(ctx context.Context, ws *websocket.Conn) (limit, revision int, err error) {
	if ws.Subprotocol() != protocol {
		return 0, 0, errors.New("the server doesn't speak " + protocol)
	}
	hello := fmt.Sprintf(`{"type":"hello","api_revision":%d,"client":{"name":"raptorpack","label":"raptorpack"}}`, apiRevision)
	if err := ws.Write(ctx, websocket.MessageText, []byte(hello)); err != nil {
		return 0, 0, err
	}
	_, data, err := ws.Read(ctx)
	if err != nil {
		return 0, 0, err
	}
	var welcome struct {
		Type     string `json:"type"`
		Protocol string `json:"protocol"`
		Revision int    `json:"api_server_revision"`
		Limits   struct {
			MaxMessageBytes int `json:"max_message_bytes"`
		} `json:"limits"`
	}
	if json.Unmarshal(data, &welcome) != nil || welcome.Type != "welcome" || welcome.Protocol != protocol {
		return 0, 0, errors.New("the server didn't answer with a welcome for " + protocol)
	}
	if welcome.Limits.MaxMessageBytes <= 0 {
		return defaultLimit, welcome.Revision, nil
	}
	return welcome.Limits.MaxMessageBytes, welcome.Revision, nil
}

// serve returns when the connection has ended, with the reason.
func (l *link) serve(ctx context.Context, push func(Event) error) error {
	defer context.AfterFunc(ctx, func() { l.end(net.ErrClosed) })()
	var writer sync.WaitGroup
	writer.Go(l.write)
	l.end(l.read(push))
	writer.Wait()
	return context.Cause(l.ctx)
}

// end says goodbye, or Rex would keep the client and its panes for a while.
func (l *link) end(cause error) {
	l.cancel(cause)
	_ = l.ws.Close(websocket.StatusNormalClosure, "")
}

func (l *link) read(push func(Event) error) error {
	for {
		// Reading also answers Rex's pings.
		_, data, err := l.ws.Read(context.Background())
		if err != nil {
			return err
		}
		var m struct {
			Type    string          `json:"type"`
			ID      string          `json:"id"`
			Seq     uint64          `json:"seq"`
			Payload json.RawMessage `json:"payload"`
			Error   *Error          `json:"error"`
		}
		if json.Unmarshal(data, &m) != nil {
			return errors.New("broken message from Rex")
		}
		switch m.Type {
		case "event":
			e, err := DecodeEvent(m.Seq, m.Payload)
			if err == nil {
				err = push(e)
			}
			if err != nil {
				return err
			}
		case "response":
			l.mu.Lock()
			answer := l.calls[m.ID]
			delete(l.calls, m.ID)
			l.mu.Unlock()
			if answer != nil {
				answer <- response{m.Seq, m.Payload, m.Error}
			}
		}
	}
}

// write has its own time limit, since the library closes the connection when
// the context of a write ends.
func (l *link) write() {
	for {
		select {
		case <-l.ctx.Done():
			return
		case data := <-l.requests:
			ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
			err := l.ws.Write(ctx, websocket.MessageText, data)
			cancel()
			if err != nil {
				l.end(err)
				return
			}
		}
	}
}

func (l *link) call(ctx context.Context, method string, payload, out any) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if payload == nil {
		payload = struct{}{}
	}
	answer := make(chan response, 1)
	l.mu.Lock()
	l.lastID++
	id := strconv.FormatUint(l.lastID, 10)
	l.calls[id] = answer
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.calls, id)
		l.mu.Unlock()
	}()

	data, err := json.Marshal(request{"request", id, method, payload})
	if err != nil {
		return 0, err
	}
	if len(data) > l.limit {
		// Rex would close the connection, and fail every other call with it.
		return 0, fmt.Errorf("%s: the request has %d bytes and Rex takes %d", method, len(data), l.limit)
	}
	select {
	case l.requests <- data:
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-l.ctx.Done():
		return 0, l.lost()
	}
	var r response
	select {
	case r = <-answer:
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-l.ctx.Done():
		return 0, l.lost()
	}
	if r.Error != nil {
		return r.Seq, r.Error
	}
	if out != nil {
		if err := json.Unmarshal(r.Payload, out); err != nil {
			return r.Seq, fmt.Errorf("answer to %s: %w", method, err)
		}
	}
	return r.Seq, nil
}

func (l *link) lost() error {
	return fmt.Errorf("%w: %w", ErrDisconnected, context.Cause(l.ctx))
}
