package pane

import (
	"cmp"
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	_ "modernc.org/sqlite"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// TestEveryAgent has everything real but Rex and the agents: their files as they
// keep them, the daemon that finds each agent and opens its sidecar, the socket and
// the pane. Every agent is this test's own process, since the daemon asks ps and
// lsof about it.
func TestEveryAgent(t *testing.T) {
	testenv.Isolate(t)
	server := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+server.Socket)
	p, err := paths.New()
	must(t, err)
	socket, err := rex.Endpoint(os.Getenv, p.Home)
	if must(t, err); socket != server.Socket {
		t.Fatalf("the daemon would use %s", socket)
	}
	d := agentDisk{t, p.Home, filepath.Join(p.Home, "src"), time.Now().Truncate(time.Second)}

	// rows are in the order of the tab, split at "|". more then goes to the end of
	// the transcript, if any.
	trials := []struct {
		kind, argv0, folder, title string
		transcript                 string
		rows                       string
		lane, answer               string // a subagent's
		tested, failed             string // the latest
		more                       []string
		then, gone                 string
	}{
		{
			kind: "claude", folder: "/app", transcript: d.claude(),
			rows: "1 working|Test 5 · main|○ idle|Panel tabs|⎇ main|▮▮▮▯▯ high|21%|41k/200k|5h |12% ↻1h|" +
				"ADVISOR · on call|consults 1|took 30s|" +
				"GATE · permissions|2 checks|■ 1 allowed|✗ 1 denied|f: file 1  s: shell 1  o: other 0|" +
				"PLAN|● running|20261202-tabs|1/2|✓ 1 Parser|○ 2 Tabs|AGENTS · 0 running|✓ 1: Look at tabs|0:42|" +
				"PROCESSES · 1 running|TOKEN=••• ./batch.sh all  shell|OPEN|○ Draw the tabs|▸ Update the README|" +
				"✓ last turn 20s|0 agents  1 edit  1 error|tests 1 ✓0 ✗1  failed commands 1|" +
				"LOG|› Run it|♦ consulted|♦ advice returned|$ TOKEN=•••|✗ Bash rm -rf build|› fix the bug|✎ panel.lua|✗ rex do test.lua",
			lane: "a1", answer: "All good.", tested: "✗ rex do test.lua", failed: "✗ rex do test.lua|exit 1: boom: parser",
			more: d.fixture("claude/questions"),
			then: "● running|? Ship it now?|? Should I also add a third tab?| turn |› Add tabs to the panel",
		},
		{
			kind: "codex", folder: "/app", title: "⠴ Parser work | app", transcript: d.codex(),
			rows: "gpt-test · main|○ idle|Parser work|⎇ feature|high · on-request · workspace-write|1 req · 1m|25%|50k/200k  ⟲ 1|" +
				"5h | 0%|7d | 10%|AGENTS · 1 running|● 1: review parser|" +
				"✓ last turn 1m05s|1 agent  3 edits  2 errors|tests 1 ✓0 ✗1  failed commands 1|" +
				"LOG|› Fix the parser|✗ pytest -q tests|◦ ls|✎ a.lua|+ b.lua|- c.lua|" +
				"✦ started · review_parser|✗ linear.get_issue|⟲ Compacted context",
			lane: "t2", answer: "Looks right.", tested: "✗ pytest -q tests", failed: "✗ pytest -q tests|exit 1: 1 failed",
			more: d.fixture("codex/subagent_done"),
			then: "● running|AGENTS · 0 running|✓ 1: review parser| turn |✦ done",
		},
		{
			kind: "agy", folder: "/app", transcript: d.agy(),
			rows: "Gemini Test · main|○ idle|Parser fix|▮▮▮▯▯ high · plan|3 req · 1m| 0%|1k/1.0M  ⟲ 1|5h |25%|" +
				"AGENTS · 1 running|● 1: Reviewer|OPEN|? Keep the old API?|" +
				"✓ last turn 1m00s|0 agents  2 edits  1 error|tests 2 ✓2 ✗0  failed commands 2|" +
				"LOG|› Update files|⟲ Compacted context|+ new.ts|✎ old.ts|▷ Run vitest|▷ Background build|✦ started · Reviewer|✗ ls|" +
				"› Fix the parser|+ new.lua|✎ a.lua|✓ pytest -q|✗ make lint",
			lane: "sub-1", answer: "Looks good", tested: "✓ pytest -q|✓ Run vitest", failed: "✗ make lint|exit 2: lint failed|✗ ls",
			more: d.fixture("agy/answer")[7:],
			then: "4 req|› yes", gone: "Keep the old API?",
		},
		{
			kind: "pi", folder: "/pi", transcript: d.pi(),
			rows: "X 1 · main|● running|▮▮▮▯▯ high|2 req| 1%|1k/200k|AGENTS · 0 running|✓ 1: Tidy the code|OPEN|? Keep the old API?|" +
				" turn |0 agents  2 edits  1 error|tests 1 ✓1 ✗0  failed commands 1|" +
				"LOG|› Tidy the code|✓ npm test|✎ a.ts|+ b.md|✗ make lint",
			lane: "sub-0", answer: "Done.", tested: "✓ npm test", failed: "✗ make lint|lint failed",
			more: d.fixture("pi/reply")[9:],
			then: "○ idle|✓ last turn |› /skill:review", gone: "Keep the old API?",
		},
		{
			kind: "opencode", folder: "/oc", transcript: d.opencode(),
			rows: "1 working|big · main|● running|Hello|▮▮▮▯▯ high|1 req| 1%|1k/128k|AGENTS · 0 running|✓ 1: Look around|OPEN|? Colour?|" +
				" turn |0 agents  2 edits  1 error|tests 1 ✓1 ✗0  failed commands 1|" +
				"LOG|› Fix it|✓ go test ./...|✗ go vet|✎ a.go|+ n.md",
			lane: "ses_2", answer: "Blue it is.", tested: "✓ go test ./...", failed: "✗ go vet|exit 1:",
		},
		{
			kind: "cursor", argv0: "cursor-agent", folder: "/cur", transcript: d.cursor(),
			rows: "1 idle|Auto · main|Build fix|4 req|AGENTS · 0 running|✓ 1: explore|tests 1 ✓1 ✗0  failed commands 2|" +
				"LOG|› Clean up|- old.go|✎ a.go|+ c.go|glob *.md|↗ •••@x.example/doc/?token=•••|◎ go json|✗ API_KEY=••• ./deploy|" +
				"› Fix the build|✓ make test|✗ Vet|▸ explored 2|✎ a.go|+ b.md",
			lane: "c2", answer: "All good.", tested: "✓ make test", failed: "✗ go vet ./...|vet: bad thing|✗ API_KEY=•••",
		},
	}

	tabs, sidecars := map[string]string{}, map[string]string{}
	for _, a := range trials {
		tab, pane := server.AddTab(server.AddSession(a.kind), "tab-"+a.kind)
		tabs[tab] = a.kind
		server.SetTitle(pane, a.title)
		server.SetProcess(pane, rex.Process{Foreground: &rex.Proc{PID: os.Getpid(), Argv0: cmp.Or(a.argv0, a.kind), Cwd: d.src + a.folder}})
	}
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- daemon.Run(ctx, p, "1", false) }()
	t.Cleanup(func() { stop(); must(t, <-ended) })
	for end := time.Now().Add(10 * time.Second); len(sidecars) < len(trials); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("sidecars only in %v", sidecars)
		}
		var ui struct {
			Panes map[string]struct {
				Tab string `json:"tab_id"`
			} `json:"panes"`
		}
		data, _ := os.ReadFile(p.UI())
		_ = json.Unmarshal(data, &ui) // there is none before the first sidecar
		for block, pane := range ui.Panes {
			sidecars[tabs[pane.Tab]] = block
		}
	}

	for _, a := range trials {
		t.Run(a.kind, func(t *testing.T) {
			t.Parallel()
			tab := newSessionTab()
			d := driveAt(t, Options{Socket: p.Socket(), Version: "1", Block: sidecars[a.kind]}, tab, wire.EventFolds)
			d.update(tea.WindowSizeMsg{Width: 100, Height: 120})
			d.untilRows("tab-" + a.kind + "|" + a.rows)
			for id, rows := range map[string]string{
				"agent:" + a.lane: "AGENTS|" + a.answer,
				"show:tests":      "failed commands|" + a.tested + "|LOG", "show:failed": "failed commands|" + a.failed + "|LOG",
			} {
				clickID(t, d.p, id)
				d.untilRows(rows)
			}
			hasnt(t, d.p, "abc") // the secret in the fixtures
			if data := string(encode(t, tab.last)); strings.Contains(data, "abc") {
				t.Errorf("a secret in %s", data)
			}
			if a.more != nil {
				file, err := os.OpenFile(a.transcript, os.O_APPEND|os.O_WRONLY, 0)
				must(t, err)
				_, err = file.WriteString(strings.Join(a.more, "\n") + "\n")
				must(t, cmp.Or(err, file.Close()))
				d.untilRows(a.then)
			}
			if a.gone != "" {
				hasnt(t, d.p, a.gone)
			}
		})
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// untilRows handles messages until the picture has these texts, in this order.
func (d *driver) untilRows(rows string) {
	d.t.Helper()
	missing := ""
	defer func() {
		if missing != "" {
			d.t.Logf("no %q after the ones before it", missing)
		}
	}()
	d.untilTrue(rows, func() bool {
		text := strings.Join(screen(d.t, d.p), "\n")
		for part := range strings.SplitSeq(rows, "|") {
			_, rest, found := strings.Cut(text, part)
			if !found {
				missing = part
				return false
			}
			text = rest
		}
		missing = ""
		return true
	})
}

type agentDisk struct {
	t    *testing.T
	home string
	src  string // where the fixtures' /src is
	now  time.Time
}

func (d agentDisk) path(name string) string {
	path := filepath.Join(d.home, name)
	must(d.t, os.MkdirAll(filepath.Dir(path), 0o700))
	return path
}

func (d agentDisk) write(name string, lines ...string) string {
	path := d.path(name)
	must(d.t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	return path
}

func (d agentDisk) db(name string, statements ...string) {
	db, err := sql.Open("sqlite", d.path(name))
	must(d.t, err)
	_, err = db.Exec(strings.Join(statements, ";\n"))
	must(d.t, cmp.Or(err, db.Close()))
}

var fixtureTime = regexp.MustCompile(`\d{4}-\d\d-\d\dT[\d:.]+Z`)

// fixture is a case of internal/transcript, moved in time so that it ends now,
// since the tab leaves out what is old.
func (d agentDisk) fixture(name string) []string {
	data, err := os.ReadFile(filepath.Join("..", "transcript", "testdata", name+".jsonl"))
	must(d.t, err)
	text := strings.NewReplacer("/src/", d.src+"/",
		"Sunday, Dec 6, 2026, 9:33 PM (UTC+1)", d.now.UTC().Format("Monday, Jan 2, 2006, 3:04 PM (UTC+0)"),
		":17638296", fmt.Sprintf(":%d", d.now.UnixMilli()/100_000-1), // OpenCode's milliseconds
	).Replace(strings.TrimSpace(string(data)))
	at := func(stamp string) time.Time {
		parsed, err := time.Parse(time.RFC3339, stamp)
		must(d.t, err)
		return parsed
	}
	var last time.Time
	for _, stamp := range fixtureTime.FindAllString(text, -1) {
		if at(stamp).After(last) {
			last = at(stamp)
		}
	}
	text = fixtureTime.ReplaceAllStringFunc(text, func(stamp string) string {
		return at(stamp).Add(d.now.Sub(last)).UTC().Format(time.RFC3339)
	})
	return strings.Split(text, "\n")
}

func (d agentDisk) claude() string {
	d.write(fmt.Sprintf(".claude/sessions/%d.json", os.Getpid()), fmt.Sprintf(`{"sessionId":"s1","cwd":"%s/app","status":"busy"}`, d.src))
	d.write(".claude/state/statusline/s1.json", fmt.Sprintf(`{"model":{"display_name":"Test 5"},"effort":{"level":"high"},
		"context_window":{"context_window_size":200000},"rate_limits":{"five_hour":{"used_percentage":12,"resets_at":%d}}}`, d.now.Unix()+7100))
	d.write("src/app/docs/plans/20261202-tabs.md", "### Task 1: Parser", "- [x] it", "### Task 2: Tabs", "- [ ] it")
	d.write(".claude/projects/any/s1/subagents/agent-a1.jsonl", d.fixture("claude/agent")...)
	d.write(".claude/projects/any/s1/subagents/agent-a1.meta.json", `{"agentType":"Explore","description":"Look at tabs","finished":true}`)

	// A background task only counts with its shell, which must be as old.
	shell := exec.Command("/bin/sh", "-c", "read end; :")
	in, err := shell.StdinPipe()
	must(d.t, cmp.Or(err, shell.Start()))
	d.t.Cleanup(func() { _, _ = in.Close(), shell.Wait() })
	task := fixtureTime.ReplaceAllString(strings.Join(d.fixture("claude/background")[:2], "\n"), d.now.UTC().Format(time.RFC3339))

	var lines []string
	for _, name := range []string{"plan_found", "tasks", "advisor", "", "rejected", "basic"} {
		if name == "" {
			lines = append(lines, task)
		} else {
			lines = append(lines, d.fixture("claude/"+name)...)
		}
	}
	return d.write(".claude/projects/any/s1.jsonl", lines...)
}

func (d agentDisk) codex() string {
	path, child := d.write(".codex/t1.jsonl", d.fixture("codex/rollout")...), d.write(".codex/t2.jsonl", d.fixture("codex/subagent")...)
	d.db(".codex/state_5.sqlite", `create table threads (id, rollout_path, cwd, name, model, reasoning_effort, created_at, updated_at, archived,
			source, originator, agent_path, agent_nickname, agent_role)`, "create table thread_spawn_edges (parent_thread_id, child_thread_id)",
		fmt.Sprintf(`insert into threads values
			('t1', '%s', '%s/app', 'Parser work', 'gpt-test', 'high', %d, %[3]d, 0, 'cli', null, null, null, null),
			('t2', '%[4]s', '%[2]s/app', null, 'gpt-test', null, %[3]d, %[3]d - 1, 0, '{}', null, '/root/review_parser', null, null)`,
			path, d.src, d.now.Unix(), child), "insert into thread_spawn_edges values ('t1', 't2')")
	return path
}

func (d agentDisk) agy() string {
	const home, log = ".gemini/antigravity-cli/", "/.system_generated/logs/transcript_full.jsonl"
	lock, err := os.Open(d.write(home + "presence/c1.lock")) // how agy shows its conversation
	must(d.t, err)
	d.t.Cleanup(func() { _ = lock.Close() })
	d.write(home+"state/statusline/c1.json", fmt.Sprintf(`{"conversation_title":"Parser fix","cycle_mode":"plan",
		"model":{"id":"gemini-test","display_name":"Gemini Test (High)"},"context_window":{"context_window_size":1000000},
		"quota":{"gemini-5h":{"remaining_fraction":0.75,"reset_time":"%s"}}}`, d.now.Add(time.Hour).UTC().Format(time.RFC3339)))
	d.db(home+"conversation_summaries.db",
		"create table conversation_summaries (conversation_id, parent_conversation_id, agent_name, status, title, last_modified_time)",
		"insert into conversation_summaries values ('sub-1', 'c1', 'self', 'CASCADE_RUN_STATUS_RUNNING', null, 1)")
	d.write(home+"brain/sub-1"+log, d.fixture("agy/subagent")...)
	return d.write(home+"brain/c1"+log, append(d.fixture("agy/tools"), d.fixture("agy/question")...)...)
}

func (d agentDisk) pi() string {
	d.write(".pi/agent/sessions/any/p1/sub/run-0/session.jsonl", d.fixture("pi/reply")...)
	path := d.write(".pi/agent/sessions/any/p1.jsonl", d.fixture("pi/question")...)
	d.write(fmt.Sprintf(".pi/agent/state/rex/%d.json", os.Getpid()), fmt.Sprintf(
		`{"sessionFile":"%s","model":{"id":"claude-x","name":"X 1","contextWindow":200000}}`, path))
	return path
}

func (d agentDisk) opencode() string {
	statements := []string{
		"create table session_v2 (id, parent_id, directory, title, model, agent, time_created, time_updated, time_busy, time_idle, time_archived)",
		"create table session_message (id, session_id, type, seq, data)", "create table session_part (message_id, ordinal, type, data)",
		"create table kv (key, value)",
		`insert into kv values ('models-dev:x:catalog', '{"body":"{\"zen\":{\"models\":{\"big\":{\"limit\":{\"context\":128000}}}}}"}')`,
		fmt.Sprintf(`insert into session_v2 values
			('ses_1', null, '%s/oc', 'Hello', '{"id":"big","providerID":"zen","variant":"high"}', null, %d, %[2]d, 2, 1, null),
			('ses_2', 'ses_1', null, 'Look around', null, 'explore', %[2]d, %[2]d, 1, 2, null)`, d.src, d.now.UnixMilli()),
	}
	// The fixtures are what the daemon copies from these tables.
	for session, name := range map[string]string{"ses_1": "opencode/question", "ses_2": "opencode/reply"} {
		for _, line := range d.fixture(name)[1:] {
			var m struct {
				ID, Type string
				Seq      int
				Data     json.RawMessage
				Parts    []json.RawMessage
			}
			must(d.t, json.Unmarshal([]byte(line), &m))
			if m.Type == "question" { // a part of an unfinished message
				if session == "ses_2" {
					continue
				}
				m.Type, m.Seq, m.Parts, m.Data = "assistant", 3, []json.RawMessage{m.Data}, json.RawMessage("{}")
			}
			statements = append(statements, fmt.Sprintf("insert into session_message values ('%s', '%s', '%s', %d, '%s')", session+m.ID, session, m.Type, m.Seq, m.Data))
			for i, part := range m.Parts {
				statements = append(statements, fmt.Sprintf("insert into session_part values ('%s', %d, coalesce('%s' ->> 'type', 'tool'), '%[3]s')", session+m.ID, i, part))
			}
		}
	}
	d.db(".local/share/opencode/opencode.db", statements...)
	return ""
}

func (d agentDisk) cursor() string {
	chat := func(id, meta string, lines []string) {
		root, statements := "", []string{"create table blobs (id, data)", "create table meta (key, value)"}
		for i, line := range lines {
			_, message, _ := strings.Cut(line, `"role"`) // without what our copy adds
			statements = append(statements, fmt.Sprintf("insert into blobs values ('%064x', X'%x')", i+1, `{"role"`+message))
			root += fmt.Sprintf("0a20%064x", i+1)
		}
		meta = fmt.Sprintf(`{"latestRootBlobId":"root","createdAt":%d,%s}`, d.now.UnixMilli(), meta)
		d.db(fmt.Sprintf(".cursor/chats/%x/%s/store.db", md5.Sum([]byte(d.src+"/cur")), id), append(statements,
			fmt.Sprintf("insert into blobs values ('root', X'%s')", root), fmt.Sprintf("insert into meta values ('0', '%x')", meta))...)
	}
	chat("c1", `"name":"Build fix","lastUsedModel":"auto"`, append(d.fixture("cursor/tools"), d.fixture("cursor/basic")...))
	chat("c2", `"subagentInfo":{"parentAgentId":"c1","toolCallId":"none","typeName":"explore"}`, d.fixture("cursor/subagent"))
	return ""
}
