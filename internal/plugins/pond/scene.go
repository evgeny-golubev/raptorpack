package pond

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// tile is a crab with its three lines of text.
type tile struct {
	crab
	name, detail, extra string
	since               int64  // when it started, 0 when unknown
	block               string // its pane, the click ID; "" for none
	count               int
}

// view is what the pond shows: the main agent's crab, then the others.
type view struct {
	main  *tile
	crabs []tile
}

const (
	tileLabel = 16
	mainLabel = 32
)

// scene draws a tab's crabs on cols x rows cells. mainBlock is the main
// agent's pane from the last scene, kept while no agent is focused. moving is
// whether a crab is busy or asleep, or one starts or ends a blink on this
// frame.
func scene(cols, rows int, t plugin.Tab, jobs map[string][]job, frame int, now int64, mainBlock string) ([]plugin.Row, string, bool) {
	v, mainBlock := gather(t, jobs, now, mainBlock)
	return v.draw(cols, rows, frame), mainBlock, v.hasMotion() || v.hasBlink(frame)
}

// gather lays the tab out as crabs: the main agent (the focused one, else the
// last main, else the first), then each agent's subagents and jobs, the other
// agents and the panes' programs, busy ones first.
func gather(t plugin.Tab, jobs map[string][]job, now int64, mainBlock string) (view, string) {
	main := slices.IndexFunc(t.Agents, func(a plugin.TabAgent) bool { return a.Focused })
	if main < 0 {
		main = slices.IndexFunc(t.Agents, func(a plugin.TabAgent) bool { return a.Block == mainBlock })
	}
	if main < 0 && len(t.Agents) > 0 {
		main = 0
	}
	var v view
	var crabs, others []tile
	agentPanes := map[string]bool{}
	for i, a := range t.Agents {
		agentPanes[a.Block] = true
		k := agentTile(a, now)
		if i == main {
			v.main = &k
			mainBlock = a.Block
		} else {
			others = append(others, k)
		}
		for _, s := range a.Subagents {
			crabs = append(crabs, subagentTile(agent.Kind(a.Agent), s))
		}
		for _, j := range jobs[a.Block] {
			crabs = append(crabs, jobTile(j, now))
		}
	}
	crabs = append(crabs, others...)
	var panes []tile
	for _, p := range t.Panes {
		// An agent's pane is listed without its program: its agent has a crab.
		if p.Program != "" && !agentPanes[p.Block] {
			panes = append(panes, paneTile(p))
		}
	}
	slices.SortStableFunc(panes, func(a, b tile) int {
		return cmp.Compare(boolRank(a.state != busy), boolRank(b.state != busy))
	})
	v.crabs = group(append(crabs, panes...), now)
	return v, mainBlock
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func agentTile(a plugin.TabAgent, now int64) tile {
	kind := agent.Kind(a.Agent)
	k := tile{crab: agentCrab(kind, a.Model, a.Effort), block: a.Block}
	k.state = idle
	if a.State == string(agent.Working) {
		k.state = busy
	}
	k.name = cmp.Or(a.Name, kind.Name())
	k.detail = cmp.Or(ui.ModelName(a.Model), kind.Name())
	if a.Started != 0 {
		k.extra = "up " + duration(now-a.Started)
	}
	return k
}

func subagentTile(kind agent.Kind, s plugin.TabSubagent) tile {
	return tile{
		crab:   subagentCrab(kind, s.Type, s.Description),
		name:   cmp.Or(s.Description, s.Type, "agent"),
		detail: s.Type,
		since:  s.Started,
	}
}

func jobTile(j job, now int64) tile {
	k := tile{name: j.name, detail: j.detail, since: now - j.age}
	switch {
	case j.kind == "monitor":
		k.crab = crab{outfit: "lookout", state: busy, colour: colours["monitor"]}
	case j.kind == "program":
		kind, name := programKind(j.name)
		k.crab, k.name = kindCrab(kind, name), name
	case j.state == asleep:
		k.crab = crab{outfit: "sleeper", state: asleep, colour: colours["shell"]}
	default:
		k.crab = crab{outfit: "plain", state: busy, colour: colours["shell"]}
	}
	return k
}

// paneTile is the crab of a pane's program. A pane listening on a port is a
// server, whatever runs in front.
func paneTile(p plugin.TabPane) tile {
	kind, name := programKind(p.Program)
	if p.Port != 0 {
		kind = "server"
	}
	folder := strings.TrimRight(p.Cwd, "/")
	folder = folder[strings.LastIndex(folder, "/")+1:]
	k := tile{crab: kindCrab(kind, name), block: p.Block}
	if kind == "shell" {
		k.name, k.state, k.detail = cmp.Or(folder, name), asleep, "zzz"
		switch {
		case p.Exit != nil && *p.Exit != 0:
			k.outfit, k.state, k.detail = "fire", busy, fmt.Sprintf("exit %d!", *p.Exit)
		case p.Exit != nil:
			k.detail = "✓ zzz"
		}
	} else {
		k.name, k.detail, k.since = name, folder, p.Started
	}
	if p.Port != 0 {
		k.detail = fmt.Sprintf(":%d", p.Port)
	}
	return k
}

// group merges crabs with the same name, detail, outfit and state into one,
// which counts them and keeps the longest uptime. Waiting crabs go last; the
// rest keep their order.
func group(crabs []tile, now int64) []tile {
	type key struct {
		name, detail, outfit string
		state                state
	}
	var out []tile
	at := map[key]int{}
	for _, k := range crabs {
		id := key{k.name, k.detail, k.outfit, k.state}
		i, ok := at[id]
		if !ok {
			k.count = 1
			at[id] = len(out)
			out = append(out, k)
			continue
		}
		out[i].count++
		if k.since != 0 && (out[i].since == 0 || k.since < out[i].since) {
			out[i].since = k.since
		}
	}
	for i := range out {
		k := &out[i]
		if k.count > 1 {
			k.name += fmt.Sprintf(" ×%d", k.count)
		}
		if k.state == busy && k.since != 0 && k.extra == "" {
			k.extra = "up " + duration(now-k.since)
		}
	}
	slices.SortStableFunc(out, func(a, b tile) int {
		return cmp.Compare(boolRank(a.state == asleep), boolRank(b.state == asleep))
	})
	return out
}

// draw lays the pond out left to right: the main crab with its name, model
// and uptime, then the other crabs. They wrap onto more rows of crabs as the
// pane has room, the rows sitting at the bottom of the pane, above a blank row
// if there's room for one; when they still don't fit, the last place shows a
// plain crab counting the rest.
func (v view) draw(cols, rows, frame int) []plugin.Row {
	c := newCanvas(cols, rows)
	tall := min(max(rows, 0), 3)
	m, kept := squeeze(tall * 4)
	lines := max(1, (rows+1)/4)
	x := 0

	var mainLines [3][]segment
	mainWidth := 0
	if v.main != nil {
		mainLines = [3][]segment{
			{{text: v.main.name, colour: v.main.colour, bold: true, gradient: v.main.gradient}},
			{{text: v.main.detail, colour: colours["text"]}},
			{{text: v.main.extra, colour: colours["dim"]}},
		}
		for _, line := range mainLines {
			mainWidth = max(mainWidth, min(mainLabel, utf8.RuneCountInString(line[0].text)))
		}
		x = crabCols + 1 + mainWidth + 3
	}

	// Where the other crabs go: after the main crab on the first row, then
	// from the left on the rows below.
	crabs := v.crabs
	need := crabCols + 1 + tileLabel
	step := need + 2
	type slot struct{ x, line int }
	var slots []slot
	for line := range lines {
		sx := 0
		if line == 0 {
			sx = x
		}
		// A crab goes on a row only with room for its label, except at the
		// start of a row in a pane too narrow for one.
		for sx+need <= cols || sx == 0 && crabCols <= cols {
			slots = append(slots, slot{sx, line})
			sx += step
			if sx+need > cols {
				break
			}
		}
	}
	if len(crabs) > len(slots) && len(slots) > 0 {
		more := tile{
			crab:   crab{outfit: "plain", state: idle, colour: colours["shell"]},
			name:   fmt.Sprintf("+%d", len(crabs)-len(slots)+1),
			detail: "more crabs",
		}
		crabs = append(slices.Clone(crabs[:len(slots)-1]), more)
	}
	shown := min(len(crabs), len(slots))
	used := 1
	if shown > 0 {
		used = slots[shown-1].line + 1
	}
	// Rex pads above the text and not below it, so a spare row goes underneath.
	base := max(0, rows-(used*4-1)-1)
	top := func(line int) int { return base + line*4 }
	oy := func(line int) int { return top(line)*4 + tall*4 - kept }

	if v.main != nil {
		c.drawCrab(0, oy(0), v.main.crab, frame, m)
		for i, line := range mainLines {
			c.write(crabCols+1, top(0)+i, line, mainWidth)
		}
		if v.main.block != "" {
			c.link(0, top(0), crabCols+1+mainWidth, 3, v.main.block)
		}
	}
	for n, k := range crabs[:shown] {
		s := slots[n]
		c.drawCrab(s.x, oy(s.line), k.crab, frame+n+1, m)
		lx, row := s.x+crabCols+1, top(s.line)
		c.write(lx, row, []segment{{text: cmp.Or(k.name, "?"), colour: k.colour, bold: true, gradient: k.gradient}}, tileLabel)
		c.write(lx, row+1, []segment{{text: k.detail, colour: colours["dim"]}}, tileLabel)
		if k.extra != "" {
			c.write(lx, row+2, []segment{{text: k.extra, colour: colours["dim"]}}, tileLabel)
		}
		if k.block != "" {
			c.link(s.x, row, crabCols+1+tileLabel, 3, k.block)
		}
	}
	return c.render()
}

// hasMotion is whether a crab animates every frame: a busy or sleeping one.
func (v view) hasMotion() bool {
	moves := func(k tile) bool { return k.state == busy || k.state == asleep }
	return v.main != nil && moves(*v.main) || slices.ContainsFunc(v.crabs, moves)
}

// hasBlink is whether a crab starts or ends a blink on this frame.
func (v view) hasBlink(frame int) bool {
	blinks := func(f int) bool { return f%20 == 0 || (f-1)%20 == 0 }
	if v.main != nil && blinks(frame) {
		return true
	}
	for n := range v.crabs {
		if blinks(frame + n + 1) {
			return true
		}
	}
	return false
}

// duration is a number of seconds as 9s, 4m, 2h14m or 3d5h.
func duration(seconds int64) string {
	s := max(0, seconds)
	d, h, m := s/86400, s%86400/3600, s%3600/60
	switch {
	case d > 0 && h > 0:
		return fmt.Sprintf("%dd%dh", d, h)
	case d > 0:
		return fmt.Sprintf("%dd", d)
	case h > 0 && m > 0:
		return fmt.Sprintf("%dh%dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}
