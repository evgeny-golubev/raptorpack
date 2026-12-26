package session

import (
	"cmp"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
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
	Full  string               `json:"full,omitempty"` // more of a cut Text, not in a Snapshot's JSON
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
	all := t.Chat
	t.Earlier = max(0, len(all)-maxChat)
	t.Chat = lastN(all, maxChat)
	// When the kept lines start with two replies, the nearest question before them takes
	// the first one's place, so that a cut thread still shows what was asked.
	if len(t.Chat) > 1 && t.Chat[0].Reply && t.Chat[1].Reply {
		for i := t.Earlier - 1; i >= 0; i-- {
			if !all[i].Reply {
				t.Chat[0] = all[i]
				break
			}
		}
	}
	t.Chat = limited(t.Chat, func(l *ChatLine) {
		text := l.Text
		l.From, l.Text = ChatName(l.From), oneLine(text, maxText)
		if l.Text != oneLine(text, maxFull) {
			l.Full = fullText(text)
		}
	})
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
	switch s.Author {
	case threads.User:
		return "you"
	case threads.Routine:
		return "routine's agent"
	}
	return cmp.Or(s.Name, string(s.Author))
}

// maxFull is the most characters of a line's Full.
const maxFull = 4000

// fullText is a text with its line breaks, without credentials, as oneLine cuts it.
func fullText(text string) string {
	start := transcript.Start(text, 10*maxFull)
	lines := strings.Split(start, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(ui.Clean(line), " ")
	}
	text = transcript.Mask(strings.Join(lines, "\n")) + goesOn(text[len(start):])
	if runes := []rune(text); len(runes) > maxFull {
		return string(runes[:maxFull-1]) + "…"
	}
	return text
}

// oneLine is the start of a text on one line, without credentials.
func oneLine(text string, n int) string {
	start := transcript.Start(text, 10*n)
	line := strings.Join(strings.Fields(ui.Clean(start)), " ")
	return cut(transcript.Mask(line)+goesOn(text[len(start):]), n)
}

func goesOn(rest string) string {
	if strings.TrimSpace(rest) == "" {
		return ""
	}
	return "…"
}
