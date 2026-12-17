package threads

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/store"
)

type world struct {
	*Threads
	t    *testing.T
	path string
	now  time.Time
	pid  int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, path: filepath.Join(t.TempDir(), "raptorpack.db"), now: time.Unix(1_800_000_000, 0), pid: 100}
	w.open()
	return w
}

func (w *world) open() {
	w.t.Helper()
	s, err := store.Open(w.t.Context(), w.path)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = s.Close() })
	w.Threads = New(s)
}

// restartDaemon opens the database again.
func (w *world) restartDaemon() {
	w.t.Helper()
	if err := w.store.Close(); err != nil {
		w.t.Fatal(err)
	}
	w.open()
}

func shell(id, folder string) SeenPane { return SeenPane{ID: id, Folder: folder} }

// runs gives a pane with a new process of this agent.
func (w *world) runs(id, folder, agent string) SeenPane {
	w.pid++
	return SeenPane{ID: id, Folder: folder, Agent: agent, PID: w.pid, Started: int64(w.pid) * 10}
}

func hub(p SeenPane) SeenPane {
	p.Hub = true
	return p
}

func tab(id, label string, panes ...SeenPane) SeenTab {
	return SeenTab{ID: id, Label: label, Panes: panes}
}

func session(id, label string, tabs ...SeenTab) []SeenTab {
	for i := range tabs {
		tabs[i].SessionID, tabs[i].Session, tabs[i].Position = id, label, i+1
	}
	return tabs
}

func (w *world) sync(instance string, sessions ...[]SeenTab) {
	w.t.Helper()
	seen := Seen{Connected: true, Instance: instance}
	for _, tabs := range sessions {
		seen.Tabs = append(seen.Tabs, tabs...)
	}
	w.now = w.now.Add(time.Second)
	if err := w.Sync(w.t.Context(), seen, w.now); err != nil {
		w.t.Fatal(err)
	}
}

// work is a sync of one session called work.
func (w *world) work(instance string, tabs ...SeenTab) {
	w.t.Helper()
	w.sync(instance, session("s-"+instance, "work", tabs...))
}

// id is our ID of an open tab, or 0.
func (w *world) id(window string) int64 {
	w.t.Helper()
	found, err := w.TabOf(w.t.Context(), window)
	if err != nil {
		w.t.Fatal(err)
	}
	return found.ID
}

func (w *world) sameTab(window string, id int64) {
	w.t.Helper()
	if got := w.id(window); got != id || id == 0 {
		w.t.Errorf("%s is the tab %d, want %d", window, got, id)
	}
}

// want compares a tab's members, such as "b1=claude-1 b2=codex-1:partner", with
// those that are away in brackets.
func (w *world) want(window, want string) {
	w.t.Helper()
	members, err := w.Members(w.t.Context(), w.id(window))
	if err != nil {
		w.t.Fatal(err)
	}
	var got []string
	for _, m := range members {
		text := m.Name
		if m.State == Here {
			text = m.Block + "=" + text
		}
		if m.Role != Plain {
			text += ":" + string(m.Role)
		}
		if m.State == Away {
			text = "(" + text + ")"
		}
		got = append(got, text)
	}
	if text := strings.Join(got, " "); text != want {
		w.t.Errorf("%s has %q, want %q", window, text, want)
	}
}

func (w *world) addHub(window, agent string, role Role, folder, name string) int64 {
	w.t.Helper()
	m, err := w.AddHub(w.t.Context(), w.id(window), agent, role, folder)
	if err != nil {
		w.t.Fatal(err)
	}
	if m.Name != name || m.State != Away || m.Role != role {
		w.t.Errorf("got %+v, want %s", m, name)
	}
	return m.ID
}

func (w *world) setPane(member int64, block string) {
	w.t.Helper()
	if err := w.SetPane(w.t.Context(), member, block); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) find(own int64, address string) (Member, error) {
	var found Member
	err := w.store.Tx(w.t.Context(), func(tx *sql.Tx) (err error) {
		found, err = findMember(w.t.Context(), tx, own, address)
		return err
	})
	return found, err
}

func (w *world) query(query string, args ...any) string {
	w.t.Helper()
	var value string
	err := w.store.Tx(w.t.Context(), func(tx *sql.Tx) error { return tx.QueryRow(query, args...).Scan(&value) })
	if err != nil {
		w.t.Fatalf("%v in %s", err, query)
	}
	return value
}

func TestNames(t *testing.T) {
	w := newWorld(t)
	b1, b2 := w.runs("b1", "/a", "claude"), w.runs("b2", "/a", "claude")
	w.work("i1", tab("w1", "api", b1, shell("b2", "/a"), hub(w.runs("h", "/a", "codex"))))
	w.want("w1", "b1=claude-1")
	m, err := w.MemberIn(t.Context(), "b1")
	if err != nil || m.Name != "claude-1" || m.Tab != w.id("w1") || m.PID != b1.PID || m.Started != b1.Started || m.Folder != "/a" {
		t.Errorf("got %+v and %v", m, err)
	}
	if m, err := w.MemberIn(t.Context(), "b2"); err != nil || m != (Member{}) {
		t.Errorf("got %+v and %v for a shell", m, err)
	}

	w.work("i1", tab("w1", "api", b1, b2))
	w.want("w1", "b1=claude-1 b2=claude-2")
	w.work("i1", tab("w1", "api", shell("b2", "/a")))
	w.want("w1", "(claude-1) (claude-2)")
	w.work("i1", tab("w1", "api", shell("b2", "/a"), w.runs("b3", "/a", "claude")))
	w.want("w1", "(claude-1) (claude-2) b3=claude-3")

	// It starts again where it was.
	w.work("i1", tab("w1", "api", w.runs("b2", "/b", "claude"), w.runs("b3", "/a", "claude")))
	w.want("w1", "(claude-1) b2=claude-2 b3=claude-3")

	// Another agent takes over the pane.
	w.work("i1", tab("w1", "api", w.runs("b2", "/b", "codex"), w.runs("b3", "/a", "claude")))
	w.want("w1", "(claude-1) (claude-2) b3=claude-3 b2=codex-1")
	w.work("i1", tab("w1", "api", w.runs("b2", "/b", "claude"), w.runs("b3", "/a", "claude")))
	w.want("w1", "(claude-1) b2=claude-2 b3=claude-3 (codex-1)")
}

func TestMovedPanes(t *testing.T) {
	w := newWorld(t)
	a, b := w.runs("a", "/x", "claude"), w.runs("b", "/x", "claude")
	w.work("i1", tab("w1", "api", a), tab("w2", "web", b))
	w.work("i1", tab("w1", "api", b), tab("w2", "web", a))
	w.want("w1", "(claude-1) b=claude-2")
	w.want("w2", "(claude-1) a=claude-2")
	w.work("i1", tab("w1", "api", a), tab("w2", "web", b))
	w.want("w1", "a=claude-1 (claude-2)")
	w.want("w2", "b=claude-1 (claude-2)")

	// The tab goes with its last pane.
	w.work("i1", tab("w1", "api", a, b))
	w.want("w1", "a=claude-1 b=claude-2")
	if w.id("w2") != 0 {
		t.Error("w2 is still open")
	}
}

func TestHubAgents(t *testing.T) {
	w := newWorld(t)
	b, h1, h2 := w.runs("b", "/a", "claude"), hub(w.runs("h1", "/a", "codex")), hub(w.runs("h2", "/a", "codex"))
	w.work("i1", tab("w1", "api", b))
	partner := w.addHub("w1", "codex", Partner, "/a", "codex-1")
	w.want("w1", "b=claude-1 (codex-1:partner)")
	w.work("i1", tab("w1", "api", b, h1))
	w.want("w1", "b=claude-1 (codex-1:partner)")
	w.setPane(partner, "h1")
	starting := h1
	starting.Agent, starting.PID, starting.Unknown = "", 0, true
	w.work("i1", tab("w1", "api", b, starting))
	w.want("w1", "b=claude-1 (codex-1:partner)")
	w.work("i1", tab("w1", "api", b, h1, h2))
	w.want("w1", "b=claude-1 h1=codex-1:partner") // h2 is a oneshot

	// It stays as long as its pane.
	w.work("i1", tab("w1", "api", b, hub(shell("h1", "/a"))))
	w.want("w1", "b=claude-1 h1=codex-1:partner")
	w.work("i1", tab("w1", "api", b), tab("w2", "web", h1))
	w.want("w1", "b=claude-1 (codex-1:partner)")
	w.want("w2", "h1=codex-1:partner")
	w.work("i1", tab("w1", "api", b, h1), tab("w2", "web"))
	w.want("w1", "b=claude-1 h1=codex-1:partner")
	w.want("w2", "(codex-1:partner)")
	w.work("i1", tab("w1", "api", b))
	w.want("w1", "b=claude-1 (codex-1:partner)")

	// A new run never takes a name, and neither does a plain agent that of a run.
	w.addHub("w1", "codex", Hub, "/a", "codex-2")
	w.work("i1", tab("w1", "api", b, w.runs("c", "/a", "codex")))
	w.want("w1", "b=claude-1 (codex-1:partner) (codex-2:hub) c=codex-3")
	m, err := w.MemberIn(t.Context(), "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetPane(t.Context(), m.ID, "x"); err == nil {
		t.Error("a plain agent got a pane")
	}
}

func TestRestartWithNewPanes(t *testing.T) {
	w := newWorld(t)
	w.work("i1",
		tab("w1", "api", w.runs("a1", "/x", "claude")),
		tab("w2", "api", w.runs("a2", "/y", "claude")),
		tab("w3", "Window 1a2b", w.runs("a3", "/z", "codex")))
	x, y, z := w.id("w1"), w.id("w2"), w.id("w3")
	w.sync("i1")
	if w.id("w1") != 0 {
		t.Error("the tab of a session that ended is open")
	}
	shells := []SeenTab{
		tab("v1", "Window 9f9f", shell("n1", "/z")), tab("v2", "api", shell("n2", "/y")), tab("v3", "api", shell("n3", "/x")),
	}
	w.work("i2", shells...)
	w.sameTab("v3", x)
	w.sameTab("v2", y)
	w.sameTab("v1", z)
	w.want("v3", "(claude-1)")
	shells[2].Panes = []SeenPane{w.runs("n4", "/q", "claude"), w.runs("n3", "/x", "claude")}
	w.work("i2", shells...)
	w.want("v3", "n3=claude-1 n4=claude-2")

	// A name that nobody took waits through one more restart.
	w.work("i3", tab("u1", "Window 1", shell("m1", "/z")))
	w.sameTab("u1", z)
	w.work("i3", tab("u1", "Window 1", w.runs("m1", "/other", "codex")))
	w.want("u1", "m1=codex-1")

	// But a name whose agent ended before the restart isn't for another pane.
	w.work("i3", tab("u1", "Window 1", shell("m2", "/z"), w.runs("m3", "/z", "pi")))
	w.work("i4", tab("t1", "Window 2", w.runs("k1", "/z", "codex")))
	w.sameTab("t1", z)
	w.want("t1", "(codex-1) (pi-1) k1=codex-2")
}

func TestRestartWithTheSamePanes(t *testing.T) {
	w := newWorld(t)
	w.work("i1",
		tab("w1", "api", w.runs("a1", "/x", "claude"), w.runs("a2", "/x", "claude")),
		tab("w2", "api", w.runs("b1", "/x", "claude")),
		tab("w3", "web", w.runs("c1", "/x", "claude")))
	x, y, z := w.id("w1"), w.id("w2"), w.id("w3")

	// The order, the window IDs and the labels say less than the panes.
	w.work("i2", tab("w3", "api", shell("b1", "")), tab("w2", "new", shell("c1", "")), tab("w1", "api", shell("a1", ""), shell("a2", "")))
	w.sameTab("w1", x)
	w.sameTab("w3", y)
	w.sameTab("w2", z)

	// A new agent doesn't take the name of one whose pane came back.
	w.work("i2", tab("w1", "api", w.runs("n", "/x", "claude"), shell("a1", "/x"), w.runs("a2", "/q", "claude")))
	w.want("w1", "(claude-1) a2=claude-2 n=claude-3")
	w.work("i2", tab("w1", "api", w.runs("a1", "/x", "claude")))
	w.want("w1", "a1=claude-1 (claude-2) (claude-3)")

	// All at once, while the daemon was down, and a pane is in another tab now.
	w.restartDaemon()
	w.work("i3", tab("w9", "other", w.runs("a1", "/x", "claude")), tab("w1", "api"))
	w.sameTab("w9", x)
	w.want("w9", "a1=claude-1 (claude-2) (claude-3)")
	w.want("w1", "")
}

// A pane that is here in a tab that nothing matches can be in a new tab.
func TestRestartWithAPaneElsewhere(t *testing.T) {
	w := newWorld(t)
	w.work("i1", tab("w1", "api", w.runs("a", "/x", "claude"), w.runs("b", "/x", "claude"), w.runs("c", "/x", "claude")))
	x := w.id("w1")
	w.work("i2", tab("v1", "api", w.runs("a", "/x", "claude"), w.runs("b", "/x", "claude")), tab("v2", "web", w.runs("c", "/x", "claude")))
	w.sameTab("v1", x)
	w.want("v1", "a=claude-1 b=claude-2 (claude-3)")
	w.want("v2", "c=claude-1")
}

func TestTwins(t *testing.T) {
	w := newWorld(t)
	w.work("i1", tab("w1", "api", shell("a1", "/x")), tab("w2", "api", shell("a2", "/x")))
	x, y := w.id("w1"), w.id("w2")
	if x == y {
		t.Error("two tabs are one")
	}
	play := session("s3", "play", tab("p1", "api"))
	again := session("s2", "work", tab("v1", "api", shell("a1", "/x")), tab("v2", "api", shell("a2", "/x")))
	w.sync("i2", play, again)
	w.sameTab("v1", x)
	w.sameTab("v2", y)
	if p := w.id("p1"); p == x || p == y {
		t.Error("a tab of another session was taken")
	}

	// A window ID that comes back after a restart says nothing.
	w.work("i3", tab("v2", "api", shell("a1", "/x")), tab("v1", "api", shell("a2", "/x")))
	w.sameTab("v2", x)
	w.sameTab("v1", y)

	// A tab without a folder yet leaves the tab that fits another one better.
	w = newWorld(t)
	w.work("i1", tab("w1", "api", w.runs("a1", "/y", "claude")), tab("w2", "api", w.runs("a2", "/x", "claude")))
	x, y = w.id("w1"), w.id("w2")
	w.work("i2", tab("v1", "api"), tab("v2", "api", shell("n1", "/y")))
	w.sameTab("v2", x)
	w.sameTab("v1", y)
}

func TestClosedTabs(t *testing.T) {
	w := newWorld(t)
	first := tab("w1", "api", w.runs("a1", "/x", "claude"))
	second := tab("w2", "api", shell("a2", "/x"))
	w.work("i1", first, second)
	x, y := w.id("w1"), w.id("w2")
	w.work("i1", second)
	if got := w.query(`SELECT ended_at || ' ' || closed FROM tabs WHERE id = ?`, x); got != "1800000002 1" {
		t.Errorf("a closed tab has %q", got)
	}
	w.work("i1", second, tab("w3", "api", shell("a3", "/x")))
	if w.id("w3") == x {
		t.Error("a new tab took a closed one")
	}

	// Rex can bring a closed tab back itself.
	w.work("i1", first, second)
	w.sameTab("w1", x)
	w.want("w1", "a1=claude-1")

	w.work("i1", second)
	w.work("i2", tab("v1", "api", shell("a2", "/x")), tab("v2", "api", shell("a1", "/x")))
	w.sameTab("v1", y)
	if w.id("v2") == x {
		t.Error("a new tab took one that was closed before the restart")
	}
}

func TestPartnerAfterARestart(t *testing.T) {
	w := newWorld(t)
	a := w.runs("a", "/x", "claude")
	w.work("i1", tab("w1", "api", a))
	partner, run := w.addHub("w1", "claude", Partner, "/x", "claude-2"), w.addHub("w1", "claude", Hub, "/x", "claude-3")
	w.setPane(partner, "h")
	w.setPane(run, "g")
	w.work("i1", tab("w1", "api", a, hub(w.runs("h", "/x", "claude")), hub(w.runs("g", "/x", "claude"))))
	w.want("w1", "a=claude-1 h=claude-2:partner g=claude-3:hub")

	// The old panes are shells now.
	left := []SeenPane{hub(shell("h", "/x")), hub(shell("g", "/x"))}
	w.work("i2", tab("v1", "api", append(left, w.runs("n1", "/x", "claude"), w.runs("n2", "/x", "claude"))...))
	w.want("v1", "n1=claude-1 (claude-2:partner) n2=claude-4")
	if err := w.SetPane(t.Context(), run, "n3"); err == nil {
		t.Error("a Hub run came back")
	}
	w.addHub("v1", "claude", Partner, "/x", "claude-5")
	w.setPane(partner, "n3")
	w.work("i2", tab("v1", "api", w.runs("n1", "/x", "claude"), hub(w.runs("n3", "/x", "claude"))))
	w.want("v1", "n1=claude-1 n3=claude-2:partner (claude-4) (claude-5:partner)")
}

func TestUnknownEndsNothing(t *testing.T) {
	w := newWorld(t)
	b := w.runs("b", "/a", "claude")
	w.work("i1", tab("w1", "api", b))
	for _, seen := range []Seen{{}, {Instance: "i1"}, {Instance: "i2"}} {
		if err := w.Sync(t.Context(), seen, w.now); err != nil {
			t.Fatal(err)
		}
		w.want("w1", "b=claude-1")
	}
	w.work("i1", tab("w1", "api", SeenPane{ID: "b", Unknown: true}, SeenPane{ID: "c", Agent: "pi", Unknown: true}))
	w.want("w1", "b=claude-1")
	if m, err := w.MemberIn(t.Context(), "b"); err != nil || m.PID != b.PID || m.Folder != "/a" {
		t.Errorf("got %+v and %v", m, err)
	}

	// Rex comes back step by step.
	w.sync("i2")
	w.work("i2", tab("v1", "api"))
	w.work("i2", tab("v1", "api", SeenPane{ID: "b", Unknown: true}))
	w.want("v1", "(claude-1)")
	w.work("i2", tab("v1", "api", w.runs("b", "/a", "claude")))
	w.want("v1", "b=claude-1")
}

func TestNothingChanged(t *testing.T) {
	w := newWorld(t)
	tabs := []SeenTab{
		tab("w1", "api", w.runs("a", "/x", "claude"), w.runs("b", "/x", "pi"), hub(w.runs("h", "/x", "pi"))), tab("w2", "Window 12"),
	}
	w.work("i1", tabs...)
	w.work("i1", tabs[0])
	x := w.id("w1")
	before := w.query("SELECT total_changes()")
	w.work("i1", tabs[0])
	if after := w.query("SELECT total_changes()"); after != before {
		t.Errorf("the same picture made the changes %s to %s", before, after)
	}

	w.restartDaemon()
	before = w.query("SELECT total_changes()")
	w.work("i1", tabs[0])
	if after := w.query("SELECT total_changes()"); after != before {
		t.Errorf("a restart of the daemon made the changes %s to %s", before, after)
	}

	tabs[0].Label = "backend"
	w.work("i1", tabs[0])
	w.sameTab("w1", x)
	w.want("w1", "a=claude-1 b=pi-1")
	if found, err := w.FindTab(t.Context(), "backend"); err != nil || found.ID != x {
		t.Errorf("got %+v and %v", found, err)
	}
}

// asked is the agent that gets the request now.
func (w *world) asked(want string) {
	w.t.Helper()
	got := w.query(`SELECT coalesce(max(m.name || ' in ' || m.block_id || ' ' || m.pid), 'nobody')
		FROM requests r JOIN members m ON m.id = r.member_id AND m.state = 'here' WHERE r.state = 'pending'`)
	if got != want {
		w.t.Errorf("the request is for %s, want %s", got, want)
	}
}

func TestRequestReachesItsAgent(t *testing.T) {
	w := newWorld(t)
	asker := w.runs("a", "/a", "claude")
	w.work("i1", tab("w1", "api", asker, w.runs("b", "/x", "claude")))
	m, err := w.find(w.id("w1"), "claude-2")
	if err != nil {
		t.Fatal(err)
	}
	err = w.store.Tx(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO threads (tab_id) VALUES (?1);
			INSERT INTO posts (thread_id, author, kind, text, created_at) VALUES (1, 'user', 'ask', 'why?', 1);
			INSERT INTO requests (post_id, member_id, changed_at, hops, expires_at) VALUES (1, ?2, 1, 1, 1)`, m.Tab, m.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	w.asked("claude-2 in b 102")

	w.work("i1", tab("w1", "api", asker, w.runs("b", "/x", "claude"))) // at once
	w.asked("claude-2 in b 103")
	w.work("i1", tab("w1", "api", asker, shell("b", "/x"), w.runs("c", "/x", "claude")))
	w.asked("nobody")
	w.work("i1", tab("w1", "api", asker, w.runs("b", "/x", "codex"), w.runs("c", "/x", "claude")))
	w.asked("nobody")
	w.work("i1", tab("w1", "api", asker, w.runs("b", "/x", "claude")))
	w.asked("claude-2 in b 107")

	w.restartDaemon()
	w.asked("claude-2 in b 107")
	w.work("i2", tab("v1", "api", shell("a", "/a"), shell("b", "/x")))
	w.asked("nobody")
	w.work("i2", tab("v1", "api", shell("a", "/a"), w.runs("b", "/x", "claude")))
	w.asked("claude-2 in b 108")

	// With new panes the folder tells, and the name that comes first doesn't count.
	w.work("i3", tab("u1", "api", w.runs("n1", "/x", "claude"), w.runs("n2", "/a", "claude")))
	w.asked("claude-2 in n1 109")
	w.want("u1", "n2=claude-1 n1=claude-2 (claude-3) (codex-1)")
}

func TestAddresses(t *testing.T) {
	w := newWorld(t)
	if _, err := w.FindTab(t.Context(), "api"); err == nil || err.Error() != "no tab is known yet" {
		t.Errorf("got the error %v", err)
	}
	gone := tab("w9", "old", w.runs("i", "/x", "claude"))
	work := session("s1", "work",
		tab("w1", "api", w.runs("a", "/x", "claude")),
		tab("w2", "feat/web", w.runs("b", "/x", "codex"), w.runs("c", "/x", "pi")),
		tab("w3", "twin"), tab("w4", "twin"), gone)
	play := session("s2", "play",
		tab("p1", "api", w.runs("d", "/x", "codex")), tab("p2", "work/api", w.runs("e", "/x", "agy")))
	w.sync("i1", work, play)
	w.sync("i1", work[:4], play)
	w.sync("i1", session("s1", "work", tab("w1", "api", shell("a", "/x")), work[1], work[2], work[3]), play)

	for address, window := range map[string]string{
		"work/api": "w1", "play/api": "p1", "feat/web": "w2", "work/feat/web": "w2", "play/work/api": "p2",
	} {
		found, err := w.FindTab(t.Context(), address)
		if err != nil || found.RexID != window {
			t.Errorf("%s is %+v and %v", address, found, err)
		}
		if again, err := w.FindTab(t.Context(), found.Address); err != nil || again != found {
			t.Errorf("%s gives %+v and %v", found.Address, again, err)
		}
	}
	all := `"feat/web", "play/api", "play/work/api", "work/api", "work/twin"`
	for address, want := range map[string]string{
		"api":       `2 tabs are called "api": "play/api", "work/api"`,
		"twin":      `2 tabs are called "work/twin", so one needs another label`,
		"work/twin": `2 tabs are called "work/twin", so one needs another label`,
		"old":       `no tab "old", only ` + all,
		"":          `no tab "", only ` + all,
	} {
		if _, err := w.FindTab(t.Context(), address); err == nil || err.Error() != want {
			t.Errorf("%q gives the error %v", address, err)
		}
	}

	own := w.id("w2")
	for address, block := range map[string]string{
		"codex-1": "b", "pi-1": "c", "play/api/codex-1": "d", "play/work/api/agy-1": "e", "feat/web/pi-1": "c", "work/api/claude-1": "a",
	} {
		if m, err := w.find(own, address); err != nil || m.Block != block {
			t.Errorf("%s is %+v and %v", address, m, err)
		}
	}
	for address, want := range map[string]string{
		"codex-2":           `no agent "codex-2" in this tab, only codex-1, pi-1`,
		"play/api/claude-1": `no agent "claude-1" in the tab "play/api", only codex-1`,
		"work/api/pi-1":     `no agent "pi-1" in the tab "work/api", which has none now`,
		"api/codex-1":       `2 tabs are called "api": "play/api", "work/api"`,
		"nowhere/codex-1":   `no tab "nowhere", only ` + all,
	} {
		if _, err := w.find(own, address); err == nil || err.Error() != want {
			t.Errorf("%q gives the error %v", address, err)
		}
	}
}
