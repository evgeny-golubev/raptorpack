// Package rex talks to Rex Server. Nothing else knows its protocol.
package rex

import (
	"context"
	"encoding/json"
	"errors"
)

// API is a connection to Rex Server that comes back by itself when it's lost.
type API interface {
	// Call sends a request and decodes the answer into out, unless out is nil.
	// Events up to the returned seq are already part of the answer.
	Call(ctx context.Context, method string, payload, out any) (seq uint64, err error)
	// Block calls a terminal's method, such as "process", by its short name.
	Block(ctx context.Context, session, block, method string, args, out any) (seq uint64, err error)
	// Events has Rex's events in order, with EventLost and EventReconnected
	// between those of two connections.
	Events() <-chan Event
	State() State
}

type State struct {
	Connected bool
	Err       error // why not
	Revision  int   // of the API that Rex speaks, or 0 when unknown
	// NoInput is true when Rex Server doesn't have the terminal's input method,
	// as Rex Server 1.0.1 doesn't. Block then fails such a call with ErrNoInput.
	NoInput bool
}

// Types of the client's own events, which have no other field set. After
// EventReconnected nothing is attached and seq starts again, so the receiver
// starts again from session.bootstrap.
const (
	EventLost        = "raptorpack.lost"
	EventReconnected = "raptorpack.reconnected"
)

// ErrDisconnected is the error of a call made or in flight without a connection.
var ErrDisconnected = errors.New("not connected to Rex")

const (
	CodeBadRequest      = "bad_request"
	CodeConflict        = "conflict" // often: the session isn't attached
	CodeNotFound        = "not_found"
	CodeSessionNotFound = "session_not_found"
	CodeMethodNotFound  = "method_not_found"
	CodeNotSupported    = "not_supported"
)

// Error is Rex's answer to a request that failed.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return "rex: " + e.Message + " (" + e.Code + ")" }

// Event is one of Rex's events without its wrappings. Payload has the event's
// own fields.
type Event struct {
	Seq       uint64
	Type      string // for a terminal's event its name, such as "process_changed"
	SessionID string // empty for most events of the server itself
	BlockID   string // empty when the event isn't about one block
	Payload   json.RawMessage
}
