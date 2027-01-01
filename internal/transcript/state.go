package transcript

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Parser reads one agent's transcripts. Each parser's file adds its own to
// parsers, in an init.
type Parser interface {
	// Record adds one line of a session's transcript to s. The error says that
	// the line isn't JSON; a record of no interest is none.
	Record(s *State, line []byte) error
	// RecordAgent adds one line of a subagent's transcript to a, and its
	// permission checks to gate.
	RecordAgent(a *Agent, line []byte, gate *Gate) error
}

// parsers has each agent's parser by the agent's ID.
var parsers = map[string]Parser{}

// parserOf is an agent's parser, or Claude's for an unknown agent.
func parserOf(agent string) Parser {
	if p, ok := parsers[agent]; ok {
		return p
	}
	return parsers["claude"]
}

// Decode is json.Unmarshal that leaves out a value of an unexpected type, where
// the rest of the record is still good.
func Decode(data []byte, v any) error {
	err := json.Unmarshal(data, v)
	var wrongType *json.UnmarshalTypeError
	if errors.As(err, &wrongType) {
		return nil
	}
	return err
}

// State is what a transcript tells about a session. Its JSON, for the test cases,
// has the names of the 1.x state. Times are in seconds since 1970 and 0 when
// unknown, but At and Prompt.At are the transcript's own time stamps.
type State struct {
	Parser string `json:"parser,omitempty"` // the agent's ID
	Seq    int    `json:"seq,omitempty"`    // lines so far; the latest line's number
	Broken int    `json:"broken,omitempty"` // lines that aren't JSON
	At     string `json:"at,omitempty"`     // of the latest record

	Title       string  `json:"title,omitempty"`
	Root        string  `json:"root,omitempty"`
	Branch      string  `json:"branch,omitempty"`
	Model       string  `json:"model,omitempty"`
	Effort      string  `json:"effort,omitempty"`
	Mode        string  `json:"mode,omitempty"`
	CodeMode    bool    `json:"code_mode,omitempty"`
	Context     int64   `json:"context,omitempty"` // tokens
	Status      *Status `json:"status,omitempty"`
	Requests    int     `json:"requests,omitempty"`
	Compactions int     `json:"compactions,omitempty"`
	WorkedMS    int64   `json:"claude_ms,omitempty"`

	Prompts    []Prompt `json:"prompts,omitempty"`
	LastPrompt int      `json:"last_prompt,omitempty"` // its Seq
	LastText   Reply    `json:"last_text,omitzero"`
	Turn       Turn     `json:"turn"`
	Runs       []Run    `json:"runs,omitempty"`

	Tools     map[string]Tool  `json:"tools,omitempty"`   // calls without a result yet, by ID
	Waiting   map[string]bool  `json:"waiting,omitempty"` // the Tools that wait for the user
	Todos     []Todo           `json:"todos,omitempty"`
	Tasks     map[string]*Task `json:"tasks,omitempty"`
	TaskOrder []string         `json:"task_order,omitempty"`
	Plan      *Plan            `json:"plan,omitempty"`

	Tests    []TestRun  `json:"tests,omitempty"`
	Failures []Failure  `json:"failures,omitempty"`
	Gate     Gate       `json:"gate"`
	Log      []LogEntry `json:"log,omitempty"`
	LogSeq   int        `json:"log_seq,omitempty"`

	TasksBG map[string]BackgroundTask `json:"tasks_bg,omitempty"`

	// Claude only: team members by name, and background subagents as "task:<id>".
	TeammateDesc   map[string]string `json:"teammate_desc,omitempty"`
	TeammateReport map[string]int64  `json:"teammate_report,omitempty"`
	TeammateDone   map[string]int64  `json:"teammate_done,omitempty"`
	LocalCommand   bool              `json:"local_command,omitempty"`
	LastAsked      Asked             `json:"last_asked,omitzero"`

	// Codex only: the latest activity of each subagent, by thread ID.
	SubagentStatus map[string]string `json:"subagent_status,omitempty"`

	// agy only: calls in order, since results don't name theirs, and the role of
	// each subagent.
	AgyPending []Tool            `json:"agy_pending,omitempty"`
	AgyRoles   map[string]string `json:"agy_roles,omitempty"`
}

// Asked is an AskUserQuestion call that has its result.
type Asked struct {
	Questions []Question `json:"questions,omitempty"`
	Done      int64      `json:"done,omitempty"`
}

type Prompt struct {
	Text string `json:"text"`
	Seq  int    `json:"seq"`
	At   string `json:"at,omitempty"`
}

type Reply struct {
	Text string `json:"text"`
	Seq  int    `json:"seq"`
}

// Turn is what the agent did since the latest prompt.
type Turn struct {
	At      int64                `json:"at,omitempty"`
	Seq     int                  `json:"seq,omitempty"`
	MS      *int64               `json:"ms,omitempty"` // set a new pointer to end the turn; 0 is an ended turn too
	Stopped bool                 `json:"stopped,omitempty"`
	Final   string               `json:"final,omitempty"` // the message that ended it, whose later records move the end
	Order   []string             `json:"order,omitempty"` // the paths in Files
	Files   map[string]*FileEdit `json:"files,omitempty"`
	Edits   int                  `json:"edits,omitempty"`
	Errors  int                  `json:"errors,omitempty"`
	Agents  int                  `json:"agents,omitempty"`
	Stage   Report               `json:"stage,omitzero"`

	hunkBytes int // of all Files, up to hunkLimit
}

func (t Turn) Running() bool { return t.At != 0 && t.MS == nil }

type FileEdit struct {
	Hunks   []Hunk `json:"hunks,omitempty"`
	Cut     bool   `json:"cut,omitempty"` // hunks are missing, as the turn has too many
	Added   int    `json:"added,omitempty"`
	Removed int    `json:"removed,omitempty"`
	Created bool   `json:"created,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

// Hunk has the shape of Claude Code's structuredPatch. Each line starts with a
// space, "+" or "-".
type Hunk struct {
	OldStart int      `json:"oldStart"`
	OldLines int      `json:"oldLines"`
	NewStart int      `json:"newStart"`
	NewLines int      `json:"newLines"`
	Lines    []string `json:"lines"`
}

// Run is a prompt and how long its turn took by the clock, for the Dashboard.
type Run struct {
	At   int64  `json:"at,omitempty"`
	Text string `json:"text"`
	Seq  int    `json:"seq"`
	MS   *int64 `json:"ms,omitempty"` // nil while it runs, and when its length is unknown
}

type Todo struct {
	Content string `json:"content,omitempty"`
	Subject string `json:"subject,omitempty"`
	Status  string `json:"status,omitempty"`
}

type Task struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

// Plan is the plan file that an exec skill works on.
type Plan struct {
	Path   string `json:"path,omitempty"`
	Cwd    string `json:"cwd,omitempty"`
	At     int64  `json:"at,omitempty"`
	Last   int64  `json:"last,omitempty"` // the latest work on it
	DoneAt int64  `json:"done_at,omitempty"`
	Phase  string `json:"phase,omitempty"`
}

// Status is a session's context window in tokens and its usage limits.
type Status struct {
	Window int64   `json:"window,omitempty"`
	Limits []Limit `json:"limits,omitempty"`
}

type Limit struct {
	Label    string  `json:"label"` // "5h" or "7d"
	Used     float64 `json:"used"`  // percent
	ResetsAt int64   `json:"resets_at,omitempty"`
}

func NewState(parser string) *State {
	return &State{
		Parser:         parser,
		Turn:           newTurn(0, 0),
		Tools:          map[string]Tool{},
		Waiting:        map[string]bool{},
		Tasks:          map[string]*Task{},
		Gate:           newGate(),
		TasksBG:        map[string]BackgroundTask{},
		TeammateDesc:   map[string]string{},
		TeammateReport: map[string]int64{},
		TeammateDone:   map[string]int64{},
		SubagentStatus: map[string]string{},
		AgyRoles:       map[string]string{},
	}
}

func newTurn(at int64, seq int) Turn {
	return Turn{At: at, Seq: seq, Files: map[string]*FileEdit{}}
}

// record adds one line of the transcript. Everything that reads goes through it.
func (s *State) record(line []byte) {
	s.Seq++
	before := s.Turn.MS
	if err := parserOf(s.Parser).Record(s, line); err != nil {
		s.Broken++
		return
	}
	if s.Turn.MS != nil && s.Turn.MS != before {
		s.endRun()
	}
}

// endRun ends the latest run with its turn. Its length is by the clock, since an
// agent's own turn length can leave out time, such as waiting for tools.
func (s *State) endRun() {
	if len(s.Runs) == 0 || s.Turn.Stopped {
		return
	}
	run := &s.Runs[len(s.Runs)-1]
	if run.Seq != s.Turn.Seq || run.MS != nil && s.Turn.Final == "" {
		return
	}
	ms := *s.Turn.MS
	if now := s.now(); run.At != 0 && now >= run.At {
		ms = (now - run.At) * 1000
	}
	run.MS = &ms
}

// now is the time of the latest record, or 0.
func (s *State) now() int64 {
	return epoch(s.At)
}

// elapsed is how long the turn has taken at the latest record, in milliseconds,
// and false when a time is missing.
func (s *State) elapsed() (int64, bool) {
	now := s.now()
	if s.Turn.At == 0 || now == 0 {
		return 0, false
	}
	return max(0, now-s.Turn.At) * 1000, true
}

// stopTurn ends a running turn that the user interrupted.
func (s *State) stopTurn() {
	if ms, ok := s.elapsed(); ok && s.Turn.MS == nil {
		s.Turn.MS = &ms
		s.Turn.Stopped = true
	}
}

// addPrompt starts a new turn with a prompt the user wrote. Text that the agent
// adds itself must not get here.
func (s *State) addPrompt(text string) {
	// A copy, or what the agent added around it would stay in memory.
	text = strings.Clone(strings.Trim(text, space))
	if text == "" {
		return
	}
	now := s.now()
	s.Turn = newTurn(now, s.Seq)
	// A queued prompt is recorded twice, with no reply between the two. The same
	// words after a reply are a new request.
	if n := len(s.Prompts); n > 0 && s.Prompts[n-1].Text == text && s.LastText.Seq <= s.Prompts[n-1].Seq {
		s.Runs[len(s.Runs)-1].Seq = s.Seq
		return
	}
	s.Prompts = appendLimited(s.Prompts, Prompt{Text: text, Seq: s.Seq, At: s.At}, 200)
	s.Runs = appendLimited(s.Runs, Run{At: now, Text: text, Seq: s.Seq}, 200)
	s.log("main", "› "+text, "")
	s.LastPrompt = s.Seq
}

func (s *State) reply(text string) {
	s.LastText = Reply{Text: text, Seq: s.Seq}
	if stage := stageOf(text); stage.Kind != "" {
		s.Turn.Stage = stage
	}
}

// finalText is the last message of a turn that has ended, or "".
func (s *State) finalText() string {
	if s.Turn.Running() || s.Turn.Stopped || s.LastText.Seq <= s.Turn.Seq {
		return ""
	}
	return s.LastText.Text
}

// Result is the result that the agent gave at the end of its turn.
func (s *State) Result() Report {
	return ResultOf(s.finalText())
}

// Asks says that the turn has ended with a question to the user: the last line of
// its last message is one. A code block at the end has its fence as the last line.
func (s *State) Asks() bool {
	text := strings.TrimSpace(s.finalText())
	line := strings.TrimRight(text[strings.LastIndexByte(text, '\n')+1:], afterMark)
	return strings.HasSuffix(line, "?") || strings.HasSuffix(line, "？")
}

// afterMark can stand after a sentence's last mark.
const afterMark = space + `*"'”’“‘»«›‹)]}）】」』`

// hunkLimit is how much of a turn's changes stays in memory: it can go on for
// hours and write whole files.
const hunkLimit = 4 << 20

// edited adds an edit of a file to the turn and the log, where verb is such as
// "Edit" or "Write". created only counts for the file's first edit in the turn.
func (s *State) edited(verb, path string, hunks []Hunk, created bool) *FileEdit {
	f := s.Turn.Files[path]
	if f == nil {
		f = &FileEdit{Created: created}
		s.Turn.Files[path] = f
		s.Turn.Order = append(s.Turn.Order, path)
	}
	for _, hunk := range hunks {
		size := 0
		for _, line := range hunk.Lines {
			size += len(line) + 16 // of the string's header
			switch {
			case strings.HasPrefix(line, "+"):
				f.Added++
			case strings.HasPrefix(line, "-"):
				f.Removed++
			}
		}
		if s.Turn.hunkBytes+size > hunkLimit {
			f.Cut = true
			continue
		}
		s.Turn.hunkBytes += size
		f.Hunks = append(f.Hunks, hunk)
	}
	s.Turn.Edits++
	s.log("main", verb+" → "+ShortPath(path, s.Root), "")
	return f
}

// absolute is a path that the agent gave from its folder.
func (s *State) absolute(path string) string {
	if strings.HasPrefix(path, "/") || s.Root == "" {
		return path
	}
	return s.Root + "/" + strings.TrimPrefix(path, "./")
}

// hasRead, searched and visited log what the agent looked at, unless it's empty.
// Queries and URLs are masked, and paths aren't.
func (s *State) hasRead(path string) {
	if path != "" {
		s.log("main", "read "+ShortPath(path, s.Root), "explore")
	}
}

func (s *State) searched(query string) {
	if query != "" {
		s.log("main", Mask(query), "search")
	}
}

func (s *State) visited(url string) {
	if url != "" {
		s.log("main", shortURL(url), "web")
	}
}

func (s *State) compacted() {
	s.Compactions++
	s.log("main", "Compacted context", "lifecycle")
}

// appendLimited appends to a list that keeps its latest limit items.
func appendLimited[T any](list []T, item T, limit int) []T {
	list = append(list, item)
	if len(list) > limit {
		list = slices.Delete(list, 0, len(list)-limit)
	}
	return list
}

// Agent is what a subagent's own transcript tells about it.
type Agent struct {
	ID      string          `json:"id"`
	Parser  string          `json:"parser,omitempty"`
	Steps   int             `json:"steps,omitempty"`
	Tools   []string        `json:"tools,omitempty"` // the latest 3, as "name target"
	Calls   map[string]Tool `json:"calls,omitempty"` // without a result yet, by ID
	Start   int64           `json:"start,omitempty"`
	Last    int64           `json:"last,omitempty"`
	Model   string          `json:"model,omitempty"`
	Context int64           `json:"context,omitempty"`
	Answer  string          `json:"answer,omitempty"`

	// Not from its transcript, so they stay when that is read again.
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
	Teammate    string `json:"teammate,omitempty"` // its name in the team
	Finished    bool   `json:"finished,omitempty"`
}

func NewAgent(id, parser string) *Agent {
	return &Agent{ID: id, Parser: parser, Calls: map[string]Tool{}}
}

// record adds one line of the subagent's transcript. gate is the session's.
func (a *Agent) record(line []byte, gate *Gate) error {
	return parserOf(a.Parser).RecordAgent(a, line, gate)
}

// seen notes the time of a record; 0 is none.
func (a *Agent) seen(at int64) {
	if at == 0 {
		return
	}
	if a.Start == 0 {
		a.Start = at
	}
	a.Last = at
}

func (a *Agent) usedTool(name, target string) {
	if target != "" {
		name += " " + Mask(target)
	}
	a.Tools = appendLimited(a.Tools, name, 3)
}
