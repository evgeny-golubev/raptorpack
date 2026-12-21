//go:build live

package rex

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

type object map[string]any

// trial works in a session of its own in the user's Rex. Events of the other
// sessions arrive too, and may not be printed: only their seq is looked at.
type trial struct {
	*testing.T
	ctx     context.Context
	client  *Client
	session string
	lastSeq uint64
	gaps    int
	seen    []Event // of our session, and the client's own
}

func TestLive(t *testing.T) {
	realSocket = true
	t.Cleanup(func() { realSocket = false })
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	socket, err := Endpoint(os.Getenv, home)
	if err != nil {
		t.Fatal(err)
	}
	testenv.Isolate(t)
	// These signals only end the steps, so that the session is still destroyed,
	// and a second one doesn't end that. SIGPIPE comes when `go test` is gone.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	t.Cleanup(stop) // before destroy is added, so it runs after it
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	client, err := Dial(ctx, socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	l := &trial{T: t, ctx: ctx, client: client}
	var version ServerVersion
	l.call("server.version", nil, &version)
	t.Logf("Rex %s", version.RexVersion)
	t.Logf("GUESS /api/help: NoInput %v (true only where Rex Server has no input, as 1.0.1)", client.State().NoInput)
	l.bootstrap()

	label := "raptorpack live test " + rand.Text()
	t.Logf("the session is %q", label)
	t.Cleanup(func() { l.destroy(socket, label) }) // first, since a failed create may have worked
	var created Session
	l.call("session.create", object{"label": label}, &created)
	if created.SessionID == "" {
		t.Fatal("session.create gave no session_id")
	}
	l.session = created.SessionID
	l.event("session_created", "")

	_, err = client.Call(ctx, "session.view", l.in(nil), nil)
	t.Logf("GUESS session.view after bootstrap with scope all, without attach: %v (the fake: conflict)", err)
	var attached Attached
	seq := l.call("session.attach", l.in(nil), &attached)
	for {
		e, found := l.look("client_connected", "")
		if !found {
			break
		}
		if strings.Contains(string(e.Payload), attached.ClientID) { // the user's plugins may attach too
			t.Logf("GUESS seq: attach answered with %d, its client_connected has %d (the fake: the same)", seq, e.Seq)
			break
		}
	}

	l.panes()
	l.call("session.destroy", l.in(nil), nil)
	l.event("session_destroyed", "")
	l.report()
}

func (l *trial) panes() {
	l.Helper()
	layout := object{"block": object{
		"flavor": "com.superlogical.terminal.shell", "label": "raptorpack trial", "options": object{
			"command": []string{"/usr/bin/env", "HISTFILE=/dev/null", "/bin/sh"}, // not the user's history
		},
	}}
	bounds := []float64{0.1, 0.1, 0.8, 0.8}
	type opened struct {
		LayerID  string   `json:"layer_id"`
		BlockIDs []string `json:"block_ids"`
	}
	open := func(method string, payload object) (string, string) {
		l.Helper()
		payload["layout"] = layout
		var o opened
		l.call(method, l.in(payload), &o)
		if len(o.BlockIDs) != 1 || o.BlockIDs[0] == "" {
			l.Fatalf("%s gave %d blocks", method, len(o.BlockIDs))
		}
		l.call("session.disown_block", l.in(object{"block_ids": o.BlockIDs}), nil)
		return o.BlockIDs[0], o.LayerID
	}
	pane, _ := open("session.new_window", object{"window_label": "trial"})
	open("session.new_split", object{"anchor_id": pane, "direction": "horizontal", "side": "after"})
	float, layer := open("session.new_layer", object{"bounds": bounds})
	l.layer(float, LayerFloating, "")
	l.call("session.set_layer_state", l.in(object{"layer_id": layer, "state": "minimized"}), nil)
	l.layer(float, LayerFloating, "minimized")
	l.call("session.set_layer_state", l.in(object{"layer_id": layer, "state": "normal"}), nil)
	l.call("session.move_block", l.in(object{"block_id": float, "anchor_block_id": pane, "direction": "vertical"}), nil)
	l.layer(float, LayerTiled, "")
	l.call("session.float_block", l.in(object{"block_id": float, "bounds": bounds}), nil)
	l.layer(float, LayerFloating, "")

	l.run(pane, "echo trial-$((40 + 2))")
	l.until("the command's output", func() bool {
		var screen struct{ Content string }
		l.block(pane, "format", object{"trim": true}, &screen)
		return strings.Contains(screen.Content, "trial-42")
	})
	var title struct{ Title *string }
	l.block(pane, "title", nil, &title)
	if title.Title == nil {
		l.Error("title has no title")
	}
	var process Process
	l.block(pane, "process", nil, &process)
	if process.Foreground == nil || process.Child == nil {
		l.Errorf("process is %+v", process)
	}
	l.run(pane, "sleep 1")
	l.look("process_changed", pane)
	l.run(pane, `printf '\033]2;raptorpack\007'`)
	l.look("title_changed", pane)

	l.run(pane, `printf '\033]7501;state=working\033\\'`)
	if e, found := l.look("program_status_changed", pane); found {
		l.Logf("GUESS root record in program_status_changed: %s (the fake: an empty id)", e.Payload)
	}
	var status ProgramStatus
	l.block(pane, "program_status", nil, &status)
	if got := PaneState(status.Records); got.State != PaneWorking {
		l.Errorf("the pane's state is %+v", got)
	}
	l.run(pane, `printf '\033]7501;state=clear\033\\'`)
	if e, found := l.look("program_status_removed", pane); found {
		l.Logf("GUESS root record in program_status_removed: %s (the fake: an empty id)", e.Payload)
	}

	l.reconnect(pane)
}

func (l *trial) reconnect(pane string) {
	l.Helper()
	l.client.mu.Lock()
	link := l.client.link
	l.client.mu.Unlock()
	if link == nil {
		l.Fatal("not connected before the reconnect")
	}
	_ = link.ws.CloseNow()
	l.event(EventLost, "")
	l.event(EventReconnected, "")

	var refusal *Error
	if _, err := l.client.Call(l.ctx, "session.view", l.in(nil), nil); !errors.As(err, &refusal) || refusal.Code != CodeConflict {
		l.Errorf("session.view on a new connection: %v, want a conflict", err)
	}
	if !slices.ContainsFunc(l.bootstrap(), func(s Session) bool { return s.SessionID == l.session }) {
		l.Error("attach_all.sessions in session.bootstrap doesn't have our session")
	}
	_, err := l.client.Block(l.ctx, l.session, pane, "process", nil, nil)
	l.Logf("GUESS a pane's method after bootstrap with scope all, without attach: %v (the fake: conflict)", err)
	if err == nil {
		l.run(pane, `printf '\033]7501;state=idle\033\\'`)
		_, found := l.look("program_status_changed", pane)
		l.Logf("GUESS a pane's events without attach: %t (the fake: true)", found)
	}
	l.call("session.attach", l.in(nil), nil)
	l.run(pane, `printf '\033]7501;state=done\033\\'`)
	l.look("program_status_changed", pane)
}

// bootstrap gives the sessions of the user too, so they may not be printed.
func (l *trial) bootstrap() []Session {
	l.Helper()
	var b Bootstrap
	l.call("session.bootstrap", object{"event_scope": "all", "attach_session_ids": []string{}}, &b)
	if b.ServerStatus.InstanceID == "" {
		l.Error("session.bootstrap has no server_status.instance_id")
	}
	return b.AttachAll.Sessions
}

func (l *trial) report() {
	l.Logf("GUESS seq: %d events didn't follow the one before, or start at 1 (the fake: none)", l.gaps)
	fields := map[string]map[string]bool{}
	for _, e := range l.seen {
		if fields[e.Type] == nil {
			fields[e.Type] = map[string]bool{}
		}
		var payload map[string]json.RawMessage
		if len(e.Payload) > 0 && json.Unmarshal(e.Payload, &payload) != nil {
			l.Errorf("the payload of %s isn't an object", e.Type)
		}
		for name := range payload {
			fields[e.Type][name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		l.Logf("GUESS fields of %s: %s", name, strings.Join(slices.Sorted(maps.Keys(fields[name])), ", "))
	}
}

// in adds our session to a payload.
func (l *trial) in(payload object) object {
	if payload == nil {
		payload = object{}
	}
	payload["session_id"] = l.session
	return payload
}

func (l *trial) call(method string, payload, out any) uint64 {
	l.Helper()
	seq, err := l.client.Call(l.ctx, method, payload, out)
	if err != nil {
		l.Fatalf("%s: %v", method, err)
	}
	return seq
}

func (l *trial) block(pane, method string, args, out any) {
	l.Helper()
	if _, err := l.client.Block(l.ctx, l.session, pane, method, args, out); err != nil {
		l.Fatalf("%s: %v", method, err)
	}
}

// run types a command into a pane that this test opened.
func (l *trial) run(pane, command string) {
	l.Helper()
	l.block(pane, "input", object{"parts": []object{{"paste": command}, {"key": "enter"}}}, nil)
}

func (l *trial) layer(pane, kind, state string) {
	l.Helper()
	var view View
	l.call("session.view", l.in(nil), &view)
	for _, w := range view.Windows {
		for _, layer := range w.Layers {
			if slices.ContainsFunc(layer.Blocks, func(b Block) bool { return b.BlockID == pane }) {
				if layer.Kind != kind || layer.State != state {
					l.Errorf("the pane is in a layer %q %q, want %q %q", layer.Kind, layer.State, kind, state)
				}
				return
			}
		}
	}
	l.Error("the view doesn't have the pane")
}

func (l *trial) until(what string, done func() bool) {
	l.Helper()
	for range 50 {
		if done() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.Fatalf("%s didn't come", what)
}

func (l *trial) event(name, pane string) Event {
	l.Helper()
	ctx, cancel := context.WithTimeout(l.ctx, 10*time.Second)
	defer cancel()
	e, found := l.find(ctx, name, pane)
	if !found {
		l.Fatalf("no %s came", name)
	}
	return e
}

// look is for what isn't sure to come, so that the other checks still run.
func (l *trial) look(name, pane string) (Event, bool) {
	l.Helper()
	ctx, cancel := context.WithTimeout(l.ctx, 4*time.Second)
	defer cancel()
	e, found := l.find(ctx, name, pane)
	if !found {
		l.Errorf("no %s came", name)
	}
	return e, found
}

// find looks at each event once, in order.
func (l *trial) find(ctx context.Context, name, pane string) (Event, bool) {
	l.Helper()
	for {
		select {
		case <-ctx.Done():
			return Event{}, false
		case e, ok := <-l.client.Events():
			switch {
			case !ok:
				return Event{}, false
			case e.Type == EventLost:
				l.lastSeq = 0
			case e.Type != EventReconnected:
				if e.Seq != l.lastSeq+1 {
					l.gaps++
				}
				l.lastSeq = e.Seq
				if l.session == "" || e.SessionID != l.session {
					continue
				}
			}
			l.seen = append(l.seen, e)
			if e.Type == name && e.BlockID == pane {
				return e, true
			}
		}
	}
}

// destroy has its own connection and time, so it works whatever went wrong.
func (l *trial) destroy(socket, label string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := destroy(ctx, socket, l.session, label); err != nil {
		l.Errorf("close the session %q by hand if it's still there: %v", label, err)
	}
}

// destroy finds the session by its label only when the create gave no ID.
func destroy(ctx context.Context, socket, session, label string) error {
	c, err := Dial(ctx, socket)
	if err != nil {
		return err
	}
	defer c.Close()
	if session == "" {
		var list struct{ Sessions []Session }
		if _, err := c.Call(ctx, "session.list", nil, &list); err != nil {
			return err
		}
		i := slices.IndexFunc(list.Sessions, func(s Session) bool { return s.Label == label })
		if i < 0 {
			return errors.New("no session has this label")
		}
		session = list.Sessions[i].SessionID
	}
	for _, method := range []string{"session.attach", "session.destroy"} {
		_, err := c.Call(ctx, method, object{"session_id": session}, nil)
		var refusal *Error
		if errors.As(err, &refusal) && (refusal.Code == CodeSessionNotFound || refusal.Code == CodeNotFound) {
			return nil // the steps have destroyed it
		}
		if err != nil {
			return err
		}
	}
	return nil
}
