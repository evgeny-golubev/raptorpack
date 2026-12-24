package resume

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, File)
	rec := Record{Instance: "inst-1", SavedAt: 1798018200, Panes: []Pane{
		{SessionID: "s1", BlockID: "b1", WindowID: "w1", Label: "claude", Cwd: "/w", Kind: Agent, Command: "claude --resume x"},
		{SessionID: "s1", BlockID: "b2", WindowID: "w1", Cwd: "/w", Kind: Shell},
	}}
	if err := Write(path, rec); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("files %v, want only %s", entries, File)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Record
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	rec.Version = Version
	if !reflect.DeepEqual(got, rec) {
		t.Errorf("read back %+v, want %+v", got, rec)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	pane := raw["panes"].([]any)[1].(map[string]any)
	if _, ok := pane["command"]; ok || pane["kind"] != "shell" {
		t.Errorf("shell pane %v, want kind shell and no command", pane)
	}
}

func TestWriteEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), File)
	if err := Write(path, Record{Instance: "i"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if panes, ok := raw["panes"].([]any); !ok || len(panes) != 0 {
		t.Errorf("panes %v, want []", raw["panes"])
	}
}

func TestRotate(t *testing.T) {
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		var rec Record
		_ = json.Unmarshal(data, &rec)
		return rec.Instance
	}
	dir := t.TempDir()
	cur, prev := filepath.Join(dir, File), filepath.Join(dir, PrevFile)

	if _, err := Rotate(dir, "new"); err != nil {
		t.Errorf("no record: %v", err)
	}
	if err := Write(cur, Record{Instance: "new"}); err != nil {
		t.Fatal(err)
	}
	if old, err := Rotate(dir, "new"); err != nil || old != nil {
		t.Fatalf("its own record: %v, %v", old, err)
	}
	if read(cur) != "new" || read(prev) != "" {
		t.Errorf("own record moved: current %q, prev %q", read(cur), read(prev))
	}

	panes := []Pane{{BlockID: "b1", Kind: Program, Command: "less x"}}
	if err := Write(cur, Record{Instance: "old", Panes: panes}); err != nil {
		t.Fatal(err)
	}
	if old, err := Rotate(dir, "new"); err != nil || !slices.Equal(old, panes) {
		t.Fatalf("the old panes: %v, %v", old, err)
	}
	if _, err := os.Stat(cur); !os.IsNotExist(err) {
		t.Errorf("another instance's record still at %s", File)
	}
	if read(prev) != "old" {
		t.Errorf("prev %q, want old", read(prev))
	}
}
