package daemon

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	dash := uiPane{Session: "session:1", Tab: "tab:1", Label: dashboardLabel, Flavor: dashboardFlavor, StartTab: "tab:2"}
	u := uiLoad(t, path)
	uiMust(t,
		u.addPane("rex:1", "block:1", one),
		u.addPane("rex:1", "block:3", dash),
		u.addPane("rex:1", "block:2", uiPane{Tab: "tab:2"}),
		u.removePane("rex:1", "block:2"),
		u.removePane("rex:1", "block:9"),
		u.setSidecarClosed("rex:1", "tab:2", true),
		u.setSidecarClosed("rex:1", "tab:2", true),
		u.setSidecarClosed("rex:1", "tab:3", true),
		u.setSidecarClosed("rex:1", "tab:3", false),
	)

	u = uiLoad(t, path)
	if got := u.panes("rex:1"); !maps.Equal(got, map[string]uiPane{"block:1": one, "block:3": dash}) {
		t.Errorf("panes %+v", got)
	}
	if text, err := os.ReadFile(path); err != nil || strings.Count(string(text), `"start_tab"`) != 1 {
		t.Errorf("ui.json %s, %v", text, err)
	}
	if !u.sidecarClosed("rex:1", "tab:2") || u.sidecarClosed("rex:1", "tab:3") {
		t.Errorf("closed %v", u.data.Closed)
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
	if got := u.earlierPanes("rex:2"); len(got) != 0 { // after a restart of the daemon
		t.Errorf("the earlier server's panes are %v", got)
	}
}

func TestBrokenUIState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.json")
	for _, text := range []string{"", "{", `{"instance_id": "rex:1", "closed_sidecars": ["tab:1"], "panes": 3}`} {
		uiMust(t, os.WriteFile(path, []byte(text), 0o600))
		u, err := loadUI(path)
		if err == nil || u.data.Instance != "" || len(u.data.Closed) != 0 {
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
	if err := u.setSidecarClosed("rex:1", "tab:1", true); err == nil {
		t.Error("no error")
	}
	uiMust(t, os.Mkdir(folder, 0o700), u.setSidecarClosed("rex:1", "tab:2", true))
	if got := uiLoad(t, u.path).closedSidecars("rex:1"); !slices.Equal(got, []string{"tab:1", "tab:2"}) {
		t.Errorf("closed %v", got)
	}
}

func TestUIStateOfPonds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui.json")
	u := uiLoad(t, path)
	pond := uiPane{Session: "session:1", Tab: "tab:1", Label: pondLabel, Flavor: pondFlavor, Stays: true}
	uiMust(t,
		u.addPane("rex:1", "block:1", pond),
		u.setPondClosed("rex:1", "tab:1", true),
		u.setPondClosed("rex:1", "tab:2", true),
		u.setPondClosed("rex:1", "tab:2", false),
	)

	u = uiLoad(t, path)
	if got := u.panes("rex:1"); !maps.Equal(got, map[string]uiPane{"block:1": pond}) {
		t.Errorf("panes %+v", got)
	}
	if !slices.Equal(u.closedPonds("rex:1"), []string{"tab:1"}) || !u.pondClosed("rex:1", "tab:1") || u.sidecarClosed("rex:1", "tab:1") {
		t.Errorf("closed %+v", u.data)
	}
	if u.pondClosed("rex:2", "tab:1") {
		t.Error("closed in another server")
	}
	uiMust(t, u.addPane("rex:2", "block:2", uiPane{Tab: "tab:1"}))
	if len(u.closedPonds("rex:1")) != 0 || len(u.closedPonds("rex:2")) != 0 {
		t.Errorf("the earlier server's are left: %v", u.data.Ponds)
	}
}
