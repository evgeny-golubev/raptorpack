package pond

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// colours has the crabs' colours by kind, and the text's.
var colours = map[string]string{
	"agent":   "#4FB3A9",
	"editor":  "#6A8FD8",
	"git":     "#D9534F",
	"build":   "#E0A83A",
	"server":  "#8E6FD8",
	"remote":  "#A05FC8",
	"shell":   "#8C8C8C",
	"monitor": "#5AB0F0",
	"other":   "#6DBE6D",
	"text":    "#D6D6D6",
	"dim":     "#8A8A8A",
	"busy":    "#46A758",
	"idle":    "#8A8A8A",
	"bad":     "#E5484D",
}

// crabCols is a crab's width in cells.
const crabCols = (spriteWidth + 1) / 2

type state string

const (
	idle   state = "idle"
	busy   state = "busy" // bobs, steps and waves
	asleep state = "sleep"
)

// crab is how a crab looks.
type crab struct {
	outfit   string      // a key of outfits; "" is plain
	state    state       // "" is idle
	colour   string      // #rrggbb, else Claude's
	gradient ui.Gradient // when there is one, over colour
	accent   string      // #rrggbb for the outfit's accentInk, else the part's
}

// colour is a pixel's 0xRRGGBB with filled on top, so that the zero one is
// empty.
type colour uint32

const filled colour = 1 << 24

func (c colour) hex() string {
	return fmt.Sprintf("#%06X", uint32(c&0xFFFFFF))
}

func rgbOf(hex string) [3]float64 {
	n, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return [3]float64{float64(n >> 16 & 255), float64(n >> 8 & 255), float64(n & 255)}
}

func pixel(r, g, b float64) colour {
	part := func(v float64) colour { return colour(min(max(v, 0), 255)) }
	return filled | part(r)<<16 | part(g)<<8 | part(b)
}

// shade is c dimmed by factor, from 0 to 1.
func shade(c [3]float64, factor float64) colour {
	return pixel(math.Floor(c[0]*factor), math.Floor(c[1]*factor), math.Floor(c[2]*factor))
}

// gradientShade is the colour at t, from 0 to 1, of stops, dimmed by factor.
func gradientShade(stops ui.Gradient, t, factor float64) colour {
	t = max(0, min(1, t))
	steps := len(stops) - 1
	if steps <= 0 {
		return shade(stops[0], factor)
	}
	pos := t * float64(steps)
	i := min(steps-1, int(pos))
	f := pos - float64(i)
	a, b := stops[i], stops[i+1]
	mix := func(k int) float64 { return math.Floor((a[k]+(b[k]-a[k])*f)*factor + 0.5) }
	return pixel(mix(0), mix(1), mix(2))
}

// gradientCols is a crab's colour in each of its cell columns, so that an
// octant cell keeps one body colour.
func gradientCols(stops ui.Gradient, factor float64) [crabCols]colour {
	var cols [crabCols]colour
	for cx := range cols {
		cols[cx] = gradientShade(stops, float64(cx)/5, factor)
	}
	return cols
}

// canvas is cols x rows cells, each 2 x 4 pixels, with text on top.
type canvas struct {
	cols, rows int
	width      int      // in pixels
	px         []colour // by pixel row, from the top
	text       []cell   // by cell
	ids        []string // the click ID of each cell
}

type cell struct {
	char    string // "" is no text
	colour  colour
	bold    bool
	covered bool // by the wide character on its left, which is char
}

func newCanvas(cols, rows int) *canvas {
	cols, rows = max(cols, 0), max(rows, 0)
	return &canvas{
		cols:  cols,
		rows:  rows,
		width: cols * 2,
		px:    make([]colour, cols*2*rows*4),
		text:  make([]cell, cols*rows),
		ids:   make([]string, cols*rows),
	}
}

func (c *canvas) plot(x, y int, ink colour) {
	if x >= 0 && x < c.width && y >= 0 && y < c.rows*4 {
		c.px[y*c.width+x] = ink
	}
}

// segment is text in one colour, or along a gradient.
type segment struct {
	text     string
	colour   string // #rrggbb, else the text colour
	bold     bool
	gradient ui.Gradient // over colour
}

// write puts segments from cell column col of a row, in up to width cells. A
// wide character takes two cells, and the second draws nothing.
func (c *canvas) write(col, row int, segments []segment, width int) {
	if row < 0 || row >= c.rows {
		return
	}
	limit := min(c.cols, col+width)
	for _, seg := range segments {
		chars := characters(clip(ui.Clean(seg.text), limit-col))
		steps := float64(max(1, len(chars)-1))
		solid := shade(rgbOf(cmp.Or(seg.colour, colours["text"])), 1)
		for i, ch := range chars {
			ink := solid
			if len(seg.gradient) > 0 {
				ink = gradientShade(seg.gradient, float64(i)/steps, 1)
			}
			for n := range ch.width {
				if col+n >= 0 {
					c.text[row*c.cols+col+n] = cell{char: ch.text, colour: ink, bold: seg.bold, covered: n > 0}
				}
			}
			col += ch.width
		}
		if col >= limit {
			return
		}
	}
}

// character is what the user sees as one, an emoji sequence too, and its cells.
type character struct {
	text  string
	width int
}

// characters leaves out those without a width.
func characters(s string) []character {
	var out []character
	for s != "" {
		text, width := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
		if width > 0 {
			out = append(out, character{text, width})
		}
		s = s[len(text):]
	}
	return out
}

// link gives the cells of a rectangle a click ID.
func (c *canvas) link(col, row, width, height int, id string) {
	for y := max(row, 0); y < min(row+height, c.rows); y++ {
		for x := max(col, 0); x < min(col+width, c.cols); x++ {
			c.ids[y*c.cols+x] = id
		}
	}
}

// clip is clean text cut to n cells, ending in … when cut.
func clip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if ui.Width(s) <= n {
		return s
	}
	return ui.Clip(s, n-1) + "…"
}

// rowMap is where each of a crab's pixel rows lands, or -1 for a dropped one.
type rowMap [spriteHeight]int

// squeeze is the rows of a crab in a pane height pixels tall, and how many it
// keeps.
func squeeze(height int) (rowMap, int) {
	var dropped [spriteHeight]bool
	for i := 0; i < min(len(dropOrder), spriteHeight-height); i++ {
		dropped[dropOrder[i]] = true
	}
	var m rowMap
	kept := 0
	for y := range m {
		m[y] = -1
		if !dropped[y] {
			m[y] = kept
			kept++
		}
	}
	return m, kept
}

// drawCrab draws a crab with its left edge at cell column col and its kept
// pixel rows from pixel row oy. Busy crabs bob, step and wave; idle ones blink
// and fade; sleeping ones keep their eyes shut.
func (c *canvas) drawCrab(col, oy int, k crab, frame int, m rowMap) {
	ox := col * 2
	put := func(x, y int, ink colour, shift int) {
		if y >= 0 && y < spriteHeight && m[y] >= 0 {
			c.plot(ox+x, oy+m[y]+shift, ink)
		}
	}
	moving := k.state == busy
	factor := 0.6
	if moving {
		factor = 1
	}
	body := rgbOf(cmp.Or(k.colour, string(ui.ThemeOf(agent.Claude).Accent)))
	gradient := len(k.gradient) > 0
	inkAt := func(factor float64) func(int) colour {
		if gradient {
			cols := gradientCols(k.gradient, factor)
			return func(x int) colour { return cols[min(x/2, crabCols-1)] }
		}
		solid := shade(body, factor)
		return func(int) colour { return solid }
	}
	bodyAt := inkAt(factor)

	bob := 0
	if moving && (frame%4 == 1 || frame%4 == 2) {
		bob = -1
	}
	lifted := -1
	if moving {
		lifted = frame % 2
	}
	for pair, columns := range legs {
		for _, x := range columns {
			leg := bodyAt(x)
			top := legTop
			if pair == lifted {
				top++
			}
			for y := top; y < spriteHeight; y++ {
				put(x, y, leg, 0)
			}
			if bob < 0 {
				put(x, legTop, leg, -1)
			}
		}
	}

	eyeAt := func(int) colour { return shade(rgbOf(eyeColour), 1) }
	if k.state == asleep || (!moving && frame%20 == 0) {
		eyeAt = inkAt(factor * 0.7)
	}
	for dy, line := range bodyRows {
		for dx := range len(line) {
			switch line[dx] {
			case 'c':
				put(dx, bodyTop+dy, bodyAt(dx), bob)
			case 'k':
				put(dx, bodyTop+dy, eyeAt(dx), bob)
			}
		}
	}

	wave := -1
	if moving {
		wave = frame % 2
	}
	for side, x := range [2]int{armLeft, armRight} {
		shift := bob
		if side == wave {
			shift--
		}
		for dx := range armSize {
			ink := bodyAt(x + dx)
			for dy := range armSize {
				put(x+dx, armTop+dy, ink, shift)
			}
		}
	}

	speed := 4
	if moving {
		speed = 2
	}
	for _, p := range outfits[k.outfit] {
		shift := bob
		if p.fixed {
			shift = 0
		}
		for dy, line := range p.frames[frame/speed%len(p.frames)] {
			for dx := range len(line) {
				ink, ok := p.legend[line[dx]]
				x, y := p.x+dx, p.y+dy
				switch {
				case !ok:
				case ink == bodyInk:
					put(x, y, bodyAt(x), shift)
				case ink == accentInk:
					if accent := cmp.Or(k.accent, p.accent); accent != "" {
						put(x, y, shade(rgbOf(accent), factor), shift)
					}
				default:
					put(x, y, shade(rgbOf(ink), factor), shift)
				}
			}
		}
	}

	if k.state == asleep {
		drift := frame % 8 / 4
		z := "z"
		if drift > 0 {
			z = "Z"
		}
		c.write(col+crabCols-1+drift, max(0, oy/4-drift), []segment{{text: z, colour: colours["dim"]}}, 1)
	}
}

// render is the canvas's rows: each cell draws its 2 x 4 pixels as one octant
// character in its most common colour, and the other pixels in the next one;
// text goes on top. A row ends at its last drawn cell.
func (c *canvas) render() []plugin.Row {
	out := make([]plugin.Row, c.rows)
	for row := range c.rows {
		line := plugin.Row{}
		for col := range c.cols {
			if c.text[row*c.cols+col].covered {
				continue
			}
			s := c.cell(col, row)
			s.ID = c.ids[row*c.cols+col]
			if last := len(line) - 1; last >= 0 && sameLook(line[last], s) {
				line[last].Text += s.Text
			} else {
				line = append(line, s)
			}
		}
		if last := len(line) - 1; last >= 0 && line[last] == (plugin.Span{Text: line[last].Text}) {
			line = line[:last]
		}
		out[row] = line
	}
	return out
}

func (c *canvas) cell(col, row int) plugin.Span {
	if t := c.text[row*c.cols+col]; t.char != "" {
		s := plugin.Span{Text: t.char, Fg: t.colour.hex()}
		if t.bold {
			s.Style = "bold"
		}
		return s
	}
	var px [8]colour
	for i := range px {
		px[i] = c.px[(row*4+i/2)*c.width+col*2+i%2]
	}
	fg, bg := twoColours(px)
	if fg == 0 {
		return plugin.Span{Text: " "}
	}
	mask := 0
	for i, p := range px {
		if p == fg {
			mask |= 1 << i
		}
	}
	s := plugin.Span{Text: string(glyphs[mask]), Fg: fg.hex()}
	if bg != 0 {
		s.Bg = bg.hex()
	}
	return s
}

// twoColours is the most common colour of a cell's pixels and the next one, or
// 0 where the terminal's background is. The background counts as a colour and
// wins a tie, so that a crab's edge doesn't take a neighbour's colour.
func twoColours(px [8]colour) (fg, bg colour) {
	var inks [8]colour
	var counts [8]int
	n, empty := 0, 0
	for _, p := range px {
		if p == 0 {
			empty++
			continue
		}
		i := slices.Index(inks[:n], p)
		if i < 0 {
			i = n
			inks[n] = p
			n++
		}
		counts[i]++
	}
	fgn, bgn := 0, 0
	for i, ink := range inks[:n] {
		switch k := counts[i]; {
		case k > fgn || k == fgn && ink < fg:
			bg, bgn, fg, fgn = fg, fgn, ink, k
		case k > bgn || k == bgn && ink < bg:
			bg, bgn = ink, k
		}
	}
	if empty >= bgn {
		bg = 0
	}
	return fg, bg
}

func sameLook(a, b plugin.Span) bool {
	a.Text = b.Text
	return a == b
}
