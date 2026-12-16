package transcript

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

func init() {
	parsers["opencode"] = opencodeParser{}
}

// opencodeParser reads the copy of a session in OpenCode's database: a session
// line with its folder, one line for each final message, and a question line
// while a question waits. OpenCode keeps permission requests only in memory, so
// the gate stays empty.
type opencodeParser struct{}

type opencodeRecord struct {
	Type  string         `json:"type"` // session, user, assistant, shell, compaction or question
	ID    string         `json:"id"`
	Data  opencodeData   `json:"data"`
	Parts []opencodePart `json:"parts"`
}

// opencodeData has the fields of every type.
type opencodeData struct {
	Time struct {
		Created   float64 `json:"created"` // in milliseconds
		Completed float64 `json:"completed"`
	} `json:"time"`
	Directory string `json:"directory"`
	Text      string `json:"text"`
	Model     struct {
		ID      string `json:"id"`
		Variant string `json:"variant"`
	} `json:"model"`
	Tokens struct {
		Input int64 `json:"input"`
		Cache struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
	Content []opencodePart `json:"content"` // an assistant's parts, when it has none of its own

	Command string `json:"command"`
	Output  string `json:"output"`
	Exit    *int64 `json:"exit"`

	// A question is its tool part.
	ID    string        `json:"id"`
	State opencodeState `json:"state"`
}

type opencodePart struct {
	Type  string        `json:"type"` // text, reasoning or tool
	Text  string        `json:"text"`
	ID    string        `json:"id"`
	Name  string        `json:"name"`
	State opencodeState `json:"state"`
}

type opencodeState struct {
	Status string `json:"status"`
	Input  struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		Path        string `json:"path"`
		FilePath    string `json:"filePath"`
		Content     string `json:"content"`
		Pattern     string `json:"pattern"`
		URL         string `json:"url"`
		Query       string `json:"query"`
		Agent       string `json:"agent"`
		Questions   []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
		} `json:"questions"`
	} `json:"input"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	Metadata struct {
		Exit  *int64 `json:"exit"`
		Files []struct {
			File   string `json:"file"`
			Path   string `json:"path"`
			Patch  string `json:"patch"`
			Diff   string `json:"diff"`
			Status string `json:"status"`
			Type   string `json:"type"`
		} `json:"files"`
	} `json:"metadata"`
}

func (opencodeParser) Record(s *State, line []byte) error {
	var r opencodeRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	if at := r.Data.at(); at != 0 {
		s.At = time.Unix(at, 0).UTC().Format(time.RFC3339)
	}
	switch r.Type {
	case "session":
		s.Root = cmp.Or(r.Data.Directory, s.Root)
	case "user":
		clear(s.Waiting)
		clear(s.Tools)
		s.addPrompt(r.Data.Text)
	case "assistant":
		opencodeMessage(s, r)
	case "shell":
		opencodeCommand(s, commandRun{
			Command: r.Data.Command,
			Failed:  r.Data.Exit != nil && *r.Data.Exit != 0,
			Error:   r.Data.Output,
		})
	case "compaction":
		s.compacted()
	case "question":
		id := cmp.Or(r.Data.ID, r.ID)
		var in ToolInput
		for _, q := range r.Data.State.Input.Questions {
			in.Questions = append(in.Questions, Question{Question: cmp.Or(q.Question, q.Header)})
		}
		s.Tools[id] = Tool{Name: "AskUserQuestion", Input: in}
		s.Waiting[id] = true
	}
	return nil
}

func (opencodeParser) RecordAgent(a *Agent, line []byte, _ *Gate) error {
	var r opencodeRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	a.seen(r.Data.at())
	if r.Type != "assistant" {
		return nil
	}
	a.Steps++
	a.Model = cmp.Or(r.Data.Model.ID, a.Model)
	if context := r.Data.context(); context > 0 {
		a.Context = context
	}
	for _, part := range r.Parts {
		switch {
		case part.Type == "tool":
			in := part.State.Input
			a.usedTool(part.Name, ToolInput{
				Command: in.Command, Path: in.Path, Pattern: in.Pattern, URL: in.URL, Description: in.Description,
			}.target())
		case part.hasText():
			a.Answer = trimAnswer(part.Text)
		}
	}
	return nil
}

// at is when the message ended, or else started, in seconds since 1970. It is 0
// when that's unknown or no date.
func (d opencodeData) at() int64 {
	seconds := cmp.Or(d.Time.Completed, d.Time.Created) / 1000
	if seconds < 1 || seconds > 1e11 {
		return 0
	}
	return int64(seconds)
}

func (d opencodeData) context() int64 {
	return d.Tokens.Input + d.Tokens.Cache.Read + d.Tokens.Cache.Write
}

func (p opencodePart) hasText() bool {
	return p.Type == "text" && strings.Trim(p.Text, space) != ""
}

func opencodeMessage(s *State, r opencodeRecord) {
	s.Requests++
	s.Model = cmp.Or(r.Data.Model.ID, s.Model)
	s.Effort = cmp.Or(r.Data.Model.Variant, s.Effort)
	if context := r.Data.context(); context > 0 {
		s.Context = context
	}
	parts := r.Parts
	if len(parts) == 0 {
		parts = r.Data.Content
	}
	ended := true
	for _, part := range parts {
		switch {
		case part.Type == "tool":
			ended = false
			opencodeTool(s, part)
		case part.hasText():
			s.reply(part.Text)
		}
	}
	if ms, ok := s.elapsed(); ok && ended && s.Turn.MS == nil {
		s.Turn.MS = &ms
		s.ClaudeMS += ms
	}
}

func opencodeTool(s *State, part opencodePart) {
	delete(s.Tools, part.ID)
	delete(s.Waiting, part.ID)
	in, meta := part.State.Input, part.State.Metadata
	failed := part.State.Status == "error"
	if failed {
		s.Turn.Errors++
	}

	switch part.Name {
	case "shell", "bash":
		run := commandRun{Command: in.Command, Description: in.Description, Failed: failed}
		if meta.Exit != nil {
			run.Error = fmt.Sprintf("exit %d: ", *meta.Exit)
			if *meta.Exit != 0 && !failed {
				run.Failed = true
				s.Turn.Errors++
			}
		}
		run.Error += part.State.text()
		opencodeCommand(s, run)
		return
	case "subagent", "task":
		s.Turn.Agents++
		s.log("agent", "done · "+cmp.Or(in.Description, in.Agent, "subagent"), "")
		return
	}
	if failed {
		return
	}

	path := cmp.Or(in.Path, in.FilePath)
	switch part.Name {
	case "write":
		if path != "" {
			s.edited("Write", s.absolute(path), createdHunks(in.Content), true)
		}
	case "edit", "patch", "apply_patch":
		for _, f := range meta.Files {
			path := cmp.Or(f.File, f.Path)
			if path == "" {
				continue
			}
			verb, created := "Edit", f.Status == "added" || f.Type == "add"
			if created {
				verb = "Write"
			}
			s.edited(verb, s.absolute(path), diffHunks(cmp.Or(f.Patch, f.Diff)), created)
		}
	case "read":
		if target := cmp.Or(path, in.Pattern); target != "" {
			s.log("main", "read "+ShortPath(s.absolute(target), s.Root), "explore")
		}
	case "grep", "glob":
		if target := cmp.Or(path, in.Pattern); target != "" {
			s.log("main", part.Name+" "+Mask(target), "explore")
		}
	case "execute":
		s.log("main", "execute", "workflow")
	case "webfetch":
		if in.URL != "" {
			s.log("main", shortURL(in.URL), "web")
		}
	case "websearch":
		if in.Query != "" {
			s.log("main", Mask(in.Query), "search")
		}
	}
}

// opencodeCommand adds a command with only the first line of its output. A copy,
// or the whole output would stay in memory.
func opencodeCommand(s *State, run commandRun) {
	run.Error = strings.Clone(firstLine(run.Error))
	s.commandRan(run)
}

// text is a tool's output.
func (t opencodeState) text() string {
	var texts []string
	for _, c := range t.Content {
		if c.Text != "" {
			texts = append(texts, c.Text)
		}
	}
	return strings.Join(texts, "\n")
}
