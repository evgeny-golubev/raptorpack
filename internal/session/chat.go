package session

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Click IDs in CHAT.
const (
	PostPrefix      = "post:"      // with the number of a post
	DashboardPrefix = "dashboard:" // alone: opens the Dashboard for this tab
)

// Talk is what the tab shows of its agents' conversation.
type Talk struct {
	Error   string     `json:"error,omitempty"`   // why it can't be read
	Chat    []ChatLine `json:"chat,omitempty"`    // the newest last
	Earlier int        `json:"earlier,omitempty"` // lines that are left out of Chat
	Held    []Held     `json:"held,omitempty"`    // what waits for the user
}

// ChatLine is a post, or a request that has no answer yet and shows only its state.
type ChatLine struct {
	Post  int64                `json:"post"` // for a request the one that asks
	Reply bool                 `json:"reply,omitempty"`
	From  string               `json:"from"`
	To    string               `json:"to,omitempty"`    // the agents asked
	Asked int                  `json:"asked,omitempty"` // how many
	State threads.RequestState `json:"state,omitempty"`
	At    int64                `json:"at"`
	Text  string               `json:"text,omitempty"`
}

// Held is a request that its agent left to the user.
type Held struct {
	Request int64  `json:"request"`
	Name    string `json:"name"` // the agent's
	From    string `json:"from"` // the asker
	Why     string `json:"why"`
}

// away takes the place of an open request's state while its agent isn't running.
const away threads.RequestState = "away"

// SetChat takes a tab's threads with all their posts, the one with the newest post first.
func (t *Talk) SetChat(found []threads.Thread) {
	t.Chat = nil
	for _, thread := range slices.Backward(found) {
		t.Chat = append(t.Chat, chatLines(thread)...)
	}
	t.Earlier = max(0, len(t.Chat)-maxChat)
	t.Chat = limited(lastN(t.Chat, maxChat), func(l *ChatLine) { l.Text = oneLine(l.Text, maxText) })
}

// chatLines puts under each question what was said about its requests, one agent after
// the other.
func chatLines(thread threads.Thread) []ChatLine {
	var lines []ChatLine
	for i, p := range thread.Posts {
		if p.Request != 0 {
			continue // under its question
		}
		line := ChatLine{Post: p.ID, Reply: i > 0 && p.Kind != threads.KindAsk, From: speaker(p.From), At: p.At, Text: p.Text}
		var asked []string
		for _, r := range p.Requests {
			asked = append(asked, ChatName(r.Name))
		}
		line.To, line.Asked = strings.Join(asked, ", "), len(asked)
		lines = append(lines, line)
		for _, r := range p.Requests {
			lines = append(lines, requestLines(r, thread.Posts, len(asked) > 1)...)
		}
	}
	return lines
}

// requestLines leaves out raptorpack's notes, which only say the request's state in words.
func requestLines(r threads.Request, posts []threads.Post, several bool) []ChatLine {
	var lines []ChatLine
	for _, p := range posts {
		if p.Request != r.ID || p.Kind == threads.KindNote {
			continue
		}
		line := ChatLine{Post: p.ID, Reply: true, From: speaker(p.From), At: p.At, Text: p.Text}
		if several && line.From != r.Name {
			line.From += " for " + r.Name
		}
		if p.Kind == threads.KindHold && r.State == threads.Held {
			line.State = r.State
		}
		lines = append(lines, line)
	}
	if r.State == threads.Answered || r.State == threads.Held {
		return lines
	}
	state := r.State
	if state.Open() && r.Closed {
		state = away
	}
	return append(lines, ChatLine{Post: r.Post, Reply: true, From: r.Name, State: state, At: r.Changed})
}

// NewHeld takes a held request and the posts about it.
func NewHeld(r threads.Request, posts []threads.Post) Held {
	held := Held{Request: r.ID, Name: r.Name, From: speaker(r.From)}
	for _, p := range posts {
		if p.Request == r.ID && p.Kind == threads.KindHold {
			held.Why = oneLine(p.Text, maxQuestion)
		}
	}
	return held
}

// nameMax is the most columns of a name: one of another tab starts with the tab's
// label, which can be long or blank. A cut one ends in "…", so that only the user's is "you".
const nameMax = 24

// ChatName is how CHAT shows who wrote a line: on one line, and cut to nameMax columns.
func ChatName(from string) string {
	name := strings.Join(strings.Fields(ui.Clean(from)), " ")
	if ui.Width(name) > nameMax {
		return ui.Clip(name, nameMax-1) + "…"
	}
	return name
}

func speaker(s threads.Speaker) string {
	if s.Author == threads.User {
		return "you"
	}
	return cmp.Or(s.Name, string(s.Author))
}

// oneLine is the start of a text on one line, without credentials. The first cut only
// saves time, and is far enough behind n to leave no half of a credential before it.
func oneLine(text string, n int) string {
	text = strings.Join(strings.Fields(ui.Clean(cut(text, 10*n))), " ")
	return cut(transcript.Mask(text), n)
}

// chatBox has the latest lines that fit.
func chatBox(s *Snapshot, v view) []ui.Row {
	if s.Talk.Error == "" && len(s.Talk.Chat) == 0 {
		return nil
	}
	fit := max(3, min(v.Rows/4, 8))
	lines := lastN(s.Talk.Chat, fit)
	before := len(s.Talk.Chat) - len(lines)
	// When a question goes on below, it takes the place of the first reply.
	if len(lines) > 1 && lines[0].Reply && lines[1].Reply {
		for _, l := range slices.Backward(s.Talk.Chat[:before]) {
			if !l.Reply {
				lines = slices.Concat([]ChatLine{l}, lines[1:])
				break
			}
		}
	}

	box := v.box("Chat", "CHAT", ui.Ink{Colour: ui.Teal})
	var earlier ui.Row
	if n := s.Talk.Earlier + before; n > 0 {
		earlier = dim(fmt.Sprintf("+%d earlier", n))
	}
	box.Right = dots(earlier, coloured("Dashboard", ui.Teal).WithID(DashboardPrefix))
	return box.Rows(v.cols, func(n int) []ui.Row {
		var out []ui.Row
		if s.Talk.Error != "" {
			out = wrap(s.Talk.Error, n, coloured("✗ ", ui.Red), plain("  "), ui.Style{}, 2)
		}
		for _, l := range lines {
			out = append(out, chatRow(l, v.now.Location(), n).WithID(PostPrefix+fmt.Sprint(l.Post)))
		}
		return out
	})
}

const chatText = 12 // columns that a question needs beside the names

func chatRow(l ChatLine, zone *time.Location, n int) ui.Row {
	at := dim(time.Unix(l.At, 0).In(zone).Format("15:04"))
	if l.State != "" {
		at = slices.Concat(styled(string(l.State), StateStyle(l.State)), plain(" "), at)
	}
	room := n - at.Width() - 1

	from := bold(ChatName(l.From))
	var row ui.Row
	switch {
	case l.Reply:
		row = slices.Concat(dim("  ↳ "), from)
	case l.Asked == 0:
		row = slices.Concat(coloured("● ", ui.Grey), from, dim(" → all"))
	default:
		row = slices.Concat(coloured("● ", ui.Gold), from, dim(" → "))
		to := dim(l.To)
		if l.Asked > 1 && room-row.Width()-to.Width() < chatText {
			to = dim(fmt.Sprintf("%d agents", l.Asked))
		}
		row = slices.Concat(row, to)
	}
	if left := room - row.Width(); l.Text != "" && left > 4 {
		row = slices.Concat(row, plain("  "), plain(l.Text).Clip(left-2))
	}
	return slices.Concat(CutName(row, room).Pad(room), plain(" "), at)
}

// CutName clips a row with a name to room columns, and then ends it in "…", so
// that a cut name, such as "you" and blanks, can't pass for the user's.
func CutName(row ui.Row, room int) ui.Row {
	if row.Width() > room {
		return slices.Concat(row.Clip(room-1), dim("…"))
	}
	return row
}

// StateStyle colours a request's state in CHAT.
func StateStyle(state threads.RequestState) ui.Style {
	switch state {
	case threads.Held, away:
		return ui.Style{Colour: ui.Yellow}
	case threads.Failed, threads.Expired:
		return ui.Style{Colour: ui.Red}
	}
	return ui.Style{Dim: true}
}
