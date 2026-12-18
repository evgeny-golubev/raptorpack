package changes

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// TestMain lets the test binary also be the plugin.
func TestMain(m *testing.M) {
	if os.Getenv("CHANGES_TEST_PLUGIN") != "" {
		if err := Run(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

var (
	often  = intervals{shown: 20 * time.Millisecond, hidden: 20 * time.Millisecond}
	seldom = intervals{shown: time.Hour, hidden: time.Hour}
)

// app is the other side of the protocol.
type app struct {
	t     *testing.T
	in    io.WriteCloser
	ended chan error // gets one value

	mu      sync.Mutex
	render  plugin.Render
	renders int
	badge   string
	unused  []string
	opened  []plugin.Open
	notices []string
}

func start(t *testing.T, every intervals) *app {
	t.Helper()
	return startIn(t, t.TempDir(), every)
}

func startIn(t *testing.T, data string, every intervals) *app {
	t.Helper()
	in, toPlugin := io.Pipe()
	fromPlugin, out := io.Pipe()
	a := &app{t: t, in: toPlugin, ended: make(chan error, 1)}
	go func() {
		err := serve(in, out, every)
		_ = out.Close()
		_ = in.Close()
		a.ended <- err
	}()
	a.begin(data, fromPlugin)
	t.Cleanup(a.close)
	return a
}

// startProcess is the plugin as the app runs it.
func startProcess(t *testing.T, data string) *app {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary)
	cmd.Env = append(os.Environ(), "CHANGES_TEST_PLUGIN=1")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	a := &app{t: t, in: in, ended: make(chan error, 1)}
	read := a.begin(data, out)
	go func() {
		<-read
		a.ended <- cmd.Wait()
	}()
	t.Cleanup(a.close)
	return a
}

func (a *app) begin(data string, out io.Reader) (read chan struct{}) {
	read = make(chan struct{})
	go func() {
		defer close(read)
		for r := plugin.NewReader(out); ; {
			m, err := r.Read()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					a.t.Errorf("from the plugin: %v", err)
				}
				return
			}
			a.take(m)
		}
	}()
	a.send(plugin.Init{Protocol: 1, Theme: "claude", Cols: 60, Rows: 40, DataDir: data})
	return read
}

func (a *app) take(m plugin.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch m := m.(type) {
	case plugin.Render:
		if reflect.DeepEqual(m, a.render) {
			a.t.Error("the same render again")
		}
		a.render = m
		a.renders++
	case plugin.Badge:
		if m.Text == a.badge {
			a.t.Errorf("the badge %q again", m.Text)
		}
		a.badge = m.Text
	case plugin.Unused:
		a.unused = append(a.unused, m.Key)
	case plugin.Open:
		a.opened = append(a.opened, m)
	case plugin.Notify:
		a.notices = append(a.notices, m.Text)
	default:
		a.t.Errorf("unexpected %T", m)
	}
}

func (a *app) send(messages ...plugin.Message) {
	a.t.Helper()
	for _, m := range messages {
		if err := plugin.Send(a.in, m); err != nil {
			a.t.Fatal(err)
		}
	}
}

// show is what the app sends when the tab is shown for the first time.
func (a *app) show(c plugin.Context) {
	a.t.Helper()
	a.send(c, plugin.Resize{Cols: 60, Rows: 40}, plugin.Visible{Visible: true})
}

func (a *app) keys(keys ...string) {
	a.t.Helper()
	for _, key := range keys {
		a.send(plugin.Key{Key: key})
	}
}

func (a *app) close() {
	_ = a.in.Close()
	select {
	case err := <-a.ended:
		if err != nil {
			a.t.Errorf("the plugin ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		a.t.Error("the plugin doesn't end")
	}
}

func (a *app) screen() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ui.Plain(uiRows(a.render))
}

// wait also makes sure that the rows are loaded.
func (a *app) wait(what string, ok func(screen string) bool) {
	a.t.Helper()
	defer func() {
		if a.t.Failed() {
			a.t.Logf("the screen:\n%s", a.screen())
		}
	}()
	testenv.Eventually(a.t, what, func() bool {
		now := a.screen()
		return now != "" && !strings.Contains(now, "Loading") && ok(now)
	})
}

// waitFor waits for a screen with all the texts.
func (a *app) waitFor(texts ...string) {
	a.t.Helper()
	a.wait(strings.Join(texts, ", "), func(screen string) bool {
		for _, text := range texts {
			if !strings.Contains(screen, text) {
				return false
			}
		}
		return true
	})
}

func (a *app) waitBadge(want string) {
	a.t.Helper()
	testenv.Eventually(a.t, "the badge "+want, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.badge == want
	})
}

// settled waits until the plugin has read all messages.
func (a *app) settled() {
	a.t.Helper()
	a.mu.Lock()
	before := len(a.unused)
	a.mu.Unlock()
	a.keys("nothing")
	testenv.Eventually(a.t, "an answer", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.unused) > before && a.unused[len(a.unused)-1] == "nothing"
	})
}

// clickOn clicks on the first part of a row that has the text.
func (a *app) clickOn(text string) {
	a.t.Helper()
	a.settled()
	a.mu.Lock()
	id := ""
	for _, row := range a.render.Rows {
		for _, span := range row {
			if id == "" && strings.Contains(span.Text, text) {
				id = span.ID
			}
		}
	}
	a.mu.Unlock()
	if id == "" {
		a.t.Fatalf("no click on %q in\n%s", text, a.screen())
	}
	a.send(plugin.Click{ID: id})
}

// nextOpen gives what do opens.
func (a *app) nextOpen(do func()) plugin.Open {
	a.t.Helper()
	a.mu.Lock()
	before := len(a.opened)
	a.mu.Unlock()
	do()
	a.settled()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.opened) != before+1 {
		a.t.Fatalf("opened %+v, and %d before", a.opened, before)
	}
	return a.opened[before]
}

func at(folder string) plugin.Context {
	return plugin.Context{Agent: "claude", Cwd: folder, Repo: folder, SessionID: "1"}
}

// changed is a repository with two changed files on the branch main.
func changed(t *testing.T) string {
	t.Helper()
	folder := repository(t)
	write(t, folder, "a.go", "1\n")
	write(t, folder, "lib/b.go", "1\n")
	commit(t, folder)
	write(t, folder, "a.go", "2\n")
	write(t, folder, "lib/b.go", "2\n")
	return folder
}

func TestFirstRows(t *testing.T) {
	folder := changed(t)
	a := start(t, seldom)
	a.send(at(folder), plugin.Resize{Cols: 60, Rows: 40})
	a.waitBadge("2")
	if got := a.screen(); got != "" {
		t.Errorf("drawn while hidden:\n%s", got)
	}
	a.send(plugin.Visible{Visible: true})
	a.waitFor("main", "+2 −2", "Last Turn", "Uncommitted", "Unstaged 2", "M a.go", "M b.go  lib")

	a.send(plugin.Resize{Cols: 24, Rows: 40})
	a.waitFor("Turn", "Local")
	for _, row := range strings.Split(a.screen(), "\n") {
		if ui.Width(row) > 24 {
			t.Errorf("too wide: %q", row)
		}
	}
}

func TestKeysAndClicks(t *testing.T) {
	folder := changed(t)
	a := start(t, seldom)
	a.show(at(folder))
	a.waitFor("M a.go")

	a.keys("j")
	a.waitFor("› M a.go")
	a.keys("down", "j")
	a.waitFor("› M b.go")
	a.keys("k", "up")
	a.waitFor("› M a.go")

	a.keys("t")
	a.waitFor("▾ lib", "Changed 2")
	a.keys("k")
	a.waitFor("› ▾ lib")
	a.keys("enter")
	a.waitFor("› ▸ lib (1)")
	a.clickOn("lib")
	a.waitFor("› ▾ lib")
	a.clickOn("≣")
	a.waitFor("Unstaged 2")

	a.keys("x", "esc", "g")
	a.settled()
	a.send(at(t.TempDir()))
	a.waitFor("No edits since your last prompt.")
	a.keys("j", "k", "up", "down", "enter")
	a.settled()
	a.mu.Lock()
	defer a.mu.Unlock()
	if got, want := strings.Join(a.unused, " "), "x esc g nothing j k up down enter nothing"; !strings.HasSuffix(got, want) {
		t.Errorf("unused are %q, want %q at the end", got, want)
	}
	if a.notices != nil || a.opened != nil {
		t.Errorf("notices %q, opened %+v", a.notices, a.opened)
	}
}

func TestSelectionStays(t *testing.T) {
	folder := changed(t)
	write(t, folder, "new.go", "")
	a := start(t, often)
	a.show(at(folder))
	a.waitFor("A new.go")
	a.keys("t")
	a.waitFor("▾ lib")
	a.keys("j", "j", "j", "j")
	a.waitFor("› new.go")
	if got := a.nextOpen(func() { a.keys("enter") }); got.Mode != "untracked" {
		t.Errorf("opened %+v", got)
	}
	do(t, folder, "add", "new.go")
	write(t, folder, "later.go", "")
	a.waitFor("later.go", "› new.go")
	if got := a.nextOpen(func() { a.keys("enter") }); got.Mode != "head" || filepath.Base(got.Path) != "new.go" {
		t.Errorf("opened %+v", got)
	}
}

func TestScopeChange(t *testing.T) {
	folder := repository(t)
	commit(t, folder)
	base := do(t, folder, "rev-parse", "HEAD")
	do(t, folder, "checkout", "-q", "-b", "feature")
	write(t, folder, "done.go", "1\n")
	commit(t, folder)
	write(t, folder, "new.go", "1\n")
	a := start(t, seldom)
	c := at(folder)
	c.TurnFiles = []plugin.TurnFile{{Path: folder + "/edited.go", Status: "M", Added: 1, Patch: "@@"}}
	a.show(c)
	a.waitFor("Unstaged 1", "A new.go")
	a.keys("s")
	a.waitFor("Changed 2", "vs main", "A done.go")
	a.keys("j")
	got := a.nextOpen(func() { a.keys("enter") })
	if want := (plugin.Open{Kind: "diff", Path: folder + "/done.go", Mode: "base", Base: base}); got != want {
		t.Errorf("opened %+v, want %+v", got, want)
	}
	a.keys("s")
	a.waitFor("Changed 1", "M edited.go")
	a.clickOn("Uncommitted")
	a.waitFor("A new.go")
	a.clickOn("Branch")
	a.waitFor("› A done.go") // each scope keeps its own

	do(t, folder, "checkout", "-q", "main")
	a.send(plugin.Visible{}, plugin.Visible{Visible: true})
	a.waitFor("M edited.go")
	do(t, folder, "checkout", "-q", "feature")
	a.send(plugin.Visible{}, plugin.Visible{Visible: true})
	a.waitFor("A done.go")
}

func TestAnotherRepository(t *testing.T) {
	folder := changed(t)
	other := t.TempDir()
	do(t, other, "init", "-q", "-b", "trunk")
	write(t, other, "lib/a", "")
	a := start(t, seldom)
	a.show(at(folder))
	a.waitFor("M a.go")
	a.keys("t", "j", "enter")
	a.waitFor("main", "› ▸ lib (1)")

	a.send(at(other))
	a.waitFor("trunk", "▾ lib")
	a.waitBadge("1")
	if got := a.screen(); strings.Contains(got, "›") || strings.Contains(got, "a.go") {
		t.Errorf("left of the other repository:\n%s", got)
	}
	a.send(at(folder))
	a.waitFor("main", "▸ lib (1)")

	// The same repository, but another agent.
	c := at(folder)
	c.SessionID, c.TurnFiles = "2", []plugin.TurnFile{{Path: folder + "/its.go", Status: "A"}}
	a.keys("s")
	a.waitFor("No edits")
	unknown := at(folder)
	unknown.TurnUnknown = true
	a.send(unknown)
	a.waitFor("The last turn isn't known")
	a.send(c)
	a.waitFor("its.go")
	c.TurnFiles = append(c.TurnFiles[:1:1], plugin.TurnFile{Path: folder + "/more.go", Status: "A"})
	a.send(c)
	a.waitFor("more.go")
}

func TestEnterWithoutASelection(t *testing.T) {
	folder := changed(t)
	for shown, c := range map[string]struct{ keys, want string }{
		"M a.go": {"", "a.go"},
		"▾ lib":  {"t", "lib/b.go"}, // the folder comes first
	} {
		a := start(t, seldom)
		a.show(at(folder))
		a.keys(strings.Fields(c.keys)...)
		a.waitFor(shown)
		if got := a.nextOpen(func() { a.keys("enter") }); got.Path != filepath.Join(folder, c.want) {
			t.Errorf("at %s it opened %+v", shown, got)
		}
	}
}

func TestOpen(t *testing.T) {
	folder := changed(t)
	do(t, folder, "add", "a.go")
	write(t, folder, "new.go", "")
	data := filepath.Join(t.TempDir(), "a[") // no valid pattern
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	a := startIn(t, data, seldom)
	c := at(folder)
	c.TurnFiles = []plugin.TurnFile{
		{Path: folder + "/lib/whole.go", Status: "M", Patch: "@@ 1"},
		{Path: folder + "/a.go", Status: "M", Cut: true, Patch: "@@ part"},
		{Path: folder + "/committed.go", Status: "M", Cut: true},
		{Path: folder + "/" + strings.Repeat("ü", 120) + ".go", Status: "M", Patch: "@@ 2"},
	}
	a.show(c)
	a.waitFor("a.go")

	diff := func(name, mode string) {
		t.Helper()
		got := a.nextOpen(func() { a.clickOn(filepath.Base(name)) })
		if want := (plugin.Open{Kind: "diff", Path: filepath.Join(folder, name), Mode: mode}); got != want {
			t.Errorf("opened %+v, want %+v", got, want)
		}
	}
	diff("a.go", "staged")
	diff("lib/b.go", "unstaged")
	diff("new.go", "untracked")
	a.keys("t")
	a.waitFor("▾ lib")
	diff("a.go", "head")
	a.keys("t", "s")
	a.waitFor("a.go", "cut")
	diff("a.go", "head")

	patch := func(name, text string) string {
		t.Helper()
		got := a.nextOpen(func() { a.clickOn(name) })
		written, err := os.ReadFile(got.Path)
		inside, _ := filepath.Rel(data, got.Path)
		if err != nil || string(written) != text || got.Kind != "patch" || !filepath.IsLocal(inside) {
			t.Errorf("opened %+v with %q, %v", got, written, err)
		}
		return got.Path
	}
	first := patch("whole.go", "@@ 1")
	if filepath.Base(first) != "whole.go.patch" {
		t.Errorf("the patch is %s", first)
	}
	patch("üü", "@@ 2")

	// Used ones, as long as another process could still be about to write.
	age := func(path string, by time.Duration) {
		t.Helper()
		if err := os.Chtimes(filepath.Dir(path), time.Time{}, time.Now().Add(-by)); err != nil {
			t.Fatal(err)
		}
	}
	second, third, fourth := patch("whole.go", "@@ 1"), patch("whole.go", "@@ 1"), patch("whole.go", "@@ 1")
	for _, used := range []string{first, second} {
		if err := os.Remove(used); err != nil {
			t.Fatal(err)
		}
	}
	age(first, 2*time.Minute)
	age(third, 2*time.Minute)
	age(fourth, 25*time.Hour)
	patch("whole.go", "@@ 1")
	for path, want := range map[string]bool{first: false, second: true, third: true, fourth: false} {
		if _, err := os.Stat(filepath.Dir(path)); (err == nil) != want {
			t.Errorf("%s: %v", path, err)
		}
	}

	a.clickOn("committed.go")
	a.settled()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.notices) != 1 || !strings.Contains(a.notices[0], "No diff of committed.go") {
		t.Errorf("notices %q", a.notices)
	}
}

// settings reads what is saved in data.
func settings(t *testing.T, data string) string {
	t.Helper()
	text, err := os.ReadFile(SettingsFile(data))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(text)), "")
}

func TestTwoProcessesSave(t *testing.T) {
	folder := repository(t)
	const each = 20
	for i := range each {
		for _, side := range []string{"left", "right"} {
			write(t, folder, fmt.Sprintf("%s%02d/a", side, i), "")
		}
	}
	data := t.TempDir()
	first := startProcess(t, data)
	first.show(at(folder))
	first.waitFor("A a")
	first.keys("t")
	first.waitFor("▾ left00", "▾ right19")
	second := startProcess(t, data)
	second.show(at(folder))
	second.waitFor("▾ left00", "▾ right19") // the tree is a setting

	var folding sync.WaitGroup
	for side, a := range map[string]*app{"left": first, "right": second} {
		folding.Go(func() {
			for i := range each {
				id := itemID("folder", fmt.Sprintf("%s%02d", side, i))
				if err := plugin.Send(a.in, plugin.Click{ID: id}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	folding.Wait()
	for _, a := range []*app{first, second} {
		a.settled()
		a.send(plugin.Visible{}, plugin.Visible{Visible: true})
		a.wait("all folded", func(screen string) bool { return strings.Count(screen, "▸") == 2*each })
	}
}

func TestSavedSettings(t *testing.T) {
	folder := changed(t)
	gone, data := t.TempDir(), t.TempDir()
	write(t, data, "settings.json", fmt.Sprintf(`{"tree": true, "folded": {%q: {"x": true}, %q: {"lib": true}}}`, gone, folder))
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	a := startIn(t, data, seldom)
	a.show(at(folder))
	a.waitFor("▸ lib (1)")
	a.clickOn("lib")
	a.waitFor("▾ lib")
	a.settled()
	if got := settings(t, data); got != `{"tree":true}` {
		t.Errorf("saved %s", got)
	}

	write(t, data, "settings.json", "{broken")
	a.keys("enter")
	a.waitFor("▸ lib (1)")
	a.settled()
	if got, want := settings(t, data), fmt.Sprintf(`{"tree":false,"folded":{%q:{"lib":true}}}`, folder); got != want {
		t.Errorf("saved %s, want %s", got, want)
	}

	a = startIn(t, filepath.Join(data, "missing"), seldom)
	a.show(at(folder))
	a.waitFor("a.go")
	a.keys("t")
	a.waitFor("▾ lib")
	a.settled()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.notices) != 1 || a.notices[0] != "Can't save this: settings.json: no such file or directory" {
		t.Errorf("notices %q", a.notices)
	}
}

// A settings file that can't be read isn't replaced.
func TestUnreadableSettings(t *testing.T) {
	data := t.TempDir()
	write(t, data, "settings.json", `{"tree": true}`)
	path := SettingsFile(data)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	err := ChangeSaved(data, func(s *Saved) { s.Imported = true })
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error %v", err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0 {
		t.Fatalf("replaced: %v, %v", info, err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := settings(t, data); got != `{"tree":true}` {
		t.Errorf("settings %s", got)
	}
}

func TestSettingsLockedTooLong(t *testing.T) {
	folder, data := changed(t), t.TempDir()
	unlock, err := files.Lock(filepath.Join(data, "lock"), lockLimit)
	if err != nil {
		t.Fatal(err)
	}
	a := startIn(t, data, seldom)
	a.show(at(folder))
	a.waitFor("M a.go")
	a.keys("t")
	a.waitFor("▾ lib")
	a.settled()
	unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.notices) != 1 || !strings.HasPrefix(a.notices[0], "Can't save this: ") {
		t.Errorf("notices %q", a.notices)
	}
}

func TestRefresh(t *testing.T) {
	folder := changed(t)
	do(t, folder, "checkout", "-q", "-b", "feature")
	calls := stubGh(t, folder, "")
	a := start(t, often)
	a.show(at(folder))
	a.waitFor("M a.go")
	write(t, folder, "new.go", "")
	a.waitFor("A new.go")
	a.waitBadge("3")
	testenv.Eventually(t, "a call of gh", func() bool { return calls() == 1 })

	a.send(plugin.Visible{})
	a.settled()
	a.mu.Lock()
	renders := a.renders
	a.mu.Unlock()
	commit(t, folder)
	a.waitBadge("")
	a.mu.Lock()
	if a.renders != renders {
		t.Error("drawn while hidden")
	}
	a.mu.Unlock()
	a.send(plugin.Visible{Visible: true})
	a.waitFor("No uncommitted changes.")
	if got := calls(); got != 1 {
		t.Errorf("gh ran %d times after showing the tab again", got)
	}
}

func TestSlowGh(t *testing.T) {
	folder := changed(t)
	do(t, folder, "branch", "develop")
	do(t, folder, "checkout", "-q", "-b", "feature")
	calls := stubGh(t, folder, `{"number":12,"baseRefName":"develop","state":"OPEN"}`)
	wait := os.Getenv("GH_CALLS") + ".wait"
	write(t, filepath.Dir(wait), filepath.Base(wait), "")
	a := start(t, often)
	a.show(at(folder))
	a.waitFor("M a.go", "Branch")
	testenv.Eventually(t, "a call of gh", func() bool { return calls() == 1 })
	write(t, folder, "new.go", "")
	a.waitFor("A new.go")
	a.keys("s")
	a.waitFor("vs main", "A new.go")
	a.send(plugin.Visible{}, plugin.Visible{Visible: true})
	write(t, folder, "more.go", "")
	a.waitFor("vs main", "A more.go")
	if err := os.Remove(wait); err != nil {
		t.Fatal(err)
	}
	a.waitFor("PR", "vs develop · #12", "A more.go")
	if got := calls(); got != 1 {
		t.Errorf("gh ran %d times", got)
	}
}

func TestPullRequestAfterAnotherBranch(t *testing.T) {
	folder, other := changed(t), changed(t)
	do(t, folder, "branch", "develop")
	do(t, folder, "checkout", "-q", "-b", "feature")
	do(t, other, "checkout", "-q", "-b", "x")
	stubGh(t, folder, `{"number":12,"baseRefName":"develop","state":"OPEN"}`)
	a := start(t, seldom)
	a.show(at(folder))
	a.waitFor("M a.go", "PR")

	log := filepath.Join(t.TempDir(), "log")
	stub(t, "gh", "echo \"$PWD\" >> '"+log+"'; exit 1")
	failures := func() string {
		text, _ := os.ReadFile(log)
		return string(text)
	}
	checkout := func(args ...string) {
		do(t, folder, append([]string{"checkout", "-q"}, args...)...)
		a.send(plugin.Visible{}, plugin.Visible{Visible: true})
	}
	want := ""
	for _, c := range []struct {
		folder       string
		leave, again func()
	}{
		{other, func() { a.send(at(other)) }, func() { a.send(at(folder)) }},
		{folder, func() { checkout("-b", "y") }, func() { checkout("feature") }},
	} {
		c.leave()
		a.waitFor("M a.go", "Branch")
		want += c.folder + "\n"
		testenv.Eventually(t, "a failed call of gh", func() bool { return failures() == want })
		a.settled()
		c.again()
		a.waitFor("M a.go", "PR")
	}
	a.settled()
	if got := failures(); got != want {
		t.Errorf("gh ran in %q, want %q", got, want)
	}
}

func TestHiddenTabSeldomReads(t *testing.T) {
	folder := changed(t)
	a := start(t, intervals{shown: 20 * time.Millisecond, hidden: time.Hour})
	a.show(at(folder))
	a.waitFor("M a.go")
	a.send(plugin.Visible{})
	a.settled()
	time.Sleep(200 * time.Millisecond) // a reading that runs already may still end
	write(t, folder, "new.go", "")
	time.Sleep(300 * time.Millisecond)
	a.waitBadge("2")
	a.send(plugin.Visible{Visible: true})
	a.waitBadge("3")
}

func TestSlowGit(t *testing.T) {
	folder := changed(t)
	a := start(t, seldom)
	a.show(at(folder))
	a.waitFor("M a.go")
	quick := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	stub(t, "git", "exec /bin/sleep 60")
	a.send(plugin.Visible{}, plugin.Visible{Visible: true})
	a.keys("j")
	a.waitFor("› M a.go") // keys work meanwhile

	began := time.Now()
	other := t.TempDir()
	t.Setenv("PATH", quick)
	do(t, other, "init", "-q", "-b", "trunk")
	a.send(at(other))
	a.waitFor("trunk") // and another context doesn't wait for it
	if took := time.Since(began); took > runLimit/2 {
		t.Errorf("it took %v", took)
	}
}

func TestGitFails(t *testing.T) {
	folder := changed(t)
	a := start(t, often)
	a.show(at(folder))
	a.waitFor("M a.go")
	works := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	mark := filepath.Join(t.TempDir(), "mark")
	stub(t, "git", "echo x >>'"+mark+"'; echo 'out of order' >&2; exit 128")
	testenv.Eventually(t, "two refreshes", func() bool {
		ran, _ := os.ReadFile(mark)
		return strings.Count(string(ran), "x") > 6 // each runs it three times
	})
	a.settled()
	a.waitFor("main", "+2 −2", "out of order", "M a.go")
	a.keys("s")
	a.waitFor("No edits since your last prompt.")
	a.keys("s")
	a.waitFor("out of order")
	t.Setenv("PATH", works)
	a.wait("no error any more", func(screen string) bool {
		return strings.Contains(screen, "M a.go") && !strings.Contains(screen, "out of order")
	})

	t.Setenv("PATH", t.TempDir())
	a = start(t, often)
	c := at(folder)
	c.TurnFiles = []plugin.TurnFile{{Path: folder + "/edited.go", Status: "M", Patch: "@@"}}
	a.show(c)
	a.waitFor("M edited.go")
}

// failing makes git fail when its arguments have the word.
func failing(t *testing.T, word string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	stub(t, "git", `case " $* " in *" `+word+` "*) echo 'out of order' >&2; exit 128;; esac; exec '`+git+`' "$@"`)
}

func TestOnlyStatusFails(t *testing.T) {
	folder := changed(t)
	a := start(t, often)
	a.show(at(folder))
	a.waitFor("M a.go")
	failing(t, "status")
	a.waitFor("+2 −2", "out of order", "M a.go")
}

func TestFirstListingFails(t *testing.T) {
	for word, commits := range map[string]bool{"--numstat": true, "hash-object": false} {
		t.Run(word, func(t *testing.T) {
			folder := repository(t)
			if commits {
				commit(t, folder)
			}
			write(t, folder, "a.go", "")
			failing(t, word)
			a := start(t, seldom)
			c := at(folder)
			c.TurnFiles = []plugin.TurnFile{{Path: folder + "/edited.go", Status: "M", Patch: "@@"}}
			a.show(c)
			a.waitFor("Last Turn", "Uncommitted", "out of order")
			a.keys("s")
			a.waitFor("M edited.go")
		})
	}
}

func TestFirstStatusFails(t *testing.T) {
	testenv.Isolate(t)
	stub(t, "git", "echo 'fatal: detected dubious ownership' >&2; exit 128")
	a := start(t, seldom)
	c := at(t.TempDir())
	a.show(c)
	a.waitFor("Last Turn", "detected dubious ownership")
	c.TurnFiles = []plugin.TurnFile{{Path: c.Cwd + "/edited.go", Status: "M", Patch: "@@"}}
	a.send(c)
	a.waitFor("M edited.go")
}

func TestEnd(t *testing.T) {
	testenv.Isolate(t)
	mark := filepath.Join(t.TempDir(), "mark")
	// A child of git holds its output open.
	stub(t, "git", "/bin/sleep 20 & echo x >>'"+mark+"'; wait")
	for name, end := range map[string]func(a *app){
		"shutdown":     func(a *app) { a.send(plugin.Shutdown{}) },
		"end of input": func(a *app) { _ = a.in.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			a := startProcess(t, t.TempDir())
			if err := os.Remove(mark); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			a.show(at(t.TempDir()))
			testenv.Eventually(t, "git's child", func() bool { _, err := os.Stat(mark); return err == nil })
			began := time.Now()
			end(a)
			err := <-a.ended
			a.ended <- err
			if took := time.Since(began); err != nil || took > 4*time.Second {
				t.Errorf("%v after %v", err, took)
			}
		})
	}
}

type brokenOutput struct{}

func (brokenOutput) Write([]byte) (int, error) { panic("no\nluck") }

func TestPanicIsAnError(t *testing.T) {
	err := Run(strings.NewReader(`{"type":"key","key":"x"}`+"\n"), brokenOutput{})
	if err == nil || !strings.Contains(err.Error(), "it broke: no") {
		t.Errorf("got %v", err)
	}
	for _, in := range []string{"", "not JSON\n{\"type\":\"sparkle\"}\n"} {
		if err := Run(strings.NewReader(in), io.Discard); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
	if err := Run(strings.NewReader(strings.Repeat("x", plugin.MaxLine+1)), io.Discard); !errors.Is(err, plugin.ErrTooLong) {
		t.Errorf("a long line: %v", err)
	}
}
