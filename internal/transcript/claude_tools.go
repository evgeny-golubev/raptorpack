package transcript

import (
	"bytes"
	"cmp"
	"regexp"
	"strings"
)

// claudeInput is a tool call's input. Only ToolInput and claudeArgs are kept
// until the result comes.
type claudeInput struct {
	ToolInput
	claudeArgs
	Content   claudeMessage `json:"content"`
	Prompt    string        `json:"prompt"`
	Skill     string        `json:"skill"`
	SkillArgs string        `json:"args"`
	Status    string        `json:"status"`
	TaskID    claudeID      `json:"taskId"`
	Todos     []Todo        `json:"todos"`
}

type claudeArgs struct {
	Name         string        `json:"name"`
	SubagentType string        `json:"subagent_type"`
	Subject      string        `json:"subject"`
	Query        string        `json:"query"`
	To           string        `json:"to"`
	Summary      string        `json:"summary"`
	Message      claudeMessage `json:"message"`
	Background   bool          `json:"run_in_background"`
}

// claudeResult is what Claude Code records of a tool's result for itself.
type claudeResult struct {
	BackgroundTaskID string `json:"backgroundTaskId"`
	TaskID           string `json:"taskId"`
	TimeoutMS        int64  `json:"timeoutMs"`
	Persistent       bool   `json:"persistent"`
	Status           string `json:"status"`
	Name             string `json:"name"`
	AgentID          string `json:"agentId"`
	Task             struct {
		ID claudeID `json:"id"`
	} `json:"task"`
	Type            string `json:"type"`
	Content         string `json:"content"`
	StructuredPatch []Hunk `json:"structuredPatch"`
}

// hunks is an edit's changes. A new file records its content instead.
func (r claudeResult) hunks() []Hunk {
	if len(r.StructuredPatch) == 0 && r.Type == "create" && r.Content != "" {
		return createdHunks(r.Content)
	}
	return r.StructuredPatch
}

// claudeID is recorded as a string or a number.
type claudeID string

func (id *claudeID) UnmarshalJSON(data []byte) error {
	switch c := data[0]; {
	case c == '"':
		return Decode(data, (*string)(id))
	case c == '-' || '0' <= c && c <= '9':
		*id = claudeID(data)
	}
	return nil
}

// claudeMessage is a message to another agent: a text, or an object such as a
// request to shut down.
type claudeMessage string

func (m *claudeMessage) UnmarshalJSON(data []byte) error {
	if data[0] == '"' {
		return Decode(data, (*string)(m))
	}
	var object struct{ Reason, Content, Type string }
	err := Decode(data, &object)
	*m = claudeMessage(cmp.Or(object.Reason, object.Content, object.Type))
	return err
}

// claudeResultText is a tool's answer, recorded as a text or a list of items.
type claudeResultText string

func (t *claudeResultText) UnmarshalJSON(data []byte) error {
	if data[0] == '"' {
		return Decode(data, (*string)(t))
	}
	var items []struct{ Text string }
	err := Decode(data, &items)
	var texts []string
	for _, item := range items {
		if item.Text != "" {
			texts = append(texts, item.Text)
		}
	}
	*t = claudeResultText(strings.Join(texts, "\n"))
	return err
}

// claudeDescription is what a subagent was started for.
func claudeDescription(in ToolInput, args claudeArgs) string {
	return Mask(cmp.Or(in.Description, args.SubagentType, "agent"))
}

// toolUse notes a call, which waits for its result.
func (claudeParser) toolUse(s *State, item claudeItem) {
	in, args := item.Input.ToolInput, item.Input.claudeArgs
	args.Message = cmp.Or(args.Message, item.Input.Content)
	if item.Name != "SendMessage" {
		args.Message = "" // can be a whole file
	}
	in.Args = args
	s.Tools[item.ID] = Tool{Name: item.Name, Input: in}

	if item.Name == "Skill" {
		s.startPlan(item.Input.Skill, item.Input.SkillArgs)
	} else {
		s.touchPlan(in.FilePath, in.Command, item.Input.Prompt)
	}
	switch item.Name {
	case "Agent", "Task":
		s.Turn.Agents++
		s.log("agent", "started · "+claudeDescription(in, args), "")
	case "AskUserQuestion", "ExitPlanMode":
		s.Waiting[item.ID] = true
	case "TodoWrite":
		s.Todos = item.Input.Todos
	case "TaskUpdate":
		if task := s.Tasks[string(item.Input.TaskID)]; task != nil {
			task.Status = cmp.Or(item.Input.Status, task.Status)
			task.Text = cmp.Or(args.Subject, task.Text)
		}
	}
}

func (p claudeParser) toolResult(s *State, r *claudeRecord, item claudeItem) {
	tool, ok := s.Tools[item.ToolUseID]
	if !ok {
		return
	}
	delete(s.Tools, item.ToolUseID)
	delete(s.Waiting, item.ToolUseID)

	in, result := tool.Input, r.ToolUseResult
	task := result.BackgroundTaskID
	if tool.Name == "Monitor" {
		task = cmp.Or(task, result.TaskID)
	}
	if task != "" {
		s.taskStarted(task, tool.Name, in, result.TimeoutMS, result.Persistent)
	}

	if item.IsError {
		s.Turn.Errors++
	}
	if decision := r.PermissionDecision; decision.Decision != "" {
		s.Gate.check(decision, tool.Name, in, false)
		if decision.Decision == "reject" {
			s.log("gate", "✗ "+tool.Name+" "+in.target(), "")
			if decision.Source == "user_reject" {
				return
			}
		}
	}
	if tool.Name == "Bash" {
		args, _ := in.Args.(claudeArgs)
		p.bashResult(s, in, item, args.Background || task != "")
	} else if !item.IsError {
		p.toolDone(s, tool, result, string(item.Content))
	}
}

var claudeExitCode = regexp.MustCompile(`^Exit code (\d+)\n?`)

func (claudeParser) bashResult(s *State, in ToolInput, item claudeItem, background bool) {
	if !item.IsError {
		s.finishPlan(in.Command)
	}
	output := claudeExitCode.ReplaceAllString(string(item.Content), "exit $1: ")
	s.commandRan(commandRun{
		Command:     in.Command,
		Description: in.Description,
		Failed:      item.IsError,
		Error:       output,
		Background:  background,
	})
}

var claudeTaskNumber = regexp.MustCompile(`#(\d+)`)

// toolDone notes what a call did that didn't fail. text is its answer.
func (p claudeParser) toolDone(s *State, tool Tool, result claudeResult, text string) {
	in := tool.Input
	args, _ := in.Args.(claudeArgs)
	switch tool.Name {
	case "Agent", "Task":
		description := claudeDescription(in, args)
		switch result.Status {
		case "teammate_spawned": // it runs on until its idle notice
			s.TeammateDesc[cmp.Or(result.Name, args.Name)] = description
		case "async_launched": // it runs on until its task notice
			s.TeammateDesc["task:"+result.AgentID] = description
		default:
			s.log("agent", "done · "+description, "")
		}
	case "TaskCreate":
		id := string(result.Task.ID)
		if m := claudeTaskNumber.FindStringSubmatch(text); id == "" && m != nil {
			id = m[1]
		}
		if id == "" {
			return
		}
		if s.Tasks[id] == nil {
			s.TaskOrder = append(s.TaskOrder, id)
		}
		s.Tasks[id] = &Task{Text: cmp.Or(args.Subject, in.Description, "task"), Status: "pending"}
	case "Edit", "Write", "NotebookEdit":
		if path := cmp.Or(in.FilePath, in.NotebookPath); path != "" {
			s.edited(tool.Name, path, result.hunks(), result.Type == "create")
		}
	case "Read":
		// Claude Code keeps long results in files that Claude reads again.
		if !strings.Contains(in.FilePath, "/tool-results/") {
			s.hasRead(in.FilePath)
		}
	case "Grep", "Glob":
		if what := cmp.Or(in.Pattern, in.Path); what != "" {
			s.log("main", strings.ToLower(tool.Name)+" "+Mask(what), "explore")
		}
	case "WebSearch":
		s.searched(args.Query)
	case "WebFetch":
		s.visited(in.URL)
	case "SendMessage":
		p.messageSent(s, args)
	default:
		switch {
		case !strings.HasPrefix(tool.Name, "mcp__"):
		case strings.Contains(tool.Name, "navigate") && in.URL != "":
			s.visited(in.URL)
		default:
			s.log("main", shortMCP(tool.Name, ""), "mcp")
		}
	}
}

var claudeAgentID = regexp.MustCompile(`^a?[0-9a-f]{8,}$`)

// messageSent logs a message to another agent, which is named unless Claude
// wrote to its ID.
func (claudeParser) messageSent(s *State, args claudeArgs) {
	label := cmp.Or(firstLine(args.Summary), firstLine(string(args.Message)))
	if args.To != "" && !claudeAgentID.MatchString(args.To) {
		if label != "" {
			label = ": " + label
		}
		label = args.To + label
	}
	if label != "" {
		s.log("agent", "msg · "+Mask(label), "agent")
	}
}

var claudeReviewPhase = regexp.MustCompile(`(?s)--- Review phase (\d+: .*?) ---`)

// reviewPhase notes the phase that an exec skill announces in a reply.
func (claudeParser) reviewPhase(s *State, text string) {
	if s.Plan == nil {
		return
	}
	if m := claudeReviewPhase.FindStringSubmatch(text); m != nil {
		s.Plan.Phase = "review " + firstLine(m[1])
	}
}

// claudeConsulted adds a consult. One still open before it never got its answer, as
// when the user interrupted it.
func claudeConsulted(consults []Consult, id string, now int64) []Consult {
	endConsults(consults, now)
	return append(consults, Consult{ID: id, At: now})
}

func endConsults(consults []Consult, now int64) {
	for i := range consults {
		if c := &consults[i]; c.Done == 0 {
			c.Done = now
		}
	}
}

// claudeAdvised ends the consult that item answers, and says whether it did.
func claudeAdvised(consults []Consult, item claudeItem, now int64) bool {
	if item.ToolUseID == "" || item.Type == "tool_result" {
		return false
	}
	for i := range consults {
		if c := &consults[i]; c.ID == item.ToolUseID && c.Done == 0 {
			c.Done = now
			return true
		}
	}
	return false
}

var claudeTaskNotice = regexp.MustCompile(`(?s)<task-notification>(.*?)</task-notification>`)

// taskNotice ends the background tasks and subagents that a notice says have
// finished.
func (claudeParser) taskNotice(s *State, text string) {
	for _, m := range claudeTaskNotice.FindAllStringSubmatch(text, -1) {
		id, _ := claudeTag(m[1], "task-id")
		status, _ := claudeTag(m[1], "status")
		id, status = strings.Trim(id, space), strings.Trim(status, space)
		if id == "" || status == "" || status == "running" {
			continue
		}
		if test := s.TasksBG[id].Test; test != "" {
			summary, _ := claudeTag(m[1], "summary")
			if ok, known := claudePassed(status, summary); known {
				s.addTest(test, ok)
			}
		}
		delete(s.TasksBG, id)
		if description, ok := s.TeammateDesc["task:"+id]; ok {
			delete(s.TeammateDesc, "task:"+id)
			s.log("agent", "done · "+description, "")
		}
	}
}

var claudeNoticeCode = regexp.MustCompile(`\bcode (\d+)`)

// claudePassed says whether a background command succeeded, if its notice tells.
// The summary is such as `Background command "npm test" completed (exit code 0)`.
func claudePassed(status, summary string) (ok, known bool) {
	if status == "failed" {
		return false, true
	}
	// The quoted command or description can name an exit code too.
	m := claudeNoticeCode.FindStringSubmatch(summary[strings.LastIndex(summary, `"`)+1:])
	if status != "completed" || m == nil {
		return false, false
	}
	return strings.Trim(m[1], "0") == "", true
}

var claudeTeammateNotice = regexp.MustCompile(`(?s)<teammate-message teammate_id="([^"]+)"[^>]*>(.*?)</teammate-message>`)

// teammateNotice notes when team members last reported to the lead. Claude Code
// never marks one as finished, but when it is done it sends an idle notice, or a
// message of its own.
func (claudeParser) teammateNotice(s *State, text string) {
	for _, m := range claudeTeammateNotice.FindAllStringSubmatch(text, -1) {
		name, body, at := strings.Clone(m[1]), m[2], s.now()
		idle := strings.Contains(body, `"type":"idle_notification"`)
		if stamp := claudeTimestamp.FindStringSubmatch(body); idle && stamp != nil {
			at = cmp.Or(epoch(stamp[1]), at)
		}
		if at == 0 {
			continue
		}
		s.TeammateReport[name] = max(s.TeammateReport[name], at)
		if description := s.TeammateDesc[name]; idle && description != "" && s.TeammateDone[name] != at {
			s.TeammateDone[name] = at
			s.log("agent", "done · "+description, "")
		}
	}
}

func (claudeParser) RecordAgent(a *Agent, line []byte, gate *Gate) error {
	if claudeAgentSkip(a, line) {
		return nil
	}
	var r claudeRecord
	if err := Decode(line, &r); err != nil {
		return err
	}
	at := epoch(r.Timestamp)
	// Claude Code copies the parent's queued prompts, with their old time stamps,
	// to the start of a subagent's transcript.
	if r.Type != "attachment" || r.Attachment.Type != "queued_command" {
		a.seen(at)
	}
	switch r.Type {
	case "assistant":
		a.Steps++
		if context := r.Message.Usage.context(); context > 0 {
			a.Context = context
		}
		for _, item := range r.Message.Content.Items {
			switch {
			case item.Type == "tool_use":
				a.Calls[item.ID] = Tool{Name: item.Name, Input: item.Input.ToolInput}
				a.usedTool(item.Name, item.Input.target())
			case item.Type == "text":
				if hasText(item.Text) {
					a.Answer = trimAnswer(item.Text)
				}
			case item.asksAdvisor():
				a.Consults = claudeConsulted(a.Consults, item.ID, at)
				a.usedTool("advisor", "consulted")
			default:
				claudeAdvised(a.Consults, item, at)
			}
		}
	case "user":
		for _, item := range r.Message.Content.Items {
			if item.Type != "tool_result" {
				continue
			}
			call := a.Calls[item.ToolUseID]
			delete(a.Calls, item.ToolUseID)
			if r.PermissionDecision.Decision != "" {
				gate.check(r.PermissionDecision, cmp.Or(call.Name, "tool"), call.Input, true)
			}
		}
	}
	return nil
}

var (
	claudeTimestamp = regexp.MustCompile(`"timestamp":"([^"]+)"`)
	claudeResultID  = regexp.MustCompile(`"tool_use_id":"([^"]+)"`)
)

// claudeAgentSkip says whether it handled a line without decoding it: a large tool
// result without a permission check only frees its call.
func claudeAgentSkip(a *Agent, line []byte) bool {
	if len(line) <= 2048 || bytes.Contains(line, []byte(`"permissionDecision"`)) ||
		!bytes.Contains(line, []byte(`"type":"user"`)) || !bytes.Contains(line, []byte(`"tool_result"`)) {
		return false
	}
	if m := claudeTimestamp.FindSubmatch(line); m != nil {
		a.seen(epoch(string(m[1])))
	}
	for _, m := range claudeResultID.FindAllSubmatch(line, -1) {
		delete(a.Calls, string(m[1]))
	}
	return true
}
