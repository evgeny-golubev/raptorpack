package cli

import (
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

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
	if transcript.Decode(input, &line) != nil {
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
	if p, err := paths.New(); err == nil && agent.ValidID(id) {
		_ = statuslineSave(filepath.Join(folder(p), id+".json"), input)
	}
	if line.Model.DisplayName != "" {
		model = ui.Clean(line.Model.DisplayName)
	}
	printf(stdout, "%s · ctx %.0f%%\n", model, math.Floor(line.ContextWindow.Used))
	return 0
}

// statuslineSave replaces the file at once, since the daemon may be reading it.
func statuslineSave(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return files.Replace(path, data)
}
