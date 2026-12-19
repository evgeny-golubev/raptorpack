package daemon

import (
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func uiLoad(t *testing.T, path string) *uiState {
	t.Helper()
	u, err := loadUI(path)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func uiMust(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestUIStateAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.json")
	one := uiPane{Session: "session:1", Tab: "tab:1", Label: "Sidecar: one"}
	u := uiLoad(t, path)
	uiMust(t,
		u.addPane("rex:1", "block:1", one),
		u.addPane("rex:1", "block:2", uiPane{Tab: "tab:2"}),
		u.removePane("rex:1", "block:2"),
		u.removePane("rex:1", "block:9"),
		u.setSidecarClosed("rex:1", "tab:2", true),
		u.setSidecarClosed("rex:1", "tab:2", true),
		u.setSidecarClosed("rex:1", "tab:3", true),
		u.setSidecarClosed("rex:1", "tab:3", false),
		u.setFolded("Context", true),
		u.setFolded("Plan", true),
		u.setFolded("Context", false),
	)

	u = uiLoad(t, path)
	if got := u.panes("rex:1"); !maps.Equal(got, map[string]uiPane{"block:1": one}) {
		t.Errorf("panes %+v", got)
	}
	if !u.sidecarClosed("rex:1", "tab:2") || u.sidecarClosed("rex:1", "tab:3") {
		t.Errorf("closed %v", u.data.Closed)
	}
	if got := u.folded(); !slices.Equal(got, []string{"Plan"}) {
		t.Errorf("folded %v", got)
	}
	info, err := os.Stat(path)
	uiMust(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Errorf("files %v, %v", files, err)
	}
}

func TestUIStateOfAnEarlierRexServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.json")
	u := uiLoad(t, path)
	uiMust(t,
		u.addPane("rex:1", "block:1", uiPane{Tab: "tab:1"}),
		u.setSidecarClosed("rex:1", "tab:1", true),
		u.setFolded("Plan", true),
	)

	u = uiLoad(t, path)
	if got := u.panes("rex:2"); len(got) != 0 || u.sidecarClosed("rex:2", "tab:1") {
		t.Errorf("an earlier server's panes %v, closed %v", got, u.data.Closed)
	}
	uiMust(t, u.removePane("rex:2", "block:1"))
	if got := u.panes("rex:1"); len(got) != 1 {
		t.Errorf("another server's pane went: %v", got)
	}

	for range 2 { // also once the new server has panes
		if got := u.earlierPanes("rex:2"); len(got) != 1 || got["block:1"].Tab != "tab:1" {
			t.Errorf("the earlier server's panes are %v", got)
		}
		uiMust(t, u.addPane("rex:2", "block:2", uiPane{Tab: "tab:1"}))
	}
	u = uiLoad(t, path)
	if got := u.panes("rex:2"); len(got) != 1 || got["block:2"].Tab != "tab:1" {
		t.Errorf("panes %v", got)
	}
	if len(u.panes("rex:1")) != 0 || u.sidecarClosed("rex:1", "tab:1") || u.sidecarClosed("rex:2", "tab:1") {
		t.Errorf("still has the earlier server's: %+v", u.data)
	}
	if got := u.folded(); !slices.Equal(got, []string{"Plan"}) {
		t.Errorf("folded %v", got)
	}
}

func TestBrokenUIState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.json")
	for _, text := range []string{"", "{", `{"instance_id": "rex:1", "folded": ["Plan"], "panes": 3}`} {
		uiMust(t, os.WriteFile(path, []byte(text), 0o600))
		u, err := loadUI(path)
		if err == nil || u.data.Instance != "" || len(u.folded()) != 0 {
			t.Errorf("%q: %v, %+v", text, err, u.data)
		}
		uiMust(t, u.addPane("rex:1", "block:1", uiPane{}))
		if got := uiLoad(t, path).panes("rex:1"); len(got) != 1 {
			t.Errorf("%q: panes %v", text, got)
		}
	}
}

func TestUIStateThatCantBeSaved(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "gone")
	u := uiLoad(t, filepath.Join(folder, "ui.json"))
	if err := u.setFolded("Plan", true); err == nil {
		t.Error("no error")
	}
	uiMust(t, os.Mkdir(folder, 0o700), u.setFolded("Context", true))
	if got := uiLoad(t, u.path).folded(); !slices.Equal(got, []string{"Plan", "Context"}) {
		t.Errorf("folded %v", got)
	}
}

// leafCalls has a float's calls about leaf, as the daemon answers them.
func leafCalls(t *testing.T, u *uiState) (offer func(block string) bool, never func(params string) *wire.Error) {
	t.Helper()
	s := newServer("1", slog.New(slog.DiscardHandler))
	u.handleLeaf(s)
	offer = func(block string) bool {
		t.Helper()
		got, failed := s.handlers[wire.MethodLeafOffer](t.Context(), wire.Hello{Block: block}, nil)
		if failed != nil {
			t.Fatal(failed)
		}
		return got.(wire.LeafOffer).Ask
	}
	never = func(params string) *wire.Error {
		_, failed := s.handlers[wire.MethodLeafNever](t.Context(), wire.Hello{}, json.RawMessage(params))
		return failed
	}
	return offer, never
}

func TestLeafIsOffered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.json")
	// As a daemon without leaf's fields saved it.
	uiMust(t, os.WriteFile(path, []byte(`{
		"instance_id": "rex:1", "closed_sidecars": null, "folded": ["Plan"], "panes": {
			"block:1": {"session_id": "session:1", "tab_id": "tab:1", "label": "View: a.md"},
			"block:2": {"session_id": "session:1", "tab_id": "tab:1", "label": "Diff: a.md"},
			"block:3": {"session_id": "session:1", "tab_id": "tab:2", "label": "View: a.md"},
			"block:4": {"session_id": "session:1", "tab_id": "tab:3", "label": "View: a.md"}
		}}`), 0o600))
	offer, _ := leafCalls(t, uiLoad(t, path))
	if offer("") || offer("block:9") {
		t.Error("offered in a pane that isn't ours")
	}
	if !offer("block:1") || offer("block:1") || offer("block:2") {
		t.Error("not offered once in the tab")
	}

	offer, never := leafCalls(t, uiLoad(t, path))
	if offer("block:2") || !offer("block:3") {
		t.Error("after a restart: not offered once in each tab")
	}
	if failed := never(`{"on": 3}`); failed == nil || failed.Code != wire.CodeBadParams {
		t.Errorf("a wrong answer: %v", failed)
	}
	if failed := never(`{"on": true}`); failed != nil {
		t.Error(failed)
	}

	u := uiLoad(t, path)
	offer, never = leafCalls(t, u)
	if offer("block:4") {
		t.Error(`offered after "Don't ask again"`)
	}
	uiMust(t, u.addPane("rex:2", "block:1", uiPane{Tab: "tab:1"}))
	if offer("block:1") {
		t.Error(`"Don't ask again" ended with the Rex server`)
	}
	if failed := never(`{"on": false}`); failed != nil || !offer("block:1") {
		t.Errorf("not offered in a new Rex server's tab after the user chose to install it: %v", failed)
	}
	if got := u.folded(); !slices.Equal(got, []string{"Plan"}) {
		t.Errorf("folded %v", got)
	}
}

func TestLeafAnswerThatCantBeSaved(t *testing.T) {
	u := uiLoad(t, filepath.Join(t.TempDir(), "gone", "ui.json"))
	u.data.Panes = map[string]uiPane{"block:1": {Tab: "tab:1"}, "block:2": {Tab: "tab:2"}}
	offer, never := leafCalls(t, u)
	if !offer("block:1") || offer("block:1") {
		t.Error("not offered once")
	}
	if failed := never(`{"on": true}`); failed != nil || offer("block:2") {
		t.Errorf("the answer doesn't count: %v", failed)
	}
}

func TestOnlySidecarsLeavesOutStrips(t *testing.T) {
	sidecar := uiPane{Session: "session:1", Tab: "tab:1", Label: "Sidecar: one"}
	got := onlySidecars(map[string]uiPane{
		"block:1": sidecar,
		"block:2": {Session: "session:1", Tab: "tab:1", Label: "Sidecar: two", Plugin: "two"},
		"block:3": {Session: "session:1", Tab: "tab:1", Label: "Crabs", Plugin: "pond"},
	})
	if !maps.Equal(got, map[string]uiPane{"block:1": sidecar}) {
		t.Errorf("sidecars %+v", got)
	}
}
