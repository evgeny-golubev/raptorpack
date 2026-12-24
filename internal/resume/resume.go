// Package resume keeps the record of what each pane needs typed to bring its
// agent or program back after a restart of Rex Server. RaptorPack's Lua
// plugin types it.
package resume

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/evgeny-golubev/raptorpack/internal/files"
)

const (
	// File is the record of the Rex instance that runs now.
	File = "resume.json"
	// PrevFile is the record of the instance before it, kept by Rotate.
	PrevFile = "resume.prev.json"
	// Version is the record's format.
	Version = 1
)

// Kind is what runs in a pane.
type Kind string

const (
	Agent   Kind = "agent"
	Program Kind = "program"
	Shell   Kind = "shell"
)

// Pane is one restorable pane. Command is the exact text to type, without the
// cd and the newline; a shell has none.
type Pane struct {
	SessionID string `json:"session_id"`
	BlockID   string `json:"block_id"`
	WindowID  string `json:"window_id"`
	Label     string `json:"label"`
	Cwd       string `json:"cwd"`
	Kind      Kind   `json:"kind"`
	Command   string `json:"command,omitempty"`
}

// Record is resume.json.
type Record struct {
	Version  int    `json:"version"`
	Instance string `json:"instance"`
	SavedAt  int64  `json:"saved_at"`
	Panes    []Pane `json:"panes"`
}

// Write replaces the record at path whole, readable only by the user.
func Write(path string, rec Record) error {
	rec.Version = Version
	if rec.Panes == nil {
		rec.Panes = []Pane{}
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := files.WriteTemp(path, data, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp) }()
	return os.Rename(temp, path)
}

// Rotate moves dir's record to PrevFile when it is another instance's, so a
// daemon that outlives Rex never overwrites what Lua is about to type, and
// returns its panes.
func Rotate(dir, instance string) ([]Pane, error) {
	path := filepath.Join(dir, File)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec Record
	if json.Unmarshal(data, &rec) == nil && rec.Instance == instance {
		return nil, nil
	}
	return rec.Panes, os.Rename(path, filepath.Join(dir, PrevFile))
}
