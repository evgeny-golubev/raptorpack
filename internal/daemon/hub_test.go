package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// hubTrial is a talkTrial with Hub runs. Its agents are only what the test says: nothing
// runs a command line.
type hubTrial struct {
	*talkTrial
	h      *hubs
	api    *hubRex
	socket string
	end    func()
	limit  time.Duration // of one call to Rex, for the next serve
	own    agent.State   // what Codex's files say, under mu
	saved  string        // the ID of its session, under mu
	path   string        // its transcript, or empty for one that isn't there, under mu
	front  rex.Process   // what Rex says of a partner's pane

	visited atomic.Value // the pane that the user went to last
}

// hubFolder is where a partner works.
const hubFolder = "/usr/lib"

// underLogin has Rex start the runs as it really does: it only shows its login, with the
// wrapper below that and the agent below the wrapper.
func (d *hubTrial) underLogin() {
	login := &rex.Proc{PID: 200, Name: "login", Path: "/usr/bin/login"}
	d.front = rex.Process{Foreground: login, Child: login}
	one := d.model.processes
	d.processes = func(ctx context.Context, pid int) (map[int]agent.Process, error) {
		running, err := d.ps(ctx, pid)
		if a, runs := running[201]; runs {
			a.Parent = 210
			running[201], running[210] = a, agent.Process{Parent: 200, Argv0: "raptorpack"}
		}
		return running, err
	}
	all := d.processes
	d.model.processes = func(ctx context.Context, pid int) (map[int]agent.Process, error) {
		if pid == 0 {
			return all(ctx, 0)
		}
		return one(ctx, pid)
	}
	d.model.folder = func(_ context.Context, pid int) (string, error) {
		if pid != 201 {
			return "", fmt.Errorf("asked for the folder of %d", pid)
		}
		return hubFolder, nil
	}
}

type hubAgents struct {
	agent.Adapter
	d *hubTrial
}

func (a hubAgents) Session(_ context.Context, p agent.Pane) (*agent.Session, error) {
	a.d.mu.Lock()
	defer a.d.mu.Unlock()
	if want := (agent.Pane{Identity: agent.Identity{Kind: agent.Codex, PID: 201, Started: 2010}, Folder: hubFolder, Title: "its title"}); p != want {
		return nil, fmt.Errorf("asked for %+v", p)
	}
	return &agent.Session{State: a.d.own, ID: a.d.saved, Transcript: cmp.Or(a.d.path, "/t.jsonl")}, nil
}

func (a hubAgents) ResumeArgv(s *agent.Session) []string {
	if s.ID == "" {
		return nil
	}
	return []string{"codex", "resume", s.ID}
}

// hubRex adds to the fake Rex what it doesn't know: minimized and moved panes, and long
// screens. The fake still records these calls, and refuses them when the test says so.
type hubRex struct {
	rex.API
	mu     sync.Mutex
	hidden map[string]bool           // layers
	docked map[string]map[string]any // by pane, what moved it or gave it its share last
	floats map[string]string         // by pane, the new layer of one that was docked
	lose   map[string]bool           // methods whose answer gets lost
	screen string                    // a long one, or empty for the fake's own
	calls  []string                  // the methods that the fake doesn't know, with what they were asked
}

func (r *hubRex) Call(ctx context.Context, method string, payload, out any) (uint64, error) {
	seq, err := r.API.Call(ctx, method, payload, out)
	r.mu.Lock()
	defer r.mu.Unlock()
	if view, ok := out.(*rex.View); ok {
		for i := range view.Windows {
			r.arrange(&view.Windows[i])
		}
		return seq, err
	}
	p, _ := payload.(map[string]any)
	block, _ := p["block_id"].(string)
	if method == "session.resize_pane" {
		for _, side := range []string{"before_block_id", "after_block_id"} {
			if moved := r.docked[p[side].(string)]; moved != nil && refused(err, rex.CodeBadRequest) {
				moved["ratio"], err = p["ratio"], nil
			}
		}
	}
	if !refused(err, rex.CodeMethodNotFound) {
		return seq, err
	}
	switch method {
	case "session.set_layer_state":
		r.hidden[p["layer_id"].(string)] = p["state"] == "minimized"
	case "session.move_block":
		r.docked[block] = maps.Clone(p)
	case "session.float_block":
		delete(r.docked, block)
		r.floats[block] = "layer of " + block
		if out != nil && !r.lose[method] {
			err = json.Unmarshal(fmt.Appendf(nil, `{"layer_id":%q}`, r.floats[block]), out)
			return 0, err
		}
	case "session.focus_block":
	default:
		return seq, err
	}
	if r.lose[method] {
		return 0, context.DeadlineExceeded
	}
	return 0, nil
}

// arrange shows a tab with its moved panes.
func (r *hubRex) arrange(w *rex.Window) {
	var kept []rex.Layer
	for _, l := range w.Layers {
		block := l.Blocks[0]
		if moved := r.docked[block.BlockID]; moved != nil && l.Kind == rex.LayerFloating {
			kept[0].Blocks = append(kept[0].Blocks, block)
			continue
		}
		if layer := r.floats[block.BlockID]; layer != "" {
			l.LayerID = layer
		}
		if r.hidden[l.LayerID] {
			l.State = "minimized"
		}
		kept = append(kept, l)
	}
	w.Layers = kept
}

func (r *hubRex) Block(ctx context.Context, session, block, method string, args, out any) (uint64, error) {
	r.mu.Lock()
	screen, lost := r.screen, r.lose[method]
	if method == "format" || method == "blob_read" {
		asked, _ := json.Marshal(args)
		r.calls = append(r.calls, method+" "+string(asked))
	}
	r.mu.Unlock()
	if lost {
		return 0, context.DeadlineExceeded
	}
	if screen == "" || method != "format" && method != "blob_read" {
		return r.API.Block(ctx, session, block, method, args, out)
	}
	answer := map[string]any{"content": screen[:10], "id": "s5", "total": len(screen)}
	if method == "blob_read" {
		offset := args.(map[string]any)["offset"].(int)
		answer = map[string]any{"data": screen[offset:], "eof": true}
	}
	data, _ := json.Marshal(answer)
	return 0, json.Unmarshal(data, out)
}

func newHubTrial(t *testing.T) *hubTrial {
	t.Helper()
	t.Setenv("SHELL", "/bin/zsh")
	d := &hubTrial{talkTrial: newTalkTrial(t), front: program(200, "raptorpack", hubFolder)}
	d.serve()
	eventually(t, "Rex", func() bool { return d.model.status().Rex.Connected })
	return d
}

// serve starts the Hub of a daemon.
func (d *hubTrial) serve() {
	d.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d.h = newHubs(ctx, d.talk, d.p, map[agent.Kind]agent.Adapter{agent.Codex: hubAgents{d: d}})
	d.h.visited = func(block string) { d.visited.Store(block) }
	d.h.every, d.h.pause, d.h.opener.settle = 10*time.Millisecond, time.Millisecond, time.Millisecond
	d.h.opener.limit = cmp.Or(d.limit, d.h.opener.limit)
	eventually(d.t, "the connection", func() bool { return d.h.model.connection() != nil })
	d.api = &hubRex{
		API: d.h.model.connection(), hidden: map[string]bool{}, docked: map[string]map[string]any{},
		floats: map[string]string{}, lose: map[string]bool{},
	}
	d.h.opener.rex = d.api
	s := newServer("1", slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.h.handle(s)
	d.socket = filepath.Join(d.p.State, "hub.sock")
	listener, err := listen(d.socket)
	uiMust(d.t, err)
	var running sync.WaitGroup
	running.Go(func() { d.h.run(ctx) })
	running.Go(func() { _ = s.serve(ctx, listener) })
	d.end = sync.OnceFunc(func() { cancel(); running.Wait() })
	d.t.Cleanup(d.end)
}

func (d *hubTrial) asks(from talkPane, method string, params, result any) error {
	d.t.Helper()
	d.calling.Lock()
	defer d.calling.Unlock()
	d.mu.Lock()
	d.above = from.above
	d.mu.Unlock()
	c := hook(d.t, d.socket, from.block)
	defer c.Close()
	return c.Call(testContext(d.t), method, params, result)
}

// wantVisit checks the pane that the user went to since the last check, or that there is none.
func (d *hubTrial) wantVisit(what, block string) {
	d.t.Helper()
	if got, _ := d.visited.Swap("").(string); got != block {
		d.t.Errorf("%s: told of a visit to %q, want %q", what, got, block)
	}
}

func (d *hubTrial) starts(p wire.HubStart) wire.HubStarted {
	d.t.Helper()
	var run wire.HubStarted
	uiMust(d.t, d.asks(d.claude, wire.MethodHubStart, p, &run))
	return run
}

func (d *hubTrial) gets(id string) wire.HubRun {
	d.t.Helper()
	var found wire.HubRuns
	uiMust(d.t, d.asks(d.claude, wire.MethodHubStatus, wire.HubStatus{ID: id}, &found))
	return found.Runs[0]
}

func (d *hubTrial) output(id string) string {
	d.t.Helper()
	var out wire.HubOutput
	uiMust(d.t, d.asks(d.claude, wire.MethodHubRead, wire.HubRead{ID: id}, &out))
	return out.Output
}

// savedTab waits until the conversation knows the tab.
func (d *hubTrial) savedTab(id string) (tab threads.Tab) {
	d.t.Helper()
	eventually(d.t, "the tab", func() bool {
		var err error
		tab, err = d.threads.TabOf(d.t.Context(), id)
		uiMust(d.t, err)
		return tab.ID != 0
	})
	return tab
}

// file writes what hub-exec would.
func (d *hubTrial) file(path, text string) {
	d.t.Helper()
	uiMust(d.t, os.MkdirAll(d.p.Hub(), 0o700), os.WriteFile(path, []byte(text), 0o600))
}

func (d *hubTrial) exits(id, status string, code int) {
	d.t.Helper()
	d.file(filepath.Join(d.p.Hub(), id+".exit"), fmt.Sprintf("%s %d %d\n", status, code, time.Now().Unix()))
}

func (d *hubTrial) wantStatus(id, want string) wire.HubRun {
	d.t.Helper()
	eventually(d.t, want, func() bool {
		saved, err := d.h.runs.Get(d.t.Context(), id) // a call to the daemon would look by itself
		uiMust(d.t, err)
		return strings.TrimSpace(string(saved.Status)+" "+saved.StoppedBy) == want
	})
	return d.gets(id)
}

// performed lists what Rex.app was asked to do, such as "client.tab.unread block:1".
func (d *hubTrial) performed() []string {
	d.t.Helper()
	var all []string
	for _, c := range d.rex.Calls("client.perform") {
		var p struct {
			Action string `json:"action"`
			Args   struct {
				Block  string `json:"block_id"`
				Unread bool   `json:"unread"`
			} `json:"args"`
		}
		uiMust(d.t, json.Unmarshal(c.Payload, &p))
		all = append(all, strings.TrimSpace(p.Action+" "+p.Args.Block))
	}
	return all
}

// names are the agents of the tab api.
func (d *hubTrial) names() string {
	d.t.Helper()
	tab, err := d.threads.TabOf(d.t.Context(), d.tab)
	uiMust(d.t, err)
	members, err := d.threads.Members(d.t.Context(), tab.ID)
	uiMust(d.t, err)
	var all []string
	for _, m := range members {
		all = append(all, fmt.Sprintf("%s %s", m.Name, m.State))
	}
	return strings.Join(all, ", ")
}

func TestHubStart(t *testing.T) {
	for _, c := range []struct {
		p     wire.HubStart
		mode  string
		limit string
		label string
		name  string
		agent string // its command line, with REPORT for the lines about that and HOWTO for how to talk
	}{
		{wire.HubStart{Agent: "Codex", Task: "it's $HOME", Model: "m", Args: "--x y", Timeout: 5, Folder: "/usr"}, "oneshot", "5",
			"Hub: codex · it's $HOME", "", `'codex' 'exec' '-m' 'm' '--x' 'y' '--' 'it'\''s $HOME

REPORT'`},
		{wire.HubStart{Agent: "claude", Task: "fix\nit", Mode: "interactive", Timeout: 5}, "interactive", "0",
			"Hub: claude · fix it", "claude-2", "'claude' 'fix\nit\n\nREPORT\n\nHOWTO'"},
		{wire.HubStart{Agent: "codex", Mode: "partner"}, "partner", "0", "Hub: codex", "codex-2", "'codex' '--no-daemon' '--' 'HOWTO'"},
		{wire.HubStart{Agent: "claude", Task: "fix it"}, "oneshot", "600", "Hub: claude · fix it", "",
			"'claude' '--output-format' 'stream-json' '--verbose' '-p' 'fix it\n\nREPORT'"},
		{wire.HubStart{Agent: "Cursor", Task: "look", ReadOnly: true}, "", "", "", "", ""},
	} {
		if c.mode == "" {
			c.p.Agent, c.mode, c.limit, c.label = "grok", "oneshot", "600", "Hub: grok · look"
			c.agent = "'grok' '--sandbox' 'read-only' '-p' 'look\n\nREPORT'"
		}
		t.Run(c.p.Agent+" "+c.mode, func(t *testing.T) {
			d := newHubTrial(t)
			if c.p.Folder == "" {
				d.rex.SetProcess(d.claude.block, program(101, "claude", "/usr/lib"))
			}
			run := d.starts(c.p)

			folder, stream := c.p.Folder, ""
			if folder == "" {
				folder = "/usr/lib"
			}
			if strings.Contains(c.agent, "stream-json") {
				stream = "'--claude-stream' "
			}
			howTo := strings.TrimPrefix(hub.FirstPrompt(c.p.Task, c.name, "/bin/raptorpack"), c.p.Task+"\n\n")
			howTo = strings.ReplaceAll(howTo, "'", `'\''`)
			line := fmt.Sprintf("exec '/usr/bin/env' 'RAPTORPACK_HOME=%s' 'HOME=%s' '/bin/raptorpack' 'hub-exec' '%s' '%s' '%s' '%s' '%s' '%s' %s'--' %s",
				os.Getenv("RAPTORPACK_HOME"), os.Getenv("HOME"), d.p.Hub(), run.ID, c.mode, folder, c.limit, strings.ReplaceAll(c.label, "'", `'\''`), stream,
				strings.NewReplacer("HOWTO", howTo, "REPORT", strings.ReplaceAll(hub.ReportLines, "'", `'\''`)).Replace(c.agent))
			if got, want := openPayload(t, d.rex, "session.new_layer"), (map[string]any{
				"session_id": run.SessionID, "window_id": d.tab, "focus": false, "bounds": []any{0.1, 0.08, 0.8, 0.78},
				"layout": map[string]any{"block": map[string]any{
					"flavor": "com.superlogical.terminal.shell", "label": c.label, "options": map[string]any{
						"command": []any{"/bin/zsh", "-l", "-c", line}, "shell": "none", "cwd": folder,
					},
				}},
			}); !reflect.DeepEqual(got, want) {
				t.Errorf("opened\n%v\nwant\n%v", got, want)
			}
			t.Logf("%s: /bin/zsh -l -c %q", c.mode, line)

			want := wire.HubRun{
				ID: run.ID, Agent: strings.ToLower(c.p.Agent), Mode: c.mode, Task: c.p.Task, Model: c.p.Model, Args: c.p.Args, Folder: folder,
				Name: c.name, SessionID: run.SessionID, TabID: d.tab, Parent: d.claude.block, BlockID: run.BlockID, LayerID: run.LayerID,
				Layer: "minimized", Status: "running", Started: run.Started,
			}
			if run.HubRun != want || run.Note != "" || run.BlockID == "" || run.LayerID == "" || time.Since(time.Unix(run.Started, 0)) > time.Minute {
				t.Errorf("the run is\n%+v\nwant\n%+v", run, want)
			}
			if got := d.gets(run.ID); got != want {
				t.Errorf("later it is\n%+v\nwant\n%+v", got, want)
			}
			if pane := d.h.ui.panes(d.h.model.status().Rex.InstanceID)[run.BlockID]; pane.Label != c.label {
				t.Errorf("ui.json has %+v", pane)
			}
			saved, err := d.h.runs.Get(t.Context(), run.ID)
			uiMust(t, err)
			if own, err := d.threads.MemberIn(t.Context(), d.claude.block); err != nil || saved.Opener != own.ID {
				t.Errorf("opened by %d, want %d, %v", saved.Opener, own.ID, err)
			}
		})
	}
}

func TestHubAsksForAReport(t *testing.T) {
	d := newHubTrial(t)
	for _, kind := range []string{"claude", "codex", "agy", "pi", "opencode", "grok"} {
		for _, c := range []struct {
			p    wire.HubStart
			want bool
		}{
			{wire.HubStart{Task: "fix it"}, true},
			{wire.HubStart{Task: "fix it", Mode: "interactive"}, true},
			{wire.HubStart{Task: "fix it", Mode: "interactive", Announce: new(false)}, true},
			{wire.HubStart{Task: "fix it", NoReport: true}, false},
			{wire.HubStart{Task: "fix it", Mode: "interactive", NoReport: true}, false},
			{wire.HubStart{Task: "/review"}, false},
			{wire.HubStart{Task: "/review", Mode: "interactive"}, false},
			{wire.HubStart{Mode: "interactive"}, false},
			{wire.HubStart{Task: "fix it", Mode: "partner"}, false},
		} {
			c.p.Agent = kind
			run := d.starts(c.p)
			opened := d.opens(run.ID)
			lines := "\n\n" + strings.ReplaceAll(hub.ReportLines, "'", `'\''`)
			if len(opened) != 1 || strings.Contains(opened[0], c.p.Task+lines) != c.want || strings.Contains(opened[0], "RESULT") != c.want {
				t.Errorf("%+v was opened with %q", c.p, opened)
			}
			if label := strings.TrimSuffix("Hub: "+kind+" · "+c.p.Task, " · "); run.Task != c.p.Task || d.gets(run.ID).Task != c.p.Task || !strings.Contains(opened[0], "'"+label+"'") {
				t.Errorf("%+v is shown as %+v", c.p, run)
			}
			uiMust(t, d.asks(d.claude, wire.MethodHubStop, wire.HubStop{ID: run.ID}, nil))
		}
	}
	if posts := d.reads(d.shell, wire.TalkRead{}); !strings.Contains(posts, "fix it") || strings.Contains(posts, "RESULT") {
		t.Errorf("the conversation has\n%s", posts)
	}
}

func (d *hubTrial) wantResult(id, kind, text string) {
	d.t.Helper()
	want := transcript.Report{Kind: kind, Text: text}
	eventually(d.t, fmt.Sprintf("the result %+v", want), func() bool {
		saved, err := d.h.runs.Get(d.t.Context(), id)
		uiMust(d.t, err)
		return saved.Result == want
	})
}

func TestHubResultOfAOneshot(t *testing.T) {
	d := newHubTrial(t)
	for _, c := range []struct {
		name, answer, status string
		noReport             bool
		kind, text           string
	}{
		{"good", "Done.\n\nRESULT good: Fixed.\n", "done", false, "good", "Fixed."},
		{"without one", "Done.\n", "done", false, "", ""},
		{"failed", "RESULT good: Fixed.\n", "failed", false, "good", "Fixed."},
		{"out of time", "RESULT good: Fixed.\n", "timeout", false, "good", "Fixed."},
		{"not asked", "RESULT good: Fixed.\n", "done", true, "", ""},
	} {
		run := d.starts(wire.HubStart{Agent: "codex", Task: "x", NoReport: c.noReport})
		d.file(d.p.HubAnswer(run.ID), c.answer)
		d.exits(run.ID, c.status, 0)
		eventually(t, c.name, func() bool {
			saved, err := d.h.runs.Get(t.Context(), run.ID)
			uiMust(t, err)
			if saved.Status == hub.Running {
				return false
			}
			// Saved with the end, so that no panel shows the run without it.
			if want := (transcript.Report{Kind: c.kind, Text: c.text}); string(saved.Status) != c.status || saved.Reported == c.noReport || saved.Result != want {
				t.Errorf("%s: the run is %+v", c.name, saved)
			}
			return true
		})
	}
}

// codexTurn is a turn in Codex's transcript, without its end when the answer is empty.
func codexTurn(answer string) string {
	const item = `{"timestamp":"2026-12-02T10:00:00Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":%q,"content":[{"type":"Text","text":%q}]}}}` + "\n"
	turn := fmt.Sprintf(item, "UserMessage", "go on")
	if answer != "" {
		turn += fmt.Sprintf(item, "AgentMessage", answer) +
			`{"timestamp":"2026-12-02T10:00:02Z","type":"event_msg","payload":{"type":"task_complete","duration_ms":2000}}` + "\n"
	}
	return turn
}

// interactive starts Codex with a transcript that has this text.
func (d *hubTrial) interactive(p wire.HubStart, text string) (id string, write func(string)) {
	d.t.Helper()
	path := filepath.Join(d.t.TempDir(), "codex.jsonl")
	write = func(more string) {
		d.t.Helper()
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		uiMust(d.t, err)
		_, err = file.WriteString(more)
		uiMust(d.t, errors.Join(err, file.Close()))
	}
	write(text)
	d.mu.Lock()
	d.path = path
	d.mu.Unlock()
	p.Agent, p.Task, p.Mode = "codex", "x", "interactive"
	run := d.starts(p)
	d.agentIn(run.BlockID, "working")
	return run.ID, write
}

func TestHubResultOfEachTurn(t *testing.T) {
	d := newHubTrial(t)
	id, write := d.interactive(wire.HubStart{}, codexTurn("Done.\n\nRESULT bad: It's broken."))
	d.wantResult(id, "bad", "It's broken.")
	write(codexTurn("RESULT good: Fixed."))
	d.wantResult(id, "good", "Fixed.")
	write(codexTurn("You're welcome."))
	d.wantResult(id, "", "")
	write(codexTurn("RESULT good: Fixed again."))
	d.wantResult(id, "good", "Fixed again.")
	write(codexTurn(""))
	d.wantResult(id, "", "")
	write(codexTurn("RESULT neutral: Nothing to do."))
	d.wantResult(id, "neutral", "Nothing to do.")

	d.end() // a new daemon reads the transcript again
	d.stop()
	write(codexTurn("RESULT good: Meanwhile."))
	d.start()
	d.serve()
	d.wantResult(id, "good", "Meanwhile.")

	d.mu.Lock()
	d.path = "" // as after /clear
	d.mu.Unlock()
	d.looked()
	d.wantResult(id, "good", "Meanwhile.")
}

func TestHubResultAtTheEnd(t *testing.T) {
	for _, status := range []string{"done", "failed"} {
		d := newHubTrial(t)
		id, write := d.interactive(wire.HubStart{}, codexTurn("RESULT bad: It's broken."))
		d.wantResult(id, "bad", "It's broken.")
		d.h.mu.Lock() // so that the next look finds the turn and the end together
		write(codexTurn("RESULT good: Fixed."))
		d.exits(id, status, 0)
		d.h.mu.Unlock()
		d.wantStatus(id, status)
		d.wantResult(id, "good", "Fixed.")
		d.end()
		if err := d.h.readResults(t.Context()); err != nil || len(d.h.reports) != 0 {
			t.Errorf("%s: got %v, and still reads %d transcripts", status, err, len(d.h.reports))
		}
	}
}

// The agent has left its pane, so the new daemon can't find its transcript.
func TestHubResultOfARunThatEndedWithoutADaemon(t *testing.T) {
	for name, saved := range map[string]string{"with an earlier result": "RESULT bad: It's broken.", "without one": "Done."} {
		d := newHubTrial(t)
		id, write := d.interactive(wire.HubStart{}, codexTurn(saved))
		kind, text := "", ""
		if strings.HasPrefix(saved, "RESULT") {
			kind, text = "bad", "It's broken."
		}
		d.wantResult(id, kind, text)
		block := d.gets(id).BlockID
		d.end()
		d.stop()
		d.rex.SetProcess(block, program(1, "-zsh", "/"))
		write(codexTurn("RESULT good: Fixed."))
		d.exits(id, "done", 0)
		d.start()
		d.serve()
		d.wantStatus(id, "done")
		eventually(t, name, func() bool { run := d.gets(id); return run.Result.Kind == kind && !run.NoResult })
	}
}

// As when it starts and ends between two looks, or the first look failed.
func TestHubResultOfARunThatEndedBeforeAnyLook(t *testing.T) {
	d := newHubTrial(t)
	d.end()
	d.h.ctx = t.Context()
	tab := d.savedTab(d.tab)
	run := hub.Run{ID: "codex-quick", Tab: tab.ID, Agent: agent.Codex, Mode: hub.Interactive, Task: "x", Started: time.Now().Unix(), Reported: true}
	uiMust(t, d.h.runs.Add(t.Context(), run))
	d.exits(run.ID, "done", 0)
	d.h.mu.Lock()
	err := d.h.update()
	d.h.mu.Unlock()
	uiMust(t, err, d.h.readResults(t.Context()))
	saved, err := d.h.runs.Get(t.Context(), run.ID)
	if err != nil || saved.Status != hub.Done || saved.NoResult() || len(d.h.reports) != 0 {
		t.Errorf("the run is %+v, %v, and %d transcripts are read", saved, err, len(d.h.reports))
	}
}

func TestHubResultNotAsked(t *testing.T) {
	d := newHubTrial(t)
	id, _ := d.interactive(wire.HubStart{NoReport: true}, codexTurn("RESULT good: Fixed."))
	d.looked()
	d.wantResult(id, "", "")
	d.end()
	if saved, err := d.h.runs.Get(t.Context(), id); err != nil || saved.Reported || len(d.h.reports) != 0 {
		t.Errorf("the run is %+v, %v, and %d transcripts are read", saved, err, len(d.h.reports))
	}
}

func TestHubStatusHasTheResult(t *testing.T) {
	d := newHubTrial(t)
	secret := transcript.Report{Kind: "good", Text: "Set password=•••"}
	for _, c := range []struct {
		name, answer, status string
		noReport             bool
		want                 transcript.Report
		none                 bool
	}{
		{"good", "RESULT good: Set password=hunter22", "done", false, secret, false},
		{"without one", "Done.", "done", false, transcript.Report{}, true},
		{"not asked", "Done.", "done", true, transcript.Report{}, false},
		{"failed", "Done.", "failed", false, transcript.Report{}, false},
		{"failed with one", "RESULT good: Set password=hunter22", "failed", false, secret, false},
		{"out of time", "Done.", "timeout", false, transcript.Report{}, false},
	} {
		run := d.starts(wire.HubStart{Agent: "codex", Task: "x", NoReport: c.noReport})
		if run.Result.Kind != "" || run.NoResult {
			t.Errorf("%s: while it runs %+v", c.name, run)
		}
		d.file(d.p.HubAnswer(run.ID), c.answer)
		d.exits(run.ID, c.status, 0)
		d.wantStatus(run.ID, c.status)
		var all wire.HubRuns
		uiMust(t, d.asks(d.claude, wire.MethodHubStatus, wire.HubStatus{}, &all))
		for _, got := range []wire.HubRun{d.gets(run.ID), all.Runs[len(all.Runs)-1]} {
			if got.ID != run.ID || got.Result != c.want || got.NoResult != c.none {
				t.Errorf("%s: status gives %+v", c.name, got)
			}
		}
	}
}

func TestHubResultUnreadable(t *testing.T) {
	d := newHubTrial(t)
	id, _ := d.interactive(wire.HubStart{}, codexTurn("RESULT good: Fixed."))
	d.wantResult(id, "good", "Fixed.")
	d.mu.Lock()
	path := d.path
	d.mu.Unlock()
	uiMust(t, os.Remove(path), os.Mkdir(path, 0o700))
	d.looked()
	d.exits(id, "done", 0)
	d.wantStatus(id, "done")
	d.wantResult(id, "good", "Fixed.")
	d.end()
	if err := d.h.readResults(t.Context()); err != nil || len(d.h.reports) != 0 {
		t.Errorf("got %v, and still reads %d transcripts", err, len(d.h.reports))
	}
}

func TestHubRefuses(t *testing.T) {
	d := newHubTrial(t)
	file := filepath.Join(t.TempDir(), "file")
	uiMust(t, os.WriteFile(file, nil, 0o600))
	for want, p := range map[string]wire.HubStart{
		"unsupported agent":    {Agent: "vim", Task: "x"},
		"unsupported mode":     {Agent: "pi", Task: "x", Mode: "two"},
		"task is required":     {Agent: "pi"},
		"full path":            {Agent: "pi", Task: "x", Folder: "usr"},
		file + `" isn't`:       {Agent: "pi", Task: "x", Folder: file},
		`/nope" isn't`:         {Agent: "pi", Task: "x", Folder: "/nope"},
		"no session":           {Agent: "pi", Task: "x", Session: "session:0"},
		"zero byte":            {Agent: "pi", Task: "a\x00b"},
		"200001 bytes":         {Agent: "pi", Task: strings.Repeat("a", hubMaxTask+1)},
		"tab to run in wasn't": {Agent: "pi", Task: "x", Parent: "block:0"},
	} {
		wantRefused(t, want, d.asks(d.claude, wire.MethodHubStart, p, nil), wire.CodeFailed, want)
	}
	wantRefused(t, "a negative limit", d.asks(d.claude, wire.MethodHubStart, wire.HubStart{Agent: "pi", Task: "x", Timeout: -1}, nil), wire.CodeBadParams, "")
	for _, method := range []string{wire.MethodHubRead, wire.MethodHubStop, wire.MethodHubStatus} {
		wantRefused(t, method, d.asks(d.claude, method, map[string]any{"id": "pi-0"}, nil), wire.CodeFailed, `no Hub run "pi-0"`)
	}
	if n := len(d.rex.Calls("session.new_layer")); n != 0 {
		t.Errorf("%d panes opened", n)
	}
	if all, err := d.h.runs.Beside(t.Context(), 0); err != nil || len(all) != 0 {
		t.Errorf("saved %+v, %v", all, err)
	}
}

func TestHubCallerThatLeft(t *testing.T) {
	h := &hubs{}
	ran := false
	do := h.locked(func(context.Context, talker, json.RawMessage) (any, error) {
		ran = true
		return nil, nil
	})
	gone, leave := context.WithCancel(t.Context())
	leave()
	if _, err := do(gone, talker{}, nil); !errors.Is(err, context.Canceled) || ran {
		t.Errorf("for a client that left: ran %v, %v", ran, err)
	}
	if _, err := do(t.Context(), talker{}, nil); err != nil || !ran {
		t.Errorf("for a client that waits: ran %v, %v", ran, err)
	}
}

func TestHubTab(t *testing.T) {
	d := newHubTrial(t)
	here := d.starts(wire.HubStart{Agent: "pi", Task: "x"})
	other := d.rex.AddSession("other")
	first, _ := d.rex.AddTab(other, "first")
	_, last := d.rex.AddTab(other, "last")
	eventually(t, "the tab", func() bool { return d.h.model.tab(last).id != "" })
	d.rex.Focus(d.other.block)

	tabOf := func(p wire.HubStart) string {
		t.Helper()
		p.Agent, p.Task = "pi", "x"
		return d.starts(p).TabID
	}
	shown, web := d.h.model.tab(last).id, d.h.model.tab(d.other.block).id
	for what, got := range map[string][2]string{
		"the caller's":          {here.TabID, d.tab},
		"the parent's":          {tabOf(wire.HubStart{Parent: d.other.block}), web},
		"the one shown":         {tabOf(wire.HubStart{Session: other}), shown},
		"the parent's in there": {tabOf(wire.HubStart{Session: here.SessionID}), d.tab},
	} {
		if got[0] != got[1] || got[0] == first {
			t.Errorf("%s: %s, want %s", what, got[0], got[1])
		}
	}
	count := func(p wire.HubStatus) int {
		t.Helper()
		var found wire.HubRuns
		uiMust(t, d.asks(d.claude, wire.MethodHubStatus, p, &found))
		return len(found.Runs)
	}
	for what, got := range map[string][2]int{
		"the caller's session":  {count(wire.HubStatus{}), 3},
		"a session":             {count(wire.HubStatus{Session: other}), 1},
		"from the caller":       {count(wire.HubStatus{Parent: d.claude.block}), 3},
		"from another pane":     {count(wire.HubStatus{Parent: d.other.block}), 1},
		"a pane without a run":  {count(wire.HubStatus{Parent: last}), 0},
		"a session without one": {count(wire.HubStatus{Session: "session:0"}), 0},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %d runs, want %d", what, got[0], got[1])
		}
	}

	// While Rex is gone, only the database knows the agent's tab.
	agent, err := d.h.talk.threads.MemberIn(t.Context(), d.claude.block)
	uiMust(t, err)
	d.h.mu.Lock()
	beside, err := d.h.list(talker{Caller: threads.Caller{Tab: agent.Tab}}, wire.HubStatus{})
	d.h.mu.Unlock()
	if err != nil || len(beside) != 3 {
		t.Errorf("without Rex: %d runs, %v", len(beside), err)
	}
}

func TestHubAgentJoins(t *testing.T) {
	for _, c := range []struct {
		mode string
		from string
		off  bool
		post string
	}{
		{mode: "interactive", from: "claude", post: "agent claude-1 ask: fix it [codex-2 delivered]"},
		{mode: "partner", from: "shell", post: "unknown ask: fix it [codex-2 delivered]"},
		{mode: "partner", from: "other", post: "agent codex-1 ask: fix it [api/codex-2 delivered]"},
		{mode: "partner", from: "claude", off: true},
	} {
		t.Run(fmt.Sprintf("%s from %s, off %v", c.mode, c.from, c.off), func(t *testing.T) {
			d := newHubTrial(t)
			from := map[string]talkPane{"claude": d.claude, "shell": d.shell, "other": d.other}[c.from]
			on := !c.off
			var run wire.HubStarted
			uiMust(t, d.asks(from, wire.MethodHubStart, wire.HubStart{
				Agent: "codex", Task: "fix it", Mode: c.mode, Parent: d.claude.block, Announce: &on,
			}, &run))
			if run.Name != "codex-2" || run.Note != "" {
				t.Errorf("the run is %+v", run)
			}
			if got := d.names(); got != "claude-1 here, codex-1 here, pi-1 here, codex-2 away" {
				t.Errorf("before the agent runs: %s", got)
			}
			d.mu.Lock()
			d.hub = true
			d.mu.Unlock()
			d.rex.SetProcess(run.BlockID, program(200, "raptorpack", "/src"))
			eventually(t, "the agent's name", func() bool { return strings.HasSuffix(d.names(), "codex-2 here") })

			var posts wire.TalkPosts
			uiMust(t, d.call(from, wire.MethodTalkRead, wire.TalkRead{JSON: true}, &posts))
			if got := talkLines(posts); got != c.post {
				t.Errorf("posted %q, want %q", got, c.post)
			}
			if waiting, err := d.threads.Waiting(t.Context(), time.Now()); err != nil || len(waiting) != 0 {
				t.Errorf("still to deliver: %+v, %v", waiting, err)
			}
		})
	}
}

func TestHubTaskNotPosted(t *testing.T) {
	d := newHubTrial(t)
	for range 20 {
		d.ask(d.claude, 0, "codex-1")
	}
	run := d.starts(wire.HubStart{Agent: "pi", Task: "fix it", Mode: "partner"})
	if !strings.Contains(run.Note, "isn't in the conversation: at most 20 requests") || run.Status != "running" || run.Name != "pi-2" {
		t.Errorf("the run is %+v", run)
	}
}

func TestHubEnds(t *testing.T) {
	for _, c := range []struct {
		status string
		code   int
		apps   int
	}{{"done", 0, 1}, {"failed", 3, 2}, {"timeout", 124, 1}, {"done", 0, 0}} {
		t.Run(fmt.Sprintf("%s with %d apps", c.status, c.apps), func(t *testing.T) {
			d := newHubTrial(t)
			for range c.apps {
				d.rex.AddApp()
			}
			run := d.starts(wire.HubStart{Agent: "codex", Task: "x"})
			d.file(d.p.HubAnswer(run.ID), "\x1b[1mthe answer\x1b[0m\n")
			// Rex keeps the pane of an agent that ends at once, which the daemon closes. One
			// that timed out is still saving its output.
			d.exits(run.ID, c.status, c.code)
			if c.status == "timeout" {
				d.wantStatus(run.ID, c.status)
				d.looked()
				if closed := d.closed(0); len(closed) != 0 {
					t.Errorf("closed %q", closed)
				}
				d.rex.ClosePane(run.BlockID)
			}
			got := d.wantStatus(run.ID, c.status)
			if *got.ExitCode != c.code || got.Finished == 0 || got.Layer != "closed" || got.State != "" {
				t.Errorf("the run is %+v", got)
			}
			if closed := d.closed(0); c.status != "timeout" && !slices.Equal(closed, []string{run.BlockID}) {
				t.Errorf("closed %q", closed)
			}
			if got.ResultFile != d.p.HubAnswer(run.ID) {
				t.Errorf("the whole answer is in %q", got.ResultFile)
			}
			if out := d.output(run.ID); out != "the answer" {
				t.Errorf("the output is %q", out)
			}
			time.Sleep(50 * time.Millisecond) // a few more looks
			if got, want := d.performed(), slices.Repeat([]string{"client.tab.unread " + d.claude.block}, c.apps); !slices.Equal(got, want) {
				t.Errorf("Rex.app got %q, want %q", got, want)
			}
			if panes := d.h.ui.panes(d.h.model.status().Rex.InstanceID); len(panes) != 0 {
				t.Errorf("ui.json has %+v", panes)
			}
		})
	}
}

// An agent that isn't installed, for which hub-exec writes these files.
func TestHubAgentNotInstalled(t *testing.T) {
	d := newHubTrial(t)
	run := d.starts(wire.HubStart{Agent: "codex", Task: "fix it", Mode: "interactive"})
	ended := d.waits(d.claude, wire.TalkWait{Requests: []int64{1}})
	d.file(d.p.HubErr(run.ID), "raptorpack: exec: \"codex\": executable file not found in $PATH\n")
	d.exits(run.ID, "failed", 127)
	if got := d.wantStatus(run.ID, "failed"); *got.ExitCode != 127 {
		t.Errorf("the run is %+v", got)
	}
	if out := d.output(run.ID); !strings.Contains(out, `"codex": executable file not found`) {
		t.Errorf("the output is %q", out)
	}
	if got := result(t, "the wait for its task", ended); got.err != nil || got.Ended != wire.TalkStopped {
		t.Errorf("the wait gives %+v", got)
	}
	if got := d.lines(d.claude, 1); !strings.Contains(got, "[codex-2 failed]\nraptorpack note: Request 1 failed") {
		t.Errorf("the thread is %s", got)
	}
	if got := d.names(); strings.Contains(got, "codex-2") {
		t.Errorf("still there: %s", got)
	}
}

func TestHubEndDuringStart(t *testing.T) {
	d := newHubTrial(t)
	d.rex.BeforeAnswer("session.new_layer", func() {
		open, err := d.h.runs.Open(context.Background())
		if err != nil || len(open) != 1 {
			t.Errorf("open runs: %+v, %v", open, err)
			return
		}
		_ = os.MkdirAll(d.p.Hub(), 0o700)
		_ = os.WriteFile(filepath.Join(d.p.Hub(), open[0].ID+".exit"), []byte("failed 2 5\n"), 0o600)
		for _, w := range sidecarWindows(t, d.rex) {
			for _, l := range w.Layers {
				if l.Kind == rex.LayerFloating {
					d.rex.ClosePane(l.Blocks[0].BlockID)
				}
			}
		}
	})
	run := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner"})
	if run.Status != "failed" || *run.ExitCode != 2 || run.Finished != 5 || run.Layer != "closed" {
		t.Errorf("the run is %+v", run)
	}
}

func TestHubNotOpened(t *testing.T) {
	d := newHubTrial(t)
	d.rex.Refuse("session.new_layer", d.h.model.status().Agents[0].SessionID, rex.CodeConflict)
	err := d.asks(d.claude, wire.MethodHubStart, wire.HubStart{Agent: "codex", Task: "x", Mode: "partner"}, nil)
	wantRefused(t, "a refused float", err, wire.CodeFailed, "the test refuses")
	all, err := d.h.runs.Beside(t.Context(), 0)
	if err != nil || len(all) != 1 || all[0].Status != hub.Failed || !strings.Contains(all[0].Error, "the test refuses") {
		t.Errorf("saved %+v, %v", all, err)
	}
	if got := d.names(); strings.Contains(got, "codex-2") || len(d.performed()) != 0 {
		t.Errorf("left: %s, %q", got, d.performed())
	}
}

func TestHubFloatClosed(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		d := newHubTrial(t)
		d.rex.AddApp()
		run := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "interactive"})
		if recorded {
			d.exits(run.ID, "stopped", 129)
		}
		d.rex.ClosePane(run.BlockID)
		got := d.wantStatus(run.ID, "stopped user")
		if got.Layer != "closed" || (got.ExitCode != nil) != recorded {
			t.Errorf("recorded %v: %+v", recorded, got)
		}
		eventually(t, "Rex stays", func() bool {
			d.mu.Lock()
			d.late += 5 * time.Second
			d.mu.Unlock()
			wake(d.h.woken)
			return !strings.Contains(d.names(), "codex-2")
		})
		if len(d.performed()) != 0 {
			t.Errorf("Rex.app got %q", d.performed())
		}
	}
}

func TestHubWithoutTheDaemon(t *testing.T) {
	d := newHubTrial(t)
	d.rex.AddApp()
	runs := map[string]wire.HubStarted{}
	for _, name := range []string{"done", "closed", "open"} {
		runs[name] = d.starts(wire.HubStart{Agent: "codex", Task: name, Mode: "partner"})
	}
	d.end()
	d.stop()

	d.exits(runs["done"].ID, "done", 0)
	d.rex.ClosePane(runs["done"].BlockID)
	d.rex.ClosePane(runs["closed"].BlockID)
	d.start()
	d.serve()
	d.wantStatus(runs["done"].ID, "done")
	d.wantStatus(runs["closed"].ID, "stopped user")
	if got := d.gets(runs["open"].ID); got.Status != "running" || got.BlockID != runs["open"].BlockID || got.Layer == "closed" {
		t.Errorf("the open one is %+v", got)
	}
	if got := d.performed(); !slices.Equal(got, []string{"client.tab.unread " + d.claude.block}) {
		t.Errorf("Rex.app got %q", got)
	}
	if n := len(d.rex.Calls("session.new_layer")); n != 3 {
		t.Errorf("the new daemon opened %d panes", n-3)
	}
}

// restarts has Rex bring the panes back, those of the runs with only a shell. What happens
// as it goes down is seen when it's back.
func (d *hubTrial) restarts(down func()) {
	d.t.Helper()
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	before := d.h.model.status().Rex.InstanceID
	for block := range d.h.ui.panes(before) {
		if d.h.model.tab(block).id != "" {
			d.rex.SetProcess(block, program(1, "-zsh", "/"))
		}
	}
	if down != nil {
		down()
	}
	d.rex.Restart()
	eventually(d.t, "the restart", func() bool {
		now := d.h.model.status().Rex
		return now.Connected && now.InstanceID != before
	})
}

// again waits until a partner runs in this Rex Server.
func (d *hubTrial) again(id string) hub.Run {
	d.t.Helper()
	var run hub.Run
	eventually(d.t, "the partner "+id, func() bool {
		var err error
		run, err = d.h.runs.Get(d.t.Context(), id)
		uiMust(d.t, err)
		return run.Status == hub.Running && run.Instance == d.h.model.status().Rex.InstanceID
	})
	return run
}

// opens are the command lines that a run was opened with so far, after some more looks.
func (d *hubTrial) opens(id string) []string {
	d.t.Helper()
	time.Sleep(50 * time.Millisecond)
	var all []string
	for _, c := range d.rex.Calls("session.new_layer") {
		var p struct {
			Layout struct {
				Block struct {
					Options struct {
						Command []string `json:"command"`
					} `json:"options"`
				} `json:"block"`
			} `json:"layout"`
		}
		uiMust(d.t, json.Unmarshal(c.Payload, &p))
		if line := p.Layout.Block.Options.Command[3]; strings.Contains(line, "'"+id+"'") {
			_, rest, _ := strings.Cut(line, "'"+id+"' ")
			all = append(all, rest)
		}
	}
	return all
}

// closed are the panes that the daemon closed after the first ones.
func (d *hubTrial) closed(after int) []string {
	var all []string
	for _, c := range d.rex.Calls("block.close")[after:] {
		all = append(all, c.BlockID)
	}
	return all
}

// closedSince tells whether these panes were closed, after the first ones.
func (d *hubTrial) closedSince(after int, blocks ...string) bool {
	closed := d.closed(after)
	return !slices.ContainsFunc(blocks, func(b string) bool { return !slices.Contains(closed, b) })
}

func (d *hubTrial) resumes(session string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.saved = session
}

func (d *hubTrial) wantResume(id, want string) {
	d.t.Helper()
	eventually(d.t, "the session "+want, func() bool {
		run, err := d.h.runs.Get(d.t.Context(), id)
		uiMust(d.t, err)
		return run.Resume == want
	})
}

func TestHubAfterARexRestart(t *testing.T) {
	d := newHubTrial(t)
	d.rex.AddApp()
	partner := func(task string) wire.HubStarted {
		return d.starts(wire.HubStart{Agent: "pi", Task: task, Mode: "partner", Model: "m", Args: "--x y"})
	}
	resumed := d.starts(wire.HubStart{Agent: "codex", Task: "Fix it", Mode: "partner", Model: "m", Args: "--x y"})
	d.resumes("t1")
	d.agentIn(resumed.BlockID, "idle")
	d.wantResume(resumed.ID, `["codex","resume","--no-daemon","t1"]`)
	eventually(t, "the agent's name", func() bool { return strings.Contains(d.names(), "codex-2 here") })
	request := d.ask(d.claude, 0, "codex-2")

	fresh := partner("Look around")
	closed := partner("closed before")
	d.rex.ClosePane(closed.BlockID)
	d.wantStatus(closed.ID, "stopped user")
	eventually(t, "Rex stays", func() bool {
		d.mu.Lock()
		d.late += 5 * time.Second
		d.mu.Unlock()
		wake(d.h.woken)
		return !strings.Contains(d.names(), "pi-3")
	})
	closing := partner("closed by the end of Rex")
	d.rex.ClosePane(closing.BlockID)
	d.wantStatus(closing.ID, "stopped user")
	stopped := partner("stopped")
	uiMust(t, d.asks(d.claude, wire.MethodHubStop, wire.HubStop{ID: stopped.ID}, nil))
	done := partner("done")
	interactive := d.starts(wire.HubStart{Agent: "pi", Task: "x", Mode: "interactive"})

	closes := len(d.rex.Calls("block.close"))
	d.restarts(func() {
		d.exits(resumed.ID, "stopped", 129)
		d.file(filepath.Join(d.p.Hub(), "."+resumed.ID+".exit.tmp"), "")
		d.exits(done.ID, "done", 0)
	})
	prompt := func(task, name string) string {
		return "'" + strings.ReplaceAll(hub.FirstPrompt(task, name, "/bin/raptorpack"), "'", `'\''`) + "'"
	}
	for _, c := range []struct {
		run   wire.HubStarted
		name  string
		agent string
	}{
		{resumed, "codex-2", "'0' 'Hub: codex · Fix it' '--' 'codex' 'resume' '--no-daemon' 't1' '--x' 'y'"},
		{fresh, "pi-2", "'0' 'Hub: pi · Look around' '--' 'pi' '--model' 'm' '--x' 'y' " + prompt("Look around", "pi-2")},
		{closing, "pi-4", "'0' 'Hub: pi · closed by the end of Rex' '--' 'pi' '--model' 'm' '--x' 'y' " + prompt("closed by the end of Rex", "pi-4")},
	} {
		run := d.again(c.run.ID)
		if run.Name != c.name || run.Block == c.run.BlockID || run.Ended != 0 || run.StoppedBy != "" || run.Error != "" || run.ExitCode != nil {
			t.Errorf("%s is %+v", c.name, run)
		}
		if got, want := d.opens(run.ID), "'partner' '"+c.run.Folder+"' "+c.agent; len(got) != 2 || got[1] != want {
			t.Errorf("%s was opened with\n%s\nwant last\n%s", c.name, strings.Join(got, "\n"), want)
		}
		if got := d.gets(run.ID); got.Layer != "minimized" || got.TabID != d.tab || got.Started != c.run.Started {
			t.Errorf("%s is shown as %+v", c.name, got)
		}
		if !strings.Contains(d.names(), c.name+" away") {
			t.Errorf("%s isn't waited for: %s", c.name, d.names())
		}
	}
	for what, run := range map[string]wire.HubStarted{
		"stopped user": closed, "stopped hub": stopped, "done": done, "stopped rex": interactive,
	} {
		d.wantStatus(run.ID, what)
		if got := d.opens(run.ID); len(got) != 1 {
			t.Errorf("%s was opened %d times", what, len(got))
		}
	}
	if files, err := filepath.Glob(filepath.Join(d.p.Hub(), "*"+resumed.ID+".exit*")); err != nil || len(files) != 0 {
		t.Errorf("the record before is still there: %q, %v", files, err)
	}
	// The restored shells of the open runs; done's went from ui.json with its end.
	eventually(t, "the restored shells closed", func() bool {
		return d.closedSince(closes, resumed.BlockID, fresh.BlockID, interactive.BlockID)
	})
	for _, block := range d.closed(closes) {
		if !slices.Contains([]string{resumed.BlockID, fresh.BlockID, interactive.BlockID, done.BlockID}, block) {
			t.Errorf("closed %s", block)
		}
	}
	block := d.again(resumed.ID).Block
	d.agentIn(block, "idle")
	eventually(t, "its name again", func() bool {
		m, err := d.threads.MemberIn(t.Context(), block)
		uiMust(t, err)
		return m.Name == "codex-2" && m.Role == threads.Partner
	})
	if got := d.lines(d.claude, request.Thread); !strings.HasPrefix(got, "agent claude-1 ask: why? [codex-2 pending]") {
		t.Errorf("the request is gone: %s", got)
	}
	d.exits(resumed.ID, "failed", 3)
	if got := d.wantStatus(resumed.ID, "failed"); *got.ExitCode != 3 {
		t.Errorf("the end of the new attempt is %+v", got)
	}
}

func TestHubPartnerWithoutASessionAnswersItsTask(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("idle")
	eventually(t, "the agent's name", func() bool { return strings.Contains(d.names(), "codex-2 here") })
	d.restarts(nil)
	block := d.again(run.ID).Block
	d.agentIn(block, "idle")
	eventually(t, "its name again", func() bool { return strings.Contains(d.names(), "codex-2 here") })

	tab, err := d.threads.TabOf(t.Context(), d.tab)
	uiMust(t, err)
	open, err := d.threads.OpenRequests(t.Context(), tab.ID)
	uiMust(t, err)
	if len(open) != 1 || open[0].State != threads.Delivered {
		t.Fatalf("the open requests are %+v", open)
	}
	d.answers(talkPane{block, 201}, open[0].ID, "done")
	if got := d.lines(d.claude, open[0].Thread); !strings.HasPrefix(got, "agent claude-1 ask: x [codex-2 answered]") ||
		!strings.HasSuffix(got, "agent codex-2 answer: done") {
		t.Errorf("the thread is\n%s", got)
	}
}

func TestHubSessionOfAPartner(t *testing.T) {
	d := newHubTrial(t)
	d.resumes("t1")
	run := d.partner("idle")
	d.wantResume(run.ID, `["codex","resume","--no-daemon","t1"]`)
	d.resumes("t2")
	d.wantResume(run.ID, `["codex","resume","--no-daemon","t2"]`)
	d.resumes("") // as Grok's for a while, when another pane may have its chat
	uiMust(t, d.h.remember())
	d.wantResume(run.ID, `["codex","resume","--no-daemon","t2"]`)
}

// Whatever becomes of the new pane, there is at most one in each Rex Server.
func TestHubPartnerComesBackOnce(t *testing.T) {
	t.Run("no answer", func(t *testing.T) {
		d := newHubTrial(t)
		run := d.partner("")
		d.end()
		d.limit = 200 * time.Millisecond
		d.serve()
		answer := make(chan struct{})
		d.restarts(func() { d.rex.BeforeAnswer("session.new_layer", func() { <-answer }) })
		eventually(t, "the second pane", func() bool { return len(d.opens(run.ID)) == 2 })
		d.gets(run.ID) // waits until the daemon has given up
		close(answer)
		d.end()
		d.serve()
		if got := d.gets(run.ID); got.Status != "stopped" || !strings.Contains(got.Error, "look for its float") || got.Layer != "closed" {
			t.Errorf("the run is %+v", got)
		}
		if n := len(d.opens(run.ID)); n != 2 {
			t.Errorf("opened %d times", n)
		}
		if !strings.Contains(d.names(), "codex-2 away") {
			t.Errorf("its name is gone: %s", d.names())
		}
		d.restarts(nil)
		if again := d.again(run.ID); again.Error != "" || len(d.opens(run.ID)) != 3 {
			t.Errorf("after the next restart: %+v", again)
		}
	})
	t.Run("Rex restarts again", func(t *testing.T) {
		d := newHubTrial(t)
		run := d.partner("")
		d.restarts(func() { d.rex.BeforeAnswer("session.new_layer", d.rex.Restart) })
		eventually(t, "the third pane", func() bool { return len(d.opens(run.ID)) == 3 })
		d.again(run.ID)
		if n := len(d.opens(run.ID)); n != 3 {
			t.Errorf("opened %d times", n)
		}
	})
	t.Run("the daemon ends meanwhile", func(t *testing.T) {
		d := newHubTrial(t)
		run := d.partner("")
		ended := make(chan struct{})
		d.restarts(func() { d.rex.BeforeAnswer("session.new_layer", func() { d.end(); close(ended) }) })
		result(t, "the daemon's end", ended)
		d.stop()
		d.start()
		d.serve()
		d.wantStatus(run.ID, "stopped rex")
		if n := len(d.opens(run.ID)); n != 2 {
			t.Errorf("opened %d times", n)
		}
	})
	t.Run("the daemon was down", func(t *testing.T) {
		d := newHubTrial(t)
		run := d.partner("")
		for range 2 {
			d.end()
			d.stop()
			if len(d.opens(run.ID)) == 1 {
				d.rex.Restart()
			}
			d.start()
			d.serve()
			d.again(run.ID)
		}
		if n := len(d.opens(run.ID)); n != 2 {
			t.Errorf("opened %d times", n)
		}
	})
	t.Run("refused", func(t *testing.T) {
		d := newHubTrial(t)
		run := d.partner("")
		d.restarts(func() { d.rex.Refuse("session.new_layer", run.SessionID, rex.CodeConflict) })
		if got := d.wantStatus(run.ID, "failed"); !strings.Contains(got.Error, "the test refuses") || len(d.opens(run.ID)) != 2 {
			t.Errorf("opened %d times: %+v", len(d.opens(run.ID)), got)
		}
		if strings.Contains(d.names(), "codex-2") {
			t.Errorf("still there: %s", d.names())
		}
	})
}

func TestHubPartnerWaitsForItsTab(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("")
	d.restarts(func() { d.rex.RemoveSession(run.SessionID) })
	eventually(t, "its end", func() bool {
		saved, err := d.h.runs.Get(t.Context(), run.ID)
		uiMust(t, err)
		return saved.StoppedBy == hub.ByRex
	})
	if n := len(d.opens(run.ID)); n != 1 {
		t.Errorf("opened %d times without its tab", n)
	}
	d.rex.Refuse("session.view", run.SessionID, rex.CodeConflict)
	d.rex.ReopenSession(run.SessionID, "work")
	tab, _ := d.rex.AddTab(run.SessionID, "api")
	if n := len(d.opens(run.ID)); n != 1 {
		t.Errorf("opened %d times while Rex doesn't show the tab", n)
	}
	d.rex.Refuse("session.view", run.SessionID, "")
	if got := d.again(run.ID); got.Window != tab || got.Name != run.Name || len(d.opens(run.ID)) != 2 {
		t.Errorf("the partner is %+v", got)
	}
}

func TestHubDockedPartnerComesBack(t *testing.T) {
	for _, gone := range []bool{false, true} { // the opener's pane
		d := newHubTrial(t)
		run := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner", Parent: d.codex.block})
		uiMust(t, d.asks(d.claude, wire.MethodHubDock, wire.HubDock{ID: run.ID, Side: "left", Share: 30}, nil))
		before, anchor := len(d.moves()), d.codex.block
		d.restarts(func() {
			if gone {
				d.rex.ClosePane(d.codex.block)
				anchor = d.claude.block
			}
		})
		d.again(run.ID)
		eventually(t, "its share", func() bool { return len(d.moves()) == before+4 })
		got := d.gets(run.ID)
		if got.Layer != "docked" || got.DockSide != "left" || got.DockShare != 30 {
			t.Errorf("the run is %+v", got)
		}
		moves := d.moves()[before:]
		if want := []string{
			fmt.Sprintf(`move_block {"anchor_block_id":%q,"block_id":%q,"direction":"horizontal","ratio":0.3,"side":"before"}`, anchor, got.BlockID),
			fmt.Sprintf(`resize_pane {"after_block_id":%q,"before_block_id":%q,"direction":"horizontal","ratio":0.3}`, anchor, got.BlockID),
		}; !slices.Equal(moves[2:], want) || !strings.Contains(moves[0], `"minimized"`) || !strings.Contains(moves[1], `"normal"`) {
			t.Errorf("Rex got\n%s", strings.Join(moves, "\n"))
		}
	}
}

func TestHubMovedPartnerComesBack(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("idle")
	web := d.h.model.tab(d.other.block).id
	d.rex.MovePane(run.BlockID, web)
	eventually(t, "the other tab", func() bool { return d.gets(run.ID).TabID == web })
	eventually(t, "its name there", func() bool {
		saved, err := d.h.runs.Get(t.Context(), run.ID)
		uiMust(t, err)
		return saved.Window == web
	})
	d.restarts(nil)
	if got := d.again(run.ID); got.Window != web || got.Name != "codex-2" {
		t.Errorf("the partner is %+v", got)
	}
}

// looked lets the Hub look a few more times.
func (d *hubTrial) looked() {
	for range 5 {
		wake(d.h.woken)
		time.Sleep(20 * time.Millisecond)
	}
}

// wantClosed waits until the daemon closed these panes after the first ones.
func (d *hubTrial) wantClosed(after int, blocks ...string) {
	d.t.Helper()
	eventually(d.t, "closed "+strings.Join(blocks, ", "), func() bool {
		wake(d.h.woken)
		return d.closedSince(after, blocks...)
	})
}

func TestHubRestoredShellsClose(t *testing.T) {
	d := newHubTrial(t)
	docked := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner", Parent: d.codex.block})
	uiMust(t, d.asks(d.claude, wire.MethodHubDock, wire.HubDock{ID: docked.ID, Side: "left", Share: 30}, nil))
	minimized := d.starts(wire.HubStart{Agent: "pi", Task: "y", Mode: "partner"})
	interactive := d.starts(wire.HubStart{Agent: "pi", Task: "z", Mode: "interactive"})
	busy := d.starts(wire.HubStart{Agent: "pi", Task: "busy", Mode: "interactive"})
	renamed := d.starts(wire.HubStart{Agent: "pi", Task: "renamed", Mode: "interactive"})
	gone := d.starts(wire.HubStart{Agent: "pi", Task: "gone", Mode: "interactive"})
	d.rex.ClosePane(gone.BlockID)
	d.wantStatus(gone.ID, "stopped user")

	closes := len(d.rex.Calls("block.close"))
	d.restarts(func() {
		d.rex.SetProcess(busy.BlockID, program(7, "vim", "/"))
		d.rex.LabelPane(renamed.BlockID, "Hub: pi · something else")
	})
	d.again(docked.ID)
	d.again(minimized.ID)
	d.wantClosed(closes, docked.BlockID, minimized.BlockID, interactive.BlockID)
	d.looked()
	if got := d.closed(closes); len(got) != 3 {
		t.Errorf("closed %v", got)
	}
	eventually(t, "the partner docked", func() bool { return d.gets(docked.ID).Layer == "docked" })
	if got := d.gets(minimized.ID); got.Layer != "minimized" || got.BlockID == minimized.BlockID {
		t.Errorf("the minimized partner is %+v", got)
	}
	for run, n := range map[string]int{docked.ID: 2, minimized.ID: 2, interactive.ID: 1} {
		if got := d.opens(run); len(got) != n {
			t.Errorf("%s was opened %d times", run, len(got))
		}
	}
	d.wantStatus(interactive.ID, "stopped rex")
}

func TestHubRestoredShellWaits(t *testing.T) {
	d := newHubTrial(t)
	late := d.starts(wire.HubStart{Agent: "pi", Task: "late", Mode: "interactive"})
	never := d.starts(wire.HubStart{Agent: "pi", Task: "never", Mode: "interactive"})
	starting := rex.Process{Foreground: &rex.Proc{PID: 9, Name: "login", Argv0: "login"}}

	closes := len(d.rex.Calls("block.close"))
	d.restarts(func() {
		d.rex.SetProcess(late.BlockID, starting)
		d.rex.SetProcess(never.BlockID, starting)
	})
	d.wantStatus(late.ID, "stopped rex")
	d.looked()
	if got := d.closed(closes); len(got) != 0 {
		t.Errorf("closed %v while its shell starts", got)
	}
	d.rex.SetProcess(late.BlockID, program(1, "-zsh", "/"))
	d.wantClosed(closes, late.BlockID)

	d.mu.Lock()
	d.late += restoreWait + time.Second
	d.mu.Unlock()
	d.looked()
	d.rex.SetProcess(never.BlockID, program(1, "-zsh", "/"))
	d.looked()
	if got := d.closed(closes); len(got) != 1 {
		t.Errorf("closed %v", got)
	}
}

// With no run left to watch, the Hub still looks again while a restored shell starts.
func TestHubRestoredShellWaitsWithoutRuns(t *testing.T) {
	d := newHubTrial(t)
	session := d.model.status().Agents[0].SessionID
	tab, block := d.rex.AddTab(session, "old")
	d.rex.AddSplit(block)
	d.rex.LabelPane(block, "Hub: pi · old")
	uiMust(t, d.h.ui.addPane(d.h.model.status().Rex.InstanceID, block, uiPane{Session: session, Tab: tab, Label: "Hub: pi · old"}))
	eventually(t, "the pane", func() bool { return d.h.model.tab(block).id != "" })

	closes := len(d.rex.Calls("block.close"))
	d.api.mu.Lock()
	d.api.lose["process"] = true // what the pane runs isn't known yet, with nothing else that changes
	d.api.mu.Unlock()
	d.restarts(nil)
	time.Sleep(50 * time.Millisecond)
	d.api.mu.Lock()
	delete(d.api.lose, "process")
	d.api.mu.Unlock()
	eventually(t, "closed "+block, func() bool { return d.closedSince(closes, block) })
}

// Only panes of the Rex Server before are closed, even with a block ID of one of them.
func TestHubRestoredShellOfThisRexServer(t *testing.T) {
	d := newHubTrial(t)
	run := d.starts(wire.HubStart{Agent: "pi", Task: "x", Mode: "interactive"})
	closes := len(d.rex.Calls("block.close"))
	func() {
		d.h.mu.Lock()
		defer d.h.mu.Unlock()
		before := d.h.model.status().Rex.InstanceID
		pane := d.h.ui.panes(before)[run.BlockID]
		d.rex.SetProcess(run.BlockID, program(1, "-zsh", "/"))
		d.rex.Restart()
		eventually(t, "the restart", func() bool {
			now := d.h.model.status().Rex
			return now.Connected && now.InstanceID != before
		})
		uiMust(t, d.h.ui.addPane(d.h.model.status().Rex.InstanceID, run.BlockID, pane))
	}()
	d.wantStatus(run.ID, "stopped rex")
	d.looked()
	d.end()
	d.serve()
	d.looked()
	if got := d.closed(closes); len(got) != 0 {
		t.Errorf("closed %v", got)
	}
}

func TestHubRestoredShellLastInItsTab(t *testing.T) {
	d := newHubTrial(t)
	run := d.starts(wire.HubStart{Agent: "pi", Task: "x"})
	session := run.SessionID
	tabs := map[string]string{}
	var lone, split string
	tabs["lone"], lone = d.rex.AddTab(session, "lone")
	tabs["two"], split = d.rex.AddTab(session, "two")
	d.rex.AddSplit(split)
	instance := d.h.model.status().Rex.InstanceID
	for block, tab := range map[string]string{lone: tabs["lone"], split: tabs["two"]} {
		d.rex.LabelPane(block, "Hub: pi · old")
		uiMust(t, d.h.ui.addPane(instance, block, uiPane{Session: session, Tab: tab, Label: "Hub: pi · old"}))
		eventually(t, "the pane", func() bool { return d.h.model.tab(block).id != "" })
	}

	closes := len(d.rex.Calls("block.close"))
	d.restarts(nil)
	d.wantClosed(closes, split, run.BlockID)
	d.looked()
	if got := d.closed(closes); len(got) != 2 {
		t.Errorf("closed %v", got)
	}
}

// Of two restored Hub panes that are all its tab tiles, the last one stays.
func TestHubRestoredShellsLastTwoInItsTab(t *testing.T) {
	d := newHubTrial(t)
	session := d.model.status().Agents[0].SessionID
	tab, first := d.rex.AddTab(session, "two")
	second := d.rex.AddSplit(first)
	instance := d.h.model.status().Rex.InstanceID
	for _, block := range []string{first, second} {
		d.rex.LabelPane(block, "Hub: pi · old")
		uiMust(t, d.h.ui.addPane(instance, block, uiPane{Session: session, Tab: tab, Label: "Hub: pi · old"}))
		eventually(t, "the pane", func() bool { return d.h.model.tab(block).id != "" })
	}

	closes := len(d.rex.Calls("block.close"))
	d.restarts(nil)
	eventually(t, "a pane closed", func() bool {
		wake(d.h.woken)
		return len(d.closed(closes)) > 0
	})
	d.looked()
	if got := d.closed(closes); len(got) != 1 {
		t.Errorf("closed %v", got)
	}
}

// A run that ended before this daemon can mark its tab only once Rex is there.
func TestHubWaitsForRex(t *testing.T) {
	d := newHubTrial(t)
	d.rex.AddApp()
	run := d.starts(wire.HubStart{Agent: "codex", Task: "x"})
	d.end()
	d.stop()
	d.exits(run.ID, "done", 0)
	answer := make(chan struct{})
	d.rex.BeforeAnswer("session.bootstrap", func() { <-answer })
	d.start()
	d.serve()
	time.Sleep(50 * time.Millisecond)
	if saved, err := d.h.runs.Get(t.Context(), run.ID); err != nil || saved.Status != hub.Running {
		t.Errorf("ended without Rex: %+v, %v", saved, err)
	}
	close(answer)
	d.wantStatus(run.ID, "done")
	if got := d.performed(); !slices.Equal(got, []string{"client.tab.unread " + d.claude.block}) {
		t.Errorf("Rex.app got %q", got)
	}
}

func TestHubStop(t *testing.T) {
	for _, c := range []struct {
		name    string
		focused bool // the run's pane
		returns bool // Rex gives the focus back by itself
		want    []string
	}{
		{"behind", false, false, nil},
		{"in front", true, false, []string{"client.navigate.back"}},
		{"in front, with the focus back", true, true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newHubTrial(t)
			d.rex.AddApp()
			d.rex.AddApp()
			run := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner"})
			// The fake gives the focus to the pane that had it before.
			d.rex.Focus(d.shell.block)
			if c.returns {
				d.rex.Focus(d.claude.block)
			}
			if c.focused {
				d.rex.Focus(run.BlockID)
			}
			var got wire.HubRun
			uiMust(t, d.asks(d.claude, wire.MethodHubStop, wire.HubStop{ID: run.ID}, &got))
			if got.Status != "stopped" || got.StoppedBy != "hub" || got.Layer != "closed" || got.Finished == 0 {
				t.Errorf("the run is %+v", got)
			}
			if n := len(d.rex.Calls("block.close")); n != 1 {
				t.Errorf("closed %d times", n)
			}
			if got := d.performed(); !slices.Equal(got, c.want) {
				t.Errorf("Rex.app got %q, want %q", got, c.want)
			}
			if strings.Contains(d.names(), "codex-2") {
				t.Errorf("still there: %s", d.names())
			}
			if panes := d.h.ui.panes(d.h.model.status().Rex.InstanceID); len(panes) != 0 {
				t.Errorf("ui.json has %+v", panes)
			}
		})
	}
}

func TestHubNotStopped(t *testing.T) {
	d := newHubTrial(t)
	run := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner"})
	d.rex.Refuse("block.close", run.BlockID, rex.CodeConflict)
	wantRefused(t, "a refused close", d.asks(d.claude, wire.MethodHubStop, wire.HubStop{ID: run.ID}, nil), wire.CodeFailed, "didn't close")
	if got := d.gets(run.ID); got.Status != "running" || got.StoppedBy != "" {
		t.Errorf("the run is %+v", got)
	}
}

// The pane of a partner can come back with only a shell after a restart of Rex, which
// its entry in ui.json has closed then.
func TestHubStopKeepsAClosedPane(t *testing.T) {
	d := newHubTrial(t)
	run := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner"})
	d.rex.ClosePane(run.BlockID)
	d.wantStatus(run.ID, "stopped user")
	uiMust(t, d.asks(d.claude, wire.MethodHubStop, wire.HubStop{ID: run.ID}, nil))
	d.wantStatus(run.ID, "stopped hub")
	if _, kept := d.h.ui.panes(d.h.model.status().Rex.InstanceID)[run.BlockID]; !kept {
		t.Error("ui.json has lost the pane")
	}
}

func TestHubRead(t *testing.T) {
	d := newHubTrial(t)
	run := d.starts(wire.HubStart{Agent: "codex", Task: "x"})
	d.rex.SetStatus(run.BlockID, rex.StatusRecord{State: "blocked", Kind: "permission", Msg: "may I?"})
	d.rex.SetScreen(run.BlockID, "one\n\x1b[1mtwo\x1b[0m\nthree\n\n")
	var out wire.HubOutput
	uiMust(t, d.asks(d.claude, wire.MethodHubRead, wire.HubRead{ID: run.ID, Lines: 2}, &out))
	if out.Output != "two\nthree" || out.State != "blocked" || out.Kind != "permission" || out.Msg != "may I?" {
		t.Errorf("the pane gives %+v", out)
	}

	d.api.mu.Lock()
	d.api.screen, d.api.calls = strings.Repeat("a line\n", 20_000)+"the end\n", nil
	d.api.mu.Unlock()
	if got := d.output(run.ID); got != strings.Repeat("a line\n", hubLines-1)+"the end" {
		t.Errorf("a long text gives %d bytes: %.50q", len(got), got)
	}
	if want := []string{
		`format {"max_bytes":65536,"trim":true,"unwrap":true}`, fmt.Sprintf(`blob_read {"id":"s5","max_bytes":65536,"offset":%d}`, 140_008-hub.ScreenSize),
	}; !slices.Equal(d.api.calls, want) {
		t.Errorf("asked %q, want %q", d.api.calls, want)
	}
	d.api.mu.Lock()
	d.api.screen = ""
	d.api.mu.Unlock()

	wantRefused(t, "fewer than no lines", d.asks(d.claude, wire.MethodHubRead, wire.HubRead{ID: run.ID, Lines: -1}, nil), wire.CodeBadParams, "")
	d.rex.Refuse("format", run.BlockID, rex.CodeConflict)
	wantRefused(t, "a pane that can't be read", d.asks(d.claude, wire.MethodHubRead, wire.HubRead{ID: run.ID}, nil), wire.CodeFailed, "wasn't read")
	// Ended, with the pane still there.
	d.file(d.p.HubErr(run.ID), "it broke\n")
	d.exits(run.ID, "failed", 1)
	if got := d.output(run.ID); got != "it broke" {
		t.Errorf("a failed run gives %q", got)
	}
}

func TestHubMovedPane(t *testing.T) {
	d := newHubTrial(t)
	run := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner"})
	if got := d.gets(run.ID); got.Layer != "minimized" {
		t.Errorf("at first: %+v", got)
	}
	d.api.mu.Lock()
	clear(d.api.hidden)
	d.api.mu.Unlock()
	if got := d.gets(run.ID); got.Layer != "normal" {
		t.Errorf("shown: %+v", got)
	}
	web := d.h.model.tab(d.other.block).id
	d.rex.MovePane(run.BlockID, web)
	if got := d.gets(run.ID); got.Layer != "docked" || got.TabID != web || got.Status != "running" {
		t.Errorf("docked in another tab: %+v", got)
	}
}

func TestHubWithoutRex(t *testing.T) {
	p := isolate(t)
	ended := start(t, p, "1", false)
	c := hook(t, p.Socket(), "")
	var found wire.HubRuns
	uiMust(t, c.Call(testContext(t), wire.MethodHubStatus, nil, &found))
	if found.Runs == nil || len(found.Runs) != 0 {
		t.Errorf("the runs are %+v", found)
	}
	wantRefused(t, "a start", c.Call(testContext(t), wire.MethodHubStart, wire.HubStart{Agent: "pi", Task: "x"}, nil), wire.CodeFailed, errNoRex.Error())
	uiMust(t, stopped(t, p), result(t, "the daemon's end", ended))
	if log := readLog(t, p); strings.Contains(log, "Hub runs") {
		t.Errorf("logged: %s", log)
	}
}

// partner starts a Codex partner, whose agent runs when the state isn't empty.
func (d *hubTrial) partner(state string) wire.HubStarted {
	d.t.Helper()
	run := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner"})
	if state != "" {
		d.agentIn(run.BlockID, state)
	}
	return run
}

// agentIn has Codex run in a run's pane.
func (d *hubTrial) agentIn(block, state string) {
	d.t.Helper()
	d.mu.Lock()
	d.hub = true
	d.mu.Unlock()
	d.rex.SetProcess(block, d.front)
	d.rex.SetTitle(block, "its title")
	d.rex.SetStatus(block, rex.StatusRecord{State: state})
	eventually(d.t, "the agent", func() bool {
		return slices.ContainsFunc(d.h.model.status().Agents, func(a wire.AgentPane) bool {
			return a.BlockID == block && a.PID == 201 && a.Title == "its title"
		})
	})
}

func (d *hubTrial) says(state agent.State) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.own = state
}

// typed lists what a pane got: a pasted text or a key.
func (d *hubTrial) typed(block string) []string {
	d.t.Helper()
	var all []string
	for _, c := range d.rex.Calls("input") {
		var p struct{ Parts []struct{ Paste, Key string } }
		uiMust(d.t, json.Unmarshal(c.Payload, &p))
		if c.BlockID != block || len(p.Parts) != 1 {
			d.t.Errorf("%s got %s", c.BlockID, c.Payload)
			continue
		}
		all = append(all, p.Parts[0].Paste+p.Parts[0].Key)
	}
	return all
}

func TestHubSend(t *testing.T) {
	for _, c := range []struct {
		name, message, want string
	}{
		{"a line", "do it", "do it"},
		{"lines", "\none\r\n\ttwo\rthree\n", "one\n\ttwo\nthree"},
		{"keys", "a\x1b[201~\x03b\x1b[1mc\u009bd\x00", "abcd"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newHubTrial(t)
			run := d.partner("working")
			d.rex.Focus(run.BlockID)
			var sent wire.HubSent
			uiMust(t, d.asks(d.shell, wire.MethodHubSend, wire.HubSend{ID: run.ID, Message: c.message}, &sent))
			if got := d.typed(run.BlockID); !slices.Equal(got, []string{c.want, "enter"}) {
				t.Errorf("typed %q", got)
			}
			if !sent.Sent || sent.ID != run.ID || sent.Status != "running" || sent.State != "working" {
				t.Errorf("the answer is %+v", sent)
			}
		})
	}
}

func TestHubSendWithoutInput(t *testing.T) {
	const cantType = "Rex Server 1.0.1 can't type into panes, which this needs: update Rex Server to 1.1 or later"
	t.Run("its help says so", func(t *testing.T) {
		d := newHubTrial(t)
		run := d.partner("idle")
		d.rex.BeRex101()
		d.rex.DropConnections()
		eventually(t, "Rex Server 1.0.1", func() bool {
			return d.model.status().Rex.Version == "1.0.1" && d.h.model.connection().State().NoInput
		})
		err := d.asks(d.claude, wire.MethodHubSend, wire.HubSend{ID: run.ID, Message: "x"}, nil)
		wantRefused(t, "the message", err, wire.CodeFailed, cantType)
		if strings.Contains(err.Error(), "typed:") {
			t.Errorf("not at once: %v", err)
		}
		if got := d.typed(run.BlockID); len(got) != 0 {
			t.Errorf("typed %q", got)
		}
	})
	t.Run("only its answer says so", func(t *testing.T) {
		d := newHubTrial(t)
		run := d.partner("idle")
		d.rex.Refuse("input", run.BlockID, rex.CodeMethodNotFound)
		err := d.asks(d.claude, wire.MethodHubSend, wire.HubSend{ID: run.ID, Message: "x"}, nil)
		wantRefused(t, "the message", err, wire.CodeFailed, "can't type into panes, which this needs: update Rex Server to 1.1 or later")
	})
}

// Only the agent's files tell its state here, and they are found by its folder.
func TestHubSendUnderLogin(t *testing.T) {
	d := newHubTrial(t)
	d.underLogin()
	run := d.partner("idle")
	d.rex.SetStatus(run.BlockID)
	send := wire.HubSend{ID: run.ID, Message: "x"}
	d.says(agent.Blocked)
	wantRefused(t, "a question", d.asks(d.claude, wire.MethodHubSend, send, nil), wire.CodeFailed, "waits for the user")
	d.says(agent.Idle)
	uiMust(t, d.asks(d.claude, wire.MethodHubSend, send, nil))
	if got := d.typed(run.BlockID); !slices.Equal(got, []string{"x", "enter"}) {
		t.Errorf("typed %q", got)
	}
	d.mu.Lock()
	d.hub = false
	d.mu.Unlock()
	wantRefused(t, "no agent", d.asks(d.claude, wire.MethodHubSend, send, nil), wire.CodeFailed, "isn't in front")
}

func TestHubStartedByAHubAgent(t *testing.T) {
	d := newHubTrial(t)
	d.underLogin()
	parent := d.partner("idle")
	if run := d.starts(wire.HubStart{Agent: "pi", Task: "x", Parent: parent.BlockID}); run.Folder != hubFolder || run.Parent != parent.BlockID {
		t.Errorf("the run is %+v", run)
	}
}

func TestHubSendWaitsBeforeEnter(t *testing.T) {
	d := newHubTrial(t)
	if d.h.pause = 100 * time.Millisecond; newHubs(t.Context(), d.talk, d.p, nil).pause != 500*time.Millisecond {
		t.Error("Enter doesn't come 0.5 s later")
	}
	run := d.partner("idle")
	var at [2]time.Time
	// A second sender, who comes after the first one's paste, has to wait for its Enter.
	second := make(chan error, 1)
	d.rex.BeforeAnswer("input", func() {
		at[0] = time.Now()
		d.rex.BeforeAnswer("input", func() { at[1] = time.Now() })
		go func() {
			c, err := wire.Dial(context.Background(), d.socket, wire.Hello{Version: "1", Role: "hook", Block: d.claude.block})
			if err == nil {
				defer c.Close()
				err = c.Call(context.Background(), wire.MethodHubSend, wire.HubSend{ID: run.ID, Message: "two"}, nil)
			}
			second <- err
		}()
	})
	uiMust(t, d.asks(d.claude, wire.MethodHubSend, wire.HubSend{ID: run.ID, Message: "one"}, nil))
	uiMust(t, result(t, "the second message", second))
	if pause := at[1].Sub(at[0]); pause < d.h.pause {
		t.Errorf("Enter came after %v", pause)
	}
	if got := d.typed(run.BlockID); !slices.Equal(got, []string{"one", "enter", "two", "enter"}) {
		t.Errorf("typed %q", got)
	}
}

func TestHubNotSent(t *testing.T) {
	wrapper := program(200, "raptorpack", "/src")
	for _, c := range []struct {
		name  string
		state string // by Rex
		own   agent.State
		since func(d *hubTrial, block string)
		want  string // empty when it is sent
	}{
		{name: "working", state: "working"},
		{name: "in error", state: "error"},
		{name: "only known by its files", state: "nothing", own: agent.Working},
		{name: "blocked", state: "blocked", own: agent.Idle, want: "waits for the user"},
		{name: "blocked by its files", state: "idle", own: agent.Blocked, want: "waits for the user"},
		{name: "unknown", state: "nothing", want: "can't tell whether"},
		{name: "a shell", state: "idle", want: "isn't in front", since: func(d *hubTrial, block string) {
			d.rex.SetProcess(block, program(1, "-zsh", "/src"))
		}},
		{name: "its editor", state: "idle", want: "isn't in front", since: func(d *hubTrial, block string) {
			d.rex.SetProcess(block, rex.Process{
				Foreground: &rex.Proc{PID: 9, Argv0: "vim"}, Ancestors: []rex.Proc{{PID: 201, Argv0: "codex"}, *wrapper.Foreground},
			})
		}},
		{name: "not started", state: "idle", want: "isn't in front", since: func(d *hubTrial, _ string) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.hub = false
		}},
	} {
		for _, pasted := range []bool{false, true} { // whether it's so only after the paste
			t.Run(fmt.Sprintf("%s, pasted %v", c.name, pasted), func(t *testing.T) {
				d := newHubTrial(t)
				run := d.partner("idle")
				change := func() {
					if c.state == "nothing" {
						d.rex.SetStatus(run.BlockID)
					} else {
						d.rex.SetStatus(run.BlockID, rex.StatusRecord{State: c.state})
					}
					d.says(c.own)
					if c.since != nil {
						c.since(d, run.BlockID)
					}
				}
				if pasted {
					d.rex.BeforeAnswer("input", change)
				} else {
					change()
				}
				err := d.asks(d.claude, wire.MethodHubSend, wire.HubSend{ID: run.ID, Message: "yes"}, nil)
				var want []string
				switch {
				case c.want == "":
					uiMust(t, err)
					want = []string{"yes", "enter"}
				case pasted:
					wantRefused(t, "Enter", err, wire.CodeFailed, "without Enter")
					want = []string{"yes"}
				default:
					wantRefused(t, "the paste", err, wire.CodeFailed, "nothing was typed: ")
				}
				if c.want != "" {
					wantRefused(t, "the message", err, wire.CodeFailed, c.want)
				}
				if got := d.typed(run.BlockID); !slices.Equal(got, want) {
					t.Errorf("typed %q, want %q", got, want)
				}
			})
		}
	}
}

func TestHubSendBesideADoorbell(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("idle")
	eventually(t, "the agent's name", func() bool { return strings.HasSuffix(d.names(), "codex-2 here") })
	request := d.ask(d.claude, 0, "codex-2").Requests[0].ID
	if saved, err := d.threads.MarkPasted(t.Context(), request, 201, 2010, time.Now()); err != nil || !saved {
		t.Fatalf("pasted %v, %v", saved, err)
	}
	send := wire.HubSend{ID: run.ID, Message: "x"}
	wantRefused(t, "before its Enter", d.asks(d.claude, wire.MethodHubSend, send, nil), wire.CodeFailed, "just being typed")
	if _, err := d.threads.MarkSent(t.Context(), request, time.Now()); err != nil {
		t.Fatal(err)
	}
	uiMust(t, d.asks(d.claude, wire.MethodHubSend, send, nil))
}

// The pane's focus keeps the request away until the message is in the pane.
func TestHubSendAndADoorbellAtOnce(t *testing.T) {
	d := newHubTrial(t)
	d.h.pause = time.Second
	run := d.partner("idle")
	d.rex.Focus(run.BlockID)
	eventually(t, "the focus", func() bool {
		return slices.ContainsFunc(d.model.status().Agents, func(a wire.AgentPane) bool { return a.BlockID == run.BlockID && a.Focused })
	})
	eventually(t, "the agent's name", func() bool { return strings.HasSuffix(d.names(), "codex-2 here") })
	request := d.ask(d.claude, 0, "codex-2").Requests[0].ID
	ctx, stop := context.WithCancel(t.Context())
	var delivering sync.WaitGroup
	delivering.Go(func() { d.deliver(ctx, newInbox(), nil) })
	defer delivering.Wait()
	defer stop()

	d.rex.BeforeAnswer("input", func() { d.rex.Focus(d.shell.block) })
	uiMust(t, d.asks(d.claude, wire.MethodHubSend, wire.HubSend{ID: run.ID, Message: "x"}, nil))
	eventually(t, "the request", func() bool { return len(d.typed(run.BlockID)) == 4 })
	got := d.typed(run.BlockID)
	if !slices.Equal(got[:2], []string{"x", "enter"}) || !strings.Contains(got[2], fmt.Sprintf("--request %d", request)) || got[3] != "enter" {
		t.Errorf("typed %q", got)
	}
}

func TestHubSendWhileTheDoorbellRings(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("idle")
	send := wire.HubSend{ID: run.ID, Message: "x"}
	d.typing.Store(run.BlockID, true)
	wantRefused(t, "before it's saved", d.asks(d.claude, wire.MethodHubSend, send, nil), wire.CodeFailed, "nothing was typed: a request from the conversation is just being typed")
	if got := d.typed(run.BlockID); len(got) != 0 {
		t.Errorf("typed %q", got)
	}
	d.typing.Delete(run.BlockID)
	uiMust(t, d.asks(d.claude, wire.MethodHubSend, send, nil), d.asks(d.claude, wire.MethodHubSend, send, nil))
}

// Rex doesn't know the state of some agents.
func TestHubStateFromTheAgentsFiles(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("working")
	d.says(agent.Idle)
	if got := d.gets(run.ID); got.State != "working" {
		t.Errorf("Rex knows it, and it's %q", got.State)
	}
	// Some agents tell a question to the user only in their files.
	d.rex.SetStatus(run.BlockID, rex.StatusRecord{State: "working", Kind: "tool", Msg: "reads"})
	d.says(agent.Blocked)
	if got := d.gets(run.ID); got.State != "blocked" || got.Kind+got.Msg != "" {
		t.Errorf("the files say blocked, and it's %+v", got)
	}
	d.rex.SetStatus(run.BlockID)
	for own, want := range map[agent.State]string{agent.Idle: "idle", agent.Blocked: "blocked", agent.Unknown: ""} {
		d.says(own)
		if got := d.gets(run.ID); got.State != want {
			t.Errorf("%q gives %q", own, got.State)
		}
		var all wire.HubRuns
		uiMust(t, d.asks(d.claude, wire.MethodHubStatus, nil, &all))
		if len(all.Runs) != 1 || all.Runs[0].State != want {
			t.Errorf("%q gives in the list %+v", own, all.Runs)
		}
	}
}

func TestHubSendRefuses(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("idle")
	oneshot := d.starts(wire.HubStart{Agent: "codex", Task: "x"})
	for want, p := range map[string]wire.HubSend{
		"no message to send": {ID: run.ID, Message: " \n\x1b[0m\x07"},
		"200001 bytes":       {ID: run.ID, Message: strings.Repeat("a", hubMaxTask+1)},
		"a oneshot takes no": {ID: oneshot.ID, Message: "x"},
		`no Hub run "pi-0"`:  {ID: "pi-0", Message: "x"},
	} {
		wantRefused(t, want, d.asks(d.claude, wire.MethodHubSend, p, nil), wire.CodeFailed, want)
	}
	if got := d.typed(run.BlockID); len(got) != 0 {
		t.Errorf("typed %q", got)
	}
	d.rex.Refuse("input", run.BlockID, rex.CodeConflict)
	wantRefused(t, "a refused paste", d.asks(d.claude, wire.MethodHubSend, wire.HubSend{ID: run.ID, Message: "x"}, nil), wire.CodeFailed, "wasn't typed")
	if got := d.typed(run.BlockID); !slices.Equal(got, []string{"x"}) {
		t.Errorf("after the refusal: %q", got)
	}
}

// moves lists the calls that change where panes are, without what is the same in each.
func (d *hubTrial) moves() []string {
	d.t.Helper()
	var all []string
	for _, c := range d.rex.Calls("session.set_layer_state", "session.focus_block", "session.move_block", "session.float_block", "session.resize_pane") {
		var p map[string]any
		uiMust(d.t, json.Unmarshal(c.Payload, &p))
		if p["session_id"] == nil {
			d.t.Errorf("%s without a session", c.Method)
		}
		delete(p, "session_id")
		rest, err := json.Marshal(p)
		uiMust(d.t, err)
		all = append(all, strings.TrimPrefix(c.Method, "session.")+" "+string(rest))
	}
	return all
}

func (d *hubTrial) wantMoves(what string, before int, want ...string) {
	d.t.Helper()
	if got := d.moves()[before:]; !slices.Equal(got, want) {
		d.t.Errorf("%s: Rex got\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func layerState(layer, state string) string {
	if state == "focus" {
		return fmt.Sprintf(`set_layer_state {"focus":true,"layer_id":%q,"state":"normal"}`, layer)
	}
	return fmt.Sprintf(`set_layer_state {"layer_id":%q,"state":%q}`, layer, state)
}

func TestHubToggle(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("")
	toggle := func(p wire.HubToggle, layer, want string) {
		t.Helper()
		before := len(d.moves())
		news := d.next()
		var got wire.HubRun
		uiMust(t, d.asks(d.claude, wire.MethodHubToggle, p, &got))
		if got.ID != run.ID || got.Layer != layer {
			t.Errorf("%+v gives %+v, want %s", p, got, layer)
		}
		d.wantMoves(fmt.Sprintf("%+v", p), before, want)
		result(t, "the news", news)
	}
	shows, hides := layerState(run.LayerID, "focus"), layerState(run.LayerID, "minimized")
	toggle(wire.HubToggle{ID: run.ID}, "normal", shows)
	toggle(wire.HubToggle{ID: run.ID}, "minimized", hides)
	toggle(wire.HubToggle{ID: run.ID, Open: true}, "normal", shows)
	toggle(wire.HubToggle{ID: run.ID, Open: true}, "normal", shows)

	uiMust(t, d.asks(d.claude, wire.MethodHubDock, wire.HubDock{ID: run.ID}, nil))
	focus := fmt.Sprintf(`focus_block {"block_id":%q}`, run.BlockID)
	toggle(wire.HubToggle{ID: run.ID}, "docked", focus)
	toggle(wire.HubToggle{ID: run.ID, Open: true}, "docked", focus)

	d.rex.Refuse("session.focus_block", run.BlockID, rex.CodeConflict)
	wantRefused(t, "a refusal", d.asks(d.claude, wire.MethodHubToggle, wire.HubToggle{ID: run.ID}, nil), wire.CodeFailed, "didn't change")
}

func TestHubToggleVisits(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("")
	toggles := func(what string, from talkPane, open bool, want string) {
		t.Helper()
		uiMust(t, d.asks(from, wire.MethodHubToggle, wire.HubToggle{ID: run.ID, Open: open}, nil))
		d.wantVisit(what, want)
	}
	toggles("shown", d.shell, false, run.BlockID)
	toggles("shown already", d.shell, true, run.BlockID)
	toggles("minimized", d.shell, false, "")
	toggles("shown by an agent", d.claude, false, "")
	uiMust(t, d.asks(d.shell, wire.MethodHubDock, wire.HubDock{ID: run.ID}, nil))
	d.wantVisit("docked", "")
	toggles("docked already", d.shell, false, run.BlockID)
	toggles("docked already, by an agent", d.claude, false, "")
}

func TestHubToggleNewest(t *testing.T) {
	d := newHubTrial(t)
	none := func(what string, p wire.HubToggle) {
		t.Helper()
		wantRefused(t, what, d.asks(d.claude, wire.MethodHubToggle, p, nil), wire.CodeFailed, "no Hub run is open")
	}
	none("without a run", wire.HubToggle{})
	first, second := d.partner(""), d.partner("")
	want := func(id string, p wire.HubToggle) {
		t.Helper()
		var got wire.HubRun
		uiMust(t, d.asks(d.claude, wire.MethodHubToggle, p, &got))
		if got.ID != id {
			t.Errorf("%+v takes %s, want %s", p, got.ID, id)
		}
	}
	want(second.ID, wire.HubToggle{})
	d.rex.ClosePane(second.BlockID)
	want(first.ID, wire.HubToggle{})
	want(first.ID, wire.HubToggle{Session: first.SessionID})
	none("another session", wire.HubToggle{Session: "session:0"})
}

func TestHubDock(t *testing.T) {
	for _, c := range []struct {
		p     wire.HubDock
		move  string // how it is docked beside the opener
		first bool   // the run's pane comes before that
		side  string
		share int
	}{
		{wire.HubDock{}, `"direction":"horizontal","ratio":0.6,"side":"after"`, false, "right", 40},
		{wire.HubDock{Side: "right", Share: 25}, `"direction":"horizontal","ratio":0.75,"side":"after"`, false, "right", 25},
		{wire.HubDock{Side: "left", Share: 30}, `"direction":"horizontal","ratio":0.3,"side":"before"`, true, "left", 30},
		{wire.HubDock{Side: "top", Share: 1}, `"direction":"vertical","ratio":0.01,"side":"before"`, true, "top", 1},
		{wire.HubDock{Side: "bottom", Share: 99}, `"direction":"vertical","ratio":0.01,"side":"after"`, false, "bottom", 99},
	} {
		t.Run(fmt.Sprintf("%s %d", c.side, c.share), func(t *testing.T) {
			d := newHubTrial(t)
			run := d.partner("")
			before := len(d.moves())
			c.p.ID = run.ID
			var got wire.HubDocked
			uiMust(t, d.asks(d.codex, wire.MethodHubDock, c.p, &got))
			if got.Layer != "docked" || got.Anchor != d.claude.block || got.DockSide != c.side || got.DockShare != c.share {
				t.Errorf("the run is %+v", got)
			}
			left, right := d.claude.block, run.BlockID
			if c.first {
				left, right = right, left
			}
			how := strings.Split(c.move, `,"side"`)[0]
			d.wantMoves("docking", before,
				layerState(run.LayerID, "normal"),
				fmt.Sprintf(`move_block {"anchor_block_id":%q,"block_id":%q,%s}`, d.claude.block, run.BlockID, c.move),
				fmt.Sprintf(`resize_pane {"after_block_id":%q,"before_block_id":%q,%s}`, right, left, how))

			before = len(d.moves())
			wantRefused(t, "docking twice", d.asks(d.claude, wire.MethodHubDock, wire.HubDock{ID: run.ID, Side: "left"}, nil), wire.CodeFailed, "docked already")
			d.wantMoves("docking twice", before)

			var floats wire.HubRun
			uiMust(t, d.asks(d.claude, wire.MethodHubFloat, wire.HubFloat{ID: run.ID}, &floats))
			layer := "layer of " + run.BlockID
			if floats.Layer != "minimized" || floats.LayerID != layer || floats.DockSide != "" || floats.DockShare != 0 || floats.Status != "running" {
				t.Errorf("afterwards the run is %+v", floats)
			}
			d.wantMoves("floating", before,
				fmt.Sprintf(`float_block {"block_id":%q,"bounds":[0.1,0.08,0.8,0.78]}`, run.BlockID), layerState(layer, "minimized"))

			before = len(d.moves())
			wantRefused(t, "floating twice", d.asks(d.claude, wire.MethodHubFloat, wire.HubFloat{ID: run.ID}, nil), wire.CodeFailed, "isn't docked")
			d.wantMoves("floating twice", before)
		})
	}
}

func TestHubDockBesideTheFirstPane(t *testing.T) {
	d := newHubTrial(t)
	var run wire.HubStarted
	// Opened from a float, which would take the run into itself.
	float := d.rex.AddFloat(d.tab)
	uiMust(t, d.asks(d.claude, wire.MethodHubStart, wire.HubStart{Agent: "codex", Task: "x", Mode: "partner", Parent: float}, &run))
	var got wire.HubDocked
	uiMust(t, d.asks(d.claude, wire.MethodHubDock, wire.HubDock{ID: run.ID}, &got))
	if got.Anchor != d.claude.block || got.Layer != "docked" {
		t.Errorf("the run is %+v", got)
	}
}

func TestHubClosedPane(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("idle")
	d.rex.ClosePane(run.BlockID)
	before := len(d.moves())
	for method, p := range map[string]any{
		wire.MethodHubSend: wire.HubSend{ID: run.ID, Message: "x"}, wire.MethodHubToggle: wire.HubToggle{ID: run.ID},
		wire.MethodHubDock: wire.HubDock{ID: run.ID}, wire.MethodHubFloat: wire.HubFloat{ID: run.ID},
	} {
		wantRefused(t, method, d.asks(d.claude, method, p, nil), wire.CodeFailed, "is closed")
	}
	d.wantMoves("a closed pane", before)
	if got := d.typed(run.BlockID); len(got) != 0 {
		t.Errorf("typed %q", got)
	}
}

// As when the tab is too small.
func TestHubNotDocked(t *testing.T) {
	for _, shown := range []bool{false, true} {
		d := newHubTrial(t)
		run := d.partner("")
		state := "minimized"
		if shown {
			state = "normal"
			uiMust(t, d.asks(d.claude, wire.MethodHubToggle, wire.HubToggle{ID: run.ID}, nil))
		}
		before := len(d.moves())
		for _, p := range []wire.HubDock{{Side: "middle"}, {Share: 100}, {Share: -1}} {
			p.ID = run.ID
			wantRefused(t, "a wrong place", d.asks(d.claude, wire.MethodHubDock, p, nil), wire.CodeFailed, "must be")
		}
		d.wantMoves("a wrong place", before)

		d.rex.Refuse("session.move_block", run.BlockID, rex.CodeConflict)
		wantRefused(t, "a refused move", d.asks(d.claude, wire.MethodHubDock, wire.HubDock{ID: run.ID}, nil), wire.CodeFailed, "the test refuses")
		if got := d.moves()[before:]; len(got) != 3 || got[0] != layerState(run.LayerID, "normal") || got[2] != layerState(run.LayerID, state) {
			t.Errorf("Rex got %q", got)
		}
		if got := d.gets(run.ID); got.Layer != state || got.DockSide != "" || got.Status != "running" {
			t.Errorf("the run is %+v", got)
		}
	}
}

// What has moved is saved, also when the rest fails or the answer is lost.
func TestHubHalfMoved(t *testing.T) {
	d := newHubTrial(t)
	run := d.partner("")
	d.rex.Refuse("session.resize_pane", run.SessionID, rex.CodeConflict)
	d.api.mu.Lock()
	d.api.lose["session.move_block"], d.api.lose["session.float_block"] = true, true
	d.api.mu.Unlock()
	var docked wire.HubDocked
	uiMust(t, d.asks(d.claude, wire.MethodHubDock, wire.HubDock{ID: run.ID, Side: "top", Share: 20}, &docked))
	if docked.Layer != "docked" || docked.DockSide != "top" || docked.DockShare != 20 {
		t.Errorf("docked without its share: %+v", docked)
	}

	d.rex.Refuse("session.float_block", run.BlockID, rex.CodeConflict)
	wantRefused(t, "a refused float", d.asks(d.claude, wire.MethodHubFloat, wire.HubFloat{ID: run.ID}, nil), wire.CodeFailed, "stays docked")
	if got := d.gets(run.ID); got.Layer != "docked" || got.DockSide != "top" {
		t.Errorf("not floated: %+v", got)
	}
	d.rex.Refuse("session.float_block", run.BlockID, "")
	d.rex.Refuse("session.set_layer_state", run.SessionID, rex.CodeConflict)
	var floats wire.HubRun
	uiMust(t, d.asks(d.claude, wire.MethodHubFloat, wire.HubFloat{ID: run.ID}, &floats))
	if floats.Layer != "normal" || floats.DockSide != "" || floats.DockShare != 0 {
		t.Errorf("floated but not minimized: %+v", floats)
	}
}

// startsIn starts an agent in the tab web without an opener.
func (d *hubTrial) startsIn(server wire.RexStatus, p wire.HubStart) (run wire.HubStarted, request int64, err error) {
	d.t.Helper()
	tab := d.savedTab(d.h.model.tab(d.other.block).id)
	d.h.mu.Lock()
	defer d.h.mu.Unlock()
	command, err := hubCommand(p)
	uiMust(d.t, err)
	session := d.h.model.status().Agents[0].SessionID
	id := hub.NewID(command.Agent)
	request, run.Note, err = d.h.startIn(id, runTab{tab, server, session}, talker{Caller: threads.Caller{Author: threads.User}}, command, p)
	if err == nil {
		run.HubRun, err = d.h.shown(id)
	}
	return run, request, err
}

func TestHubWithoutAnOpener(t *testing.T) {
	d := newHubTrial(t)
	d.rex.AddApp()
	d.rex.Focus(d.claude.block)
	server, web := d.h.model.status().Rex, d.h.model.tab(d.other.block).id
	run, request, err := d.startsIn(server, wire.HubStart{Agent: "pi", Task: "look", Folder: "/usr"})
	if err != nil || request != 0 || run.TabID != web || run.Parent != "" || run.Folder != "/usr" || run.Layer != wire.LayerMinimized {
		t.Errorf("the run is %+v, request %d, %v", run, request, err)
	}
	d.exits(run.ID, "done", 0)
	d.wantStatus(run.ID, "done")
	if done := d.performed(); len(done) != 0 {
		t.Errorf("Rex.app did %q", done)
	}

	run, request, err = d.startsIn(server, wire.HubStart{Agent: "codex", Mode: "interactive", Task: "fix it", Folder: "/usr"})
	uiMust(t, err)
	found, err := d.threads.Requests(t.Context(), threads.Caller{Author: threads.User}, request)
	if err != nil || run.Name != "codex-2" || run.Note != "" || found[0].State != threads.Delivered {
		t.Errorf("the run is %+v with the request %+v, %v", run, found, err)
	}
	if focus := d.h.model.tab(d.claude.block); !focus.active || focus.focused != d.claude.block {
		t.Errorf("the focus went away: %+v", focus)
	}

	d.restarts(nil)
	before := len(d.rex.Calls("session.new_layer"))
	if _, _, err := d.startsIn(server, wire.HubStart{Agent: "pi", Task: "x", Folder: "/usr"}); !errors.Is(err, errNoRex) {
		t.Errorf("for the Rex Server before: %v", err)
	}
	if n := len(d.rex.Calls("session.new_layer")) - before; n != 0 {
		t.Errorf("%d panes opened", n)
	}
}
