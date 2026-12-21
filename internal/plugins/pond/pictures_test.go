//go:build pictures

package pond

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

// TestPictures writes the Crabs strip of the README's picture, with made-up
// agents, for the pane's TestPictures. See internal/pane/pictures_test.go.
func TestPictures(t *testing.T) {
	out := os.Getenv("PICTURES_OUT")
	if out == "" {
		t.Skip("PICTURES_OUT isn't set")
	}
	now := time.Date(2026, 12, 16, 14, 32, 0, 0, time.UTC).Unix()
	ago := func(seconds int64) int64 { return now - seconds }
	working, idle := string(agent.Working), string(agent.Idle)
	exit := 0
	tab := plugin.Tab{
		Agents: []plugin.TabAgent{
			{Block: "b1", Agent: string(agent.Claude), Name: "claude-1", Model: "claude-opus-5-5", Effort: "high",
				State: working, Started: ago(4380), Focused: true, Subagents: []plugin.TabSubagent{
					{Type: "Explore", Description: "Find the cart totals", Started: ago(95)},
					{Type: "general-purpose", Description: "Write discount tests", Started: ago(40)},
				}},
			{Block: "b2", Agent: string(agent.Codex), Name: "codex-1", Model: "gpt-5.5", Effort: "xhigh", State: working, Started: ago(2700)},
			{Block: "b3", Agent: string(agent.Agy), Name: "agy-1", Model: "Gemini 4 Neon", State: string(agent.Blocked), Started: ago(1500)},
			{Block: "b4", Agent: string(agent.Pi), Name: "pi-1", Model: "claude-sonnet-5", State: working, Started: ago(600)},
			{Block: "b5", Agent: string(agent.OpenCode), Name: "opencode-1", Model: "kimi-k3", State: idle, Started: ago(7200)},
		},
		Panes: []plugin.TabPane{
			{Block: "b6", Program: "zsh", Cwd: "/home/dev/src/shop", Exit: &exit},
		},
	}
	// On frame 9 no crab blinks, and the shell crab's z stays beside it.
	rows, _, _ := scene(199, 3, tab, nil, 9, now, "") // a strip of 200 columns, without the last one
	writeMessages(t, filepath.Join(out, "renders", "pond"), plugin.Render{Rows: rows})
}

// writeMessages writes the messages as the plugin sends them.
func writeMessages(t *testing.T, file string, messages ...plugin.Message) {
	t.Helper()
	var data []byte
	for _, m := range messages {
		line, err := plugin.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, line...)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
