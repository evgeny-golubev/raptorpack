package tasks

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// stateHelperEnv names the state file that TestStateHelperProcess changes, when
// TestStateTwoProcesses runs it in a process of its own. It starts once the file
// stateHelperGo names exists, so that the processes overlap.
const (
	stateHelperEnv = "RAPTORPACK_TEST_STATE_FILE"
	stateHelperGo  = "RAPTORPACK_TEST_STATE_GO"
)

const stateHelperChanges = 50

func TestStateHelperProcess(t *testing.T) {
	path := os.Getenv(stateHelperEnv)
	if path == "" {
		t.Skip("run by TestStateTwoProcesses")
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := os.Stat(os.Getenv(stateHelperGo)); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatal(err)
		}
	}
	own := strconv.Itoa(os.Getpid())
	for i := range stateHelperChanges {
		if _, err := changeState(path, func(s *savedState) {
			s.Moves["shared"]++
			s.Moves[own] = i + 1
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStateTwoProcesses(t *testing.T) {
	testenv.Isolate(t)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path, start := filepath.Join(dir, RemindersStateFile), filepath.Join(dir, "go")
	pids := make([]string, 2)
	var wg sync.WaitGroup
	for i := range pids {
		cmd := exec.Command(binary, "-test.run=^TestStateHelperProcess$", "-test.count=1")
		cmd.Env = append(os.Environ(), stateHelperEnv+"="+path, stateHelperGo+"="+start)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pids[i] = strconv.Itoa(cmd.Process.Pid)
		wg.Go(func() {
			if err := cmd.Wait(); err != nil {
				t.Errorf("process %s: %v\n%s", pids[i], err, &out)
			}
		})
	}
	if err := os.WriteFile(start, nil, 0o600); err != nil {
		t.Error(err)
	}
	wg.Wait()
	s := readState(path)
	want := map[string]int{"shared": 2 * stateHelperChanges, pids[0]: stateHelperChanges, pids[1]: stateHelperChanges}
	if !reflect.DeepEqual(s.Moves, want) {
		t.Errorf("moves = %v, want %v", s.Moves, want)
	}
}

func TestStateBrokenFileKeptAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), GoogleStateFile)
	broken := []byte(`{"review": {"last": "2026-12-17",`)
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	if s := readState(path); s.Review != (reviewRecord{}) || s.Moves == nil {
		t.Errorf("a broken file reads as %+v, want an empty state", s)
	}
	if _, err := os.Stat(path + ".broken"); err == nil {
		t.Error("a read without the lock kept the file aside")
	}
	if _, err := changeState(path, func(s *savedState) { s.Prompted = "2026-12-18" }); err != nil {
		t.Fatal(err)
	}
	if aside, err := os.ReadFile(path + ".broken"); err != nil || string(aside) != string(broken) {
		t.Errorf("kept aside: %q, %v; want %q", aside, err, broken)
	}
	if s := readState(path); s.Prompted != "2026-12-18" {
		t.Errorf("prompted = %q after the change", s.Prompted)
	}
}

func TestStateUnknownFieldsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), GoogleStateFile)
	file := `{"provider": "google", "future": {"a": [1, 2]}, "review": {"last": "2026-12-17", "streak": 3}}`
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := changeState(path, func(s *savedState) { s.Review.Streak++ }); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &got)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got["provider"] != "google" || !reflect.DeepEqual(got["future"], map[string]any{"a": []any{1.0, 2.0}}) {
		t.Errorf("unknown fields lost: %s", data)
	}
	if !reflect.DeepEqual(got["review"], map[string]any{"last": "2026-12-17", "streak": 4.0}) {
		t.Errorf("review = %v", got["review"])
	}
}

// A file as 1.x writes it, where an empty table may come out as [].
func TestStateFrom1x(t *testing.T) {
	path := filepath.Join(t.TempDir(), RemindersStateFile)
	file := `{"review":{"last":"2026-12-17","streak":4},"prompted":"2026-12-18","snoozed":[],
		"dues":{"a1":"2026-12-18"},"moves":{"a1":2},"proposals":{"a1":{"note":"swam"},"b2":{"note":""}},
		"hidden_lists":{"L2":true},"default_list":"L1","changed_at":1766000000}`
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	want := savedState{
		Review:      reviewRecord{Last: "2026-12-17", Streak: 4},
		Prompted:    "2026-12-18",
		Snoozed:     map[string]string{},
		Dues:        map[string]string{"a1": "2026-12-18"},
		Moves:       map[string]int{"a1": 2},
		Proposals:   map[string]string{"a1": "swam", "b2": ""},
		Moving:      map[string]int64{},
		HiddenLists: map[string]bool{"L2": true},
		DefaultList: "L1",
		ChangedAt:   1766000000,
		others:      map[string]json.RawMessage{},
	}
	if got := readState(path); !reflect.DeepEqual(got, want) {
		t.Fatalf("read %+v\nwant %+v", got, want)
	}
	if _, err := changeState(path, func(*savedState) {}); err != nil {
		t.Fatal(err)
	}
	if got := readState(path); !reflect.DeepEqual(got, want) {
		t.Errorf("after a write %+v\nwant %+v", got, want)
	}
	var written map[string]json.RawMessage
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &written); err != nil {
		t.Fatal(err)
	}
	if string(written["snoozed"]) != "{}" || string(written["proposals"]) == "" {
		t.Errorf("written: %s", data)
	}
}

func TestStateMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), GoogleStateFile)
	s := readState(path)
	if s.Snoozed == nil || s.Dues == nil || s.Moves == nil || s.Proposals == nil {
		t.Errorf("a missing file reads as %+v, want empty maps", s)
	}
	if _, err := changeState(path, func(s *savedState) { s.Proposals["a1"] = "done" }); err != nil {
		t.Fatal(err)
	}
	if got := readState(path).Proposals; !reflect.DeepEqual(got, map[string]string{"a1": "done"}) {
		t.Errorf("proposals = %v", got)
	}
}

func TestStateUnreadableFileStays(t *testing.T) {
	path := filepath.Join(t.TempDir(), GoogleStateFile)
	if err := os.WriteFile(path, []byte(`{"prompted":"2026-12-17"}`), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("the file is readable anyway, as for root")
	}
	if _, err := changeState(path, func(s *savedState) { s.Prompted = "2026-12-18" }); err == nil {
		t.Error("no error for a file that can't be read")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if s := readState(path); s.Prompted != "2026-12-17" {
		t.Errorf("prompted = %q, want the file unchanged", s.Prompted)
	}
}

func TestStateLockWaits(t *testing.T) {
	dir := t.TempDir()
	unlock, err := StateLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := changeState(filepath.Join(dir, GoogleStateFile), func(*savedState) {}); err == nil {
		t.Error("a change went ahead while another held the lock")
	}
	if waited := time.Since(start); waited < stateLockLimit {
		t.Errorf("waited %v, want %v", waited, stateLockLimit)
	}
	unlock()
	if _, err := changeState(filepath.Join(dir, GoogleStateFile), func(*savedState) {}); err != nil {
		t.Errorf("after the unlock: %v", err)
	}
}

func TestStateNoteMoves(t *testing.T) {
	today := time.Date(2026, 12, 18, 9, 0, 0, 0, time.Local)
	s := readState(filepath.Join(t.TempDir(), GoogleStateFile))
	s.Dues = map[string]string{"moved": "2026-12-17", "first": "", "cleared": "2026-12-17", "same": "2026-12-18", "closed": "2026-12-10", "gone": "2026-12-01"}
	s.Moves = map[string]int{"moved": 1, "closed": 3, "gone": 2}
	s.Proposals = map[string]string{"moved": "", "closed": "did it", "moving": "shipped", "was moving": "shipped"}
	s.Snoozed = map[string]string{"slip moved": "2026-12-18", "split first": "2026-12-17"}
	// Another process is moving one task, and a move of the other ended long ago.
	s.Moving = map[string]int64{"moving": today.Add(-time.Minute).Unix(), "was moving": today.Add(-time.Hour).Unix()}
	s.noteMoves([]list{{ID: "L1", Tasks: []task{
		{ID: "moved", Due: "2026-12-19", Status: statusOpen},
		{ID: "first", Due: "2026-12-20", Status: statusOpen},
		{ID: "cleared", Due: "", Status: statusOpen},
		{ID: "same", Due: "2026-12-18", Status: statusOpen},
		{ID: "closed", Due: "2026-12-11", Status: statusCompleted},
		{ID: "new", Due: "2026-12-21", Status: statusOpen},
	}}}, today)
	for _, c := range []struct {
		name      string
		got, want any
	}{
		{"dues", s.Dues, map[string]string{"moved": "2026-12-19", "first": "2026-12-20", "cleared": "", "same": "2026-12-18", "new": "2026-12-21"}},
		{"moves", s.Moves, map[string]int{"moved": 2}},
		{"proposals", s.Proposals, map[string]string{"moved": "", "moving": "shipped"}},
		{"snoozed", s.Snoozed, map[string]string{"slip moved": "2026-12-18"}},
		{"moving", s.Moving, map[string]int64{"moving": today.Add(-time.Minute).Unix()}},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
	// A due day set again after it was cleared isn't a move either.
	s.noteMoves([]list{{Tasks: []task{{ID: "cleared", Due: "2026-12-22", Status: statusOpen}}}}, today)
	if n := s.Moves["cleared"]; n != 0 {
		t.Errorf("moves of a task dated again = %d, want 0", n)
	}
}
