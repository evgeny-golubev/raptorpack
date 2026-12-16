package transcript

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

func init() {
	parsers["agy"] = agyParser{}
}

// agyParser reads the Antigravity CLI's transcript_full.jsonl, one step per
// line. A tool's result doesn't name its call: results come in the order of the
// calls, so no step can be skipped.
type agyParser struct{}

type agyStep struct {
	Type            string            `json:"type"`
	CreatedAt       string            `json:"created_at"`
	Status          string            `json:"status"`
	Content         string            `json:"content"`
	Model           string            `json:"model"`
	InputTokens     int64             `json:"input_tokens"`
	CacheReadTokens int64             `json:"cache_read_tokens"`
	ToolCalls       []json.RawMessage `json:"tool_calls"`
}

type agyCall struct {
	Name string  `json:"name"`
	Args agyArgs `json:"args"`
}

type agyArgs struct {
	TargetFile   string
	AbsolutePath string
	FilePath     string
	File         string
	Path         string

	// A whole file. An empty one is still written.
	CodeContent *string
	Content     *string
	Overwrite   bool
	Append      bool

	ReplacementChunks []agyReplacement
	agyReplacement

	CommandLine string
	ToolSummary string `json:"toolSummary"`
	Description string
	Script      string
	Role        string
	TypeName    string
	Query       string `json:"query"`
	Questions   []any  `json:"questions"`
	ToolName    string
	ServerName  string
}

type agyReplacement struct {
	TargetContent      string
	Target             string
	ReplacementContent string
	Replacement        string
}

func (p agyParser) Record(s *State, line []byte) error {
	var step agyStep
	if err := decode(line, &step); err != nil {
		return err
	}
	s.At = cmp.Or(step.CreatedAt, s.At)
	switch step.Type {
	case "USER_INPUT":
		// An answer ends the questions asked before it.
		clear(s.Waiting)
		clear(s.Tools)
		s.AgyPending = nil
		s.addPrompt(agyPrompt(step.Content))
	case "CHECKPOINT":
		s.compacted()
	case "PLANNER_RESPONSE":
		p.response(s, step)
	case "GENERIC":
		p.result(s, step)
	}
	return nil
}

func (agyParser) RecordAgent(a *Agent, line []byte, _ *Gate) error {
	var step agyStep
	if err := decode(line, &step); err != nil {
		return err
	}
	a.seen(epoch(step.CreatedAt))
	if step.Type != "PLANNER_RESPONSE" {
		return nil
	}
	a.Steps++
	if context := step.context(); context > 0 {
		a.Context = context
	}
	if step.hasText() {
		a.Answer = trimAnswer(step.Content)
	}
	for _, call := range step.calls() {
		if call.Name != "" {
			a.usedTool(call.Name, call.target())
		}
	}
	return nil
}

// agyPrompt is what the user typed, without the metadata agy adds around it.
func agyPrompt(content string) string {
	if _, rest, ok := strings.Cut(content, "<USER_REQUEST>"); ok {
		if prompt, _, ok := strings.Cut(rest, "</USER_REQUEST>"); ok {
			return prompt
		}
	}
	return content
}

func (step agyStep) context() int64 {
	return step.InputTokens + step.CacheReadTokens
}

func (step agyStep) hasText() bool {
	return strings.Trim(step.Content, space) != ""
}

func (step agyStep) failed() bool {
	return step.Status == "ERROR" || step.Status == "FAILED"
}

func (step agyStep) calls() []agyCall {
	calls := make([]agyCall, len(step.ToolCalls))
	for i, raw := range step.ToolCalls {
		// Valid JSON already, and a value of another type leaves the call empty.
		_ = decode(raw, &calls[i])
	}
	return calls
}

func (p agyParser) response(s *State, step agyStep) {
	s.Requests++
	if step.Model != "" {
		s.Model = step.Model
		s.Effort = cmp.Or(AgyEffort(step.Model), s.Effort)
	}
	if context := step.context(); context > 0 {
		s.Context = context
	}
	if step.hasText() {
		s.reply(step.Content)
	}

	calls := step.calls()
	ended := len(calls) == 0 || len(calls) == 1 && calls[0].Name == "ask_question"
	if !ended {
		// Work goes on in the same turn, such as after a background task's end.
		agySetTurn(s, nil)
	}
	for i, call := range calls {
		p.call(s, call, fmt.Sprintf("%d:%d", s.Seq, i+1))
	}
	if ms, ok := s.elapsed(); ok && ended {
		agySetTurn(s, &ms)
	}
}

// agySetTurn sets the turn's length, or nil when it goes on, and keeps ClaudeMS
// the sum of the ended turns.
func agySetTurn(s *State, ms *int64) {
	if s.Turn.MS != nil {
		s.ClaudeMS -= *s.Turn.MS
	}
	if ms != nil {
		s.ClaudeMS += *ms
	}
	s.Turn.MS = ms
	// Else endRun would keep the run's first end.
	if n := len(s.Runs); n > 0 && s.Runs[n-1].Seq == s.Turn.Seq {
		s.Runs[n-1].MS = nil
	}
}

var agyEfforts = set("low medium high xhigh max")

// AgyEffort is the effort at the end of a model ID, as in gemini-4-neon-high.
func AgyEffort(model string) string {
	suffix := strings.ToLower(model[strings.LastIndex(model, "-")+1:])
	if agyEfforts[suffix] {
		return suffix
	}
	return ""
}

func (agyParser) call(s *State, call agyCall, id string) {
	args := call.Args
	s.AgyPending = append(s.AgyPending, call.pending())
	switch call.Name {
	case "ask_question":
		s.Tools[id] = Tool{Name: "AskUserQuestion", Input: ToolInput{Questions: args.questions()}}
		s.Waiting[id] = true
		return
	case "invoke_subagent":
		s.Turn.Agents++
		s.log("agent", "started · "+cmp.Or(args.Role, args.TypeName, "subagent"), "agent")
		return
	case "run_workflow":
		s.log("main", "Workflow → "+Mask(args.workflow()), "")
		return
	case "read_file":
		if path := args.path(); path != "" {
			s.log("main", "read "+ShortPath(path, s.Root), "explore")
		}
		return
	case "search_web":
		if args.Query != "" {
			s.log("main", Mask(args.Query), "search")
		}
		return
	case "call_mcp_tool":
		if args.ToolName != "" {
			s.log("main", shortMCP(args.ToolName, args.ServerName), "mcp")
		}
		return
	}
	if path := args.path(); path != "" && agyEditTool.MatchString(call.Name) {
		hunks, created := args.hunks()
		verb := "Edit"
		if created {
			verb = "Write"
		}
		s.edited(verb, path, hunks, created)
	}
}

var agyEditTool = regexp.MustCompile(`(?i)write|replace|edit|create`)

// pending is what the call's result needs: not the texts of an edit, which can
// be large.
func (call agyCall) pending() Tool {
	tool := Tool{Name: call.Name}
	switch call.Name {
	case "run_command":
		tool.Input.Command, tool.Input.Description = call.Args.CommandLine, call.Args.ToolSummary
	case "run_workflow":
		tool.Input.Description = call.Args.workflow()
		tool.Input.Args = agyTestScript.MatchString(call.Args.Script)
	case "invoke_subagent":
		tool.Input.Description = call.Args.Role
	}
	return tool
}

var agyTestScript = regexp.MustCompile(`vitest|test:unit|test\.lua|pytest|jest|go test|cargo test`)

// target is what a subagent's call was about, or "".
func (call agyCall) target() string {
	args := call.Args
	if path := args.path(); path != "" {
		return path
	}
	switch call.Name {
	case "run_command":
		return commandLine(cmp.Or(args.CommandLine, args.ToolSummary))
	case "run_workflow":
		return args.Description
	case "invoke_subagent":
		return cmp.Or(args.Role, args.TypeName)
	case "search_web":
		return args.Query
	}
	return ""
}

func (args agyArgs) path() string {
	return cmp.Or(args.TargetFile, args.AbsolutePath, args.FilePath, args.File, args.Path)
}

func (args agyArgs) workflow() string {
	return cmp.Or(args.Description, "workflow")
}

func (args agyArgs) questions() []Question {
	var questions []Question
	for _, q := range args.Questions {
		if object, ok := q.(map[string]any); ok {
			q = object["question"]
		}
		text, _ := q.(string)
		questions = append(questions, Question{Question: text})
	}
	return questions
}

// hunks is the change an edit makes, and whether it writes a new file.
func (args agyArgs) hunks() (hunks []Hunk, created bool) {
	if whole := cmp.Or(args.CodeContent, args.Content); whole != nil {
		return createdHunks(*whole), !args.Overwrite && !args.Append
	}
	replacements := args.ReplacementChunks
	if replacements == nil {
		replacements = []agyReplacement{args.agyReplacement}
	}
	for _, r := range replacements {
		hunks = append(hunks, replacedHunks(cmp.Or(r.TargetContent, r.Target), cmp.Or(r.ReplacementContent, r.Replacement))...)
	}
	return hunks, false
}

var (
	agyExitCode   = regexp.MustCompile(`exited with code (-?\d+)`)
	agyOutput     = regexp.MustCompile(`[Oo]utput:`)
	agySubagentID = regexp.MustCompile(`"conversationId"\s*:\s*"([A-Za-z0-9-]+)"`)
	agyErrors     = []*regexp.Regexp{
		regexp.MustCompile(`RuntimeError:\s*([^\n]+)`),
		regexp.MustCompile(`Error:\s*([^\n]+)`),
	}
)

// result is the result of the oldest call without one. Its status is RUNNING
// when the tool goes on in the background, which is no error.
func (agyParser) result(s *State, step agyStep) {
	if len(s.AgyPending) == 0 {
		return
	}
	call := s.AgyPending[0]
	s.AgyPending = slices.Delete(s.AgyPending, 0, 1)

	failed := step.failed()
	switch call.Name {
	case "run_command":
		run := commandRun{Command: call.Input.Command, Description: call.Input.Description}
		if m := agyExitCode.FindStringSubmatch(step.Content); m != nil {
			failed = strings.Trim(m[1], "-0") != ""
			output := step.Content
			if at := agyOutput.FindStringIndex(output); at != nil {
				output = output[at[1]:]
			}
			run.Error = "exit " + m[1] + ": " + firstLine(output)
		} else if failed {
			run.Error = cmp.Or(firstLine(step.Content), "error")
		} else {
			return
		}
		run.Failed = failed
		s.commandRan(run)
	case "run_workflow":
		name, isTest := call.Input.Description, call.Input.Args == true
		message := agyWorkflowError(step.Content)
		if isTest && step.Status == "DONE" {
			failed = strings.Contains(step.Content, "FAIL ") || strings.Contains(step.Content, "exit=1")
			message = "tests failed"
		}
		// commandRan adds the test itself when the name is a test command.
		if isTest && (step.Status == "DONE" || failed) && (!failed || testCommand(name) == "") {
			s.addTest(name, !failed)
		}
		if failed {
			s.commandRan(commandRun{Command: name, Failed: true, Error: message})
		}
	case "invoke_subagent":
		if m := agySubagentID.FindStringSubmatch(step.Content); m != nil && call.Input.Description != "" {
			s.AgyRoles[strings.Clone(m[1])] = call.Input.Description
		}
	}
	if failed {
		s.Turn.Errors++
	}
}

func agyWorkflowError(content string) string {
	for _, pattern := range agyErrors {
		if m := pattern.FindStringSubmatch(content); m != nil {
			return m[1]
		}
	}
	return cmp.Or(firstLine(content), "workflow failed")
}
