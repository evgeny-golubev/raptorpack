package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
)

func TestOpenCommand(t *testing.T) {
	for _, c := range []struct {
		name, binary, rpHome, home string
		want                       []string
	}{
		{"normal", "/opt/homebrew/bin/raptorpack", "", "/Users/me", []string{"/opt/homebrew/bin/raptorpack", "pane", "session"}},
		{"moved", "/bin/raptorpack", "/tmp/trial", "/tmp/h", []string{
			"/usr/bin/env", "RAPTORPACK_HOME=/tmp/trial", "HOME=/tmp/h", "/bin/raptorpack", "pane", "session",
		}},
		{"no HOME", "/bin/raptorpack", "/tmp/trial", "", []string{
			"/usr/bin/env", "RAPTORPACK_HOME=/tmp/trial", "/bin/raptorpack", "pane", "session",
		}},
		{"spaces", "/Users/me/My Tools/raptorpack", "/tmp/my trial", "/tmp/my h", []string{
			"/usr/bin/env", "RAPTORPACK_HOME=/tmp/my trial", "HOME=/tmp/my h", "/Users/me/My Tools/raptorpack", "pane", "session",
		}},
	} {
		if got := openCommand(c.binary, c.rpHome, c.home, []string{"pane", "session"}); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

// openTrial is an opener on a fake Rex with one tab, and a split to open there.
func openTrial(t *testing.T) (*rextest.Server, *opener, openPane, *syncBuffer) {
	t.Helper()
	p := isolate(t)
	uiMust(t, os.MkdirAll(p.State, 0o700))
	s := rextest.New(t)
	session := s.AddSession("work")
	tab, shell := s.AddTab(session, "tab")
	client, err := rex.Dial(testContext(t), s.Socket)
	uiMust(t, err)
	t.Cleanup(client.Close)
	log := &syncBuffer{}
	o := newOpener(client, "/bin/raptorpack", slog.New(slog.NewTextHandler(log, nil)), uiLoad(t, p.UI()))
	o.settle = 10 * time.Millisecond
	uiMust(t, o.call(testContext(t), "session.attach", map[string]any{"session_id": session}, nil))
	return s, o, openPane{
		instance: "rex:1", session: session, tab: tab, label: "Sidecar: tab", folder: "/my src",
		args: []string{"pane", "session"}, anchor: shell, beside: shell, share: func(string) float64 { return 0.7 },
	}, log
}

func openPayload(t *testing.T, s *rextest.Server, method string) map[string]any {
	t.Helper()
	calls := s.Calls(method)
	if len(calls) != 1 {
		t.Fatalf("%d calls of %s", len(calls), method)
	}
	var payload map[string]any
	uiMust(t, json.Unmarshal(calls[0].Payload, &payload))
	return payload
}

func openLayout(o *opener, label string) map[string]any {
	return map[string]any{"block": map[string]any{
		"flavor": "com.superlogical.terminal.shell", "label": label, "options": map[string]any{
			"command": []any{"/usr/bin/env", "RAPTORPACK_HOME=" + os.Getenv("RAPTORPACK_HOME"), "HOME=" + os.Getenv("HOME"), o.binary, "pane", "session"},
			"shell":   "none", "cwd": "/my src",
		},
	}}
}

func openView(t *testing.T, o *opener, session string) rex.Window {
	t.Helper()
	var view rex.View
	uiMust(t, o.call(testContext(t), "session.view", map[string]any{"session_id": session}, &view))
	return view.Windows[0]
}

func TestOpenSplit(t *testing.T) {
	s, o, p, _ := openTrial(t)
	block, err := o.open(testContext(t), p)
	uiMust(t, err)

	if got, want := openPayload(t, s, "session.new_split"), (map[string]any{
		"session_id": p.session, "anchor_id": p.anchor, "direction": "horizontal", "side": "after", "ratio": 0.7,
		"focus": false, "layout": openLayout(o, "Sidecar: tab"),
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("split\ngot  %v\nwant %v", got, want)
	}
	if got, want := openPayload(t, s, "session.disown_block"), (map[string]any{
		"session_id": p.session, "block_ids": []any{block},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("disown %v", got)
	}
	tab := openView(t, o, p.session)
	if got := tab.Layers[0].Blocks; len(got) != 2 || got[1].BlockID != block || got[1].Owner != "" || tab.FocusedBlockID != p.anchor {
		t.Errorf("tab %+v", tab)
	}

	eventually(t, "the share", func() bool { return len(s.Calls("session.resize_pane")) > 0 })
	if got, want := openPayload(t, s, "session.resize_pane"), (map[string]any{
		"session_id": p.session, "direction": "horizontal", "before_block_id": p.beside, "after_block_id": block, "ratio": 0.7,
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("resize %v", got)
	}

	want := uiPane{Session: p.session, Tab: p.tab, Label: "Sidecar: tab"}
	if got := uiLoad(t, o.ui.path).panes("rex:1"); len(got) != 1 || got[block] != want {
		t.Errorf("recorded %+v", got)
	}
}

func TestOpenFlavoredSplit(t *testing.T) {
	s, o, p, _ := openTrial(t)
	p.flavor, p.shell = sidecarFlavor, "/bin/zsh"
	block, err := o.open(testContext(t), p)
	uiMust(t, err)
	want := map[string]any{"block": map[string]any{"flavor": sidecarFlavor, "label": "Sidecar: tab"}}
	if got := openPayload(t, s, "session.new_split")["layout"]; !reflect.DeepEqual(got, want) {
		t.Errorf("layout %v", got)
	}
	if got := openView(t, o, p.session).Layers[0].Blocks; len(got) != 2 || got[1].BlockID != block || got[1].Flavor != sidecarFlavor {
		t.Errorf("blocks %+v", got)
	}
	recorded := uiPane{Session: p.session, Tab: p.tab, Label: "Sidecar: tab", Flavor: sidecarFlavor}
	if got := uiLoad(t, o.ui.path).panes("rex:1"); got[block] != recorded {
		t.Errorf("recorded %+v", got)
	}
	eventually(t, "the share", func() bool { return len(s.Calls("session.resize_pane")) == 1 })
}

func TestOpenSplitBefore(t *testing.T) {
	s, o, p, _ := openTrial(t)
	p.side, p.share = "before", func(string) float64 { return 0.5 }
	block, err := o.open(testContext(t), p)
	uiMust(t, err)
	if got := openPayload(t, s, "session.new_split"); got["side"] != "before" || got["ratio"] != 0.5 {
		t.Errorf("split %v", got)
	}
	if got := openView(t, o, p.session).Layers[0].Layout; got.Split.Before.BlockID != block || got.Split.After.BlockID != p.anchor {
		t.Errorf("layout %+v", got.Split)
	}
	eventually(t, "the share", func() bool { return len(s.Calls("session.resize_pane")) > 0 })
	if got := openPayload(t, s, "session.resize_pane"); got["before_block_id"] != block || got["after_block_id"] != p.beside {
		t.Errorf("resize %v", got)
	}
}

func TestOpenSplitWithoutShare(t *testing.T) {
	s, o, p, _ := openTrial(t)
	p.share = nil
	_, err := o.open(testContext(t), p)
	uiMust(t, err)
	got := openPayload(t, s, "session.new_split")
	if _, found := got["ratio"]; found || got["side"] != "after" {
		t.Errorf("split %v", got)
	}
	time.Sleep(5 * o.settle)
	if n := len(s.Calls("session.resize_pane")); n != 0 {
		t.Errorf("%d resizes without a share", n)
	}
}

func TestOpenFloat(t *testing.T) {
	s, o, p, _ := openTrial(t)
	p.anchor, p.beside, p.share = "", "", nil
	p.label, p.focus, p.bounds = "View: a.md", true, [4]float64{0.1, 0.075, 0.8, 0.85}
	block, err := o.open(testContext(t), p)
	uiMust(t, err)
	if got, want := openPayload(t, s, "session.new_layer"), (map[string]any{
		"session_id": p.session, "window_id": p.tab, "bounds": []any{0.1, 0.075, 0.8, 0.85},
		"focus": true, "layout": openLayout(o, "View: a.md"),
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("float\ngot  %v\nwant %v", got, want)
	}
	tab := openView(t, o, p.session)
	if len(tab.Layers) != 2 || tab.Layers[1].Blocks[0].BlockID != block || tab.Layers[1].Blocks[0].Owner != "" {
		t.Errorf("tab %+v", tab)
	}
	if got := o.ui.panes("rex:1"); got[block].Label != "View: a.md" {
		t.Errorf("recorded %+v", got)
	}
	time.Sleep(5 * o.settle)
	if n := len(s.Calls("session.resize_pane")); n != 0 {
		t.Errorf("%d resizes of a float", n)
	}
}

func TestFailedDisown(t *testing.T) {
	s, o, p, log := openTrial(t)
	s.Refuse("session.disown_block", p.session, rex.CodeBadRequest)
	block, err := o.open(testContext(t), p)
	if err != nil || len(o.ui.panes("rex:1")) != 1 || block == "" {
		t.Errorf("opened %q, %v", block, err)
	}
	if !strings.Contains(log.String(), "pane not handed to Rex.app") {
		t.Errorf("log %s", log)
	}
	eventually(t, "the share", func() bool { return len(s.Calls("session.resize_pane")) == 1 })
}

func TestFailedOpen(t *testing.T) {
	s, o, p, _ := openTrial(t)
	p.anchor = "block:gone"
	_, err := o.open(testContext(t), p)
	if refusal, ok := errors.AsType[*rex.Error](err); !ok || refusal.Code != rex.CodeNotFound {
		t.Errorf("error %v", err)
	}
	if len(s.Calls("session.disown_block")) != 0 || len(o.ui.panes("rex:1")) != 0 {
		t.Error("went on without a pane")
	}
}

func TestOpenMinimizedThroughALoginShell(t *testing.T) {
	s, o, p, log := openTrial(t)
	p.anchor, p.bounds, p.minimized, p.shell = "", [4]float64{0.1, 0.08, 0.8, 0.78}, true, "/bin/bash"
	block, err := o.open(testContext(t), p)
	uiMust(t, err)

	options := openPayload(t, s, "session.new_layer")["layout"].(map[string]any)["block"].(map[string]any)["options"]
	if want := (map[string]any{"shell": "none", "cwd": "/my src", "command": []any{"/bin/bash", "-l", "-c",
		"exec '/usr/bin/env' 'RAPTORPACK_HOME=" + os.Getenv("RAPTORPACK_HOME") + "' 'HOME=" + os.Getenv("HOME") + "' '/bin/raptorpack' 'pane' 'session'"}}); !reflect.DeepEqual(options, want) {
		t.Errorf("options\ngot  %v\nwant %v", options, want)
	}
	layer := openView(t, o, p.session).Layers[1].LayerID
	if got, want := openPayload(t, s, "session.set_layer_state"), (map[string]any{
		"session_id": p.session, "layer_id": layer, "state": "minimized",
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("minimized\ngot  %v\nwant %v", got, want)
	}
	// The fake doesn't know that method, and the pane counts all the same.
	if len(o.ui.panes("rex:1")) != 1 || block == "" || !strings.Contains(log.String(), "float not minimized") {
		t.Errorf("pane %q in %v, log %s", block, o.ui.panes("rex:1"), log)
	}
}

type openNothing struct{ rex.API }

func (openNothing) Call(_ context.Context, method string, _, out any) (uint64, error) {
	if method != "session.new_split" {
		return 0, errors.New("unexpected " + method)
	}
	return 0, json.Unmarshal([]byte(`{"block_ids": []}`), out)
}

func TestOpenWithoutABlockID(t *testing.T) {
	_, o, p, log := openTrial(t)
	o.rex = openNothing{o.rex}
	if _, err := o.open(testContext(t), p); err == nil || log.String() != "" {
		t.Errorf("error %v, log %s", err, log)
	}
}

// openShares answers only session.resize_pane, with errs one after the other.
type openShares struct {
	rex.API
	errs []error
	at   []time.Time
}

func (o *openShares) Call(context.Context, string, any, any) (uint64, error) {
	o.at = append(o.at, time.Now())
	if len(o.errs) < len(o.at) {
		return 0, nil
	}
	return 0, o.errs[len(o.at)-1]
}

func TestShareOfANewSplit(t *testing.T) {
	lost, refusal := rex.ErrDisconnected, &rex.Error{Code: rex.CodeNotFound}
	for _, c := range []struct {
		name  string
		errs  []error
		calls int
		log   bool
	}{
		{"done", nil, 1, false},
		{"lost twice", []error{lost, context.DeadlineExceeded}, 3, false},
		{"always lost", []error{lost, lost, lost, lost, lost}, 4, true},
		{"refused", []error{refusal}, 1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api, log := &openShares{errs: c.errs}, &syncBuffer{}
				split := openPane{share: func(string) float64 { return 0.7 }}
				o := &opener{rex: api, log: slog.New(slog.NewTextHandler(log, nil)), settle: time.Second, limit: time.Second}
				start := time.Now()
				o.settleShare(t.Context(), split, "block:1")
				if len(api.at) != c.calls || api.at[0].Sub(start) != o.settle || (log.String() != "") != c.log {
					t.Errorf("%d calls, log %s", len(api.at), log)
				}

				ctx, cancel := context.WithCancel(t.Context())
				ended := false
				go func() { o.settleShare(ctx, split, "block:1"); ended = true }()
				synctest.Wait()
				cancel()
				synctest.Wait()
				if !ended || len(api.at) != c.calls {
					t.Errorf("after the daemon's end: ended %v, %d calls", ended, len(api.at))
				}
			})
		})
	}
}

// openTabs answers new tabs and sessions, which the fake Rex doesn't know.
type openTabs struct {
	rex.API
	answer string
	asked  []map[string]any
}

func (o *openTabs) Call(_ context.Context, method string, payload, out any) (uint64, error) {
	p := map[string]any{"method": method}
	data, _ := json.Marshal(payload)
	_ = json.Unmarshal(data, &p)
	o.asked = append(o.asked, p)
	if method == "session.disown_block" {
		return 0, nil
	}
	if o.answer == "" {
		return 0, rex.ErrDisconnected
	}
	return 0, json.Unmarshal([]byte(o.answer), out)
}

func TestOpenShell(t *testing.T) {
	_, o, _, _ := openTrial(t)
	fake := &openTabs{}
	o.rex = fake
	layout := map[string]any{"block": map[string]any{
		"flavor": "com.superlogical.terminal.shell", "options": map[string]any{"cwd": "/src"},
	}}
	for _, c := range []struct {
		name, session, answer, want string
		asked                       []map[string]any
	}{
		{"in a session", "session:1", `{"window_id":"window:7","block_ids":["block:7"]}`, "session:1 window:7", []map[string]any{
			{"method": "session.new_window", "session_id": "session:1", "window_label": "jobs", "focus": false, "layout": layout},
			{"method": "session.disown_block", "session_id": "session:1", "block_ids": []any{"block:7"}},
		}},
		{"in a new session", "", `{"session_id":"session:2","initial_windows":[{"window_id":"window:8","block_ids":["block:8"]}]}`, "session:2 window:8",
			[]map[string]any{{"method": "session.create", "label": "work", "initial_windows": []any{
				map[string]any{"window_label": "jobs", "layout": layout},
			}}}},
		{"no tab", "session:1", `{}`, "", nil},
		{"no tab in a new session", "", `{"session_id":"session:2"}`, "", nil},
		{"no answer", "session:1", "", "", nil},
		{"no answer to a new session", "", "", "", nil},
	} {
		fake.answer, fake.asked = c.answer, nil
		session, window, err := o.openShell(testContext(t), c.session, "work", "jobs", "/src")
		if got := strings.TrimSpace(session + " " + window); got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%s: %q, want %q, %v", c.name, got, c.want, err)
		}
		if c.asked != nil && !reflect.DeepEqual(fake.asked, c.asked) {
			t.Errorf("%s: asked\n%v\nwant\n%v", c.name, fake.asked, c.asked)
		}
	}
}
