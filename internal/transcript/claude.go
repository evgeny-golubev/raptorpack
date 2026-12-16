package transcript

import (
	"bytes"
	"cmp"
	"strings"
)

// claudeParser reads Claude Code's transcripts.
type claudeParser struct{}

func init() { parsers["claude"] = claudeParser{} }

type claudeRecord struct {
	Type             string `json:"type"`
	Subtype          string `json:"subtype"`
	Timestamp        string `json:"timestamp"`
	Cwd              string `json:"cwd"`
	GitBranch        string `json:"gitBranch"`
	IsSidechain      bool   `json:"isSidechain"`
	IsMeta           bool   `json:"isMeta"`
	IsCompactSummary bool   `json:"isCompactSummary"`
	Effort           string `json:"effort"`
	PerTurnEffort    string `json:"perTurnEffort"`
	PermissionMode   string `json:"permissionMode"`
	ReplMode         bool   `json:"replMode"`
	AITitle          string `json:"aiTitle"`
	DurationMS       *int64 `json:"durationMs"`

	Attachment struct {
		Type   string        `json:"type"`
		Prompt claudeContent `json:"prompt"`
	} `json:"attachment"`

	Message struct {
		ID         string        `json:"id"`
		Model      string        `json:"model"`
		StopReason string        `json:"stop_reason"`
		Content    claudeContent `json:"content"`
		Usage      claudeUsage   `json:"usage"`
	} `json:"message"`

	// Of the tool results in the message.
	ToolUseResult      claudeResult `json:"toolUseResult"`
	PermissionDecision Decision     `json:"permissionDecision"`
}

type claudeUsage struct {
	Input         int64 `json:"input_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
}

func (u claudeUsage) context() int64 {
	return u.Input + u.CacheRead + u.CacheCreation
}

// claudeContent is either a text or a list of items.
type claudeContent struct {
	IsText bool
	Text   string
	Items  []claudeItem
}

type claudeItem struct {
	Type      string           `json:"type"`
	Text      string           `json:"text"`
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Input     claudeInput      `json:"input"`
	ToolUseID string           `json:"tool_use_id"`
	Content   claudeResultText `json:"content"`
	IsError   bool             `json:"is_error"`
}

// asksAdvisor says whether Claude asks the advisor, a tool on the server.
func (i claudeItem) asksAdvisor() bool {
	return i.Type == "server_tool_use" && strings.Contains(strings.ToLower(i.Name), "advisor")
}

func (c *claudeContent) UnmarshalJSON(data []byte) error {
	if data[0] == '"' {
		c.IsText = true
		return decode(data, &c.Text)
	}
	return decode(data, &c.Items)
}

// text is all of the content's text.
func (c claudeContent) text() string {
	if c.IsText {
		return c.Text
	}
	var texts []string
	for _, item := range c.Items {
		if item.Type == "text" {
			texts = append(texts, item.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func (p claudeParser) Record(s *State, line []byte) error {
	if claudeSkip(s, line) {
		return nil
	}
	var r claudeRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	if r.IsSidechain {
		return nil
	}
	s.At = cmp.Or(r.Timestamp, s.At)
	s.Root = cmp.Or(r.Cwd, s.Root)
	s.Branch = cmp.Or(r.GitBranch, s.Branch)

	switch r.Type {
	case "assistant":
		p.assistant(s, &r)
	case "user":
		p.user(s, &r)
	case "attachment":
		if r.Attachment.Type != "queued_command" {
			break
		}
		prompt := r.Attachment.Prompt.text()
		if strings.Contains(prompt, "<task-notification>") {
			p.taskNotice(s, prompt)
			break
		}
		p.teammateNotice(s, prompt)
		p.prompt(s, prompt)
	case "permission-mode":
		s.Mode = cmp.Or(r.PermissionMode, s.Mode)
	case "repl-mode":
		s.CodeMode = r.ReplMode
	case "ai-title":
		s.Title = cmp.Or(r.AITitle, s.Title)
	case "system":
		switch r.Subtype {
		case "compact_boundary":
			s.compacted()
		case "turn_duration":
			p.turnDuration(s, r.DurationMS)
		}
	}
	return nil
}

// claudeSkip says whether to skip a line without decoding it. API request and
// file history records are large and repeat what other records hold; a
// main-thread API request counts as a request.
func claudeSkip(s *State, line []byte) bool {
	head := line[:min(len(line), 400)]
	rest, ok := bytes.CutPrefix(head, []byte(`{"type":"`))
	if !ok {
		return false
	}
	typed, _, ok := bytes.Cut(rest, []byte(`"`))
	if !ok {
		return false
	}
	if string(typed) == "api-request" && bytes.Contains(head, []byte(`"querySource":"repl_main_thread"`)) {
		s.Requests++
	}
	return bytes.HasPrefix(typed, []byte("api-request")) || bytes.HasPrefix(typed, []byte("file-history"))
}

func (p claudeParser) assistant(s *State, r *claudeRecord) {
	s.Effort = cmp.Or(r.PerTurnEffort, r.Effort, s.Effort)
	if r.Message.Model != "<synthetic>" {
		s.Model = cmp.Or(r.Message.Model, s.Model)
	}
	if context := r.Message.Usage.context(); context > 0 {
		s.Context = context
	}
	for _, item := range r.Message.Content.Items {
		switch {
		case item.Type == "text":
			if strings.Trim(item.Text, space) != "" {
				s.reply(item.Text)
				p.reviewPhase(s, item.Text)
			}
		case item.asksAdvisor():
			s.Consults = append(s.Consults, Consult{ID: item.ID, At: s.now()})
			s.log("advisor", "consulted", "")
		case item.Type == "tool_use":
			p.toolUse(s, item)
		case claudeAdvised(s.Consults, item, s.now()):
			s.log("advisor", "advice returned", "")
		}
	}
	p.finalMessage(s, r)
}

// finalMessage ends the turn with Claude's final message, since Claude Code
// records no turn_duration for many turns. The message's later records move the
// end.
func (claudeParser) finalMessage(s *State, r *claudeRecord) {
	if reason := r.Message.StopReason; reason != "end_turn" && reason != "stop_sequence" {
		return
	}
	id := r.Message.ID
	if s.Turn.MS != nil && (id == "" || id != s.Turn.Final) {
		return
	}
	if ms, ok := s.elapsed(); ok {
		s.Turn.MS = &ms
		s.Turn.Final = cmp.Or(id, "no ID")
	}
}

// turnDuration notes the turn's length that Claude Code recorded, which wins over
// the final message's.
func (claudeParser) turnDuration(s *State, ms *int64) {
	if ms == nil || *ms < 0 {
		return
	}
	s.ClaudeMS += *ms
	if s.Turn.At != 0 && (s.Turn.MS == nil || s.Turn.Final != "") {
		s.Turn.MS = ms
		s.Turn.Final = ""
	}
}

func (p claudeParser) user(s *State, r *claudeRecord) {
	if r.IsCompactSummary {
		return
	}
	content := r.Message.Content
	for _, item := range content.Items {
		if item.Type == "tool_result" {
			p.toolResult(s, r, item)
		}
	}
	text := content.text()
	p.taskNotice(s, text)
	p.teammateNotice(s, text)
	if content.IsText {
		// A command Claude Code runs itself, such as /reload-plugins, follows a
		// caveat and starts no turn.
		local := s.LocalCommand && strings.Contains(text, "<command-name>")
		s.LocalCommand = strings.Contains(text, "<local-command-caveat>")
		if local {
			return
		}
	}
	if r.IsMeta {
		return
	}
	p.prompt(s, text)
	// Only Claude's end can leave a question open behind a prompt. A queued prompt
	// doesn't come here: that one can be older than the question.
	if s.Turn.Seq == s.Seq {
		clear(s.Waiting)
	}
}

// prompt adds text that the user sent, if it's the user's own: a slash command
// goes in with its arguments, and text Claude Code adds itself is left out.
func (claudeParser) prompt(s *State, text string) {
	text = strings.Trim(text, space)
	interrupted := strings.HasPrefix(text, "[Request interrupted")
	if interrupted {
		s.stopTurn()
	}
	if command, ok := claudeTag(text, "command-name"); ok {
		args, _ := claudeTag(text, "command-args")
		s.startPlan(command, args)
		s.addPrompt(command + " " + args)
	} else if !interrupted && !strings.HasPrefix(text, "<") {
		s.addPrompt(text)
	}
}

// claudeTag is the text in the first <name>…</name>.
func claudeTag(text, name string) (string, bool) {
	_, rest, _ := strings.Cut(text, "<"+name+">")
	body, _, ok := strings.Cut(rest, "</"+name+">")
	return body, ok
}
