package dashboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/session"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

func equal[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

var where = wire.AgentPane{SessionID: "session:1", Session: "work", TabID: "window:1", Tab: "api", BlockID: "block:1", Agent: "claude"}

func record(id, state, kind, msg, at string) Record {
	return Record{StatusRecord: rex.StatusRecord{ID: id, State: state, Kind: kind, Msg: msg}, UpdatedAt: at}
}

func used(percent float64) *float64 { return &percent }

func states(agents []Agent) string {
	var all []string
	for _, a := range agents {
		all = append(all, a.State)
	}
	return strings.Join(all, " ")
}

func TestStatesAndOrder(t *testing.T) {
	agy := where
	agy.Agent = "agy"
	agents := []Agent{
		NewAgent(where, nil, &agent.Session{Title: "idle one"}),
		NewAgent(agy, nil, &agent.Session{State: agent.Working, Model: "gemini-4-neon-high", Used: used(72), Folder: "/src/app"}),
		NewAgent(where, []Record{record("", "blocked", "permission", "Run\x1b[2J rm?\nyes", "2026-11-30T18:17:20Z")}, &agent.Session{Title: "asks", Used: used(14)}),
		NewAgent(where, []Record{record("", "nonsense", "", "", "")}, &agent.Session{}),
	}
	for i := range agents {
		agents[i].Order = i
	}
	Sort(agents)
	equal(t, "the agent that needs you first, then a working session without a record, then the idle ones", states(agents), "blocked working idle idle")
	equal(t, "idle ones in their order", agents[2].Title, "idle one")
	equal(t, "an unknown state is idle", agents[3].Order, 3)
	asks := agents[0]
	equal(t, "what it waits for, on one line", asks.Msg, "Run rm? yes")
	equal(t, "when it reported", asks.Updated, 1796062640)
	equal(t, "its context", *asks.Used, 14)
	equal(t, "the model by its name", agents[1].Model, ui.ModelName("gemini-4-neon-high"))
	equal(t, "the folder of its session", agents[1].Folder, "/src/app")

	var counts []string
	for _, c := range Counts(agents) {
		counts = append(counts, c.String())
	}
	equal(t, "the counts", strings.Join(counts, " · "), "1 needs you · 1 working · 2 idle")
	equal(t, "no agents, no counts", len(Counts(nil)), 0)
}

func TestReportTimes(t *testing.T) {
	at := func(text string) int64 {
		return NewAgent(where, []Record{record("", "working", "", "", text)}, nil).Updated
	}
	equal(t, "a time with an offset", at("2026-11-30T19:17:20.2+01:00"), at("2026-11-30T18:17:20Z"))
	equal(t, "not a time", at("yesterday"), 0)
	equal(t, "across a change to summer time", at("2026-03-29T01:30:00Z"), 1774747800)
}

func TestRecords(t *testing.T) {
	child := NewAgent(where, []Record{record("a", "working", "", "Child", "2026-11-30T18:05:00Z")}, nil)
	equal(t, "a child record alone isn't the agent's status", child.State+" "+child.Msg, "idle ")
	equal(t, "nor its time", child.Updated, 0)
	raised := NewAgent(where, []Record{
		record("", "working", "", "Root", "2026-11-30T18:00:00Z"),
		record("a", "blocked", "permission", "Allow?", "2026-11-30T18:05:00Z"),
	}, nil)
	equal(t, "a blocked child raises the agent", raised.State+" "+raised.Msg, "blocked Allow?")
	equal(t, "with the time of its report", raised.Updated, 1796061900)
	same := NewAgent(where, []Record{
		record("a", "blocked", "question", "Which?", "2026-11-30T18:05:00Z"),
		record("", "blocked", "question", "Which?", "2026-11-30T18:00:00Z"),
	}, nil)
	equal(t, "the time of the root's report, which wins over a child's that says the same", same.Updated, 1796061600)
	failed := NewAgent(where, []Record{record("", "working", "", "Root", ""), record("b", "error", "", "Lint failed", "")}, nil)
	equal(t, "and so does one in error", failed.State, "error")
	asks := NewAgent(where, nil, &agent.Session{State: agent.Blocked})
	equal(t, "a question that only the agent's files tell", asks.State, "blocked")
	asks = NewAgent(where, []Record{record("", "working", "", "Reading", "")}, &agent.Session{State: agent.Blocked})
	equal(t, "also while Rex says that it works", asks.State+" "+asks.Msg, "blocked ")

	hub := where
	hub.Label, hub.Folder = "Hub: codex · Review", "/src/pane"
	run := NewAgent(hub, nil, nil)
	equal(t, "a Hub run's pane", run.Hub, true)
	equal(t, "the pane's folder without a session", run.Folder, "/src/pane")
	long := NewAgent(where, []Record{record("", "working", "", strings.Repeat("é", 500), "")}, nil)
	equal(t, "a long report is cut", len([]rune(long.Msg)), textLimit)
	secret := strings.Repeat("s", 300)
	login := NewAgent(where, []Record{record("", "working", "", "Pushing to https://bot:"+secret+"@git.example/repo", "")}, nil)
	equal(t, "a password that the cut would split is masked first", strings.Contains(login.Msg, "sss"), false)
	titled := NewAgent(where, nil, &agent.Session{Title: "Push to https://bot:" + secret + "@git.example/repo"})
	equal(t, "also in a title", strings.HasPrefix(titled.Title, "Push to https://") && !strings.Contains(titled.Title, "sss"), true)
}

func TestSortByReport(t *testing.T) {
	at := func(state string, updated int64, name string) Agent {
		return Agent{State: state, Updated: updated, Title: name}
	}
	agents := []Agent{at("idle", 5, "i"), at("done", 1, "d-old"), at("working", 2, "w"), at("done", 9, "d-new"), at("blocked", 3, "b")}
	for i := range agents {
		agents[i].Order = i
	}
	Sort(agents)
	var names []string
	for _, a := range agents {
		names = append(names, a.Title)
	}
	equal(t, "states, then the latest first", strings.Join(names, " "), "b w d-new d-old i")
	equal(t, "the agent that reported last", Newest(agents), 2)
	equal(t, "without reports the first", Newest([]Agent{{}, {}}), 0)
}

func TestSpaces(t *testing.T) {
	in := func(kind agent.Kind, state, session, label, tab, tabLabel, block, chat string) Agent {
		return Agent{Agent: kind, State: state, SessionID: session, Session: label, TabID: tab, Tab: tabLabel, BlockID: block, Chat: chat}
	}
	agents := []Agent{
		in(agent.Claude, "idle", "s1", "work", "w1", "api", "b1", "api"),
		in(agent.Codex, "working", "s1", "work", "w1", "api", "b2", "api"),
		in(agent.Claude, "done", "s1", "work", "w2", "docs", "b3", ""),
		in(agent.Claude, "blocked", "s2", "home", "w3", "site", "b4", ""),
		in(agent.Claude, "idle", "s1", "work", "w4", "old", "b5", ""),
	}
	for i := range agents {
		agents[i].Order = i
	}
	Sort(agents)
	spaces := Spaces(agents)
	var ids []string
	for _, s := range spaces {
		ids = append(ids, fmt.Sprintf("%s:%d", s.ID, len(s.Agents)))
	}
	equal(t, "by session and tab, needs-you first, then Rex's order", strings.Join(ids, " "), "s2/w3:1 s1/w1:2 s1/w2:1 s1/w4:1")
	equal(t, "a tab's most urgent agent first", agents[spaces[1].Agents[0]].BlockID, "b2")
	equal(t, "and its state", spaces[1].State, "working")
	equal(t, "a tab that the conversation knows", spaces[1].Chat, "api")
	equal(t, "one it doesn't", spaces[2].Chat, "")
	equal(t, "with its labels", spaces[0].Session+" › "+spaces[0].Tab, "home › site")
	equal(t, "no agents, no tabs", len(Spaces(nil)), 0)
}

func TestRuns(t *testing.T) {
	const t0 = 1796032800
	ms := func(n int64) *int64 { return &n }
	all := []transcript.Run{
		{At: t0 - 7200, Text: "Too old", MS: ms(60000)},
		{At: 0, Text: "No time"},
		{At: t0, Text: "Write the guide", MS: ms(720000)},
		{At: t0 + 800, Text: "Fix\nthe links"},
		{At: t0 + 840, Text: "Add v1 docs"},
	}
	runs := Runs(all, "working", t0+900)
	var texts []string
	for _, r := range runs {
		texts = append(texts, r.Text)
	}
	equal(t, "each run of the last hour, not just the last", strings.Join(texts, ", "), "Write the guide, Fix the links, Add v1 docs")
	equal(t, "with how long it took", *runs[0].MS, 720000)
	equal(t, "and the agent's latest", runs[2].Last && !runs[1].Last, true)

	long := []transcript.Run{{At: t0 - 9000, Text: "Long job"}}
	equal(t, "a run still going, whenever it began", len(Runs(long, "working", t0+900)), 1)
	equal(t, "also while it asks the user", len(Runs(long, "blocked", t0+900)), 1)
	equal(t, "but not once it has stopped", len(Runs(long, "idle", t0+900)), 0)
	equal(t, "nor an older one than the latest", len(Runs(append(long, transcript.Run{At: t0 - 8000, Text: "Later"}), "working", t0+900)), 1)
	cut := Runs([]transcript.Run{{At: t0, Text: strings.Repeat("a ", 500)}}, "idle", t0)
	equal(t, "a long prompt is cut", len([]rune(cut[0].Text)), textLimit)
	login := Runs([]transcript.Run{{At: t0, Text: "Push to https://bot:" + strings.Repeat("s", 300) + "@git.example/repo"}}, "idle", t0)[0].Text
	equal(t, "a password in a prompt is masked before the cut", strings.HasPrefix(login, "Push to https://") && !strings.Contains(login, "sss"), true)
	equal(t, "no runs", len(Runs(nil, "working", t0)), 0)
}

// The Dashboard's Lua reads these names.
func TestSnapshotJSON(t *testing.T) {
	ms := int64(5)
	data, err := json.Marshal(Snapshot{
		Agents: []Agent{{
			SessionID: "s1", Session: "work", TabID: "w1", Tab: "api", BlockID: "b1", Agent: agent.Claude, Hub: true,
			Name: "claude-1", Chat: "api", Title: "title", Task: "task", State: "working", Msg: "msg", Updated: 7,
			Model: "Opus", Effort: "high", Used: used(40), Folder: "/src", Order: 3,
			Runs: []Run{{At: 1, Text: "run", MS: &ms, Last: true}},
		}},
		RunsRead: true, RunsCut: true, StartTab: "w1",
		Chats: map[string]session.Talk{"w1": {Earlier: 2, Chat: []session.ChatLine{{
			Post: 9, Reply: true, From: "you", To: "claude-1", Asked: 1, State: "pending", At: 8, Text: "why?",
		}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "the JSON", string(data), `{"agents":[{"session_id":"s1","session":"work","tab_id":"w1","tab":"api","block_id":"b1",`+
		`"agent":"claude","hub":true,"name":"claude-1","chat":"api","title":"title","task":"task","state":"working","msg":"msg",`+
		`"updated":7,"model":"Opus","effort":"high","used":40,"folder":"/src","runs":[{"at":1,"text":"run","ms":5,"last":true}],"order":3}],`+
		`"runs_read":true,"runs_cut":true,"chats":{"w1":{"chat":[{"post":9,"reply":true,"from":"you","to":"claude-1","asked":1,`+
		`"state":"pending","at":8,"text":"why?"}],"earlier":2}},"start_tab":"w1"}`)
}
