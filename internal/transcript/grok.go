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
	parsers["grok"] = grokParser{}
}

// grokParser reads our own copy of a Grok session: one AI-SDK message a line, in
// order. Grok logs no permission checks, so the gate stays empty.
type grokParser struct{}

// grokRecord is a message. Grok gives it no time: RexAt, in seconds, is when its turn
// started or ended, else when a copy first saw it, and can be missing.
type grokRecord struct {
	RexAt   int64           `json:"rexAt"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
	Options struct {
		Cursor struct {
			Result struct {
				IsError bool `json:"isError"`
			} `json:"highLevelToolCallResult"`
		} `json:"cursor"`
	} `json:"providerOptions"`
}

type grokPart struct {
	Type       string          `json:"type"` // text, reasoning, tool-call or tool-result
	Text       string          `json:"text"`
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
	Input      json.RawMessage `json:"input"` // Args, in some versions
	Result     json.RawMessage `json:"result"`
	IsError    bool            `json:"isError"`
}

// grokArgs are a call's arguments, whose names differ between versions.
type grokArgs struct {
	ToolInput
	grokEdit
	TargetFile  string     `json:"target_file"`
	Contents    string     `json:"contents"`
	Content     string     `json:"content"`
	FileText    string     `json:"fileText"`
	Edits       []grokEdit `json:"edits"`
	GlobPattern string     `json:"glob_pattern"`
	Query       string     `json:"query"`
	SearchTerm  string     `json:"search_term"`
}

type grokEdit struct {
	OldSnake string `json:"old_string"`
	OldCamel string `json:"oldString"`
	NewSnake string `json:"new_string"`
	NewCamel string `json:"newString"`
}

func (grokParser) Record(s *State, line []byte) error {
	var r grokRecord
	if err := Decode(line, &r); err != nil {
		return err
	}
	if r.RexAt > 0 {
		s.At = grokStamp(r.RexAt)
	}
	parts := grokParts(r.Content)
	switch r.Role {
	case "user":
		s.grokUser(grokText(parts), r.RexAt)
	case "assistant":
		s.grokAssistant(parts, r.RexAt > 0)
	case "tool":
		for _, part := range parts {
			if part.Type == "tool-result" {
				part.IsError = part.IsError || r.Options.Cursor.Result.IsError
				s.grokResult(part)
			}
		}
	}
	return nil
}

func (grokParser) RecordAgent(a *Agent, line []byte, _ *Gate) error {
	var r grokRecord
	if err := Decode(line, &r); err != nil {
		return err
	}
	parts := grokParts(r.Content)
	at := max(0, r.RexAt)
	if at == 0 && r.Role == "user" {
		at = grokPromptAt(grokText(parts))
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
			in.Path = cmp.Or(in.Path, args.TargetFile)
			if args.GlobPattern != "" {
				in = ToolInput{Pattern: args.GlobPattern}
			}
			a.usedTool(part.ToolName, in.target())
		case part.Type == "text" && hasText(part.Text):
			a.Answer = trimAnswer(part.Text)
		}
	}
	return nil
}

// grokParts is a message's content or a call's result. A plain string is one
// text part.
func grokParts(content json.RawMessage) []grokPart {
	if bytes.HasPrefix(content, []byte(`"`)) {
		part := grokPart{Type: "text"}
		_ = Decode(content, &part.Text)
		return []grokPart{part}
	}
	var parts []grokPart
	_ = Decode(content, &parts)
	for i, part := range parts {
		if part.ToolName != "CallDynamicTool" {
			continue
		}
		var call struct {
			Tool string          `json:"toolName"`
			Args json.RawMessage `json:"arguments"`
		}
		if _ = Decode(part.Args, &call); call.Tool != "" {
			parts[i].ToolName, parts[i].Args = call.Tool, call.Args
		}
	}
	return parts
}

func grokText(parts []grokPart) string {
	var texts []string
	for _, part := range parts {
		if part.Type == "text" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func (p grokPart) args() grokArgs {
	raw := p.Args
	if !bytes.HasPrefix(raw, []byte("{")) {
		raw = p.Input
	}
	var args grokArgs
	_ = Decode(raw, &args)
	return args
}

var grokWorkspace = regexp.MustCompile(`Workspace Path:[ \t]*([^\n]+)`)

func (s *State) grokUser(text string, seen int64) {
	clear(s.Waiting)
	clear(s.Tools)
	// It has only the minute. A copy may have seen the prompt long after it.
	if at := grokPromptAt(text); at != 0 && (seen < at || seen > at+70) {
		s.At = grokStamp(at)
	}
	start := strings.TrimLeft(text, space)
	if strings.HasPrefix(start, "<user_info>") {
		if m := grokWorkspace.FindStringSubmatch(text); m != nil {
			s.Root = cmp.Or(strings.Trim(m[1], space), s.Root)
		}
	}
	summary := strings.HasPrefix(start, "[Previous conversation summary]")
	if summary {
		s.compacted()
	}

	// Without <user_query>, such text is from Grok itself.
	if _, rest, ok := strings.Cut(text, "<user_query>"); ok {
		if query, _, ok := strings.Cut(rest, "</user_query>"); ok {
			s.addPrompt(query)
			return
		}
	}
	if !summary && !strings.HasPrefix(start, "<") {
		s.addPrompt(text)
	}
}

func (s *State) grokAssistant(parts []grokPart, stamped bool) {
	s.Requests++
	answered, called := false, false
	for _, part := range parts {
		switch {
		case part.Type == "text" && hasText(part.Text):
			s.reply(part.Text)
			answered = true
		case part.Type == "tool-call" && part.ToolCallID != "":
			s.Tools[part.ToolCallID] = Tool{Name: part.ToolName, Input: ToolInput{Args: part.args()}}
			called = true
		}
	}
	if !answered || called || !s.Turn.Running() {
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

func (s *State) grokResult(part grokPart) {
	call, ok := s.Tools[part.ToolCallID]
	if !ok {
		return
	}
	delete(s.Tools, part.ToolCallID)
	args, _ := call.Input.Args.(grokArgs)
	failed := part.IsError
	if call.Name == "Task" && !failed {
		s.Turn.Agents++
		s.log("agent", "done · "+Mask(cmp.Or(args.Description, "subagent")), "")
	}
	if call.Name == "Shell" {
		exitFailed, line := grokShellResult(grokText(grokParts(part.Result)))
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
		s.hasRead(path)
	case "Grep", "Glob":
		if pattern := cmp.Or(args.Pattern, args.GlobPattern); pattern != "" {
			s.log("main", strings.ToLower(call.Name)+" "+Mask(pattern), "explore")
		}
	case "WebFetch", "Fetch":
		s.visited(args.URL)
	case "WebSearch":
		s.searched(cmp.Or(args.Query, args.SearchTerm))
	}
}

func (a grokArgs) hunks() []Hunk {
	edits := a.Edits
	if edits == nil {
		edits = []grokEdit{a.grokEdit}
	}
	var hunks []Hunk
	for _, e := range edits {
		hunks = append(hunks, replacedHunks(cmp.Or(e.OldSnake, e.OldCamel), cmp.Or(e.NewSnake, e.NewCamel))...)
	}
	return hunks
}

var grokExitFailed = regexp.MustCompile(`^[\s\v]*(?:Exit code|exit): -?0*[1-9]`)

var grokExit = regexp.MustCompile(`^exit: -?\d+\n`)

// grokShellResult says whether a command failed by its exit code, and gives the
// first line of its output, without what Grok writes around it.
func grokShellResult(result string) (failed bool, line string) {
	output := grokExit.ReplaceAllString(result, "")
	if _, rest, ok := strings.Cut(result, "```\n"); ok {
		if fenced, _, ok := strings.Cut(rest, "```"); ok {
			output = fenced
		}
	}
	return grokExitFailed.MatchString(result), firstLine(output)
}

var grokTimestamp = regexp.MustCompile(
	`<timestamp>[A-Za-z]+, ([A-Za-z]+ \d+, \d+, \d+:\d+ [AP]M) \(UTC(?:([+-]\d+)(?::(\d+))?|[^)]*)\)</timestamp>`)

// grokPromptAt is the time in a prompt, or 0. Grok writes it as
// <timestamp>Sunday, Dec 6, 2026, 9:33 PM (UTC+1)</timestamp>.
func grokPromptAt(text string) int64 {
	m := grokTimestamp.FindStringSubmatch(text)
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

func grokStamp(at int64) string {
	return time.Unix(at, 0).UTC().Format(time.RFC3339)
}
