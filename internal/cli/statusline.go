package cli

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
)

// The same IDs as in internal/agent. The ID becomes a file name, so a path in
// it must not get through.
var statuslineID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

const statuslineMax = 4 << 20

// runStatusline says nothing about what goes wrong, since the agent would show
// that in its status line.
func runStatusline(args []string, stdin io.Reader, stdout, _ io.Writer) int {
	input, err := io.ReadAll(io.LimitReader(stdin, statuslineMax))
	if err != nil || len(args) != 1 {
		return 0
	}
	var line struct {
		SessionID      string `json:"session_id"`
		ConversationID string `json:"conversation_id"`
		Model          struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
		ContextWindow struct {
			Used float64 `json:"used_percentage"`
		} `json:"context_window"`
	}
	err = json.Unmarshal(input, &line)
	if _, wrongType := errors.AsType[*json.UnmarshalTypeError](err); err != nil && !wrongType {
		return 0
	}

	var model, id string
	var folder func(paths.Paths) string
	switch args[0] {
	case "claude":
		model, id, folder = "Claude", line.SessionID, paths.Paths.ClaudeStatusline
	case "agy":
		model, id, folder = "agy", line.ConversationID, paths.Paths.AgyStatusline
	default:
		return 0
	}
	if p, err := paths.New(); err == nil && statuslineID.MatchString(id) {
		_ = statuslineSave(filepath.Join(folder(p), id+".json"), input)
	}
	if line.Model.DisplayName != "" {
		model = plain(line.Model.DisplayName)
	}
	printf(stdout, "%s · ctx %.0f%%\n", model, math.Floor(line.ContextWindow.Used))
	return 0
}

// statuslineSave replaces the file at once, since the daemon may be reading it.
func statuslineSave(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, err = temp.Write(data)
	if err = errors.Join(err, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
