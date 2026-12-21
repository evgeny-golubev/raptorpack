package rex

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// realSocket lets a test reach the user's Rex. Only live_test.go sets it.
var realSocket bool

// Endpoint is the path of Rex Server's socket: the one in $REX_SERVER, else
// the default one.
func Endpoint(getenv func(string) string, home string) (string, error) {
	socket := filepath.Join(home, "Library/Application Support/rex/server.sock")
	if server := getenv("REX_SERVER"); server != "" {
		path, ok := strings.CutPrefix(server, "unix://")
		if !ok {
			return "", errors.New("REX_SERVER isn't a unix:// address, the only kind RaptorPack can use")
		}
		var err error
		if socket, err = url.PathUnescape(path); err != nil {
			return "", fmt.Errorf("REX_SERVER: %w", err)
		}
	}
	if !filepath.IsAbs(socket) {
		return "", fmt.Errorf("the path of Rex's socket isn't absolute: %q", socket)
	}
	if testing.Testing() && !realSocket && !temporary(socket) {
		return "", fmt.Errorf("a test may not use %s, which can be the real Rex", socket)
	}
	return socket, nil
}

func temporary(path string) bool {
	for _, dir := range []string{"/tmp", os.TempDir()} {
		if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}
