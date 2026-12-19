package pane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// listing is a content of numbered rows, each with its number as the click ID.
type listing struct {
	count   int
	every   time.Duration
	clicked []string
	keys    []string
}

func (l *listing) layout(*pane, int, int, time.Time) layout {
	var out layout
	for i := range l.count {
		out.rows = append(out.rows, ui.Row{ui.Text(fmt.Sprintf("row %d", i), ui.Style{})}.WithID(fmt.Sprint(i)))
	}
	return out
}

func (l *listing) wait(*pane, time.Time) time.Duration { return l.every }
func (l *listing) connected(*pane)                     {}
func (l *listing) event(*pane, wire.Event)             {}
func (l *listing) paste(*pane, string)                 {}
func (l *listing) click(_ *pane, id string)            { l.clicked = append(l.clicked, id) }

func (l *listing) key(p *pane, msg tea.KeyPressMsg) {
	if msg.String() == "x" {
		l.keys = append(l.keys, "x")
	} else {
		p.scrollKey(msg.String())
	}
}

var ours = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// screen is the picture without its colours, which must hold no other control
// character.
func screen(t *testing.T, p *pane) []string {
	t.Helper()
	text := ours.ReplaceAllString(p.View().Content, "")
	if i := strings.IndexFunc(text, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }); i >= 0 {
		t.Errorf("a control character in %q", text[i:min(len(text), i+20)])
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

func has(t *testing.T, p *pane, part string) {
	t.Helper()
	if text := strings.Join(screen(t, p), "\n"); !strings.Contains(text, part) {
		t.Errorf("no %q in:\n%s", part, text)
	}
}

func hasnt(t *testing.T, p *pane, part string) {
	t.Helper()
	if text := strings.Join(screen(t, p), "\n"); strings.Contains(text, part) {
		t.Errorf("%q in:\n%s", part, text)
	}
}

// keys gives each key to the pane as the terminal does.
func keys(p *pane, names ...string) {
	named := map[string]rune{
		"space": tea.KeySpace, "pgdown": tea.KeyPgDown, "pgup": tea.KeyPgUp,
		"down": tea.KeyDown, "up": tea.KeyUp, "enter": tea.KeyEnter, "esc": tea.KeyEscape,
		"left": tea.KeyLeft, "right": tea.KeyRight, "tab": tea.KeyTab, "backspace": tea.KeyBackspace,
	}
	for _, name := range names {
		key := tea.KeyPressMsg{Code: named[name]}
		if name == "space" {
			key.Text = " "
		} else if key.Code == 0 {
			key.Code, key.Text = []rune(name)[0], name
		}
		p.Update(key)
	}
}

func wheel(p *pane, button tea.MouseButton) { p.Update(tea.MouseWheelMsg{Button: button}) }

func press(p *pane, x, y int) { p.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}) }

func TestScrolling(t *testing.T) {
	list := &listing{count: 30, every: time.Hour}
	p := &pane{content: list}
	keys(p, "j") // before the size is known
	p.Update(tea.WindowSizeMsg{Width: 20, Height: 10})
	for _, c := range []struct {
		key string
		top int
	}{
		{"g", 0}, {"k", 0}, {"j", 1}, {"down", 2}, {"up", 1}, {"space", 10}, {"pgdown", 19}, {"space", 20},
		{"j", 20}, {"b", 11}, {"pgup", 2}, {"b", 0}, {"pgdown", 9}, {"g", 0},
	} {
		keys(p, c.key)
		if got := screen(t, p); got[0] != fmt.Sprintf("row %d", c.top) || len(got) != 10 {
			t.Errorf("after %s: %q", c.key, got)
		}
	}

	wheel(p, tea.MouseWheelDown)
	has(t, p, "row 12")
	press(p, 2, 1)
	press(p, 19, 1) // the empty last column
	wheel(p, tea.MouseWheelRight)
	wheel(p, tea.MouseWheelUp)
	press(p, 2, 1)
	p.Update(tea.MouseClickMsg{X: 2, Y: 1, Button: tea.MouseRight})
	if want := []string{"4", "1"}; !slices.Equal(list.clicked, want) {
		t.Errorf("clicked %q, want %q", list.clicked, want)
	}
	keys(p, "x")
	if !slices.Equal(list.keys, []string{"x"}) {
		t.Errorf("keys %q", list.keys)
	}

	// The rows become fewer, and the pane larger.
	keys(p, "space", "space", "space")
	list.count = 15
	p.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	if got := screen(t, p); got[0] != "row 3" || got[11] != "row 14" {
		t.Errorf("got %q", got)
	}
	list.count = 2
	p.Update(tea.WindowSizeMsg{Width: 4, Height: 12})
	if got := screen(t, p); got[0] != "row" || len(got) != 12 {
		t.Errorf("got %q", got)
	}
	press(p, 0, 5)
	if len(list.clicked) != 2 {
		t.Errorf("a click under the rows gave %q", list.clicked)
	}
}

func TestNotice(t *testing.T) {
	list := &listing{count: 30, every: time.Hour}
	p := &pane{content: list}
	p.Update(tea.WindowSizeMsg{Width: 30, Height: 8})
	p.Update(lostMsg{fmt.Errorf("%w: %w", wire.ErrNotRunning, errors.New("/some/socket"))})
	got := screen(t, p)
	if got[0] != "row 0" || got[6] != "reconnecting…" && got[7] != "reconnecting…" || len(got) != 8 {
		t.Errorf("got %q", got)
	}
	press(p, 1, 7)
	if list.clicked != nil {
		t.Errorf("a click on the message gave %q", list.clicked)
	}
	p.Update(lostMsg{errors.New("odd \x1b[2J\x1b]0;title\x07\u009b5n error")})
	has(t, p, "odd 5n error")
	p.Update(lostMsg{&wire.VersionError{Client: "2", Daemon: "1"}})
	has(t, p, "raptorpack 2, but the")
	for _, height := range []int{1, 2, 3} {
		p.Update(tea.WindowSizeMsg{Width: 1, Height: height})
		if got := screen(t, p); len(got) != height {
			t.Errorf("height %d: %q", height, got)
		}
	}
}

func TestOneTimer(t *testing.T) {
	list := &listing{count: 1, every: time.Hour}
	p := &pane{content: list}
	_, cmd := p.Update(tea.WindowSizeMsg{Width: 20, Height: 10})
	if cmd == nil || time.Until(p.due) > maxWait {
		t.Errorf("due in %v", time.Until(p.due))
	}
	if _, cmd = p.Update(tea.KeyPressMsg{Code: 'j'}); cmd != nil {
		t.Error("a second timer for the same time")
	}
	first := p.due
	list.every = time.Millisecond
	if _, cmd = p.Update(tea.KeyPressMsg{Code: 'j'}); cmd == nil {
		t.Fatal("no earlier timer")
	}
	second := p.due
	if _, cmd = p.Update(tickMsg(first)); cmd != nil || !p.due.Equal(second) {
		t.Error("an old timer counts")
	}
	if _, cmd = p.Update(tickMsg(second)); cmd == nil || p.due.Equal(second) {
		t.Error("the timer didn't go on")
	}
}

func TestPaint(t *testing.T) {
	for _, c := range []struct {
		style ui.Style
		want  string
	}{
		{ui.Style{}, "x"},
		{ui.Style{Colour: ui.Red, Bold: true}, "\x1b[1;31mx\x1b[m"},
		{ui.Style{Colour: ui.Purple, Dim: true}, "\x1b[2;38;5;141mx\x1b[m"},
		{ui.Style{Colour: "#0A80FF", Reverse: true}, "\x1b[7;38;2;10;128;255mx\x1b[m"},
		{ui.Style{Colour: "#1\x1b[2J"}, "x"},
		{ui.Style{Colour: "900"}, "x"},
		{ui.Style{Colour: "#010203", Background: "#0405ff"}, "\x1b[38;2;1;2;3;48;2;4;5;255mx\x1b[m"},
		{ui.Style{Background: ui.Red, Bold: true}, "\x1b[1;41mx\x1b[m"},
		{ui.Style{Background: "#1\x1b[2J"}, "x"},
	} {
		if got := paint(ui.Row{ui.Text("x", c.style)}); got != c.want {
			t.Errorf("%+v: %q, want %q", c.style, got, c.want)
		}
	}

	red, blue := ui.Style{Background: "#ff0000"}, ui.Style{Background: "#0000ff"}
	a, b := ui.Text("a", red), ui.Text("b", red)
	a.ID, b.ID = "1", "2"
	row := ui.Row{a, b, ui.Text("c", blue), ui.Text("d", ui.Style{}), ui.Text("e", ui.Style{}), ui.Text("f", blue)}
	const want = "\x1b[48;2;255;0;0mab\x1b[m\x1b[48;2;0;0;255mc\x1b[mde\x1b[48;2;0;0;255mf\x1b[m"
	if got := paint(row); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestQuit(t *testing.T) {
	p := &pane{content: &listing{}}
	_, cmd := p.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil || cmd() != tea.Quit() {
		t.Error("ctrl+c doesn't end the pane")
	}
}

// TestEnds runs the program on a pipe, so it never touches a real terminal.
func TestEnds(t *testing.T) {
	testenv.Isolate(t)
	for _, c := range []struct {
		name string
		end  func(keyboard *os.File)
	}{
		{"terminal gone", func(keyboard *os.File) { _ = keyboard.Close() }},
		{"hang-up", func(*os.File) { _ = syscall.Kill(os.Getpid(), syscall.SIGHUP) }},
		{"terminated", func(*os.File) { _ = syscall.Kill(os.Getpid(), syscall.SIGTERM) }},
		{"ctrl+c", func(keyboard *os.File) { _, _ = keyboard.WriteString("\x03") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			in, keyboard, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _, _ = in.Close(), keyboard.Close() }()
			out, err := os.Create(filepath.Join(t.TempDir(), "out"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = out.Close() }()
			written := func() string {
				data, err := os.ReadFile(out.Name())
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}

			ended := make(chan error, 1)
			go func() {
				o := Options{Socket: socketPath(), Input: in, Output: out}
				ended <- run(context.Background(), o, &listing{every: time.Hour}, "event")
			}()
			// By then run has its signal handler.
			testenv.Eventually(t, "the first picture", func() bool { return strings.Contains(written(), "\x1b[?1049h") })
			c.end(keyboard)
			select {
			case err := <-ended:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("still running")
			}
			for _, reset := range []string{"\x1b[?1049l", "\x1b[?25h", "\x1b[?1006l"} {
				if !strings.Contains(written(), reset) {
					t.Errorf("the end lacks %q", reset)
				}
			}
		})
	}
}

// The fake daemon --------------------------------------------------------------

func socketPath() string { return filepath.Join(os.Getenv("RAPTORPACK_HOME"), "d.sock") }

// fakeDaemon answers every call and remembers it.
type fakeDaemon struct {
	t        *testing.T
	listener net.Listener
	calls    chan string // a method and its params
	conns    chan net.Conn

	mu      sync.Mutex
	results map[string]string
	mute    string // a method whose next call gets no answer
}

func startFake(t *testing.T, version string, results map[string]string) *fakeDaemon {
	t.Helper()
	listener, err := net.Listen("unix", socketPath())
	if err != nil {
		t.Fatal(err)
	}
	d := &fakeDaemon{
		t: t, listener: listener, calls: make(chan string, 100), conns: make(chan net.Conn, 10), results: results,
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go d.serve(conn, version)
		}
	}()
	return d
}

func (d *fakeDaemon) serve(conn net.Conn, version string) {
	defer func() { _ = conn.Close() }()
	reader := wire.NewReader(conn)
	if m, err := reader.Read(); err != nil || m.Hello == nil || m.Hello.Block != "me" || m.Hello.Role != "pane" {
		return
	}
	send(conn, wire.Message{Welcome: &wire.Welcome{Version: version}})
	d.conns <- conn
	for {
		m, err := reader.Read()
		if err != nil {
			return
		}
		d.calls <- strings.TrimSpace(m.Method + " " + string(m.Params))
		d.mu.Lock()
		result, mute := d.results[m.Method], d.mute == m.Method
		if mute {
			d.mute = ""
		}
		d.mu.Unlock()
		if !mute {
			send(conn, wire.Message{ID: m.ID, Result: json.RawMessage(result)})
		}
	}
}

func (d *fakeDaemon) set(change func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change()
}

func send(conn net.Conn, m wire.Message) {
	if line, err := wire.Encode(m); err == nil {
		_, _ = conn.Write(line)
	}
}

// called waits for these calls, in this order.
func (d *fakeDaemon) called(want ...string) {
	d.t.Helper()
	for _, w := range want {
		select {
		case got := <-d.calls:
			if got != w {
				d.t.Errorf("called %s, want %s", got, w)
			}
		case <-time.After(10 * time.Second):
			d.t.Fatalf("no call of %s", w)
		}
	}
}

func (d *fakeDaemon) stop(conn net.Conn) { _, _ = d.listener.Close(), conn.Close() }

// driver runs a pane's commands as Bubble Tea does, one message at a time.
type driver struct {
	t    *testing.T
	p    *pane
	msgs chan tea.Msg
}

func drive(t *testing.T, c content, event string) *driver {
	t.Helper()
	return driveAt(t, Options{Socket: socketPath(), Version: "1", Block: "me"}, c, event)
}

func driveAt(t *testing.T, o Options, c content, event string) *driver {
	t.Helper()
	d := &driver{t, &pane{content: c}, make(chan tea.Msg, 100)}
	d.update(tea.WindowSizeMsg{Width: 61, Height: 60})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		follow(ctx, o, event, func(m tea.Msg) {
			select {
			case d.msgs <- m:
			case <-ctx.Done():
			}
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
	return d
}

func (d *driver) update(msg tea.Msg) {
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, cmd := range batch {
			d.start(cmd)
		}
		return
	}
	_, cmd := d.p.Update(msg)
	d.start(cmd)
}

func (d *driver) start(cmd tea.Cmd) {
	if cmd != nil {
		go func() {
			select {
			case d.msgs <- cmd():
			case <-d.t.Context().Done():
			}
		}()
	}
}

// until handles messages until the picture has this text.
func (d *driver) until(text string) {
	d.t.Helper()
	d.untilTrue(text, func() bool { return strings.Contains(strings.Join(screen(d.t, d.p), "\n"), text) })
}

func (d *driver) untilTrue(what string, ok func() bool) {
	d.t.Helper()
	limit := time.After(10 * time.Second)
	for !ok() {
		select {
		case msg := <-d.msgs:
			d.update(msg)
		case <-limit:
			d.t.Fatalf("not in time: %s\n%s", what, strings.Join(screen(d.t, d.p), "\n"))
		}
	}
}

// idle handles messages until every call has its answer.
func (d *driver) idle() {
	d.t.Helper()
	d.untilTrue("answers", func() bool { return !d.p.calling && len(d.p.calls) == 0 })
}

func TestSlowCalls(t *testing.T) {
	testenv.Isolate(t)
	old := callTimeout
	t.Cleanup(func() { callTimeout = old })
	callTimeout = 200 * time.Millisecond
	for method, params := range map[string]any{
		wire.MethodViewOpen: wire.ViewOpen{Post: 1}, wire.MethodHubDock: wire.HubDock{ID: "pi-x1"},
		wire.MethodDashboardJump: wire.DashboardJump{Block: "b1"}, wire.MethodDashboardOpen: wire.DashboardOpen{For: "b1"},
	} {
		t.Run(method, func(t *testing.T) {
			fake := startFake(t, "1", map[string]string{wire.MethodSessionFollow: `{"folded":[]}`, wire.MethodStatus: rexUp})
			fake.set(func() { fake.mute = method })
			d := drive(t, newSessionTab(), wire.EventFolds)
			<-fake.conns
			d.untilTrue("connected", func() bool { return d.p.client != nil })
			d.idle()
			d.p.call(method, params, nil)
			d.update(tea.MouseWheelMsg{}) // which sends it
			began, limit := time.Now(), 2*callTimeout
			d.start(func() tea.Msg { time.Sleep(limit); return nil })
			d.untilTrue("more than the usual limit", func() bool { return time.Since(began) >= limit })
			if !d.p.calling {
				t.Error("it didn't wait for the answer")
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	p := &pane{content: &listing{}, client: &wire.Client{}, calling: true}
	p.Update(tea.WindowSizeMsg{Width: 40, Height: 5})
	var failed []string
	p.callOr("first", nil, func(json.RawMessage) { t.Error("then after a refusal") }, func(err error) { failed = append(failed, err.Error()) })
	p.call("second", nil, nil)
	for _, c := range p.calls {
		p.Update(answerMsg{client: p.client, call: c, err: &wire.Error{Code: wire.CodeFailed, Message: c.method + " refused"}})
	}
	if !slices.Equal(failed, []string{"first refused"}) || p.notice != "The daemon says: second refused" {
		t.Errorf("failed %q, notice %q", failed, p.notice)
	}
}
