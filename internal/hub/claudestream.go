package hub

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// claudeEvent is one line of `claude -p --output-format stream-json`.
type claudeEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Model   string `json:"model"`
	Cwd     string `json:"cwd"`
	Parent  string `json:"parent_tool_use_id"` // set in a subagent's events
	Message struct {
		Content []claudeBlock `json:"content"`
	} `json:"message"`
	Result  string   `json:"result"`
	IsError bool     `json:"is_error"`
	Errors  []string `json:"errors"`
}

type claudeBlock struct {
	Type  string         `json:"type"`
	Text  string         `json:"text"`
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
}

type claudeStream struct {
	pane    io.Writer
	answer  *os.File
	saveErr error
	cwd     string
	last    string // the last text of the answer that was shown
}

// showClaudeStream reads claude's events to their end, shows them in the pane as
// text and saves the plain answer. Until the result arrives the file holds the
// text so far, so a run ended early still leaves something to read. A failed
// write to the pane is ignored. One to the file is returned only at the end, as
// claude would stop if nobody read its events.
func showClaudeStream(events io.Reader, pane io.Writer, answer *os.File) error {
	s := claudeStream{pane: pane, answer: answer}
	lines := bufio.NewReader(events)
	for {
		line, err := lines.ReadBytes('\n')
		s.read(line)
		if errors.Is(err, io.EOF) {
			return s.saveErr
		}
		if err != nil {
			return errors.Join(s.saveErr, err)
		}
	}
}

func (s *claudeStream) read(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return
	}
	if trimmed[0] != '{' || !json.Valid(trimmed) {
		text := strings.TrimSuffix(string(line), "\n") + "\n"
		s.save(text)
		s.show(text)
		return
	}
	var event claudeEvent
	// The only error left is a field of another type. It stays empty, and the
	// others are still read.
	_ = json.Unmarshal(trimmed, &event)

	switch event.Type {
	case "system":
		if event.Subtype == "init" {
			s.cwd = event.Cwd
			s.show(event.Model + "\n\n")
		}
	case "assistant":
		for _, block := range event.Message.Content {
			s.block(block, event.Parent != "")
		}
	case "result":
		s.result(event)
	}
}

// block shows a part of a message. A subagent's text isn't part of the answer,
// but its tool calls still show.
func (s *claudeStream) block(block claudeBlock, subagent bool) {
	switch {
	case block.Type == "text" && block.Text != "" && !subagent:
		s.last = block.Text
		s.save(block.Text + "\n\n")
		s.show(block.Text + "\n\n")
	case block.Type == "tool_use":
		indent := ""
		if subagent {
			indent = "  "
		}
		s.show(indent + claudeToolLine(block, s.cwd) + "\n")
	}
}

func (s *claudeStream) result(event claudeEvent) {
	switch {
	case event.Result != "":
		// The whole answer is written anew, so earlier errors don't matter.
		_, err := s.answer.Seek(0, io.SeekStart)
		s.saveErr = errors.Join(err, s.answer.Truncate(0))
		s.save(event.Result + "\n")
		if event.Result != s.last {
			s.show(event.Result + "\n")
		}
	case event.IsError:
		message := event.Subtype
		if len(event.Errors) > 0 && event.Errors[0] != "" {
			message = event.Errors[0]
		}
		s.save("Error: " + message + "\n")
		s.show("Error: " + message + "\n")
	}
}

func (s *claudeStream) save(text string) {
	if _, err := s.answer.WriteString(text); s.saveErr == nil {
		s.saveErr = err
	}
}

// show writes text to the pane, without what could control the terminal.
func (s *claudeStream) show(text string) {
	lines := strings.Split(strings.ReplaceAll(text, "\t", "    "), "\n")
	for i, line := range lines {
		lines[i] = ui.Clean(line)
	}
	_, _ = io.WriteString(s.pane, strings.Join(lines, "\n"))
}

// claudeToolLine is a tool call on one short line: its name and what it works on.
func claudeToolLine(block claudeBlock, cwd string) string {
	line := "● " + block.Name
	for _, key := range []string{
		"file_path", "notebook_path", "path", "pattern", "command", "url", "query", "skill", "description",
	} {
		if detail, _ := block.Input[key].(string); detail != "" {
			if cwd != "" {
				detail = strings.TrimPrefix(detail, cwd+"/")
			}
			line += " " + detail
			break
		}
	}
	line = ui.Clean(line)
	if len(line) > 100 {
		line = strings.ToValidUTF8(line[:100], "") + "…"
	}
	return line
}
