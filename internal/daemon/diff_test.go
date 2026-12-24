package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// diffFeed is a feedRecord whose sidecars show data.
type diffFeed struct {
	*feedRecord
	data map[string]changes.Data
}

func (f diffFeed) changes(sidecar string) (changes.Data, bool) {
	d, found := f.data[sidecar]
	return d, found
}

// Turn patches, so no git runs.
func diffData() changes.Data {
	return changes.Data{Root: "/src/app", Scopes: []changes.Scope{{ID: "turn", Name: "Last Turn", Files: []changes.File{
		{Path: "src/app.go", Mark: "M", Mode: "patch", Patch: "@@ -1 +1 @@\n-old\n+new\n"},
		{Path: "README.md", Mark: "A", Mode: "patch", Patch: "@@ -0,0 +1 @@\n+hello\n"},
	}}}}
}

// diffTrial is a sidecar with the changes of diffData, and the handler of
// sidecar_diff.
func diffTrial(t *testing.T) (d *sidecarTrial, tab, side string, call func(wire.SidecarDiff) *wire.Error) {
	t.Helper()
	s, p, _, tab, a, _ := sidecarTab1(t)
	d = startSidecars(t, s, p)
	feed := diffFeed{feedRecord: &feedRecord{}, data: map[string]changes.Data{}}
	d.feed = feed
	s.SetProcess(a, program(7, "claude", "/src"))
	d.look(a)
	side = d.own(tab)
	feed.data[side] = diffData()
	to := newServer("1", d.log)
	d.handle(testContext(t), to)
	call = func(p wire.SidecarDiff) *wire.Error {
		params, err := json.Marshal(p)
		uiMust(t, err)
		_, failed := to.handlers[wire.MethodSidecarDiff](testContext(t), wire.Hello{}, params)
		return failed
	}
	return d, tab, side, call
}

// lastSplit is the payload of the last session.new_split, and the patch file
// that its command views.
func lastSplit(t *testing.T, d *sidecarTrial) (map[string]any, string) {
	t.Helper()
	calls := d.rex.Calls("session.new_split")
	var payload map[string]any
	uiMust(t, json.Unmarshal(calls[len(calls)-1].Payload, &payload))
	block := payload["layout"].(map[string]any)["block"].(map[string]any)
	command := block["options"].(map[string]any)["command"].([]any)
	if len(command) < 3 || command[len(command)-3] != "diff" || command[len(command)-2] != "--view" {
		t.Fatalf("command %v", command)
	}
	return payload, command[len(command)-1].(string)
}

func TestDiffSplit(t *testing.T) {
	d, tab, side, call := diffTrial(t)
	if failed := call(wire.SidecarDiff{Sidecar: side, Scope: "turn", Path: "src/app.go"}); failed != nil {
		t.Fatal(failed)
	}
	payload, file := lastSplit(t, d)
	block := payload["layout"].(map[string]any)["block"].(map[string]any)
	if payload["anchor_id"] != side || payload["direction"] != "horizontal" || payload["side"] != "before" ||
		payload["ratio"] != 0.5 || block["label"] != "Diff: app.go" {
		t.Errorf("split %v", payload)
	}
	if filepath.Dir(file) != filepath.Join(d.p.State, "diff") {
		t.Errorf("patch file %s", file)
	}
	text, err := os.ReadFile(file)
	uiMust(t, err)
	info, err := os.Stat(file)
	uiMust(t, err)
	folder, err := os.Stat(filepath.Dir(file))
	uiMust(t, err)
	if string(text) != "@@ -1 +1 @@\n-old\n+new\n" || info.Mode().Perm() != 0o600 || folder.Mode().Perm() != 0o700 {
		t.Errorf("patch %q, mode %v, folder %v", text, info.Mode(), folder.Mode())
	}
	first := d.diffs[side]
	if sidecarWindow(t, d.rex, first).WindowID != tab || sidecarPanes(t, d.p)[first].Label != "Diff: app.go" {
		t.Fatalf("diff split %q not open", first)
	}

	if failed := call(wire.SidecarDiff{Sidecar: side, Scope: "turn", Path: "README.md"}); failed != nil {
		t.Fatal(failed)
	}
	second := d.diffs[side]
	if second == first || sidecarWindow(t, d.rex, first).WindowID != "" || sidecarWindow(t, d.rex, second).WindowID != tab {
		t.Errorf("first %q, second %q", first, second)
	}
	if closed := d.rex.Calls("block.close"); len(closed) != 1 || closed[0].BlockID != first {
		t.Errorf("closed %+v", closed)
	}

	d.update(testContext(t))
	if sidecarWindow(t, d.rex, second).WindowID != tab {
		t.Error("an update closed the diff split")
	}

	if shown, failed := d.toggle(testContext(t), wire.SidecarToggle{Tab: tab}); shown || failed != nil {
		t.Fatalf("toggle: %v, %v", shown, failed)
	}
	if sidecarWindow(t, d.rex, second).WindowID != "" || len(d.diffs) != 0 {
		t.Errorf("diff split left: %v", d.diffs)
	}
	if _, found := sidecarPanes(t, d.p)[second]; found {
		t.Error("ui.json keeps the diff split")
	}
}

func TestDiffRefused(t *testing.T) {
	d, _, side, call := diffTrial(t)
	for _, c := range []struct {
		name    string
		params  wire.SidecarDiff
		code    string
		message string
	}{
		{"no path", wire.SidecarDiff{Sidecar: side, Scope: "turn"}, wire.CodeBadParams, "a sidecar, a scope and a path are needed"},
		{"no scope", wire.SidecarDiff{Sidecar: side, Path: "README.md"}, wire.CodeBadParams, "a sidecar, a scope and a path are needed"},
		{"unknown sidecar", wire.SidecarDiff{Sidecar: "block:nope", Scope: "turn", Path: "README.md"}, wire.CodeNoAgent, "no sidecar block:nope"},
		{"unknown scope", wire.SidecarDiff{Sidecar: side, Scope: "pr", Path: "README.md"}, wire.CodeFailed, `no scope "pr"`},
		{"not in the scope", wire.SidecarDiff{Sidecar: side, Scope: "turn", Path: "go.mod"}, wire.CodeFailed, `no file "go.mod" in Last Turn`},
	} {
		if failed := call(c.params); failed == nil || failed.Code != c.code || failed.Message != c.message {
			t.Errorf("%s: %v", c.name, failed)
		}
	}
	if n := len(d.rex.Calls("session.new_split")); n != 1 || len(d.diffs) != 0 {
		t.Errorf("%d splits, diffs %v", n, d.diffs)
	}
	if found, _ := filepath.Glob(filepath.Join(d.p.State, "diff", "*")); len(found) != 0 {
		t.Errorf("patch files %v", found)
	}
}

func TestDiffSplitOfAClosedSidecar(t *testing.T) {
	d, _, side, call := diffTrial(t)
	if failed := call(wire.SidecarDiff{Sidecar: side, Scope: "turn", Path: "README.md"}); failed != nil {
		t.Fatal(failed)
	}
	split := d.diffs[side]
	d.rex.ClosePane(side)
	d.update(testContext(t))
	if sidecarWindow(t, d.rex, split).WindowID != "" || len(d.diffs) != 0 {
		t.Errorf("diff split %q left: %v", split, d.diffs)
	}
}

func TestDiffSplitOfAStoppedDaemon(t *testing.T) {
	d, tab, side, call := diffTrial(t)
	if failed := call(wire.SidecarDiff{Sidecar: side, Scope: "turn", Path: "README.md"}); failed != nil {
		t.Fatal(failed)
	}
	split := d.diffs[side]
	d.stop()
	d = startSidecars(t, d.rex, d.p)
	d.update(testContext(t))
	if sidecarWindow(t, d.rex, split).WindowID != "" {
		t.Errorf("diff split %q left", split)
	}
	if _, found := sidecarPanes(t, d.p)[split]; found {
		t.Error("ui.json keeps the diff split")
	}
	if sidecarWindow(t, d.rex, side).WindowID != tab {
		t.Error("the sidecar is closed")
	}
}

func TestDiffAfterTheCallerGaveUp(t *testing.T) {
	d, _, side, _ := diffTrial(t)
	req, cancel := context.WithCancel(testContext(t))
	cancel()
	if failed := d.diff(testContext(t), req, wire.SidecarDiff{Sidecar: side, Scope: "turn", Path: "README.md"}); failed == nil {
		t.Error("no error")
	}
	if n := len(d.rex.Calls("session.new_split")); n != 1 || len(d.diffs) != 0 {
		t.Errorf("%d splits, diffs %v", n, d.diffs)
	}
	if found, _ := filepath.Glob(filepath.Join(d.p.State, "diff", "*")); len(found) != 0 {
		t.Errorf("patch files %v", found)
	}
}

func TestSnapfeedChanges(t *testing.T) {
	data := diffData()
	s := &snapfeed{
		feeds: map[string]*feeding{
			"window:1": {follow: &follower{shownChanges: &data}},
			"window:2": {follow: &follower{}},
		},
		windows: map[string]string{"block:1": "window:1", "block:2": "window:2", "block:4": "window:1"},
	}
	if got, found := s.changes("block:1"); !found || got.Root != "/src/app" || len(got.Scopes) != 1 {
		t.Errorf("shown %+v, %v", got, found)
	}
	if got, found := s.changes("block:2"); !found || got.Scopes != nil {
		t.Errorf("none shown %+v, %v", got, found)
	}
	if got, found := s.changes("block:4"); !found || got.Root != "/src/app" {
		t.Errorf("another sidecar of the window %+v, %v", got, found)
	}
	if _, found := s.changes("block:3"); found {
		t.Error("a sidecar without a feed")
	}
}

func TestLeftoverPatchesRemoved(t *testing.T) {
	state := t.TempDir()
	left, err := writePatch(state, "+old\n")
	uiMust(t, err)
	other := filepath.Join(state, "diff", "notes.txt")
	uiMust(t, os.WriteFile(other, nil, 0o600))
	removePatches(state, slog.New(slog.DiscardHandler))
	found, _ := filepath.Glob(filepath.Join(state, "diff", "*"))
	if !slices.Equal(found, []string{other}) || filepath.Ext(left) != ".patch" {
		t.Errorf("left %v", found)
	}
	removePatches(t.TempDir(), slog.New(slog.DiscardHandler))
}
