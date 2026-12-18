package pane

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	chatEvery = 3 * time.Second // between two reads of the selected tab's threads
	scopeID   = "scope"         // the click ID of the counts
)

// DashboardPlace is where the Dashboard runs, as the program that opened it says.
type DashboardPlace struct {
	Float   bool   // it closes itself after going to an agent
	Session string // its own session's ID, for "this session", or empty when unknown
	Tab     string // the ID of the tab to select first, or empty
}

// Dashboard draws every agent in Rex until the user closes it.
func Dashboard(ctx context.Context, o Options, at DashboardPlace) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return run(ctx, o, newDashboardView(at, cancel), wire.EventStatus)
}

type dashboardView struct {
	at    DashboardPlace
	close func()

	last     *dashboard.Snapshot // nil until the first one
	all      bool                // all sessions are shown, else this one
	selected string              // the selected agent's block ID, empty before the first one
	index    int                 // its place in the shown agents, for when it goes
	want     string              // the tab to select once it has agents

	chat    dashboard.Chat
	space   string    // the Space that the chat belongs to
	chatAt  time.Time // when its threads were asked for last
	reading bool      // a talk_read waits for its answer
}

func newDashboardView(at DashboardPlace, close func()) *dashboardView {
	return &dashboardView{at: at, close: close, all: true, want: at.Tab}
}

// shownAgents are the agents of the scope, and where the selected one is.
type shownAgents struct {
	agents []dashboard.Agent
	spaces []dashboard.Space
	at     int // the selected agent's index in agents, or -1
	space  int // its index in spaces, or -1
}

func (d *dashboardView) shown() shownAgents {
	s := shownAgents{at: -1, space: -1}
	if d.last != nil {
		for _, a := range d.last.Agents {
			if d.all || a.SessionID == d.at.Session {
				s.agents = append(s.agents, a)
			}
		}
	}
	s.spaces = dashboard.Spaces(s.agents)
	s.at = slices.IndexFunc(s.agents, func(a dashboard.Agent) bool { return a.BlockID == d.selected })
	s.space = slices.IndexFunc(s.spaces, func(sp dashboard.Space) bool { return slices.Contains(sp.Agents, s.at) })
	return s
}

// reselect keeps the selected agent while it's shown. Else it takes the most
// urgent agent of the tab asked for, else the newest at first, else the agent
// that is now in its place.
func (d *dashboardView) reselect() shownAgents {
	s := d.shown()
	if len(s.agents) == 0 {
		return s
	}
	tab := slices.IndexFunc(s.spaces, func(sp dashboard.Space) bool { return s.agents[sp.Agents[0]].TabID == d.want })
	switch {
	case d.want != "" && tab >= 0:
		d.selected = s.agents[s.spaces[tab].Agents[0]].BlockID
	case s.at >= 0:
	case d.selected == "":
		d.selected = s.agents[dashboard.Newest(s.agents)].BlockID
	default:
		d.selected = s.agents[min(d.index, len(s.agents)-1)].BlockID
	}
	d.want = ""
	s = d.shown()
	d.index = s.at
	return s
}

func (d *dashboardView) layout(p *pane, cols, height int, now time.Time) layout {
	l := layout{bar: func(position string) ui.Row { return dashboardBar(cols, position) }, bottom: d.footer(cols)}
	if d.last == nil {
		l.rows = []ui.Row{{ui.Text("Looking for agents…", ui.Style{Dim: true})}}
		return l
	}
	s := d.reselect()
	l.pinned = []ui.Row{d.summary(s.agents, cols), nil}
	if s.at < 0 {
		l.rows = dashboard.Lines(nil, nil, cols, dashboard.Options{All: d.all})
		return l
	}
	space := s.spaces[s.space]
	d.follow(p, space, now)

	lw := dashboard.ListWidth(cols)
	rw := max(1, cols-lw-1)
	o := dashboard.Options{All: d.all, Now: now}
	if !d.chat.Focus {
		o.Selected = d.selected
	}
	cards := dashboard.Lines(s.agents, space.Agents, rw, o)
	page := height - barRows - len(l.pinned) - len(l.bottom)
	shown := dashboard.Snapshot{Agents: s.agents, RunsRead: d.last.RunsRead}
	details := dashboard.Details(&d.chat, shown, rw, max(8, page-1-len(cards)), now)
	right := slices.Concat(cards, []ui.Row{nil}, details)

	if d.chat.Focus {
		top := len(cards) + 1
		l.selected = &[2]int{top, min(len(right)-1, top+d.chat.Page+1)}
	} else {
		l.selected = rowsWith(right, dashboard.AgentPrefix+d.selected)
	}
	l.rows = beside(dashboard.SpaceLines(s.spaces, lw, s.space, page), lw, right, rw)
	return l
}

func dashboardBar(cols int, position string) ui.Row {
	bar := ui.Row{ui.Text(" Agent Dashboard ", ui.Style{Reverse: true})}
	if position != "" && bar.Width()+2+ui.Width(position) <= cols {
		bar = append(bar.Pad(cols-ui.Width(position)), ui.Text(position, ui.Style{Dim: true}))
	}
	return bar
}

var countColours = map[string]ui.Colour{
	rex.PaneBlocked: ui.Red, rex.PaneError: "209", rex.PaneWorking: ui.Blue, rex.PaneDone: ui.Green, rex.PaneIdle: ui.Grey,
}

// summary counts the agents in each state, and says which sessions are shown
// when both fit. A click on it shows the other sessions.
func (d *dashboardView) summary(agents []dashboard.Agent, cols int) ui.Row {
	dim := ui.Style{Dim: true}
	var counts ui.Row
	for _, c := range dashboard.Counts(agents) {
		if len(counts) > 0 {
			counts = append(counts, ui.Text(" · ", dim))
		}
		counts = append(counts, ui.Text(c.String(), ui.Style{Colour: countColours[c.State]}))
	}
	if counts == nil {
		counts = ui.Row{ui.Text("No agents", dim)}
	}
	scope := "This session · a"
	if d.all {
		scope = "All sessions · a"
	}
	if counts.Width()+2+ui.Width(scope) <= cols {
		counts = append(counts.Pad(cols-ui.Width(scope)), ui.Text(scope, dim))
	}
	return counts.Pad(cols).WithID(scopeID)
}

func (d *dashboardView) footer(cols int) []ui.Row {
	keys := "↑↓ tab · ←→ agent · Tab chat · Enter go · a scope · q close"
	short := "↑↓ · ←→ · Tab chat · Enter go · a scope"
	if d.chat.Focus {
		keys = "↑↓ scroll · PgUp PgDn page · Tab agents · Enter go · a scope · q close"
		short = "↑↓ PgUp PgDn · Tab agents · Enter go · a scope"
	}
	if ui.Width(keys) > cols {
		keys = short
	}
	return []ui.Row{ui.Row{ui.Text(keys, ui.Style{Dim: true})}.Clip(cols)}
}

// rowsWith is the first and the last row with a span of this ID, or nil.
func rowsWith(rows []ui.Row, id string) *[2]int {
	has := func(row ui.Row) bool { return slices.ContainsFunc(row, func(s ui.Span) bool { return s.ID == id }) }
	first := slices.IndexFunc(rows, has)
	if first < 0 {
		return nil
	}
	last := first
	for last+1 < len(rows) && has(rows[last+1]) {
		last++
	}
	return &[2]int{first, last}
}

// beside puts left, lw columns wide, and right, rw columns wide, one space apart.
func beside(left []ui.Row, lw int, right []ui.Row, rw int) []ui.Row {
	out := make([]ui.Row, max(len(left), len(right)))
	for j := range out {
		var l, r ui.Row
		if j < len(left) {
			l = left[j]
		}
		if j < len(right) {
			r = right[j]
		}
		out[j] = slices.Concat(l.Pad(lw), ui.Row{ui.Text(" ", ui.Style{})}, r.Clip(rw))
	}
	return out
}

// follow keeps the chat on the selected tab, and reads its threads every
// chatEvery while no other call waits.
func (d *dashboardView) follow(p *pane, space dashboard.Space, now time.Time) {
	if space.ID != d.space || space.Chat != d.chat.Address {
		d.space, d.chatAt = space.ID, time.Time{}
		d.chat = dashboard.Chat{Address: space.Chat, Focus: d.chat.Focus}
	}
	if d.chat.Address == "" || d.reading || p.client == nil || p.calling || len(p.calls) > 0 || now.Sub(d.chatAt) < chatEvery {
		return
	}
	address := d.chat.Address
	d.reading, d.chatAt = true, now
	read := wire.TalkRead{TalkTab: wire.TalkTab{Tab: address}, JSON: true}
	p.callOr(wire.MethodTalkRead, read, func(result json.RawMessage) {
		d.reading = false
		var found wire.TalkPosts
		if address == d.chat.Address && p.decode(result, &found) {
			d.chat.Error = ""
			d.chat.SetThreads(found.Threads)
		}
	}, func(err error) {
		d.reading = false
		if address == d.chat.Address {
			d.chat.Error = err.Error()
		}
	})
}

// wait is the next second, for the clocks on the cards and in LAST ACTIVITY.
func (d *dashboardView) wait(_ *pane, now time.Time) time.Duration {
	return time.Second - time.Duration(now.Nanosecond())
}

func (d *dashboardView) connected(p *pane) {
	d.reading, d.chatAt = false, time.Time{} // a read lost with the connection gets no answer
	p.call(wire.MethodDashboardFollow, nil, nil)
	d.askStatus(p)
}

func (d *dashboardView) event(p *pane, e wire.Event) {
	switch e.Name {
	case wire.EventDashboardSnapshot:
		var s dashboard.Snapshot
		if p.decode(e.Data, &s) {
			d.last = &s
		}
	case wire.EventStatus:
		d.askStatus(p)
	}
}

// askStatus has the pane say that the daemon has lost Rex.
func (d *dashboardView) askStatus(p *pane) {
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

func (d *dashboardView) key(p *pane, msg tea.KeyPressMsg) {
	key := msg.String()
	if !d.ownKey(p, key) {
		p.scrollKey(key)
		return
	}
	p.away = false
}

// ownKey does what the key does on the Dashboard, and tells whether it has a use.
func (d *dashboardView) ownKey(p *pane, key string) bool {
	s := d.shown()
	if d.chat.Focus {
		step := 0
		switch key {
		case "k", "up":
			step = 1
		case "j", "down":
			step = -1
		case "pgup":
			step = max(1, d.chat.Page-1)
		case "pgdown":
			step = -max(1, d.chat.Page-1)
		}
		if step != 0 {
			d.chat.Scroll = max(0, d.chat.Scroll+step)
			return true
		}
	}
	switch key {
	case "k", "up":
		d.selectSpace(s, s.space-1)
	case "j", "down":
		d.selectSpace(s, s.space+1)
	case "h", "left":
		d.selectInSpace(s, -1)
	case "l", "right":
		d.selectInSpace(s, 1)
	case "tab":
		d.chat.Focus = !d.chat.Focus
	case "enter":
		d.jump(p, s)
	case "a":
		d.all = !d.all
		if d.shown().at < 0 {
			d.selected = "" // so the newest is selected
		}
	case "q", "esc":
		d.close()
	default:
		return false
	}
	return true
}

// selectSpace selects the most urgent agent of the tab at k in the list.
func (d *dashboardView) selectSpace(s shownAgents, k int) {
	if k >= 0 && k < len(s.spaces) && k != s.space {
		d.selected = s.agents[s.spaces[k].Agents[0]].BlockID
	}
}

func (d *dashboardView) selectInSpace(s shownAgents, step int) {
	if s.space < 0 || d.chat.Focus {
		return
	}
	items := s.spaces[s.space].Agents
	at := slices.Index(items, s.at)
	d.selected = s.agents[items[max(0, min(len(items)-1, at+step))]].BlockID
}

// jump goes to the selected agent's pane. Only once that has worked does a
// float close, so a refusal stays to be read.
func (d *dashboardView) jump(p *pane, s shownAgents) {
	if s.at < 0 {
		return
	}
	p.call(wire.MethodDashboardJump, wire.DashboardJump{Block: d.selected}, func(json.RawMessage) {
		if d.at.Float {
			d.close()
		}
	})
}

func (d *dashboardView) click(p *pane, id string) {
	s := d.shown()
	p.away = false
	if block, ok := strings.CutPrefix(id, dashboard.AgentPrefix); ok {
		// In the chat no card looks selected, so the first click only selects.
		if block == d.selected && !d.chat.Focus {
			d.jump(p, s)
		}
		d.selected, d.chat.Focus = block, false
		return
	}
	if space, ok := strings.CutPrefix(id, dashboard.SpacePrefix); ok {
		d.selectSpace(s, slices.IndexFunc(s.spaces, func(sp dashboard.Space) bool { return sp.ID == space }))
		return
	}
	if id == scopeID {
		d.ownKey(p, "a")
	}
}

func (d *dashboardView) paste(*pane, string) {}
