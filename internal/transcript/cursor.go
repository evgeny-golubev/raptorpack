package transcript

import (
	"bytes"
	"cmp"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

func init() {
	parsers["cursor"] = cursorParser{}
}

// cursorParser reads our own copy of a Cursor chat: one AI-SDK message a line, in
// order. Cursor logs no permission checks, so the gate stays empty.
type cursorParser struct{}

// cursorRecord is a message. Cursor gives it no time: RexAt is when a copy first
// saw it, in seconds, and missing for what the first copy had already.
type cursorRecord struct {
	RexAt   int64           `json:"rexAt"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type cursorPart struct {
	Type       string          `json:"type"` // text, reasoning, tool-call or tool-result
	Text       string          `json:"text"`
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
	Input      json.RawMessage `json:"input"` // Args, in some versions
	Result     json.RawMessage `json:"result"`
	IsError    bool            `json:"isError"`
}

// cursorArgs are a call's arguments, whose names differ between versions.
type cursorArgs struct {
	ToolInput
	cursorEdit
	TargetFile  string       `json:"target_file"`
	Contents    string       `json:"contents"`
	Content     string       `json:"content"`
	FileText    string       `json:"fileText"`
	Edits       []cursorEdit `json:"edits"`
	GlobPattern string       `json:"glob_pattern"`
	Query       string       `json:"query"`
	SearchTerm  string       `json:"search_term"`
}

type cursorEdit struct {
	OldSnake string `json:"old_string"`
	OldCamel string `json:"oldString"`
	NewSnake string `json:"new_string"`
	NewCamel string `json:"newString"`
}

func (cursorParser) Record(s *State, line []byte) error {
	var r cursorRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	if r.RexAt > 0 {
		s.At = cursorStamp(r.RexAt)
	}
	parts := cursorParts(r.Content)
	switch r.Role {
	case "user":
		s.cursorUser(cursorText(parts))
	case "assistant":
		s.cursorAssistant(parts, r.RexAt > 0)
	case "tool":
		for _, part := range parts {
			if part.Type == "tool-result" {
				s.cursorResult(part)
			}
		}
	}
	return nil
}

func (cursorParser) RecordAgent(a *Agent, line []byte, _ *Gate) error {
	var r cursorRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	parts := cursorParts(r.Content)
	at := max(0, r.RexAt)
	if at == 0 && r.Role == "user" {
		at = cursorPromptAt(cursorText(parts))
	}
	a.seen(at)
	if r.Role != "assistant" {
		return nil
	}
	a.Steps++
	for _, part := range parts {
		switch {
		case part.Type == "tool-call":
			args := part.args()
			in := args.ToolInput
			if args.GlobPattern != "" {
				in = ToolInput{Pattern: args.GlobPattern}
			}
			a.usedTool(part.ToolName, in.target())
		case part.says():
			a.Answer = trimAnswer(part.Text)
		}
	}
	return nil
}

// cursorParts is a message's content or a call's result. A plain string is one
// text part.
func cursorParts(content json.RawMessage) []cursorPart {
	if bytes.HasPrefix(content, []byte(`"`)) {
		part := cursorPart{Type: "text"}
		_ = decode(content, &part.Text)
		return []cursorPart{part}
	}
	var parts []cursorPart
	_ = decode(content, &parts)
	return parts
}

func cursorText(parts []cursorPart) string {
	var texts []string
	for _, part := range parts {
		if part.Type == "text" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func (p cursorPart) says() bool {
	return p.Type == "text" && strings.Trim(p.Text, space) != ""
}

func (p cursorPart) args() cursorArgs {
	raw := p.Args
	if !bytes.HasPrefix(raw, []byte("{")) {
		raw = p.Input
	}
	var args cursorArgs
	_ = decode(raw, &args)
	return args
}

var cursorWorkspace = regexp.MustCompile(`Workspace Path:[ \t]*([^\n]+)`)

func (s *State) cursorUser(text string) {
	clear(s.Waiting)
	clear(s.Tools)
	if at := cursorPromptAt(text); at != 0 {
		s.At = cursorStamp(at)
	}
	start := strings.TrimLeft(text, space)
	if strings.HasPrefix(start, "<user_info>") {
		if m := cursorWorkspace.FindStringSubmatch(text); m != nil {
			s.Root = cmp.Or(strings.Trim(m[1], space), s.Root)
		}
	}
	summary := strings.HasPrefix(start, "[Previous conversation summary]")
	if summary {
		s.compacted()
	}

	// Without <user_query>, such text is from Cursor itself.
	if _, rest, ok := strings.Cut(text, "<user_query>"); ok {
		if query, _, ok := strings.Cut(rest, "</user_query>"); ok {
			// A copy, or the files attached beside it would stay in memory.
			s.addPrompt(strings.Clone(query))
			return
		}
	}
	if !summary && !strings.HasPrefix(start, "<") {
		s.addPrompt(text)
	}
}

func (s *State) cursorAssistant(parts []cursorPart, stamped bool) {
	s.Requests++
	answered, called := false, false
	for _, part := range parts {
		switch {
		case part.says():
			s.reply(part.Text)
			answered = true
		case part.Type == "tool-call" && part.ToolCallID != "":
			s.Tools[part.ToolCallID] = Tool{Name: part.ToolName, Input: ToolInput{Args: part.args()}}
			called = true
		}
	}
	if !answered || called || s.Turn.At == 0 || s.Turn.MS != nil {
		return
	}
	// An answer without calls ends the turn. Without a time of its own the turn's
	// length isn't known, and no start says that it doesn't run.
	if ms, ok := s.elapsed(); ok && stamped {
		s.Turn.MS = &ms
	} else {
		s.Turn.At = 0
	}
}

func (s *State) cursorResult(part cursorPart) {
	call, ok := s.Tools[part.ToolCallID]
	if !ok {
		return
	}
	delete(s.Tools, part.ToolCallID)
	args, _ := call.Input.Args.(cursorArgs)
	failed := part.IsError
	if call.Name == "Shell" {
		exitFailed, line := cursorShellResult(cursorText(cursorParts(part.Result)))
		failed = failed || exitFailed
		s.commandRan(commandRun{Command: args.Command, Description: args.Description, Failed: failed, Error: line})
	}
	if failed {
		s.Turn.Errors++
		return
	}

	path := cmp.Or(args.Path, args.FilePath, args.TargetFile)
	if path != "" {
		path = s.absolute(path)
	}
	switch call.Name {
	case "Write":
		if path != "" {
			s.edited("Write", path, createdHunks(cmp.Or(args.Contents, args.Content, args.FileText)), true)
		}
	case "Edit", "StrReplace", "MultiEdit", "search_replace":
		if path != "" {
			s.edited("Edit", path, args.hunks(), false)
		}
	case "Delete":
		if path != "" {
			s.edited("Delete", path, nil, false).Deleted = true
		}
	case "Read":
		if path != "" {
			s.log("main", "read "+ShortPath(path, s.Root), "explore")
		}
	case "Grep", "Glob":
		if pattern := cmp.Or(args.Pattern, args.GlobPattern); pattern != "" {
			s.log("main", strings.ToLower(call.Name)+" "+Mask(pattern), "explore")
		}
	case "WebFetch", "Fetch":
		if args.URL != "" {
			s.log("main", shortURL(args.URL), "web")
		}
	case "WebSearch":
		if query := cmp.Or(args.Query, args.SearchTerm); query != "" {
			s.log("main", Mask(query), "search")
		}
	}
}

func (a cursorArgs) hunks() []Hunk {
	edits := a.Edits
	if edits == nil {
		edits = []cursorEdit{a.cursorEdit}
	}
	var hunks []Hunk
	for _, e := range edits {
		hunks = append(hunks, replacedHunks(cmp.Or(e.OldSnake, e.OldCamel), cmp.Or(e.NewSnake, e.NewCamel))...)
	}
	return hunks
}

var cursorExitFailed = regexp.MustCompile(`^[\s\v]*Exit code: -?0*[1-9]`)

// cursorShellResult says whether a command failed by its exit code, and gives the
// first line of its output, without what Cursor writes around it.
func cursorShellResult(result string) (failed bool, line string) {
	output := result
	if _, rest, ok := strings.Cut(result, "```\n"); ok {
		if fenced, _, ok := strings.Cut(rest, "```"); ok {
			output = fenced
		}
	}
	// A copy, or the whole output would stay in memory.
	return cursorExitFailed.MatchString(result), strings.Clone(firstLine(output))
}

var cursorTimestamp = regexp.MustCompile(
	`<timestamp>[A-Za-z]+, ([A-Za-z]+ \d+, \d+, \d+:\d+ [AP]M) \(UTC(?:([+-]\d+)(?::(\d+))?|[^)]*)\)</timestamp>`)

// cursorPromptAt is the time in a prompt, or 0. Cursor writes it as
// <timestamp>Sunday, Dec 6, 2026, 9:33 PM (UTC+1)</timestamp>.
func cursorPromptAt(text string) int64 {
	m := cursorTimestamp.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	at, err := time.Parse("Jan 2, 2006, 3:04 PM", m[1])
	if err != nil {
		return 0
	}
	if m[2] != "" {
		offset, err := time.ParseDuration(m[2] + "h" + cmp.Or(m[3], "0") + "m")
		if err != nil {
			return 0
		}
		at = at.Add(-offset)
	}
	return max(0, at.Unix())
}

func cursorStamp(at int64) string {
	return time.Unix(at, 0).UTC().Format(time.RFC3339)
}
