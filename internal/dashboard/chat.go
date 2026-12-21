package dashboard

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Chat is the CHAT box of the selected space, which the pane keeps.
type Chat struct {
	// Address is the space's Chat, or empty while the conversation doesn't know its tab.
	Address string
	Error   string // why talk_chat failed
	Scroll  int    // rows back from the newest; Details keeps it in range
	Page    int    // rows of posts that the box shows, which Details sets for Page Up and Down
	Focus   bool   // the keys scroll it
	talk    session.Talk
}

// SetTalk takes what talk_chat gave, which the daemon makes as for Session's CHAT.
func (c *Chat) SetTalk(talk session.Talk) { c.talk = talk }

// Details is the selected space's CHAT over LAST ACTIVITY, height rows in all.
func Details(c *Chat, s Snapshot, cols, height int, now time.Time) []ui.Row {
	below := max(3, min(7, height/3))
	rows := append(c.box(cols, height-below-1, now.Location()), nil)
	return append(rows, activityBox(s, cols, below, now)...)
}

// box shows the rows that end Scroll rows above the newest.
func (c *Chat) box(cols, height int, zone *time.Location) []ui.Row {
	n, body := ui.BoxInner(cols, height)
	lines := c.rows(n, zone)
	c.Page = body
	c.Scroll = max(0, min(c.Scroll, len(lines)-body))
	last := len(lines) - c.Scroll
	shown := lines[max(0, last-body):last]

	box := ui.Box{Title: "CHAT", Ink: ui.Ink{Colour: ui.Grey}, Focus: c.Focus}
	switch {
	case c.Scroll > 0:
		box.Right = cardText(fmt.Sprintf("↓ %d more", c.Scroll), cardDim)
	case c.talk.Earlier > 0:
		box.Right = cardText(fmt.Sprintf("+%d earlier", c.talk.Earlier), cardDim)
	}
	return box.Rows(cols, func(int) []ui.Row {
		return append(slices.Clone(shown), make([]ui.Row, body-len(shown))...)
	})
}

// chatIndent puts a text deeper than any line that says who wrote it, so that
// nothing in it can pass for such a line.
const chatIndent = "    "

func (c *Chat) rows(n int, zone *time.Location) []ui.Row {
	if c.Address == "" {
		return []ui.Row{cardText("No chat: RaptorPack doesn't know this tab yet.", cardDim)}
	}
	var out []ui.Row
	if c.Error != "" {
		red, lead := ui.Style{Colour: ui.Red}, "✗ "
		for _, r := range ui.Wrap(transcript.Mask(ui.Clean(c.Error)), n-2, red) {
			out = append(out, slices.Concat(cardText(lead, red), r))
			lead = "  "
		}
	} else if len(c.talk.Chat) == 0 {
		return []ui.Row{cardText("No posts yet.", cardDim)}
	}
	for i, l := range c.talk.Chat {
		if i > 0 && !l.Reply {
			out = append(out, nil)
		}
		out = append(out, chatHead(l, zone, n))
		if l.Text == "" {
			continue
		}
		for _, r := range ui.Wrap(l.Text, n-len(chatIndent), ui.Style{}) {
			out = append(out, slices.Concat(cardText(chatIndent, ui.Style{}), r))
		}
	}
	return out
}

// chatHead says who wrote a line and when, and a request's state on the right.
func chatHead(l session.ChatLine, zone *time.Location, n int) ui.Row {
	at := time.Unix(l.At, 0).In(zone).Format("15:04")
	from := cardText(session.ChatName(l.From), speakerStyle(l.From))
	var left ui.Row
	if l.Reply {
		left = slices.Concat(cardText("  ↳ "+at+" ", cardDim), from)
	} else {
		left = slices.Concat(cardText(at+" ", cardDim), from, cardText(" → "+cmp.Or(l.To, "all"), cardDim))
	}
	var right ui.Row
	room := n
	if l.State != "" {
		right = cardText(string(l.State), session.StateStyle(l.State))
		if n-right.Width() >= spreadMin {
			room = n - right.Width() - 2
		}
	}
	return cardSpread(session.CutName(left, room), right, n)
}

// speakerStyle is bold in the colour of the agent that the name starts with,
// such as codex-1 or backend/codex-1. The user and unknown callers have none.
func speakerStyle(from string) ui.Style {
	name, _, _ := strings.Cut(from, " for ") // a tab's label can have a space
	name = name[strings.LastIndex(name, "/")+1:]
	kind := agent.Kind(strings.TrimRight(name, "-0123456789"))
	if kind.Name() == string(kind) {
		return ui.Style{Bold: true}
	}
	return ui.Style{Bold: true, Colour: ui.ThemeOf(kind).Accent}
}
