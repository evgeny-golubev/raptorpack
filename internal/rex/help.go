package rex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const maxHelp = 16 << 20

// ErrNoInput is the error of a terminal's input call when Rex Server doesn't
// have that method, as Rex Server 1.0.1 doesn't.
var ErrNoInput = errors.New("this Rex Server can't type into panes")

// CantType says that Rex Server of this version, which may be unknown, can't type
// into panes.
func CantType(version string) string {
	return strings.Join(strings.Fields("Rex Server "+version), " ") + " can't type into panes"
}

// offersInput reads Rex's help document, which lists the methods of the server
// and of each block type. Its shape isn't decoded: any "name" counts, and any
// key or text of a "methods" field. Only a document that names the terminal's
// program_status but not input says no, so that a document of another shape,
// or none, doesn't stop the typing. A refused input call says no later.
func offersInput(ctx context.Context, client *http.Client) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://rex/api/help", nil)
	if err != nil {
		return true
	}
	response, err := client.Do(request)
	if err != nil {
		return true
	}
	defer func() { _ = response.Body.Close() }()
	var doc any
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, maxHelp)).Decode(&doc) != nil {
		return true
	}
	names := map[string]bool{}
	collectNames(doc, false, names)
	return !names["program_status"] || names["input"]
}

func collectNames(v any, methods bool, names map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			if methods {
				names[key] = true
			}
			if text, ok := value.(string); ok && key == "name" {
				names[text] = true
			}
			collectNames(value, key == "methods", names)
		}
	case []any:
		for _, item := range v {
			if text, ok := item.(string); ok && methods {
				names[text] = true
			}
			collectNames(item, false, names)
		}
	}
}
