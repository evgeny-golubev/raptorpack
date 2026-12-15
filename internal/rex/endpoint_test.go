package rex

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// Tune is for client_test.go, which is outside the package since rextest
// imports it. Call it before Dial.
func Tune(t *testing.T, retry time.Duration, events int) {
	oldMin, oldMax, oldEvents := minRetry, maxRetry, maxEvents
	t.Cleanup(func() { minRetry, maxRetry, maxEvents = oldMin, oldMax, oldEvents })
	minRetry, maxRetry, maxEvents = retry, 4*retry, events
}

func TuneHandshake(t *testing.T, limit time.Duration) {
	old := handshakeTimeout
	t.Cleanup(func() { handshakeTimeout = old })
	handshakeTimeout = limit
}

func TestEndpoint(t *testing.T) {
	testenv.Isolate(t)
	home := t.TempDir()
	for _, c := range []struct {
		server, home string
		want, err    string
	}{
		{"", home, filepath.Join(home, "Library/Application Support/rex/server.sock"), ""},
		{"unix:///tmp/my%20rex/server.sock", home, "/tmp/my rex/server.sock", ""},
		{"unix://%2Ftmp%2Frex.sock", home, "/tmp/rex.sock", ""},
		{"unix:///tmp/a+b.sock", home, "/tmp/a+b.sock", ""},
		{"unix:///tmp/%zz", home, "", "REX_SERVER"},
		{"unix://rex.sock", home, "", "absolute"},
		{"https://example.com", home, "", "unix://"},
		{"", "", "", "absolute"},
		{"", "/Users/someone", "", "real Rex"},
		{"unix:///Users/someone/Library/Application%20Support/rex/server.sock", home, "", "real Rex"},
		{"unix:///tmp/../Users/someone/rex.sock", home, "", "real Rex"},
	} {
		got, err := Endpoint(func(name string) string {
			return map[string]string{"REX_SERVER": c.server}[name]
		}, c.home)
		if got != c.want || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Errorf("%q in %q: got %q, %v", c.server, c.home, got, err)
		}
	}
}
