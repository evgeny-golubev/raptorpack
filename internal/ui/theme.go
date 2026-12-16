package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
)

// Colour is "#rrggbb", or a number from 0 to 255 in the terminal's palette. An
// empty one is the terminal's text colour.
type Colour string

const (
	Red      Colour = "1"
	Green    Colour = "2"
	Yellow   Colour = "3"
	Cyan     Colour = "6"
	Blue     Colour = "75"
	Teal     Colour = "80"
	Aqua     Colour = "87"
	Mint     Colour = "114"
	Purple   Colour = "141"
	Lavender Colour = "147"
	Orange   Colour = "209"
	Gold     Colour = "221"
	Grey     Colour = "245"
)

// LevelColour is for a gauge that gets worse as it fills.
func LevelColour(percent float64) Colour {
	switch {
	case percent >= 90:
		return Red
	case percent >= 70:
		return Yellow
	}
	return Mint
}

// Gradient has the colours that a line runs through from left to right.
type Gradient [][3]float64

// at is the colour at t, from 0 to 1. A growing phase moves the colours along
// the line and back.
func (g Gradient) at(t, phase float64) Colour {
	d := math.Mod(t-phase, 2)
	if d < 0 {
		d += 2
	}
	t = 1 - math.Abs(d-1)
	last := len(g) - 1
	// In 255 steps, so that neighbours often share a colour and a span.
	pos := math.Floor(t*255+0.5) / 255 * float64(last)
	i := min(int(pos), max(last-1, 0))
	a, b := g[i], g[min(i+1, last)]
	var c [3]int
	for k := range c {
		c[k] = int(a[k] + (b[k]-a[k])*(pos-float64(i)) + 0.5)
	}
	return Colour(fmt.Sprintf("#%02X%02X%02X", c[0], c[1], c[2]))
}

// Ink colours borders, titles and gauges: with the gradient when there is one,
// else with the colour.
type Ink struct {
	Colour   Colour
	Gradient Gradient
}

func (i Ink) at(col, cols int, phase float64) Colour {
	if len(i.Gradient) == 0 {
		return i.Colour
	}
	return i.Gradient.at(float64(col)/float64(max(cols-1, 1)), phase)
}

// Paint is text in this ink, in a line of cols columns where it starts at
// column from, counted from 0.
func (i Ink) Paint(text string, style Style, from, cols int, phase float64) Row {
	var out Row
	for text = Clean(text); text != ""; {
		char, w := next(text)
		text = text[len(char):]
		style.Colour = i.at(from, cols, phase)
		from += w
		if last := len(out) - 1; last >= 0 && out[last].Style == style {
			out[last].text += char
		} else {
			out = append(out, Span{text: char, Style: style})
		}
	}
	return out
}

// Gauge is n cells, a fraction of them on.
func (i Ink) Gauge(fraction float64, n int, on, off string) Row {
	lit := min(max(int(math.Floor(fraction*float64(n)+0.5)), 0), n)
	out := i.Paint(strings.Repeat(on, lit), Style{}, 0, n, 0)
	if lit < n {
		out = append(out, Text(strings.Repeat(off, n-lit), Style{Dim: true}))
	}
	return out
}

// Theme is how an agent's boxes look.
type Theme struct {
	Accent, Agent, Clock Colour
	Ink                  Ink // the accent with the agent's gradient
}

func ThemeOf(kind agent.Kind) Theme {
	t := kind.Theme()
	ink := Ink{Colour: Colour(t.Accent)}
	for _, hex := range t.Gradient {
		ink.Gradient = append(ink.Gradient, rgb(hex))
	}
	return Theme{Accent: Colour(t.Accent), Agent: Colour(t.Agent), Clock: Colour(t.Clock), Ink: ink}
}

func rgb(hex string) [3]float64 {
	n, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return [3]float64{float64(n >> 16 & 255), float64(n >> 8 & 255), float64(n & 255)}
}
