package daemon

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

var update = flag.Bool("update", false, "write testdata/snap again")

const (
	goldenClock = 1798018200 // 2026-12-23T09:30:00Z, the Lua tests' clock
	samples     = "../../testdata/snap/src/"
	sampleAge   = 120 // seconds from a sample's last entry to the golden clock
)

// TestSnapFixtures writes the snapshot files that the Lua tests read.
func TestSnapFixtures(t *testing.T) {
	used := 42.5
	claude := sessiontab.Member{Block: "block:1", Agent: agent.Claude, Model: "Opus 4.7", State: rex.PaneWorking, Title: "Fix the login", Used: &used, Name: "claude-1"}
	codex := sessiontab.Member{Block: "block:2", Agent: agent.Codex, State: rex.PaneIdle, Title: "Write the tests", Name: "codex-1"}
	long := strings.Repeat("a very long title that goes on ", 6)
	settings := config.Items(config.Defaults())
	handmade := map[string]sessiontab.Snapshot{
		"one_agent": {
			Tab: "demo", Members: []sessiontab.Member{claude}, Selected: "block:1", Agent: agent.Claude,
			Title: claude.Title, Model: claude.Model, Branch: "main", Repo: "/tmp/demo", Settings: settings,
		},
		"two_agents": {
			Tab: "demo", Members: []sessiontab.Member{claude, codex}, Selected: "block:2", Agent: agent.Codex,
			Title: codex.Title, Branch: "main", Repo: "/tmp/demo", Settings: settings,
		},
		"no_agents": {Tab: "demo", Settings: settings},
		"long_names": {
			Tab:      "a tab with a name much longer than the sidecar",
			Members:  []sessiontab.Member{{Block: "block:1", Agent: agent.Claude, State: rex.PaneWorking, Title: long, Name: "claude-1"}},
			Selected: "block:1", Agent: agent.Claude, Title: long,
			Branch: "feature/" + strings.Repeat("very-long-branch-name-", 4) + "end", Repo: "/tmp/demo", Settings: settings,
		},
	}
	built := map[string]sessiontab.Snapshot{
		"claude_session": claudeSession(t),
		"codex_limits":   codexLimits(t),
		"open_items":     openItems(t),
		"error_reading":  errorReading(),
		"big":            bigSession(),
	}
	// After all the others, so that their seqs stay.
	later := map[string]sessiontab.Snapshot{"changes_repo": changesRepo()}

	clock := time.UnixMilli(1_766_000_000_000)
	dir := t.TempDir()
	w, err := snap.New(dir, func() time.Time { return clock })
	uiMust(t, err)
	folder := filepath.Join("..", "..", "testdata", "snap")
	all := maps.Clone(handmade)
	maps.Copy(all, built)
	maps.Copy(all, later)
	// In order, for fixed seqs, the handmade ones first so theirs stay.
	order := slices.Concat(slices.Sorted(maps.Keys(handmade)), slices.Sorted(maps.Keys(built)), slices.Sorted(maps.Keys(later)))
	for _, name := range order {
		data, err := json.Marshal(all[name])
		uiMust(t, err)
		if len(data) > snapshotLimit {
			t.Errorf("%s: %d bytes, over the limit of a snapshot", name, len(data))
		}
		uiMust(t, w.Write(name, sidecarKind, data))
		file := filepath.Join(dir, name+".json")
		if _, _, ok := readSnap(file); !ok {
			t.Errorf("%s: its data doesn't decode into a Snapshot", name)
		}
		got, err := os.ReadFile(file)
		uiMust(t, err)
		snapFixture(t, filepath.Join(folder, name+".json"), got)
	}

	_, s, _ := readSnap(filepath.Join(dir, "claude_session.json"))
	if len(s.Agents) != 1 || !sessiontab.AgentRunning(s.Agents[0], time.Unix(goldenClock, 0)) {
		t.Errorf("claude_session's subagent doesn't run at the golden clock: %+v", s.Agents)
	}

	if _, s, _ := readSnap(filepath.Join(dir, "changes_repo.json")); s.Changes == nil || len(s.Changes.Scopes) != 3 {
		t.Errorf("changes_repo's changes don't decode: %+v", s.Changes)
	}

	names := map[string]string{}
	for _, window := range []string{"window:1", "tab-2.a_b", "w/../x", "tab 1", "é"} {
		names[window] = snap.FileName(window)
	}
	data, err := json.MarshalIndent(names, "", "  ")
	uiMust(t, err)
	snapFixture(t, filepath.Join(folder, "names.json"), append(data, '\n'))
}

func snapFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if *update {
		uiMust(t, os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, want) {
		t.Errorf("%s differs (run with -update): %v\ngot  %s\nwant %s", path, err, data, want)
	}
}

// readSample reads a whole transcript as the follower does, with the session's
// folder as its root.
func readSample(t *testing.T, path, parser, root string) *transcript.State {
	t.Helper()
	r := transcript.NewReader(path, parser)
	r.State.Root = root
	for {
		left, err := r.Read()
		uiMust(t, err)
		if left == 0 {
			return r.State
		}
	}
}

// buildSnapshot is follower.snapshot() for a transcript read at now, with every
// time moved so that now is the golden clock.
func buildSnapshot(state *transcript.State, lanes []*transcript.Agent, planRoot string, now int64) sessiontab.Snapshot {
	var s sessiontab.Snapshot
	s.Fill(nil, state)
	slices.SortStableFunc(lanes, func(a, b *transcript.Agent) int { return cmp.Compare(a.Start, b.Start) })
	var running []*transcript.Agent
	for _, a := range lanes {
		if sessiontab.AgentRunning(a, time.Unix(now, 0)) {
			running = append(running, a)
		}
	}
	s.Plan = state.PlanView(planRoot, running, true, now)
	s.Agents = lanes

	shift := func(at *int64) {
		if *at != 0 {
			*at += goldenClock - now
		}
	}
	shift(&s.Turn.At)
	s.Log = slices.Clone(s.Log)
	for i := range s.Log {
		shift(&s.Log[i].At)
	}
	for _, a := range s.Agents {
		shift(&a.Start)
		shift(&a.Last)
	}
	s.Settings = config.Items(config.Defaults())
	return s
}

// shownMember is the selected member of a built snapshot.
func shownMember(s sessiontab.Snapshot, block, state, name string) sessiontab.Member {
	return sessiontab.Member{
		Block: block, Agent: s.Agent, Model: s.Model, State: state, Title: s.Title,
		Used: sessiontab.ContextUsed(s.Context, s.Window), Name: name,
	}
}

func claudeSession(t *testing.T) sessiontab.Snapshot {
	folder := samples + "claude/"
	state := readSample(t, folder+"session.jsonl", "claude", "/src/app")
	sub := transcript.NewAgent("a77", "claude")
	meta, err := os.ReadFile(folder + "session/subagents/agent-a77.meta.json")
	uiMust(t, err)
	uiMust(t, json.Unmarshal(meta, &struct {
		Type        *string `json:"agentType"`
		Description *string `json:"description"`
	}{&sub.Type, &sub.Description}))
	_, err = transcript.NewAgentReader(folder+"session/subagents/agent-a77.jsonl", sub).Read(&state.Gate)
	uiMust(t, err)

	s := buildSnapshot(state, []*transcript.Agent{sub}, folder, epochOf(t, "2026-12-02T10:00:20Z")+sampleAge)
	s.Agent, s.Tab, s.Repo = agent.Claude, "app", "/src/app"
	s.Members = []sessiontab.Member{
		shownMember(s, "block:1", rex.PaneWorking, "claude-1"),
		{Block: "block:2", Agent: agent.Codex, Model: "GPT 5.5", State: rex.PaneIdle, Title: "Review the parser", Name: "codex-1"},
	}
	s.Selected = "block:1"
	return s
}

func codexLimits(t *testing.T) sessiontab.Snapshot {
	state := readSample(t, samples+"codex/rollout.jsonl", "codex", "/src/app")
	s := buildSnapshot(state, nil, samples+"codex", epochOf(t, "2026-11-18T04:19:39Z")+sampleAge)
	s.Agent, s.Tab, s.Repo = agent.Codex, "app", "/src/app"
	s.Limits = slices.Clone(s.Limits)
	resets := []int64{goldenClock + 2*3600 + 10*60, goldenClock + 3*86400 + 3*3600}
	for i := range s.Limits {
		s.Limits[i].ResetsAt = resets[i]
	}
	s.Members = []sessiontab.Member{shownMember(s, "block:2", rex.PaneIdle, "codex-1")}
	s.Selected = "block:2"
	return s
}

// openItems has questions, a plan to approve and tasks, and no turn, since no
// prompt started one.
func openItems(t *testing.T) sessiontab.Snapshot {
	use := func(at, id, name, input string) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-20T08:00:%sZ","cwd":"/src/app","message":{"role":"assistant","model":"claude-opus-4-7","content":[{"type":"tool_use","id":"%s","name":"%s","input":%s}]}}`+"\n", at, id, name, input)
	}
	created := func(at, id, task string) string {
		return fmt.Sprintf(`{"type":"user","timestamp":"2026-12-20T08:00:%sZ","cwd":"/src/app","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"%s","content":"ok"}]},"toolUseResult":{"task":{"id":"%s"}}}`+"\n", at, id, task)
	}
	text := `{"type":"ai-title","aiTitle":"Plan the import"}` + "\n" +
		use("01", "c1", "TaskCreate", `{"subject":"Read the old importer"}`) + created("02", "c1", "1") +
		use("03", "c2", "TaskCreate", `{"subject":"Write the new parser"}`) + created("04", "c2", "2") +
		use("05", "u1", "TaskUpdate", `{"taskId":"1","status":"in_progress"}`) +
		use("06", "q1", "AskUserQuestion", `{"questions":[{"question":"Keep the CSV format?"},{"question":"Import the archived rows too?"}]}`) +
		use("07", "p1", "ExitPlanMode", `{"plan":"# Import the rows\n\n1. Parse"}`)
	path := filepath.Join(t.TempDir(), "open.jsonl")
	uiMust(t, os.WriteFile(path, []byte(text), 0o600))
	state := readSample(t, path, "claude", "/src/app")
	s := buildSnapshot(state, nil, "", epochOf(t, "2026-12-20T08:00:07Z")+sampleAge)
	s.Agent, s.Tab, s.Branch, s.Repo = agent.Claude, "app", "main", "/src/app"
	s.Members = []sessiontab.Member{shownMember(s, "block:1", rex.PaneBlocked, "claude-1")}
	s.Selected = "block:1"
	return s
}

// errorReading is a member whose transcript is still being read for the first
// time, with an error of its files.
func errorReading() sessiontab.Snapshot {
	percent := 40
	s := sessiontab.Snapshot{
		Tab: "app", Agent: agent.Claude, Selected: "block:1", Repo: "/src/app",
		Error: "can't read the subagents: permission denied", Reading: &percent,
		Settings: config.Items(config.Defaults()),
	}
	s.Fill(&agent.Session{Title: "Long session"}, nil)
	s.Branch = "main"
	s.Members = []sessiontab.Member{shownMember(s, "block:1", rex.PaneWorking, "claude-1")}
	return s
}

// bigSession has the most log entries, checks and subagents a snapshot keeps,
// for the timing check.
func bigSession() sessiontab.Snapshot {
	ms := int64(600_000)
	s := sessiontab.Snapshot{
		Tab: "big", Agent: agent.Claude, Selected: "block:1", Title: "A long run", Model: "Opus 4.7",
		Branch: "main", Repo: "/src/big", Requests: 120, WorkedMS: 3_600_000, Context: 400_000, Window: 1_000_000,
		Turn:     sessiontab.Turn{At: goldenClock - 600, MS: &ms, Agents: 50, Edits: 80, Errors: 3},
		Gate:     transcript.Gate{Total: 400, Verdicts: map[string]int{}, Families: map[string]int{}},
		Settings: config.Items(config.Defaults()),
	}
	verdicts := []string{"allowed", "allowed", "allowed", "classifier", "you", "denied"}
	families := []string{"file", "shell", "other"}
	for i := range 400 {
		c := transcript.Check{
			Verdict: verdicts[i%len(verdicts)], Family: families[i%len(families)],
			Tool: "Read", Target: fmt.Sprintf("/src/big/file%d.go", i), Sub: i%4 == 0,
		}
		s.Gate.Checks = append(s.Gate.Checks, c)
		s.Gate.Verdicts[c.Verdict]++
		s.Gate.Families[c.Family]++
	}
	kinds := []string{"", "cmd", "explore", "error", "web"}
	for i := range 300 {
		s.Log = append(s.Log, transcript.LogEntry{
			ID: i + 1, At: goldenClock - 600 + int64(i*2), Who: "main",
			Text: fmt.Sprintf("Step %d of the long run", i+1), Kind: kinds[i%len(kinds)],
		})
	}
	for i := range 50 {
		start := goldenClock - 3000 + int64(i*55)
		s.Agents = append(s.Agents, &transcript.Agent{
			ID: fmt.Sprintf("a%02d", i), Type: "general-purpose", Description: fmt.Sprintf("Task %d: part %d", i+1, i+1),
			Steps: i + 1, Start: start, Last: start + 30, Finished: i < 45,
			Tools: []string{"Read a.go", "Edit b.go", "Bash go test"},
		})
	}
	s.Members = []sessiontab.Member{shownMember(s, "block:1", rex.PaneWorking, "claude-1")}
	return s
}

// changesRepo has the Changes tab on, with every kind of scope.
func changesRepo() sessiontab.Snapshot {
	c := config.Defaults()
	c.Plugins = []string{"changes"}
	member := sessiontab.Member{Block: "block:1", Agent: agent.Claude, Model: "Opus 4.7", State: rex.PaneIdle, Title: "Fix the login", Name: "claude-1"}
	return sessiontab.Snapshot{
		Tab: "app", Members: []sessiontab.Member{member}, Selected: "block:1", Agent: agent.Claude,
		Title: member.Title, Model: member.Model, Branch: "feature/login", Repo: "/src/app", Settings: config.Items(c),
		Changes: &changes.Data{Root: "/src/app", Branch: "feature/login", Scopes: []changes.Scope{
			{ID: "turn", Name: "Last Turn", Added: 14, Removed: 3, Files: []changes.File{
				{Path: "internal/auth/login.go", Mark: "M"},
				{Path: "internal/auth/login_test.go", Mark: "A"},
			}},
			{ID: "uncommitted", Name: "Uncommitted", Added: 52, Removed: 19, Files: []changes.File{
				{Path: "internal/auth/login.go", Mark: "M"},
				{Path: "internal/auth/token.go", Mark: "A"},
				{Path: "docs/old.md", Mark: "D"},
				{Path: "docs/guide/login.md", Mark: "R", From: "docs/login.md"},
			}},
			{ID: "branch", Name: "Branch", Versus: "main", Note: "No changes on this branch.", Files: []changes.File{}},
		}},
	}
}

func epochOf(t *testing.T, text string) int64 {
	at, err := time.Parse(time.RFC3339, text)
	uiMust(t, err)
	return at.Unix()
}
