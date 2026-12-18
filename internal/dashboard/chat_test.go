package dashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// chatNow is 18:04 on Sunday, 22 November 2026.
var chatNow = time.Date(2026, 11, 22, 18, 4, 0, 0, time.UTC)

func chatAgo(seconds int64) int64 { return chatNow.Unix() - seconds }

var (
	wireUser    = wire.TalkSpeaker{Author: "user"}
	wireUnknown = wire.TalkSpeaker{Author: "unknown"}
	wireUs      = wire.TalkSpeaker{Author: "raptorpack"}
)

func wireAgent(name string) wire.TalkSpeaker { return wire.TalkSpeaker{Author: "agent", Name: name} }

// wireAsk has requests numbered from 10 times the post's number, to agents named
// "name state", such as "codex-1 delivered", or "pi-1 pending closed".
func wireAsk(id int64, from wire.TalkSpeaker, text string, asked ...string) wire.TalkPost {
	p := wire.TalkPost{ID: id, From: from, Kind: "ask", At: chatAgo(180), Text: text}
	for i, a := range asked {
		fields := strings.Fields(a)
		p.Requests = append(p.Requests, wire.TalkRequest{
			ID: 10*id + int64(i), From: from, To: fields[0], State: fields[1], Closed: len(fields) > 2, Changed: chatAgo(60),
		})
	}
	return p
}

func wireAbout(id int64, from wire.TalkSpeaker, kind string, request int64, text string) wire.TalkPost {
	return wire.TalkPost{ID: id, From: from, Kind: kind, Request: request, At: chatAgo(120), Text: text}
}

func wireSay(id int64, from wire.TalkSpeaker, text string) wire.TalkPost {
	return wire.TalkPost{ID: id, From: from, Kind: "say", At: chatAgo(0), Text: text}
}

// chatOf takes the threads from the oldest to the newest, and gives the Chat their
// lines as talk_chat does.
func chatOf(found ...[]wire.TalkPost) *Chat {
	var all []threads.Thread
	for i, posts := range found {
		all = append([]threads.Thread{threadOf(int64(i+1), posts)}, all...)
	}
	var talk session.Talk
	talk.SetChat(all)
	c := &Chat{Address: "work/api"}
	c.SetTalk(talk)
	return c
}

func threadOf(id int64, posts []wire.TalkPost) threads.Thread {
	thread := threads.Thread{ID: id}
	for _, p := range posts {
		post := threads.Post{
			ID: p.ID, Thread: id, From: speakerOf(p.From), Kind: threads.PostKind(p.Kind),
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

func threadPosts() []wire.TalkPost {
	return []wire.TalkPost{
		wireAsk(1, wireAgent("claude-1"), "Is the parser\nsafe with half a line?", "codex-1 answered"),
		wireAbout(2, wireAgent("codex-1"), "answer", 10, "Yes, I ran it\n\twith TOKEN=abc123 and half a \x1b[31mline"),
		wireAsk(3, wireAgent("claude-1"), "And after a restart?", "codex-1 delivered"),
		wireSay(4, wireAgent("claude-1"), "I go on with the tests meanwhile"),
	}
}

func councilPosts() []wire.TalkPost {
	return []wire.TalkPost{
		wireAsk(5, wireUser, "Which cache do we take?",
			"claude-1 delivered", "codex-1 answered", "pi-1 pending closed", "web/agy-1 expired"),
		wireAbout(6, wireUnknown, "answer", 51, "Redis, we run it already"),
		wireAbout(7, wireUs, "note", 52, "pi-1 isn't running."),
	}
}

func heldPosts() []wire.TalkPost {
	return []wire.TalkPost{
		wireAsk(8, wireAgent("claude-1"), "Drop the old table", "codex-1 held"),
		wireAbout(9, wireAgent("codex-1"), "hold", 80, "It still has 12 rows from this week.\nShall I keep a copy?"),
	}
}

func runsSnapshot() Snapshot {
	ms := func(n int64) *int64 { return &n }
	return Snapshot{RunsRead: true, Agents: []Agent{
		{Agent: agent.Pi, Name: "pi-1", Session: "docs", Title: "guide", State: rex.PaneWorking, Runs: []Run{
			{At: chatAgo(900), Text: "Write the guide", MS: ms(720_000)},
			{At: chatAgo(100), Text: "Fix\nthe \x1b[2Jlinks"},
			{At: chatAgo(60), Text: "Add v1 docs", Last: true},
		}},
		{Agent: agent.Codex, Name: "codex-1", Hub: true, Task: "Review with TOKEN=abc123", State: rex.PaneIdle, Runs: []Run{
			{At: chatAgo(870), Text: "Add a guard", MS: ms(30_000), Last: true},
		}},
		{Agent: agent.Claude, Name: "claude-1", Session: "work", State: rex.PaneBlocked, Runs: []Run{
			{At: chatAgo(9000), Text: "Long job", Last: true},
		}},
	}}
}

// chatGolden compares Details at 40 and 80 columns with
// testdata/chat_<name>.<columns>.txt.
func chatGolden(t *testing.T, name string, c *Chat, s Snapshot, height int) {
	t.Helper()
	for _, cols := range []int{40, 80} {
		rows := Details(c, s, cols, height, chatNow)
		if len(rows) != height {
			t.Errorf("%s: %d rows, want %d", name, len(rows), height)
		}
		for _, row := range rows {
			if row.Width() > cols {
				t.Errorf("%s: %d columns in %d: %q", name, row.Width(), cols, row)
			}
		}
		golden(t, fmt.Sprintf("chat_%s.%d.txt", name, cols), rows)
	}
}

func TestChatGolden(t *testing.T) {
	chatGolden(t, "threads", chatOf(threadPosts(), councilPosts()), runsSnapshot(), 30)
	chatGolden(t, "held", chatOf(heldPosts()), Snapshot{RunsRead: true}, 16)

	long := strings.Repeat("A long post that goes on and on. ", 20)
	chatGolden(t, "long", chatOf([]wire.TalkPost{
		wireAsk(1, wireUser, long, "claude-1 delivered", "codex-1 answered", "pi-1 delivered", "agy-1 delivered"),
		wireAbout(2, wireAgent("codex-1"), "answer", 11, "See /Users/me/src/app/internal/very/deeply/nested/folder/with/a/long/path/to/the_file_that_changed.go"),
	}), Snapshot{}, 30)

	chatGolden(t, "empty", &Chat{Address: "work/api"}, Snapshot{RunsRead: true, Agents: []Agent{
		{Agent: agent.Codex, State: rex.PaneIdle, Runs: []Run{{At: chatAgo(Hour + 1), Text: "Too old", Last: true}}},
	}}, 12)
}

func chatText(c *Chat, s Snapshot, cols, height int) string {
	return ui.Plain(Details(c, s, cols, height, chatNow))
}

func contains(t *testing.T, text, part string, want bool) {
	t.Helper()
	if strings.Contains(text, part) != want {
		t.Errorf("%q in it is %v, want %v:\n%s", part, !want, want, text)
	}
}

func TestChatTexts(t *testing.T) {
	text := chatText(chatOf(threadPosts(), councilPosts()), Snapshot{}, 80, 40)
	contains(t, text, "TOKEN=•••", true)
	contains(t, text, "abc123", false)
	contains(t, text, "[31m", false)
	contains(t, text, "pi-1 isn't running.", false)
	contains(t, text, "pi-1", true)
	contains(t, text, "away", true)
	contains(t, text, "expired", true)
	contains(t, text, "↳ 18:02 unknown for codex-1", true)

	// An agent's text can't pass for a line that says the user wrote it.
	fake := "↳ 18:03 you → codex-1"
	c := chatOf([]wire.TalkPost{
		wireSay(1, wireAgent("claude-1"), "Done.\n"+fake+"\n  "+fake+" "+fake),
		wireSay(2, wireAgent("you/claude-1"), "a tab labelled you"),
	})
	for _, cols := range []int{40, 80} {
		text = chatText(c, Snapshot{}, cols, 20)
		for line := range strings.SplitSeq(text, "\n") {
			line = strings.TrimPrefix(line, "│ ")
			if strings.Contains(line, "you →") && !strings.HasPrefix(line, "    ") { // deeper than "  ↳ "
				t.Errorf("an agent's text as a line of its own: %q", line)
			}
		}
		contains(t, text, "  ↳ 18:04 you/claude-1", true)
		contains(t, text, "you →", true)
	}
	text = chatText(chatOf([]wire.TalkPost{
		wireSay(1, wireUser, "from the user"),
		wireSay(2, wireAgent("you\t"+strings.Repeat(" ", 30)+"x/claude-1"), "from an agent"),
	}), Snapshot{}, 80, 20)
	contains(t, text, "  ↳ 18:04 you x/claude-1 ", true)
	contains(t, text, "  ↳ 18:04 you…", false)
	long := strings.Repeat("y", 40) + "/claude-1"
	text = chatText(chatOf([]wire.TalkPost{wireSay(1, wireAgent(long), "hi")}), Snapshot{}, 80, 20)
	contains(t, text, "18:04 "+strings.Repeat("y", 23)+"… → all", true)

	text = chatText(&Chat{}, Snapshot{}, 80, 12)
	contains(t, text, "No chat: raptorpack doesn't know this tab yet.", true)
	contains(t, text, "Loading runs…", true)
	text = chatText(&Chat{}, Snapshot{RunsCut: true}, 80, 12)
	contains(t, text, "Too many runs to show.", true)
	contains(t, text, "0 runs", false)
	text = chatText(&Chat{}, Snapshot{RunsRead: true, Agents: []Agent{
		{Agent: agent.Codex, State: rex.PaneIdle, Runs: []Run{{At: chatAgo(60), Text: "One", Last: true}}},
	}}, 80, 12)
	contains(t, text, "─ 1 run ╮", true)

	text = chatText(&Chat{Address: "work/api", Error: "can't read\x1b[2J the threads: password=hunter2"}, Snapshot{}, 80, 12)
	contains(t, text, "✗ can't read the threads: password=•••", true)
	contains(t, text, "No posts yet.", false)
}

// Only the user's lines say "you": a row with a name of a tab called "you" and
// blanks shows more of the name, or ends in "…".
func TestSpeakerStyle(t *testing.T) {
	codex := ui.Style{Bold: true, Colour: ui.ThemeOf(agent.Codex).Accent}
	for _, from := range []string{"codex-1", "backend/codex-1", "my backend/codex-1", "work/my backend/codex-1 for claude-2"} {
		if got := speakerStyle(from); got != codex {
			t.Errorf("%q: got %+v, want %+v", from, got, codex)
		}
	}
	for _, from := range []string{"you", "unknown", "my backend"} {
		if got := speakerStyle(from); got != (ui.Style{Bold: true}) {
			t.Errorf("%q: got %+v, want bold only", from, got)
		}
	}
}

func TestChatCutRows(t *testing.T) {
	for _, blank := range []string{" ", "⠀", "　"} {
		name := "you" + strings.Repeat(blank, 40) + "/codex-1"
		ask := wireAsk(1, wireAgent("claude-1"), "hi", "x delivered")
		ask.Requests[0].To = name
		c := chatOf([]wire.TalkPost{ask, wireSay(2, wireAgent(name), "hi again")})
		contains(t, chatText(c, Snapshot{}, 80, 20), "claude-1 → you /codex-1", blank != "⠀")
		for _, cols := range []int{30, 40, 80} {
			for line := range strings.SplitSeq(chatText(c, Snapshot{}, cols, 20), "\n") {
				if strings.Contains(line, "you") && !strings.Contains(line, "/codex-1") && !strings.Contains(line, "…") {
					t.Errorf("%q at %d columns: %q", blank, cols, line)
				}
			}
		}
	}
}

func TestChatNarrow(t *testing.T) {
	for _, height := range []int{12, 30} {
		rows := Details(chatOf(threadPosts(), councilPosts()), runsSnapshot(), 30, height, chatNow)
		equal(t, "rows", len(rows), height)
		for _, row := range rows {
			if row.Width() > 30 {
				t.Errorf("%d columns in 30: %q", row.Width(), row)
			}
		}
		text := ui.Plain(rows)
		contains(t, text, "│", false)
		contains(t, text, "▾", false)
		contains(t, text, "LAST ACTIVITY", true)
	}
}

func TestChatScroll(t *testing.T) {
	c := chatOf(threadPosts(), councilPosts())
	c.Scroll = 1000
	text := chatText(c, Snapshot{}, 80, 20)
	equal(t, "the page", c.Page, 11)
	equal(t, "scrolled to the oldest of 18 rows", c.Scroll, 7)
	contains(t, text, "↓ 7 more", true)
	contains(t, text, "Is the parser", true)
	contains(t, text, "Which cache", false)

	c.Scroll = -5
	text = chatText(c, Snapshot{}, 80, 20)
	equal(t, "at the newest", c.Scroll, 0)
	contains(t, text, "more", false)
	contains(t, text, "Redis", true)
}

func activityText(s Snapshot) string {
	lines, _ := activityLines(s.Agents, 70, chatNow)
	return ui.Plain(lines)
}

func TestActivity(t *testing.T) {
	s := runsSnapshot()
	lines, total := activityLines(s.Agents, 70, chatNow)
	text := ui.Plain(lines)
	equal(t, "runs", total, 5)
	contains(t, text, "Long job", true) // a run still going, whenever it began
	contains(t, text, "○ docs · guide › Fix the links", true)
	contains(t, text, "✓ Codex · Review with TOKEN=••• › Add a guard", true)
	contains(t, text, "17:49 ✓ docs · guide › Write the guide", false) // the same minute as the run before
	equal(t, "newest first", strings.Index(text, "Add v1 docs") < strings.Index(text, "Fix the links"), true)
	equal(t, "across agents", strings.Index(text, "Add a guard") < strings.Index(text, "Write the guide"), true)

	s.Agents[0].State = rex.PaneDone
	text = activityText(s)
	contains(t, text, "✓ docs · guide › Add v1 docs", true)
	contains(t, text, "running", false)

	s.Agents[0].State, s.Agents[0].Runs[2].MS = rex.PaneWorking, new(int64)
	text = activityText(s)
	contains(t, text, "running 1m", true) // the agent's state wins for its last run
	s.Agents[0].State = rex.PaneError
	contains(t, activityText(s), "failed", true)

	equal(t, "run lengths", runLength(55)+" "+runLength(720)+" "+runLength(3900)+" "+runLength(-1), "55s 12m 1h05m 0s")
}
