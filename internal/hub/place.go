package hub

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

// Dock is where a run's pane goes in a split: a side of another pane, and its share of
// that pane's room in percent. The zero value is a float.
type Dock struct {
	Side  string
	Share int
}

var dockSides = map[string]struct {
	direction string
	before    bool // the run's pane comes first
}{
	"right":  {rex.SplitHorizontal, false},
	"left":   {rex.SplitHorizontal, true},
	"bottom": {rex.SplitVertical, false},
	"top":    {rex.SplitVertical, true},
}

// NewDock takes an empty side for the right one, and a share of 0 for 40.
func NewDock(side string, share int) (Dock, error) {
	d := Dock{cmp.Or(side, "right"), cmp.Or(share, 40)}
	if _, known := dockSides[d.Side]; !known {
		return Dock{}, errors.New("the side must be right, left, top or bottom")
	}
	if d.Share < 1 || d.Share > 99 {
		return Dock{}, errors.New("the share must be between 1 and 99 percent")
	}
	return d, nil
}

// Move is what session.move_block takes to put a run's pane beside the anchor.
func (d Dock) Move(session, block, anchor string) map[string]any {
	side := "after"
	if dockSides[d.Side].before {
		side = "before"
	}
	return map[string]any{
		"session_id": session, "block_id": block, "anchor_block_id": anchor,
		"direction": dockSides[d.Side].direction, "side": side, "ratio": d.ratio(),
	}
}

// Resize is what session.resize_pane takes to give the pane its share again.
func (d Dock) Resize(session, block, anchor string) map[string]any {
	first, second := anchor, block
	if dockSides[d.Side].before {
		first, second = block, anchor
	}
	return map[string]any{
		"session_id": session, "direction": dockSides[d.Side].direction,
		"before_block_id": first, "after_block_id": second, "ratio": d.ratio(),
	}
}

// ratio is the first pane's share, as Rex counts it.
func (d Dock) ratio() float64 {
	if dockSides[d.Side].before {
		return float64(d.Share) / 100
	}
	return float64(100-d.Share) / 100
}

// Anchor is the pane to dock beside: the opener's, else the tab's first one. An opener in
// a float doesn't count, or the run would go into that float. Without any it's empty.
func Anchor(tab rex.Window, opener string) string {
	first := ""
	for _, layer := range tab.Layers {
		if layer.Kind != rex.LayerTiled || len(layer.Blocks) == 0 {
			continue
		}
		if slices.ContainsFunc(layer.Blocks, func(b rex.Block) bool { return b.BlockID == opener }) {
			return opener
		}
		first = cmp.Or(first, layer.Blocks[0].BlockID)
	}
	return first
}

// SetDock saves where a run is docked, or with the zero Dock that it floats.
func (r *Runs) SetDock(ctx context.Context, id string, d Dock) error {
	return r.change(ctx, `UPDATE hub_runs SET dock_side = nullif(?, ''), dock_share = nullif(?, 0) WHERE id = ?`, d.Side, d.Share, id)
}
