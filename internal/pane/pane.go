// Package pane has the programs that draw raptorpack's own Rex panes.
package pane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

var (
	callTimeout = 5 * time.Second // shorter in a test
	// The daemon makes several calls to Rex for a float or a Hub run. Without an answer
	// in time the pane connects again, which ends all plugins.
	floatTimeout = 20 * time.Second
)

const (
	// A timer stands still while the Mac sleeps, so none is set for longer.
	maxWait    = 5 * time.Second
	wheelRows  = 3
	noticeRows = 4 // at most
	barRows    = 2 // a tab bar and the blank row under it
	sayTime    = 5 * time.Second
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
	layout(p *pane, cols, height int, now time.Time) layout
	wait(p *pane, now time.Time) time.Duration // until the rows look different
	connected(p *pane)
	event(p *pane, e wire.Event)
	key(p *pane, msg tea.KeyPressMsg)
	paste(p *pane, text string)
	click(p *pane, id string)
}

// layout is what there is to draw, from top to bottom.
type layout struct {
	bar      func(position string) ui.Row // nil without a bar
	pinned   []ui.Row
	rows     []ui.Row // the part that scrolls
	selected *[2]int  // the first and last of rows to keep in view, or nil
	bottom   []ui.Row
}

// position is where the user is in the rows that scroll.
type position struct {
	scroll int  // rows above the first one shown
	away   bool // the user scrolled the selected rows out of view
	back   bool // and has used a key or a click since, so another selection comes into view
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

// call is a request to the daemon. then gets its result, and can be nil. failed
// gets a refusal instead of the notice, and can be nil too.
type call struct {
	method string
	params any
	then   func(json.RawMessage)
	failed func(error)
}

// pane is the Bubble Tea model: the connection, the size, scrolling and drawing.
type pane struct {
	content       content
	width, height int
	position
	drawn   []ui.Row // all rows of the part that scrolls, without padding
	page    int      // how many of them show at once
	lines   []ui.Row // the whole screen
	picture string
	notice  string // at the bottom: no connection, or an error until the next key or click
	said    string // there without a notice, until saidEnd
	saidEnd time.Time
	noRex   string // there without both
	due     time.Time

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
		p.content.key(p, msg)
	case tea.PasteMsg:
		p.noticeSeen()
		p.content.paste(p, msg.Content)
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			p.scrollBy(-wheelRows)
		case tea.MouseWheelDown:
			p.scrollBy(wheelRows)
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
	timer := p.draw() // can make a call
	return p, tea.Batch(p.nextCall(), timer)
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

// say shows text at the bottom for a while.
func (p *pane) say(text string) {
	p.said, p.saidEnd = text, time.Now().Add(sayTime)
}

// scrollKey is for the keys that the content has no other use for.
func (p *pane) scrollKey(key string) {
	page := max(1, p.page-1)
	switch key {
	case "j", "down":
		p.scrollBy(1)
	case "k", "up":
		p.scrollBy(-1)
	case "space", "pgdown":
		p.scrollBy(page)
	case "b", "pgup":
		p.scrollBy(-page)
	case "g":
		p.scrollBy(-p.scroll)
	}
}

func (p *pane) scrollBy(rows int) {
	p.scroll += rows
	p.away, p.back = true, false
}

// call sends a request once the ones before have their answers, so that the last
// key wins. Without a connection it does nothing.
func (p *pane) call(method string, params any, then func(json.RawMessage)) {
	p.callOr(method, params, then, nil)
}

// callOr is call, where failed shows a refusal itself. After a lost connection
// neither then nor failed is called.
func (p *pane) callOr(method string, params any, then func(json.RawMessage), failed func(error)) {
	if p.client != nil {
		p.calls = append(p.calls, call{method, params, then, failed})
	}
}

func (p *pane) nextCall() tea.Cmd {
	if p.calling || len(p.calls) == 0 {
		return nil
	}
	client, next, limit := p.client, p.calls[0], callTimeout
	switch next.method {
	case wire.MethodSettingsOpen, wire.MethodViewOpen, wire.MethodHubToggle, wire.MethodHubStop, wire.MethodHubDock, wire.MethodHubFloat,
		wire.MethodDashboardJump, wire.MethodDashboardOpen:
		limit = floatTimeout
	}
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
	_, refused := errors.AsType[*wire.Error](msg.err)
	if refused && msg.call.failed != nil {
		msg.call.failed(msg.err)
	} else if refused {
		p.notice = "The daemon says: " + msg.err.Error()
	} else if msg.err != nil {
		msg.client.Close() // and the follower connects again
	} else if msg.call.then != nil {
		msg.call.then(msg.result)
	}
}

// askStatus has the pane say that the daemon has lost Rex.
func (p *pane) askStatus() {
	p.call(wire.MethodStatus, nil, func(result json.RawMessage) {
		var status wire.Status
		if !p.decode(result, &status) {
			return
		}
		p.noRex = ""
		if !status.Rex.Connected {
			p.noRex = strings.TrimSuffix("Not connected to Rex: "+status.Rex.Error, ": ")
		}
	})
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

func (p *pane) noticeLines() []ui.Row {
	notice := cmp.Or(p.notice, p.said, p.noRex)
	if notice == "" {
		return nil
	}
	lines := ui.Wrap(notice, p.cols(), ui.Style{Colour: ui.Yellow})
	return lines[:min(len(lines), noticeRows, max(0, p.height-1))]
}

// draw makes the picture and, when no earlier one is set, the timer for the next.
func (p *pane) draw() tea.Cmd {
	if p.width <= 0 || p.height <= 0 {
		return nil
	}
	now, cols := time.Now(), p.cols()
	if !now.Before(p.saidEnd) {
		p.said = ""
	}
	notice := p.noticeLines()
	height := p.height - len(notice)
	l := p.content.layout(p, cols, height, now)
	above := len(l.pinned)
	if l.bar != nil {
		above += barRows
	}
	p.drawn, p.page = l.rows, max(1, height-above-len(l.bottom))
	p.place(l.selected)
	last := min(len(p.drawn), p.scroll+p.page)

	lines := make([]ui.Row, 0, above+p.page+len(l.bottom)+len(notice))
	if l.bar != nil {
		shown := ""
		if len(p.drawn) > p.page {
			shown = fmt.Sprintf("%d–%d of %d", p.scroll+1, last, len(p.drawn))
		}
		lines = append(lines, l.bar(shown), nil)
	}
	lines = append(append(lines, l.pinned...), p.drawn[p.scroll:last]...)
	lines = append(lines, make([]ui.Row, p.page-(last-p.scroll))...)
	lines = append(append(lines, l.bottom...), notice...)
	p.lines = lines[len(lines)-p.height:] // in a tiny pane the top has no room

	painted := make([]string, p.height)
	for i, line := range p.lines {
		painted[i] = paint(line.Pad(cols))
	}
	p.picture = strings.Join(painted, "\n")

	wait := min(p.content.wait(p, now), maxWait)
	if p.said != "" {
		wait = min(wait, p.saidEnd.Sub(now))
	}
	due := now.Add(wait)
	if !p.due.IsZero() && !p.due.After(due) {
		return nil
	}
	p.due = due
	return tea.Tick(wait, func(time.Time) tea.Msg { return tickMsg(due) })
}

// place scrolls as far as there are rows, and to the selected ones.
func (p *pane) place(selected *[2]int) {
	if selected != nil && !p.away {
		p.scroll = max(selected[1]-p.page+1, min(p.scroll, selected[0]))
	}
	p.scroll = max(0, min(p.scroll, len(p.drawn)-p.page))
	if selected == nil || selected[0] >= p.scroll && selected[1] < p.scroll+p.page {
		p.away = false
	}
}

// at is the click ID in a column and row of the screen, counted from 0.
func (p *pane) at(x, y int) string {
	if y < 0 || y >= len(p.lines) {
		return ""
	}
	for _, span := range p.lines[y].Pad(p.cols()) {
		if x -= ui.Width(span.Text()); x < 0 {
			return span.ID
		}
	}
	return ""
}

// paint is the only place that makes escape sequences. A span's text has none.
// Spans in one style next to each other share their codes.
func paint(row ui.Row) string {
	var b strings.Builder
	for i := 0; i < len(row); {
		style := row[i].Style
		codes := sgrOf(style)
		if len(codes) > 0 {
			b.WriteString(codes.String())
		}
		for ; i < len(row) && row[i].Style == style; i++ {
			b.WriteString(row[i].Text())
		}
		if len(codes) > 0 {
			b.WriteString(ansi.ResetStyle)
		}
	}
	return b.String()
}

func sgrOf(s ui.Style) ansi.Style {
	style := ansi.NewStyle()
	if s.Bold {
		style = style.Bold()
	}
	if s.Dim {
		style = style.Faint()
	}
	if s.Reverse {
		style = style.Reverse(true)
	}
	if colour := colourOf(s.Colour); colour != nil {
		style = style.ForegroundColor(colour)
	}
	if colour := colourOf(s.Background); colour != nil {
		style = style.BackgroundColor(colour)
	}
	return style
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
