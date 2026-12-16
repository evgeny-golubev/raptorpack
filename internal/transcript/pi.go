package transcript

import (
	"cmp"
	"encoding/json"
	"regexp"
	"strings"
)

func init() {
	parsers["pi"] = piParser{}
}

// piParser reads Pi's sessions. A subagent's is a session of its own. Pi records
// no permission checks.
type piParser struct{}

type piRecord struct {
	Type          string
	Timestamp     string
	Cwd           string    // of session
	ModelID       string    // of model_change
	ThinkingLevel string    // of thinking_level_change
	Name          *string   // of session_info; "" takes the title away
	Message       piMessage // of message
}

type piMessage struct {
	Role       string // user, assistant or toolResult
	Content    piContent
	Model      string
	StopReason string
	Usage      struct{ Input, CacheRead, CacheWrite int64 }

	// Of toolResult.
	ToolCallID string
	IsError    bool
	Details    struct{ Diff string }
}

type piPart struct {
	Type      string // text, thinking or toolCall
	Text      string
	ID        string
	Name      string
	Arguments piArguments
}

type piArguments struct {
	ToolInput
	Content   string // of write
	Agent     string // of subagent
	Question  string
	Prompt    string
	Questions []piQuestion `json:"questions"` // the tag hides the one in ToolInput
}

// piContent is a list of parts, or only a text.
type piContent []piPart

func (c *piContent) UnmarshalJSON(data []byte) error {
	var text string
	if json.Unmarshal(data, &text) == nil {
		*c = piContent{{Type: "text", Text: text}}
		return nil
	}
	return decode(data, (*[]piPart)(c))
}

func (c piContent) text() string {
	var texts []string
	for _, part := range c {
		if part.Type == "text" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// piQuestion is an object with the question, or only its text.
type piQuestion string

func (q *piQuestion) UnmarshalJSON(data []byte) error {
	if json.Unmarshal(data, (*string)(q)) == nil {
		return nil
	}
	var object struct{ Question, Prompt string }
	err := decode(data, &object)
	*q = piQuestion(cmp.Or(object.Question, object.Prompt))
	return err
}

func (piParser) Record(s *State, line []byte) error {
	var r piRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	s.At = cmp.Or(r.Timestamp, s.At)
	switch r.Type {
	case "session":
		s.Root = cmp.Or(r.Cwd, s.Root)
	case "model_change":
		s.Model = cmp.Or(r.ModelID, s.Model)
	case "thinking_level_change":
		s.Effort = cmp.Or(r.ThinkingLevel, s.Effort)
	case "session_info":
		if r.Name != nil {
			s.Title = *r.Name
		}
	case "compaction":
		s.compacted()
	case "message":
		switch r.Message.Role {
		case "user":
			// An answer ends the questions asked before it.
			clear(s.Waiting)
			s.addPrompt(piPrompt(r.Message.Content.text()))
		case "assistant":
			piAssistant(s, r.Message)
		case "toolResult":
			piToolResult(s, r.Message)
		}
	}
	return nil
}

// piPrompt is a prompt as it is listed, a loaded skill by its name, or "" for
// text that Pi added.
func piPrompt(text string) string {
	text = strings.Trim(text, space)
	if rest, ok := strings.CutPrefix(text, `<skill name="`); ok {
		if name, _, ok := strings.Cut(rest, `"`); ok && name != "" {
			return "/skill:" + name
		}
	}
	if strings.HasPrefix(text, "<") {
		return ""
	}
	return text
}

func (m piMessage) context() int64 {
	return max(0, m.Usage.Input+m.Usage.CacheRead+m.Usage.CacheWrite)
}

func piAssistant(s *State, m piMessage) {
	s.Requests++
	s.Model = cmp.Or(m.Model, s.Model)
	s.Context = cmp.Or(m.context(), s.Context)
	for _, part := range m.Content {
		switch {
		case part.Type == "text" && strings.Trim(part.Text, space) != "":
			s.reply(part.Text)
		case part.Type == "toolCall" && part.ID != "":
			piToolCall(s, part)
		}
	}
	if m.StopReason == "" || m.StopReason == "toolUse" || s.Turn.MS != nil {
		return
	}
	if ms, ok := s.elapsed(); ok {
		s.Turn.MS = &ms
		s.ClaudeMS += ms
	}
}

func piToolCall(s *State, call piPart) {
	args := call.Arguments
	tool := Tool{Name: call.Name, Input: args.ToolInput}
	switch call.Name {
	case "ask_user", "ask_user_question", "question":
		questions := args.Questions
		if questions == nil {
			questions = []piQuestion{piQuestion(cmp.Or(args.Question, args.Prompt))}
		}
		tool = Tool{Name: "AskUserQuestion"}
		for _, q := range questions {
			tool.Input.Questions = append(tool.Input.Questions, Question{Question: string(q)})
		}
		s.Waiting[call.ID] = true
	case "write":
		tool.Input.Args = args.Content
	case "subagent":
		agent := cmp.Or(args.Agent, "subagent")
		tool.Input.Args = agent
		s.Turn.Agents++
		s.log("agent", "started · "+agent, "")
	}
	s.Tools[call.ID] = tool
}

func piToolResult(s *State, m piMessage) {
	tool, ok := s.Tools[m.ToolCallID]
	if !ok {
		return
	}
	delete(s.Tools, m.ToolCallID)
	delete(s.Waiting, m.ToolCallID)
	if m.IsError {
		s.Turn.Errors++
	}
	if tool.Name == "bash" {
		s.commandRan(commandRun{Command: tool.Input.Command, Failed: m.IsError, Error: m.Content.text()})
		return
	}
	if m.IsError {
		return
	}

	args, _ := tool.Input.Args.(string)
	if tool.Name == "subagent" {
		s.log("agent", "done · "+args, "")
		return
	}
	if tool.Input.Path == "" {
		return
	}
	path := s.absolute(tool.Input.Path)
	switch tool.Name {
	case "edit":
		s.edited("Edit", path, piDiffHunks(m.Details.Diff), false)
	case "write":
		s.edited("Write", path, createdHunks(args), true)
	case "read":
		s.log("main", "read "+ShortPath(path, s.Root), "explore")
	}
}

var piDiffLine = regexp.MustCompile(`^([ +-])[ \t\v\f\r]*(\d+)(?: (.*))?$`)

// piDiffHunks reads the diff of Pi's edit tool. Each line is a sign, a line
// number and the text. Removed and unchanged lines have the old file's numbers,
// added lines the new file's, and "..." separates the hunks.
func piDiffHunks(diff string) []Hunk {
	var hunks []Hunk
	var h Hunk
	shift := 0 // of the new file's line numbers, by the hunks so far
	end := func() {
		if len(h.Lines) == 0 {
			return
		}
		if h.OldLines == 0 {
			h.OldStart = max(0, h.NewStart-shift)
		}
		if h.Lines[0][0] != '+' {
			h.NewStart = h.OldStart + shift
		}
		hunks = append(hunks, h)
		shift += h.NewLines - h.OldLines
		h = Hunk{}
	}
	for line := range strings.SplitSeq(diff, "\n") {
		m := piDiffLine.FindStringSubmatch(line)
		if m == nil {
			if strings.Trim(line, space) == "..." {
				end()
			}
			continue
		}
		sign, number, text := m[1], hunkNumber(m[2]), m[3]
		if sign == "+" {
			if len(h.Lines) == 0 {
				h.NewStart = number
			}
		} else {
			if h.OldLines == 0 {
				h.OldStart = number
			}
			h.OldLines++
		}
		if sign != "-" {
			h.NewLines++
		}
		h.Lines = append(h.Lines, sign+text)
	}
	end()
	return hunks
}

func (piParser) RecordAgent(a *Agent, line []byte, _ *Gate) error {
	var r piRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	a.seen(epoch(r.Timestamp))
	m := r.Message
	if r.Type != "message" || m.Role != "assistant" {
		return nil
	}
	a.Steps++
	a.Model = cmp.Or(m.Model, a.Model)
	a.Context = cmp.Or(m.context(), a.Context)
	for _, part := range m.Content {
		switch {
		case part.Type == "toolCall":
			a.usedTool(part.Name, part.Arguments.target())
		case part.Type == "text" && strings.Trim(part.Text, space) != "":
			a.Answer = trimAnswer(part.Text)
		}
	}
	return nil
}
