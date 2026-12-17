package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// floatFolders are a repository behind a link, the plugin's data folder and one
// that no plugin may see.
func floatFolders(t *testing.T) (repo, link, data, other string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	uiMust(t, err)
	repo, link = filepath.Join(top, "repo"), filepath.Join(top, "link")
	data, other = filepath.Join(top, "data"), filepath.Join(top, "repo-other")
	for _, folder := range []string{filepath.Join(repo, "sub"), data, other} {
		uiMust(t, os.MkdirAll(folder, 0o700), os.WriteFile(filepath.Join(folder, "a.go"), nil, 0o600))
	}
	uiMust(t, os.Symlink(repo, link))
	return repo, link, data, other
}

func TestPluginFloat(t *testing.T) {
	repo, link, data, other := floatFolders(t)
	uiMust(t,
		os.Symlink(filepath.Join(other, "a.go"), filepath.Join(repo, "out.go")),
		os.Symlink(other, filepath.Join(repo, "outside")),
		os.Symlink(filepath.Join(other, "none"), filepath.Join(repo, "nothing")),
		os.Symlink(filepath.Join(repo, "sub", "a.go"), filepath.Join(repo, "in.go")),
		os.Symlink(filepath.Join(data, "a.go"), filepath.Join(other, "to-data")),
		os.Symlink(filepath.Join(other, "a.go"), filepath.Join(data, "out.patch")),
	)
	repository := plugin.Context{Repo: repo, Cwd: filepath.Join(repo, "sub")}
	file := filepath.Join(repo, "sub", "a.go")
	for _, c := range []struct {
		name    string
		open    plugin.Open
		context plugin.Context
		label   string
		args    []string
		err     string
	}{
		{"file", plugin.Open{Kind: "file", Path: file}, repository, "View: a.go", []string{"view", file}, ""},
		{"line", plugin.Open{Kind: "file", Path: "sub/a.go", Line: 7}, repository, "View: a.go", []string{"view", file, "7"}, ""},
		{"staged", plugin.Open{Kind: "diff", Path: "sub/a.go", Mode: "staged"}, repository, "Diff: a.go", []string{"diff", "staged", file}, ""},
		{"unstaged", plugin.Open{Kind: "diff", Path: file, Mode: "unstaged"}, repository, "Diff: a.go", []string{"diff", "unstaged", file}, ""},
		{"head", plugin.Open{Kind: "diff", Path: file, Mode: "head"}, repository, "Diff: a.go", []string{"diff", "head", file}, ""},
		{"base", plugin.Open{Kind: "diff", Path: file, Mode: "base", Base: "origin/main"}, repository, "Diff: a.go", []string{"diff", "base", file, "origin/main"}, ""},
		{"untracked", plugin.Open{Kind: "diff", Path: file, Mode: "untracked"}, repository, "Diff: a.go", []string{"diff", "untracked", file}, ""},
		{"patch", plugin.Open{Kind: "patch", Path: filepath.Join(data, "b.go.patch")}, repository, "Diff: b.go", []string{"diff", "patch", filepath.Join(data, "b.go.patch")}, ""},

		{"deleted", plugin.Open{Kind: "diff", Path: filepath.Join(link, "gone", "b.go"), Mode: "head"}, repository, "Diff: b.go", []string{"diff", "head", filepath.Join(repo, "gone", "b.go")}, ""},
		{"a file now in place of its folder", plugin.Open{Kind: "diff", Path: "sub/a.go/b.go", Mode: "head"}, repository, "Diff: b.go", []string{"diff", "head", filepath.Join(file, "b.go")}, ""},
		{"slash at the end", plugin.Open{Kind: "diff", Path: filepath.Join(repo, "sub") + "/", Mode: "untracked"}, repository, "Diff: sub", []string{"diff", "untracked", filepath.Join(repo, "sub")}, ""},
		{"folder behind a link", plugin.Open{Kind: "file", Path: "sub/a.go"}, plugin.Context{Cwd: link}, "View: a.go", []string{"view", file}, ""},
		{"link inside", plugin.Open{Kind: "file", Path: "in.go"}, repository, "View: in.go", []string{"view", filepath.Join(repo, "in.go")}, ""},
		{"name with an escape", plugin.Open{Kind: "diff", Path: "\x1b[31m-x y", Mode: "untracked"}, repository, "Diff: -x y", []string{"diff", "untracked", filepath.Join(repo, "\x1b[31m-x y")}, ""},
		{"own data, without an agent", plugin.Open{Kind: "file", Path: filepath.Join(data, "a.go")}, plugin.Context{}, "View: a.go", []string{"view", filepath.Join(data, "a.go")}, ""},

		{"diff of a link outside", plugin.Open{Kind: "diff", Path: "out.go", Mode: "untracked"}, repository, "Diff: out.go", []string{"diff", "untracked", filepath.Join(repo, "out.go")}, ""},
		{"diff of a link to nothing", plugin.Open{Kind: "diff", Path: "nothing", Mode: "head"}, repository, "Diff: nothing", []string{"diff", "head", filepath.Join(repo, "nothing")}, ""},

		{"option as base", plugin.Open{Kind: "diff", Path: file, Mode: "base", Base: "--output=x"}, repository, "", nil, "can't be a commit"},
		{"space in base", plugin.Open{Kind: "diff", Path: file, Mode: "base", Base: "main x"}, repository, "", nil, "can't be a commit"},
		{"outside", plugin.Open{Kind: "file", Path: filepath.Join(other, "a.go")}, repository, "", nil, "a.go isn't in the agent's repository or folder"},
		{"outside by ..", plugin.Open{Kind: "file", Path: "../repo-other/a.go"}, repository, "", nil, "isn't in"},
		{"link outside", plugin.Open{Kind: "file", Path: "out.go"}, repository, "", nil, "isn't in"},
		{"deleted behind a link outside", plugin.Open{Kind: "diff", Path: "outside/gone.go", Mode: "head"}, repository, "", nil, "isn't in"},
		{"link to nothing", plugin.Open{Kind: "file", Path: "nothing"}, repository, "", nil, "no such file"},
		{"relative without an agent", plugin.Open{Kind: "file", Path: "floats_test.go"}, plugin.Context{}, "", nil, "isn't in"},
		{"patch in the repository", plugin.Open{Kind: "patch", Path: file}, repository, "", nil, "a.go isn't in the plugin's data folder"},
		{"patch by a link", plugin.Open{Kind: "patch", Path: filepath.Join(data, "out.patch")}, repository, "", nil, "isn't in"},
		{"patch by a link to it", plugin.Open{Kind: "patch", Path: filepath.Join(other, "to-data")}, repository, "", nil, "isn't in"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := pluginFloat(c.open, c.context, data)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) || got.patch != "" {
					t.Errorf("got %+v, %v", got, err)
				}
				return
			}
			want := float{label: c.label, args: c.args, folder: data}
			if c.context.Repo != "" {
				want.folder = repo
			} else if c.context.Cwd != "" {
				want.folder = link
			}
			if c.open.Kind == "patch" {
				want.patch = c.open.Path
			}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got  %+v, %v\nwant %+v", got, err, want)
			}
		})
	}
}

// floatTrial is a daemon's floats on a fake Rex, with the plugin "echo" in the
// sidecar of a tab. The plugin's process is left out.
type floatTrial struct {
	*floats
	t       *testing.T
	rex     *rextest.Server
	paths   paths.Paths
	session string
	tab     string
	agent   string
	sidecar string
	repo    string
	data    string
	echo    *pluginTab
	side    *pluginTabs
	stop    func()
}

func newFloatTrial(t *testing.T) *floatTrial {
	t.Helper()
	s, p, session, tab, agent, sidecar := sidecarTab1(t)
	repo, _, _, _ := floatFolders(t)
	data := p.PluginData("echo")
	uiMust(t, os.MkdirAll(data, 0o700))
	data, err := filepath.EvalSymlinks(data)
	uiMust(t, err)
	d := &floatTrial{t: t, rex: s, paths: p, session: session, tab: tab, agent: agent, sidecar: sidecar, repo: repo, data: data}
	d.start()
	return d
}

// start is also for the next daemon, after stop.
func (d *floatTrial) start() {
	d.t.Helper()
	m := newModel("1", slog.New(slog.DiscardHandler), func() {})
	ctx, cancel := context.WithCancel(context.Background())
	f := newFloats(ctx, m, "/bin/raptorpack", uiLoad(d.t, d.paths.UI()))
	client, err := rex.Dial(testContext(d.t), d.rex.Socket)
	uiMust(d.t, err)
	done := make(chan struct{})
	go func() { m.follow(ctx, client); close(done) }()
	shared := newPlugins(d.paths, "", m.log)
	shared.floats = f
	d.floats = f
	d.side = shared.open(d.sidecar, func(string, json.RawMessage) {}, make(chan struct{}, 1))
	d.side.context = plugin.Context{Repo: d.repo, Cwd: d.repo}
	d.echo = &pluginTab{PluginTab: wire.PluginTab{Name: "echo"}, pending: map[string]any{}}
	d.stop = func() {
		cancel()
		<-done
		shared.running.Wait()
		f.running.Wait()
		client.Close()
	}
	d.t.Cleanup(d.stop)
	eventually(d.t, "the first picture", func() bool { return m.status().Rex.Connected })
}

func (d *floatTrial) ask(o plugin.Open) { d.side.received(d.echo, o) }

// recorded are the floats in ui.json, by label.
func (d *floatTrial) recorded() map[string]string {
	found := map[string]string{}
	for block, p := range d.ours(d.model.status().Rex.InstanceID) {
		found[p.Label] = block
	}
	return found
}

// shows waits until this is the one float, and gives its block ID.
func (d *floatTrial) shows(label string) string {
	d.t.Helper()
	eventually(d.t, label, func() bool {
		return slices.Equal(slices.Collect(maps.Keys(d.recorded())), []string{label})
	})
	block := d.recorded()[label]
	if d.window(block).WindowID != d.tab {
		d.t.Errorf("%s isn't over the sidecar's tab", label)
	}
	return block
}

func (d *floatTrial) window(block string) rex.Window { return sidecarWindow(d.t, d.rex, block) }

func (d *floatTrial) notice() string {
	d.t.Helper()
	text := ""
	eventually(d.t, "a notice", func() bool {
		d.side.mu.Lock()
		defer d.side.mu.Unlock()
		n, found := d.echo.pending[wire.EventPluginNotice].(wire.PluginNotice)
		text = n.Text
		return found
	})
	return text
}

func (d *floatTrial) patch(name string) plugin.Open {
	d.t.Helper()
	path := filepath.Join(d.data, name)
	uiMust(d.t, os.WriteFile(path, []byte("@@"), 0o600))
	return plugin.Open{Kind: "patch", Path: path}
}

// ends waits until the float's watcher has done all that it does.
func (d *floatTrial) ends() {
	d.t.Helper()
	if !waitFor(&d.side.shared.running, 10*time.Second) || !waitFor(&d.running, 10*time.Second) {
		d.t.Fatal("a float is still watched")
	}
}

func (d *floatTrial) expectFocus(what string, n int) {
	d.t.Helper()
	calls := d.rex.Calls("session.focus_block") // the fake refuses it, which is logged
	if len(calls) != n || n > 0 && (calls[n-1].BlockID != d.sidecar || calls[n-1].SessionID != d.session) {
		d.t.Errorf("%s: focused %+v", what, calls)
	}
}

func floatGone(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func TestFloatOpensAndCloses(t *testing.T) {
	d := newFloatTrial(t)
	d.ask(plugin.Open{Kind: "diff", Path: "sub/a.go", Mode: "base", Base: "main"})
	block := d.shows("Diff: a.go")
	want := map[string]any{
		"session_id": d.session, "window_id": d.tab, "bounds": []any{0.1, 0.075, 0.8, 0.85}, "focus": true,
		"layout": map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell", "label": "Diff: a.go", "options": map[string]any{
				"command": []any{
					"/usr/bin/env", "RAPTORPACK_HOME=" + os.Getenv("RAPTORPACK_HOME"), d.opener.binary,
					"diff", "base", filepath.Join(d.repo, "sub", "a.go"), "main",
				},
				"shell": "none", "cwd": d.repo,
			},
		}},
	}
	if got := openPayload(t, d.rex, "session.new_layer"); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	d.rex.ClosePane(block)
	d.ends()
	d.expectFocus("closed", 1)
	if got := d.recorded(); len(got) != 0 {
		t.Errorf("still recorded: %v", got)
	}
}

func TestFloatClosedBehindAnotherTab(t *testing.T) {
	d := newFloatTrial(t)
	patch := d.patch("a.go.patch")
	d.ask(patch)
	block := d.shows("Diff: a.go")
	d.rex.AddTab(d.session, "next")
	d.rex.ClosePane(block)
	d.ends()
	d.expectFocus("another tab is in front", 0)
	if !floatGone(patch.Path) || len(d.recorded()) != 0 {
		t.Error("not cleaned up")
	}
}

func TestFloatWhoseSidecarIsGone(t *testing.T) {
	d := newFloatTrial(t)
	patch := d.patch("a.go.patch")
	d.ask(patch)
	block := d.shows("Diff: a.go")
	d.rex.ClosePane(d.sidecar)
	d.rex.ClosePane(block)
	d.ends()
	d.expectFocus("no sidecar", 0)
	if !floatGone(patch.Path) {
		t.Error("the patch is still there")
	}

	d.ask(d.patch("a.go.patch"))
	if text := d.notice(); text != "the tab wasn't found" || !floatGone(patch.Path) {
		t.Errorf("notice %q", text)
	}
}

func TestFloatIsReplaced(t *testing.T) {
	d := newFloatTrial(t)
	foreign := d.rex.AddFloat(d.tab)
	d.rex.LabelPane(foreign, "Diff: of 1.x")
	patch := d.patch("a.go.patch")
	d.ask(patch)
	first := d.shows("Diff: a.go")
	d.ask(plugin.Open{Kind: "file", Path: "sub/a.go"})
	second := d.shows("View: a.go")
	eventually(t, "the end of the patch", func() bool { return floatGone(patch.Path) })

	// The same file for two floats, one after the other.
	patch = d.patch("b.go.patch")
	d.ask(patch)
	third := d.shows("Diff: b.go")
	d.ask(patch)
	eventually(t, "the same again", func() bool { return d.recorded()["Diff: b.go"] != third && len(d.recorded()) == 1 })
	fourth := d.shows("Diff: b.go")
	eventually(t, "the end of the third", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return len(d.patches) == 1
	})
	if floatGone(patch.Path) {
		t.Error("the replaced float's end deleted the new one's patch")
	}
	for _, old := range []string{first, second, third} {
		if d.window(old).WindowID != "" {
			t.Errorf("%s is still there", old)
		}
	}
	if d.window(foreign).WindowID == "" || d.window(d.agent).WindowID == "" {
		t.Error("closed a pane of another program")
	}
	d.expectFocus("replaced", 0)
	d.rex.ClosePane(fourth)
	d.ends()
	d.expectFocus("the last one closed", 1)
	if !floatGone(patch.Path) {
		t.Error("the patch is still there")
	}
}

func TestFloatThatCantReplace(t *testing.T) {
	d := newFloatTrial(t)
	d.ask(plugin.Open{Kind: "file", Path: "sub/a.go"})
	d.shows("View: a.go")
	d.rex.Refuse("session.new_layer", d.session, rex.CodeBadRequest)
	patch := d.patch("b.go.patch")
	d.ask(patch)
	if text := d.notice(); !strings.HasPrefix(text, `open "Diff: b.go": rex: `) {
		t.Errorf("notice %q", text)
	}
	d.ends()
	d.expectFocus("the old one closed and no new one came", 1)
	if !floatGone(patch.Path) {
		t.Error("the patch is still there")
	}
}

func TestFloatInAnotherSession(t *testing.T) {
	d := newFloatTrial(t)
	d.ask(plugin.Open{Kind: "file", Path: "sub/a.go"})
	d.shows("View: a.go")
	_, sidecar := d.rex.AddTab(d.rex.AddSession("other"), "other")
	eventually(t, "the other tab", func() bool { return d.model.tab(sidecar).id != "" })
	err := d.open(float{pane: sidecar, label: "View: b.go", folder: "/", args: []string{"view", "/b.go"}})
	if err != nil || len(d.recorded()) != 2 {
		t.Errorf("%v, recorded %v", err, d.recorded())
	}
}

func TestFloatThatTheUserMovedIntoASplit(t *testing.T) {
	d := newFloatTrial(t)
	d.ask(plugin.Open{Kind: "file", Path: "sub/a.go"})
	first := d.shows("View: a.go")
	tab, _ := d.rex.AddTab(d.session, "next")
	d.rex.MovePane(first, tab)
	d.ask(plugin.Open{Kind: "diff", Path: "sub/a.go", Mode: "head"})
	eventually(t, "the second", func() bool { return len(d.recorded()) == 2 })
	if d.window(first).WindowID != tab {
		t.Error("the user's split was closed")
	}
	calls := d.rex.Calls("session.new_layer")
	if !strings.Contains(string(calls[1].Payload), `"focus":false`) {
		t.Errorf("another tab is in front: %s", calls[1].Payload)
	}
}

func TestFloatRefused(t *testing.T) {
	d := newFloatTrial(t)
	d.ask(plugin.Open{Kind: "patch", Path: filepath.Join(d.repo, "sub", "a.go")})
	if text := d.notice(); text != "a.go isn't in the plugin's data folder" {
		t.Errorf("notice %q", text)
	}
	if floatGone(filepath.Join(d.repo, "sub", "a.go")) || len(d.rex.Calls("session.new_layer")) != 0 {
		t.Error("deleted or opened a file outside")
	}
}

func TestFloatsAtOnce(t *testing.T) {
	d := newFloatTrial(t)
	// Each has its own file, or one's end could delete another's.
	a, b, c := d.patch("a.go.patch"), d.patch("b.go.patch"), d.patch("c.go.patch")
	d.mu.Lock() // as if Rex were slow
	for _, o := range []plugin.Open{a, b, c} {
		d.ask(o)
	}
	d.mu.Unlock()
	d.shows("Diff: c.go")
	eventually(t, "the end of the others", func() bool { return floatGone(a.Path) && floatGone(b.Path) })
	if n := len(d.rex.Calls("session.new_layer")); n > 2 {
		t.Errorf("%d floats for what a person can't see", n)
	}
	if floatGone(c.Path) {
		t.Error("the last one's patch is gone")
	}
}

func TestFloatOfAStoppedDaemon(t *testing.T) {
	d := newFloatTrial(t)
	patch := d.patch("a.go.patch")
	d.ask(patch)
	first := d.shows("Diff: a.go")
	d.stop()
	if !floatGone(patch.Path) || d.window(first).WindowID == "" {
		t.Error("the patch is still there, or the float isn't")
	}
	d.expectFocus("the daemon's end", 0)

	d.start()
	d.ask(plugin.Open{Kind: "file", Path: "sub/a.go"})
	second := d.shows("View: a.go")
	if d.window(first).WindowID != "" {
		t.Error("the next daemon doesn't know the float")
	}
	d.stop()
	d.rex.ClosePane(second)
	d.start()
	d.ask(plugin.Open{Kind: "diff", Path: "sub/a.go", Mode: "head"})
	d.shows("Diff: a.go")
}

func TestFloatStaysWhileRexIsAway(t *testing.T) {
	d := newFloatTrial(t)
	d.every = 10 * time.Millisecond
	patch := d.patch("a.go.patch")
	d.ask(patch)
	block := d.shows("Diff: a.go")
	d.rex.Refuse("session.view", d.session, rex.CodeConflict)
	before := len(d.rex.Calls("session.view"))
	eventually(t, "more looks", func() bool { return len(d.rex.Calls("session.view")) > before+2 })
	d.rex.Refuse("session.view", d.session, "")
	d.rex.DropConnections()
	eventually(t, "the connection", func() bool { return len(d.rex.Calls("session.bootstrap")) == 2 })
	if floatGone(patch.Path) || d.shows("Diff: a.go") != block {
		t.Error("the float counts as closed")
	}
	d.rex.ClosePane(block)
	d.ends()
	d.expectFocus("closed after that", 1)
}

// ownFloats calls the methods that open our own floats, from a pane.
func ownFloats(t *testing.T, f *floats, from string) func(method, params string) *wire.Error {
	t.Helper()
	s := newServer("1", slog.New(slog.DiscardHandler))
	f.handle(s, "/home")
	return func(method, params string) *wire.Error {
		_, failed := s.handlers[method](t.Context(), wire.Hello{Block: from}, json.RawMessage(params))
		return failed
	}
}

func TestOwnFloats(t *testing.T) {
	d := newFloatTrial(t)
	call := ownFloats(t, d.floats, d.sidecar)
	ok := func(method, params string) {
		t.Helper()
		if failed := call(method, params); failed != nil {
			t.Fatalf("%s %s: %v", method, params, failed)
		}
	}
	ok(wire.MethodSettingsOpen, "") // from the sidecar, without params
	settings := d.shows("raptorpack: Settings")
	options := openPayload(t, d.rex, "session.new_layer")["layout"].(map[string]any)["block"].(map[string]any)["options"].(map[string]any)
	command := options["command"].([]any)
	if options["cwd"] != "/home" || !reflect.DeepEqual(command[len(command)-3:], []any{d.opener.binary, "pane", "settings"}) {
		t.Errorf("runs %v", options)
	}

	// All floats of ours replace each other.
	ok(wire.MethodSettingsOpen, "null")
	eventually(t, "the second one", func() bool { return d.recorded()["raptorpack: Settings"] != settings })
	d.ask(plugin.Open{Kind: "file", Path: "sub/a.go"})
	d.shows("View: a.go")
	ok(wire.MethodLeafInstall, `{"block_id": "`+d.sidecar+`", "session_id": "none"}`)
	d.shows("View: Install leaf")
	ok(wire.MethodSettingsOpen, `{"block_id": "`+d.sidecar+`"}`)
	last := d.shows("raptorpack: Settings")
	if n := len(d.window(last).Layers); n != 2 {
		t.Errorf("%d layers in the tab", n)
	}
	d.expectFocus("replaced", 0)
	d.rex.ClosePane(last)
	d.ends()
	d.expectFocus("closed", 1)

	for params, code := range map[string]string{
		"3": wire.CodeBadParams, `{"block_id": "block:none"}`: wire.CodeFailed, `{"session_id": "none"}`: wire.CodeFailed,
	} {
		if failed := call(wire.MethodSettingsOpen, params); failed == nil || failed.Code != code {
			t.Errorf("%s: %v", params, failed)
		}
	}
	if failed := ownFloats(t, d.floats, "")(wire.MethodSettingsOpen, ""); failed == nil || failed.Code != wire.CodeBadParams {
		t.Errorf("without a pane: %v", failed)
	}
}

func TestOwnFloatOverTheShownTab(t *testing.T) {
	d := newFloatTrial(t)
	d.rex.AddTab(d.session, "behind")
	d.rex.AddTab(d.rex.AddSession("other"), "of another session")
	d.rex.Focus(d.sidecar)
	if failed := ownFloats(t, d.floats, "block:none")(wire.MethodSettingsOpen, `{"session_id": "`+d.session+`"}`); failed != nil {
		t.Fatal(failed)
	}
	d.rex.ClosePane(d.shows("raptorpack: Settings"))
	d.ends()
	d.expectFocus("the pane that had it", 1)
}

func TestFloatWithoutRex(t *testing.T) {
	m := newModel("1", slog.New(slog.DiscardHandler), func() {})
	f := newFloats(t.Context(), m, "/bin/raptorpack", uiLoad(t, filepath.Join(t.TempDir(), "ui.json")))
	if err := f.open(float{pane: "block:1"}); err == nil || err.Error() != "the daemon isn't connected to Rex" {
		t.Errorf("got %v", err)
	}
	if failed := ownFloats(t, f, "block:1")(wire.MethodSettingsOpen, ""); failed == nil || failed.Code != wire.CodeNoAgent {
		t.Errorf("got %v", failed)
	}
}

func TestHubAnswerInAFloat(t *testing.T) {
	d := newTalkTrial(t)
	side := d.opens("Sidecar: api")
	opens := func(run string) error {
		return d.call(side, wire.MethodViewOpen, wire.ViewOpen{Run: run}, nil)
	}
	wantRefused(t, "no folder yet", opens("codex-a1"), "failed", "codex-a1 has no saved answer")

	folder := d.p.Hub()
	outside := filepath.Join(d.p.State, "notes.md")
	uiMust(t,
		os.MkdirAll(filepath.Join(folder, "agy-folder.md"), 0o700),
		os.WriteFile(outside, []byte("x"), 0o600),
		os.WriteFile(d.p.HubAnswer("codex-a1"), []byte("# Done"), 0o600),
		os.WriteFile(d.p.HubErr("codex-err"), []byte("x"), 0o600),
		os.WriteFile(d.p.HubAnswer("codex-empty"), nil, 0o600),
		os.Symlink(d.p.Database(), d.p.HubAnswer("codex-link")),
		os.Symlink(d.p.HubAnswer("codex-a1"), d.p.HubAnswer("codex-near")),
	)
	for _, run := range []string{"codex-none", "codex-err", "codex-empty", "codex-link", "codex-near", "agy-folder"} {
		wantRefused(t, run, opens(run), "failed", run+" has no saved answer")
	}
	for _, run := range []string{"../notes", "..", ".", "/etc/passwd", "codex-a1.md", "codex-a1/../codex-a1", "--install-leaf", "-a", "codex-a1\n", "Codex-a1"} {
		wantRefused(t, run, opens(run), "bad_params", "")
	}
	if n := len(d.rex.Calls("session.new_layer")); n != 0 {
		t.Fatalf("%d floats", n)
	}

	uiMust(t, opens("codex-a1"))
	block, text, path := d.page("View: answer of codex-a1")
	if path != d.p.HubAnswer("codex-a1") || text != "# Done" {
		t.Errorf("shows %s with %q", path, text)
	}
	d.rex.ClosePane(block)
	if !waitFor(&d.floats.running, 10*time.Second) || floatGone(path) {
		t.Error("the answer was deleted with its float, or the float is still watched")
	}

	uiMust(t, os.Rename(folder, folder+"-moved"), os.Symlink(folder+"-moved", folder))
	wantRefused(t, "behind a linked folder", opens("codex-a1"), "failed", "no saved answer")
}
