package hub

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

const claudeInit = `{"type":"system","subtype":"init","model":"claude-x","cwd":"/w"}`

func claudeSays(text string) string {
	return `{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"text","text":"` + text + `"}]}}`
}

func claudeUses(name, input string) string {
	return `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"` + name + `","input":` + input + `}]}}`
}

func claudeAnswerFile(t *testing.T) *os.File {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "answer.md"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func checkClaudeAnswer(t *testing.T, file *os.File, want string) {
	t.Helper()
	saved, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != want {
		t.Errorf("saved: got %q, want %q", saved, want)
	}
}

func TestClaudeStream(t *testing.T) {
	for _, c := range []struct {
		name         string
		lines        []string
		shown, saved string
	}{
		{
			"only the result is saved",
			[]string{
				`{"type":"system","subtype":"hook_started"}`,
				claudeInit,
				claudeSays("Looking."),
				claudeUses("Read", `{"file_path":"/w/a/b.lua"}`),
				claudeUses("Bash", `{"command":"ls\n\u001b[31m-l","description":"List"}`),
				`{"type":"assistant","parent_tool_use_id":"t1","message":{"content":[{"type":"tool_use","name":"Grep","input":{"pattern":"x"}}]}}`,
				`{"type":"assistant","parent_tool_use_id":"t1","message":{"content":[{"type":"text","text":"inner"}]}}`,
				`{"type":"user","message":{"content":"tool result"}}`,
				claudeSays("Done."),
				`{"type":"result","subtype":"success","is_error":false,"result":"Done."}`,
			},
			"claude-x\n\nLooking.\n\n● Read a/b.lua\n● Bash ls -l\n  ● Grep x\nDone.\n\n",
			"Done.\n",
		},
		{
			"a run ended early keeps its text and what isn't JSON",
			[]string{claudeInit, claudeSays("So far."), "not json", "", `{"type":"assis`},
			"claude-x\n\nSo far.\n\nnot json\n{\"type\":\"assis\n",
			"So far.\n\nnot json\n{\"type\":\"assis\n",
		},
		{
			"an error without a result is added to the text",
			[]string{
				claudeInit,
				claudeSays("So far."),
				`{"type":"result","subtype":"error_max_turns","is_error":true,"errors":["Too many turns"]}`,
			},
			"claude-x\n\nSo far.\n\nError: Too many turns\n",
			"So far.\n\nError: Too many turns\n",
		},
		{
			"an error without a message shows its kind",
			[]string{`{"type":"result","subtype":"error_max_turns","is_error":true}`},
			"Error: error_max_turns\n",
			"Error: error_max_turns\n",
		},
		{
			"a result not shown yet is shown",
			[]string{claudeInit, `{"type":"result","is_error":true,"result":"API Error"}`},
			"claude-x\n\nAPI Error\n",
			"API Error\n",
		},
		{
			"an empty result keeps the text",
			[]string{claudeSays("So far."), `{"type":"result","subtype":"success","is_error":false,"result":""}`},
			"So far.\n\n",
			"So far.\n\n",
		},
		{
			"a long tool line is cut between characters",
			[]string{claudeUses("Bash", `{"command":"`+strings.Repeat("é", 200)+`"}`)},
			"● Bash " + strings.Repeat("é", 45) + "…\n",
			"",
		},
		{
			"unknown events and fields of another type",
			[]string{
				`{"type":"news","result":"no"}`,
				`{"type":5}`,
				`{"type":"system","subtype":"init","cwd":["/w"],"model":"claude-x"}`,
				`{"type":"assistant","message":"no"}`,
				`{"type":"assistant","message":{"content":[7,{"type":"text","text":{}},{"type":"text","text":"Still here."}]}}`,
				claudeUses("Read", `"a"`),
				claudeUses("Glob", `{"path":1,"pattern":"*.go"}`),
				`{"type":"result","is_error":false,"result":{"a":1}}`,
			},
			"claude-x\n\nStill here.\n\n● Read\n● Glob *.go\n",
			"Still here.\n\n",
		},
		{
			"a very long line",
			[]string{
				`{"type":"user","message":{"content":[{"type":"tool_result","content":"` + strings.Repeat("x", 2<<20) + `"}]}}`,
				`{"type":"result","result":"Done."}`,
			},
			"Done.\n",
			"Done.\n",
		},
		{
			"nothing shown can control the terminal, and the answer stays as it is",
			[]string{
				`{"type":"system","subtype":"init","model":"claude\u001b[2J-x"}`,
				claudeSays(`a\u001b]0;title\u0007b\r\u0008\n\tc\u009b`),
				"raw\x1b[31m\x07 line",
			},
			"claude-x\n\nab \n    c\n\nraw line\n",
			"a\x1b]0;title\x07b\r\b\n\tc\u009b\n\nraw\x1b[31m\x07 line\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			var pane bytes.Buffer
			answer := claudeAnswerFile(t)
			if err := showClaudeStream(strings.NewReader(strings.Join(c.lines, "\n")), &pane, answer); err != nil {
				t.Fatal(err)
			}
			if got := pane.String(); got != c.shown {
				t.Errorf("shown: got %q, want %q", got, c.shown)
			}
			checkClaudeAnswer(t, answer, c.saved)
		})
	}
}

func TestClaudeStreamIsLive(t *testing.T) {
	events, agent := io.Pipe()
	shown, pane := io.Pipe()
	answer := claudeAnswerFile(t)
	done := make(chan error, 1)
	go func() { done <- showClaudeStream(events, pane, answer) }()

	_, _ = io.WriteString(agent, claudeSays("So far.")+"\n")
	text := make([]byte, len("So far.\n\n"))
	if _, err := io.ReadFull(shown, text); err != nil || string(text) != "So far.\n\n" {
		t.Errorf("shown while claude works: got %q, %v", text, err)
	}
	checkClaudeAnswer(t, answer, "So far.\n\n")
	_ = agent.Close()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

type closedClaudePane struct{}

func (closedClaudePane) Write([]byte) (int, error) { return 0, errors.New("the pane is closed") }

func TestClaudeStreamWithoutPane(t *testing.T) {
	answer := claudeAnswerFile(t)
	events := claudeInit + "\n" + `{"type":"result","result":"Done."}`
	if err := showClaudeStream(strings.NewReader(events), closedClaudePane{}, answer); err != nil {
		t.Error(err)
	}
	checkClaudeAnswer(t, answer, "Done.\n")
}

func TestClaudeStreamAnswerNotSaved(t *testing.T) {
	answer := claudeAnswerFile(t)
	_ = answer.Close()
	var pane bytes.Buffer
	events := "one\n" + `{"type":"result","result":"Done."}` + "\ntwo\n"
	if err := showClaudeStream(strings.NewReader(events), &pane, answer); !errors.Is(err, os.ErrClosed) {
		t.Errorf("got error %v, want %v", err, os.ErrClosed)
	}
	if got := pane.String(); got != "one\nDone.\ntwo\n" {
		t.Errorf("shown: got %q", got)
	}
}

func TestClaudeStreamReadError(t *testing.T) {
	answer := claudeAnswerFile(t)
	broken := errors.New("broken")
	events := io.MultiReader(strings.NewReader("one\ntwo"), iotest.ErrReader(broken))
	if err := showClaudeStream(events, io.Discard, answer); !errors.Is(err, broken) {
		t.Errorf("got error %v, want %v", err, broken)
	}
	checkClaudeAnswer(t, answer, "one\ntwo\n")
}
