package tasks

import (
	"encoding/json"
	"os"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
)

// The state files in data_dir have the names and fields of 1.x, so that
// `setup --import` can copy them.
const (
	GoogleStateFile    = "tasks_state.json"
	RemindersStateFile = "reminders_state.json"
)

const stateLockLimit = time.Second

// savedState is what the views need of a source's state file. 1.x and 2.0 keep
// more in it, so nothing here writes the file.
type savedState struct {
	HiddenLists map[string]bool `json:"hidden_lists"`
	DefaultList string          `json:"default_list"`
}

// readState takes a missing, unreadable or broken file as empty, and a field of
// the wrong type as missing: 1.x may write an empty table as [].
func readState(path string) (s savedState) {
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

// StateLock locks the folder itself, so it needs no lock file beside the state
// files. 2.0 takes it to change them, and setup --import to copy them.
func StateLock(folder string) (unlock func(), err error) {
	return files.LockFolder(folder, stateLockLimit)
}
