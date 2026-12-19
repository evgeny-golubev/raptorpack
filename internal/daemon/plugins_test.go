package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// The test binary is also the plugins that pluginInstall makes.
func init() {
	if os.Getenv("DAEMON_TEST_PLUGIN") != "" {
		pluginPlay()
		os.Exit(0)
	}
}

// pluginPlay shows every line that it gets, with its process ID as the footer. Some
// keys and calls make it do more.
func pluginPlay() {
	say := func(m plugin.Message) {
		if plugin.Send(os.Stdout, m) != nil {
			os.Exit(9)
		}
	}
	shown := plugin.Render{Footer: plugin.Row{{Text: strconv.Itoa(os.Getpid())}}}
	data := ""
	for messages := plugin.NewReader(os.Stdin); ; {
		m, err := messages.Read()
		if err != nil || m == (plugin.Shutdown{}) {
			return
		}
		if start, ok := m.(plugin.Init); ok {
			data = start.DataDir
		}
		line, _ := plugin.Encode(m)
		shown.Rows = append(shown.Rows, plugin.Row{{Text: strings.TrimSpace(string(line))}})
		if c, ok := m.(plugin.Call); ok {
			switch c.Action {
			case "pid":
				args, _ := json.Marshal(c.Args)
				say(plugin.Result{ID: c.ID, Result: fmt.Appendf(nil, `{"pid":%d,"args":%s}`, os.Getpid(), args)})
			case "fail":
				say(plugin.Result{ID: c.ID, Error: "no such list"})
			case "crash":
				fmt.Fprintln(os.Stderr, "it broke")
				os.Exit(3)
			}
		}
		switch m {
		case plugin.Key{Key: "x"}:
			say(plugin.Unused{Key: "x"})
		case plugin.Key{Key: "b"}:
			say(plugin.Badge{Text: "3"})
		case plugin.Key{Key: "a"}:
			say(plugin.AskInput{ID: "q", Title: "Name", Value: "old"})
		case plugin.Key{Key: "n"}:
			say(plugin.Notify{Text: "hello"})
		case plugin.Key{Key: "o"}:
			say(plugin.Open{Kind: "file", Path: filepath.Join(data, "a.md"), Line: 3})
		case plugin.Key{Key: "c"}:
			fmt.Fprintln(os.Stderr, "it broke")
			os.Exit(3)
		case plugin.Key{Key: "f"}:
			for range 500 {
				say(shown)
			}
		case plugin.Key{Key: "h"}:
			say(plugin.Render{Rows: []plugin.Row{{{Text: strings.Repeat("<", 900_000)}}}}) // 6 bytes each for a pane
			continue
		case plugin.Key{Key: "s"}:
			signal.Ignore(syscall.SIGTERM)
			say(plugin.Notify{Text: "stubborn"})
			time.Sleep(time.Minute)
		}
		say(shown)
	}
}

func pluginIsolate(t *testing.T) paths.Paths {
	t.Helper()
	p := isolate(t)
	t.Setenv("DAEMON_TEST_PLUGIN", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0") // or each plugin takes a second to end
	binary, err := os.Executable()
	uiMust(t, err, os.Symlink(binary, filepath.Join(os.Getenv("PATH"), "player")))
	return p
}

func pluginInstall(t *testing.T, p paths.Paths, folder, name string) {
	t.Helper()
	manifest := fmt.Sprintf("name = %q\nprotocol = 1\ntitle = \"The %s\"\ncommand = [\"player\"]\nneeds = [\"actions\"]\n", name, name)
	for _, action := range []string{"pid", "fail", "crash", "slow"} {
		manifest += fmt.Sprintf("[[actions]]\nname = %q\nargs = [\"text\"]\n", action)
	}
	uiMust(t, os.MkdirAll(p.Plugin(folder), 0o700),
		os.WriteFile(filepath.Join(p.Plugin(folder), "plugin.toml"), []byte(manifest), 0o600))
}

// pluginPane is what a pane knows from the events.
type pluginPane struct {
	t       *testing.T
	came    <-chan wire.Event
	tabs    []wire.PluginTab
	renders map[string]plugin.Render
	drawn   int // renders that came
	unused  []string
	asks    []*wire.PluginQuestion
	notice  string
}

func (p *pluginPane) take(e wire.Event) {
	p.t.Helper()
	decode := func(into any) { uiMust(p.t, json.Unmarshal(e.Data, into)) }
	switch e.Name {
	case wire.EventPluginTabs:
		var tabs wire.PluginTabs
		decode(&tabs)
		p.tabs = tabs.Plugins
	case wire.EventPluginRender:
		var r wire.PluginRender
		decode(&r)
		var rows plugin.Render
		uiMust(p.t, json.Unmarshal(r.Render, &rows))
		p.drawn++
		p.renders[r.Plugin] = rows
	case wire.EventPluginUnused:
		var u wire.PluginUnused
		decode(&u)
		p.unused = append(p.unused, u.Keys...)
	case wire.EventPluginAsk:
		var a wire.PluginAsk
		decode(&a)
		p.asks = append(p.asks, a.Question)
	case wire.EventPluginNotice:
		var n wire.PluginNotice
		decode(&n)
		p.notice = n.Text
	}
}

// until takes events until ok.
func (p *pluginPane) until(what string, ok func() bool) {
	p.t.Helper()
	for late := time.After(20 * time.Second); !ok(); {
		select {
		case e, open := <-p.came:
			if !open {
				p.t.Fatalf("the connection ended before: %s", what)
			}
			p.take(e)
		case <-late:
			p.t.Fatalf("not in time: %s; tabs %+v, rows %v", what, p.tabs, p.renders)
		}
	}
}

// quiet takes the events of a while, for what must not be among them.
func (p *pluginPane) quiet(d time.Duration) {
	p.t.Helper()
	for end := time.After(d); ; {
		select {
		case e := <-p.came:
			p.take(e)
		case <-end:
			return
		}
	}
}

// lines are those that the plugin got, of one type.
func (p *pluginPane) lines(name, kind string) []string {
	var found []string
	for _, row := range p.renders[name].Rows {
		if strings.HasPrefix(row[0].Text, `{"type":"`+kind+`"`) {
			found = append(found, row[0].Text)
		}
	}
	return found
}

func (p *pluginPane) gets(name, line string) {
	p.t.Helper()
	p.until(name+" gets "+line, func() bool {
		rows := p.renders[name].Rows
		return slices.ContainsFunc(rows, func(r plugin.Row) bool { return r[0].Text == line })
	})
}

// context is the last one that the plugin got.
func (p *pluginPane) context(name string) plugin.Context {
	p.t.Helper()
	var c plugin.Context
	if lines := p.lines(name, "context"); len(lines) > 0 {
		uiMust(p.t, json.Unmarshal([]byte(lines[len(lines)-1]), &c))
	}
	return c
}

func (p *pluginPane) pid(name string) int {
	p.t.Helper()
	p.until("rows of "+name, func() bool { return len(p.renders[name].Footer) == 1 })
	pid, err := strconv.Atoi(p.renders[name].Footer[0].Text)
	uiMust(p.t, err)
	return pid
}

func pluginGone(t *testing.T, pid int) {
	t.Helper()
	eventually(t, "the end of the plugin's process", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
}

// pluginTrial is a follower with the plugin "echo" installed and on.
type pluginTrial struct {
	*followTrial
	*pluginPane
	side  *pluginTabs
	paths paths.Paths
}

func newPluginTrial(t *testing.T) *pluginTrial {
	t.Helper()
	p := pluginIsolate(t)
	pluginInstall(t, p, "echo", "echo")
	f := newFollowTrial(t, followModel())
	f.plugins = newPlugins(p, "/bin/raptorpack", f.model.log)
	f.plugins.enable([]string{"echo"})
	t.Cleanup(func() {
		if !waitFor(&f.plugins.running, 10*time.Second) {
			t.Error("a plugin still runs")
		}
	})
	return &pluginTrial{followTrial: f, pluginPane: &pluginPane{t: t, came: f.events, renders: map[string]plugin.Render{}}, paths: p}
}

func (d *pluginTrial) open() { d.side = d.follow("side").plugins }

func pluginAgent(block string, pid int) wire.AgentPane {
	a := followAgent(block, pid)
	a.SessionID = "session:1"
	return a
}

func TestPluginTalksToThePane(t *testing.T) {
	d := newPluginTrial(t)
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	if got := d.side.list().Plugins; !reflect.DeepEqual(got, []wire.PluginTab{{Name: "echo", Title: "The echo"}}) {
		t.Errorf("tabs at the start: %+v", got)
	}
	if d.side.key(plugin.Key{Key: "lost"}); d.side.used() {
		t.Error("it runs before it's shown")
	}
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	d.side.key(plugin.Key{Key: "early"})
	d.gets("echo", `{"type":"key","key":"early"}`)
	data := d.paths.PluginData("echo")
	want := []string{
		`{"type":"init","protocol":1,"theme":"claude","cols":40,"rows":50,"data_dir":"` + data + `"}`,
		`{"type":"context","agent":"claude","cwd":"/src/app","repo":"","turn_files":[],"last_prompt_at":0,"session_id":"session:1","window_id":"t","turn_unknown":true}`,
		`{"type":"resize","cols":40,"rows":50}`,
		`{"type":"visible","visible":true}`,
		`{"type":"key","key":"early"}`,
	}
	for i, row := range d.renders["echo"].Rows {
		if i >= len(want) || row[0].Text != want[i] {
			t.Errorf("line %d: %s", i, row[0].Text)
		}
	}
	if got := mode(t, data); got != 0o700 {
		t.Errorf("its data folder has mode %o", got)
	}

	text := "new <name>"
	d.side.click(plugin.Click{ID: "row"})
	d.side.input(plugin.Input{ID: "q", Text: &text})
	d.side.input(plugin.Input{ID: "q"})
	d.gets("echo", `{"type":"click","id":"row"}`)
	d.gets("echo", `{"type":"input","id":"q","text":"new <name>"}`)
	d.gets("echo", `{"type":"input","id":"q"}`)
	for _, key := range []string{"x", "b", "a", "n"} {
		d.side.key(plugin.Key{Key: key})
	}
	d.until("all it says", func() bool {
		return d.notice == "hello" && len(d.unused) == 1 && len(d.asks) == 1 && len(d.tabs) == 1 && d.tabs[0].Badge == "3"
	})
	if got := *d.asks[0]; d.unused[0] != "x" || got != (wire.PluginQuestion{ID: "q", Title: "Name", Value: "old"}) {
		t.Errorf("unused %q, asks %+v", d.unused, got)
	}

	d.side.show(wire.PluginShow{})
	d.side.key(plugin.Key{Key: "session's"})
	d.gets("echo", `{"type":"visible","visible":false}`)
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 41, Rows: 50})
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 41, Rows: 50})
	d.side.key(plugin.Key{Key: "last"})
	d.gets("echo", `{"type":"key","key":"last"}`)
	if sizes, visible, keys := d.lines("echo", "resize"), d.lines("echo", "visible"), d.lines("echo", "key"); len(sizes) != 2 || len(visible) != 3 || len(keys) != 6 {
		t.Errorf("got %s, %s and %s", sizes, visible, keys)
	}
	pid := d.pid("echo")
	d.stop()
	pluginGone(t, pid)
	if len(d.plugins.sidecars) != 0 {
		t.Error("the sidecar is still known")
	}
}

const pluginEdit = `{"type":"assistant","timestamp":%[1]q,"message":{"role":"assistant","content":[{"type":"tool_use","id":%[2]q,"name":"Edit","input":{"file_path":%[2]q}}]}}
{"type":"user","timestamp":%[1]q,"toolUseResult":{"structuredPatch":[{"oldStart":4,"oldLines":1,"newStart":4,"newLines":2,"lines":["-a","+b","+<c>"]}]},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%[2]q,"content":"done"}]}}`

func TestPluginContext(t *testing.T) {
	d := newPluginTrial(t)
	d.from.git = func(_ context.Context, folder string) (string, error) {
		if folder != "/src/app" {
			return "", errors.New("no repository")
		}
		return "/src\n/src/.git\n/src/.git\nmain\n", nil
	}
	d.session(1, "go")
	d.write("1.jsonl", fmt.Sprintf(pluginEdit, followStamp(), "/src/app/a.go"))
	d.session(2, "other")
	d.adapter.sessions[2] = agent.Session{ID: "2", Folder: "/tmp/b"}
	b := pluginAgent("b", 2)
	b.Agent = "codex"
	d.tab(true, "a", pluginAgent("a", 1), b)
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	files := func(n int) func() bool {
		return func() bool { return len(d.context("echo").TurnFiles) == n }
	}
	d.until("the turn", files(1))
	got := d.context("echo")
	if now := time.Now().Unix(); got.LastPromptAt < now-60 || got.LastPromptAt > now {
		t.Errorf("the last prompt was at %d", got.LastPromptAt)
	}
	got.LastPromptAt = 0
	want := plugin.Context{
		Agent: "claude", Cwd: "/src/app", Repo: "/src", SessionID: "session:1", WindowID: "t",
		TurnFiles: []plugin.TurnFile{{
			Path: "/src/app/a.go", Status: "M", Added: 2, Removed: 1,
			Patch: "diff --git a/app/a.go b/app/a.go\n--- a/app/a.go\n+++ b/app/a.go\n@@ -4,1 +4,2 @@\n-a\n+b\n+<c>\n",
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if first := d.lines("echo", "context")[0]; !strings.Contains(first, `"repo":"/src"`) {
		t.Errorf("started before the repository was known: %s", first)
	}

	// What doesn't change the context isn't sent.
	before, snapshots := len(d.lines("echo", "context")), len(d.all())
	d.write("1.jsonl", followReply("thinking"))
	eventually(t, "the reply is read", func() bool { return len(d.all()) > snapshots })
	d.quiet(500 * time.Millisecond)
	if n := len(d.lines("echo", "context")); n != before {
		t.Errorf("%d contexts for a reply", n-before)
	}
	d.write("1.jsonl", fmt.Sprintf(pluginEdit, followStamp(), "/src/app/b.go"))
	d.until("another file", files(2))

	d.tab(true, "b", pluginAgent("a", 1), b)
	d.until("the other agent", func() bool { return d.context("echo").Agent == "codex" })
	if got := d.context("echo"); got.Cwd != "/tmp/b" || got.Repo != "" || len(got.TurnFiles) != 0 || got.TurnUnknown || got.LastPromptAt != 0 {
		t.Errorf("the other agent's: %+v", got)
	}
}

func TestPluginInATabBehind(t *testing.T) {
	d := newPluginTrial(t)
	a := pluginAgent("a", 1)
	d.tab(false, "a", a)
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	d.quiet(300 * time.Millisecond)
	if d.drawn != 0 {
		t.Error("started behind another tab")
	}
	d.tab(true, "a", a)
	d.gets("echo", `{"type":"visible","visible":true}`)
	d.tab(false, "a", a)
	d.gets("echo", `{"type":"visible","visible":false}`)
	if got := d.lines("echo", "visible"); len(got) != 2 {
		t.Errorf("started behind another tab, as it got %s", got)
	}
}

// Neither the agent's session nor its repository is ever found.
func TestPluginOfASlowAgent(t *testing.T) {
	d := newPluginTrial(t)
	d.from.git = func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	began := time.Now()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	d.until("a context", func() bool { return len(d.lines("echo", "context")) > 0 })
	if got := d.context("echo"); got.Agent != "claude" || got.Cwd != "/src/app" || got.Repo != "" {
		t.Errorf("got %+v", got)
	}
	if took := time.Since(began); took > sourceLimit-time.Second {
		t.Errorf("it waited for git, %v", took)
	}
}

func TestPluginWithoutAnAgent(t *testing.T) {
	d := newPluginTrial(t)
	d.tab(true, "side")
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	d.until("a context", func() bool { return len(d.lines("echo", "context")) > 0 })
	if got := d.context("echo"); got.WindowID != "t" || got.Agent != "" || got.TurnUnknown {
		t.Errorf("got %+v", got)
	}
}

func TestPluginCrash(t *testing.T) {
	d := newPluginTrial(t)
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	pid := d.pid("echo")
	d.side.key(plugin.Key{Key: "b"})
	d.side.key(plugin.Key{Key: "a"})
	d.until("badge and input", func() bool { return len(d.asks) == 1 && d.tabs[0].Badge == "3" })
	d.side.key(plugin.Key{Key: "a"})
	d.until("another input", func() bool { return len(d.asks) == 2 })
	d.side.input(plugin.Input{ID: "q"}) // to the first one, as it was on its way
	d.side.key(plugin.Key{Key: "c"})
	d.until("the error", func() bool { return len(d.asks) == 3 && d.tabs[0].Error != "" })
	if got := d.tabs[0]; got != (wire.PluginTab{Name: "echo", Title: "The echo", Error: "it broke"}) || d.asks[2] != nil {
		t.Errorf("crashed: %+v, asks %+v", got, d.asks[2])
	}
	d.side.key(plugin.Key{Key: ","})
	d.until("the key", func() bool { return slices.Equal(d.unused, []string{","}) })
	d.until("the next one's last rows", func() bool {
		return d.tabs[0].Error == "" && d.pid("echo") != pid && len(d.lines("echo", "visible")) == 1
	})

	d.side.crashed(d.side.tab("echo"), "for good", true)
	d.until("stopped", func() bool { return d.tabs[0].Stopped })
	d.side.show(wire.PluginShow{})
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	d.until("started again", func() bool { return !d.tabs[0].Stopped })
}

func TestPluginsTurnedOnAndOff(t *testing.T) {
	d := newPluginTrial(t)
	pluginInstall(t, d.paths, "more", "more")
	pluginInstall(t, d.paths, "copy", "other")
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	first := d.pid("echo")

	d.plugins.enable([]string{"changes", "more", "copy", "absent", "echo"})
	d.until("the tabs", func() bool { return len(d.tabs) == 5 })
	for i, want := range []wire.PluginTab{
		{Name: "changes", Title: "Changes"},
		{Name: "more", Title: "The more"},
		{Name: "copy", Title: "copy", Stopped: true, Error: d.paths.Plugin("copy") + ` has the plugin "other", so the folder needs that name`},
		{Name: "absent", Title: "absent", Stopped: true, Error: `the plugin "absent" isn't installed`},
		{Name: "echo", Title: "The echo"},
	} {
		if got := d.tabs[i]; got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}
	d.side.key(plugin.Key{Key: "still"})
	d.gets("echo", `{"type":"key","key":"still"}`)
	if d.pid("echo") != first {
		t.Error("it was started again")
	}

	d.side.show(wire.PluginShow{Plugin: "absent"})
	d.side.key(plugin.Key{Key: ","})
	d.until("the key", func() bool { return slices.Equal(d.unused, []string{","}) })
	pluginInstall(t, d.paths, "absent", "absent")
	d.side.show(wire.PluginShow{Plugin: "absent", Cols: 40, Rows: 50})
	second := d.pid("absent")
	d.until("its title", func() bool { return d.tabs[3] == wire.PluginTab{Name: "absent", Title: "The absent"} })

	d.plugins.enable([]string{"echo"})
	d.until("one tab", func() bool { return len(d.tabs) == 1 })
	pluginGone(t, second)
	if d.side.shown != "" {
		t.Errorf("%s is shown", d.side.shown)
	}
	d.plugins.enable(nil)
	d.until("no tab", func() bool { return len(d.tabs) == 0 })
	pluginGone(t, first)
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50}) // the pane doesn't know yet
	if d.side.used() || d.side.shown != "" {
		t.Error("a plugin that is off was shown")
	}
}

func TestPluginDrawsTooMuch(t *testing.T) {
	d := newPluginTrial(t)
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	d.pid("echo")
	before := d.drawn
	d.side.key(plugin.Key{Key: "f"})
	d.gets("echo", `{"type":"key","key":"f"}`)
	d.side.key(plugin.Key{Key: "j"})
	d.gets("echo", `{"type":"key","key":"j"}`)
	if n := d.drawn - before; n > 250 {
		t.Errorf("%d of 501 renders were sent", n)
	}
	d.side.key(plugin.Key{Key: "h"})
	d.until("the error", func() bool { return len(d.tabs) == 1 && d.tabs[0].Error == "this plugin has too much to show" })
	d.side.key(plugin.Key{Key: "j"})
	d.until("rows again", func() bool { return d.tabs[0].Error == "" })
}

// The whole daemon, with two sidecars that are both shown.
func TestPluginsInTheDaemon(t *testing.T) {
	p := pluginIsolate(t)
	pluginInstall(t, p, "echo", "echo")
	s := rextest.New(t)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	_, one := s.AddTab(s.AddSession("one"), "one")
	_, two := s.AddTab(s.AddSession("two"), "two")
	uiMust(t, config.Set(p.Settings(), "sidecar.auto_show", false))
	ended := start(t, p, "1", false)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	open := func(block string) (*wire.Client, *pluginPane) {
		c := hook(t, p.Socket(), block)
		failed, _ := errors.AsType[*wire.Error](c.Call(ctx, wire.MethodPluginShow, wire.PluginShow{}, nil))
		if failed == nil || failed.Code != wire.CodeBadParams {
			t.Errorf("a plugin before the follow: %v", failed)
		}
		var now wire.SessionFollowed
		uiMust(t, c.Call(ctx, wire.MethodSessionFollow, nil, &now))
		if len(now.Plugins) != 0 {
			t.Errorf("tabs at the start: %+v", now)
		}
		return c, &pluginPane{t: t, came: c.Events(), renders: map[string]plugin.Render{}}
	}
	first, left := open(one)
	second, right := open(two)
	uiMust(t, config.Set(p.Settings(), "plugins", []string{"echo"}))
	for _, pane := range []*pluginPane{left, right} {
		pane.until("its tab", func() bool { return len(pane.tabs) == 1 })
	}
	show := wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50}
	uiMust(t, first.Call(ctx, wire.MethodPluginShow, show, nil), second.Call(ctx, wire.MethodPluginShow, show, nil))
	leftPID, rightPID := left.pid("echo"), right.pid("echo")
	if leftPID == rightPID {
		t.Error("both have the same process")
	}
	uiMust(t,
		first.Call(ctx, wire.MethodPluginKey, plugin.Key{Key: "b"}, nil),
		second.Call(ctx, wire.MethodPluginClick, plugin.Click{ID: "row"}, nil),
		second.Call(ctx, wire.MethodPluginInput, plugin.Input{ID: "q"}, nil),
	)
	left.gets("echo", `{"type":"key","key":"b"}`)
	left.until("its badge", func() bool { return left.tabs[0].Badge == "3" })
	right.gets("echo", `{"type":"input","id":"q"}`)
	if len(right.lines("echo", "key")) != 0 || len(left.lines("echo", "click")) != 0 || right.tabs[0].Badge != "" {
		t.Error("one sidecar got what is the other's")
	}

	uiMust(t, second.Call(ctx, wire.MethodPluginKey, plugin.Key{Key: "o"}, nil))
	eventually(t, "the float", func() bool { return len(s.Calls("session.new_layer")) == 1 })
	if label := openPayload(t, s, "session.new_layer")["layout"].(map[string]any)["block"].(map[string]any)["label"]; label != "View: a.md" {
		t.Errorf("a float %q", label)
	}

	// Half of a change changes nothing.
	settings, err := os.ReadFile(p.Settings())
	// Renamed into place: the daemon could read a file that is cut short, and turn the plugin off.
	broken := p.Settings() + "~"
	uiMust(t, err, os.WriteFile(broken, append(settings, "plugins = ["...), 0o600), os.Rename(broken, p.Settings()))
	eventually(t, "the error in the log", func() bool {
		log, _ := os.ReadFile(p.Log())
		return strings.Contains(string(log), "settings not used")
	})
	uiMust(t, second.Call(ctx, wire.MethodPluginKey, plugin.Key{Key: "y"}, nil))
	right.gets("echo", `{"type":"key","key":"y"}`)
	if len(right.tabs) != 1 || right.pid("echo") != rightPID {
		t.Errorf("with broken settings the tabs are %+v", right.tabs)
	}

	first.Close()
	pluginGone(t, leftPID)
	uiMust(t, second.Call(ctx, wire.MethodPluginKey, plugin.Key{Key: "s"}, nil))
	right.until("it ignores its end", func() bool { return right.notice == "stubborn" })
	uiMust(t, second.Call(ctx, methodStop, nil, nil), result(t, "the daemon's end", ended))
	if !errors.Is(syscall.Kill(rightPID, 0), syscall.ESRCH) {
		t.Error("a plugin outlives the daemon")
	}
}

// pluginCalls runs the plugins' own processes until the test ends.
func pluginCalls(t *testing.T, shared *plugins) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	shared.daemon = ctx
	t.Cleanup(func() {
		cancel()
		if !waitFor(&shared.running, 10*time.Second) {
			t.Error("a plugin still runs")
		}
		actionLimit, actionIdle = wire.ActionLimit, 5*time.Minute
	})
}

func echoCall(action string, args map[string]string) wire.PluginCall {
	return wire.PluginCall{Plugin: "echo", Action: action, Args: args}
}

// callPID gives the process that answered.
func callPID(t *testing.T, shared *plugins) int {
	t.Helper()
	result, err := shared.call(t.Context(), echoCall("pid", map[string]string{"text": "hi"}))
	var got struct {
		PID  int
		Args map[string]string
	}
	uiMust(t, err, json.Unmarshal(result, &got))
	if got.Args["text"] != "hi" {
		t.Errorf("the plugin got %+v", got.Args)
	}
	return got.PID
}

func callFails(t *testing.T, shared *plugins, c wire.PluginCall, want string) {
	t.Helper()
	if _, err := shared.call(t.Context(), c); err == nil || err.Error() != want {
		t.Errorf("%s %s: %v, want %s", c.Plugin, c.Action, err, want)
	}
}

func (p *plugins) hasOwn(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.actions[name] != nil
}

func TestPluginCallWithoutSidecar(t *testing.T) {
	p := pluginIsolate(t)
	pluginInstall(t, p, "echo", "echo")
	shared := newPlugins(p, "/bin/raptorpack", slog.New(slog.DiscardHandler))
	pluginCalls(t, shared)
	callFails(t, shared, echoCall("pid", nil), `the plugin "echo" is off, so its actions can't be called`)
	shared.enable([]string{"echo"})
	callFails(t, shared, wire.PluginCall{Plugin: "absent", Action: "pid"}, `the plugin "absent" isn't installed`)
	callFails(t, shared, echoCall("nope", nil), `the plugin "echo" has no action "nope". Its actions are pid, fail, crash, slow`)
	callFails(t, shared, echoCall("pid", map[string]string{"txt": ""}), `the action "pid" has no argument "txt". Its arguments are text`)
	if shared.hasOwn("echo") {
		t.Error("started for a wrong call")
	}

	first := callPID(t, shared)
	if callPID(t, shared) != first {
		t.Error("the second call has another process")
	}
	callFails(t, shared, echoCall("fail", nil), "no such list")
	actionLimit = 200 * time.Millisecond
	callFails(t, shared, echoCall("slow", nil), `the plugin "echo" didn't answer within 200ms. `+plugin.MayBeDone)
	actionLimit = wire.ActionLimit
	if callPID(t, shared) != first {
		t.Error("a slow answer ended the process")
	}

	callFails(t, shared, echoCall("crash", nil), "it broke. "+plugin.MayBeDone)
	pluginGone(t, first)
	second := callPID(t, shared)
	if second == first {
		t.Error("no new process after the crash")
	}
	actionIdle = 50 * time.Millisecond
	callPID(t, shared)
	pluginGone(t, second)
	eventually(t, "the process is forgotten", func() bool { return !shared.hasOwn("echo") })
}

func TestPluginCallTurnedOff(t *testing.T) {
	p := pluginIsolate(t)
	pluginInstall(t, p, "echo", "echo")
	shared := newPlugins(p, "/bin/raptorpack", slog.New(slog.DiscardHandler))
	pluginCalls(t, shared)
	shared.enable([]string{"echo"})
	pid := callPID(t, shared)
	answer := make(chan error, 1)
	go func() {
		_, err := shared.call(context.Background(), echoCall("slow", nil))
		answer <- err
	}()
	eventually(t, "the slow call", func() bool {
		shared.mu.Lock()
		defer shared.mu.Unlock()
		return shared.actions["echo"].busy == 1
	})
	shared.enable(nil)
	pluginGone(t, pid)
	if err := result(t, "the slow call", answer); fmt.Sprint(err) != "the plugin has ended. "+plugin.MayBeDone {
		t.Errorf("the slow call: %v", err)
	}
	callFails(t, shared, echoCall("pid", nil), `the plugin "echo" is off, so its actions can't be called`)
	if shared.hasOwn("echo") {
		t.Error("a plugin that is off runs")
	}
}

func TestPluginCallWithSidecar(t *testing.T) {
	d := newPluginTrial(t)
	pluginCalls(t, d.plugins)
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	sidecar := d.pid("echo")
	if got := callPID(t, d.plugins); got != sidecar {
		t.Errorf("answered by %d, not by the sidecar's %d", got, sidecar)
	}
	d.gets("echo", `{"type":"call","id":"1","action":"pid","args":{"text":"hi"}}`)
	if d.plugins.hasOwn("echo") {
		t.Error("a process of its own beside the sidecar's")
	}
	callFails(t, d.plugins, echoCall("crash", nil), "it broke. "+plugin.MayBeDone)
	d.until("the error", func() bool { return len(d.tabs) == 1 && d.tabs[0].Error == "it broke" })

	d.stop()
	pluginGone(t, sidecar)
	if own := callPID(t, d.plugins); own == sidecar || !d.plugins.hasOwn("echo") {
		t.Error("not answered by a process of its own once the sidecar has closed")
	}
}

// TestPluginCallSidecarCloses closes the sidecar during a call that its process took.
func TestPluginCallSidecarCloses(t *testing.T) {
	d := newPluginTrial(t)
	pluginCalls(t, d.plugins)
	d.tab(true, "a", pluginAgent("a", 1))
	d.open()
	d.side.show(wire.PluginShow{Plugin: "echo", Cols: 40, Rows: 50})
	sidecar := d.pid("echo")
	answer := make(chan error, 1)
	go func() {
		_, err := d.plugins.call(context.Background(), echoCall("slow", nil))
		answer <- err
	}()
	d.gets("echo", `{"type":"call","id":"1","action":"slow"}`)
	d.stop()
	pluginGone(t, sidecar)
	if err := result(t, "the slow call", answer); fmt.Sprint(err) != "the plugin has ended. "+plugin.MayBeDone {
		t.Errorf("the slow call: %v", err)
	}
	if d.plugins.hasOwn("echo") {
		t.Error("the call was tried again in a process of its own")
	}
}

func TestTurnFiles(t *testing.T) {
	hunk := []transcript.Hunk{{NewStart: 1, NewLines: 1, Lines: []string{"+x"}}}
	turn := transcript.Turn{
		Order: []string{"/r/new", "/r/gone", "/r/part", "sub/relative"},
		Files: map[string]*transcript.FileEdit{
			"/r/new":       {Hunks: hunk, Added: 1, Created: true},
			"/r/gone":      {Created: true, Deleted: true},
			"/r/part":      {Hunks: hunk, Added: 9, Cut: true},
			"sub/relative": {Hunks: hunk},
		},
	}
	patch := func(name string) string {
		return fmt.Sprintf("diff --git a/%[1]s b/%[1]s\n--- a/%[1]s\n+++ b/%[1]s\n@@ -0,0 +1,1 @@\n+x\n", name)
	}
	want := []plugin.TurnFile{
		{Path: "/r/new", Status: "A", Added: 1, Patch: patch("new")},
		{Path: "/r/gone", Status: "D", Cut: true},
		{Path: "/r/part", Status: "M", Added: 9, Patch: patch("part"), Cut: true},
		{Path: "/r/cwd/sub/relative", Status: "M", Patch: patch("cwd/sub/relative")},
	}
	if got := turnFiles(turn, "/r/cwd", "/r"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestRepositoryWithoutCommits(t *testing.T) {
	p := isolate(t)
	testenv.Git(t)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	uiMust(t, err, exec.Command("git", "init", "-q", folder).Run(), os.Mkdir(filepath.Join(folder, "sub"), 0o700))
	if g := newSources(p).gitState(t.Context(), gitState{}, filepath.Join(folder, "sub")); g.root != folder || g.dir != filepath.Join(folder, ".git") {
		t.Errorf("got %+v", g)
	}
}
