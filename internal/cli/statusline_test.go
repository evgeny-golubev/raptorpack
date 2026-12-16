package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// statuslineRun returns what is printed, and checks that nothing else is said.
func statuslineRun(t *testing.T, agent, input string) string {
	t.Helper()
	var stdout, stderr strings.Builder
	code := Main([]string{"statusline", agent}, strings.NewReader(input), &stdout, &stderr)
	if code != 0 || stderr.Len() > 0 {
		t.Errorf("%s with %q: exit code %d, stderr %q", agent, input, code, stderr.String())
	}
	return stdout.String()
}

func statuslineFiles(t *testing.T, root string) (files []string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestStatuslineSavesAndPrints(t *testing.T) {
	testenv.Isolate(t)
	home, moved := os.Getenv("HOME"), t.TempDir()
	for _, c := range []struct{ agent, config, id, file string }{
		{"claude", "", "session_id", home + "/.claude/state/statusline/a-1.json"},
		{"claude", "some/folder", "session_id", home + "/.claude/state/statusline/a-1.json"},
		{"claude", moved, "session_id", moved + "/state/statusline/a-1.json"},
		{"agy", moved, "conversation_id", home + "/.gemini/antigravity-cli/state/statusline/a-1.json"},
	} {
		t.Setenv("CLAUDE_CONFIG_DIR", c.config)
		for _, used := range []string{"41.9", "8"} {
			input := `{ "` + c.id + `":"a-1", "model":{"display_name":"Big\u001b Model"}, "context_window":{"used_percentage":` + used + `}, "other":[1]}` + "\n"
			want := "Big Model · ctx " + strings.TrimSuffix(used, ".9") + "%\n"
			if got := statuslineRun(t, c.agent, input); got != want {
				t.Errorf("%s prints %q, want %q", c.agent, got, want)
			}
			if got, err := os.ReadFile(c.file); err != nil || string(got) != input {
				t.Errorf("%s has %q, %v", c.file, got, err)
			}
		}
		if files := statuslineFiles(t, filepath.Dir(c.file)); len(files) != 1 {
			t.Errorf("files %q", files)
		}
		if err := os.Remove(c.file); err != nil {
			t.Fatal(err)
		}
	}
	if files := statuslineFiles(t, os.Getenv("RAPTORPACK_HOME")); len(files) > 0 {
		t.Errorf("in raptorpack's own folder: %q", files)
	}
}

func TestStatuslineBadInput(t *testing.T) {
	testenv.Isolate(t)
	home := os.Getenv("HOME")
	for input, want := range map[string]string{
		``:              "",
		`{`:             "",
		`{"model":1}`:   "X · ctx 0%\n",
		`[]`:            "X · ctx 0%\n",
		`{"model":{}}`:  "X · ctx 0%\n",
		`{"ID":7}`:      "X · ctx 0%\n",
		`{"ID":""}`:     "X · ctx 0%\n",
		`{"ID":".."}`:   "X · ctx 0%\n",
		`{"ID":"a/b"}`:  "X · ctx 0%\n",
		`{"ID":"/a"}`:   "X · ctx 0%\n",
		`{"ID":"a\n"}`:  "X · ctx 0%\n",
		`{"ID":"a.b"}`:  "X · ctx 0%\n",
		`{"ID":"../x"}`: "X · ctx 0%\n",
		`{"model":{"display_name":"M"},"context_window":{"used_percentage":null}}`: "M · ctx 0%\n",
	} {
		for agent, c := range map[string][2]string{"claude": {"session_id", "Claude"}, "agy": {"conversation_id", "agy"}} {
			got := statuslineRun(t, agent, strings.Replace(input, "ID", c[0], 1))
			if want := strings.Replace(want, "X", c[1], 1); got != want {
				t.Errorf("%s with %s prints %q, want %q", agent, input, got, want)
			}
		}
	}
	if got := statuslineRun(t, "codex", `{"session_id":"a"}`); got != "" {
		t.Errorf("codex prints %q", got)
	}
	if files := statuslineFiles(t, home); len(files) > 0 {
		t.Errorf("saved %q", files)
	}

	// A folder that can't be made doesn't change what is shown.
	if err := os.WriteFile(filepath.Join(home, ".claude"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := statuslineRun(t, "claude", `{"session_id":"a"}`); got != "Claude · ctx 0%\n" {
		t.Errorf("prints %q", got)
	}
}
