// Package pane has the programs that draw raptorpack's own Rex panes.
package pane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var callTimeout = 5 * time.Second // shorter in a test

const (
	// A timer stands still while the Mac sleeps, so none is set for longer.
	maxWait    = 5 * time.Second
	wheelRows  = 3
	noticeRows = 4 // at most
)

// Options say where a pane is, and where its daemon.
type Options struct {
	Socket  string
	Version string
	Block   string // the Rex pane it runs in
	Input   *os.File
	Output  *os.File
}

// content is what one kind of pane shows. All of it runs in Update.
type content interface {
	rows(cols, height int, now time.Time) []ui.Row
	wait(p *pane, now time.Time) time.Duration // until the rows look different
	connected(p *pane)
	event(p *pane, e wire.Event)
	key(p *pane, key string)
	click(p *pane, id string)
}

// run draws c until the user, a signal or the end of the terminal stops it. The
// daemon's event is subscribed to before c.connected is called.
func run(ctx context.Context, o Options, c content, event string) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	// A second signal ends a pane whose terminal takes no more output.
	context.AfterFunc(ctx, stop)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// With these Bubble Tea writes files, with all that the pane shows in one.
	if err := errors.Join(os.Unsetenv("TEA_TRACE"), os.Unsetenv("TEA_DEBUG")); err != nil {
		return err
	}
	program := tea.NewProgram(&pane{content: c}, tea.WithContext(ctx), tea.WithoutSignalHandler(),
		tea.WithInput(&input{o.Input, cancel}), tea.WithOutput(o.Output))
	go follow(ctx, o, event, program.Send)
	_, err := program.Run()
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// input ends the program with its terminal, after which Bubble Tea would go on
// without input.
type input struct {
	*os.File
	ended func()
}

func (i *input) Read(data []byte) (int, error) {
	n, err := i.File.Read(data)
	if err != nil {
		i.ended()
	}
	return n, err
}

type (
	connectedMsg struct{ client *wire.Client }
	lostMsg      struct{ err error }
	tickMsg      time.Time // when it was due
	answerMsg    struct {
		client *wire.Client
		call   call
		result json.RawMessage
		err    error
	}
)

// follow brings the daemon's events to the pane, and never starts a daemon.
func follow(ctx context.Context, o Options, event string, send func(tea.Msg)) {
	err := wire.Follower{
		Socket:    o.Socket,
		Hello:     wire.Hello{Version: o.Version, Role: "pane", Block: o.Block},
		Event:     event,
		Connected: func(c *wire.Client) { send(connectedMsg{c}) },
		Data:      func(e wire.Event) { send(e) },
		Lost:      func(err error) { send(lostMsg{err}) },
	}.Run(ctx)
	if ctx.Err() == nil {
		send(lostMsg{err})
	}
}

// call is a request to the daemon. then gets its result, and can be nil.
type call struct {
	method string
	params any
	then   func(json.RawMessage)
}

// pane is the Bubble Tea model: the connection, the size, scrolling and drawing.
type pane struct {
	content       content
	width, height int
	scroll        int      // rows above the first one shown
	drawn         []ui.Row // all rows, without padding
	picture       string
	notice        string // at the bottom: no connection, or an error until the next key or click
	noRex         string // there without a notice
	due           time.Time

	client  *wire.Client // nil without a connection
	calls   []call       // that wait for the one before
	calling bool
}

func (p *pane) Init() tea.Cmd { return nil }

func (p *pane) View() tea.View {
	return tea.View{Content: p.picture, AltScreen: true, MouseMode: tea.MouseModeCellMotion}
}

func (p *pane) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
	case tickMsg:
		if !time.Time(msg).Equal(p.due) {
			return p, nil
		}
		p.due = time.Time{}
	case connectedMsg:
		p.client, p.notice, p.noRex = msg.client, "", ""
		p.content.connected(p)
	case lostMsg:
		p.client, p.calls, p.calling = nil, nil, false
		p.notice = lostNotice(msg.err)
	case answerMsg:
		if msg.client != p.client {
			return p, nil
		}
		p.calling = false
		p.answered(msg)
	case wire.Event:
		p.content.event(p, msg)
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return p, tea.Quit
		}
		p.noticeSeen()
		p.key(msg.String())
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			p.scroll -= wheelRows
		case tea.MouseWheelDown:
			p.scroll += wheelRows
		}
	case tea.MouseClickMsg:
		id := p.at(msg.X, msg.Y)
		p.noticeSeen()
		if id != "" && msg.Button == tea.MouseLeft {
			p.content.click(p, id)
		}
	default:
		return p, nil
	}
	return p, tea.Batch(p.nextCall(), p.draw())
}

func lostNotice(err error) string {
	if _, ok := errors.AsType[*wire.VersionError](err); ok {
		return err.Error() + ". Open this pane again once they match."
	}
	if errors.Is(err, wire.ErrNotRunning) || errors.Is(err, wire.ErrGone) {
		return "No raptorpack daemon, reconnecting…"
	}
	return "Reconnecting to the daemon: " + err.Error()
}

func (p *pane) noticeSeen() {
	if p.client != nil {
		p.notice = ""
	}
}

func (p *pane) key(key string) {
	page := max(1, p.page()-1)
	switch key {
	case "j", "down":
		p.scroll++
	case "k", "up":
		p.scroll--
	case "space", "pgdown":
		p.scroll += page
	case "b", "pgup":
		p.scroll -= page
	case "g":
		p.scroll = 0
	default:
		p.content.key(p, key)
	}
}

// call sends a request once the ones before have their answers, so that the last
// key wins. Without a connection it does nothing.
func (p *pane) call(method string, params any, then func(json.RawMessage)) {
	if p.client != nil {
		p.calls = append(p.calls, call{method, params, then})
	}
}

func (p *pane) nextCall() tea.Cmd {
	if p.calling || len(p.calls) == 0 {
		return nil
	}
	client, next, limit := p.client, p.calls[0], callTimeout
	p.calls, p.calling = p.calls[1:], true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		var result json.RawMessage
		err := client.Call(ctx, next.method, next.params, &result)
		return answerMsg{client, next, result, err}
	}
}

func (p *pane) answered(msg answerMsg) {
	if _, refused := errors.AsType[*wire.Error](msg.err); refused {
		p.notice = "The daemon says: " + msg.err.Error()
	} else if msg.err != nil {
		msg.client.Close() // and the follower connects again
	} else if msg.call.then != nil {
		msg.call.then(msg.result)
	}
}

// decode reads what the daemon sent, and says so when it can't.
func (p *pane) decode(data json.RawMessage, into any) bool {
	if err := json.Unmarshal(data, into); err != nil {
		p.notice = "Can't read the daemon's message: " + err.Error()
		return false
	}
	return true
}

// cols leaves the last column empty, as the boxes of 1.x do.
func (p *pane) cols() int { return max(1, p.width-1) }

func (p *pane) noticeLines() []string {
	notice := cmp.Or(p.notice, p.noRex)
	if notice == "" {
		return nil
	}
	lines := strings.Split(ansi.Wrap(ui.Clean(notice), p.cols(), ""), "\n")
	return lines[:min(len(lines), noticeRows, max(0, p.height-1))]
}

// page is how many rows show at once.
func (p *pane) page() int { return max(1, p.height-len(p.noticeLines())) }

// draw makes the picture and, when no earlier one is set, the timer for the next.
func (p *pane) draw() tea.Cmd {
	if p.width <= 0 || p.height <= 0 {
		return nil
	}
	now, cols, page := time.Now(), p.cols(), p.page()
	p.drawn = p.content.rows(cols, page, now)
	p.scroll = max(0, min(p.scroll, len(p.drawn)-page))

	lines := make([]string, 0, p.height)
	for _, row := range p.drawn[p.scroll:min(len(p.drawn), p.scroll+page)] {
		lines = append(lines, paint(row.Pad(cols)))
	}
	for len(lines) < page {
		lines = append(lines, "")
	}
	for _, line := range p.noticeLines() {
		lines = append(lines, paint(ui.Row{ui.Text(line, ui.Style{Colour: ui.Yellow})}))
	}
	p.picture = strings.Join(lines, "\n")

	wait := min(p.content.wait(p, now), maxWait)
	due := now.Add(wait)
	if !p.due.IsZero() && !p.due.After(due) {
		return nil
	}
	p.due = due
	return tea.Tick(wait, func(time.Time) tea.Msg { return tickMsg(due) })
}

// at is the click ID in a column and row of the screen, counted from 0.
func (p *pane) at(x, y int) string {
	i := p.scroll + y
	if y < 0 || y >= p.page() || i >= len(p.drawn) {
		return ""
	}
	for _, span := range p.drawn[i].Pad(p.cols()) {
		if x -= ui.Width(span.Text()); x < 0 {
			return span.ID
		}
	}
	return ""
}

// paint is the only place that makes escape sequences. A span's text has none.
func paint(row ui.Row) string {
	var b strings.Builder
	for _, span := range row {
		style := ansi.NewStyle()
		if span.Style.Bold {
			style = style.Bold()
		}
		if span.Style.Dim {
			style = style.Faint()
		}
		if span.Style.Reverse {
			style = style.Reverse(true)
		}
		if colour := colourOf(span.Style.Colour); colour != nil {
			style = style.ForegroundColor(colour)
		}
		b.WriteString(style.Styled(span.Text()))
	}
	return b.String()
}

func colourOf(c ui.Colour) ansi.Color {
	hex, isHex := strings.CutPrefix(string(c), "#")
	if isHex {
		if rgb, err := strconv.ParseUint(hex, 16, 24); err == nil {
			return ansi.RGBColor{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb)}
		}
		return nil
	}
	n, err := strconv.ParseUint(string(c), 10, 8)
	switch {
	case err != nil:
		return nil
	case n < 16:
		return ansi.BasicColor(n)
	}
	return ansi.IndexedColor(n)
}
