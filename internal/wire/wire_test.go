package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// The test binary is also the daemon that TestStart starts.
func TestMain(m *testing.M) {
	if stub := os.Getenv("WIRE_TEST_STUB"); stub != "" {
		os.Exit(runStub(stub))
	}
	os.Exit(m.Run())
}

type about struct {
	PID         int
	Leader      bool
	Dir         string
	Args        []string
	NullStreams bool
}

func runStub(stub string) int {
	switch stub {
	case "exit 0":
		return 0
	case "exit 3":
		return 3
	}
	time.AfterFunc(20*time.Second, func() { os.Exit(1) })
	listener, err := net.Listen("unix", stub)
	if err != nil {
		return 1
	}
	sid, _ := syscall.Getsid(0)
	dir, _ := os.Getwd()
	a := about{os.Getpid(), sid == os.Getpid(), dir, os.Args[1:], true}
	null, err := os.Stat(os.DevNull)
	if err != nil {
		return 1
	}
	for _, f := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		info, err := f.Stat()
		a.NullStreams = a.NullStreams && err == nil && os.SameFile(info, null)
	}
	result, _ := json.Marshal(a)
	for {
		conn, err := listener.Accept()
		if err != nil {
			return 1
		}
		p := peer{conn, NewReader(conn)}
		if p.welcome("1") != nil {
			continue
		}
		for {
			m, err := p.Read()
			if err != nil {
				break
			}
			_ = p.send(Message{ID: m.ID, Result: result})
			if m.Method == "stop" {
				return 0
			}
		}
	}
}

// peer is the daemon's end of a connection.
type peer struct {
	net.Conn
	*Reader
}

func (p peer) Read() (Message, error) { return p.Reader.Read() }

func (p peer) send(m Message) error {
	line, err := Encode(m)
	if err == nil {
		_, err = p.Write(line)
	}
	return err
}

func (p peer) raw(line string) { _, _ = io.WriteString(p.Conn, line) }

func (p peer) welcome(version string) error {
	m, err := p.Read()
	if err != nil {
		return err
	}
	if m.Hello == nil {
		return fmt.Errorf("no hello in %+v", m)
	}
	return p.send(Message{Welcome: &Welcome{Version: version}})
}

func socketPath() string { return filepath.Join(os.Getenv("RAPTORPACK_HOME"), "d.sock") }

// serve runs handle for each connection, and closes it afterwards.
func serve(t *testing.T, handle func(peer)) string {
	t.Helper()
	socket := socketPath()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				handle(peer{conn, NewReader(conn)})
			}()
		}
	}()
	return socket
}

// serveCalls welcomes each client and runs handle for each of its requests,
// until handle returns false.
func serveCalls(t *testing.T, handle func(peer, Message) bool) string {
	t.Helper()
	return serve(t, func(p peer) {
		if p.welcome("1") != nil {
			return
		}
		for {
			m, err := p.Read()
			if err != nil || !handle(p, m) {
				return
			}
		}
	})
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func dial(t *testing.T, socket string) *Client {
	t.Helper()
	c, err := Dial(testContext(t), socket, Hello{Version: "1", Role: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestLines(t *testing.T) {
	for _, tt := range []struct {
		name string
		m    Message
		want string
	}{
		{"hello", Message{Hello: &Hello{"1", "pane", "b1"}}, `{"hello":{"version":"1","role":"pane","block":"b1"}}`},
		{"welcome", Message{Welcome: &Welcome{"1"}}, `{"welcome":{"version":"1"}}`},
		{"request", Message{ID: 1, Method: "m", Params: json.RawMessage("{\n}")}, `{"id":1,"method":"m","params":{}}`},
		{"result", Message{ID: 1, Result: json.RawMessage("null")}, `{"id":1,"result":null}`},
		{"error", Message{ID: 1, Error: &Error{"c", "m"}}, `{"id":1,"error":{"code":"c","message":"m"}}`},
		{"event", Message{Event: "e", Data: json.RawMessage("[1]")}, `{"event":"e","data":[1]}`},
	} {
		line, err := Encode(tt.m)
		if err != nil || string(line) != tt.want+"\n" {
			t.Errorf("%s: got %s, %v, want %s", tt.name, line, err, tt.want)
		}
	}
}

func TestReader(t *testing.T) {
	r := NewReader(strings.NewReader("{oops\n" + `{"id":7,"new":{"a":1}}` + "\n" + `{"id":8}`))
	if _, err := r.Read(); !errors.Is(err, ErrBadLine) {
		t.Errorf("broken line: %v", err)
	}
	if m, err := r.Read(); err != nil || m.ID != 7 {
		t.Errorf("line after it: %+v, %v", m, err)
	}
	if _, err := r.Read(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("cut off line: %v", err)
	}
	if _, err := NewReader(strings.NewReader("")).Read(); err != io.EOF {
		t.Errorf("end: %v", err)
	}
}

func TestSizeLimit(t *testing.T) {
	empty, err := Encode(Message{Event: "e", Data: json.RawMessage(`""`)})
	if err != nil {
		t.Fatal(err)
	}
	text := func(size int) json.RawMessage {
		return json.RawMessage(`"` + strings.Repeat("x", size) + `"`)
	}
	most := MaxLine - len(empty)
	line, err := Encode(Message{Event: "e", Data: text(most)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewReader(strings.NewReader(string(line))).Read(); err != nil {
		t.Errorf("a line of the greatest size: %v", err)
	}
	if _, err := Encode(Message{Event: "e", Data: text(most + 1)}); !errors.Is(err, ErrTooLong) {
		t.Errorf("sending a line over the limit: %v", err)
	}
	if _, err := NewReader(strings.NewReader("x" + string(line))).Read(); !errors.Is(err, ErrTooLong) {
		t.Errorf("reading a line over the limit: %v", err)
	}
}

func TestDialWithoutDaemon(t *testing.T) {
	testenv.Isolate(t)
	if _, err := Dial(testContext(t), socketPath(), Hello{}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("no socket: %v", err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath()})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	_ = listener.Close()
	if _, err := Dial(testContext(t), socketPath(), Hello{}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("stale socket: %v", err)
	}
}

func TestVersionMismatch(t *testing.T) {
	testenv.Isolate(t)
	socket := serve(t, func(p peer) { _ = p.welcome("2"); _, _ = p.Read() })

	_, err := Dial(testContext(t), socket, Hello{Version: "1"})
	mismatch, ok := errors.AsType[*VersionError](err)
	if !ok || *mismatch != (VersionError{Client: "1", Daemon: "2"}) {
		t.Errorf("got %v", err)
	}

	c, err := Dial(testContext(t), socket, Hello{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.DaemonVersion() != "2" {
		t.Errorf("the daemon's version is %q", c.DaemonVersion())
	}
}

func TestDialSilentDaemon(t *testing.T) {
	testenv.Isolate(t)
	socket := serve(t, func(p peer) { _, _ = p.Read(); _, _ = p.Read() })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Dial(ctx, socket, Hello{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

func TestCall(t *testing.T) {
	testenv.Isolate(t)
	var waiting *Message
	socket := serveCalls(t, func(p peer, m Message) bool {
		switch m.Method {
		case "later":
			waiting = &m
		case "echo":
			_ = p.send(Message{ID: m.ID, Result: m.Params})
			if waiting != nil {
				_ = p.send(Message{ID: waiting.ID, Result: json.RawMessage(`"late"`)})
			}
		case "unknown fields":
			p.raw(`{"news":{"a":1}}` + "\n")
			p.raw(fmt.Sprintf(`{"id":%d,"result":{"Name":"n","more":2},"extra":true}`+"\n", m.ID))
		default:
			_ = p.send(Message{ID: m.ID, Error: &Error{"unknown_method", "no " + m.Method}})
		}
		return true
	})
	c := dial(t, socket)
	ctx := testContext(t)

	late := make(chan string, 1)
	go func() {
		var got string
		if err := c.Call(ctx, "later", nil, &got); err != nil {
			got = err.Error()
		}
		late <- got
	}()
	for done := false; !done; {
		var got string
		if err := c.Call(ctx, "echo", "hi", &got); err != nil || got != "hi" {
			t.Fatalf("echo: %q, %v", got, err)
		}
		select {
		case got := <-late:
			if got != "late" {
				t.Errorf("later: %q", got)
			}
			done = true
		default:
		}
	}

	var named struct{ Name string }
	if err := c.Call(ctx, "unknown fields", nil, &named); err != nil || named.Name != "n" {
		t.Errorf("unknown fields: %+v, %v", named, err)
	}
	failed, ok := errors.AsType[*Error](c.Call(ctx, "nope", nil, nil))
	if !ok || failed.Code != "unknown_method" {
		t.Errorf("error answer: %v", failed)
	}
	if err := c.Call(ctx, "echo", strings.Repeat("x", MaxLine), nil); !errors.Is(err, ErrTooLong) {
		t.Errorf("too long: %v", err)
	}
	if err := c.Call(ctx, "echo", nil, nil); err != nil {
		t.Errorf("after the errors: %v", err)
	}
}

func TestCallTimeout(t *testing.T) {
	testenv.Isolate(t)
	socket := serveCalls(t, func(p peer, m Message) bool {
		if m.Method != "silent" {
			_ = p.send(Message{ID: m.ID})
		}
		return true
	})
	c := dial(t, socket)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.Call(ctx, "silent", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
	if err := c.Call(testContext(t), "next", nil, nil); err != nil {
		t.Errorf("the next call: %v", err)
	}
}

func TestSettingsChanged(t *testing.T) {
	testenv.Isolate(t)
	got := make(chan Message, 1)
	socket := serveCalls(t, func(p peer, m Message) bool {
		got <- m
		_ = p.send(Message{ID: m.ID})
		return true
	})
	if err := dial(t, socket).Call(testContext(t), MethodSettingsChanged, nil, nil); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m.Method != "settings_changed" || m.Params != nil {
		t.Errorf("sent %s %s", m.Method, m.Params)
	}
}

func TestSidecarSelect(t *testing.T) {
	testenv.Isolate(t)
	got := make(chan Message, 1)
	socket := serveCalls(t, func(p peer, m Message) bool {
		got <- m
		_ = p.send(Message{ID: m.ID})
		return true
	})
	if err := dial(t, socket).Call(testContext(t), MethodSidecarSelect, SidecarSelect{Sidecar: "s", Agent: "a"}, nil); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m.Method != "sidecar_select" || string(m.Params) != `{"sidecar":"s","agent":"a"}` {
		t.Errorf("sent %s %s", m.Method, m.Params)
	}
}

func TestSidecarDiff(t *testing.T) {
	testenv.Isolate(t)
	got := make(chan Message, 1)
	socket := serveCalls(t, func(p peer, m Message) bool {
		got <- m
		_ = p.send(Message{ID: m.ID})
		return true
	})
	params := SidecarDiff{Sidecar: "s", Scope: "uncommitted", Path: "app.go"}
	if err := dial(t, socket).Call(testContext(t), MethodSidecarDiff, params, nil); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m.Method != "sidecar_diff" || string(m.Params) != `{"sidecar":"s","scope":"uncommitted","path":"app.go"}` {
		t.Errorf("sent %s %s", m.Method, m.Params)
	}
}

func TestConnectionEndsMidCall(t *testing.T) {
	for _, tt := range []struct {
		name, answer string
		want         error
	}{
		{"gone", "", io.EOF},
		{"cut off", `{"id":1,"resu`, io.ErrUnexpectedEOF},
		{"broken line", "{oops\n", ErrBadLine},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testenv.Isolate(t)
			socket := serveCalls(t, func(p peer, _ Message) bool {
				p.raw(tt.answer)
				return false
			})
			c := dial(t, socket)
			err := c.Call(testContext(t), "m", nil, nil)
			if !errors.Is(err, ErrGone) || !errors.Is(err, tt.want) {
				t.Errorf("got %v", err)
			}
			if err := c.Call(testContext(t), "m", nil, nil); !errors.Is(err, ErrGone) {
				t.Errorf("the next call: %v", err)
			}
			if _, open := <-c.Events(); open {
				t.Error("Events is still open")
			}
		})
	}
}

func TestAnswerJustBeforeTheEnd(t *testing.T) {
	testenv.Isolate(t)
	socket := serveCalls(t, func(p peer, m Message) bool {
		_ = p.send(Message{ID: m.ID})
		return false
	})
	for range 50 {
		if err := dial(t, socket).Call(testContext(t), "stop", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUnreadEvents(t *testing.T) {
	testenv.Isolate(t)
	socket := serveCalls(t, func(p peer, m Message) bool {
		for range eventQueue + 1 {
			_ = p.send(Message{Event: "e"})
		}
		_ = p.send(Message{ID: m.ID})
		return true
	})
	c := dial(t, socket)
	if err := c.Subscribe(testContext(t), "e"); !errors.Is(err, ErrGone) {
		t.Errorf("got %v", err)
	}
}

func TestFollower(t *testing.T) {
	testenv.Isolate(t)
	connections := make(chan int, 10)
	for i := range 10 {
		connections <- i + 1
	}
	socket := serve(t, func(p peer) {
		n := <-connections
		version := "1"
		if n == 3 {
			version = "2"
		}
		if p.welcome(version) != nil {
			return
		}
		m, err := p.Read()
		if err != nil {
			return
		}
		if m.Method != MethodSubscribe || string(m.Params) != `{"event":"snapshot"}` {
			t.Errorf("got %+v", m)
		}
		_ = p.send(Message{Event: "other"})
		_ = p.send(Message{Event: "snapshot", Data: json.RawMessage(fmt.Sprint(n))})
		_ = p.send(Message{ID: m.ID})
		if m, err = p.Read(); err == nil {
			_ = p.send(Message{ID: m.ID})
		}
	})

	var got []string
	var client *Client
	f := Follower{
		Socket:    socket,
		Hello:     Hello{Version: "1", Role: "test"},
		Event:     "snapshot",
		Connected: func(c *Client) { client = c; got = append(got, "connected") },
		Data: func(e Event) {
			got = append(got, e.Name+string(e.Data))
			if e.Name != "snapshot" {
				return
			}
			if err := client.Call(testContext(t), "key", nil, nil); err != nil {
				t.Errorf("a call from Data: %v", err)
			}
		},
		Lost: func(err error) {
			if !errors.Is(err, ErrGone) {
				t.Errorf("lost: %v", err)
			}
			got = append(got, "lost")
		},
	}
	err := f.Run(testContext(t))
	if _, ok := errors.AsType[*VersionError](err); !ok {
		t.Errorf("Run ended with %v", err)
	}
	if want := "connected other snapshot1 lost connected other snapshot2 lost"; strings.Join(got, " ") != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

func TestFollowerStops(t *testing.T) {
	testenv.Isolate(t)
	socket := serveCalls(t, func(p peer, m Message) bool {
		_ = p.send(Message{ID: m.ID})
		return true
	})
	ctx, cancel := context.WithCancel(testContext(t))
	f := Follower{
		Socket:    socket,
		Connected: func(*Client) { cancel() },
		Data:      func(Event) {},
		Lost:      func(err error) { t.Errorf("lost: %v", err) },
	}
	if err := f.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestStart(t *testing.T) {
	testenv.Isolate(t)
	t.Setenv("WIRE_TEST_STUB", socketPath())
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx := testContext(t)
	if err := Start(ctx, bin, socketPath()); err != nil {
		t.Fatal(err)
	}
	c := dial(t, socketPath())
	var a about
	if err := c.Call(ctx, "stop", nil, &a); err != nil {
		t.Fatal(err)
	}
	if !a.Leader || !a.NullStreams || a.Dir != "/" || strings.Join(a.Args, " ") != "daemon" {
		t.Errorf("got %+v", a)
	}
	// A zombie would still take signal 0.
	for syscall.Kill(a.PID, 0) == nil {
		if ctx.Err() != nil {
			t.Fatal("the daemon is still there, or a zombie")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStartFails(t *testing.T) {
	testenv.Isolate(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(testContext(t), "/nonexistent/raptorpack", socketPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no binary: %v", err)
	}
	t.Setenv("WIRE_TEST_STUB", "exit 3")
	if err := Start(testContext(t), bin, socketPath()); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("exit code 3: %v", err)
	}
	t.Setenv("WIRE_TEST_STUB", "exit 0")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := Start(ctx, bin, socketPath()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("no socket: %v", err)
	}
}

func TestStartBesideAnotherDaemon(t *testing.T) {
	testenv.Isolate(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WIRE_TEST_STUB", "exit 0")
	started := make(chan error, 1)
	go func() { started <- Start(testContext(t), bin, socketPath()) }()
	time.Sleep(50 * time.Millisecond)
	serve(t, func(peer) {})
	if err := <-started; err != nil {
		t.Error(err)
	}
}
