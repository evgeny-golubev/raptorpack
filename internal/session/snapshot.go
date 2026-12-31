// Package session is the Session tab's data: what the daemon writes of it.
package session

import (
	"cmp"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Snapshot is everything the tab shows, as data. Nothing in it changes with the
// clock alone: times are in seconds since 1970, 0 when unknown, and the pane
// counts from them. Its JSON cuts every list and text to the limits below.
type Snapshot struct {
	// The header and MEMBERS.
	Tab      string   `json:"tab,omitempty"` // the tab's name, or empty for the date
	Members  []Member `json:"members,omitempty"`
	Selected string   `json:"selected,omitempty"` // the block ID of the member that the rest is about

	Talk Talk `json:"talk"` // CHAT, and the held requests in OPEN

	Agent   agent.Kind `json:"agent,omitempty"` // empty without an agent
	Session string     `json:"session_id,omitempty"`
	Error   string     `json:"error,omitempty"`   // why the agent's files can't be read
	Reading *int       `json:"reading,omitempty"` // percent, while a long transcript is first read

	Autopilot bool `json:"autopilot,omitempty"` // on for the agent

	// The main box.
	Title       string             `json:"title,omitempty"`
	Model       string             `json:"model,omitempty"` // as shown
	Effort      string             `json:"effort,omitempty"`
	Mode        string             `json:"mode,omitempty"`
	CodeMode    bool               `json:"code_mode,omitempty"`
	Branch      string             `json:"branch,omitempty"`
	Worktree    string             `json:"worktree,omitempty"` // the folder of a linked worktree
	Repo        string             `json:"repo,omitempty"`     // the folder of the repository it belongs to
	Requests    int                `json:"requests,omitempty"`
	WorkedMS    int64              `json:"worked_ms,omitempty"`
	Context     int64              `json:"context,omitempty"` // tokens
	Window      int64              `json:"window,omitempty"`
	Compactions int                `json:"compactions,omitempty"`
	Limits      []transcript.Limit `json:"limits,omitempty"`

	// GATE. Only each family's latest 5 checks have their Tool and Target.
	Gate transcript.Gate `json:"gate"`

	Plan *transcript.PlanView `json:"plan,omitempty"`

	// AGENTS: the agent's own subagents, oldest first. Their JSON has only what
	// is drawn.
	Agents []*transcript.Agent `json:"agents,omitempty"`

	// Runs are those that the selected agent opened, for AGENTS, and those in the panes
	// of members, oldest first.
	Runs []Run `json:"runs,omitempty"`

	Routines     []Routine `json:"routines,omitempty"`      // those in the selected agent's repository, by name
	RoutinesMore int       `json:"routines_more,omitempty"` // how many the JSON leaves out of Routines

	// PROCESSES: the background tasks that run, newest first, without those that
	// wait for a Hub agent.
	Processes []transcript.BackgroundTask `json:"processes,omitempty"`

	// OPEN.
	Ask       *Ask              `json:"ask,omitempty"`       // see SetAsk
	Questions []string          `json:"questions,omitempty"` // also plans to approve
	Tasks     []transcript.Task `json:"tasks,omitempty"`     // unfinished ones

	// The Receipt, with the latest 8 tests and failed commands, oldest first.
	Turn        Turn                 `json:"turn"`
	TestsPassed int                  `json:"tests_passed,omitempty"`
	TestsFailed int                  `json:"tests_failed,omitempty"`
	Tests       []transcript.TestRun `json:"tests,omitempty"`
	FailedTotal int                  `json:"failed_total,omitempty"`
	Failed      []transcript.Failure `json:"failed,omitempty"`

	Log []transcript.LogEntry `json:"log,omitempty"`

	Settings []config.Item `json:"settings,omitempty"` // the settings page's

	Changes *changes.Data `json:"changes,omitempty"` // the selected agent's, while the Changes tab is on
}

// Member is an agent in the tab.
type Member struct {
	Block  string     `json:"block"`
	Agent  agent.Kind `json:"agent"`
	Model  string     `json:"model,omitempty"` // as shown
	Effort string     `json:"effort,omitempty"`
	State  string     `json:"state"` // a rex.Pane… state
	Title  string     `json:"title,omitempty"`
	Used   *float64   `json:"used,omitempty"`  // percent of the context window
	Name   string     `json:"name,omitempty"`  // in the conversation, such as claude-1
	Asked  int        `json:"asked,omitempty"` // open requests to it
	Hub    bool       `json:"hub,omitempty"`   // by its pane's label, also before its Run is known
	Asks   bool       `json:"asks,omitempty"`  // its last turn ended with a question. Only the selected one's is known

	Autopilot bool `json:"autopilot,omitempty"` // on for it

	// Only the selected one's and those of Hub agents are known. See Reports.
	Stage  transcript.Report `json:"stage,omitzero"`
	Result transcript.Report `json:"result,omitzero"`
}

// Ask is a question of Claude that the user can answer from the panels.
type Ask struct {
	ID    string `json:"id"`
	Text  string `json:"text"`  // of its first question, on one line and masked
	Count int    `json:"count"` // of its questions

	// While Autopilot's clock runs: when it answers, and what, as Text is.
	Ends   int64  `json:"ends,omitempty"`
	Answer string `json:"answer,omitempty"`
}

// NewAsk takes the texts of all its questions, at least one.
func NewAsk(id string, texts []string) *Ask {
	return &Ask{ID: id, Text: oneLine(texts[0], maxText), Count: len(texts)}
}

// SetClock takes the short text of what Autopilot will answer, as it came.
func (a *Ask) SetClock(ends time.Time, answer string) {
	a.Ends, a.Answer = ends.Unix(), oneLine(answer, maxAutopilot)
}

// Given is an answer that Autopilot gave, not masked.
type Given struct {
	At               time.Time
	Question, Answer string
}

// AddGiven comes after Fill, and puts the answers in LOG by their time.
func (s *Snapshot) AddGiven(given []Given) {
	s.Log = slices.Clone(s.Log) // it's the State's
	for _, g := range given {
		at, i := g.At.Unix(), len(s.Log)
		for i > 0 && s.Log[i-1].At > at {
			i--
		}
		text := "autopilot answered: " + oneLine(g.Question, maxAutopilot) + " → " + oneLine(g.Answer, maxAutopilot)
		s.Log = slices.Insert(s.Log, i, transcript.LogEntry{At: at, Who: "main", Text: text})
	}
}

// SetAsk comes after Fill, as it takes the texts out of Questions. The ask can be nil.
func (s *Snapshot) SetAsk(ask *Ask, texts []string) {
	s.Ask = ask
	for _, text := range texts {
		masked := transcript.Mask(text)
		s.Questions = slices.DeleteFunc(s.Questions, func(q string) bool { return q == masked })
	}
}

// Routine is a saved prompt that starts on a schedule or by hand.
type Routine struct {
	Name string `json:"name"`
	On   bool   `json:"on"`
	// Next is the next start in words that change only at midnight, such as "today 09:00",
	// or "by hand" without a schedule. With one it's empty while the routine is off.
	Next string `json:"next,omitempty"`
	// State is that of the run that goes on, else of the newest: running, blocked, done,
	// failed or skipped. A missed start comes before an ended run. A routine without runs has
	// none, or new when an agent added it and it's off.
	State   string `json:"state,omitempty"`
	Error   string `json:"error,omitempty"`    // why it failed
	AddedBy string `json:"added_by,omitempty"` // the agent's name, or empty for the user

	// Those of the run in State.
	Stage    transcript.Report `json:"stage,omitzero"`
	Result   transcript.Report `json:"result,omitzero"`
	NoResult bool              `json:"no_result,omitempty"`
}

// Turn is the running turn or the last one. With At and without MS it runs.
type Turn struct {
	At      int64  `json:"at,omitempty"`
	MS      *int64 `json:"ms,omitempty"`
	Stopped bool   `json:"stopped,omitempty"`
	Agents  int    `json:"agents,omitempty"`
	Edits   int    `json:"edits,omitempty"`
	Errors  int    `json:"errors,omitempty"`
}

// Limits of the JSON, so that it stays well under wire.MaxLine: list items, and
// bytes of a text.
const (
	maxMembers   = 30
	maxChat      = 30 // lines
	maxLimits    = 10
	maxChecks    = 400 // as many as a transcript.State keeps
	maxPlanTasks = 100
	maxAgents    = 50
	maxTools     = 3 // of a subagent
	maxRuns      = 20
	maxRoutines  = 20
	maxProcesses = 50
	maxQuestions = 20
	MaxHeld      = 10
	maxTasks     = 100
	maxLog       = 300 // the same
	maxSettings  = 20
	maxScopes    = 4
	// The other fields at their limits leave little room for Changes: their texts are
	// shorter, and files go once all of its JSON is over the budget. Paths stay whole:
	// `raptorpack diff` sends one back to name its file.
	maxChangesText  = 100
	maxChangesBytes = 20 << 10

	maxFullBytes = 64 << 10 // of all posts' Full, the newest first

	listed       = 8 // tests and failed commands
	familyChecks = 5

	maxText     = 300
	maxQuestion = 1000 // shown whole, over several lines
	maxAnswer   = 512  // as transcript cuts it

	maxAutopilot = 120 // so that a question and its answer fit in a line of LOG

	maxRunName   = 40
	maxRunTask   = 120
	maxRunOutput = 240
	maxReport    = 160
	maxStatus    = 40 // of a task, a fixed word
)

// Fill sets what comes from the agent's session and transcript, where either can
// be nil. The daemon sets the other fields itself: Tab to Reading, Worktree,
// Repo, Plan, Agents, Runs and Processes, and Branch after Fill when git tells it. Use a
// new Snapshot each time, and encode it before the transcript is read on, since it
// shares the State's lists.
func (s *Snapshot) Fill(session *agent.Session, state *transcript.State) {
	if session == nil {
		session = &agent.Session{}
	}
	if state == nil {
		state = &transcript.State{}
	}
	if state.Unreadable() {
		s.Error = cmp.Or(s.Error, "its transcript has an unknown format")
	}
	recorded := transcript.Status{}
	if state.Status != nil {
		recorded = *state.Status
	}

	s.Title = cmp.Or(state.Title, session.Title)
	s.Effort = cmp.Or(state.Effort, session.Effort)
	s.Model = ui.ModelName(cmp.Or(strings.TrimSpace(session.ModelLabel), strings.TrimSpace(state.Model)))
	if s.Effort != "" {
		s.Model = effortSuffix.ReplaceAllString(s.Model, "")
	}
	s.Mode = cmp.Or(state.Mode, session.Mode)
	s.CodeMode = state.CodeMode
	if state.Branch != "HEAD" {
		s.Branch = state.Branch
	}
	s.Requests, s.WorkedMS = state.Requests, state.WorkedMS
	s.Context, s.Compactions = state.Context, state.Compactions
	s.Window = ContextWindow(session, state)
	s.Limits = session.Status.Limits
	if len(s.Limits) == 0 {
		s.Limits = recorded.Limits
	}

	s.Gate = state.Gate
	s.Questions = slices.Concat(waitingQuestions(state), replyQuestions(state))
	s.Tasks = openTasks(state)

	turn := state.Turn
	s.Turn = Turn{At: turn.At, MS: turn.MS, Stopped: turn.Stopped, Agents: turn.Agents, Edits: turn.Edits, Errors: turn.Errors}
	s.TestsPassed, s.TestsFailed = 0, 0
	for _, t := range state.Tests {
		if t.OK {
			s.TestsPassed++
		} else {
			s.TestsFailed++
		}
	}
	s.Tests = state.Tests
	s.Failed, s.FailedTotal = state.Failures, len(state.Failures)
	s.Log = state.Log
}

// ContextWindow is the session's context window in tokens, else the one that its
// transcript records, or 0.
func ContextWindow(session *agent.Session, state *transcript.State) int64 {
	if state.Status == nil {
		return session.Status.Window
	}
	return cmp.Or(session.Status.Window, state.Status.Window)
}

// ContextUsed is the percent of the context window that the context fills, or nil
// when either is unknown.
func ContextUsed(context, window int64) *float64 {
	if context <= 0 || window <= 0 {
		return nil
	}
	used := float64(context) / float64(window) * 100
	return &used
}

// effortSuffix is the "(High)" in "Gemini 4 Neon (High)".
var effortSuffix = regexp.MustCompile(`\s*\([A-Za-z]+\)\s*$`)

func waitingQuestions(state *transcript.State) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(state.Waiting)) {
		tool, ok := state.Tools[id]
		switch {
		case !ok:
		case tool.Name == "AskUserQuestion":
			for _, q := range tool.Input.Questions {
				out = append(out, transcript.Mask(q.Question))
			}
		default:
			out = append(out, "Plan awaiting approval: "+transcript.Mask(transcript.PlanTitle(tool.Input.Plan)))
		}
	}
	return out
}

var (
	listMark = regexp.MustCompile(`^\s*[-*>\d.)]*\s*`)
	emphasis = strings.NewReplacer("**", "", "`", "")
)

// replyQuestions are the questions in the agent's last reply, until the user
// writes again.
func replyQuestions(state *transcript.State) []string {
	if state.LastText.Seq < state.LastPrompt {
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(state.LastText.Text, "\n") {
		question := strings.TrimSpace(emphasis.Replace(listMark.ReplaceAllString(line, "")))
		if strings.HasSuffix(question, "?") {
			out = append(out, transcript.Mask(question))
		}
	}
	return out
}

func openTasks(state *transcript.State) []transcript.Task {
	var all []transcript.Task
	for _, id := range state.TaskOrder {
		if task := state.Tasks[id]; task != nil {
			all = append(all, *task)
		}
	}
	for _, todo := range state.Todos {
		all = append(all, transcript.Task{Text: cmp.Or(todo.Content, todo.Subject), Status: todo.Status})
	}
	return slices.DeleteFunc(all, func(t transcript.Task) bool {
		return t.Status == "completed" || t.Status == "deleted"
	})
}

// AgentRunning says whether a subagent still runs. A crashed one never gets
// Finished, so one that has been quiet for 5 minutes doesn't count.
func AgentRunning(a *transcript.Agent, now time.Time) bool {
	return !a.Finished && (a.Last == 0 || now.Unix()-a.Last <= 300)
}

// MarshalJSON applies the limits to a copy, and leaves what a Snapshot shares
// with a transcript.State as it is.
func (s Snapshot) MarshalJSON() ([]byte, error) {
	short := func(texts ...*string) {
		for _, text := range texts {
			*text = cut(*text, maxText)
		}
	}
	reports := func(stage, result *transcript.Report) {
		stage.Text, result.Text = cut(stage.Text, maxReport), cut(result.Text, maxReport)
	}
	short(&s.Tab, &s.Error, &s.Title, &s.Model, &s.Effort, &s.Mode, &s.Branch, &s.Worktree, &s.Repo)
	s.Members = limited(firstN(s.Members, maxMembers), func(m *Member) {
		short(&m.Model, &m.Title, &m.Name)
		m.Effort = cut(m.Effort, maxRunName)
		reports(&m.Stage, &m.Result)
	})
	s.Talk.Error = cut(s.Talk.Error, maxQuestion)
	s.Talk.Chat = limited(lastN(s.Talk.Chat, maxChat), func(l *ChatLine) {
		short(&l.From, &l.To, &l.Text)
	})
	room := maxFullBytes
	for i := len(s.Talk.Chat) - 1; i >= 0; i-- {
		l := &s.Talk.Chat[i]
		if len(l.Full) > room {
			l.Full = ""
		}
		room -= len(l.Full)
	}
	s.Talk.Held = limited(firstN(s.Talk.Held, MaxHeld), func(h *Held) {
		short(&h.Name, &h.From)
		h.Why = cut(h.Why, maxQuestion)
	})
	s.Limits = limited(firstN(s.Limits, maxLimits), func(l *transcript.Limit) { short(&l.Label) })
	s.Gate.Checks = limited(lastN(s.Gate.Checks, maxChecks), func(c *transcript.Check) { short(&c.Tool, &c.Target) })
	inFamily := map[string]int{}
	for i := len(s.Gate.Checks) - 1; i >= 0; i-- {
		c := &s.Gate.Checks[i]
		if inFamily[c.Family]++; inFamily[c.Family] > familyChecks {
			c.Tool, c.Target = "", ""
		}
	}
	if s.Plan != nil {
		plan := *s.Plan
		short(&plan.Name, &plan.Phase)
		plan.Tasks = limited(firstN(plan.Tasks, maxPlanTasks), func(t *transcript.PlanTask) { short(&t.ID, &t.Title) })
		s.Plan = &plan
	}
	s.Agents = limited(lastN(s.Agents, maxAgents), func(a **transcript.Agent) {
		// Only these, since an Agent also holds its open calls.
		sent := transcript.Agent{
			ID: (*a).ID, Type: (*a).Type, Description: (*a).Description, Finished: (*a).Finished,
			Steps: (*a).Steps, Start: (*a).Start, Last: (*a).Last, Context: (*a).Context,
			Tools:  limited(lastN((*a).Tools, maxTools), func(tool *string) { short(tool) }),
			Answer: cut((*a).Answer, maxAnswer),
		}
		short(&sent.Type, &sent.Description)
		*a = &sent
	})
	s.Runs = limited(keptRuns(s.Runs), func(r *Run) {
		r.Name, r.Task, r.Output = cut(r.Name, maxRunName), cut(r.Task, maxRunTask), cut(r.Output, maxRunOutput)
		reports(&r.Stage, &r.Result)
	})
	s.RoutinesMore = max(0, len(s.Routines)-maxRoutines)
	s.Routines = limited(firstN(s.Routines, maxRoutines), func(r *Routine) {
		r.Name = cut(r.Name, maxText)
		r.Next, r.AddedBy, r.Error = cut(r.Next, maxRunName), cut(r.AddedBy, maxRunName), cut(r.Error, maxRunTask)
		reports(&r.Stage, &r.Result)
	})
	s.Processes = limited(firstN(s.Processes, maxProcesses), func(p *transcript.BackgroundTask) {
		*p = transcript.BackgroundTask{Name: cut(p.Name, maxText), At: p.At, Monitor: p.Monitor}
	})
	if s.Ask != nil {
		ask := *s.Ask
		short(&ask.Text)
		ask.Answer = cut(ask.Answer, maxAutopilot)
		s.Ask = &ask
	}
	s.Questions = limited(firstN(s.Questions, maxQuestions), func(q *string) { *q = cut(*q, maxQuestion) })
	s.Tasks = limited(firstN(s.Tasks, maxTasks), func(t *transcript.Task) { t.Text, t.Status = cut(t.Text, maxText), cut(t.Status, maxStatus) })
	s.Tests = limited(lastN(s.Tests, listed), func(t *transcript.TestRun) { short(&t.Command) })
	s.Failed = limited(lastN(s.Failed, listed), func(f *transcript.Failure) { short(&f.Command, &f.Error) })
	s.Log = limited(lastN(s.Log, maxLog), func(e *transcript.LogEntry) { short(&e.Text, &e.Detail) })
	s.Settings = limited(firstN(s.Settings, maxSettings), func(i *config.Item) {
		i.Label, i.Note = cut(i.Label, maxRunName), cut(i.Note, maxText)
	})
	if s.Changes != nil {
		s.Changes = limitChanges(*s.Changes)
	}

	type plain Snapshot
	return json.Marshal(plain(s))
}

// limitChanges applies the limits to d, a copy, and then drops files from the end of
// the scope with the most until its JSON fits maxChangesBytes.
func limitChanges(d changes.Data) *changes.Data {
	short := func(texts ...*string) {
		for _, text := range texts {
			*text = cut(*text, maxChangesText)
		}
	}
	short(&d.Root, &d.Branch, &d.Error)
	d.Scopes = limited(firstN(d.Scopes, maxScopes), func(sc *changes.Scope) {
		short(&sc.Name, &sc.Note, &sc.Problem, &sc.Versus)
		sc.Files = limited(sc.Files, func(f *changes.File) { short(&f.Mark) })
	})

	jsonSize := func(v any) int {
		data, _ := json.Marshal(v) // nothing in it can fail
		return len(data)
	}
	size := jsonSize(d) + 16*len(d.Scopes) // with room for each scope's "more" to grow
	sizes := make([][]int, len(d.Scopes))
	for i, sc := range d.Scopes {
		for _, f := range sc.Files {
			sizes[i] = append(sizes[i], jsonSize(f)+1) // and its comma
		}
	}
	for size > maxChangesBytes && len(d.Scopes) > 0 {
		most := 0
		for i := range d.Scopes {
			if len(d.Scopes[i].Files) > len(d.Scopes[most].Files) {
				most = i
			}
		}
		sc := &d.Scopes[most]
		n := len(sc.Files) - 1
		if n < 0 {
			break
		}
		size -= sizes[most][n]
		sc.Files, sizes[most], sc.More = sc.Files[:n], sizes[most][:n], sc.More+1
	}
	return &d
}

func firstN[T any](list []T, n int) []T { return list[:min(n, len(list))] }

func lastN[T any](list []T, n int) []T { return list[max(0, len(list)-n):] }

// limited is a copy of the list with each item changed.
func limited[T any](list []T, change func(*T)) []T {
	list = slices.Clone(list)
	for i := range list {
		change(&list[i])
	}
	return list
}

// cut shortens text to n bytes and an ellipsis.
func cut(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return strings.ToValidUTF8(text[:n], "") + "…"
}
