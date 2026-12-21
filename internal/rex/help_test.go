package rex

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestOffersInput(t *testing.T) {
	for _, test := range []struct {
		doc  string
		want bool
	}{
		{`{"block_types":[{"name":"terminal","methods":[{"name":"program_status"},{"name":"input"}]}]}`, true},
		{`{"block_types":[{"name":"terminal","methods":[{"name":"program_status"},{"name":"format"}]}]}`, false},
		{`{"terminal":{"methods":{"program_status":{},"input":{}}}}`, true},
		{`{"terminal":{"methods":{"program_status":{},"write":{}}}}`, false},
		{`{"terminal":{"methods":["program_status","input"]}}`, true},
		{`{"terminal":{"methods":["program_status"]}}`, false},
		{`{"methods":[{"name":"session.view"}]}`, true}, // says nothing about the terminal
		{`not json`, true},
	} {
		socket := serveHelp(t, test.doc)
		client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		}}}
		if got := offersInput(t.Context(), client); got != test.want {
			t.Errorf("%s: got %v", test.doc, got)
		}
	}
}

func serveHelp(t *testing.T, doc string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rexhelp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "rex.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/help" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(doc))
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return socket
}
