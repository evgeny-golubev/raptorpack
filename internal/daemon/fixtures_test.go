package daemon

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/dashboard"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/resume"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	sessiontab "github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

var update = flag.Bool("update", false, "write the fixtures in testdata again")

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
	later := map[string]sessiontab.Snapshot{"changes_repo": changesRepo(), "chat_talk": chatTalk(t), "hub_runs": hubRuns(t), "pond_members": pondMembers(), "routines": routinesHere(t)}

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
	all["question"] = questionHeld(t)
	all["autopilot"] = questionOnAutopilot(t)
	all["reports"] = reportsHere()
	order = append(order, "question", "autopilot", "reports")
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

	_, s, _ = readSnap(filepath.Join(dir, "chat_talk.json"))
	chatHas := func(what string, ok func(sessiontab.ChatLine) bool) {
		if !slices.ContainsFunc(s.Talk.Chat, ok) {
			t.Errorf("chat_talk has no %s: %+v", what, s.Talk.Chat)
		}
	}
	chatHas("note to all", func(l sessiontab.ChatLine) bool { return !l.Reply && l.To == "" && l.Text != "" })
	chatHas("ask to two agents", func(l sessiontab.ChatLine) bool { return l.Asked == 2 })
	chatHas("pending line", func(l sessiontab.ChatLine) bool { return l.State == "pending" })
	chatHas("held line", func(l sessiontab.ChatLine) bool { return l.State == "held" })
	if len(s.Talk.Held) != 1 || s.Talk.Held[0].Name != "codex-1" || s.Talk.Held[0].Why == "" {
		t.Errorf("chat_talk's held requests are %+v", s.Talk.Held)
	}

	_, s, _ = readSnap(filepath.Join(dir, "hub_runs.json"))
	runs := map[string]sessiontab.Run{}
	for _, r := range s.Runs {
		runs[string(r.Agent)+" "+string(r.Kind)] = r
	}
	for what, ok := range map[string]bool{
		"three runs in AGENTS":  len(slices.DeleteFunc(slices.Clone(s.Runs), func(r sessiontab.Run) bool { return !r.External })) == 3,
		"the running codex":     runs["codex oneshot"].External && runs["codex oneshot"].Running() && runs["codex oneshot"].Output == "stub line 2",
		"the done claude":       runs["claude oneshot"].External && runs["claude oneshot"].Answer,
		"the failed agy":        runs["agy oneshot"].External && runs["agy oneshot"].State == hub.Failed && runs["agy oneshot"].Output != "",
		"the docked codex":      !runs["codex interactive"].External && runs["codex interactive"].Docked && runs["codex interactive"].Open,
		"the blocked pi":        !runs["pi interactive"].External && runs["pi interactive"].Blocked,
		"the partner":           runs["claude partner"].ID != "" && !runs["claude partner"].External,
		"the docked codex last": len(s.Runs) > 0 && s.Runs[len(s.Runs)-1].Kind == hub.Interactive,
	} {
		if !ok {
			t.Errorf("hub_runs has no %s: %+v", what, s.Runs)
		}
	}

	_, s, _ = readSnap(filepath.Join(dir, "pond_members.json"))
	if len(s.Members) != 3 || slices.ContainsFunc(s.Members, func(m sessiontab.Member) bool { return m.Effort == "" }) {
		t.Errorf("pond_members' members are %+v, want 3 with effort", s.Members)
	}
	running, finished := 0, 0
	for _, a := range s.Agents {
		if a.Finished {
			finished++
		} else if sessiontab.AgentRunning(a, time.Unix(goldenClock, 0)) {
			running++
		}
	}
	if len(s.Agents) != 3 || running != 2 || finished != 1 {
		t.Errorf("pond_members has %d subagents, %d running and %d finished, want 3, 2 and 1", len(s.Agents), running, finished)
	}

	_, s, _ = readSnap(filepath.Join(dir, "routines.json"))
	var shown []string
	for _, r := range s.Routines {
		shown = append(shown, fmt.Sprintf("%s: %v, %s, %s, %s", r.Name, r.On, r.Next, r.State, r.AddedBy))
	}
	if want := []string{
		"API docs: true, by hand, running, ", "Changelog: true, today 17:00, skipped, ", "Dependencies: false, , new, claude-1",
		"Flaky tests: true, Mon 28 Dec 06:00, failed, ", "Nightly review: true, tomorrow 07:00, done, ", "Release check: true, tomorrow 08:15, blocked, codex-1",
		"Triage: true, tomorrow 09:00, missed, ",
	}; !slices.Equal(shown, want) {
		t.Errorf("routines has %q, want %q", shown, want)
	}

	_, s, _ = readSnap(filepath.Join(dir, "question.json"))
	if s.Ask == nil || s.Ask.Text != "Keep the CSV format?" || s.Ask.Count != 2 || len(s.Questions) != 1 {
		t.Errorf("question has the ask %+v and the questions %q", s.Ask, s.Questions)
	}

	_, s, _ = readSnap(filepath.Join(dir, "autopilot.json"))
	if !s.Autopilot || len(s.Members) != 2 || !s.Members[0].Autopilot || s.Members[1].Autopilot ||
		s.Ask == nil || s.Ask.Ends != goldenClock+8 || s.Ask.Answer != "Yes; Skip them" {
		t.Errorf("autopilot has the ask %+v and the members %+v", s.Ask, s.Members)
	}

	_, s, _ = readSnap(filepath.Join(dir, "reports.json"))
	said := func(stage, result transcript.Report, none bool) string {
		return fmt.Sprintf("%s,%s,%t", stage.Kind, result.Kind, none)
	}
	shown = nil
	for _, m := range s.Members {
		shown = append(shown, said(m.Stage, m.Result, false))
	}
	for _, r := range s.Runs {
		shown = append(shown, said(r.Stage, r.Result, r.NoResult))
	}
	for _, r := range s.Routines {
		shown = append(shown, said(r.Stage, r.Result, r.NoResult))
	}
	if want := []string{
		",,false", "implementing,,false", ",good,false", ",bad,false",
		",,true", ",neutral,false", ",bad,false", ",good,false", "implementing,,false",
		"planning,,false", ",bad,false", ",good,false", ",good,false", ",,true", ",neutral,false",
	}; !slices.Equal(shown, want) {
		t.Errorf("reports has %q, want %q", shown, want)
	}

	board := dashboardFixture(t)
	data, err := json.Marshal(board)
	uiMust(t, err)
	// With a writer of its own, so that its seq stays when the others get one more.
	dir = t.TempDir()
	w, err = snap.New(dir, func() time.Time { return clock })
	uiMust(t, err, w.Write(dashboardName, dashboardKind, data))
	got, err := os.ReadFile(filepath.Join(dir, dashboardName+".json"))
	uiMust(t, err)
	snapFixture(t, filepath.Join(folder, dashboardName+".json"), got)
	checkDashboardFixture(t, dir)

	for name, s := range map[string]dashboard.Snapshot{
		"question": dashboardAsking(board), "autopilot": dashboardOnAutopilot(board), "reports": dashboardReporting(board),
	} {
		data, err = json.Marshal(s)
		uiMust(t, err)
		dir = t.TempDir()
		w, err = snap.New(dir, func() time.Time { return clock })
		uiMust(t, err, w.Write(dashboardName, dashboardKind, data))
		got, err = os.ReadFile(filepath.Join(dir, dashboardName+".json"))
		uiMust(t, err)
		snapFixture(t, filepath.Join(folder, dashboardName+"_"+name+".json"), got)
	}

	names := map[string]string{}
	for _, window := range []string{"window:1", "tab-2.a_b", "w/../x", "tab 1", "é"} {
		names[window] = snap.FileName(window)
	}
	data, err = json.MarshalIndent(names, "", "  ")
	uiMust(t, err)
	snapFixture(t, filepath.Join(folder, "names.json"), append(data, '\n'))

	file := filepath.Join(t.TempDir(), resume.File)
	uiMust(t, resume.Write(file, resumeRecord(t)))
	got, err = os.ReadFile(file)
	uiMust(t, err)
	snapFixture(t, filepath.Join("..", "..", "testdata", "resume", "record.json"), got)
}

// resumeRecord is the record of a Rex instance that is gone: an agent and a program in
// one session, a shell in another.
func resumeRecord(t *testing.T) resume.Record {
	t.Helper()
	r := &recorder{
		adapters: map[agent.Kind]agent.Adapter{agent.Claude: &resumeAgents{
			program: "claude", flag: "--resume",
			sessions: map[int]agent.Session{11: {ID: "0b7c1f52-claude", Transcript: "/transcripts/0b7c1f52-claude.jsonl", Folder: "/src/app"}},
		}},
		args: func(context.Context, int) (string, error) { return "nvim +12 internal/auth/login.go\n", nil },
		now:  func() time.Time { return time.Unix(goldenClock, 0) },
	}
	panes := r.record(t.Context(), []rexPane{
		{session: "session:1", window: "window:1", block: "block:1", pid: 11, program: "claude", cwd: "/src/app", agent: agent.Identity{Kind: agent.Claude, PID: 11}},
		{session: "session:1", window: "window:1", block: "block:2", label: "editor", pid: 12, program: "nvim", cwd: "/src/app"},
		{session: "session:2", window: "window:2", block: "block:3", pid: 13, program: "-zsh", cwd: "/src/notes"},
	}, "allow_full")

	want := []string{"agent claude --resume 0b7c1f52-claude", "program nvim +12 internal/auth/login.go", "shell "}
	var got []string
	for _, p := range panes {
		got = append(got, string(p.Kind)+" "+p.Command)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the resume record has %q, want %q", got, want)
	}
	return resume.Record{Instance: "instance-old", SavedAt: goldenClock, Panes: panes}
}

func checkDashboardFixture(t *testing.T, dir string) {
	t.Helper()
	e, d, _ := readDashboard(t, dir)
	if e.Kind != dashboardKind || !d.RunsRead || d.StartTab != "window:1" {
		t.Errorf("dashboard: kind %q, runs read %v, start_tab %q", e.Kind, d.RunsRead, d.StartTab)
	}
	if len(d.Settings) != len(config.Items(config.Defaults())) {
		t.Errorf("dashboard has %d settings", len(d.Settings))
	}
	states, sessions, tabs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	hubs, runs, masked := 0, 0, false
	for _, a := range d.Agents {
		states[a.State], sessions[a.SessionID], tabs[a.TabID] = true, true, true
		if a.Hub && a.Task != "" {
			hubs++
		}
		masked = masked || strings.HasPrefix(a.Msg, "Push to https://")
		for _, r := range a.Runs {
			runs++
			if r.At < goldenClock-dashboard.Hour || r.At > goldenClock {
				t.Errorf("dashboard has a run outside the hour: %+v", r)
			}
		}
	}
	for _, state := range []string{rex.PaneBlocked, rex.PaneError, rex.PaneWorking, rex.PaneDone, rex.PaneIdle} {
		if !states[state] {
			t.Errorf("dashboard has no agent that is %s", state)
		}
	}
	if len(sessions) != 2 || len(tabs) != 3 || hubs != 1 || runs != 5 {
		t.Errorf("dashboard has %d sessions, %d tabs, %d Hub runs and %d runs, want 2, 3, 1 and 5", len(sessions), len(tabs), hubs, runs)
	}
	if !masked || bytes.Contains(e.Data, []byte("hunter2")) {
		t.Errorf("dashboard has no masked msg: %s", e.Data)
	}
	routines := map[string]bool{}
	for _, r := range d.Routines {
		routines[r.State] = true
	}
	if len(d.Routines) != 8 || len(routines) != 8 { // one never ran, so it has no state
		t.Errorf("dashboard has %d routines in %d states: %+v", len(d.Routines), len(routines), d.Routines)
	}
	if len(d.Chats) != 1 || len(d.Chats["window:1"].Chat) == 0 {
		t.Errorf("dashboard's chats are %+v, want those of window:1 only", d.Chats)
	}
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
		Block: block, Agent: s.Agent, Model: s.Model, Effort: s.Effort, State: state, Title: s.Title,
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

// questionHeld is openItems while the hook of its AskUserQuestion holds it.
func questionHeld(t *testing.T) sessiontab.Snapshot {
	s := openItems(t)
	texts := []string{"Keep the CSV format?", "Import the archived rows too?"}
	s.SetAsk(sessiontab.NewAsk("0123456789abcdef0123456789abcdef", texts), texts)
	return s
}

// questionOnAutopilot is questionHeld with 8 seconds left on Autopilot's clock, next to
// an agent that can't be on it.
func questionOnAutopilot(t *testing.T) sessiontab.Snapshot {
	s := questionHeld(t)
	s.Ask.SetClock(time.Unix(goldenClock+8, 0), "Yes; Skip them")
	s.Autopilot, s.Members[0].Autopilot = true, true
	s.Members = append(s.Members, sessiontab.Member{Block: "block:2", Agent: agent.Codex, Model: "GPT 5.5", State: rex.PaneIdle, Title: "Review the parser", Name: "codex-1"})
	return s
}

// reportsHere has every report on members, Hub runs and routines.
func reportsHere() sessiontab.Snapshot {
	stage := transcript.Report{Kind: "implementing", Text: "An index replaces reading every note"}
	good := transcript.Report{Kind: "good", Text: "The search takes 20 ms and all tests pass"}
	bad := transcript.Report{Kind: "bad", Text: "2 tests still fail"}
	neutral := transcript.Report{Kind: "neutral", Text: "Nothing to review"}
	run := func(id string, kind agent.Kind, state hub.Status, task string, ago, took int64) sessiontab.Run {
		r := sessiontab.Run{ID: id, External: true, Agent: kind, Kind: hub.Oneshot, State: state, Task: task, Start: goldenClock - ago}
		if state != hub.Running {
			r.End = r.Start + took
		}
		return r
	}
	none := run("claude-none0001", agent.Claude, hub.Done, "Look for slow queries", 900, 60)
	none.NoResult = true
	judged := run("agy-neutral001", agent.Agy, hub.Done, "Review the open pull requests", 700, 45)
	judged.Result = neutral
	failing := run("pi-bad00000001", agent.Pi, hub.Done, "Fix the flaky tests", 500, 200)
	failing.Result = bad
	fixed := run("claude-good0001", agent.Claude, hub.Done, "Make the search faster", 300, 100)
	fixed.Result = good
	working := run("codex-stage0001", agent.Codex, hub.Running, "Make the notes faster", 120, 0)
	working.Stage = stage
	claude := sessiontab.Member{Block: "block:1", Agent: agent.Claude, Model: "Opus 4.7", State: rex.PaneWorking, Title: "Speed up the notes", Name: "claude-1"}
	return sessiontab.Snapshot{
		Tab: "notes", Selected: "block:1", Agent: agent.Claude, Title: claude.Title, Model: claude.Model,
		Branch: "main", Repo: "/tmp/notes", Settings: config.Items(config.Defaults()),
		Members: []sessiontab.Member{
			claude,
			{Block: "block:2", Agent: agent.Codex, State: rex.PaneWorking, Title: "Make the notes faster", Name: "codex-1", Hub: true, Stage: stage},
			{Block: "block:3", Agent: agent.Pi, Model: "GPT 5.5", State: rex.PaneIdle, Title: "Make the search faster", Name: "pi-1", Hub: true, Result: good},
			{Block: "block:4", Agent: agent.Claude, State: rex.PaneDone, Title: "Fix the flaky tests", Name: "claude-2", Hub: true, Result: bad},
		},
		Runs: []sessiontab.Run{none, judged, failing, fixed, working},
		Routines: []sessiontab.Routine{
			{Name: "API docs", On: true, Next: "by hand", State: "running", Stage: transcript.Report{Kind: "planning", Text: "Reading the routes"}},
			{Name: "Flaky tests", On: true, Next: "Mon 28 Dec 06:00", State: "done", Result: bad},
			{Name: "Nightly review", On: true, Next: "tomorrow 07:00", State: "done", Result: good},
			{Name: "Release check", On: true, Next: "tomorrow 08:15", State: "failed", Error: "it reached its time limit", Result: good},
			{Name: "Spelling", On: true, Next: "tomorrow 09:00", State: "done", NoResult: true},
			{Name: "Triage", On: true, Next: "by hand", State: "done", Result: neutral},
		},
	}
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

// chatTalk has a tab's conversation from a real store, built as inTab builds it: a note,
// an ask to both agents with one answer, an answered ask, a pending one and a held one.
func chatTalk(t *testing.T) sessiontab.Snapshot {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "raptorpack.db"))
	uiMust(t, err)
	t.Cleanup(func() { _ = db.Close() })
	all := threads.New(db)
	at := func(ago int64) time.Time { return time.Unix(goldenClock-ago, 0) }
	uiMust(t, all.Sync(ctx, threads.Seen{Connected: true, Instance: "i", Tabs: []threads.SeenTab{{
		ID: "t", Label: "demo", Panes: []threads.SeenPane{
			{ID: "block:1", Agent: "claude", PID: 1, Started: 1}, {ID: "block:2", Agent: "codex", PID: 2, Started: 1},
		},
	}}}, at(900)))
	tab, err := all.TabOf(ctx, "t")
	uiMust(t, err)
	by := func(block string) threads.Caller {
		m, err := all.MemberIn(ctx, block)
		uiMust(t, err)
		return threads.Caller{Author: threads.Agent, Member: m.ID, Tab: m.Tab}
	}
	user, claude1, codex1 := threads.Caller{Author: threads.User, Tab: tab.ID}, by("block:1"), by("block:2")
	ask := func(who threads.Caller, agents []string, text string, ago int64) threads.Post {
		post, err := all.Ask(ctx, who, 0, agents, text, at(ago))
		uiMust(t, err)
		return post
	}

	_, err = all.Say(ctx, user, 0, "Starting the login fix, keep main green", at(840))
	uiMust(t, err)
	both := ask(user, []string{"claude-1", "codex-1"}, "Who takes the token refresh?", 780)
	_, err = all.MarkDelivered(ctx, both.Requests[0].ID, at(770))
	uiMust(t, err)
	_, err = all.Answer(ctx, codex1, both.Requests[1].ID, "I will take it after the tests", at(720))
	uiMust(t, err)
	tests := ask(claude1, []string{"codex-1"}, "Does the login test pass now?", 600)
	_, err = all.Answer(ctx, codex1, tests.Requests[0].ID, "Yes, all green on my side", at(540))
	uiMust(t, err)
	ask(codex1, []string{"claude-1"}, "Can I rename the token package?", 300)
	push := ask(claude1, []string{"codex-1"}, "Please push the fix to main", 180)
	_, err = all.Hold(ctx, codex1, push.Requests[0].ID, "Pushing to main needs the user's OK", at(120))
	uiMust(t, err)

	var talk sessiontab.Talk
	latest, err := all.Latest(ctx, user, 0, talkThreads)
	uiMust(t, err)
	talk.SetChat(latest)
	open, err := all.OpenRequests(ctx, tab.ID)
	uiMust(t, err)
	asked := map[int64]int{}
	for _, r := range open {
		asked[r.Member]++
		if r.State != threads.Held {
			continue
		}
		about, err := all.ReadRequest(ctx, user, r.ID)
		uiMust(t, err)
		talk.Held = append(talk.Held, sessiontab.NewHeld(r, about.Posts))
	}

	claude := sessiontab.Member{Block: "block:1", Agent: agent.Claude, Model: "Opus 4.7", State: rex.PaneWorking, Title: "Fix the login", Name: "claude-1", Asked: asked[claude1.Member]}
	codex := sessiontab.Member{Block: "block:2", Agent: agent.Codex, State: rex.PaneIdle, Title: "Write the tests", Name: "codex-1", Asked: asked[codex1.Member]}
	return sessiontab.Snapshot{
		Tab: "demo", Members: []sessiontab.Member{claude, codex}, Selected: "block:2", Agent: agent.Codex,
		Title: codex.Title, Branch: "main", Repo: "/tmp/demo", Settings: config.Items(config.Defaults()), Talk: talk,
	}
}

// hubRuns has the Hub runs that claude-1 opened, from a real store and Hub folder, read
// as runsOf reads them and shown as the follower shows them, with the member panes of
// the runs that run in one.
func hubRuns(t *testing.T) sessiontab.Snapshot {
	ctx := t.Context()
	m := followModel()
	m.shown.Rex = wire.RexStatus{Connected: true, InstanceID: "i"}
	conversation := newTalk(ctx, filepath.Join(t.TempDir(), "raptorpack.db"), m, nil, "")
	uiMust(t, conversation.broken)
	t.Cleanup(conversation.close)
	folder := t.TempDir()
	conversation.answerFile = func(run string) string { return filepath.Join(folder, run+".md") }
	all, runs := conversation.threads, hub.NewRuns(conversation.store, folder)
	at := func(ago int64) int64 { return goldenClock - ago }

	panes := []threads.SeenPane{{ID: "block:1", Agent: "claude", PID: 1, Started: 1}, {ID: "block:2", Agent: "codex", PID: 2, Started: 1}}
	sync := func() {
		uiMust(t, all.Sync(ctx, threads.Seen{Connected: true, Instance: "i", Tabs: []threads.SeenTab{{ID: "t", Label: "demo", Panes: panes}}},
			time.Unix(at(1200), 0)))
	}
	sync()
	tab, err := all.TabOf(ctx, "t")
	uiMust(t, err)
	opener, err := all.MemberIn(ctx, "block:1")
	uiMust(t, err)
	add := func(id string, kind agent.Kind, mode hub.Mode, task, block string, ago int64) {
		run := hub.Run{
			ID: id, Tab: tab.ID, Opener: opener.ID, OpenerBlock: "block:1", Agent: kind, Mode: mode, Task: task,
			Folder: "/tmp/demo", Instance: "i", RexSeen: at(0), Started: at(ago),
		}
		if mode != hub.Oneshot {
			role := threads.Hub
			if mode == hub.Partner {
				role = threads.Partner
			}
			member, err := all.AddHub(ctx, tab.ID, string(kind), role, "/tmp/demo")
			uiMust(t, err, all.SetPane(ctx, member.ID, block))
			run.Member = member.ID
			panes = append(panes, threads.SeenPane{ID: block, Hub: true, Agent: string(kind), PID: len(panes) + 1, Started: 1})
		}
		uiMust(t, runs.Add(ctx, run))
		if block != "" {
			uiMust(t, runs.SetPane(ctx, id, block))
		}
	}
	save := func(name, text string) { uiMust(t, os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600)) }
	end := func(id string, status hub.Status, ago int64, code int) {
		_, err := runs.End(ctx, id, hub.End{Status: status, At: at(ago), Code: &code})
		uiMust(t, err)
	}

	add("claude-partner01", agent.Claude, hub.Partner, "Pair on the token refresh", "block:5", 1100)
	add("agy-failed0001", agent.Agy, hub.Oneshot, "Summarize the open issues", "", 900)
	save("agy-failed0001.err", "agy: starting\nagy: the quota is used up\n")
	end("agy-failed0001", hub.Failed, 870, 1)
	add("claude-done0001", agent.Claude, hub.Oneshot, "Review the login change", "", 600)
	save("claude-done0001.md", "The change looks right.\nOne nit: rename tok to token.\n")
	end("claude-done0001", hub.Done, 540, 0)
	add("pi-blocked0001", agent.Pi, hub.Interactive, "Draft the release notes", "block:4", 400)
	add("codex-running01", agent.Codex, hub.Oneshot, "Run the whole test suite", "", 120)
	save("codex-running01.md", "stub line 1\nstub line 2\n")
	add("codex-docked001", agent.Codex, hub.Interactive, "Fix the flaky token test", "block:3", 60)
	sync()

	found, err := conversation.runsOf(ctx, tab.ID, []string{"block:1", "block:2", "block:3", "block:4", "block:5"})
	uiMust(t, err)
	members := map[string]*member{
		"block:3": {pane: wire.AgentPane{BlockID: "block:3", Agent: "codex", State: rex.PaneWorking}},
		"block:4": {pane: wire.AgentPane{BlockID: "block:4", Agent: "pi", State: rex.PaneBlocked}},
		"block:5": {pane: wire.AgentPane{BlockID: "block:5", Agent: "claude", State: rex.PaneIdle}},
	}
	places := map[string]runPlace{"block:3": {docked: true}, "block:4": {minimized: true}, "block:5": {minimized: true}}
	var shown []sessiontab.Run
	for _, r := range found {
		place, open := places[r.Block]
		if run, ok := shownRun(r, "block:1", members[r.Block], place, open); ok {
			shown = append(shown, run)
		}
	}

	claude := sessiontab.Member{Block: "block:1", Agent: agent.Claude, Model: "Opus 4.7", State: rex.PaneWorking, Title: "Fix the login", Name: "claude-1"}
	codex := sessiontab.Member{Block: "block:2", Agent: agent.Codex, State: rex.PaneIdle, Title: "Write the tests", Name: "codex-1"}
	list := []sessiontab.Member{claude, codex}
	for _, block := range []string{"block:3", "block:4", "block:5"} {
		in, err := all.MemberIn(ctx, block)
		uiMust(t, err)
		shown := members[block].snapshot()
		shown.Name, shown.Hub = in.Name, true
		list = append(list, shown)
	}
	return sessiontab.Snapshot{
		Tab: "demo", Members: list, Selected: "block:1", Agent: agent.Claude, Title: claude.Title, Model: claude.Model,
		Branch: "main", Repo: "/tmp/demo", Settings: config.Items(config.Defaults()), Runs: shown,
	}
}

// pondMembers has three members with effort, and subagents of the shown one.
func pondMembers() sessiontab.Snapshot {
	claude := sessiontab.Member{Block: "block:1", Agent: agent.Claude, Model: "Opus 4.7", Effort: "high", State: rex.PaneWorking, Title: "Fix the login", Name: "claude-1"}
	codex := sessiontab.Member{Block: "block:2", Agent: agent.Codex, Model: "GPT 5.5", Effort: "medium", State: rex.PaneIdle, Title: "Write the tests", Name: "codex-1"}
	pi := sessiontab.Member{Block: "block:3", Agent: agent.Pi, Model: "GPT 5.5", Effort: "low", State: rex.PaneBlocked, Title: "Draft the release notes", Name: "pi-1"}
	return sessiontab.Snapshot{
		Tab: "demo", Members: []sessiontab.Member{claude, codex, pi}, Selected: "block:1", Agent: agent.Claude,
		Title: claude.Title, Model: claude.Model, Effort: claude.Effort, Branch: "main", Repo: "/tmp/demo",
		Turn: sessiontab.Turn{At: goldenClock - 300, Agents: 3},
		Agents: []*transcript.Agent{
			{ID: "a1", Type: "Explore", Description: "Find the login code", Steps: 6, Start: goldenClock - 280, Last: goldenClock - 200, Finished: true},
			{ID: "a2", Type: "general-purpose", Description: "Fix the token refresh", Steps: 9, Start: goldenClock - 180, Last: goldenClock - 5, Tools: []string{"Edit token.go"}},
			{ID: "a3", Type: "general-purpose", Description: "Run the login tests", Steps: 3, Start: goldenClock - 60, Last: goldenClock - 10, Tools: []string{"Bash go test"}},
		},
		Settings: config.Items(config.Defaults()),
	}
}

// routinesHere has routines of the agents' repository in every state.
func routinesHere(t *testing.T) sessiontab.Snapshot {
	m := followModel()
	m.shown.Agents = []wire.AgentPane{{BlockID: "block:2", Agent: "codex", State: rex.PaneBlocked}}
	conversation := newTalk(t.Context(), filepath.Join(t.TempDir(), "raptorpack.db"), m, nil, "")
	uiMust(t, conversation.broken)
	t.Cleanup(conversation.close)
	conversation.now = func() time.Time { return time.Unix(goldenClock, 0).UTC() }

	claude := sessiontab.Member{Block: "block:1", Agent: agent.Claude, Model: "Opus 4.7", State: rex.PaneWorking, Title: "Fix the login", Name: "claude-1"}
	codex := sessiontab.Member{Block: "block:2", Agent: agent.Codex, State: rex.PaneBlocked, Title: "Check the release", Name: "codex-1"}
	return sessiontab.Snapshot{
		Tab: "api", Members: []sessiontab.Member{claude, codex}, Selected: "block:1", Agent: agent.Claude, Title: claude.Title, Model: claude.Model,
		Branch: "main", Repo: "/src/api", Settings: config.Items(config.Defaults()),
		Routines: savedRoutines(t, conversation, "block:2").inside([]string{"/src/api"}),
	}
}

// savedRoutines saves routines in every state for /src/api, and one for /src/docs. The run
// of one goes on in the pane block.
func savedRoutines(t *testing.T, conversation *talk, block string) *routineView {
	t.Helper()
	ctx, now := t.Context(), conversation.now()
	v := newRoutineView(conversation, func() {})
	folder := t.TempDir()
	add := func(name, folderShown, prompt, schedule, by string, on bool) int64 {
		uiMust(t, v.all.Add(ctx, routine.Routine{
			Name: name, Prompt: prompt, Folder: folder, Session: "work", Agent: agent.Codex, Schedule: schedule, Enabled: on, AddedBy: by,
		}, now), conversation.store.Tx(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE routines SET folder = ? WHERE name = ?`, folderShown, name)
			return err
		}))
		r, err := v.all.Get(ctx, name)
		uiMust(t, err)
		return r.ID
	}
	starts := func(id int64, ago time.Duration) routine.Run {
		start, err := v.all.Start(ctx, id, now.Add(-ago))
		uiMust(t, err)
		return start.Run
	}
	ends := func(run routine.Run, state routine.State, why, answer string, ago time.Duration) {
		run.State, run.Error, run.Answer = state, why, answer
		uiMust(t, v.all.End(ctx, run, now.Add(-ago)))
	}
	const day = 24 * time.Hour

	review := add("Nightly review", "/src/api", "Review the commits of the last day.\nName the risky ones first.", "0 7 * * *", "", true)
	ends(starts(review, 2*day+150*time.Minute), routine.Failed, "it reached its time limit", "", 2*day+140*time.Minute)
	ends(starts(review, day+150*time.Minute), routine.Done, "", "Nothing risky. 3 commits, all with tests.", day+145*time.Minute)
	ends(starts(review, 150*time.Minute), routine.Done, "", "2 commits.\n\nThe new token refresh has no test for a clock that is behind.", 144*time.Minute)
	flaky := add("Flaky tests", "/src/api/internal", "Run the tests 20 times and list those that fail sometimes", "0 6 * * 1", "", true)
	ends(starts(flaky, 2*day+210*time.Minute), routine.Failed, "codex: can't sign in to https://bot:hunter2@git.example/api", "", 2*day+209*time.Minute)
	starts(add("API docs", "/src/api", "Bring the API docs up to date", "", "", true), 4*time.Minute)
	check := starts(add("Release check", "/src/api", "Check that main can be released", "15 8 * * *", "codex-1", true), 75*time.Minute)
	check.Block = block
	uiMust(t, v.all.Place(ctx, check, "window:1"))
	add("Dependencies", "/src/api", "Update the dependencies, one commit for each", "0 10 * * 1-5", "claude-1", false)
	add("Triage", "/src/api", "Label the new issues", "0 9 * * *", "", true)
	add("Changelog", "/src/api", "Add the merged changes to the changelog", "0 17 * * *", "", true)
	add("Spelling", "/src/docs", "Fix spelling mistakes in the guides", "2026-12-24 09:00", "", true)
	uiMust(t, conversation.store.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE routines SET missed_at = ?, missed_count = 2 WHERE name = 'Triage'`, now.Add(-day-30*time.Minute).Unix())
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE routine_runs SET by_hand = 0
			WHERE routine_id <> (SELECT id FROM routines WHERE name = 'API docs')`)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO routine_runs (routine_id, started_at, ended_at, state)
			SELECT id, ?1, ?1, 'skipped' FROM routines WHERE name = 'Changelog'`, now.Add(-990*time.Minute).Unix())
		return err
	}), v.look(ctx))
	return v
}

// dashboardFixture is the Dashboard's reading at the golden clock: two sessions with
// three tabs, of which the conversation knows the first.
func dashboardFixture(t *testing.T) dashboard.Snapshot {
	isolate(t)
	var shown dashboard.Snapshot
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(time.Unix(goldenClock, 0)))
		ctx := testContext(t)
		pane := func(kind agent.Kind, pid int, tab, label string) wire.AgentPane {
			p := dashPane(kind, fmt.Sprintf("block:%d", pid), pid, tab)
			p.SessionID, p.Tab, p.Folder = "session:1", label, "/src/"+label
			return p
		}
		login, review, notes := pane(agent.Claude, 1, "window:1", "api"), pane(agent.Codex, 2, "window:1", "api"), pane(agent.Claude, 3, "window:1", "api")
		review.Label = "Hub: codex · Review the login change"
		guide, links := pane(agent.Claude, 4, "window:2", "docs"), pane(agent.Pi, 5, "window:2", "docs")
		push, theme := pane(agent.Codex, 6, "window:3", "site"), pane(agent.Claude, 7, "window:3", "site")
		push.SessionID, push.Session, push.State = "session:2", "home", rex.PaneBlocked
		theme.SessionID, theme.Session = "session:2", "home"
		d := newDashTrial(t, login, review, notes, guide, links, push, theme)

		status := func(p wire.AgentPane, state, kind, msg string, ago time.Duration) {
			d.status(p.BlockID, fmt.Sprintf(`{"state":%q,"kind":%q,"msg":%q,"updated_at":%q}`, state, kind, msg, dashStamp(ago)))
		}
		status(login, rex.PaneWorking, "", "Running the login tests", time.Minute)
		status(review, rex.PaneWorking, "", "", 3*time.Minute)
		status(notes, rex.PaneIdle, "", "", 3*time.Hour)
		status(guide, rex.PaneDone, "", "The guide is ready", 12*time.Minute)
		status(links, rex.PaneError, "", "The link check failed", 8*time.Minute)
		status(push, rex.PaneBlocked, "permission", "Push to https://bot:hunter2@git.example/site?", 2*time.Minute)
		status(theme, rex.PaneIdle, "", "", 40*time.Minute)

		turnEnd := func(ms int, ago time.Duration) string {
			return fmt.Sprintf(`{"type":"system","subtype":"turn_duration","durationMs":%d,"timestamp":%q}`, ms, dashStamp(ago))
		}
		used := func(percent float64) *float64 { return &percent }
		sessions := map[int]agent.Session{
			1: {
				Title: "Fix the login", Model: "claude-opus-4-7", Effort: "high", Used: used(42.5),
				Transcript: d.write("login.jsonl",
					claudePrompt("Find why the login fails", 2*time.Hour), turnEnd(600_000, 110*time.Minute),
					claudePrompt("Add a test for the expired token", 50*time.Minute), turnEnd(720_000, 38*time.Minute),
					claudePrompt("Now fix it and run all the tests", 4*time.Minute)),
			},
			3: {
				Title: "Release notes", Model: "claude-opus-4-7", Used: used(12),
				Transcript: d.write("notes.jsonl", claudePrompt("Draft the release notes", 3*time.Hour+time.Minute), turnEnd(60_000, 3*time.Hour)),
			},
			4: {
				Title: "Write a guide for people who come from the old version and want to keep their settings", Model: "claude-opus-4-7", Used: used(91),
				Transcript: d.write("guide.jsonl", claudePrompt("Write the upgrade guide", 30*time.Minute), turnEnd(1_080_000, 12*time.Minute)),
			},
			6: {
				Title: "Publish the site", Model: "gpt-5.5", Effort: "medium",
				Transcript: d.write("push.jsonl",
					fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"task_started"}}`, dashStamp(6*time.Minute)),
					fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Build the site and push it"}]}}}`, dashStamp(6*time.Minute)),
					codexTokens(50_000, 200_000)),
			},
			7: {
				Title: "Dark theme", Model: "claude-opus-4-7", Used: used(27),
				Transcript: d.write("theme.jsonl", claudePrompt("Try a dark theme", 45*time.Minute), turnEnd(300_000, 40*time.Minute)),
			},
		}
		d.adapter.set(func() { d.adapter.sessions = sessions })

		all := d.talk.threads
		sync := func(panes ...threads.SeenPane) {
			uiMust(t, all.Sync(ctx, threads.Seen{Connected: true, Instance: "i1", Tabs: []threads.SeenTab{{
				ID: "window:1", Label: "api", SessionID: "session:1", Session: "work", Panes: panes,
			}}}, time.Now()))
		}
		panes := []threads.SeenPane{{ID: "block:1", Agent: "claude", PID: 1, Started: 1}, {ID: "block:3", Agent: "claude", PID: 3, Started: 1}}
		sync(panes...)
		tab, err := all.TabOf(ctx, "window:1")
		uiMust(t, err)
		member, err := all.AddHub(ctx, tab.ID, "codex", threads.Hub, "/src/api")
		uiMust(t, err, all.SetPane(ctx, member.ID, "block:2"))
		sync(append(panes, threads.SeenPane{ID: "block:2", Hub: true, Agent: "codex", PID: 2, Started: 1})...)
		runs := hub.NewRuns(d.talk.store, d.folder)
		uiMust(t, runs.Add(ctx, hub.Run{
			ID: "codex-review001", Tab: tab.ID, Member: member.ID, Agent: agent.Codex, Mode: hub.Interactive,
			Task: "Review the login change", Folder: "/src/api", Instance: "i1", Started: goldenClock - 180,
		}), runs.SetPane(ctx, "codex-review001", "block:2"))

		user := threads.Caller{Author: threads.User, Tab: tab.ID}
		notesAgent, err := all.MemberIn(ctx, "block:3")
		uiMust(t, err)
		ago := func(d time.Duration) time.Time { return time.Now().Add(-d) }
		_, err = all.Say(ctx, user, 0, "Keep main green today", ago(20*time.Minute))
		uiMust(t, err)
		asked, err := all.Ask(ctx, user, 0, []string{"claude-2"}, "Are the release notes ready?", ago(15*time.Minute))
		uiMust(t, err)
		_, err = all.Answer(ctx, threads.Caller{Author: threads.Agent, Member: notesAgent.ID, Tab: tab.ID}, asked.Requests[0].ID,
			"Yes, only the login fix is missing", ago(14*time.Minute))
		uiMust(t, err)
		_, err = all.Ask(ctx, user, 0, []string{"claude-1"}, "When will the login fix land?", ago(5*time.Minute))
		uiMust(t, err)

		d.talk.now = func() time.Time { return time.Now().UTC() }
		d.routines = savedRoutines(t, d.talk, "block:6")
		d.collect(ctx, "window:1")
		shown = d.last()
	})
	return shown
}

// dashboardAsking is the Dashboard s while the hook of its first agent holds a question.
func dashboardAsking(s dashboard.Snapshot) dashboard.Snapshot {
	s.Agents = slices.Clone(s.Agents)
	a := &s.Agents[0]
	a.State, a.Msg = rex.PaneBlocked, ""
	a.Ask = sessiontab.NewAsk("0123456789abcdef0123456789abcdef", []string{"Keep the old login links working?", "For how long?"})
	return s
}

// dashboardOnAutopilot is dashboardAsking with 8 seconds left on Autopilot's clock, and
// block:3 on Autopilot without a question.
func dashboardOnAutopilot(s dashboard.Snapshot) dashboard.Snapshot {
	s = dashboardAsking(s)
	s.Agents[0].Autopilot = true
	s.Agents[0].Ask.SetClock(time.Unix(goldenClock+8, 0), "Yes; Until the next major release")
	i := slices.IndexFunc(s.Agents, func(a dashboard.Agent) bool { return a.BlockID == "block:3" })
	s.Agents[i].Autopilot = true
	return s
}

// dashboardReporting is the Dashboard s with a report of each agent and of most routines.
func dashboardReporting(s dashboard.Snapshot) dashboard.Snapshot {
	report := func(kind, text string) transcript.Report { return transcript.Report{Kind: kind, Text: text} }
	good, bad := report("good", "The search takes 20 ms and all tests pass"), report("bad", "2 tests still fail")
	neutral := report("neutral", "Nothing to review")

	s.Agents = slices.Clone(s.Agents)
	for i := range s.Agents {
		a := &s.Agents[i]
		switch a.BlockID {
		case "block:1":
			a.Stage = report("implementing", "An index replaces reading every note")
		case "block:2":
			a.Stage = report("reviewing", "The new token refresh looks right, now the tests of the expired token")
		case "block:3":
			a.Result = neutral
		case "block:4":
			a.Result = report("bad", "The guide says nothing of the old hooks, as nobody knows which of them are still used, and its last example fails on a new Mac")
		case "block:5", "block:7":
			a.Result = good
		case "block:6":
			a.Stage = report("waiting", "The site is built, only the push is left")
		}
	}

	s.Routines = slices.Clone(s.Routines)
	for i := range s.Routines {
		r := &s.Routines[i]
		r.Runs = slices.Clone(r.Runs)
		switch r.Name {
		case "API docs":
			r.Stage = report("planning", "Reading the routes")
			r.Runs[0].Stage = r.Stage
		case "Changelog":
			r.State, r.Result = string(routine.Done), neutral
			r.Runs[0].State, r.Runs[0].Result = routine.Done, neutral
		case "Flaky tests":
			r.Result, r.Runs[0].Result = good, good
		case "Nightly review":
			r.Result, r.Runs[0].Result, r.Runs[1].NoResult = bad, bad, true
		case "Release check":
			r.Stage = report("reviewing", "The tests of main run")
			r.Runs[0].Stage = r.Stage
		}
	}
	return s
}

func epochOf(t *testing.T, text string) int64 {
	at, err := time.Parse(time.RFC3339, text)
	uiMust(t, err)
	return at.Unix()
}
