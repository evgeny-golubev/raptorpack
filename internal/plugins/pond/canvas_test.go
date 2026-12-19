package pond

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

func has(c *canvas, hex string) bool {
	return slices.Contains(c.px, shade(rgbOf(hex), 1))
}

func filledPixels(c *canvas) int {
	n := 0
	for _, p := range c.px {
		if p != 0 {
			n++
		}
	}
	return n
}

func whole() rowMap {
	m, _ := squeeze(spriteHeight)
	return m
}

func TestGlyphs(t *testing.T) {
	if glyphs[0] != ' ' || glyphs[255] != '█' || glyphs[3] != '\U0001FB82' {
		t.Errorf("glyphs 0, 3, 255: %q %q %q", glyphs[0], glyphs[3], glyphs[255])
	}
	seen := map[rune]bool{}
	for _, g := range glyphs {
		seen[g] = true
		if s := string(g); ui.Clean(s) != s || ui.Width(s) != 1 {
			t.Errorf("%U isn't one clean column", g)
		}
	}
	if len(seen) != len(glyphs) {
		t.Errorf("%d different glyphs in %d", len(seen), len(glyphs))
	}
}

func TestSqueeze(t *testing.T) {
	m, kept := squeeze(12)
	if kept != 12 || m != whole() {
		t.Errorf("3 rows: %v, %d kept", m, kept)
	}
	if crabCols != 7 {
		t.Errorf("crab width %d", crabCols)
	}
	m, kept = squeeze(8)
	if kept != 8 || m[9] != -1 || m[0] != -1 || m[1] != 0 || m[10] != 7 {
		t.Errorf("2 rows: lower body and hat tip dropped, hat and legs kept: %v, %d kept", m, kept)
	}
	if _, kept = squeeze(4); kept != 4 {
		t.Errorf("1 row: %d kept", kept)
	}
	if _, kept = squeeze(0); kept != 4 {
		t.Errorf("no room: %d kept", kept)
	}
}

func TestSquatCrab(t *testing.T) {
	for _, rows := range []int{1, 2} {
		c := newCanvas(crabCols, rows)
		m, kept := squeeze(rows * 4)
		c.drawCrab(0, rows*4-kept, crab{outfit: "cowboy", colour: colours["build"]}, 1, m)
		for y := range rows * 4 {
			if !slices.ContainsFunc(c.px[y*c.width:(y+1)*c.width], func(p colour) bool { return p != 0 }) {
				t.Errorf("%d rows: pixel row %d is empty", rows, y)
			}
		}
		legs := c.px[(rows*4-1)*c.width:]
		if legs[2] == 0 || legs[1] != 0 {
			t.Errorf("%d rows: legs not on the bottom row: %v", rows, legs)
		}
	}
}

func TestEveryOutfitDraws(t *testing.T) {
	plain := newCanvas(20, 6)
	plain.drawCrab(0, 0, crab{state: busy}, 1, whole())
	for _, name := range slices.Sorted(maps.Keys(outfits)) {
		c := newCanvas(20, 6)
		c.drawCrab(0, 0, crab{outfit: name, state: busy}, 1, whole())
		if name != "plain" && slices.Equal(c.px, plain.px) {
			t.Errorf("%s looks plain", name)
		}
		sleeper, plainSleeper := newCanvas(20, 6), newCanvas(20, 6)
		sleeper.drawCrab(8, 12, crab{outfit: name, state: asleep}, 2, whole())
		plainSleeper.drawCrab(8, 12, crab{state: asleep}, 2, whole())
		if name != "plain" && slices.Equal(sleeper.px, plainSleeper.px) {
			t.Errorf("%s looks plain asleep", name)
		}
		if got := sleeper.text[3*sleeper.cols+8+crabCols-1].char; got != "z" {
			t.Errorf("%s asleep: %q where its z goes", name, got)
		}
		for rows := 1; rows <= 2; rows++ {
			m, kept := squeeze(rows * 4)
			squat := newCanvas(crabCols, rows)
			squat.drawCrab(0, rows*4-kept, crab{outfit: name, state: busy}, 3, m)
			if filledPixels(squat) == 0 {
				t.Errorf("%s in %d rows draws nothing", name, rows)
			}
		}
	}
}

func TestSleepingCrab(t *testing.T) {
	c := newCanvas(10, 3)
	c.drawCrab(0, 0, crab{state: asleep, colour: colours["shell"]}, 0, whole())
	if has(c, eyeColour) {
		t.Error("open eyes")
	}
	if got := c.text[crabCols-1]; got.char != "z" || got.colour.hex() != colours["dim"] {
		t.Errorf("z: %+v", got)
	}
	awake := newCanvas(10, 3)
	awake.drawCrab(0, 0, crab{state: idle, colour: colours["shell"]}, 1, whole())
	if !has(awake, eyeColour) {
		t.Error("closed eyes")
	}
}

// A cell draws its 2 x 4 pixels in its two most common colours.
func TestRenderOctants(t *testing.T) {
	c := newCanvas(1, 1)
	one, two := pixel(1, 1, 1), pixel(2, 2, 2)
	c.px[0], c.px[1], c.px[2] = one, one, two
	want := plugin.Row{{Text: "\U0001FB82", Fg: "#010101"}}
	if got := c.render(); !slices.Equal(got[0], want) {
		t.Errorf("top quarter, empty pixels keep the background: %+v", got)
	}
	for i := range c.px {
		c.px[i] = one
		if i >= 5 {
			c.px[i] = two
		}
	}
	want = plugin.Row{{Text: string(glyphs[31]), Fg: "#010101", Bg: "#020202"}}
	if got := c.render(); !slices.Equal(got[0], want) {
		t.Errorf("two colours: %+v", got)
	}
}

func TestRenderCrab(t *testing.T) {
	c := newCanvas(160, 4)
	c.drawCrab(0, 4, crab{outfit: "cowboy", state: busy}, 3, whole())
	rows := c.render()
	if len(rows) != 4 || len(rows[0]) != 0 {
		t.Fatalf("a blank first row: %+v", rows)
	}
	text := ""
	cells := 0
	for _, row := range rows {
		for _, s := range row {
			text += s.Text
			cells += len([]rune(s.Text))
		}
	}
	if !strings.ContainsFunc(text, func(r rune) bool { return r >= 0x1CD00 && r <= 0x1CDE5 }) {
		t.Errorf("no octants in %q", text)
	}
	if cells > 3*crabCols {
		t.Errorf("rows don't end at the crab: %d cells", cells)
	}
}

func TestRenderMerges(t *testing.T) {
	c := newCanvas(10, 1)
	c.write(0, 0, []segment{{text: "ab", colour: "#112233", bold: true}, {text: "cd", colour: "#112233"}}, 10)
	c.link(2, 0, 3, 1, "pane:1")
	want := plugin.Row{
		{Text: "ab", Style: "bold", Fg: "#112233"},
		{Text: "cd", Fg: "#112233", ID: "pane:1"},
		{Text: " ", ID: "pane:1"},
	}
	if got := c.render()[0]; !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestWrite(t *testing.T) {
	if got := clip("crab-pond", 5); got != "crab…" {
		t.Errorf("clip: %q", got)
	}
	c := newCanvas(6, 1)
	c.write(1, 0, []segment{{text: "crab"}, {text: "pond", colour: "#112233"}}, 10)
	want := plugin.Row{{Text: " "}, {Text: "crab", Fg: colours["text"]}, {Text: "…", Fg: "#112233"}}
	if got := c.render()[0]; !slices.Equal(got, want) {
		t.Errorf("clipped to the canvas: %+v", got)
	}
	c.write(0, 1, []segment{{text: "x"}}, 1)
	c.write(-1, 0, []segment{{text: "xy"}}, 1)
	if got := c.render()[0]; got[0].Text != " " {
		t.Errorf("written outside: %+v", got)
	}

	if got := clip("名前です", 5); got != "名前…" {
		t.Errorf("clip of wide characters: %q", got)
	}
	// The click ID is on the x, after a wide character, a combining accent and
	// an emoji with a skin tone.
	wide := newCanvas(8, 1)
	wide.write(0, 0, []segment{{text: "名e\u0301👍🏽x"}}, 8)
	wide.link(5, 0, 2, 1, "pane:1")
	want = plugin.Row{{Text: "名e\u0301👍🏽", Fg: colours["text"]}, {Text: "x", Fg: colours["text"], ID: "pane:1"}, {Text: " ", ID: "pane:1"}}
	if got := wide.render()[0]; !slices.Equal(got, want) {
		t.Errorf("wide characters: %+v", got)
	}
}

func TestBuilderHat(t *testing.T) {
	hat := newCanvas(crabCols, 3)
	hat.drawCrab(0, 0, crab{outfit: "builder", state: busy, colour: colours["build"], accent: "#00ADD8"}, 0, whole())
	if !has(hat, "#00ADD8") {
		t.Error("no gopher blue hat")
	}
	hat = newCanvas(crabCols, 3)
	hat.drawCrab(0, 0, crab{outfit: "builder", state: busy, colour: colours["build"]}, 0, whole())
	if !has(hat, "#F2D13A") {
		t.Error("no default yellow hat")
	}
}

// Gradient crabs paint their body and label across the agent's stops.
func TestGradients(t *testing.T) {
	for _, tc := range []struct {
		kind        agent.Kind
		first, last string
	}{
		{agent.Agy, "#4285F4", "#34A853"},
		{agent.Cursor, "#0D9488", "#99F6E4"},
	} {
		theme := ui.ThemeOf(tc.kind)
		k := crab{outfit: "robot", state: busy, colour: string(theme.Accent), gradient: theme.Ink.Gradient}
		c := newCanvas(crabCols, 3)
		c.drawCrab(0, 0, k, 0, whole())
		if !has(c, tc.first) || !has(c, tc.last) {
			t.Errorf("%s crab isn't from %s to %s", tc.kind, tc.first, tc.last)
		}
		label := newCanvas(20, 1)
		label.write(0, 0, []segment{{text: "Antigravity", colour: k.colour, bold: true, gradient: k.gradient}}, 20)
		row := label.render()[0]
		if row[0].Fg != tc.first || row[len(row)-1].Fg != tc.last {
			t.Errorf("%s label: %+v", tc.kind, row)
		}
	}
	if got := gradientShade(ui.Gradient{{10, 20, 30}}, 0.5, 0.5).hex(); got != "#050A0F" {
		t.Errorf("one stop: %s", got)
	}
}

// A failed shell's crab burns, and its flames flicker.
func TestFire(t *testing.T) {
	c := newCanvas(crabCols, 3)
	c.drawCrab(0, 0, crab{outfit: "fire", state: busy, colour: colours["shell"]}, 0, whole())
	if !has(c, "#F2701A") || !has(c, "#F5C542") {
		t.Error("no flames")
	}
	frames := [2]*canvas{newCanvas(crabCols, 3), newCanvas(crabCols, 3)}
	frames[0].drawCrab(0, 0, crab{outfit: "fire"}, 1, whole())
	frames[1].drawCrab(0, 0, crab{outfit: "fire"}, 5, whole())
	if slices.Equal(frames[0].px, frames[1].px) {
		t.Error("still flames")
	}
}

// A full frame where every cell differs from its neighbours in both colours
// stays far below the line limit of the protocol.
func TestFullFrameSize(t *testing.T) {
	c := newCanvas(200, 6)
	for i := range c.cols * c.rows {
		col, row := i%c.cols, i/c.cols
		for p := range 8 {
			ink := pixel(float64(col), float64(row), float64(p/5))
			c.px[(row*4+p/2)*c.width+col*2+p%2] = ink
		}
	}
	rows := c.render()
	if n := len(rows[0]); n != c.cols {
		t.Fatalf("%d spans in a row of %d cells", n, c.cols)
	}
	line, err := plugin.Encode(plugin.Render{Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	if len(line) > plugin.MaxLine/10 {
		t.Errorf("%d bytes, over a tenth of %d", len(line), plugin.MaxLine)
	}
	m, err := plugin.NewReader(bytes.NewReader(line)).Read()
	if err != nil {
		t.Fatal(err)
	}
	if got := m.(plugin.Render).Rows; !slices.EqualFunc(got, rows, slices.Equal) {
		t.Error("the rows changed on the way")
	}
}
