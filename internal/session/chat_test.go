package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/threads"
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

func TestChatNames(t *testing.T) {
	s := chatOf([]threads.Post{
		chatAsk(1, chatAgent("other\x1b[31m tab/\nclaude-1"), "?", threads.Request{Name: "pi-1", State: threads.Pending}),
		chatSay(2, chatAgent("a very long tab label of another tab/claude-1"), "hi"),
	})
	var from []string
	for _, l := range s.Talk.Chat {
		from = append(from, l.From)
	}
	equal(t, "names", strings.Join(from, "|"), "other tab/ claude-1|pi-1|a very long tab label o…")
}

func TestChatCutQuestion(t *testing.T) {
	askWith := func(answers int) []threads.Post {
		posts := []threads.Post{chatAsk(1, chatAgent("claude-1"), "a?", threads.Request{Name: "pi-1", State: threads.Answered})}
		for i := range answers {
			posts = append(posts, chatAbout(int64(i+2), chatAgent("pi-1"), threads.KindAnswer, 10, fmt.Sprint(i)))
		}
		return posts
	}
	posts := func(s Snapshot) []int64 {
		var all []int64
		for _, l := range s.Talk.Chat {
			all = append(all, l.Post)
		}
		return all
	}

	cut := chatOf(askWith(39))
	got := posts(cut)
	equal(t, "earlier", cut.Talk.Earlier, 10)
	equal(t, "lines", len(got), 30)
	equal(t, "the question first", got[0], 1)
	equal(t, "then the replies", fmt.Sprint(got[1:3]), "[12 13]")
	equal(t, "the newest last", got[29], 40)

	var found [][]threads.Post
	for i := range 10 {
		found = append(found, []threads.Post{chatSay(int64(100+i), chatUser, "note")})
	}
	found = append(found, askWith(29))
	plain := chatOf(found...)
	got = posts(plain)
	equal(t, "earlier with a question first", plain.Talk.Earlier, 10)
	equal(t, "a question first stays", got[0], 1)
	equal(t, "and its first reply", got[1], 2)
}

func TestSnapshotKeepsTheNewestFull(t *testing.T) {
	var found []threads.Post
	for i := range 20 {
		found = append(found, chatSay(int64(i+1), chatUser, strings.Repeat("é", 4000)))
	}
	s := chatOf(found)
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var got Snapshot
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	// 64 KB hold eight of 8,000 bytes.
	for i, l := range got.Talk.Chat {
		equal(t, fmt.Sprint("post ", l.Post, " has its whole text"), l.Full != "", i >= 12)
	}
	equal(t, "the shared one stays", s.Talk.Chat[0].Full != "", true)
}

func TestChatFull(t *testing.T) {
	line := func(text string) ChatLine {
		s := chatOf([]threads.Post{chatSay(1, chatUser, text)})
		return s.Talk.Chat[0]
	}
	words := strings.TrimSpace(strings.Repeat("word ", 80))

	equal(t, "short", line("one\ntwo").Full, "")
	equal(t, "at the limit", line(strings.Repeat("x ", 149)+"xx").Full, "")
	equal(t, "only spaces cut", line("one"+strings.Repeat(" ", 500)+"two").Full, "")
	equal(t, "line breaks", line("one\r\n\n\x1b[31mtwo\tthree\n"+words).Full, "one\n\ntwo three\n"+words)
	equal(t, "cut inside a character", line(strings.Repeat("é", 151)).Full, strings.Repeat("é", 151))
	equal(t, "long", line(strings.Repeat("é", 5000)).Full, strings.Repeat("é", 3999)+"…")
	equal(t, "4,000 characters", line(strings.Repeat("é", 4000)).Full, strings.Repeat("é", 4000))

	equal(t, "masked", line(words+"\npassword: hunter2\nbye").Full, words+"\npassword: •••\nbye")
	start := strings.Repeat("é ", 1990)
	masked := line(start + "password=" + strings.Repeat("secret", 20)).Full
	equal(t, "masked before the cut", masked, start+"password=•••")
	masked = line(start + "api_token=" + strings.Repeat("secret", 20) + " " + words).Full
	equal(t, "a cut that ends in the masked value", strings.Contains(masked, "secret"), false)

	login := "https://bot:hunter2@git.example"
	for what, before := range map[string]string{"spaces": strings.Repeat(" ", 2985), "escapes": strings.Repeat("\x1b[0m", 746)} {
		equal(t, what+" before a login", line(before+login).Text, "https://•••@git.example")
	}
	equal(t, "escapes before a login in Full", line(words+"\n"+strings.Repeat("\x1b[0m", 9898)+login+" "+words).Full, words+"\nhttps://•••@git.example…")
	equal(t, "only spaces after it", line("one"+strings.Repeat(" ", 4000)).Text, "one")
	equal(t, "far behind it", line("one"+strings.Repeat(" ", 4000)+"two").Text, "one…")
}
