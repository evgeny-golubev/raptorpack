package transcript

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

func init() {
	parsers["codex"] = codexParser{}
}

// codexParser reads a Codex rollout (~/.codex/sessions/…/rollout-*.jsonl). Codex
// logs each finished step as an item_completed event with a typed item. The raw
// response_items repeat them, so they are skipped. A rollout has no approval
// decisions and no background tasks.
type codexParser struct{}

type codexRecord struct {
	Timestamp string       `json:"timestamp"`
	Type      string       `json:"type"`
	Payload   codexPayload `json:"payload"`
}

// codexPayload has the fields of every kind of record.
type codexPayload struct {
	Type string     `json:"type"`
	Item *codexItem `json:"item"`

	Info struct {
		Last struct {
			InputTokens int64 `json:"input_tokens"`
		} `json:"last_token_usage"`
		Window int64 `json:"model_context_window"`
	} `json:"info"`
	RateLimits *codexRateLimits `json:"rate_limits"`

	DurationMS  *int64 `json:"duration_ms"`
	StartedAt   int64  `json:"started_at"`
	CompletedAt int64  `json:"completed_at"`

	codexSettings                // of turn_context; session_meta has only the folder
	ThreadSettings codexSettings `json:"thread_settings"`
	Git            struct {
		Branch string `json:"branch"`
	} `json:"git"`
}

type codexSettings struct {
	Cwd             string `json:"cwd"`
	Model           string `json:"model"`
	Effort          string `json:"effort"`
	ReasoningEffort string `json:"reasoning_effort"`
	ApprovalPolicy  string `json:"approval_policy"`
	SandboxPolicy   struct {
		Type string `json:"type"`
	} `json:"sandbox_policy"`
}

type codexItem struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Kind    string `json:"kind"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`

	Command   any `json:"command"` // a string or a list
	ParsedCmd []struct {
		Type string `json:"type"`
		Path string `json:"path"`
		Name string `json:"name"`
		Cmd  string `json:"cmd"`
	} `json:"parsed_cmd"`
	ExitCode *int64 `json:"exit_code"`
	Output   string `json:"aggregated_output"`

	Changes map[string]codexChange `json:"changes"`

	Query  string `json:"query"`
	Action struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	} `json:"action"`

	Server string `json:"server"`
	Tool   string `json:"tool"`

	AgentThreadID string `json:"agent_thread_id"`
	AgentPath     string `json:"agent_path"`
}

type codexChange struct {
	Type        string `json:"type"` // add, delete or update
	Content     string `json:"content"`
	UnifiedDiff string `json:"unified_diff"`
	MovePath    string `json:"move_path"`
}

type codexRateLimits struct {
	Primary   codexRateLimit `json:"primary"`
	Secondary codexRateLimit `json:"secondary"`
}

type codexRateLimit struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes int64    `json:"window_minutes"`
	ResetsAt      int64    `json:"resets_at"`
}

func (codexParser) Record(s *State, line []byte) error {
	if codexSkips(s, line) {
		return nil
	}
	var r codexRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	s.At = cmp.Or(r.Timestamp, s.At)
	p := &r.Payload
	switch r.Type {
	case "event_msg":
		s.codexEvent(p)
	case "turn_context":
		s.codexApply(p.codexSettings)
	case "session_meta":
		s.Root = cmp.Or(p.Cwd, s.Root)
		s.Branch = cmp.Or(p.Git.Branch, s.Branch)
	}
	return nil
}

// codexSkips tells from a line's start whether to leave it undecoded. World state
// is large, and reasoning has no text. A usage record counts as a request.
func codexSkips(s *State, line []byte) bool {
	head := line[:min(len(line), 400)]
	_, rest, _ := bytes.Cut(head, []byte(`"type":"`))
	kind, _, _ := bytes.Cut(rest, []byte(`"`))
	switch string(kind) {
	case "token_usage_record":
		s.Requests++
		return true
	case "response_item", "world_state", "inter_agent_communication_metadata":
		return true
	}
	return bytes.Contains(head, []byte(`"item":{"type":"Reasoning"`))
}

func (s *State) codexEvent(p *codexPayload) {
	switch p.Type {
	case "item_completed":
		if p.Item != nil {
			s.codexItem(p.Item)
		}
	case "token_count":
		if p.Info.Last.InputTokens > 0 {
			s.Context = p.Info.Last.InputTokens
		}
		if s.Status == nil {
			s.Status = &Status{}
		}
		s.Status.Window = cmp.Or(p.Info.Window, s.Status.Window)
		if p.RateLimits != nil {
			s.Status.Limits = p.RateLimits.limits()
		}
	case "task_started":
		// A turn another agent started has no prompt; it still runs.
		s.Turn.At = cmp.Or(s.Turn.At, s.now())
		s.Turn.MS = nil
	case "task_complete":
		s.codexTurnEnded(p)
	case "turn_aborted":
		s.codexTurnEnded(p)
		s.log("main", "interrupted", "")
	case "thread_settings_applied":
		s.codexApply(p.ThreadSettings)
	}
}

func (s *State) codexTurnEnded(p *codexPayload) {
	var ms int64
	if p.DurationMS != nil {
		ms = *p.DurationMS
	} else if p.StartedAt != 0 && p.CompletedAt != 0 {
		ms = (p.CompletedAt - p.StartedAt) * 1000
	}
	ms = max(0, ms)
	s.ClaudeMS += ms
	s.Turn.At = cmp.Or(s.Turn.At, s.now())
	s.Turn.MS = &ms
}

func (s *State) codexApply(set codexSettings) {
	s.Model = cmp.Or(set.Model, s.Model)
	s.Effort = cmp.Or(set.Effort, set.ReasoningEffort, s.Effort)
	mode := set.ApprovalPolicy
	if sandbox := set.SandboxPolicy.Type; mode != "" && sandbox != "" {
		mode += " · " + sandbox
	} else {
		mode += sandbox
	}
	s.Mode = cmp.Or(mode, s.Mode)
	s.Root = cmp.Or(set.Cwd, s.Root)
}

func (s *State) codexItem(item *codexItem) {
	switch item.Type {
	case "UserMessage":
		s.addPrompt(item.text())
	case "AgentMessage":
		if text := item.text(); firstLine(text) != "" {
			s.reply(text)
		}
	case "CommandExecution":
		s.codexCommandRan(item)
	case "Extension":
		if item.Kind == "web.search" {
			s.codexSearched(item)
		}
	case "FileChange":
		s.codexFilesChanged(item)
	case "McpToolCall":
		switch item.Status {
		case "failed":
			s.Turn.Errors++
			s.log("main", "✗ "+item.Server+"."+item.Tool, "error")
		case "completed":
			s.log("main", shortMCP(item.Tool, item.Server), "mcp")
		}
	case "SubAgentActivity":
		s.codexSubagent(item)
	case "ContextCompaction":
		s.compacted()
	}
}

func (s *State) codexCommandRan(item *codexItem) {
	// A command that didn't run, as one declined, is neither a pass nor a failure.
	if item.Status != "completed" && item.Status != "failed" {
		return
	}
	run := commandRun{
		Command: codexCommand(item.Command),
		Failed:  item.Status == "failed" || item.ExitCode != nil && *item.ExitCode != 0,
	}
	if run.Failed {
		s.Turn.Errors++
		// The first line only, or the whole output would stay in memory.
		run.Error = strings.Clone(cmp.Or(firstLine(item.Output), "status "+item.Status))
		if item.ExitCode != nil {
			run.Error = fmt.Sprintf("exit %d: %s", *item.ExitCode, run.Error)
		}
	} else if len(item.ParsedCmd) == 1 {
		switch parsed := item.ParsedCmd[0]; parsed.Type {
		case "read", "search", "list_files":
			target := cmp.Or(ShortPath(parsed.Path, s.Root), parsed.Name, parsed.Cmd)
			s.log("main", "read "+Mask(target), "explore")
			run.Logged = true
		}
	}
	s.commandRan(run)
}

func (s *State) codexSearched(item *codexItem) {
	switch {
	case item.Action.Type == "openPage" && item.Action.URL != "":
		s.log("main", shortURL(item.Action.URL), "web")
	case urlScheme.MatchString(item.Query):
		s.log("main", shortURL(item.Query), "web")
	case item.Query != "":
		s.log("main", Mask(item.Query), "search")
	}
}

func (s *State) codexFilesChanged(item *codexItem) {
	if item.Status != "completed" {
		s.Turn.Errors++
		return
	}
	for _, path := range slices.Sorted(maps.Keys(item.Changes)) {
		change := item.Changes[path]
		verb, hunks := "Edit", []Hunk(nil)
		switch change.Type {
		case "add":
			verb, hunks = "Write", createdHunks(change.Content)
		case "delete":
			verb, hunks = "Delete", deletedHunks(change.Content)
		default:
			hunks = diffHunks(change.UnifiedDiff)
		}
		f := s.edited(verb, cmp.Or(change.MovePath, path), hunks, change.Type == "add")
		f.Deleted = change.Type == "delete"
	}
}

func (s *State) codexSubagent(item *codexItem) {
	if item.AgentThreadID != "" {
		s.SubagentStatus[item.AgentThreadID] = item.Kind
	}
	name := cmp.Or(strings.TrimPrefix(item.AgentPath, "/root/"), "agent")
	switch item.Kind {
	case "started":
		s.Turn.Agents++
		s.log("agent", "started · "+name, "")
	case "completed":
		s.log("agent", "done · "+name, "")
	case "interrupted":
		s.log("agent", "stopped · "+name, "")
	}
}

func (codexParser) RecordAgent(a *Agent, line []byte, _ *Gate) error {
	var r codexRecord
	if err := decode(line, &r); err != nil {
		return err
	}
	a.seen(epoch(r.Timestamp))
	if r.Type != "event_msg" {
		return nil
	}
	switch p := &r.Payload; p.Type {
	case "token_count":
		if p.Info.Last.InputTokens > 0 {
			a.Context = p.Info.Last.InputTokens
		}
	case "item_completed":
		if p.Item != nil {
			a.codexItem(p.Item)
		}
	}
	return nil
}

func (a *Agent) codexItem(item *codexItem) {
	switch item.Type {
	case "AgentMessage":
		if text := item.text(); firstLine(text) != "" {
			a.Answer = trimAnswer(text)
		}
	case "CommandExecution":
		a.Steps++
		a.usedTool("Shell", commandLine(codexCommand(item.Command)))
	case "FileChange":
		a.Steps++
		path := ""
		if len(item.Changes) > 0 {
			path = slices.Min(slices.Collect(maps.Keys(item.Changes)))
		}
		a.usedTool("Edit", ShortPath(path, ""))
	case "McpToolCall":
		a.Steps++
		a.usedTool(item.Server+"."+item.Tool, "")
	}
}

// text is the text parts of the item's content; others, such as images, have none.
func (item *codexItem) text() string {
	var parts []string
	for _, c := range item.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

var codexShellFlag = regexp.MustCompile(`^-[A-Za-z]*c$`)

// codexCommand is the script of `zsh -lc SCRIPT`, or else the arguments joined.
func codexCommand(command any) string {
	if text, ok := command.(string); ok {
		return text
	}
	list, _ := command.([]any)
	args := make([]string, len(list))
	for i, arg := range list {
		args[i] = fmt.Sprint(arg)
	}
	if n := len(args); n >= 3 && codexShellFlag.MatchString(args[n-2]) {
		return args[n-1]
	}
	return strings.Join(args, " ")
}

// CodexLimits are the usage limits in a token_count line of a rollout.
func CodexLimits(line []byte) []Limit {
	var r codexRecord
	if decode(line, &r) != nil || r.Payload.RateLimits == nil {
		return nil
	}
	return r.Payload.RateLimits.limits()
}

func (r *codexRateLimits) limits() []Limit {
	var limits []Limit
	for _, l := range []codexRateLimit{r.Primary, r.Secondary} {
		if l.UsedPercent != nil {
			limits = append(limits, Limit{Label: codexWindow(l.WindowMinutes), Used: *l.UsedPercent, ResetsAt: l.ResetsAt})
		}
	}
	return limits
}

// codexWindow is "5h" or "7d" for a limit's window.
func codexWindow(minutes int64) string {
	switch {
	case minutes == 0:
		return "limit"
	case minutes%1440 == 0:
		return fmt.Sprintf("%dd", minutes/1440)
	case minutes%60 == 0:
		return fmt.Sprintf("%dh", minutes/60)
	}
	return fmt.Sprintf("%dm", minutes)
}
