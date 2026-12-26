package threads

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// talk is a world with the tab api, where claude-1, codex-1 and pi-1 are, and the tab
// web, where codex-1 and agy-1 are.
type talk struct {
	*world
	panes map[string]SeenPane
}

func newTalk(t *testing.T) *talk {
	t.Helper()
	w := newWorld(t)
	k := &talk{w, map[string]SeenPane{
		"a": w.runs("a", "/x", "claude"), "b": w.runs("b", "/x", "codex"), "c": w.runs("c", "/x", "pi"),
		"d": w.runs("d", "/y", "codex"), "e": w.runs("e", "/y", "agy"),
	}}
	k.show()
	return k
}

// show syncs the panes that there are, each in its tab.
func (k *talk) show() {
	k.t.Helper()
	tabs := []SeenTab{tab("w1", "api"), tab("w2", "web")}
	for i, ids := range []string{"abc", "de"} {
		for _, id := range strings.Split(ids, "") {
			if p, ok := k.panes[id]; ok {
				tabs[i].Panes = append(tabs[i].Panes, p)
			}
		}
	}
	k.work("i1", tabs...)
}

func (k *talk) by(block string) Caller {
	k.t.Helper()
	m, err := k.MemberIn(k.t.Context(), block)
	if err != nil || m.ID == 0 {
		k.t.Fatalf("got %+v and %v in %s", m, err, block)
	}
	return Caller{Author: Agent, Member: m.ID, Tab: m.Tab}
}

func (k *talk) user() Caller    { return Caller{Author: User, Tab: k.id("w1")} }
func (k *talk) unknown() Caller { return Caller{Author: Unknown, Tab: k.id("w1")} }

func (k *talk) ask(who Caller, thread int64, agents string) Post {
	k.t.Helper()
	post, err := k.Ask(k.t.Context(), who, thread, strings.Split(agents, ","), "why?", k.now)
	if err != nil {
		k.t.Fatal(err)
	}
	return post
}

func (k *talk) say(who Caller, thread int64, text string) Post {
	k.t.Helper()
	post, err := k.Say(k.t.Context(), who, thread, text, k.now)
	if err != nil {
		k.t.Fatal(err)
	}
	return post
}

func (k *talk) rows() string {
	k.t.Helper()
	return k.query(`SELECT (SELECT count(*) FROM threads) || ' ' || (SELECT count(*) FROM posts) || ' ' ||
		(SELECT count(*) FROM requests) || ' ' || (SELECT count(*) FROM thread_guests)`)
}

func wantError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Errorf("got the error %v, want %s", err, want)
	}
}

// lines has one line per post, such as "claude-1 ask: why? [codex-1 pending]".
func lines(thread Thread) string {
	var all []string
	for _, p := range thread.Posts {
		name := p.From.Name
		if name == "" {
			name = string(p.From.Author)
		}
		line := fmt.Sprintf("%s %s: %s", name, p.Kind, p.Text)
		for _, r := range p.Requests {
			line += fmt.Sprintf(" [%s %s]", r.Name, r.State)
		}
		all = append(all, line)
	}
	return strings.Join(all, "\n")
}

func (k *talk) wantThread(who Caller, thread int64, want ...string) {
	k.t.Helper()
	found, err := k.Read(k.t.Context(), who, thread, 0)
	if err != nil {
		k.t.Fatal(err)
	}
	if got := lines(found); got != strings.Join(want, "\n") {
		k.t.Errorf("t%d is\n%s\nwant\n%s", thread, got, strings.Join(want, "\n"))
	}
}

func TestCouncil(t *testing.T) {
	k := newTalk(t)
	claude, codex, pi := k.by("a"), k.by("b"), k.by("c")
	first := k.ask(claude, 0, "codex-1,pi-1")
	if len(first.Requests) != 2 || first.Kind != KindAsk || first.At != k.now.Unix() || first.From.Name != "claude-1" {
		t.Fatalf("got %+v", first)
	}
	if r := first.Requests[1]; r.Name != "pi-1" || r.Member != pi.Member || r.Thread != first.Thread || r.From.Name != "claude-1" ||
		r.State != Pending || r.Expires != k.now.Add(24*time.Hour).Unix() || r.Closed {
		t.Errorf("got %+v", r)
	}
	for i, who := range []Caller{codex, pi} {
		if _, err := k.Answer(t.Context(), who, first.Requests[i].ID, "because", k.now); err != nil {
			t.Fatal(err)
		}
	}
	second := k.ask(claude, first.Thread, "codex-1")
	k.say(pi, first.Thread, "me too")
	k.wantThread(codex, first.Thread,
		"claude-1 ask: why? [codex-1 answered] [pi-1 answered]",
		"codex-1 answer: because", "pi-1 answer: because",
		"claude-1 ask: why? [codex-1 pending]", "pi-1 say: me too")

	found, err := k.Read(t.Context(), pi, first.Thread, second.ID)
	if err != nil || lines(found) != "pi-1 say: me too" {
		t.Errorf("got %+v and %v", found, err)
	}
	found, err = k.ReadRequest(t.Context(), pi, first.Requests[0].ID)
	if err != nil || found.ID != first.Thread ||
		lines(found) != "claude-1 ask: why? [codex-1 answered] [pi-1 answered]\ncodex-1 answer: because" {
		t.Errorf("got %+v and %v", found, err)
	}
}

func TestLatest(t *testing.T) {
	k := newTalk(t)
	first, second := k.say(k.by("a"), 0, "one"), k.say(k.user(), 0, "two")
	web := k.say(k.by("d"), 0, "three")
	guest := k.ask(k.by("d"), 0, "api/codex-1")
	last := k.say(k.by("c"), first.Thread, "four")

	want := func(who Caller, since int64, limit int, want ...string) {
		t.Helper()
		threads, err := k.Latest(t.Context(), who, since, limit)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, thread := range threads {
			got = append(got, fmt.Sprintf("t%d %s", thread.ID, lines(thread)))
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	one, two := fmt.Sprintf("t%d claude-1 say: one\npi-1 say: four", first.Thread), fmt.Sprintf("t%d user say: two", second.Thread)
	three := fmt.Sprintf("t%d web/codex-1 ask: why? [codex-1 pending]", guest.Thread)
	want(k.user(), 0, 10, one, two)
	want(k.by("b"), 0, 10, one, three, two)
	want(k.by("b"), 0, 2, one, three)
	want(k.by("a"), first.ID, 1, fmt.Sprintf("t%d pi-1 say: four", first.Thread))
	want(k.by("a"), last.ID, 10)
	want(k.by("e"), 0, 10, fmt.Sprintf("t%d codex-1 ask: why? [api/codex-1 pending]", guest.Thread), fmt.Sprintf("t%d codex-1 say: three", web.Thread))
	_, err := k.Latest(t.Context(), Caller{Author: Unknown}, 0, 10)
	wantError(t, err, "the tab of this call isn't known, so name it with --tab")
}

func TestGuest(t *testing.T) {
	k := newTalk(t)
	claude, guest, other := k.by("a"), k.by("d"), k.by("e")
	asked, private := k.ask(claude, 0, "web/codex-1,codex-1"), k.ask(claude, 0, "pi-1")

	k.wantThread(guest, asked.Thread, "api/claude-1 ask: why? [codex-1 pending] [api/codex-1 pending]")
	k.say(guest, asked.Thread, "hi")
	k.wantThread(claude, asked.Thread, "claude-1 ask: why? [web/codex-1 pending] [codex-1 pending]", "web/codex-1 say: hi")

	for who, thread := range map[Caller]int64{guest: private.Thread, other: asked.Thread} {
		refused := fmt.Sprintf("thread t%d belongs to another tab, and nobody asked you in it", thread)
		request := private.Requests[0].ID
		if who == other {
			request = asked.Requests[0].ID
		}
		_, err := k.Read(t.Context(), who, thread, 0)
		wantError(t, err, refused)
		_, err = k.ReadRequest(t.Context(), who, request)
		wantError(t, err, refused)
		_, err = k.Requests(t.Context(), who, request)
		wantError(t, err, refused)
		_, err = k.RequestsIn(t.Context(), who, thread)
		wantError(t, err, refused)
		_, err = k.Say(t.Context(), who, thread, "hi", k.now)
		wantError(t, err, refused)
		_, err = k.Ask(t.Context(), who, thread, []string{"agy-1"}, "why?", k.now)
		wantError(t, err, refused)
	}
	_, err := k.Read(t.Context(), claude, 99, 0)
	wantError(t, err, "there is no thread t99")

	// A guest asks on, and its own tab's agent becomes a guest too.
	k.ask(guest, asked.Thread, "agy-1")
	k.restartDaemon()
	k.wantThread(other, asked.Thread,
		"api/claude-1 ask: why? [codex-1 pending] [api/codex-1 pending]", "codex-1 say: hi", "codex-1 ask: why? [agy-1 pending]")
}

func TestTheUserAndUnknownCallers(t *testing.T) {
	k := newTalk(t)
	thread := k.say(k.by("d"), 0, "here").Thread
	k.say(k.user(), thread, "me")
	k.say(Caller{Author: Unknown}, thread, "someone")
	k.ask(Caller{Author: Unknown}, thread, "agy-1")
	k.wantThread(k.unknown(), thread, "web/codex-1 say: here", "user say: me", "unknown say: someone", "unknown ask: why? [web/agy-1 pending]")
	_, err := k.Say(t.Context(), Caller{Author: Unknown}, 0, "hi", k.now)
	wantError(t, err, "the tab of this call isn't known, so name it with --tab")
	if _, err := k.Read(t.Context(), Caller{}, thread, 0); err == nil {
		t.Error("a caller without a kind can read")
	}
	if _, err := k.Say(t.Context(), Caller{Tab: k.id("w1")}, 0, "hi", k.now); err == nil {
		t.Error("a caller without a kind can write")
	}
}

func TestAnAskIsWholeOrNothing(t *testing.T) {
	k := newTalk(t)
	claude := k.by("a")
	for agents, want := range map[string]string{
		"codex-1,codex-2":   `no agent "codex-2" in this tab, only claude-1, codex-1, pi-1`,
		"web/agy-1,codex-9": `no agent "codex-9" in this tab, only claude-1, codex-1, pi-1`,
		"codex-1,claude-1":  "you are claude-1, and you can't ask yourself",
		"api/claude-1":      "you are claude-1, and you can't ask yourself",
	} {
		_, err := k.Ask(t.Context(), claude, 0, strings.Split(agents, ","), "why?", k.now)
		wantError(t, err, want)
	}
	_, err := k.Ask(t.Context(), claude, 0, nil, "why?", k.now)
	wantError(t, err, "no agent is named to ask")
	_, err = k.Ask(t.Context(), claude, 0, []string{"codex-1"}, " \n", k.now)
	wantError(t, err, "the text is empty")
	if got := k.rows(); got != "0 0 0 0" {
		t.Errorf("there are %s rows", got)
	}

	post := k.ask(claude, 0, "codex-1,api/codex-1,codex-1")
	if len(post.Requests) != 1 {
		t.Errorf("got %+v", post.Requests)
	}
}

func TestNamesFromOtherTabs(t *testing.T) {
	k := newTalk(t)
	thread := k.ask(k.by("d"), 0, "api/codex-1").Thread
	want := func(name string) {
		t.Helper()
		k.wantThread(k.user(), thread, name+" ask: why? [codex-1 pending]")
	}
	want("web/codex-1")
	api := tab("w1", "api", k.panes["a"], k.panes["b"])
	k.sync("i1", session("s-i1", "work", api, tab("w2", "api", k.panes["d"])))
	want("work/api/codex-1")
	k.work("i1", api)
	want("api/codex-1") // its tab has ended
}

// What raptorpack says wakes nobody, and what it asks is a request like any other.
func TestRaptorpackSpeaks(t *testing.T) {
	k := newTalk(t)
	raptorpack := Caller{Author: Raptorpack, Tab: k.id("w1")}
	said := k.say(raptorpack, 0, "nightly: all fine")
	k.wantThread(k.by("a"), said.Thread, "raptorpack say: nightly: all fine")
	waiting, err := k.Waiting(t.Context(), k.now)
	if err != nil || len(waiting) != 0 {
		t.Errorf("waits: %+v, %v", waiting, err)
	}
	asked := k.ask(raptorpack, 0, "codex-1")
	k.wantThread(k.by("b"), asked.Thread, "raptorpack ask: why? [codex-1 pending]")
	wantError(t, k.Cancel(t.Context(), k.by("a"), asked.Requests[0].ID, k.now), "someone else made request 1, so you can't cancel it")
	_, err = k.Read(t.Context(), raptorpack, k.say(k.by("d"), 0, "here").Thread, 0)
	wantError(t, err, "thread t3 belongs to another tab, and nobody asked you in it")
	if _, err := k.ReadRequest(t.Context(), k.user(), 99); !errors.Is(err, ErrNoRequest) {
		t.Errorf("a request that isn't there gives %v", err)
	}
}
