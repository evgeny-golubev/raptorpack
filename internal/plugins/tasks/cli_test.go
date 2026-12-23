package tasks

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// runCLI runs Run with the state in a new folder, and decodes a view from a
// good exit.
func runCLI(t *testing.T, args ...string) (code int, v View, stderr string) {
	t.Helper()
	return runCLIIn(t, t.TempDir(), args...)
}

// runCLIIn is runCLI with the state in data.
func runCLIIn(t *testing.T, data string, args ...string) (code int, v View, stderr string) {
	t.Helper()
	var out, errOut strings.Builder
	code = Run(args, &out, &errOut, func(name string) string { return filepath.Join(data, name) })
	if code == 0 && out.Len() > 0 {
		if err := json.Unmarshal([]byte(out.String()), &v); err != nil {
			t.Fatalf("stdout %q: %v", out.String(), err)
		}
	}
	return code, v, errOut.String()
}

// listedIn lists into data, for an add or done to patch the saved view.
func listedIn(t *testing.T, data string) {
	t.Helper()
	if code, _, stderr := runCLIIn(t, data, "list"); code != 0 {
		t.Fatalf("list: exit %d: %s", code, stderr)
	}
}

func cliToday() string { return day(time.Now()).Format(dateLayout) }

func cliFake() *fakeFile {
	today := cliToday()
	return &fakeFile{Lists: []list{{ID: "L", Title: "My Tasks", Tasks: []task{
		{ID: "t1", Title: "A. Write the report (1h)", Due: today, Status: statusOpen},
		{ID: "t2", Title: "Water the plants", Due: today, Status: statusOpen},
	}}}}
}

func ids(items []ViewItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

func TestRunList(t *testing.T) {
	useFake(t, cliFake())
	code, v, stderr := runCLI(t, "list")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if v.Provider != "google" || v.Problem != "" || v.Today != cliToday() || strings.Join(ids(v.TodayItems), ",") != "t1,t2" {
		t.Errorf("view %+v", v)
	}
	if v.Progress.Total != 2 || v.Progress.Left != 60 || v.Progress.Unknown != 1 {
		t.Errorf("progress %+v", v.Progress)
	}
	if v.DefaultList != "L" {
		t.Errorf("default list %q", v.DefaultList)
	}
}

func TestRunListNotesMoves(t *testing.T) {
	path := useFake(t, cliFake())
	data := t.TempDir()
	dataDir := func(name string) string { return filepath.Join(data, name) }
	var out, errOut strings.Builder
	if code := Run([]string{"list"}, &out, &errOut, dataDir); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	f := readFake(t, path)
	f.Lists[0].Tasks[0].Due = addDays(cliToday(), 1)
	writeFake(t, path, f)
	if code := Run([]string{"list"}, &out, &errOut, dataDir); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	saved := readState(filepath.Join(data, "tasks", GoogleStateFile))
	if saved.Moves["t1"] != 1 {
		t.Errorf("moves %v", saved.Moves)
	}
}

func TestRunAdd(t *testing.T) {
	t.Run("dated", func(t *testing.T) {
		path := useFake(t, cliFake())
		data := t.TempDir()
		listedIn(t, data)
		code, v, stderr := runCLIIn(t, data, "add", "Call the bank (30m) tomorrow")
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		added := fakeTask(t, path, "L", "t3")
		if added == nil || added.Title != "Call the bank (30m)" || added.Due != addDays(cliToday(), 1) {
			t.Fatalf("added %+v", added)
		}
		if got := ids(v.Coming); len(got) != 1 || got[0] != "t3" || v.Coming[0].Estimate != 30 || v.Coming[0].DueLabel != "tomorrow" {
			t.Errorf("coming %+v", v.Coming)
		}
		if v.Progress.Total != 2 {
			t.Errorf("progress %+v", v.Progress)
		}
		saved, err := os.ReadFile(filepath.Join(data, "tasks", viewFile))
		if err != nil || !strings.Contains(string(saved), `"t3"`) {
			t.Errorf("saved %s (%v)", saved, err)
		}
	})
	t.Run("undated is due today", func(t *testing.T) {
		path := useFake(t, cliFake())
		data := t.TempDir()
		listedIn(t, data)
		code, v, stderr := runCLIIn(t, data, "add", "B. Buy milk")
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		if added := fakeTask(t, path, "L", "t3"); added == nil || added.Due != cliToday() {
			t.Fatalf("added %+v", added)
		}
		if got := strings.Join(ids(v.TodayItems), ","); got != "t1,t2,t3" || v.TodayItems[2].Title != "Buy milk" || v.TodayItems[2].Rating != "B" || v.TodayItems[2].List != "L" {
			t.Errorf("today %+v", v.TodayItems)
		}
		if v.Progress.Total != 3 || v.Progress.Left != 60 || v.Progress.Unknown != 2 {
			t.Errorf("progress %+v", v.Progress)
		}
	})
	t.Run("without a saved view it loads", func(t *testing.T) {
		path := useFake(t, cliFake())
		data := t.TempDir()
		code, v, stderr := runCLIIn(t, data, "add", "Buy milk")
		if code != 0 || !v.Loading {
			t.Fatalf("exit %d, view %+v: %s", code, v, stderr)
		}
		if fakeTask(t, path, "L", "t3") == nil {
			t.Error("the task isn't added")
		}
		if _, err := os.Stat(filepath.Join(data, "tasks", viewFile)); err == nil {
			t.Error("a loading view is saved")
		}
	})
	t.Run("default list", func(t *testing.T) {
		f := cliFake()
		f.Lists = append(f.Lists, list{ID: "W", Title: "Work"})
		path := useFake(t, f)
		data := t.TempDir()
		if err := os.MkdirAll(filepath.Join(data, "tasks"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := changeState(filepath.Join(data, "tasks", GoogleStateFile), func(s *savedState) { s.DefaultList = "W" }); err != nil {
			t.Fatal(err)
		}
		var out, errOut strings.Builder
		if code := Run([]string{"add", "Buy milk"}, &out, &errOut, func(name string) string { return filepath.Join(data, name) }); code != 0 {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
		if fakeTask(t, path, "W", "t3") == nil {
			t.Error("the task isn't in the default list")
		}
	})
}

// countingProvider counts the Tasks reads.
type countingProvider struct {
	Provider
	reads int
}

func (p *countingProvider) Tasks(ctx context.Context, since string) ([]list, error) {
	p.reads++
	return p.Provider.Tasks(ctx, since)
}

func TestAddUsesTheSavedDefaultList(t *testing.T) {
	f := cliFake()
	f.Lists = append(f.Lists, list{ID: "W", Title: "Work"})
	path := useFake(t, f)
	folder := t.TempDir()
	p := &countingProvider{Provider: fileProvider{path}}
	c := cliCall{provider: p, viewFolder: folder, stateFile: filepath.Join(folder, GoogleStateFile)}
	if _, err := c.add(t.Context(), "Buy milk"); err != nil || p.reads != 1 || fakeTask(t, path, "L", "t3") == nil {
		t.Fatalf("without a saved view: %v, %d reads", err, p.reads)
	}
	if err := saveView(folder, []byte(`{"default_list":"W"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.add(t.Context(), "Call the bank"); err != nil || p.reads != 1 || fakeTask(t, path, "W", "t4") == nil {
		t.Errorf("with a saved default list: %v, %d reads", err, p.reads)
	}
}

func TestRunDone(t *testing.T) {
	fake := cliFake()
	fake.Lists[0].Tasks = append(fake.Lists[0].Tasks, task{ID: "-t3", Title: "Dash", Due: cliToday(), Status: statusOpen})
	path := useFake(t, fake)
	data := t.TempDir()
	listedIn(t, data)
	if code, _, stderr := runCLIIn(t, data, "done", "--list", "L", "--", "-t3"); code != 0 {
		t.Fatalf("an id after --: exit %d: %s", code, stderr)
	}
	if got := fakeTask(t, path, "L", "-t3"); got.Status != statusCompleted {
		t.Errorf("-t3 is %+v", got)
	}
	code, v, stderr := runCLIIn(t, data, "done", "--list", "L", "t1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if got := fakeTask(t, path, "L", "t1"); got.Status != statusCompleted {
		t.Errorf("t1 is %+v", got)
	}
	if got := strings.Join(ids(v.TodayItems), ","); got != "-t3,t1,t2" || !v.TodayItems[1].Done || v.TodayItems[1].DueLabel != "done" {
		t.Errorf("today %+v", v.TodayItems)
	}
	if v.Progress != (Progress{Done: 2, Total: 3, Left: 0, Unknown: 1}) {
		t.Errorf("progress %+v", v.Progress)
	}
}

func TestMarkDone(t *testing.T) {
	v := View{
		Progress: Progress{Total: 2, Left: 30, Unknown: 1},
		TodayItems: []ViewItem{
			{ID: "a", List: "L", Estimate: 30},
			{ID: "a1", List: "L", Step: true},
			{ID: "b", List: "L"},
			{ID: "b1", List: "L", Step: true},
		},
		Coming: []ViewItem{{ID: "c", List: "L", DueLabel: "tomorrow"}},
	}
	markDone(&v, "L", "b1")
	markDone(&v, "L", "a")
	markDone(&v, "L", "c")
	markDone(&v, "W", "b")
	if got := strings.Join(ids(v.TodayItems), ","); got != "a,c,b" || !v.TodayItems[1].Done || v.TodayItems[2].Done {
		t.Errorf("today %+v", v.TodayItems)
	}
	if len(v.Coming) != 0 {
		t.Errorf("coming %+v", v.Coming)
	}
	if v.Progress != (Progress{Done: 2, Total: 3, Left: 0, Unknown: 1}) {
		t.Errorf("progress %+v", v.Progress)
	}
}

func TestRunListKeepsANewerView(t *testing.T) {
	useFake(t, cliFake())
	data := t.TempDir()
	folder := filepath.Join(data, "tasks")
	if viewChanged(folder, nil) {
		t.Error("no view before or after is a change")
	}
	listedIn(t, data)
	before, err := os.Stat(filepath.Join(folder, viewFile))
	if err != nil {
		t.Fatal(err)
	}
	if viewChanged(folder, before) {
		t.Error("the same view is a change")
	}
	if !viewChanged(folder, nil) {
		t.Error("a view saved since none is no change")
	}
	if err := saveView(folder, []byte(`{"newer":true}`)); err != nil {
		t.Fatal(err)
	}
	if !viewChanged(folder, before) {
		t.Error("a newer view is no change")
	}
}

// racingProvider runs an add, which couldn't start a refresh, after the
// first Tasks read.
type racingProvider struct {
	Provider
	folder string
	reads  int
}

func (p *racingProvider) Tasks(ctx context.Context, since string) ([]list, error) {
	lists, err := p.Provider.Tasks(ctx, since)
	if p.reads++; p.reads == 1 {
		if _, err := p.Add(ctx, "L", task{Title: "Late", Due: cliToday()}, ""); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(p.folder, refreshDirty), nil, 0o600); err != nil {
			return nil, err
		}
	}
	return lists, err
}

func TestRunListAgainWhenDirty(t *testing.T) {
	folder := t.TempDir()
	p := &racingProvider{Provider: fileProvider{useFake(t, cliFake())}, folder: folder}
	c := cliCall{provider: p, viewFolder: folder, stateFile: filepath.Join(folder, GoogleStateFile)}
	result, _, err := c.result(t.Context(), []string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	if v := result.(View); p.reads != 2 || strings.Join(ids(v.TodayItems), ",") != "t1,t2,t3" {
		t.Errorf("%d reads, today %+v", p.reads, v.TodayItems)
	}
	if _, err := os.Stat(filepath.Join(folder, refreshDirty)); err == nil {
		t.Error("the dirty mark stays")
	}
	p.reads = 1
	if _, _, err := c.result(t.Context(), []string{"done", "--list", "L", "t1"}); err != nil || p.reads != 1 {
		t.Errorf("done: %v, %d reads", err, p.reads)
	}
}

// slowProvider calls during each Tasks read, as a list that takes long.
type slowProvider struct {
	Provider
	during func() error
	reads  int
}

func (p *slowProvider) Tasks(ctx context.Context, since string) ([]list, error) {
	p.reads++
	if err := p.during(); err != nil {
		return nil, err
	}
	return p.Provider.Tasks(ctx, since)
}

func TestRunSlowListSavesAfterOnePass(t *testing.T) {
	folder := t.TempDir()
	lock, err := os.OpenFile(filepath.Join(folder, refreshLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := saveView(folder, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-CacheAge)
	for _, name := range []string{viewFile, refreshLock} {
		if err := os.Chtimes(filepath.Join(folder, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	p := &slowProvider{Provider: fileProvider{useFake(t, cliFake())}, during: func() error {
		return Cached(false, false, io.Discard, func(string) string { return folder }, func(*os.File) error {
			t.Error("a refresh started while one ran")
			return nil
		})
	}}
	c := cliCall{provider: p, viewFolder: folder, stateFile: filepath.Join(folder, GoogleStateFile)}
	_, before, err := c.result(t.Context(), []string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	if p.reads != 1 || viewChanged(folder, before) {
		t.Errorf("%d reads, view changed %v", p.reads, viewChanged(folder, before))
	}
	if _, err := os.Stat(filepath.Join(folder, refreshDirty)); err == nil {
		t.Error("a dirty mark without force")
	}

	p.reads = 0
	p.during = func() error { return os.WriteFile(filepath.Join(folder, refreshDirty), nil, 0o600) }
	if _, _, err := c.result(t.Context(), []string{"list"}); err != nil || p.reads != listPasses {
		t.Errorf("always dirty: %v, %d reads", err, p.reads)
	}
}

func TestRunReminders(t *testing.T) {
	useFake(t, cliFake())
	code, v, _ := runCLI(t, "--reminders", "list")
	if code != 0 || v.Provider != "reminders" || len(v.TodayItems) != 2 {
		t.Errorf("exit %d, view %+v", code, v)
	}
	if code, _, stderr := runCLI(t, "list", "--reminders"); code != 2 || !strings.Contains(stderr, cliUsage) {
		t.Errorf("list --reminders: exit %d, stderr %q", code, stderr)
	}
}

func TestRunSignIn(t *testing.T) {
	f := cliFake()
	f.SignIn = true
	useFake(t, f)
	code, v, _ := runCLI(t, "list")
	if code != 0 || v.Problem != "sign_in" {
		t.Fatalf("exit %d, view %+v", code, v)
	}
	if code, v, _ = runCLI(t, "done", "--list", "L", "t1"); code != 0 || v.Problem != "sign_in" {
		t.Fatalf("done: exit %d, view %+v", code, v)
	}
	if code, v, _ = runCLI(t, "login"); code != 0 || v.Problem != "" || len(v.TodayItems) != 2 {
		t.Fatalf("login: exit %d, view %+v", code, v)
	}
	if code, v, _ = runCLI(t, "list"); code != 0 || v.Problem != "" {
		t.Errorf("after login: exit %d, view %+v", code, v)
	}
}

func TestRunNotSetUp(t *testing.T) {
	useFake(t, nil)
	for _, args := range [][]string{{"list"}, {"login"}, {"add", "Buy milk"}} {
		code, v, _ := runCLI(t, args...)
		if code != 0 || v.Problem != "not_set_up" || !strings.Contains(strings.Join(v.Lines, "\n"), "raptorpack tasks login") {
			t.Errorf("%v: exit %d, view %+v", args, code, v)
		}
	}
}

func TestRunFailures(t *testing.T) {
	path := useFake(t, nil)
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLI(t, "list"); code != 1 || !strings.Contains(stderr, "raptorpack tasks: ") {
		t.Errorf("broken file: exit %d, stderr %q", code, stderr)
	}
	useFake(t, cliFake())
	if code, _, stderr := runCLI(t, "done", "--list", "L", "nope"); code != 1 || !strings.Contains(stderr, "no task nope") {
		t.Errorf("unknown task: exit %d, stderr %q", code, stderr)
	}
	if code, _, stderr := runCLI(t, "add", "(30m)"); code != 1 || !strings.Contains(stderr, "needs a name") {
		t.Errorf("no name: exit %d, stderr %q", code, stderr)
	}
	for _, args := range [][]string{nil, {"--reminders"}, {"nope"}, {"list", "x"}, {"add"}, {"add", ""}, {"add", "a", "b"}, {"done", "t1"}, {"done", "--list", "L"}, {"done", "--list", "L", "a", "b"}, {"done", "--nope", "L", "t1"}, {"login", "x"}, {"import-client"}} {
		if code, _, stderr := runCLI(t, args...); code != 2 || !strings.Contains(stderr, cliUsage) {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
}

func TestRunImportClient(t *testing.T) {
	path := useFake(t, nil)
	client := filepath.Join(t.TempDir(), "client.json")
	if err := os.WriteFile(client, []byte(`{"installed":{}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut strings.Builder
	code := Run([]string{"import-client", client}, &out, &errOut, func(string) string { return t.TempDir() })
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var answer struct{ Message string }
	if err := json.Unmarshal([]byte(out.String()), &answer); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer.Message, client) || !strings.Contains(answer.Message, "`raptorpack tasks login`") {
		t.Errorf("message %q", answer.Message)
	}
	if f := readFake(t, path); f.Client != `{"installed":{}}` || !f.SignIn {
		t.Errorf("fake file %+v", f)
	}
}

func writeFake(t *testing.T, path string, f fakeFile) {
	t.Helper()
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fakeTask(t *testing.T, path, listID, id string) *task {
	t.Helper()
	f := readFake(t, path)
	return f.task(listID, id)
}
