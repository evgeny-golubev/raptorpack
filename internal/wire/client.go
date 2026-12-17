package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	startTimeout     = 5 * time.Second
	handshakeTimeout = 5 * time.Second
	writeTimeout     = 5 * time.Second
	startPoll        = 20 * time.Millisecond
	minRetry         = 100 * time.Millisecond
	maxRetry         = 2 * time.Second
	eventQueue       = 64
)

// ErrSandboxed is for agents, which run their commands in a sandbox.
var ErrSandboxed = errors.New("the sandbox that this command runs in doesn't let raptorpack reach its daemon. Run the same command again outside the sandbox")

type Event struct {
	Name string
	Data json.RawMessage
}

// Client is one connection to the daemon. Its methods can be called from
// several goroutines at once.
type Client struct {
	daemon string
	conn   net.Conn
	events chan Event
	done   chan struct{}

	writing sync.Mutex

	mu     sync.Mutex
	lastID uint64
	calls  map[uint64]chan Message
	err    error
}

// Dial connects and says hello. It fails with ErrNotRunning without a daemon,
// with ErrSandboxed when it isn't allowed to connect, and with a VersionError
// when the daemon has another version. An empty hello.Version accepts every
// daemon, which stopping an older one needs.
func Dial(ctx context.Context, socket string, hello Hello) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	conn, err := connect(ctx, socket)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	reader := NewReader(conn)
	version, err := handshake(conn, reader, hello)
	if !stop() {
		return nil, ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	c := &Client{
		daemon: version,
		conn:   conn,
		events: make(chan Event, eventQueue),
		done:   make(chan struct{}),
		calls:  map[uint64]chan Message{},
	}
	go c.read(reader)
	return c, nil
}

func connect(ctx context.Context, socket string) (net.Conn, error) {
	conn, err := new(net.Dialer).DialContext(ctx, "unix", socket)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return nil, fmt.Errorf("%w: %w", ErrNotRunning, err)
	}
	return conn, explainDenied(err)
}

func explainDenied(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%w (%w)", ErrSandboxed, err)
	}
	return err
}

func handshake(conn net.Conn, reader *Reader, hello Hello) (string, error) {
	line, err := Encode(Message{Hello: &hello})
	if err != nil {
		return "", err
	}
	if _, err := conn.Write(line); err != nil {
		return "", fmt.Errorf("%w: %w", ErrGone, err)
	}
	m, err := reader.Read()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrGone, err)
	}
	if m.Welcome == nil {
		return "", fmt.Errorf("%w: no welcome", ErrBadLine)
	}
	if hello.Version != "" && hello.Version != m.Welcome.Version {
		return "", &VersionError{Client: hello.Version, Daemon: m.Welcome.Version}
	}
	return m.Welcome.Version, nil
}

func (c *Client) DaemonVersion() string { return c.daemon }

// Events gives the subscribed events, and is closed when the connection ends.
// The connection is dropped when too many of them wait to be read.
func (c *Client) Events() <-chan Event { return c.events }

// Err says why the connection ended. It is nil until then.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Client) Close() { c.fail(net.ErrClosed) }

func (c *Client) fail(cause error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}
	c.err = fmt.Errorf("%w: %w", ErrGone, cause)
	close(c.done)
	_ = c.conn.Close()
}

func (c *Client) read(reader *Reader) {
	defer close(c.events)
	for {
		m, err := reader.Read()
		if err != nil {
			c.fail(err)
			return
		}
		if m.Event != "" {
			// Waiting here would also hold up the answers, and a reader of
			// events that makes a call would never get its own.
			select {
			case c.events <- Event{m.Event, m.Data}:
			default:
				c.fail(errors.New("events aren't being read"))
				return
			}
			continue
		}
		c.mu.Lock()
		answer := c.calls[m.ID]
		delete(c.calls, m.ID)
		c.mu.Unlock()
		if answer != nil {
			answer <- m
		}
	}
}

// Call sends a request and waits for its answer, which it decodes into result.
// params and result can be nil. It fails with an *Error from the daemon, or
// with ErrGone when the connection ends first.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m := Message{Method: method}
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return err
		}
		m.Params = data
	}

	answer := make(chan Message, 1)
	c.mu.Lock()
	c.lastID++
	m.ID = c.lastID
	c.calls[m.ID] = answer
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.calls, m.ID)
		c.mu.Unlock()
	}()

	line, err := Encode(m)
	if err != nil {
		return err
	}
	c.write(ctx, line)

	select {
	case m = <-answer:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		// The answer may have come just before the end, as for a stop.
		select {
		case m = <-answer:
		default:
			return c.Err()
		}
	}
	if m.Error != nil {
		return m.Error
	}
	if result == nil || m.Result == nil {
		return nil
	}
	if err := json.Unmarshal(m.Result, result); err != nil {
		return fmt.Errorf("%w: result of %s: %w", ErrBadLine, method, err)
	}
	return nil
}

// write ends the connection when it fails, since half a line may be sent.
func (c *Client) write(ctx context.Context, line []byte) {
	c.writing.Lock()
	defer c.writing.Unlock()
	if ctx.Err() != nil {
		return
	}
	deadline := time.Now().Add(writeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	err := c.conn.SetWriteDeadline(deadline)
	if err == nil {
		_, err = c.conn.Write(line)
	}
	if err != nil {
		c.fail(err)
	}
}

// Subscribe asks the daemon for an event, which then arrives in Events.
func (c *Client) Subscribe(ctx context.Context, event string) error {
	return c.Call(ctx, MethodSubscribe, Subscription{Event: event}, nil)
}

// Follower keeps a pane connected and subscribed to one event. Its functions are
// called one at a time, from Run.
type Follower struct {
	Socket string
	Hello  Hello
	Event  string

	Connected func(*Client) // the client is for calls, until Lost
	Data      func(Event)   // also the events that calls asked for
	Lost      func(error)   // also after every failed attempt to connect
}

// Run reconnects until ctx ends or the daemon has another version. It never
// starts the daemon.
func (f Follower) Run(ctx context.Context) error {
	retry := minRetry
	for {
		connected, err := f.follow(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, ok := errors.AsType[*VersionError](err); ok {
			return err
		}
		f.Lost(err)
		if connected {
			retry = minRetry
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retry):
		}
		retry = min(2*retry, maxRetry)
	}
}

func (f Follower) follow(ctx context.Context) (connected bool, err error) {
	c, err := Dial(ctx, f.Socket, f.Hello)
	if err != nil {
		return false, err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, c.Close)()
	subscribing, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	if err := c.Subscribe(subscribing, f.Event); err != nil {
		return false, err
	}
	f.Connected(c)
	for event := range c.Events() {
		if ctx.Err() != nil {
			break
		}
		f.Data(event)
	}
	return true, c.Err()
}

// Start runs `bin daemon` in its own session and waits until it listens on
// socket, for at most 5 seconds. bin is a full path. The daemon outlives ctx.
func Start(ctx context.Context, bin, socket string) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	cmd := exec.Command(bin, "daemon")
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the raptorpack daemon: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	for {
		conn, err := connect(ctx, socket)
		if err == nil {
			return conn.Close()
		}
		if errors.Is(err, ErrSandboxed) {
			return err
		}
		select {
		case exit := <-exited:
			// With exit code 0 another daemon holds the lock, and may be
			// about to listen.
			if exit != nil {
				if err := tryToListen(filepath.Dir(socket)); errors.Is(err, fs.ErrPermission) {
					return explainDenied(err)
				}
				return fmt.Errorf("the raptorpack daemon stopped at once: %w", exit)
			}
		case <-ctx.Done():
			return fmt.Errorf("the raptorpack daemon doesn't listen on %s: %w", socket, ctx.Err())
		case <-time.After(startPoll):
		}
	}
}

// tryToListen does in the state folder what the daemon needs there. The daemon
// runs in the same sandbox, and its own error goes nowhere.
func tryToListen(folder string) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	// No longer than the daemon's own name, as a socket's path is limited.
	listener, err := net.Listen("unix", filepath.Join(folder, fmt.Sprintf("%d.sock", os.Getpid())))
	if err != nil {
		return err
	}
	return listener.Close()
}
