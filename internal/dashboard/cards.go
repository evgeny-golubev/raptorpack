package dashboard

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// AgentPrefix starts the click ID of every row of a card, before the agent's
// block ID.
const AgentPrefix = "agent:"

// CardMin is the narrowest card in the grid.
const CardMin = 52

// Options are what the cards need beside the agents.
type Options struct {
	All      bool   // all sessions are shown, so a card names its session too
	Selected string // the block ID of the selected agent, or ""
	Now      time.Time
}

const orange ui.Colour = "209"

// spreadMin is the fewest columns that cardSpread leaves the left of a row
// beside the right.
const spreadMin = 8

type stateLook struct {
	colour ui.Colour
	dot    string
}

var looks = map[string]stateLook{
	rex.PaneBlocked: {ui.Red, "●"},
	rex.PaneError:   {orange, "✕"},
	rex.PaneWorking: {ui.Blue, "●"},
	rex.PaneDone:    {ui.Green, "✓"},
	rex.PaneIdle:    {ui.Grey, "○"},
}

var (
	cardDim  = ui.Style{Dim: true}
	cardBold = ui.Style{Bold: true}
)

// shownState is the state as the Dashboard shows it: one that it doesn't know is
// idle.
func shownState(state string) string { return States[rank(state)] }

// Colour is the state's colour, as on the cards.
func Colour(state string) ui.Colour { return looks[shownState(state)].colour }

func cardText(s string, style ui.Style) ui.Row { return ui.Row{ui.Text(s, style)} }

// cleanText is a raw text on one line, without escapes and extra spaces.
func cleanText(s string) string { return strings.Join(strings.Fields(ui.Clean(s)), " ") }

// maskedText is cleanText without credentials.
func maskedText(s string) string { return transcript.Mask(cleanText(s)) }

// cardSpread puts left and right at the two ends of a row of n columns. The
// left one gives way, so that a row stays one row.
func cardSpread(left, right ui.Row, n int) ui.Row {
	room := n - right.Width()
	if len(right) == 0 || room < spreadMin {
		return left.Clip(n)
	}
	return slices.Concat(left.Pad(room-2), cardText("  ", ui.Style{}), right)
}

// Card is an agent's box, w columns wide: Session's main box in the agent's
// colours, with what it does, its model, effort, context, folder and place.
func Card(a Agent, w int, o Options) []ui.Row {
	theme := ui.ThemeOf(a.Agent)
	state := shownState(a.State)
	box := ui.Box{
		Title: cardTitle(a), Ink: theme.Ink, Right: cardBadge(a, state, theme, o.Now.Unix()),
		Focus: a.BlockID != "" && a.BlockID == o.Selected,
	}
	rows := box.Rows(w, func(n int) []ui.Row {
		return []ui.Row{cardDoing(a, state), cardModel(a, theme, n), cardPlace(a, theme, o.All, n)}
	})
	for i := range rows {
		rows[i] = rows[i].Pad(w).WithID(AgentPrefix + a.BlockID)
	}
	return rows
}

// cardTitle is the agent's name in the conversation, and its session's title or
// else its Hub run's task.
func cardTitle(a Agent) string {
	name := cmp.Or(cleanText(a.Name), a.Agent.Name())
	if a.Hub {
		name += " ⇄"
	}
	if about := cmp.Or(cleanText(a.Title), maskedText(a.Task)); about != "" {
		return name + " · " + about
	}
	return name
}

// cardBadge is the state, in the agent's accent while it works, and how long ago
// it reported.
func cardBadge(a Agent, state string, theme ui.Theme, now int64) ui.Row {
	look := looks[state]
	colour := look.colour
	if state == rex.PaneWorking {
		colour = theme.Accent
	}
	badge := cardText(look.dot+" "+Label(state), ui.Style{Colour: colour})
	if a.Updated > 0 {
		if age := reportAge(now - a.Updated); age != "" {
			badge = slices.Concat(badge, cardText(" · "+age, cardDim))
		}
	}
	return badge
}

func reportAge(seconds int64) string {
	switch {
	case seconds < 0:
		return ""
	case seconds < 60:
		return "now"
	case seconds < 3600:
		return fmt.Sprintf("%dm", seconds/60)
	case seconds < 86400:
		return fmt.Sprintf("%dh", seconds/3600)
	}
	return fmt.Sprintf("%dd", seconds/86400)
}

// cardDoing is what the agent reports, or what its state says without that.
func cardDoing(a Agent, state string) ui.Row {
	msg := maskedText(a.Msg)
	switch {
	case state == rex.PaneBlocked || state == rex.PaneError:
		return cardText(cmp.Or(msg, Label(state)), ui.Style{Colour: looks[state].colour})
	case msg != "":
		return cardText(msg, ui.Style{})
	case state == rex.PaneWorking:
		return cardText("Working", cardDim)
	}
	return cardText("Waiting for a prompt", cardDim)
}

// cardModel is the model and effort, and the context in use.
func cardModel(a Agent, theme ui.Theme, n int) ui.Row {
	left := cardText(cmp.Or(cleanText(a.Model), a.Agent.Name()), ui.Style{Colour: theme.Agent})
	if level := ui.Efforts[a.Effort]; level > 0 {
		left = slices.Concat(left, cardText("  ", ui.Style{}), theme.Ink.Gauge(float64(level)/5, 5, "▮", "▯"),
			cardText(" "+a.Effort, cardBold))
	}
	used := cardText("-", cardDim)
	if a.Used != nil {
		u := *a.Used
		used = slices.Concat(ui.Ink{Colour: ui.LevelColour(u)}.Gauge(u/100, 8, "▰", "▱"),
			cardText(fmt.Sprintf(" %.0f%%", math.Floor(u+0.5)), cardBold))
	}
	return cardSpread(left, slices.Concat(cardText("ctx ", cardDim), used), n)
}

// cardPlace is the folder, and the tab with its session when all are shown.
func cardPlace(a Agent, theme ui.Theme, all bool, n int) ui.Row {
	var folder ui.Row
	if path := cleanText(a.Folder); path != "" {
		folder = slices.Concat(cardText("⌂ ", ui.Style{Colour: theme.Clock}), cardText(transcript.ShortPath(path, ""), ui.Style{}))
	}
	place := cleanText(a.Tab)
	if session := cleanText(a.Session); all && session != "" {
		place = strings.TrimSuffix(session+" › "+place, " › ")
	}
	var right ui.Row
	if place != "" {
		right = cardText(place, cardDim)
	}
	return cardSpread(folder, right, n)
}

// Columns is how many columns of cards fit in cols: one for each state shown, at
// least three, and no more than fit.
func Columns(cols, states int) int {
	fit := max(1, (cols+1)/(CardMin+1))
	return min(fit, max(3, states))
}

// Lines are the cards of the agents at items, which come in the order of Sort,
// under a heading for each state, the states side by side as far as they fit in
// cols. Without items they say that there are no agents.
func Lines(agents []Agent, items []int, cols int, o Options) []ui.Row {
	if len(items) == 0 {
		text := "No coding agents are running in this session. Press a for all sessions."
		if o.All {
			text = "No coding agents are running in Rex."
		}
		return ui.Wrap(text, cols, cardDim)
	}
	type group struct {
		state string
		items []int
	}
	var groups []group
	for _, i := range items {
		state := shownState(agents[i].State)
		if last := len(groups) - 1; last < 0 || groups[last].state != state {
			groups = append(groups, group{state: state})
		}
		groups[len(groups)-1].items = append(groups[len(groups)-1].items, i)
	}
	fit := Columns(cols, len(groups))
	per := min(len(groups), fit)
	w := cols
	if fit > 1 {
		w = (cols - (fit - 1)) / fit
	}
	var out []ui.Row
	for start := 0; start < len(groups); start += per {
		if len(out) > 0 {
			out = append(out, nil)
		}
		var columns [][]ui.Row
		for _, g := range groups[start:min(len(groups), start+per)] {
			heading := slices.Concat(
				cardText(strings.ToUpper(Label(g.state)), ui.Style{Colour: looks[g.state].colour, Bold: true}),
				cardText(fmt.Sprintf(" · %d", len(g.items)), cardDim))
			column := []ui.Row{heading}
			for _, i := range g.items {
				column = append(column, Card(agents[i], w, o)...)
			}
			columns = append(columns, column)
		}
		out = append(out, SideBySide(columns, slices.Repeat([]int{w}, len(columns)))...)
	}
	return out
}

// SideBySide puts columns of rows one space apart, each as wide as widths says.
func SideBySide(columns [][]ui.Row, widths []int) []ui.Row {
	height := 0
	for _, column := range columns {
		height = max(height, len(column))
	}
	out := make([]ui.Row, height)
	for j := range out {
		for k, column := range columns {
			var cell ui.Row
			if j < len(column) {
				cell = column[j]
			}
			if k > 0 {
				out[j] = append(out[j], cardText(" ", ui.Style{})...)
			}
			if k < len(columns)-1 {
				cell = cell.Pad(widths[k])
			} else {
				cell = cell.Clip(widths[k])
			}
			out[j] = append(out[j], cell...)
		}
	}
	return out
}
