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
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// floatTrial is a daemon's floats on a fake Rex, beside the sidecar of a tab.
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
	stop    func()
}

func newFloatTrial(t *testing.T) *floatTrial {
	t.Helper()
	s, p, session, tab, agent, sidecar := sidecarTab1(t)
	repo, err := filepath.EvalSymlinks(t.TempDir())
	uiMust(t, err, os.MkdirAll(p.State, 0o700))
	d := &floatTrial{t: t, rex: s, paths: p, session: session, tab: tab, agent: agent, sidecar: sidecar, repo: repo}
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
	d.floats = f
	d.stop = func() {
		cancel()
		<-done
		f.running.Wait()
		client.Close()
	}
	d.t.Cleanup(d.stop)
	eventually(d.t, "the first picture", func() bool { return m.status().Rex.Connected })
}

// view is a float over the sidecar's tab that shows a file of the repository.
func (d *floatTrial) view(name string) float {
	return float{pane: d.sidecar, label: viewLabel + name, folder: d.repo, args: []string{"view", filepath.Join(d.repo, name)}}
}

// patch is a float of a patch file, which goes with the float.
func (d *floatTrial) patch(name string) float {
	d.t.Helper()
	path := filepath.Join(d.repo, name+".patch")
	uiMust(d.t, os.WriteFile(path, []byte("@@"), 0o600))
	return float{pane: d.sidecar, label: diffLabel + name, folder: d.repo, args: []string{"diff", "patch", path}, patch: path}
}

func (d *floatTrial) ask(p float) {
	d.t.Helper()
	uiMust(d.t, d.open(p))
}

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

// ends waits until the float's watcher has done all that it does.
func (d *floatTrial) ends() {
	d.t.Helper()
	if !waitFor(&d.running, 10*time.Second) {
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
	d.ask(d.view("a.go"))
	block := d.shows("View: a.go")
	want := map[string]any{
		"session_id": d.session, "window_id": d.tab, "bounds": []any{0.1, 0.075, 0.8, 0.85}, "focus": true,
		"layout": map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell", "label": "View: a.go", "options": map[string]any{
				"command": []any{
					"/usr/bin/env", "RAPTORPACK_HOME=" + os.Getenv("RAPTORPACK_HOME"), d.opener.binary,
					"view", filepath.Join(d.repo, "a.go"),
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
	patch := d.patch("a.go")
	d.ask(patch)
	block := d.shows("Diff: a.go")
	d.rex.AddTab(d.session, "next")
	d.rex.ClosePane(block)
	d.ends()
	d.expectFocus("another tab is in front", 0)
	if !floatGone(patch.patch) || len(d.recorded()) != 0 {
		t.Error("not cleaned up")
	}
}

func TestFloatWhoseSidecarIsGone(t *testing.T) {
	d := newFloatTrial(t)
	patch := d.patch("a.go")
	d.ask(patch)
	block := d.shows("Diff: a.go")
	d.rex.ClosePane(d.sidecar)
	d.rex.ClosePane(block)
	d.ends()
	d.expectFocus("no sidecar", 0)
	if !floatGone(patch.patch) {
		t.Error("the patch is still there")
	}

	patch = d.patch("a.go")
	if err := d.open(patch); err == nil || err.Error() != "the tab wasn't found" || !floatGone(patch.patch) {
		t.Errorf("got %v", err)
	}
}

func TestFloatIsReplaced(t *testing.T) {
	d := newFloatTrial(t)
	foreign := d.rex.AddFloat(d.tab)
	d.rex.LabelPane(foreign, "Diff: of 1.x")
	patch := d.patch("a.go")
	d.ask(patch)
	first := d.shows("Diff: a.go")
	d.ask(d.view("a.go"))
	second := d.shows("View: a.go")
	eventually(t, "the end of the patch", func() bool { return floatGone(patch.patch) })
	if d.window(first).WindowID != "" {
		t.Errorf("%s is still there", first)
	}
	if d.window(foreign).WindowID == "" || d.window(d.agent).WindowID == "" {
		t.Error("closed a pane of another program")
	}
	d.expectFocus("replaced", 0)
	d.rex.ClosePane(second)
	d.ends()
	d.expectFocus("the last one closed", 1)
}

func TestFloatThatCantReplace(t *testing.T) {
	d := newFloatTrial(t)
	d.ask(d.view("a.go"))
	d.shows("View: a.go")
	d.rex.Refuse("session.new_layer", d.session, rex.CodeBadRequest)
	patch := d.patch("b.go")
	if err := d.open(patch); err == nil || !strings.HasPrefix(err.Error(), `open "Diff: b.go": rex: `) {
		t.Errorf("got %v", err)
	}
	d.ends()
	d.expectFocus("the old one closed and no new one came", 1)
	if !floatGone(patch.patch) {
		t.Error("the patch is still there")
	}
}

func TestFloatInAnotherSession(t *testing.T) {
	d := newFloatTrial(t)
	d.ask(d.view("a.go"))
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
	d.ask(d.view("a.go"))
	first := d.shows("View: a.go")
	tab, _ := d.rex.AddTab(d.session, "next")
	d.rex.MovePane(first, tab)
	d.ask(d.view("b.go"))
	eventually(t, "the second", func() bool { return len(d.recorded()) == 2 })
	if d.window(first).WindowID != tab {
		t.Error("the user's split was closed")
	}
	calls := d.rex.Calls("session.new_layer")
	if !strings.Contains(string(calls[1].Payload), `"focus":false`) {
		t.Errorf("another tab is in front: %s", calls[1].Payload)
	}
}

func TestFloatOfAStoppedDaemon(t *testing.T) {
	d := newFloatTrial(t)
	patch := d.patch("a.go")
	d.ask(patch)
	first := d.shows("Diff: a.go")
	d.stop()
	if !floatGone(patch.patch) || d.window(first).WindowID == "" {
		t.Error("the patch is still there, or the float isn't")
	}
	d.expectFocus("the daemon's end", 0)

	d.start()
	d.ask(d.view("a.go"))
	second := d.shows("View: a.go")
	if d.window(first).WindowID != "" {
		t.Error("the next daemon doesn't know the float")
	}
	d.stop()
	d.rex.ClosePane(second)
	d.start()
	d.ask(d.view("b.go"))
	d.shows("View: b.go")
}

func TestFloatStaysWhileRexIsAway(t *testing.T) {
	d := newFloatTrial(t)
	d.every = 10 * time.Millisecond
	patch := d.patch("a.go")
	d.ask(patch)
	block := d.shows("Diff: a.go")
	d.rex.Refuse("session.view", d.session, rex.CodeConflict)
	before := len(d.rex.Calls("session.view"))
	eventually(t, "more looks", func() bool { return len(d.rex.Calls("session.view")) > before+2 })
	d.rex.Refuse("session.view", d.session, "")
	d.rex.DropConnections()
	eventually(t, "the connection", func() bool { return len(d.rex.Calls("session.bootstrap")) == 2 })
	if floatGone(patch.patch) || d.shows("Diff: a.go") != block {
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
	settings := d.shows("RaptorPack: Settings")
	options := openPayload(t, d.rex, "session.new_layer")["layout"].(map[string]any)["block"].(map[string]any)["options"].(map[string]any)
	command := options["command"].([]any)
	if options["cwd"] != "/home" || !reflect.DeepEqual(command[len(command)-3:], []any{d.opener.binary, "pane", "settings"}) {
		t.Errorf("runs %v", options)
	}

	// All floats of ours replace each other.
	ok(wire.MethodSettingsOpen, "null")
	eventually(t, "the second one", func() bool { return d.recorded()["RaptorPack: Settings"] != settings })
	d.ask(d.view("a.go"))
	d.shows("View: a.go")
	ok(wire.MethodLeafInstall, `{"block_id": "`+d.sidecar+`", "session_id": "none"}`)
	d.shows("View: Install leaf")
	ok(wire.MethodSettingsOpen, `{"block_id": "`+d.sidecar+`"}`)
	last := d.shows("RaptorPack: Settings")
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
	d.rex.ClosePane(d.shows("RaptorPack: Settings"))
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
