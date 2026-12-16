package transcript

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// LogEntry is one line of the session log.
type LogEntry struct {
	ID     int    `json:"id"` // stays when older entries go
	At     int64  `json:"at,omitempty"`
	Who    string `json:"who"`
	Text   string `json:"text"`
	Kind   string `json:"kind,omitempty"`
	Detail string `json:"detail,omitempty"` // the command, when Text describes it
}

// log adds the first line of text to the session log. who is main, agent, gate
// or advisor. kind is "" or one of test_ok, cmd, explore, error, web, search,
// mcp, workflow, agent and lifecycle. Mask commands, URLs and errors first, and a
// URL before it's shortened.
func (s *State) log(who, text, kind string) {
	s.logDetail(who, text, kind, "")
}

func (s *State) logDetail(who, text, kind, detail string) {
	s.LogSeq++
	s.Log = appendLimited(s.Log, LogEntry{
		ID:  s.LogSeq,
		At:  s.now(),
		Who: who,
		// A copy, or the whole text would stay in memory.
		Text:   strings.Clone(firstLine(text)),
		Kind:   kind,
		Detail: detail,
	}, 300)
}

type TestRun struct {
	Command string `json:"command"`
	OK      bool   `json:"ok"`
}

type Failure struct {
	Command string `json:"command"`
	Error   string `json:"error"`
}

// commandRun is a finished shell command, as the agent recorded it.
type commandRun struct {
	Command     string
	Description string // the agent's own words for it, or ""
	Failed      bool
	Error       string
	Logged      bool // the parser has put it in the log already
	Background  bool // it only started, or failed to, so it's no test run
}

func (s *State) commandRan(run commandRun) {
	command := commandLine(run.Command)
	test := ""
	if !run.Background {
		test = testCommand(run.Command)
	}
	if test != "" {
		s.addTest(test, !run.Failed)
	}
	if run.Failed {
		s.Failures = appendLimited(s.Failures, Failure{Command: Mask(command), Error: Mask(firstLine(run.Error))}, 200)
	}
	if run.Logged || command == "" && !run.Failed {
		return
	}

	text, detail := Mask(firstLine(run.Description)), Mask(command)
	if text == "" {
		text, detail = Mask(displayCommand(run.Command, s.Root)), ""
	}
	if test != "" {
		text, detail = Mask(test), ""
	}
	switch {
	case run.Failed:
		s.logDetail("main", "✗ "+text, "error", detail)
	case test != "":
		s.log("main", text, "test_ok")
	case strings.HasPrefix(command, "sleep "), command == "true", strings.HasPrefix(command, "rex session rename "):
	case isReadCommand(run.Command):
		s.logDetail("main", text, "explore", detail)
	default:
		s.logDetail("main", text, "cmd", detail)
	}
}

func (s *State) addTest(command string, ok bool) {
	s.Tests = appendLimited(s.Tests, TestRun{Command: Mask(command), OK: ok}, 200)
}

// Tool is a tool call that waits for its result.
type Tool struct {
	Name  string    `json:"name"`
	Input ToolInput `json:"input"`
}

// ToolInput has what is shown of a call, with Claude Code's names. Leave out
// large values, such as a file's new text. The text is as the agent wrote it, and
// masked only in JSON.
type ToolInput struct {
	Command      string     `json:"command,omitempty"`
	FilePath     string     `json:"file_path,omitempty"`
	NotebookPath string     `json:"notebook_path,omitempty"`
	Path         string     `json:"path,omitempty"`
	Pattern      string     `json:"pattern,omitempty"`
	URL          string     `json:"url,omitempty"`
	Description  string     `json:"description,omitempty"`
	Questions    []Question `json:"questions,omitempty"` // of AskUserQuestion
	Plan         string     `json:"plan,omitempty"`      // of ExitPlanMode
	// Args is what else the parser needs when the result comes.
	Args any `json:"-"`
}

type Question struct {
	Question string `json:"question"`
}

// questionText is a question that an agent recorded as an object or only as a text.
type questionText string

func (q *questionText) UnmarshalJSON(data []byte) error {
	if json.Unmarshal(data, (*string)(q)) == nil {
		return nil
	}
	var object struct{ Question, Prompt, Header string }
	err := Decode(data, &object)
	*q = questionText(cmp.Or(object.Question, object.Prompt, object.Header))
	return err
}

func questionsOf(texts []questionText) []Question {
	var questions []Question
	for _, text := range texts {
		questions = append(questions, Question{Question: string(text)})
	}
	return questions
}

// MarshalJSON masks the agent's text, since JSON is what leaves the daemon.
func (in ToolInput) MarshalJSON() ([]byte, error) {
	type plain ToolInput
	for _, text := range []*string{&in.Command, &in.FilePath, &in.NotebookPath, &in.Path, &in.Pattern, &in.URL, &in.Description, &in.Plan} {
		*text = Mask(*text)
	}
	in.Questions = slices.Clone(in.Questions)
	for i := range in.Questions {
		in.Questions[i].Question = Mask(in.Questions[i].Question)
	}
	return json.Marshal(plain(in))
}

// target is what a call was about, short and masked.
func (in ToolInput) target() string {
	return Mask(cmp.Or(commandLine(in.Command), in.FilePath, in.NotebookPath, in.Path, in.Pattern, in.URL, in.Description))
}

// Gate has the latest permission checks, and the totals of all.
type Gate struct {
	Checks   []Check        `json:"checks,omitempty"`
	Total    int            `json:"total,omitempty"`
	Verdicts map[string]int `json:"verdicts,omitempty"`
	Families map[string]int `json:"families,omitempty"`
}

type Check struct {
	Verdict string `json:"verdict"` // allowed, classifier, you or denied
	Family  string `json:"family"`  // file, shell or other
	Tool    string `json:"tool"`
	Target  string `json:"target,omitempty"`
	Sub     bool   `json:"sub,omitempty"` // a subagent's
}

// Decision is Claude Code's record of a permission check.
type Decision struct {
	Decision   string `json:"decision"`
	Source     string `json:"source"`
	ReasonType string `json:"reasonType"`
}

func newGate() Gate {
	return Gate{Verdicts: map[string]int{}, Families: map[string]int{}}
}

var (
	fileTools  = set("Read Edit Write MultiEdit NotebookEdit Glob Grep")
	shellTools = set("Bash BashOutput KillShell Monitor")
)

func (g *Gate) check(d Decision, tool string, in ToolInput, sub bool) {
	family := "other"
	switch {
	case fileTools[tool]:
		family = "file"
	case shellTools[tool]:
		family = "shell"
	}
	verdict := d.verdict()
	g.Total++
	g.Verdicts[verdict]++
	g.Families[family]++
	g.Checks = appendLimited(g.Checks, Check{Verdict: verdict, Family: family, Tool: tool, Target: in.target(), Sub: sub}, 400)
}

func (d Decision) verdict() string {
	switch {
	case d.Decision == "reject":
		return "denied"
	case strings.HasPrefix(d.Source, "user"):
		return "you"
	case d.ReasonType == "classifier":
		return "classifier"
	}
	return "allowed" // by a rule or the mode
}

// BackgroundTask is a shell or monitor that Claude started in the background.
type BackgroundTask struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	At      int64  `json:"at,omitempty"`
	Monitor bool   `json:"monitor,omitempty"`
	Hub     bool   `json:"hub,omitempty"` // waits for a Hub agent, so it isn't shown as a process
	Expires int64  `json:"expires,omitempty"`
	Test    string `json:"-"` // a shell's test command, whose result comes at its end
}

// The last one skips quoted text, or a `;` in the question would end the search.
var hubCommand = regexp.MustCompile(`(?s)\brex\s+do\s+[^\n|;&]*?hub_[A-Za-z]` +
	`|\braptorpack["']?[ \t]+(?:hub|wait)\b` +
	`|\braptorpack["']?[ \t]+ask\b(?:\\.|"(?:\\.|[^"\\])*"|'[^']*'|[^\n|;&"'\\])*[ \t]--wait\b`)

// taskStarted adds a background task. tool is Bash or Monitor, and timeoutMS a
// monitor's, or 0.
func (s *State) taskStarted(id, tool string, in ToolInput, timeoutMS int64, persistent bool) {
	task := BackgroundTask{
		ID:      id,
		Name:    Mask(commandLine(in.Command)),
		At:      s.now(),
		Monitor: tool == "Monitor",
		Hub:     hubCommand.MatchString(in.Command),
	}
	if task.Monitor {
		task.Name = cmp.Or(Mask(in.Description), "monitor")
		if task.At != 0 && timeoutMS > 0 && !persistent {
			task.Expires = task.At + timeoutMS/1000
		}
	} else {
		// A copy, or the whole command would stay in memory.
		task.Test = strings.Clone(testCommand(in.Command))
	}
	s.TasksBG[id] = task
}

// RunningTasks are the tasks of all that still run, newest first. Each needs its
// own live shell of Claude's, of the ages in seconds, that started within 10
// seconds of it: when Claude restarts, the transcript never gets a task's end.
func RunningTasks(all map[string]BackgroundTask, now int64, shellAges []int64) []BackgroundTask {
	var tasks []BackgroundTask
	for _, task := range all {
		if task.At != 0 && (task.Expires == 0 || now <= task.Expires) {
			tasks = append(tasks, task)
		}
	}
	slices.SortFunc(tasks, func(a, b BackgroundTask) int {
		return cmp.Or(cmp.Compare(b.At, a.At), cmp.Compare(a.ID, b.ID))
	})
	ages := slices.Clone(shellAges)
	return slices.DeleteFunc(tasks, func(task BackgroundTask) bool {
		i := slices.IndexFunc(ages, func(age int64) bool {
			apart := now - task.At - age
			return -10 <= apart && apart <= 10
		})
		if i < 0 {
			return true
		}
		ages = slices.Delete(ages, i, i+1)
		return false
	})
}
