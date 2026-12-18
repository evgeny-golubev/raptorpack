package session

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

var (
	chatUser    = threads.Speaker{Author: threads.User}
	chatUnknown = threads.Speaker{Author: threads.Unknown}
)

func chatAgent(name string) threads.Speaker {
	return threads.Speaker{Author: threads.Agent, Name: name}
}

// chatAsk has requests numbered from 10 times the post's number.
func chatAsk(id int64, from threads.Speaker, text string, requests ...threads.Request) threads.Post {
	for i := range requests {
		r := &requests[i]
		r.ID, r.Post, r.From, r.Changed = 10*id+int64(i), id, from, ago(60)
	}
	return threads.Post{ID: id, From: from, Kind: threads.KindAsk, Text: text, At: ago(180), Requests: requests}
}

func chatAbout(id int64, from threads.Speaker, kind threads.PostKind, request int64, text string) threads.Post {
	return threads.Post{ID: id, From: from, Kind: kind, Request: request, Text: text, At: ago(120)}
}

func chatSay(id int64, from threads.Speaker, text string) threads.Post {
	return threads.Post{ID: id, From: from, Kind: threads.KindSay, Text: text, At: ago(0)}
}

// chatOf takes the threads from the oldest to the newest.
func chatOf(found ...[]threads.Post) Snapshot {
	var all []threads.Thread
	for i, posts := range found {
		all = append(all, threads.Thread{ID: int64(i + 1), Posts: posts})
	}
	slices.Reverse(all)
	var s Snapshot
	s.Talk.SetChat(all)
	return s
}

func chatThread() []threads.Post {
	return []threads.Post{
		chatAsk(1, chatAgent("claude-1"), "Is the parser\nsafe with half a line?", threads.Request{Name: "codex-1", State: threads.Answered}),
		chatAbout(2, chatAgent("codex-1"), threads.KindAnswer, 10, "Yes, I ran it\n\twith TOKEN=abc123 and half a line"),
		chatAsk(3, chatAgent("claude-1"), "And after a restart?", threads.Request{Name: "codex-1", State: threads.Delivered}),
		chatSay(4, chatAgent("claude-1"), "I go on with the tests meanwhile"),
	}
}

func chatCouncil() []threads.Post {
	return []threads.Post{
		chatAsk(5, chatUser, "Which cache do we take?",
			threads.Request{Name: "claude-1", State: threads.Delivered}, threads.Request{Name: "codex-1", State: threads.Answered},
			threads.Request{Name: "pi-1", State: threads.Pending, Closed: true}, threads.Request{Name: "web/agy-1", State: threads.Expired}),
		chatAbout(6, chatUnknown, threads.KindAnswer, 51, "Redis, we run it already"),
		{ID: 7, From: threads.Speaker{Author: threads.Raptorpack}, Kind: threads.KindNote, Request: 52, Text: "pi-1 isn't running."},
	}
}

func chatHeld() Snapshot {
	posts := []threads.Post{
		chatAsk(8, chatAgent("claude-1"), "Drop the old table", threads.Request{Name: "codex-1", State: threads.Held}),
		chatAbout(9, chatAgent("codex-1"), threads.KindHold, 80, "It still has 12 rows from this week.\nShall I keep a copy?"),
	}
	s := chatOf(posts)
	s.Agent = agent.Claude
	s.Talk.Held = []Held{NewHeld(posts[0].Requests[0], posts)}
	s.Questions = []string{"Ship it?"}
	return s
}

func chatAndOpen(s *Snapshot, v view) []ui.Row {
	return slices.Concat(chatBox(s, v), []ui.Row{nil}, openBox(s, v))
}

func TestChatGolden(t *testing.T) {
	tall := view{Pane: Pane{Rows: 40}}
	golden(t, "chat_thread", chatOf(chatThread()), tall, chatBox)
	golden(t, "chat_council", chatOf(chatCouncil()), tall, chatBox)
	golden(t, "chat_held", chatHeld(), tall, chatAndOpen)
	golden(t, "chat_folded", chatOf(chatThread()), view{Pane: Pane{Rows: 40, Folded: map[string]bool{"Chat": true}}}, chatBox)
	golden(t, "chat_none", chatOf(), tall, chatBox)
	broken := chatOf(chatThread())
	broken.Talk.Error = "no database: " + strings.Repeat("a long reason ", 20)
	golden(t, "chat_broken", broken, tall, chatBox)

	s := tabFull()
	s.Talk = chatHeld().Talk
	golden(t, "chat_in_tab", s, view{Pane: Pane{Rows: 30}}, tabRows)
}

func TestChatLines(t *testing.T) {
	lines := func(found ...[]threads.Post) string {
		s := chatOf(found...)
		var all []string
		for _, l := range s.Talk.Chat {
			all = append(all, strings.Join(strings.Fields(fmt.Sprintf("%d %s %s %s", l.Post, l.From, l.State, l.Text)), " "))
		}
		return strings.Join(all, "\n")
	}
	ask := func(state threads.RequestState, closed bool, about ...threads.Post) string {
		first := chatAsk(1, chatAgent("claude-1"), "?", threads.Request{Name: "pi-1", State: state, Closed: closed})
		return strings.ReplaceAll(strings.TrimPrefix(lines(slices.Concat([]threads.Post{first}, about)), "1 claude-1 ?\n"), "\n", " | ")
	}
	held := chatAbout(2, chatAgent("pi-1"), threads.KindHold, 10, "may I")
	note := chatAbout(3, threads.Speaker{Author: threads.Raptorpack}, threads.KindNote, 10, "in words")
	for _, c := range []struct{ what, got, want string }{
		{"pending", ask(threads.Pending, false), "1 pi-1 pending"},
		{"delivered", ask(threads.Delivered, false), "1 pi-1 delivered"},
		{"away", ask(threads.Delivered, true, note), "1 pi-1 away"},
		{"held", ask(threads.Held, false, held), "2 pi-1 held may I"},
		{"held and away", ask(threads.Held, true, held, note), "2 pi-1 held may I"},
		{"answered by the user", ask(threads.Answered, false, held, chatAbout(4, chatUser, threads.KindAnswer, 10, "yes")), "2 pi-1 may I | 4 you yes"},
		{"answered from outside its pane", ask(threads.Answered, false, chatAbout(4, chatUnknown, threads.KindAnswer, 10, "so")), "4 unknown so"},
		{"cancelled", ask(threads.Cancelled, false, held), "2 pi-1 may I | 1 pi-1 cancelled"},
		{"failed", ask(threads.Failed, true, note), "1 pi-1 failed"},
		{"expired", ask(threads.Expired, false, note), "1 pi-1 expired"},
	} {
		equal(t, c.what, c.got, c.want)
	}

	// The answer to the first question comes after a second one.
	equal(t, "under their question", lines([]threads.Post{
		chatAsk(1, chatAgent("claude-1"), "a?", threads.Request{Name: "pi-1", State: threads.Answered}),
		chatAsk(2, chatAgent("pi-1"), "b?", threads.Request{Name: "codex-1", State: threads.Answered}),
		chatAbout(3, chatAgent("codex-1"), threads.KindAnswer, 20, "b"),
		chatAbout(4, chatAgent("pi-1"), threads.KindAnswer, 10, "a"),
	}), "1 claude-1 a?\n4 pi-1 a\n2 pi-1 b?\n3 codex-1 b")
	equal(t, "the newest thread last", lines([]threads.Post{chatSay(1, chatUser, "one")}, []threads.Post{chatSay(2, chatUser, "two")}), "1 you one\n2 you two")
}

func TestChatBox(t *testing.T) {
	first := chatSay(1, chatAgent("claude-1"), "note 1")
	thread := []threads.Post{first}
	var single [][]threads.Post
	for i := range int64(40) {
		thread = append(thread, chatSay(i+2, chatAgent("codex-1"), fmt.Sprint("reply ", i+2)))
		single = append(single, []threads.Post{chatSay(i+1, chatAgent("claude-1"), fmt.Sprint("note ", i+1))})
	}
	draw := func(s Snapshot, rows int) string {
		return ui.Plain(chatBox(&s, view{cols: 60, now: testNow, Pane: Pane{Rows: rows}}))
	}

	for rows, fit := range map[int]int{0: 3, 24: 6, 100: 8} {
		text := draw(chatOf(single...), rows)
		equal(t, fmt.Sprintf("lines in %d rows", rows), strings.Count(text, "\n"), fit+2)
		has(t, text, fmt.Sprintf(" +%d earlier ", 40-fit))
		has(t, text, "● claude-1 → all  note 40")
	}

	text := draw(chatOf(thread[:12]), 24)
	has(t, text, "│ ● claude-1 → all  note 1 ")
	has(t, text, "│   ↳ codex-1  reply 8 ")
	hasnt(t, text, "reply 7 ")
	has(t, text, "+6 earlier")
	// The last reply of an older thread doesn't give way to its question.
	text = draw(chatOf(thread[:2], single[0], single[1]), 0)
	has(t, text, "↳ codex-1  reply 2")
	hasnt(t, draw(chatOf(thread), 24), "note 1 ") // too far back

	s := chatHeld()
	v := view{cols: 40, now: testNow, Pane: Pane{Rows: 40}}
	has(t, clicked(chatBox(&s, v), PostPrefix+"9"), "↳ codex-1")
	has(t, clicked(openBox(&s, v), HeldPrefix+"80"), "codex-1 holds")
	hasnt(t, clicked(openBox(&s, v), HeldPrefix+"80"), "Ship it")
	equal(t, "held", boxesStyle(t, chatBox(&s, v), "held"), ui.Style{Colour: ui.Yellow})

	s = chatOf([]threads.Post{chatSay(1, chatUser, "sk "+strings.Repeat("a1", 1700)+" end")})
	hasnt(t, s.Talk.Chat[0].Text, "a1")
}

func TestChatDashboardLabel(t *testing.T) {
	var single [][]threads.Post
	for i := range int64(20) {
		single = append(single, []threads.Post{chatSay(i+1, chatAgent("claude-1"), fmt.Sprint("note ", i+1))})
	}
	for _, s := range []Snapshot{chatHeld(), chatOf(single...)} {
		for _, cols := range []int{80, 40, 30} {
			for _, folded := range []bool{false, true} {
				v := view{cols: cols, now: testNow, Pane: Pane{Rows: 24, Folded: map[string]bool{"Chat": folded}}}
				rows := chatBox(&s, v)
				equal(t, fmt.Sprintf("label at %d columns, folded %v", cols, folded), clicked(rows, DashboardPrefix), "Dashboard")
				equal(t, "the rest of the top line folds", rows[0][0].ID, ui.FoldPrefix+"Chat")
			}
		}
	}
	s := chatOf(single...)
	has(t, ui.Plain(chatBox(&s, view{cols: 60, now: testNow, Pane: Pane{Rows: 24}})), " +14 earlier · Dashboard ╮")
}

// The test of the whole tab with hostile text and numbers has no conversation.
func TestChatWithHostileText(t *testing.T) {
	const hostile = " \x1b]0;pwn\a\x1b[31m\x1b[2J\x00\x07\r\n\t\x9b1m\u202e\xff日本語日本語日本語日本語 \U0001F468\u200d\U0001F469\u200d\U0001F467"
	for _, fixed := range []bool{false, true} {
		for _, number := range []int64{0, math.MinInt64, math.MaxInt64} {
			full := chatOf(chatThread(), chatCouncil())
			full.Talk.Held = chatHeld().Talk.Held
			full.Talk.Error = "no access"
			full.Members = membersOfTab().Members
			tabAppend(reflect.ValueOf(&full).Elem(), hostile, fixed)
			if number != 0 {
				for _, set := range tabNumbers(reflect.ValueOf(&full).Elem()) {
					set(number, float64(number))
				}
			}
			for _, s := range []Snapshot{full, sent(t, full)} {
				for cols := 0; cols < 100; cols += 3 {
					for _, row := range Rows(&s, cols, testNow, Pane{Rows: 60}) {
						text := row.String()
						if row.Width() > cols || ui.Width(text) > cols {
							t.Errorf("%d columns in %d: %q", row.Width(), cols, text)
						}
						if ui.Clean(text) != text || strings.Contains(text, "pwn") {
							t.Errorf("unclean: %q", text)
						}
					}
				}
			}
		}
	}
}

// Only the user's lines say "you": an agent of a tab called "you" and blanks
// shows more of its name, or "…".
func TestChatNameOfAnotherTab(t *testing.T) {
	for _, blank := range []string{" ", "⠀", "　"} {
		name := "you" + strings.Repeat(blank, 300) + "/codex-1"
		s := chatOf([]threads.Post{
			chatSay(1, chatAgent(name), "hi"),
			chatSay(2, chatAgent(name), "hi again"),
			chatAsk(3, chatAgent("claude-1"), "?", threads.Request{Name: name, State: threads.Delivered}),
		})
		s.Talk.Held = []Held{{Request: 30, Name: name, From: name, Why: "may I"}}
		for cols := 20; cols <= 100; cols++ {
			v := view{cols: cols, now: testNow, Pane: Pane{Rows: 40}}
			for _, row := range chatAndOpen(&s, v) {
				if text := ui.Plain([]ui.Row{row}); strings.Contains(text, "you") && !strings.Contains(text, "/codex-1") && !strings.Contains(text, "…") {
					t.Errorf("%q at %d columns: %q", blank, cols, text)
				}
			}
		}
	}
	s := chatOf([]threads.Post{chatSay(1, chatAgent("you\t"+strings.Repeat(" ", 300)+"/codex-1"), "hi")})
	has(t, ui.Plain(chatBox(&s, view{cols: 60, now: testNow, Pane: Pane{Rows: 40}})), "● you /codex-1 → all  hi")
}
