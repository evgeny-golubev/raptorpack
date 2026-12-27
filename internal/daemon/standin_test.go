package daemon

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"testing"

	"github.com/coder/websocket"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
)

// tools/test-e2e.sh runs it as the user's Rex app, which has a session open until it's killed.
func TestStandInApp(t *testing.T) {
	session := os.Getenv("RAPTORPACK_STANDIN_SESSION")
	if session == "" {
		t.Skip("run by tools/test-e2e.sh")
	}
	socket, err := rex.Endpoint(func(string) string { return os.Getenv("RAPTORPACK_STANDIN_SERVER") }, "")
	uiMust(t, err)
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", socket)
	}}
	ws, _, err := websocket.Dial(t.Context(), "ws://rex/api/control", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: transport}, Subprotocols: []string{"rex.control.v1"},
	})
	uiMust(t, err)
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(-1)
	for _, message := range []map[string]any{
		{"type": "hello", "api_revision": 64, "client": map[string]any{"kind": "app", "name": "stand-in"}},
		{"type": "request", "id": "1", "method": "session.attach", "payload": map[string]any{"session_id": session}},
	} {
		data, err := json.Marshal(message)
		uiMust(t, err)
		uiMust(t, ws.Write(t.Context(), websocket.MessageText, data))
		_, _, err = ws.Read(t.Context())
		uiMust(t, err)
	}
	uiMust(t, os.WriteFile(os.Getenv("RAPTORPACK_STANDIN_READY"), nil, 0o600))
	for err == nil {
		_, _, err = ws.Read(t.Context())
	}
}
