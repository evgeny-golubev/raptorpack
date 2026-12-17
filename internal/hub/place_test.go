package hub

import (
	"maps"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

func TestDock(t *testing.T) {
	for _, c := range []struct {
		side      string
		share     int
		want      Dock
		direction string
		place     string // of the run's pane
		ratio     float64
	}{
		{"", 0, Dock{"right", 40}, "horizontal", "after", 0.6},
		{"right", 99, Dock{"right", 99}, "horizontal", "after", 0.01},
		{"left", 30, Dock{"left", 30}, "horizontal", "before", 0.3},
		{"top", 1, Dock{"top", 1}, "vertical", "before", 0.01},
		{"bottom", 30, Dock{"bottom", 30}, "vertical", "after", 0.7},
	} {
		d, err := NewDock(c.side, c.share)
		if err != nil || d != c.want {
			t.Errorf("%q and %d give %+v, %v", c.side, c.share, d, err)
		}
		move := map[string]any{
			"session_id": "s", "block_id": "b", "anchor_block_id": "a", "direction": c.direction, "side": c.place, "ratio": c.ratio,
		}
		if got := d.Move("s", "b", "a"); !maps.Equal(got, move) {
			t.Errorf("%+v moves with %v, want %v", d, got, move)
		}
		resize := map[string]any{
			"session_id": "s", "direction": c.direction, "before_block_id": "a", "after_block_id": "b", "ratio": c.ratio,
		}
		if c.place == "before" {
			resize["before_block_id"], resize["after_block_id"] = "b", "a"
		}
		if got := d.Resize("s", "b", "a"); !maps.Equal(got, resize) {
			t.Errorf("%+v is resized with %v, want %v", d, got, resize)
		}
	}
	for _, wrong := range []Dock{{"middle", 40}, {"Right", 40}, {"left", 100}, {"left", -1}} {
		if d, err := NewDock(wrong.Side, wrong.Share); err == nil {
			t.Errorf("%+v gives %+v", wrong, d)
		}
	}
}

func TestAnchor(t *testing.T) {
	layer := func(kind string, blocks ...string) rex.Layer {
		l := rex.Layer{Kind: kind}
		for _, b := range blocks {
			l.Blocks = append(l.Blocks, rex.Block{BlockID: b})
		}
		return l
	}
	float := layer(rex.LayerFloating, "f")
	for _, c := range []struct {
		name, opener, want string
		layers             []rex.Layer
	}{
		{"the opener", "b", "b", []rex.Layer{layer(rex.LayerTiled, "a", "b"), float}},
		{"one that is gone", "x", "a", []rex.Layer{layer(rex.LayerTiled, "a", "b"), float}},
		{"one in a float", "f", "a", []rex.Layer{layer(rex.LayerTiled, "a", "b"), float}},
		{"only floats", "f", "", []rex.Layer{layer(rex.LayerTiled), float}},
	} {
		if got := Anchor(rex.Window{Layers: c.layers}, c.opener); got != c.want {
			t.Errorf("%s: beside %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSetDock(t *testing.T) {
	d := newRunsTrial(t)
	d.add("pi-1", Partner, nil)
	for _, want := range []Dock{{"left", 30}, {"top", 99}, {}} {
		d.must(d.SetDock(d.ctx, "pi-1", want))
		if got := d.get("pi-1"); (Dock{got.DockSide, got.DockShare}) != want {
			t.Errorf("saved %+v, want %+v", got, want)
		}
	}
}
