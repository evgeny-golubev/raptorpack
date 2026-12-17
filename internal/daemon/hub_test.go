package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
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
}

// hubRex adds to the fake Rex what it doesn't know: minimized floats and long screens.
type hubRex struct {
	rex.API
	mu     sync.Mutex
	hidden map[string]bool // layers
	screen string          // a long one, or empty for the fake's own
	calls  []string        // the methods that the fake doesn't know, with what they were asked
}

func (r *hubRex) Call(ctx context.Context, method string, payload, out any) (uint64, error) {
	if method == "session.set_layer_state" {
		r.mu.Lock()
		defer r.mu.Unlock()
		p := payload.(map[string]any)
		r.hidden[p["layer_id"].(string)] = p["state"] == "minimized"
		return 0, nil
	}
	seq, err := r.API.Call(ctx, method, payload, out)
	if view, ok := out.(*rex.View); ok {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, w := range view.Windows {
			for i := range w.Layers {
				if r.hidden[w.Layers[i].LayerID] {
					w.Layers[i].State = "minimized"
				}
			}
		}
	}
	return seq, err
}

func (r *hubRex) Block(ctx context.Context, session, block, method string, args, out any) (uint64, error) {
	r.mu.Lock()
	screen := r.screen
	if method == "format" || method == "blob_read" {
		asked, _ := json.Marshal(args)
		r.calls = append(r.calls, method+" "+string(asked))
	}
	r.mu.Unlock()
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
	d := &hubTrial{talkTrial: newTalkTrial(t)}
	d.serve()
	eventually(t, "Rex", func() bool { return d.model.status().Rex.Connected })
	return d
}

// serve starts the Hub of a daemon.
func (d *hubTrial) serve() {
	d.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d.h = newHubs(ctx, d.talk, d.p)
	d.h.every = 10 * time.Millisecond
	eventually(d.t, "the connection", func() bool { return d.h.model.connection() != nil })
	d.api = &hubRex{API: d.h.model.connection(), hidden: map[string]bool{}}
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

// file writes what hub-exec would.
func (d *hubTrial) file(path, text string) {
	d.t.Helper()
	uiMust(d.t, os.MkdirAll(d.p.Hub(), 0o700), os.WriteFile(path, []byte(text), 0o600))
}

func (d *hubTrial) exits(id, status string, code int) {
	d.t.Helper()
	d.file(d.p.HubExit(id), fmt.Sprintf("%s %d %d\n", status, code, time.Now().Unix()))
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
		agent string // its command line, with HOWTO for how to talk
	}{
		{wire.HubStart{Agent: "Codex", Task: "it's $HOME", Model: "m", Args: "--x y", Timeout: 5, Folder: "/usr"}, "oneshot", "5",
			"Hub: codex · it's $HOME", "", `'codex' 'exec' '-m' 'm' '--x' 'y' '--' 'it'\''s $HOME'`},
		{wire.HubStart{Agent: "claude", Task: "fix\nit", Mode: "interactive", Timeout: 5}, "interactive", "0",
			"Hub: claude · fix it", "claude-2", "'claude' 'fix\nit\n\nHOWTO'"},
		{wire.HubStart{Agent: "codex", Mode: "partner"}, "partner", "0", "Hub: codex", "codex-2", "'codex' '--no-daemon' 'HOWTO'"},
		{wire.HubStart{Agent: "claude", Task: "fix it"}, "oneshot", "600", "Hub: claude · fix it", "",
			"'claude' '--output-format' 'stream-json' '--verbose' '-p' 'fix it'"},
		{wire.HubStart{Agent: "cursor-agent", Task: "look", ReadOnly: true}, "", "", "", "", ""},
	} {
		if c.mode == "" {
			c.p.Agent, c.mode, c.limit, c.label = "cursor", "oneshot", "600", "Hub: cursor · look"
			c.agent = "'cursor-agent' '-p' '--trust' '--mode' 'ask' 'look'"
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
			howTo := strings.ReplaceAll(strings.TrimPrefix(hub.FirstPrompt(c.p.Task, c.name, "/bin/raptorpack"), c.p.Task+"\n\n"), "'", `'\''`)
			line := fmt.Sprintf("exec '/usr/bin/env' 'RAPTORPACK_HOME=%s' '/bin/raptorpack' 'hub-exec' '%s' '%s' '%s' '%s' '%s' '%s' %s'--' %s",
				os.Getenv("RAPTORPACK_HOME"), d.p.Hub(), run.ID, c.mode, folder, c.limit, strings.ReplaceAll(c.label, "'", `'\''`), stream,
				strings.ReplaceAll(c.agent, "HOWTO", howTo))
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
				Layer: "minimized", Status: "running", Started: run.Started, State: "unknown",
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
			d.exits(run.ID, c.status, c.code)
			d.rex.ClosePane(run.BlockID)
			got := d.wantStatus(run.ID, c.status)
			if *got.ExitCode != c.code || got.Finished == 0 || got.Layer != "closed" || got.State != "" {
				t.Errorf("the run is %+v", got)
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
	d.rex.ClosePane(run.BlockID)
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
		_ = os.WriteFile(d.p.HubExit(open[0].ID), []byte("failed 2 5\n"), 0o600)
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
}

func TestHubAfterARexRestart(t *testing.T) {
	d := newHubTrial(t)
	d.rex.AddApp()
	killed := d.starts(wire.HubStart{Agent: "codex", Task: "x", Mode: "partner"})
	stopped := d.starts(wire.HubStart{Agent: "pi", Task: "x", Mode: "partner"})
	d.exits(stopped.ID, "stopped", 143)
	d.rex.Restart() // the panes are back with the same IDs, but only with a shell
	d.wantStatus(killed.ID, "stopped rex")
	if got := d.wantStatus(stopped.ID, "stopped rex"); got.Layer != "closed" || got.State != "" {
		t.Errorf("the run is %+v", got)
	}
	if got := d.names(); !strings.Contains(got, "codex-2 away") || !strings.Contains(got, "pi-2 away") {
		t.Errorf("the partners' names: %s", got)
	}
	if got := d.performed(); len(got) != 0 {
		t.Errorf("Rex.app got %q", got)
	}
	var run wire.HubRun
	uiMust(t, d.asks(d.claude, wire.MethodHubStop, wire.HubStop{ID: stopped.ID}, &run))
	if run.StoppedBy != "hub" || strings.Contains(d.names(), "pi-2") || len(d.rex.Calls("block.close")) != 0 {
		t.Errorf("stopped again: %+v, %s", run, d.names())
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
	uiMust(t, Stop(testContext(t), p), result(t, "the daemon's end", ended))
	if log := readLog(t, p); strings.Contains(log, "Hub runs") {
		t.Errorf("logged: %s", log)
	}
}
