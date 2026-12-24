package rex

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

type Session struct {
	SessionID string `json:"session_id"`
	Label     string `json:"label"`
}

// View is a session's layout. Windows are Rex.app's tabs.
type View struct {
	SessionID      string   `json:"session_id"`
	Label          string   `json:"label,omitempty"`
	Revision       uint64   `json:"revision"`
	ActiveWindowID string   `json:"active_window_id,omitempty"`
	Windows        []Window `json:"windows,omitempty"`
}

// Window has its layers from back to front; the first is the tiled one.
type Window struct {
	WindowID       string  `json:"window_id"`
	Label          string  `json:"label,omitempty"`
	FocusedBlockID string  `json:"focused_block_id,omitempty"`
	Layers         []Layer `json:"layers"`
}

// Top is the ID of the split at the top of the tiled layer, or of its only
// pane. A pane opened beside it spans the whole tab.
func (w Window) Top() string {
	for _, l := range w.Layers {
		if l.Kind != LayerTiled || l.Layout == nil {
			continue
		}
		if l.Layout.Split != nil {
			return l.Layout.Split.SplitID
		}
		return l.Layout.BlockID
	}
	return ""
}

const (
	LayerTiled    = "tiled"
	LayerFloating = "floating"
)

type Layer struct {
	LayerID string  `json:"layer_id"`
	Kind    string  `json:"kind"`
	State   string  `json:"state,omitempty"` // "minimized" or empty
	Layout  *Layout `json:"layout"`          // nil for an empty layer
	Blocks  []Block `json:"blocks"`          // in layout order
}

// Layout is a part of a layer: one block, or a split with two parts.
type Layout struct {
	BlockID string `json:"block_id,omitempty"`
	Split   *Split `json:"split,omitempty"`
}

const (
	SplitHorizontal = "horizontal" // side by side
	SplitVertical   = "vertical"
)

type Split struct {
	SplitID   string  `json:"split_id"`
	Direction string  `json:"direction"`
	Ratio     float64 `json:"ratio"` // the share of Before
	Before    *Layout `json:"before"`
	After     *Layout `json:"after"`
}

type Block struct {
	BlockID string `json:"block_id"`
	Label   string `json:"label,omitempty"`
	Flavor  string `json:"flavor,omitempty"` // the block type
	Owner   string `json:"owner,omitempty"`  // a client ID
}

type ServerStatus struct {
	InstanceID string    `json:"instance_id"`
	StartedAt  time.Time `json:"started_at"`
	Plugins    []Plugin  `json:"plugins"`
}

// Plugin is a Lua plugin that Rex runs in a process of its own.
type Plugin struct {
	Name         string             `json:"name"`
	PID          int                `json:"pid,omitzero"` // 0 while it doesn't run
	Restarts     int                `json:"restarts,omitzero"`
	Availability PluginAvailability `json:"availability,omitzero"` // zero while it runs
	LastError    PluginError        `json:"last_error,omitzero"`   // Rex keeps it after the plugin runs again
}

// PluginAvailability is why a plugin doesn't run now.
type PluginAvailability struct {
	Reason  string `json:"reason"`
	Message string `json:"message,omitzero"`
}

// PluginError has Rex's words in Message and the plugin's own, such as a Lua
// error, in PluginMessage.
type PluginError struct {
	Message       string    `json:"message"`
	PluginMessage string    `json:"plugin_message,omitzero"`
	At            time.Time `json:"at,omitzero"`
}

// CodePluginNotFound is Rex's answer about a plugin that its configuration
// doesn't declare.
const CodePluginNotFound = "plugin_not_found"

// Reload is the answer to server.config_reload.
type Reload struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
}

type Diagnostic struct {
	Severity string `json:"severity"`         // SeverityError or "warning"
	Source   string `json:"source,omitempty"` // such as init.lua:22
	Message  string `json:"message"`
}

const SeverityError = "error"

type ServerVersion struct {
	RexVersion string `json:"rex_version"`
}

// Bootstrap is the answer to session.bootstrap. SelectedSession is only set
// when the request left attach_session_ids out.
type Bootstrap struct {
	ClientID     string       `json:"client_id"`
	ServerStatus ServerStatus `json:"server_status"`
	AttachAll    struct {
		Sessions []Session `json:"sessions"`
	} `json:"attach_all"`
	AttachedSessions []AttachedSession `json:"attached_sessions,omitempty"`
	SelectedSession  *AttachedSession  `json:"selected_session"`
}

type AttachedSession struct {
	Session Session `json:"session"`
	View    View    `json:"view"`
}

// Attached is the answer to session.attach.
type Attached struct {
	ClientID string `json:"client_id"`
	View     View   `json:"view"`
}

// Process is the answer to a terminal's process method. The payload of
// process_changed has the same fields without Child.
type Process struct {
	Foreground *Proc  `json:"foreground,omitempty"`
	Ancestors  []Proc `json:"ancestors,omitempty"` // from Foreground's parent up to Child
	Child      *Proc  `json:"child,omitempty"`
	// LastExit is how the shell's last command ended. Rex's docs don't show its
	// shape, so it's read as the 1.x crab pond reads it: see ExitCode.
	LastExit any `json:"last_exit,omitempty"`
}

// ExitCode is that of the shell's last command: last_exit as a number, or an
// object with it under code, status or exit_code.
func (p Process) ExitCode() (int, bool) {
	switch e := p.LastExit.(type) {
	case float64:
		return int(e), true
	case map[string]any:
		for _, key := range []string{"code", "status", "exit_code"} {
			if n, ok := e[key].(float64); ok {
				return int(n), true
			}
		}
	}
	return 0, false
}

type Proc struct {
	PID         int    `json:"pid"`
	Name        string `json:"name"`
	Argv0       string `json:"argv0,omitempty"`
	Path        string `json:"path,omitempty"`
	InvokedPath string `json:"invoked_path,omitempty"`
	Script      string `json:"script,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
}

// ProgramStatus is the answer to a terminal's program_status method.
type ProgramStatus struct {
	Records []StatusRecord `json:"records"`
}

type StatusRecord struct {
	ID    string `json:"id,omitempty"` // empty for the root record
	State string `json:"state"`
	Kind  string `json:"kind,omitempty"`
	Msg   string `json:"msg,omitempty"`
}

// Ports is the answer to a terminal's ports method.
type Ports struct {
	Ports []Port `json:"ports"`
}

type Port struct {
	Port     int    `json:"port"`
	Address  string `json:"address,omitempty"`
	Protocol string `json:"protocol,omitempty"`
}

// Listening is the first TCP port, or 0.
func (p Ports) Listening() int {
	for _, port := range p.Ports {
		if (port.Protocol == "" || port.Protocol == "tcp") && port.Port != 0 {
			return port.Port
		}
	}
	return 0
}

const (
	PaneUnknown = "unknown"
	PaneIdle    = "idle"
	PaneWorking = "working"
	PaneDone    = "done"
	PaneBlocked = "blocked"
	PaneError   = "error"
)

// PaneStatus is what a pane's programs report together.
type PaneStatus struct {
	State string
	Kind  string // what a blocked pane waits for: permission, question, auth or empty
	Msg   string
}

// PaneState picks a blocked record, else one in error, else the root record.
// The root comes before the others, in any order. Without any of them the
// state is PaneUnknown, which isn't idle.
func PaneState(records []StatusRecord) PaneStatus {
	root := func(r StatusRecord) bool { return r.ID == "" }
	blocked := func(r StatusRecord) bool { return r.State == PaneBlocked }
	failed := func(r StatusRecord) bool { return r.State == PaneError }
	for _, wanted := range []func(StatusRecord) bool{
		func(r StatusRecord) bool { return root(r) && blocked(r) }, blocked,
		func(r StatusRecord) bool { return root(r) && failed(r) }, failed,
		root,
	} {
		if i := slices.IndexFunc(records, wanted); i >= 0 {
			return paneStatus(records[i])
		}
	}
	return PaneStatus{State: PaneUnknown}
}

func paneStatus(r StatusRecord) PaneStatus {
	s := PaneStatus{State: r.State, Msg: r.Msg}
	switch r.State {
	case PaneBlocked:
		if slices.Contains([]string{"permission", "question", "auth"}, r.Kind) {
			s.Kind = r.Kind
		}
	case PaneIdle, PaneWorking, PaneDone, PaneError:
	default:
		s.State = PaneIdle // as Rex's docs ask for a state we don't know
	}
	return s
}

type typed struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// DecodeEvent takes the wrappings off the payload of an event frame.
func DecodeEvent(seq uint64, payload json.RawMessage) (Event, error) {
	e := Event{Seq: seq}
	if err := e.unwrap(payload); err != nil {
		return Event{}, fmt.Errorf("broken Rex event: %w", err)
	}
	return e, nil
}

func (e *Event) unwrap(payload json.RawMessage) error {
	var outer typed
	if err := json.Unmarshal(payload, &outer); err != nil {
		return err
	}
	e.Type, e.Payload = outer.Type, outer.Payload

	if e.Type == "session_event" {
		var in struct {
			SessionID string `json:"session_id"`
			Event     typed  `json:"event"`
		}
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
		e.SessionID, e.Type, e.Payload = in.SessionID, in.Event.Type, in.Event.Payload
	}

	switch e.Type {
	case "block_event":
		var in struct {
			BlockID string          `json:"block_id"`
			Name    string          `json:"name"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
		e.BlockID, e.Type, e.Payload = in.BlockID, in.Name, in.Payload
	case "block_created", "block_closed", "block_owner_changed":
		var in Block
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
		e.BlockID = in.BlockID
	case "session_created":
		var in struct {
			Session Session `json:"session"`
		}
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
		e.SessionID = in.Session.SessionID
	case "session_destroyed":
		var in Session
		if err := json.Unmarshal(e.Payload, &in); err != nil {
			return err
		}
		e.SessionID = in.SessionID
	}
	return nil
}
