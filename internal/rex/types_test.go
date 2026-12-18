package rex

import (
	"encoding/json"
	"reflect"
	"testing"
)

func sessionEvent(event string) string {
	return `{"type":"session_event","payload":{"session_id":"session:1","event":` + event + `}}`
}

func blockEvent(name, payload string) string {
	return sessionEvent(`{"type":"block_event","payload":{"block_id":"block:1",
		"creator_name":"com.superlogical.terminal","name":"` + name + `","payload":` + payload + `}}`)
}

func TestDecodeEvent(t *testing.T) {
	in := func(typ, block, payload string) Event {
		return Event{Seq: 7, Type: typ, SessionID: "session:1", BlockID: block, Payload: json.RawMessage(payload)}
	}
	plain := func(typ, block, payload string) (string, Event) {
		return sessionEvent(`{"type":"` + typ + `","payload":` + payload + `}`), in(typ, block, payload)
	}
	terminal := func(name, payload string) (string, Event) {
		return blockEvent(name, payload), in(name, "block:1", payload)
	}
	server := func(typ, session, payload string) (string, Event) {
		return `{"type":"` + typ + `","payload":` + payload + `}`,
			Event{Seq: 7, Type: typ, SessionID: session, Payload: json.RawMessage(payload)}
	}
	check := func(frame string, want Event) {
		t.Helper()
		got, err := DecodeEvent(7, json.RawMessage(frame))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s\ngot  %+v, %v\nwant %+v", frame, got, err, want)
		}
	}

	check(server("session_created", "session:1", `{"session":{"session_id":"session:1","label":"work"}}`))
	check(server("session_destroyed", "session:1", `{"session_id":"session:1"}`))
	check(server("hosts_changed", "", `{"hash":"x"}`))
	check(plain("session_view_changed", "", `{"revision":42}`))
	check(plain("session_label_changed", "", `{"label":"work"}`))
	check(plain("active_window_changed", "", `{"window_id":"window:1"}`))
	check(plain("window_created", "", `{"window_id":"window:1","label":"editor"}`))
	check(plain("window_label_changed", "", `{"window_id":"window:1","label":"editor"}`))
	check(plain("client_connected", "", `{"client_id":"client:1"}`))
	check(plain("block_created", "block:2", `{"block_id":"block:2","label":"shell"}`))
	check(plain("block_closed", "block:2", `{"block_id":"block:2","reason":"exit"}`))
	check(plain("block_owner_changed", "block:2", `{"block_id":"block:2","previous":"client:1","reason":"disown"}`))
	check(terminal("process_changed", `{"generation":3,"foreground":{"pid":5,"name":"claude"}}`))
	check(terminal("program_status_changed", `{"id":"","record":{"state":"working"},"reason":"report"}`))
	check(terminal("program_status_removed", `{"ids":["build"],"reason":"clear"}`))
	check(terminal("pwd_changed", `{"pwd":"file://host/tmp"}`))

	bare := sessionEvent(`{"type":"creator_changed"}`)
	check(bare, Event{Seq: 7, Type: "creator_changed", SessionID: "session:1"})

	for _, broken := range []string{`7`, `{"type":"session_event"}`, sessionEvent(`{"type":"block_event","payload":[]}`)} {
		if e, err := DecodeEvent(7, json.RawMessage(broken)); err == nil {
			t.Errorf("%s gave %+v", broken, e)
		}
	}
}

// The answers are from Rex's own documentation, so a wrong tag shows here.
func TestDecodeAnswers(t *testing.T) {
	view := `{"revision":3,"session_id":"session:1","label":"work","active_window_id":"window:1","windows":[
		{"window_id":"window:1","label":"editor","focused_block_id":"block:1","layers":[
			{"layer_id":"layer:1","kind":"tiled","bounds":[0,0,1,1],
				"layout":{"rect":[0,0,1,1],"split":{"split_id":"split:1","direction":"horizontal","ratio":0.7,
					"before":{"rect":[0,0,0.7,1],"block_id":"block:1"},"after":{"rect":[0.7,0,0.3,1],"block_id":"block:2"}}},
				"blocks":[{"block_id":"block:1","label":"shell","creator_name":"com.superlogical.terminal","owner":"client:1"},
					{"block_id":"block:2"}]},
			{"layer_id":"layer:2","kind":"floating","state":"minimized","bounds":[0,0,1,1],"layout":null,"blocks":null}]}]}`
	wantView := View{
		SessionID: "session:1", Label: "work", Revision: 3, ActiveWindowID: "window:1",
		Windows: []Window{{
			WindowID: "window:1", Label: "editor", FocusedBlockID: "block:1",
			Layers: []Layer{
				{
					LayerID: "layer:1", Kind: LayerTiled,
					Layout: &Layout{Split: &Split{
						SplitID: "split:1", Direction: SplitHorizontal, Ratio: 0.7,
						Before: &Layout{BlockID: "block:1"}, After: &Layout{BlockID: "block:2"},
					}},
					Blocks: []Block{{BlockID: "block:1", Label: "shell", Owner: "client:1"}, {BlockID: "block:2"}},
				},
				{LayerID: "layer:2", Kind: LayerFloating, State: "minimized"},
			},
		}},
	}
	work := Session{SessionID: "session:1", Label: "work"}
	attached := AttachedSession{Session: work, View: wantView}
	wantBootstrap := Bootstrap{
		ClientID: "client:1", ServerStatus: ServerStatus{InstanceID: "7d7e"},
		AttachedSessions: []AttachedSession{attached}, SelectedSession: &attached,
	}
	wantBootstrap.AttachAll.Sessions = []Session{work}

	entry := `{"session":{"session_id":"session:1","label":"work"},"view":` + view + `}`
	decode(t, view, wantView)
	decode(t, `{"client_id":"client:1","view":`+view+`}`, Attached{ClientID: "client:1", View: wantView})
	decode(t, `{"client_id":"client:1","server_status":{"pid":4242,"instance_id":"7d7e","session_count":1},
		"attach_all":{"sessions":[{"session_id":"session:1","label":"work"}]},
		"attached_sessions":[`+entry+`],"selected_session":`+entry+`}`, wantBootstrap)
	decode(t, `{"rex_version":"1.2.0","platform":"darwin_arm64","dirty":false}`, ServerVersion{RexVersion: "1.2.0"})
	decode(t, `{"foreground":{"pid":3,"name":"node","argv0":"claude","path":"/n/node","invoked_path":"/bin/node",
			"script":"/n/cli.js","cwd":"/src","user_id":501},
		"ancestors":[{"pid":2,"name":"zsh","user_id":501}],"child":{"pid":1,"name":"login","user_id":0},"last_exit":null}`,
		Process{
			Foreground: &Proc{
				PID: 3, Name: "node", Argv0: "claude", Path: "/n/node", InvokedPath: "/bin/node",
				Script: "/n/cli.js", Cwd: "/src",
			},
			Ancestors: []Proc{{PID: 2, Name: "zsh"}},
			Child:     &Proc{PID: 1, Name: "login"},
		})
	decode(t, `{"records":[{"state":"working","updated_at":"t","progress":null},
		{"id":"tool","state":"blocked","kind":"auth","msg":"Password?","updated_at":"t"}]}`,
		ProgramStatus{Records: []StatusRecord{
			{State: "working"}, {ID: "tool", State: "blocked", Kind: "auth", Msg: "Password?"},
		}})
	decode(t, `{"code":"conflict","message":"not attached","status":null}`, Error{Code: CodeConflict, Message: "not attached"})
}

func decode[T any](t *testing.T, text string, want T) {
	t.Helper()
	var got T
	if err := json.Unmarshal([]byte(text), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v, %v\nwant %+v", got, err, want)
	}
}

func TestTop(t *testing.T) {
	one := &Layout{BlockID: "block:1"}
	float := Layer{Kind: LayerFloating, Layout: &Layout{BlockID: "block:9"}}
	for _, c := range []struct {
		name   string
		layers []Layer
		want   string
	}{
		{"a split tab", []Layer{{Kind: LayerTiled, Layout: &Layout{Split: &Split{
			SplitID: "split:1", Before: one, After: &Layout{Split: &Split{SplitID: "split:2", Before: one, After: one}},
		}}}, float}, "split:1"},
		{"a tab of one pane", []Layer{{Kind: LayerTiled, Layout: one}}, "block:1"},
		{"only a float has a pane", []Layer{{Kind: LayerTiled}, float}, ""},
		{"no tab", nil, ""},
	} {
		if got := (Window{Layers: c.layers}).Top(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPaneState(t *testing.T) {
	root := StatusRecord{State: "working"}
	child := StatusRecord{ID: "build", State: "working"}
	asks := StatusRecord{ID: "build/test", State: "blocked", Kind: "question"}
	fails := StatusRecord{ID: "lint", State: "error"}

	for _, c := range []struct {
		name    string
		records []StatusRecord
		want    PaneStatus
	}{
		// agents/test.lua
		{"nothing raised while all work", []StatusRecord{root, child}, PaneStatus{State: "working"}},
		{"blocked wins over error, no root", []StatusRecord{child, fails, asks}, PaneStatus{State: "blocked", Kind: "question"}},
		{"an error raises", []StatusRecord{root, fails}, PaneStatus{State: "error"}},
		{"no records", nil, PaneStatus{State: "unknown"}},
		// from 1.x's rex-flow/test.lua (v1.10.0)
		{"root only", []StatusRecord{{State: "working", Msg: "Thinking"}}, PaneStatus{State: "working", Msg: "Thinking"}},
		{
			"a blocked child raises the root",
			[]StatusRecord{root, child, {ID: "tool", State: "blocked", Kind: "permission", Msg: "Run rm?"}},
			PaneStatus{State: "blocked", Kind: "permission", Msg: "Run rm?"},
		},
		{
			"blocked beats error",
			[]StatusRecord{root, {ID: "a", State: "error", Msg: "x"}, {ID: "b", State: "blocked"}},
			PaneStatus{State: "blocked"},
		},
		{
			"a blocked root keeps its own kind",
			[]StatusRecord{{State: "blocked", Kind: "question", Msg: "Which?"}, {ID: "a", State: "blocked", Kind: "auth"}},
			PaneStatus{State: "blocked", Kind: "question", Msg: "Which?"},
		},
		{
			"a blocked root listed last",
			[]StatusRecord{asks, {State: "blocked", Kind: "auth"}},
			PaneStatus{State: "blocked", Kind: "auth"},
		},
		{"a failed root listed last", []StatusRecord{fails, {State: "error", Msg: "root"}}, PaneStatus{State: "error", Msg: "root"}},
		{"no root and nothing raised", []StatusRecord{child}, PaneStatus{State: "unknown"}},
		{"no root, a failed child", []StatusRecord{{ID: "hub", State: "error", Msg: "failed"}}, PaneStatus{State: "error", Msg: "failed"}},
		{"unknown state and kind", []StatusRecord{{State: "sleeping", Kind: "coffee"}}, PaneStatus{State: "idle"}},
		{"unknown kind of blocked", []StatusRecord{{State: "blocked", Kind: "coffee"}}, PaneStatus{State: "blocked"}},
		{"kind only with blocked", []StatusRecord{{State: "working", Kind: "auth"}}, PaneStatus{State: "working"}},
	} {
		if got := PaneState(c.records); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
