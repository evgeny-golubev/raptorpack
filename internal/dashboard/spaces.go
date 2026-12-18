package dashboard

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// SpacePrefix starts the click ID of a tab in the list, before its Space's ID.
const SpacePrefix = "space:"

// ListWidth is the width of the list of tabs in a Dashboard cols wide.
func ListWidth(cols int) int { return min(30, max(20, cols/5)) }

// SpaceLines are the list of tabs, w columns wide: each session's name, then its
// tabs with the dot of their most urgent agent and how many agents they have.
// selected is an index in spaces, or -1. When height isn't 0 and the list is
// taller, it keeps its heading and shows the part around the selected tab.
func SpaceLines(spaces []Space, w, selected, height int) []ui.Row {
	out := []ui.Row{slices.Concat(cardText("TABS", cardBold), cardText(fmt.Sprintf(" · %d", len(spaces)), cardDim)).Clip(w)}
	at := 0
	for k, s := range spaces {
		if k == 0 || s.SessionID != spaces[k-1].SessionID {
			out = append(out, nil)
			if session := cleanText(s.Session); session != "" {
				out = append(out, cardText(session, cardDim).Clip(w))
			}
		}
		mark, style := cardText("  ", ui.Style{}), ui.Style{}
		if k == selected {
			mark, style, at = cardText("› ", cardBold), cardBold, len(out)
		}
		look := looks[shownState(s.State)]
		left := slices.Concat(mark, cardText(look.dot+" ", ui.Style{Colour: look.colour}), cardText(cmp.Or(cleanText(s.Tab), "tab"), style))
		count := cardText(fmt.Sprint(len(s.Agents)), cardDim)
		out = append(out, cardSpread(left, count, w).WithID(SpacePrefix+s.ID))
	}
	if height <= 0 || len(out) <= height {
		return out
	}
	body := max(1, height-1)
	from := max(1, min(at-body/2, len(out)-body))
	return slices.Concat(out[:1], out[from:from+body])
}
