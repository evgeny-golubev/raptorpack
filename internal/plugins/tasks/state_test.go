package tasks

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestReadState(t *testing.T) {
	for name, c := range map[string]struct {
		file string
		want savedState
	}{
		"1.x": {`{"review":{"last":"2026-12-17","streak":4},"snoozed":[],"moves":{"a1":2},
			"hidden_lists":{"L2":true},"default_list":"L1","changed_at":1766000000}`,
			savedState{HiddenLists: map[string]bool{"L2": true}, DefaultList: "L1"}},
		"an empty table as []": {`{"hidden_lists":[],"default_list":"L1"}`, savedState{DefaultList: "L1"}},
		"broken":               {`{"default_list":"L1",`, savedState{}},
		"no object":            {`[]`, savedState{}},
	} {
		path := filepath.Join(t.TempDir(), GoogleStateFile)
		if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := readState(path); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s reads as %+v, want %+v", name, got, c.want)
		}
	}
	if got := readState(filepath.Join(t.TempDir(), GoogleStateFile)); !reflect.DeepEqual(got, savedState{}) {
		t.Errorf("a missing file reads as %+v", got)
	}
}

func TestStateLockWaits(t *testing.T) {
	dir := t.TempDir()
	unlock, err := StateLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := StateLock(dir); err == nil {
		t.Error("two hold the lock")
	}
	if waited := time.Since(start); waited < stateLockLimit {
		t.Errorf("waited %v, want %v", waited, stateLockLimit)
	}
	unlock()
	unlock, err = StateLock(dir)
	if err != nil {
		t.Fatalf("after the unlock: %v", err)
	}
	unlock()
}
