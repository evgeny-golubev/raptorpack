package changes

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
)

// lockLimit waits for other sidecars, but never long.
const lockLimit = time.Second

// Saved is settings.json in data_dir, which all sidecars share.
type Saved struct {
	Tree     bool                       `json:"tree"`
	Folded   map[string]map[string]bool `json:"folded,omitempty"`   // by repository and folder
	Imported bool                       `json:"imported,omitempty"` // setup --import copied 1.x's settings, which it does once
}

// SettingsFile is where Saved is.
func SettingsFile(dataDir string) string { return filepath.Join(dataDir, "settings.json") }

// ReadSaved starts anew when the file is missing or broken. One that can't be
// read is an error too, so that it isn't replaced.
func ReadSaved(dataDir string) (Saved, error) {
	var s Saved
	data, err := os.ReadFile(SettingsFile(dataDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Saved{}, err
	}
	if err != nil || json.Unmarshal(data, &s) != nil {
		return Saved{}, nil
	}
	return s, nil
}

// ChangeSaved changes the file under the lock that every sidecar takes. It drops
// the folds of a repository that is gone.
func ChangeSaved(dataDir string, change func(*Saved)) error {
	unlock, err := files.Lock(filepath.Join(dataDir, "lock"), lockLimit)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := ReadSaved(dataDir)
	if err != nil {
		return err
	}
	change(&s)
	for repository, folders := range s.Folded {
		if _, err := os.Stat(repository); len(folders) == 0 || errors.Is(err, fs.ErrNotExist) {
			delete(s.Folded, repository)
		}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return files.Replace(SettingsFile(dataDir), append(data, '\n'))
}
