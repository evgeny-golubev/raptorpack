package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// Chat is the CHAT box of the selected space, which the pane keeps.
type Chat struct {
	// Address is the space's Chat, for talk_read, or empty while the conversation
	// doesn't know its tab.
	Address string
	Error   string // why talk_read failed
	Scroll  int    // rows back from the newest; Details keeps it in range
	Page    int    // rows of posts that the box shows, which Details sets for Page Up and Down
	Focus   bool   // the keys scroll it
	talk    session.Talk
}

// SetThreads takes the threads that talk_read gave for Address, the newest first.
// Session's CHAT makes the lines, so both show requests and clean texts alike.
func (c *Chat) SetThreads(found []wire.TalkThread) {
	all := make([]threads.Thread, len(found))
	for i, t := range found {
		all[i] = threadOf(t)
	}
	c.talk.SetChat(all)
}

func threadOf(t wire.TalkThread) threads.Thread {
	thread := threads.Thread{ID: t.ID}
	for _, p := range t.Posts {
		post := threads.Post{
			ID: p.ID, Thread: t.ID, From: speakerOf(p.From), Kind: threads.PostKind(p.Kind),
			Request: p.Request, Text: p.Text, At: p.At,
		}
		for _, r := range p.Requests {
			post.Requests = append(post.Requests, threads.Request{
				ID: r.ID, Thread: r.Thread, Post: p.ID, From: speakerOf(r.From), Name: r.To,
				State: threads.RequestState(r.State), Changed: r.Changed, Expires: r.Expires, Closed: r.Closed,
			})
		}
		thread.Posts = append(thread.Posts, post)
	}
	return thread
}

func speakerOf(s wire.TalkSpeaker) threads.Speaker {
	return threads.Speaker{Author: threads.Author(s.Author), Name: s.Name}
}

// Details is the selected space's CHAT over LAST ACTIVITY, height rows in all.
func Details(c *Chat, s Snapshot, cols, height int, now time.Time) []ui.Row {
	below := max(3, min(7, height/3))
	rows := append(c.box(cols, height-below-1, now.Location()), nil)
	return append(rows, activityBox(s, cols, below, now)...)
}

// box shows the rows that end Scroll rows above the newest.
func (c *Chat) box(cols, height int, zone *time.Location) []ui.Row {
	n, body := cols, max(1, height-1)
	if cols >= ui.BoxMin {
		n, body = cols-4, max(1, height-2)
	}
	lines := c.rows(n, zone)
	c.Page = body
	c.Scroll = max(0, min(c.Scroll, len(lines)-body))
	last := len(lines) - c.Scroll
	shown := lines[max(0, last-body):last]

	box := ui.Box{Title: "CHAT", Ink: ui.Ink{Colour: ui.Grey}, Focus: c.Focus}
	switch {
	case c.Scroll > 0:
		box.Right = detailText(fmt.Sprintf("↓ %d more", c.Scroll), detailDim)
	case c.talk.Earlier > 0:
		box.Right = detailText(fmt.Sprintf("+%d earlier", c.talk.Earlier), detailDim)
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
		return []ui.Row{detailText("No chat: raptorpack doesn't know this tab yet.", detailDim)}
	}
	var out []ui.Row
	if c.Error != "" {
		red, lead := ui.Style{Colour: ui.Red}, "✗ "
		for _, r := range ui.Wrap(transcript.Mask(ui.Clean(c.Error)), n-2, red) {
			out = append(out, slices.Concat(detailText(lead, red), r))
			lead = "  "
		}
	} else if len(c.talk.Chat) == 0 {
		return []ui.Row{detailText("No posts yet.", detailDim)}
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
			out = append(out, slices.Concat(detailText(chatIndent, ui.Style{}), r))
		}
	}
	return out
}

// nameMax is the most columns of a name: one of another tab starts with the tab's
// label, which can be long. A cut one ends in "…", so that only the user's is "you".
const nameMax = 24

// chatHead says who wrote a line and when, and a request's state on the right.
func chatHead(l session.ChatLine, zone *time.Location, n int) ui.Row {
	at := time.Unix(l.At, 0).In(zone).Format("15:04")
	name := oneLineText(l.From)
	if ui.Width(name) > nameMax {
		name = ui.Clip(name, nameMax-1) + "…"
	}
	from := detailText(name, speakerStyle(l.From))
	var left ui.Row
	if l.Reply {
		left = slices.Concat(detailText("  ↳ "+at+" ", detailDim), from)
	} else {
		to := l.To
		if to == "" {
			to = "all"
		}
		left = slices.Concat(detailText(at+" ", detailDim), from, detailText(" → "+to, detailDim))
	}
	var right ui.Row
	if l.State != "" {
		right = detailText(string(l.State), chatStateStyle(l.State))
	}
	return detailSpread(left, right, n)
}

// speakerStyle is bold in the colour of the agent that the name starts with,
// such as codex-1 or backend/codex-1. The user and unknown callers have none.
func speakerStyle(from string) ui.Style {
	name, _, _ := strings.Cut(from, " ")
	name = name[strings.LastIndex(name, "/")+1:]
	kind := agent.Kind(strings.TrimRight(name, "-0123456789"))
	if kind.Name() == string(kind) {
		return ui.Style{Bold: true}
	}
	return ui.Style{Bold: true, Colour: ui.ThemeOf(kind).Accent}
}

// chatStateStyle colours a request's state as Session's CHAT does. "away" is the
// state that CHAT shows while the agent asked isn't running.
func chatStateStyle(state threads.RequestState) ui.Style {
	switch state {
	case threads.Held, "away":
		return ui.Style{Colour: ui.Yellow}
	case threads.Failed, threads.Expired:
		return ui.Style{Colour: ui.Red}
	}
	return detailDim
}

var detailDim = ui.Style{Dim: true}

func detailText(s string, style ui.Style) ui.Row { return ui.Row{ui.Text(s, style)} }

// detailSpread puts left and right at the two ends of a row of n columns. The
// left one gives way.
func detailSpread(left, right ui.Row, n int) ui.Row {
	room := n - right.Width()
	if len(right) == 0 || room < 8 {
		return left.Clip(n)
	}
	return slices.Concat(left.Pad(room-2), detailText("  ", ui.Style{}), right)
}
