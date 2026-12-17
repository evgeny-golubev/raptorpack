package hub

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
)

func (d *runsTrial) wanted(instance string) string {
	d.t.Helper()
	all, err := d.Wanted(d.ctx, instance)
	d.must(err)
	ids := ""
	for _, run := range all {
		ids += run.ID + " "
	}
	return ids
}

func TestWanted(t *testing.T) {
	d := newRunsTrial(t)
	ends := func(id string, mode Mode, status Status, tab int64) {
		t.Helper()
		d.add(id, mode, func(r *Run) { r.Tab = tab })
		d.end(id, status)
	}
	ends("long-ago", Partner, Stopped, 1)
	ends("by-hub-long-ago", Partner, Stopped, 1)
	d.must(d.Stop(d.ctx, "by-hub-long-ago", d.at))
	d.judge("i1", 15, "long-ago", ByUser, true)

	ends("just-before", Partner, Stopped, 1)
	ends("by-hub", Partner, Stopped, 1)
	d.must(d.Stop(d.ctx, "by-hub", d.at))
	d.judge("i1", 8, "just-before", ByUser, false)
	ends("by-rex", Partner, Stopped, 1)
	ends("interactive", Interactive, Stopped, 1)
	ends("oneshot", Oneshot, Stopped, 1)
	ends("done", Partner, Done, 1)
	ends("failed", Partner, Failed, 1)
	ends("no-tab-yet", Partner, Stopped, 2)
	ends("closed-tab", Partner, Stopped, 3)
	d.add("open", Partner, nil)

	if got := d.wanted("i1"); got != "" {
		t.Errorf("without a restart: %s", got)
	}
	d.judge("i2", 60, "by-rex", ByRex, false)
	if got := d.wanted("i2"); got != "" {
		t.Errorf("before the tabs are back: %s", got)
	}
	d.sql(`UPDATE tabs SET instance_id = 'i2' WHERE id = 1`)
	d.sql(`UPDATE tabs SET ended_at = 5, closed = 1 WHERE id = 3`)
	if got := d.wanted("i2"); got != "just-before by-rex " {
		t.Errorf("wanted: %s", got)
	}
	d.sql(`UPDATE tabs SET instance_id = 'i2'`)
	if got := d.wanted("i2"); got != "just-before by-rex no-tab-yet " {
		t.Errorf("with every tab back: %s", got)
	}
}

func TestClaim(t *testing.T) {
	d := newRunsTrial(t)
	d.add("pi-1", Partner, func(r *Run) { r.Task = "x" })
	d.must(d.SetPane(d.ctx, "pi-1", "b1"))
	d.must(d.SetDock(d.ctx, "pi-1", Dock{"left", 30}))
	d.must(d.SetResume(d.ctx, "pi-1", []string{"pi", "--session", "/s"}))
	before := d.get("pi-1")
	code := 129
	if _, err := d.End(d.ctx, "pi-1", End{Status: Stopped, At: d.at.Unix(), Code: &code}); err != nil {
		t.Fatal(err)
	}
	d.judge("i1", 1, "pi-1", ByUser, false)
	d.sql(`UPDATE tabs SET instance_id = 'i2'`)
	records := []string{"pi-1.exit", ".pi-1.exit.tmp"}

	// Nothing is claimed while the old record could be taken for the new one's.
	stuck := filepath.Join(d.dir, records[0])
	d.must(os.MkdirAll(filepath.Join(stuck, "x"), 0o700))
	if err := d.Claim(d.ctx, "pi-1", "i2", d.at); err == nil || d.wanted("i2") != "pi-1 " {
		t.Errorf("a record that can't be deleted gives %v, and then wanted are %q", err, d.wanted("i2"))
	}
	d.must(os.RemoveAll(stuck))
	for _, name := range records {
		d.put(name, "stopped 129 5\n")
	}
	d.at = d.at.Add(time.Minute)
	d.must(d.Claim(d.ctx, "pi-1", "i2", d.at))
	for _, name := range records {
		if _, err := os.Stat(filepath.Join(d.dir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d.judge("i2", 60, "pi-1", ByRex, false) // its name still waits
	if got := d.get("pi-1"); got.Status != Stopped || got.Instance != "i2" || got.Block != "" || got.Error != notHeard {
		t.Errorf("claimed: %+v", got)
	}
	if got := d.wanted("i2"); got != "" {
		t.Errorf("wanted twice: %s", got)
	}
	d.sql(`UPDATE tabs SET instance_id = 'i3'`)
	if got := d.wanted("i3"); got != "pi-1 " {
		t.Errorf("after one more restart: %q", got)
	}

	d.must(d.Reopened(d.ctx, "pi-1", "b2"))
	want := before
	want.Block, want.Instance, want.RexSeen = "b2", "i2", d.at.Unix()
	if got := d.get("pi-1"); got != want {
		t.Errorf("reopened it is\n%+v\nwant\n%+v", got, want)
	}
	d.end("pi-1", Failed)
}

func TestArgvAgain(t *testing.T) {
	d := newRunsTrial(t)
	for _, c := range []struct {
		kind   agent.Kind
		resume []string
		args   string
		want   []string // without a session the task and the how-to come last
	}{
		{agent.Claude, []string{"claude", "--resume", "s"}, "--x y", []string{"claude", "--resume", "s", "--x", "y"}},
		{agent.Codex, []string{"codex", "resume", "s"}, "--x", []string{"codex", "resume", "s", "--x"}},
		{agent.Agy, []string{"agy", "--conversation", "s"}, "", []string{"agy", "--conversation", "s"}},
		{agent.Codex, nil, "--x y", []string{"codex", "--no-daemon", "-m", "m", "--x", "y", "--"}},
		{agent.Claude, nil, "", []string{"claude", "--model", "m"}},
	} {
		id := fmt.Sprintf("%s-%d", c.kind, len(c.want))
		d.add(id, Partner, func(r *Run) { r.Agent, r.Task, r.Model, r.Args = c.kind, "do it", "m", c.args })
		d.must(d.SetResume(d.ctx, id, c.resume))
		run := d.get(id)
		want := c.want
		if c.resume == nil {
			want = append(want, FirstPrompt("do it", run.Name, "/bin/raptorpack"))
		}
		if got, err := run.ArgvAgain("/bin/raptorpack"); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q and %v, want %q", id, got, err, want)
		}
		d.must(d.SetResume(d.ctx, id, nil))
		if got := d.get(id).Resume; got != "" {
			t.Errorf("%s still resumes with %s", id, got)
		}
	}
}

func TestFollow(t *testing.T) {
	d := newRunsTrial(t)
	d.add("opener", Interactive, nil)
	d.add("pi-1", Partner, func(r *Run) { r.Opener, r.OpenerBlock = 1, "b1" })
	d.must(d.SetPane(d.ctx, "pi-1", "b2"))
	before := d.get("pi-1")
	want := func(what string, tab, member int64, opener string) {
		t.Helper()
		d.must(d.Follow(context.Background()))
		want := before
		want.Tab, want.Member, want.OpenerBlock = tab, member, opener
		want.Window = map[int64]string{1: "w1", 2: "w2"}[tab]
		if got := d.get("pi-1"); got != want {
			t.Errorf("%s: the run is\n%+v\nwant\n%+v", what, got, want)
		}
	}
	want("nobody is here", 1, 2, "b1")
	d.sql(`UPDATE members SET state = 'here', block_id = 'b' || id WHERE id IN (1, 2)`)
	want("as before", 1, 2, "b1")
	d.sql(`UPDATE members SET block_id = 'b9' WHERE id = 1`)
	want("the opener is back in another pane", 1, 2, "b9")
	d.sql(`UPDATE members SET state = 'away' WHERE id IN (1, 2)`)
	want("the opener is away", 1, 2, "b9")
	d.sql(`INSERT INTO members (id, tab_id, agent, number, role, state, block_id) VALUES (3, 2, 'pi', 2, 'partner', 'here', 'b2')`)
	want("moved to another tab", 2, 3, "b9")
}
