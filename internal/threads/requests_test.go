package threads

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// one asks codex-1 as claude-1, and gives the request.
func (k *talk) one() Request {
	k.t.Helper()
	return k.ask(k.by("a"), 0, "codex-1").Requests[0]
}

func (k *talk) wantState(request int64, want RequestState) {
	k.t.Helper()
	found, err := k.Requests(k.t.Context(), k.user(), request)
	if err != nil || len(found) != 1 || found[0].State != want {
		k.t.Errorf("request %d is %+v and %v, want %s", request, found, err, want)
	}
}

func (k *talk) deliver(request int64, want bool) {
	k.t.Helper()
	if first, err := k.MarkDelivered(k.t.Context(), request, k.now); err != nil || first != want {
		k.t.Errorf("the delivery of %d gives %v and %v", request, first, err)
	}
}

func (k *talk) refresh(want bool) {
	k.t.Helper()
	if changed, err := k.Refresh(k.t.Context(), k.now); err != nil || changed != want {
		k.t.Errorf("the refresh gives %v and %v", changed, err)
	}
}

// into brings a new request into a state.
func (k *talk) into(state RequestState) Request {
	k.t.Helper()
	r := k.one()
	var err error
	switch state {
	case Delivered:
		k.deliver(r.ID, true)
	case Held:
		_, err = k.Hold(k.t.Context(), k.by("b"), r.ID, "costs money", k.now)
	case Answered:
		_, err = k.Answer(k.t.Context(), k.by("b"), r.ID, "because", k.now)
	case Cancelled:
		err = k.Cancel(k.t.Context(), k.by("a"), r.ID, k.now)
	case Expired:
		k.now = k.now.Add(24 * time.Hour)
		k.refresh(true)
	case Failed:
		err = k.store.Tx(k.t.Context(), func(tx *sql.Tx) error { return setState(k.t.Context(), tx, r.ID, Failed, k.now) })
	}
	if err != nil {
		k.t.Fatal(err)
	}
	k.wantState(r.ID, state)
	return r
}

func TestChanges(t *testing.T) {
	all := []RequestState{Pending, Delivered, Held, Answered, Failed, Expired, Cancelled}
	for _, change := range []struct {
		name string
		to   RequestState
		from string
		do   func(*talk, Request) error
	}{
		{"answer", Answered, "pending delivered held", func(k *talk, r Request) error {
			_, err := k.Answer(k.t.Context(), k.by("b"), r.ID, "yes", k.now)
			return err
		}},
		{"hold", Held, "pending delivered", func(k *talk, r Request) error {
			_, err := k.Hold(k.t.Context(), k.by("b"), r.ID, "why", k.now)
			return err
		}},
		{"cancel", Cancelled, "pending delivered held", func(k *talk, r Request) error {
			return k.Cancel(k.t.Context(), k.by("a"), r.ID, k.now)
		}},
		{"expire", Expired, "pending delivered held", func(k *talk, r Request) error {
			k.now = time.Unix(r.Expires, 0)
			_, err := k.Refresh(k.t.Context(), k.now)
			return err
		}},
		{"deliver", Delivered, "pending", func(k *talk, r Request) error {
			first, err := k.MarkDelivered(k.t.Context(), r.ID, k.now)
			if err == nil && first != (r.State == Pending) {
				err = fmt.Errorf("the first delivery is %v", first)
			}
			return err
		}},
	} {
		t.Run(change.name, func(t *testing.T) {
			for _, from := range all {
				k := newTalk(t)
				r := k.into(from)
				r.State = from
				k.now = k.now.Add(time.Second)
				posts := k.query("SELECT count(*) FROM posts")
				err := change.do(k, r)
				if strings.Contains(change.from, string(from)) {
					if err != nil {
						t.Errorf("from %s: %v", from, err)
					}
					k.wantState(r.ID, change.to)
					if got := k.query("SELECT changed_at FROM requests"); got != fmt.Sprint(k.now.Unix()) {
						t.Errorf("from %s it changed at %s", from, got)
					}
					continue
				}
				k.wantState(r.ID, from)
				if got := k.query("SELECT count(*) FROM posts"); got != posts {
					t.Errorf("from %s there are %s posts after %s", from, got, posts)
				}
				if change.to == Expired || change.to == Delivered {
					if err != nil {
						t.Errorf("from %s: %v", from, err)
					}
				} else if err == nil || !strings.HasPrefix(err.Error(), fmt.Sprintf("request %d is already %s", r.ID, from)) {
					t.Errorf("from %s: got the error %v", from, err)
				}
			}
		})
	}
}

func TestWhoMayChange(t *testing.T) {
	k := newTalk(t)
	asker, asked, other, user, unknown := k.by("a"), k.by("b"), k.by("c"), k.user(), k.unknown()
	nowhere := Caller{Author: Unknown}
	for _, test := range []struct {
		who                  Caller
		answer, hold, cancel bool
	}{
		{asker, false, false, true}, {asked, true, true, false}, {other, false, false, false},
		{user, true, true, true}, {unknown, true, true, false}, {nowhere, true, true, false},
	} {
		r := k.one()
		_, answered := k.Answer(t.Context(), test.who, r.ID, "yes", k.now)
		r = k.one()
		_, held := k.Hold(t.Context(), test.who, r.ID, "why", k.now)
		cancelled := k.Cancel(t.Context(), test.who, r.ID, k.now)
		if answered == nil != test.answer || held == nil != test.hold || cancelled == nil != test.cancel {
			t.Errorf("%+v: the answer gives %v, hold %v, cancel %v", test.who, answered, held, cancelled)
		}
		k.now = k.now.Add(time.Minute)
	}
	r := k.one()
	_, err := k.Answer(t.Context(), other, r.ID, "yes", k.now)
	wantError(t, err, fmt.Sprintf("request %d is for another agent, so you can't answer it", r.ID))
	wantError(t, k.Cancel(t.Context(), asked, r.ID, k.now), fmt.Sprintf("someone else made request %d, so you can't cancel it", r.ID))
	_, err = k.Answer(t.Context(), asked, 999, "yes", k.now)
	wantError(t, err, "there is no request 999")
	_, err = k.Answer(t.Context(), asked, r.ID, " ", k.now)
	wantError(t, err, "the text is empty")
	if err := k.Cancel(t.Context(), nowhere, k.ask(unknown, 0, "pi-1").Requests[0].ID, k.now); err != nil {
		t.Error(err)
	}
}

func TestTheUserAnswersAHeldRequest(t *testing.T) {
	k := newTalk(t)
	r := k.into(Held)
	if open, err := k.OpenRequests(t.Context(), k.id("w1")); err != nil || len(open) != 1 || open[0].State != Held || open[0].Name != "codex-1" {
		t.Errorf("got %+v and %v", open, err)
	}
	if _, err := k.Answer(t.Context(), k.user(), r.ID, "go on", k.now); err != nil {
		t.Fatal(err)
	}
	k.wantThread(k.by("a"), r.Thread, "claude-1 ask: why? [codex-1 answered]", "codex-1 hold: costs money", "user answer: go on")
	if open, err := k.OpenRequests(t.Context(), k.id("w1")); err != nil || len(open) != 0 {
		t.Errorf("got %+v and %v", open, err)
	}
}

// each runs do for every one at the same time.
func each[T any](all []T, do func(T)) {
	var group sync.WaitGroup
	for _, one := range all {
		group.Go(func() { do(one) })
	}
	group.Wait()
}

func TestAtOnce(t *testing.T) {
	k := newTalk(t)
	r := k.one()
	var first atomic.Int32
	count := func(won bool, err error) {
		if err != nil {
			t.Error(err)
		}
		if won {
			first.Add(1)
		}
	}
	if pasted, err := k.MarkPasted(t.Context(), r.ID, 102, 1020, k.now); err != nil || !pasted {
		t.Fatalf("got %v and %v", pasted, err)
	}
	each([]bool{true, false, true, false}, func(hook bool) {
		if hook {
			count(k.MarkDelivered(t.Context(), r.ID, k.now))
		} else {
			count(k.MarkSent(t.Context(), r.ID, k.now))
		}
	})
	if first.Load() != 1 {
		t.Errorf("%d delivered it", first.Load())
	}

	// Two agents answer the same ask, and each of them and the user the same request.
	post := k.ask(k.by("a"), 0, "codex-1,pi-1")
	each([]Caller{k.by("b"), k.by("c")}, func(who Caller) {
		for _, r := range post.Requests {
			if r.Member == who.Member {
				if _, err := k.Answer(t.Context(), who, r.ID, "because", k.now); err != nil {
					t.Error(err)
				}
			}
		}
	})
	k.wantState(post.Requests[0].ID, Answered)
	k.wantState(post.Requests[1].ID, Answered)
	first.Store(0)
	r = k.one()
	each([]Caller{k.by("b"), k.user(), k.unknown()}, func(who Caller) {
		if _, err := k.Answer(t.Context(), who, r.ID, "because", k.now); err == nil {
			first.Add(1)
		}
	})
	if first.Load() != 1 {
		t.Errorf("%d answered it", first.Load())
	}
}

func TestExpiry(t *testing.T) {
	k := newTalk(t)
	asker, asked := k.by("a"), k.by("b")
	r := k.one()
	k.now = time.Unix(r.Expires-1, 0)
	k.refresh(false)
	k.wantState(r.ID, Pending)

	// A late answer is refused, also before the daemon's refresh.
	k.now = k.now.Add(time.Second)
	_, err := k.Answer(t.Context(), asked, r.ID, "late", k.now)
	wantError(t, err, fmt.Sprintf("request %d is already expired, so nothing was saved. Thread t%d still takes a note: say --thread t%d",
		r.ID, r.Thread, r.Thread))
	k.restartDaemon()
	k.refresh(true)
	k.refresh(false)
	k.say(asked, r.Thread, "late")
	k.wantThread(asker, r.Thread, "claude-1 ask: why? [codex-1 expired]",
		fmt.Sprintf("raptorpack note: Request %d to codex-1 expired without an answer.", r.ID), "codex-1 say: late")
	k.deliver(r.ID, false)

	r = k.one()
	k.now = time.Unix(r.Expires, 0)
	if waiting, err := k.Waiting(t.Context(), k.now); err != nil || len(waiting) != 0 {
		t.Errorf("got %+v and %v", waiting, err)
	}
	k.wantState(r.ID, Expired)

	r = k.ask(k.by("d"), 0, "api/codex-1").Requests[0]
	k.now = time.Unix(r.Expires, 0)
	k.refresh(true)
	k.wantThread(k.by("d"), r.Thread, "codex-1 ask: why? [api/codex-1 expired]",
		fmt.Sprintf("raptorpack note: Request %d to codex-1 of another tab expired without an answer.", r.ID))
}

func TestClosedAgent(t *testing.T) {
	k := newTalk(t)
	r, delivered := k.one(), k.into(Delivered)
	closed := func(want bool) {
		t.Helper()
		found, err := k.Requests(t.Context(), k.by("a"), r.ID, delivered.ID)
		if err != nil || len(found) != 2 || found[0].Closed != want || found[1].Closed != want {
			t.Errorf("got %+v and %v", found, err)
		}
	}
	waits := func(want int) {
		t.Helper()
		waiting, err := k.Waiting(t.Context(), k.now)
		if err != nil || len(waiting) != want {
			t.Errorf("got %+v and %v", waiting, err)
		}
	}
	closed(false)
	k.refresh(false)
	waits(1)
	pane := k.panes["b"]
	for range 2 {
		delete(k.panes, "b")
		k.show()
		closed(true)
		waits(0)
		k.panes["b"] = pane
		k.show()
		closed(false)
		waits(1)
	}
	note := "raptorpack note: codex-1 isn't running. Request %d stays open until it expires, in case it comes back."
	k.wantThread(k.by("a"), r.Thread, "claude-1 ask: why? [codex-1 pending]", fmt.Sprintf(note, r.ID))
	k.wantThread(k.by("a"), delivered.Thread, "claude-1 ask: why? [codex-1 delivered]", fmt.Sprintf(note, delivered.ID))

	// Its answer still counts, and one that is away can be asked.
	if _, err := k.Answer(t.Context(), k.by("b"), delivered.ID, "because", k.now); err != nil {
		t.Error(err)
	}
	delete(k.panes, "b")
	k.show()
	k.refresh(false)
	if late := k.one(); !late.Closed || late.State != Pending {
		t.Errorf("got %+v", late)
	}
	k.refresh(true)

	// It comes back after a restart of Rex, and gets both.
	k.work("i2", tab("v1", "api", shell("a", "/x"), shell("b", "/x")))
	waits(0)
	k.work("i2", tab("v1", "api", k.runs("a", "/x", "claude"), k.runs("b", "/x", "codex")))
	waits(2)
}

func TestHubAgentsThatStartOrEnd(t *testing.T) {
	k := newTalk(t)
	run, partner := k.addHub("w1", "agy", Hub, "/x", "agy-1"), k.addHub("w1", "agy", Partner, "/x", "agy-2")
	post := k.ask(k.by("a"), 0, "agy-1,agy-2")
	k.refresh(false)
	k.setPane(run, "h1")
	k.setPane(partner, "h2")
	k.refresh(false)

	k.work("i2", tab("v1", "api", k.runs("a", "/x", "claude")))
	k.refresh(true)
	k.refresh(false)
	k.wantThread(k.by("a"), post.Thread, "claude-1 ask: why? [agy-1 failed] [agy-2 pending]",
		fmt.Sprintf("raptorpack note: Request %d failed: agy-1 ended and won't come back.", post.Requests[0].ID))
	found, err := k.RequestsIn(t.Context(), k.by("a"), post.Thread)
	if err != nil || len(found) != 2 || !found[0].Closed || found[1].Closed {
		t.Errorf("got %+v and %v", found, err)
	}
	k.work("i2", tab("v2", "web"))
	k.refresh(true)
}

func TestDoorbell(t *testing.T) {
	k := newTalk(t)
	b := k.panes["b"]
	r := k.one()
	first := k.ask(k.by("d"), 0, "api/codex-1").Requests[0]
	paste := func(request int64, pid int, want bool) {
		t.Helper()
		if pasted, err := k.MarkPasted(t.Context(), request, pid, int64(pid)*10, k.now); err != nil || pasted != want {
			t.Errorf("got %v and %v", pasted, err)
		}
	}
	send := func(request int64, want bool) {
		t.Helper()
		if first, err := k.MarkSent(t.Context(), request, k.now); err != nil || first != want {
			t.Errorf("got %v and %v", first, err)
		}
	}
	// want has the requests that wait, with + for a pasted line.
	want := func(want string) {
		t.Helper()
		waiting, err := k.Waiting(t.Context(), k.now)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, w := range waiting {
			text := fmt.Sprintf("%d %s from %s for %s in %s: %s", w.ID, w.State, w.From.Name, w.Name, w.To.Block, w.Text)
			if w.Pasted != 0 {
				text += "+"
			}
			got = append(got, text)
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("got %s, want %s", strings.Join(got, ", "), want)
		}
	}
	mine := fmt.Sprintf("%d pending from claude-1 for codex-1 in b: why?", r.ID)
	web := fmt.Sprintf("%d pending from web/codex-1 for codex-1 in b: why?", first.ID)
	want(mine + ", " + web)
	send(r.ID, false) // nothing was pasted
	paste(r.ID, b.PID, true)
	paste(r.ID, b.PID, false)
	k.restartDaemon()
	want(mine + "+, " + web)

	// A new process has no line.
	k.panes["b"] = k.runs("b", "/x", "codex")
	k.show()
	want(mine + ", " + web)
	paste(r.ID, k.panes["b"].PID, true)
	want(mine + "+, " + web)
	send(r.ID, true)
	send(r.ID, false)
	k.wantState(r.ID, Delivered)
	want(web)
	paste(r.ID, 1, false)

	// The hook wins, and the line still needs its Enter.
	paste(first.ID, k.panes["b"].PID, true)
	k.deliver(first.ID, true)
	want(strings.Replace(web, "pending", "delivered", 1) + "+")
	send(first.ID, false)
	want("")

	// One cancelled just before its paste was saved.
	late := k.one()
	if err := k.Cancel(t.Context(), k.by("a"), late.ID, k.now); err != nil {
		t.Fatal(err)
	}
	paste(late.ID, k.panes["b"].PID, true)
	want(fmt.Sprintf("%d cancelled from claude-1 for codex-1 in b: why?+", late.ID))
	send(late.ID, false)
	want("")

	// And one that an earlier process had a line of.
	again := k.one()
	paste(again.ID, k.panes["b"].PID, true)
	k.panes["b"] = k.runs("b", "/x", "codex")
	k.show()
	if err := k.Cancel(t.Context(), k.by("a"), again.ID, k.now); err != nil {
		t.Fatal(err)
	}
	paste(again.ID, k.panes["b"].PID, true)
	want(fmt.Sprintf("%d cancelled from claude-1 for codex-1 in b: why?+", again.ID))
}

func (k *talk) hops(r Request) int {
	k.t.Helper()
	hops, err := strconv.Atoi(k.query(`SELECT hops FROM requests WHERE id = ?`, r.ID))
	if err != nil {
		k.t.Fatal(err)
	}
	return hops
}

func TestHops(t *testing.T) {
	k := newTalk(t)
	hop := func(who, agents string, want int) Request {
		t.Helper()
		r := k.ask(k.by(who), 0, agents).Requests[0]
		if got := k.hops(r); got != want {
			t.Errorf("the ask of %s has %d hops, want %d", who, got, want)
		}
		return r
	}
	first := hop("a", "codex-1", 1)
	hop("b", "pi-1", 1) // codex-1 hasn't seen its request yet
	k.deliver(first.ID, true)
	k.restartDaemon()
	second := hop("b", "pi-1", 2)
	k.deliver(second.ID, true)
	if got := k.hops(k.ask(k.user(), 0, "claude-1").Requests[0]); got != 1 {
		t.Errorf("the user's ask has %d hops", got)
	}
	if got := k.hops(k.ask(k.unknown(), 0, "claude-1").Requests[0]); got != 3 {
		t.Errorf("an unknown ask has %d hops", got)
	}
	third := hop("c", "web/agy-1", 3)
	k.deliver(third.ID, true)
	before := k.rows()
	_, err := k.Ask(t.Context(), k.by("e"), 0, []string{"codex-1"}, "why?", k.now)
	wantError(t, err, "an ask can lead to another one, but only 3 in a row: answer the open request first")
	if after := k.rows(); after != before {
		t.Errorf("there are %s rows after %s", after, before)
	}
	if _, err := k.Answer(t.Context(), k.by("e"), third.ID, "because", k.now); err != nil {
		t.Fatal(err)
	}
	hop("e", "codex-1", 1)
}

func TestRequestLimits(t *testing.T) {
	k := newTalk(t)
	ask := func(who Caller, agents string, want string) {
		t.Helper()
		before := k.rows()
		_, err := k.Ask(t.Context(), who, 0, strings.Split(agents, ","), "why?", k.now)
		if want == "" {
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		wantError(t, err, want)
		if after := k.rows(); after != before {
			t.Errorf("there are %s rows after %s", after, before)
		}
	}
	other := func(who Caller) string {
		if who.Author == Agent {
			return "web/codex-1,web/agy-1"
		}
		return "codex-1,pi-1"
	}
	for _, who := range []Caller{k.by("a"), k.user(), k.unknown()} {
		for range 9 {
			ask(who, other(who), "")
		}
		ask(who, "pi-1", "")
		ask(who, other(who), "at most 20 requests can be open at once, and you have 19: wait for answers or cancel some")
		ask(who, "pi-1", "")
	}
	ask(k.by("b"), "pi-1", "")
	ask(Caller{Author: Unknown, Tab: k.id("w2")}, "agy-1", "")

	// Those that are answered don't count as open, but still as new.
	user := k.user()
	clear := func() {
		t.Helper()
		open, err := k.OpenRequests(t.Context(), k.id("w1"))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range open {
			if r.From.Author == User {
				if err := k.Cancel(t.Context(), user, r.ID, k.now); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	clear()
	k.restartDaemon()
	for range 5 {
		ask(user, "codex-1,pi-1", "")
	}
	full := "at most 30 requests a minute, and you made 30: try again in a minute"
	ask(user, "pi-1", full)
	k.now = k.now.Add(59 * time.Second)
	ask(user, "pi-1", full)
	k.now = k.now.Add(time.Second)
	ask(user, "pi-1", "")
}

func TestPostLimit(t *testing.T) {
	k := newTalk(t)
	long := strings.Repeat("ü", 100_000)
	post := k.say(k.by("a"), 0, long)
	if post.Text != long {
		t.Errorf("the post has %d bytes", len(post.Text))
	}
	refused := "the text has 200001 bytes, and a post can have 200000 at most"
	long += "x"
	r := k.one()
	before := k.rows()
	_, err := k.Say(t.Context(), k.by("a"), post.Thread, long, k.now)
	wantError(t, err, refused)
	_, err = k.Ask(t.Context(), k.by("a"), 0, []string{"codex-1"}, long, k.now)
	wantError(t, err, refused)
	_, err = k.Answer(t.Context(), k.by("b"), r.ID, long, k.now)
	wantError(t, err, refused)
	_, err = k.Hold(t.Context(), k.by("b"), r.ID, long, k.now)
	wantError(t, err, refused)
	if after := k.rows(); after != before {
		t.Errorf("there are %s rows after %s", after, before)
	}
}

func TestWakeups(t *testing.T) {
	k := newTalk(t)
	wake := func(block string, want bool) {
		t.Helper()
		if ok, err := k.Wake(t.Context(), k.by(block).Member, k.now); err != nil || ok != want {
			t.Errorf("got %v and %v for %s", ok, err, block)
		}
	}
	for range 30 {
		wake("a", true)
	}
	wake("a", false)
	wake("b", true)
	k.restartDaemon()
	k.now = k.now.Add(time.Hour - time.Second)
	wake("a", false)
	k.now = k.now.Add(time.Second)
	wake("a", true)
}
