//go:build pictures

package changes

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

// TestPictures writes the Changes tab of the README's sidecar picture, with
// made-up files, for the pane's TestPictures. See internal/pane/pictures_test.go.
func TestPictures(t *testing.T) {
	out := os.Getenv("PICTURES_OUT")
	if out == "" {
		t.Skip("PICTURES_OUT isn't set")
	}
	files := []row{
		{path: "src/checkout/discounts.ts", mark: "M", mode: "base"},
		{path: "src/checkout/discounts.test.ts", mark: "A", mode: "base"},
		{path: "src/checkout/summary.tsx", mark: "M", mode: "base"},
		{path: "src/shipping/mock.ts", mark: "A", mode: "base"},
		{path: "src/shipping/rates.ts", mark: "M", mode: "base"},
		{path: "src/legacy/coupons.ts", mark: "D", mode: "base"},
	}
	v := view{title: "feature/checkout", listing: listing{
		scopes: []scope{lastTurn, uncommitted, onPR}, scope: onPR,
		groups: groupsOf(group{"Changed", files}), added: 248, removed: 61, versus: "main · #128",
	}}
	v.selected = v.items(v.groups[0])[0].id
	r, _ := v.draw(51) // the sidecar's 52 columns, without the last one
	writeMessages(t, filepath.Join(out, "renders", "changes"), r, plugin.Badge{Text: "6"})
}

// writeMessages writes the messages as the plugin sends them.
func writeMessages(t *testing.T, file string, messages ...plugin.Message) {
	t.Helper()
	var data []byte
	for _, m := range messages {
		line, err := plugin.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, line...)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
