package session

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// The click IDs, each with what follows it. A box's top row has ui.FoldPrefix
// and the box's name.
const (
	MemberPrefix = "member:" // a block ID: pins that agent
	// The rest open and close a part of a box, see Pane.Open.
	GatePrefix  = "gate:"  // file, shell or other; one at a time
	AgentPrefix = "agent:" // a subagent's ID
	ShowPrefix  = "show:"  // tests or failed; one at a time
	LogPrefix   = "log:"   // the ID of a LogEntry, the first one's for a group
)

// Pane is what belongs to one pane and not to the snapshot.
type Pane struct {
	Rows   int             // its height, which LOG fills
	Folded map[string]bool // boxes by name
	Open   map[string]bool // what is open, by click ID
	Focus  string          // the name of the highlighted box
}

// view is what a box needs beside the snapshot. Every box is a
//
//	func gateBox(s *Snapshot, v view) []ui.Row
//
// that returns nil when it has nothing to show, and no blank row around it.
type view struct {
	Pane
	cols  int
	now   time.Time // in the zone that times are shown in
	above int       // rows over LOG, without the blank one before it
}

// box is a box to fold, to which the caller adds Right.
func (v view) box(name, title string, ink ui.Ink) ui.Box {
	return ui.Box{Name: name, Title: title, Ink: ink, Folded: v.Folded[name], Focus: v.Focus == name}
}

// logRows is how many rows LOG can list: what the boxes above leave of the pane,
// or a whole pane when that is too little.
func (v view) logRows() int {
	frame := 3 // with the blank row before it
	if v.cols < ui.BoxMin {
		frame = 2
	}
	if room := v.Rows - v.above - frame; room >= 3 {
		return room
	}
	return max(3, v.Rows-frame)
}

// clock is the time in seconds that moves spinners and gradients.
func (v view) clock() float64 { return float64(v.now.UnixMilli()) / 1000 }

func header(s *Snapshot, v view) []ui.Row {
	name := styled(v.now.Format("Mon · 2 Jan 2006"), ui.Style{Colour: ui.Grey})
	if tab := strings.TrimSpace(ui.Clean(s.Tab)); tab != "" {
		name = bold(tab)
	}
	left := slices.Concat(coloured("◷ ", ui.ThemeOf(s.Agent).Clock), bold(v.now.Format("15:04")), plain("  "), name)

	count := map[string]int{}
	for _, m := range s.Members {
		count[m.state()]++
	}
	var counts []ui.Row
	for _, state := range []struct {
		name   string
		colour ui.Colour
	}{{needsYou, ui.Red}, {working, ui.Blue}, {idle, ui.Grey}} {
		if n := count[state.name]; n > 0 {
			counts = append(counts, coloured(fmt.Sprintf("%d %s", n, state.name), state.colour))
		}
	}
	return spread(left, dots(counts...), v.cols)
}

const (
	needsYou = "needs you"
	working  = "working"
	idle     = "idle"
)

// state is the member's state as the header and MEMBERS show it.
func (m Member) state() string {
	switch m.State {
	case rex.PaneBlocked:
		return needsYou
	case rex.PaneWorking:
		return working
	}
	return idle
}

func mainBox(s *Snapshot, v view) []ui.Row {
	theme := ui.ThemeOf(s.Agent)
	name := agentName(s)
	model := s.Model
	if model == "" {
		model = name
	}
	box := v.box("Main", model+" · main", theme.Ink)
	status := dim("○ idle")
	if s.Turn.running() {
		status = coloured("● running", theme.Accent)
	}
	if s.Error != "" {
		status = coloured("✗ unreadable", ui.Red)
	}
	var code ui.Row
	if s.CodeMode {
		code = coloured("code", theme.Clock)
	}
	box.Right = dots(code, status)

	return box.Rows(v.cols, func(n int) []ui.Row {
		var blocks [][]ui.Row
		if s.Error != "" {
			red := ui.Style{Colour: ui.Red}
			blocks = append(blocks, wrap("Can't read "+name+"'s files: "+s.Error, n, nil, nil, red, 0))
		}
		blocks = append(blocks, places(s, theme, n), meters(s, v, theme, n))
		var out []ui.Row
		for _, rows := range blocks {
			if len(out) > 0 && len(rows) > 0 {
				out = append(out, nil)
			}
			out = append(out, rows...)
		}
		if len(out) == 0 {
			out = append(out, dim("Nothing from "+name+" yet."))
		}
		return out
	})
}

// agentName is the selected agent's name, or Claude as 1.x says without one.
func agentName(s *Snapshot) string {
	if s.Agent == "" {
		return "Claude"
	}
	return s.Agent.Name()
}

// places are the session's title, branch and worktree.
func places(s *Snapshot, theme ui.Theme, n int) []ui.Row {
	var out []ui.Row
	if title := strings.TrimSpace(ui.Clean(s.Title)); title != "" {
		out = append(out, plain(title))
	}
	var branch, worktree ui.Row
	if s.Branch != "" {
		branch = slices.Concat(coloured("⎇ ", theme.Clock), plain(s.Branch))
	}
	if s.Worktree != "" {
		worktree = coloured("⑂ ", ui.Gold)
		switch {
		case s.Worktree != s.Branch && s.Repo != "":
			worktree = slices.Concat(worktree, dim(s.Repo+"/"), plain(s.Worktree))
		case s.Worktree != s.Branch:
			worktree = slices.Concat(worktree, plain(s.Worktree))
		case s.Repo != "":
			worktree = slices.Concat(worktree, plain(s.Repo+" wt"))
		default:
			worktree = slices.Concat(worktree, plain("worktree"))
		}
	}
	return append(out, spread(branch, worktree, n)...)
}

// meters are the effort and requests, the context, and the usage limits.
func meters(s *Snapshot, v view, theme ui.Theme, n int) []ui.Row {
	var effort, mode, requests, worked ui.Row
	if level := ui.Efforts[s.Effort]; level > 0 {
		effort = slices.Concat(theme.Ink.Gauge(float64(level)/5, 5, "▮", "▯"), bold(" "+s.Effort))
	}
	if s.Mode != "" {
		mode = dim(s.Mode)
	}
	if s.Requests > 0 {
		requests = dim(fmt.Sprintf("%d req", s.Requests))
	}
	if s.WorkedMS > 0 {
		worked = dim(minutes(s.WorkedMS / 60000))
	}
	out := spread(dots(effort, mode), dots(requests, worked), n)

	var context, size, compactions ui.Row
	switch {
	case s.Context > 0 && s.Window > 0:
		used := float64(s.Context) / float64(s.Window) * 100
		context = slices.Concat(dim("ctx "), gauge(used, 8), bold(" "+percent(used)))
		size = dim(tokens(s.Context) + "/" + tokens(s.Window))
	case s.Context > 0:
		context = slices.Concat(dim("ctx "), plain(tokens(s.Context)))
	}
	if s.Compactions > 0 {
		compactions = dim(fmt.Sprintf("⟲ %d", s.Compactions))
	}
	out = append(out, spread(context, join(plain("  "), []ui.Row{size, compactions}), n)...)

	var limits []ui.Row
	for _, limit := range s.Limits {
		used, left := limit.Used, limit.ResetsAt-v.now.Unix()
		var reset ui.Row
		if limit.ResetsAt != 0 {
			if left > 0 {
				reset = dim(" ↻" + timeLeft(left))
			} else {
				used = 0
			}
		}
		limits = append(limits, slices.Concat(dim(limit.Label+" "), gauge(used, 5), plain(" "+percent(used)), reset))
	}
	if len(limits) == 2 {
		return append(out, spread(limits[0], limits[1], n)...)
	}
	return append(out, flow(limits, n)...)
}

// gauge is n cells for a percentage that gets worse as it grows.
func gauge(used float64, n int) ui.Row {
	return ui.Ink{Colour: ui.LevelColour(used)}.Gauge(used/100, n, "▰", "▱")
}

func minutes(m int64) string {
	if m >= 60 {
		return fmt.Sprintf("%dh %02dm", m/60, m%60)
	}
	return fmt.Sprintf("%dm", m)
}

func timeLeft(seconds int64) string {
	m := (seconds + 59) / 60
	switch {
	case m >= 1440:
		return fmt.Sprintf("%dd%dh", m/1440, m%1440/60)
	case m >= 60:
		return fmt.Sprintf("%dh%dm", m/60, m%60)
	}
	return fmt.Sprintf("%dm", m)
}

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// turnBox is the Receipt's box, whose title is the turn line. While the turn runs
// its colours move with the clock.
func turnBox(s *Snapshot, v view) ui.Box {
	theme := ui.ThemeOf(s.Agent)
	box := v.box("Receipt", "turns", theme.Ink)
	switch turn := s.Turn; {
	case turn.running():
		elapsed := max(0, v.clock()-float64(turn.At))
		took := span(int64(elapsed))
		if elapsed < 60 {
			// Down, or it shows "60.0s" before "1m00s".
			took = fmt.Sprintf("%.1fs", math.Floor(elapsed*10)/10)
		}
		box.Title = spinner[int64(v.clock()*12)%int64(len(spinner))] + " turn " + took
		box.Phase = v.clock() * 0.45
	case turn.MS != nil:
		mark := ui.Style{Colour: ui.Mint, Bold: true}
		sign := "✓"
		if turn.Stopped {
			mark, sign = ui.Style{Dim: true}, "○"
		}
		box.Styled = slices.Concat(styled(sign, mark), bold(" last turn "+span(*turn.MS/1000)))
	}
	return box
}
