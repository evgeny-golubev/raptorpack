package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
)

func TestOpenCommand(t *testing.T) {
	for _, c := range []struct {
		name, binary, home string
		want               []string
	}{
		{"normal", "/opt/homebrew/bin/raptorpack", "", []string{"/opt/homebrew/bin/raptorpack", "pane", "session"}},
		{"moved", "/bin/raptorpack", "/tmp/trial", []string{
			"/usr/bin/env", "RAPTORPACK_HOME=/tmp/trial", "/bin/raptorpack", "pane", "session",
		}},
		{"spaces", "/Users/me/My Tools/raptorpack", "/tmp/my trial", []string{
			"/usr/bin/env", "RAPTORPACK_HOME=/tmp/my trial", "/Users/me/My Tools/raptorpack", "pane", "session",
		}},
	} {
		if got := openCommand(c.binary, c.home, []string{"pane", "session"}); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

type openedLog struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *openedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *openedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// openTrial is an opener on a fake Rex with one tab, and a split to open there.
func openTrial(t *testing.T) (*rextest.Server, *opener, openPane, *openedLog) {
	t.Helper()
	p := isolate(t)
	uiMust(t, os.MkdirAll(p.State, 0o700))
	s := rextest.New(t)
	session := s.AddSession("work")
	tab, shell := s.AddTab(session, "tab")
	client, err := rex.Dial(testContext(t), s.Socket)
	uiMust(t, err)
	t.Cleanup(client.Close)
	log := &openedLog{}
	o, err := newOpener(client, slog.New(slog.NewTextHandler(log, nil)), uiLoad(t, p.UI()))
	uiMust(t, err)
	o.settle = 10 * time.Millisecond
	uiMust(t, o.call(testContext(t), "session.attach", map[string]any{"session_id": session}, nil))
	return s, o, openPane{
		instance: "rex:1", session: session, tab: tab, label: "Sidecar: tab", folder: "/my src",
		args: []string{"pane", "session"}, anchor: shell, beside: shell, share: 0.7,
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
			"command": []any{"/usr/bin/env", "RAPTORPACK_HOME=" + os.Getenv("RAPTORPACK_HOME"), o.binary, "pane", "session"},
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
	s, o, p, log := openTrial(t)
	if binary, _ := os.Executable(); o.binary != binary {
		t.Errorf("binary %q", o.binary)
	}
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
	// The fake server can't resize.
	eventually(t, "the failed resize in the log", func() bool { return strings.Contains(log.String(), "pane not resized") })

	want := uiPane{Session: p.session, Tab: p.tab, Label: "Sidecar: tab"}
	if got := uiLoad(t, o.ui.path).panes("rex:1"); len(got) != 1 || got[block] != want {
		t.Errorf("recorded %+v", got)
	}
}

func TestOpenFloat(t *testing.T) {
	s, o, p, _ := openTrial(t)
	p.anchor, p.beside, p.share = "", "", 0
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

func TestNoResizeAfterTheEnd(t *testing.T) {
	s, o, p, log := openTrial(t)
	o.settle = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(testContext(t))
	_, err := o.open(ctx, p)
	uiMust(t, err)
	cancel()
	time.Sleep(3 * o.settle)
	if n := len(s.Calls("session.resize_pane")); n != 0 || log.String() != "" {
		t.Errorf("%d resizes, log %s", n, log)
	}
}
