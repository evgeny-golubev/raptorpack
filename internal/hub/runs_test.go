package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/store"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

func TestLabel(t *testing.T) {
	for _, c := range []struct{ task, want string }{
		{"", "Hub: pi"}, {" \n", "Hub: pi"}, {"fix\n  the\ttests ", "Hub: pi · fix the tests"}, {"a\x1b[31mb\x07", "Hub: pi · ab"},
		{strings.Repeat("é", 36), "Hub: pi · " + strings.Repeat("é", 36)},
		{strings.Repeat("é", 37), "Hub: pi · " + strings.Repeat("é", 35) + "…"},
	} {
		if got := Label(agent.Pi, c.task); got != c.want {
			t.Errorf("%q gives %q, want %q", c.task, got, c.want)
		}
	}
}

func TestLoginCommand(t *testing.T) {
	testenv.Isolate(t)
	t.Setenv("BASH_ENV", "") // a file that bash would run
	t.Setenv("ENV", "")
	args := []string{"", "a b", "it's", `back\slash`, `\'`, "$HOME `id` $(id)", "two\nlines", "-l", "*", "~", "é\"!"}
	got := LoginCommand("/bin/zsh", append([]string{"/usr/bin/printf", `[%s]`}, args...))
	if !slices.Equal(got[:3], []string{"/bin/zsh", "-l", "-c"}) || len(got) != 4 || !strings.HasPrefix(got[3], "exec '/usr/bin/printf' ") {
		t.Errorf("the command is %q", got)
	}
	// Without -l, which reads the files of the real system.
	for _, shell := range [][]string{{"/bin/sh"}, {"/bin/bash", "--norc"}, {"/bin/zsh", "-f"}} {
		out, err := exec.Command(shell[0], append(shell[1:], "-c", got[3])...).Output()
		if want := "[" + strings.Join(args, "][") + "]"; err != nil || string(out) != want {
			t.Errorf("%s gives %q and %v, want %q", shell, out, err, want)
		}
	}
}

func TestLoginShell(t *testing.T) {
	for shell, want := range map[string]string{
		"": "/bin/zsh", "fish": "/bin/zsh", "/bin/tcsh": "/bin/zsh", "/opt/homebrew/bin/nu": "/bin/zsh",
		"/bin/bash": "/bin/bash", "/opt/homebrew/bin/fish": "/opt/homebrew/bin/fish",
	} {
		if got := LoginShell(shell); got != want {
			t.Errorf("%q gives %q", shell, got)
		}
	}
}

// The shell becomes hub-exec. Rex runs the shell under login, which stays above it.
func TestAgentOfALoginCommandIsFound(t *testing.T) {
	for name, script := range map[string]string{"alone": `exec "$@"`, "under login": `"$@"; exit`} {
		t.Run(name, func(t *testing.T) { testAgentOfALoginCommand(t, name == "under login", script) })
	}
}

func testAgentOfALoginCommand(t *testing.T, login bool, script string) {
	r := newExecRun(t, Oneshot, "")
	if err := os.Symlink("/bin/sleep", filepath.Join(os.Getenv("PATH"), "claude")); err != nil {
		t.Fatal(err)
	}
	r.Argv = []string{"claude", "60"}
	command := LoginCommand("/bin/sh", append([]string{"/usr/bin/env", "RAPTORPACK_HOME=/x", r.cmd.Path}, r.Args()...))
	// Without -l, which reads the files of the real system.
	r.cmd = exec.Command("/bin/sh", "-c", script, "sh", command[0], command[2], command[3])
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
		_ = r.cmd.Wait()
	})
	front := &rex.Proc{PID: r.cmd.Process.Pid, Name: "raptorpack", Argv0: "raptorpack"}
	if login {
		front = &rex.Proc{PID: r.cmd.Process.Pid, Name: "login", Path: "/usr/bin/login"}
	}
	var found agent.Identity
	testenv.Eventually(t, "the agent", func() bool {
		running, err := agent.Processes(t.Context(), 0)
		if err != nil {
			t.Fatal(err)
		}
		found, _ = agent.DetectHub(rex.Process{Foreground: front}, running)
		wrapper := running[found.PID].Parent
		if login {
			wrapper = running[wrapper].Parent
		}
		return found.Kind == agent.Claude && wrapper == r.cmd.Process.Pid
	})
	want, err := filepath.EvalSymlinks(r.work)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := agent.Folder(t.Context(), found.PID); err != nil || got != want {
		t.Errorf("the agent's folder is %q and %v, want %q", got, err, want)
	}
}

// runsTrial has two tabs of one session and one of another, with a partner in the first.
type runsTrial struct {
	*Runs
	t   *testing.T
	ctx context.Context
	at  time.Time
}

func newRunsTrial(t *testing.T) *runsTrial {
	t.Helper()
	testenv.Isolate(t)
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	d := &runsTrial{NewRuns(s, t.TempDir()), t, t.Context(), time.Unix(2_000_000, 0)}
	d.sql(`INSERT INTO tabs (id, instance_id, session_id, session_label, window_id, label, position)
		VALUES (1, 'i1', 's1', '', 'w1', '', 0), (2, 'i1', 's1', '', 'w2', '', 1), (3, 'i1', 's2', '', 'w3', '', 0)`)
	return d
}

func (d *runsTrial) sql(query string, args ...any) {
	d.t.Helper()
	if err := d.change(d.ctx, query, args...); err != nil {
		d.t.Fatal(err)
	}
}

func (d *runsTrial) must(err error) {
	d.t.Helper()
	if err != nil {
		d.t.Fatal(err)
	}
}

// add saves a run, with a member unless it's a oneshot.
func (d *runsTrial) add(id string, mode Mode, change func(*Run)) {
	d.t.Helper()
	run := Run{ID: id, Tab: 1, Agent: agent.Pi, Mode: mode, Folder: "/", Instance: "i1", RexSeen: d.at.Unix(), Started: d.at.Unix()}
	if mode != Oneshot {
		role := map[Mode]string{Interactive: "hub", Partner: "partner"}[mode]
		d.sql(`INSERT INTO members (tab_id, agent, number, role, state) SELECT 1, 'pi', count(*) + 1, ?, 'away' FROM members`, role)
		d.must(d.store.Tx(d.ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(d.ctx, `SELECT max(id) FROM members`).Scan(&run.Member)
		}))
	}
	if change != nil {
		change(&run)
	}
	d.must(d.Add(d.ctx, run))
}

func (d *runsTrial) get(id string) Run {
	d.t.Helper()
	run, err := d.Get(d.ctx, id)
	d.must(err)
	return run
}

func (d *runsTrial) end(id string, status Status) {
	d.t.Helper()
	if first, err := d.End(d.ctx, id, End{Status: status, At: d.at.Unix()}); err != nil || !first {
		d.t.Fatalf("the end of %s gives %v and %v", id, first, err)
	}
}

// judge looks at Rex after some seconds, and wants what is known of a run then.
func (d *runsTrial) judge(instance string, after int, id, by string, gone bool) {
	d.t.Helper()
	d.at = d.at.Add(time.Duration(after) * time.Second)
	_, err := d.Judge(d.ctx, instance, d.at)
	d.must(err)
	run, state := d.get(id), ""
	d.must(d.store.Tx(d.ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(d.ctx, `SELECT state FROM members WHERE id = ?`, run.Member).Scan(&state)
	}))
	if run.StoppedBy != by || (state == "gone") != gone {
		d.t.Errorf("%s: stopped by %q and its agent is %s, want %q and gone %v", id, run.StoppedBy, state, by, gone)
	}
}

func TestRuns(t *testing.T) {
	d := newRunsTrial(t)
	d.add("pi-1", Partner, func(r *Run) {
		r.OpenerBlock, r.Task, r.Model, r.Args, r.Folder = "b1", "do it", "m", "--x", "/src"
		r.Opener = r.Member
	})
	d.must(d.SetPane(d.ctx, "pi-1", "b2"))
	want := Run{
		ID: "pi-1", Tab: 1, Member: 1, Name: "pi-1", Opener: 1, OpenerBlock: "b1", Agent: agent.Pi, Mode: Partner, Task: "do it",
		Model: "m", Args: "--x", Folder: "/src", Block: "b2", Instance: "i1", RexSeen: 2_000_000, Started: 2_000_000,
		Status: Running, Session: "s1", Window: "w1",
	}
	if got := d.get("pi-1"); got != want {
		t.Errorf("the run is\n%+v\nwant\n%+v", got, want)
	}
	d.add("pi-2", Oneshot, func(r *Run) { r.Tab = 2 })
	d.add("pi-3", Oneshot, func(r *Run) { r.Tab = 3 })
	d.end("pi-2", Done)

	ids := func(runs []Run, err error) string {
		t.Helper()
		d.must(err)
		var all []string
		for _, r := range runs {
			all = append(all, r.ID)
		}
		return strings.Join(all, " ")
	}
	for what, got := range map[string][2]string{
		"open":       {ids(d.Open(d.ctx)), "pi-1 pi-3"},
		"from b1":    {ids(d.OpenedFrom(d.ctx, "b1")), "pi-1"},
		"in s1":      {ids(d.In(d.ctx, "s1")), "pi-1 pi-2"},
		"beside 2":   {ids(d.Beside(d.ctx, 2)), "pi-1 pi-2"},
		"everywhere": {ids(d.Beside(d.ctx, 0)), "pi-1 pi-2 pi-3"},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %s, want %s", what, got[0], got[1])
		}
	}
	if _, err := d.Get(d.ctx, "pi-4"); err == nil || !strings.Contains(err.Error(), `"pi-4"`) {
		t.Errorf("an unknown run gives %v", err)
	}

	code := 3
	first, err := d.End(d.ctx, "pi-2", End{Status: Failed, At: 5, Code: &code})
	if got := d.get("pi-2"); first || err != nil || got.Status != Done || got.ExitCode != nil {
		t.Errorf("a second end gives %v, %v and %+v", first, err, got)
	}
	d.must(d.Stop(d.ctx, "pi-2", d.at))
	if got := d.get("pi-2"); got.Status != Done {
		t.Errorf("stopped after its end: %+v", got)
	}
}

func TestResults(t *testing.T) {
	d := newRunsTrial(t)
	good, bad := transcript.Report{Kind: "good", Text: "Fixed."}, transcript.Report{Kind: "bad", Text: "It's broken."}
	want := func(id string, reported bool, want transcript.Report) {
		t.Helper()
		if got := d.get(id); got.Reported != reported || got.Result != want {
			t.Errorf("%s: asked %v with %+v, want %v with %+v", id, got.Reported, got.Result, reported, want)
		}
	}
	set := func(result transcript.Report, want bool) {
		t.Helper()
		if set, err := d.SetResult(d.ctx, "pi-1", result); err != nil || set != want {
			t.Errorf("%+v gives %v and %v", result, set, err)
		}
	}
	asked := func(r *Run) { r.Reported = true }
	d.add("pi-1", Interactive, asked)
	want("pi-1", true, transcript.Report{})
	set(bad, true)
	set(good, true)
	set(good, false)
	d.end("pi-1", Failed)
	want("pi-1", true, good)
	set(transcript.Report{}, true)
	want("pi-1", true, transcript.Report{})

	d.add("pi-2", Oneshot, asked)
	for _, result := range []transcript.Report{good, bad} { // only the first end counts
		_, err := d.End(d.ctx, "pi-2", End{Status: Done, At: 5, Result: result})
		d.must(err)
	}
	want("pi-2", true, good)
	d.add("pi-3", Oneshot, nil)
	want("pi-3", false, transcript.Report{})
}

func TestResultOf(t *testing.T) {
	d := newRunsTrial(t)
	const result = "\nRESULT good: Fixed.\n"
	good := transcript.Report{Kind: "good", Text: "Fixed."}
	for _, c := range []struct {
		name, answer string
		run          Run
		want         transcript.Report
	}{
		{"asked", "\x1b[1mDone\x1b[0m\r\n\x1b[32mRESULT good: Fixed.\x1b[0m\r\n", Run{Mode: Oneshot, Reported: true}, good},
		{"not asked", result, Run{Mode: Oneshot}, transcript.Report{}},
		{"interactive", result, Run{Mode: Interactive, Reported: true}, transcript.Report{}},
		{"none", "Done.", Run{Mode: Oneshot, Reported: true}, transcript.Report{}},
		{"no answer", "", Run{Mode: Oneshot, Reported: true}, transcript.Report{}},
		{"after a long code block", "```\n" + strings.Repeat("code\n", maxAnswer) + "```" + result, Run{Mode: Oneshot, Reported: true}, good},
		{"after a huge answer", strings.Repeat("text\n", maxResult) + result, Run{Mode: Oneshot, Reported: true}, good},
	} {
		c.run.ID = "pi-1"
		d.put("pi-1.md", c.answer)
		if got := d.ResultOf(c.run); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if got := d.ResultOf(Run{ID: "pi-2", Mode: Oneshot, Reported: true}); got != (transcript.Report{}) {
		t.Errorf("without the file: %+v", got)
	}
}

func TestRunIDs(t *testing.T) {
	testenv.Isolate(t)
	path := filepath.Join(t.TempDir(), "x.db")
	if _, err := store.OpenToRead(t.Context(), path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("without a database: %v", err)
	}
	s, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	d := &runsTrial{NewRuns(s, ""), t, t.Context(), time.Unix(2_000_000, 0)}
	d.sql(`INSERT INTO tabs (id, instance_id, session_id, session_label, window_id, label, position) VALUES (1, 'i1', 's1', '', 'w1', '', 0)`)
	d.add("pi-1", Oneshot, nil)
	d.add("pi-2", Partner, nil)
	d.end("pi-1", Done)

	reading, err := store.OpenToRead(t.Context(), path) // beside the daemon
	d.must(err)
	runs := NewRuns(reading, "")
	if ids, err := runs.IDs(d.ctx); err != nil || !slices.Equal(ids, []string{"pi-1", "pi-2"}) {
		t.Errorf("%q, %v", ids, err)
	}
	if err := runs.SetPane(d.ctx, "pi-1", "b"); err == nil {
		t.Error("a store that is open to read takes a change")
	}
	d.must(reading.Close())
	if ids, err := d.IDs(d.ctx); err != nil || len(ids) != 2 {
		t.Errorf("%q, %v", ids, err)
	}

	empty := filepath.Join(t.TempDir(), "empty.db")
	d.must(os.WriteFile(empty, nil, 0o600))
	reading, err = store.OpenToRead(t.Context(), empty)
	d.must(err)
	if ids, err := NewRuns(reading, "").IDs(d.ctx); err == nil {
		t.Errorf("a database without runs gives %q and no error", ids)
	}
	d.must(reading.Close())
}

func TestWhoStoppedARun(t *testing.T) {
	d := newRunsTrial(t)
	d.add("user", Partner, nil)
	d.end("user", Stopped)
	d.judge("", 1, "user", "", false)
	d.judge("i1", 0, "user", ByUser, false)
	d.judge("i1", 8, "user", ByUser, false) // Rex could still have been ending
	d.judge("i1", 5, "user", ByUser, true)

	d.add("ending", Partner, nil)
	d.end("ending", Stopped)
	d.judge("i1", 5, "ending", ByUser, false)
	d.judge("i2", 60, "ending", ByUser, false)

	d.add("rex", Partner, nil)
	d.end("rex", Stopped)
	d.judge("i2", 60, "rex", ByRex, false)
	d.must(d.Stop(d.ctx, "rex", d.at))
	d.judge("i2", 0, "rex", ByHub, true)

	for i, mode := range []Mode{Partner, Interactive} {
		id := fmt.Sprintf("hub%d", i)
		d.add(id, mode, nil)
		d.must(d.Stop(d.ctx, id, d.at))
		d.judge("i2", 0, id, ByHub, true)
	}
	d.add("interactive", Interactive, nil)
	d.end("interactive", Stopped)
	d.judge("i2", 0, "interactive", ByRex, true)
	d.add("failed", Partner, nil)
	d.judge("", 0, "failed", "", false)
	d.end("failed", Failed)
	d.judge("", 0, "failed", "", true)
}

// Comparing a run's end with Rex's needs a time from after the end.
func TestRexSeen(t *testing.T) {
	d := newRunsTrial(t)
	d.add("pi-1", Partner, nil)
	d.end("pi-1", Stopped)
	for _, c := range []struct {
		instance  string
		after     int
		seen      int64
		unsettled bool
	}{{"i1", 3, 0, true}, {"i1", 3, 6, true}, {"i2", 20, 6, true}, {"i1", 24, 50, true}, {"i1", 20, 70, false}} {
		d.at = d.at.Add(time.Duration(c.after) * time.Second)
		_, err := d.Judge(d.ctx, c.instance, d.at)
		d.must(err)
		unsettled, err := d.Unsettled(d.ctx, d.at)
		d.must(err)
		if got := d.get("pi-1").RexSeen - 2_000_000; got != c.seen || unsettled != c.unsettled {
			t.Errorf("after %d s with %s: seen at %d, unsettled %v", c.after, c.instance, got, unsettled)
		}
	}
}

func (d *runsTrial) put(name, text string) {
	d.t.Helper()
	d.must(os.WriteFile(filepath.Join(d.dir, name), []byte(text), 0o600))
}

func TestRecorded(t *testing.T) {
	d := newRunsTrial(t)
	for text, want := range map[string]string{
		"done 0 12\n": "done 0 12", "failed 127 12\n": "failed 127 12", "timeout 124 12\n": "timeout 124 12", "stopped 129 12\n": "stopped 129 12",
		"": "", "done": "", "done x 12": "", "running 0 12\n": "",
	} {
		d.put("pi-1.exit", text)
		got := ""
		if end, ok := d.Recorded("pi-1"); ok {
			got = fmt.Sprintf("%s %d %d", end.Status, *end.Code, end.At)
		}
		if got != want {
			t.Errorf("%q gives %q", text, got)
		}
	}
	if _, ok := d.Recorded("pi-2"); ok {
		t.Error("a record without a file")
	}
}

func TestCleanRuns(t *testing.T) {
	d := newRunsTrial(t)
	files := func(id string) []string {
		return []string{id + ".md", id + ".err", id + ".exit", "." + id + ".exit.tmp"}
	}
	for _, id := range []string{"old", "stuck", "new", "open"} {
		d.add(id, Oneshot, nil)
		for _, name := range files(id) {
			d.put(name, "x")
		}
	}
	d.add("partner", Partner, nil)
	partner := d.get("partner").Member
	d.end("partner", Stopped) // and it never came back
	d.must(os.Remove(filepath.Join(d.dir, "old.md")))
	d.must(errors.Join(os.Remove(filepath.Join(d.dir, "stuck.md")), os.MkdirAll(filepath.Join(d.dir, "stuck.md", "x"), 0o700)))
	d.end("old", Done)
	d.end("stuck", Done)
	d.at = d.at.Add(time.Second)
	d.end("new", Done)
	if err := d.Clean(d.ctx, d.at.Add(keepRuns)); err == nil {
		t.Error("a file that can't be deleted gives no error")
	}
	all, err := d.Beside(d.ctx, 0)
	d.must(err)
	if len(all) != 3 || all[0].ID != "stuck" {
		t.Errorf("left: %+v", all)
	}
	for _, id := range []string{"old", "new", "open"} {
		for _, name := range files(id) {
			if _, err := os.Stat(filepath.Join(d.dir, name)); errors.Is(err, fs.ErrNotExist) != (id == "old") {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	state := ""
	d.must(d.store.Tx(d.ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(d.ctx, `SELECT state FROM members WHERE id = ?`, partner).Scan(&state)
	}))
	if state != "gone" {
		t.Errorf("the agent of a cleaned partner is %s", state)
	}
}

func TestSaved(t *testing.T) {
	d := newRunsTrial(t)
	want := func(what string, status Status, want string) {
		t.Helper()
		if got := d.Saved(Run{ID: "pi-1", Status: status}); got != want {
			t.Errorf("%s: %.60q, want %.60q", what, got, want)
		}
	}
	want("no files", Failed, "")
	d.put("pi-1.err", "it broke\n")
	want("only errors", Failed, "it broke")
	want("only warnings", Done, "")
	d.put("pi-1.md", "\n\x1b[1mthe\x1b[0m answer\r\n\tmore\n\n")
	want("an answer", Failed, "the answer\n\tmore")
	d.put("pi-1.md", "x"+strings.Repeat("é", 16_000)+"y")
	want("a long one", Done, "…(truncated)…\n"+strings.Repeat("é", 15_999)+"y")
	d.put("pi-1.md", "first\ncut"+strings.Repeat(" x", 500)+"\n"+strings.Repeat("y ", 15_750)+"y")
	want("a cut line", Done, "…(truncated)…\n"+strings.Repeat("y ", 15_750)+"y")
	d.put("pi-1.md", "password: hunter2\nthe end")
	want("a credential in a whole answer", Done, "password: hunter2\nthe end")
	long := strings.Repeat("a word ", 5_000)
	d.put("pi-1.md", long+"\nthe end")
	want("a long line before the end", Done, "…(truncated)…\n"+(long + "\nthe end")[len(long)+8-maxAnswer:])
	huge := strings.Repeat("a line\n", 1_000_000) + "the end"
	d.put("pi-1.md", "\x1b[1m"+huge+"\n")
	want("a huge one", Done, "…(truncated)…\n"+huge[len(huge)-maxAnswer+len("ne\n"):])
	line := strings.Repeat("a word ", 30_000) + "end"
	d.put("pi-1.md", line+"\n")
	want("one huge line", Done, "…(truncated)…\n"+line[len(line)-maxAnswer:])
}

// Panels and CHAT mask a saved text only after it was cut.
func TestSavedCutsNoCredential(t *testing.T) {
	d := newRunsTrial(t)
	const secret = "hunter2secret"
	for _, text := range []string{
		"https://bot:" + secret + "@git.example/x", "password=" + secret, "password: " + secret, "password:\n" + secret,
		"ghp_abcdefghijklmnopqrstuvwxyz" + secret, `{"password":"` + secret + `"}`,
	} {
		for _, after := range []string{"\n", " "} {
			for shown := range len(text) {
				rest := after + strings.Repeat("a word"+after, maxErrors/8)
				rest += strings.Repeat(".", maxErrors-shown-len(rest))
				d.put("pi-1.err", "before "+text+rest)
				end, cut := strings.CutPrefix(d.Saved(Run{ID: "pi-1", Status: Failed}), Truncated)
				if start := transcript.Mask(end[:min(len(end), 80)]); !cut || strings.Contains(start, "secret") {
					t.Fatalf("%d characters of %q before %q: %q", shown, text, after, start)
				}
			}
		}
	}
}

// Escape sequences fill most of what is read here, so the shown text reaches back to its start.
func TestSavedReadsFromInsideText(t *testing.T) {
	d := newRunsTrial(t)
	for read, want := range map[string]string{
		"hunter2secret\nthe end":               "the end",
		"my password:\nhunter2secret\nthe end": "•••\nthe end",
		"hunter2secret the end":                "the end",
		"password: hunter2secret the end":      "••• the end",
		"\xa9 the end":                         "the end",
		"hunter2secret":                        "",
	} {
		escapes := strings.Repeat("\x1b[m", 4*maxErrors)
		d.put("pi-1.err", "before"+read+escapes[:(4*maxErrors-len(read))/3*3]+strings.Repeat("\n", (4*maxErrors-len(read))%3))
		if got := d.Saved(Run{ID: "pi-1", Status: Failed}); got != Truncated+want {
			t.Errorf("read from %q: %q, want %q", read, got, want)
		}
	}
}

func TestScreen(t *testing.T) {
	// parts gives a text in parts of this size.
	parts := func(text string, size int) func(int) (ScreenPart, error) {
		return func(offset int) (ScreenPart, error) {
			end := min(offset+size, len(text))
			return ScreenPart{text[offset:end], end == len(text)}, nil
		}
	}
	id := json.RawMessage(`"7"`)
	long := strings.Repeat("a line\n", 20_000) + "the end\n\n"
	for _, c := range []struct {
		what  string
		s     Screen
		lines int
		read  func(int) (ScreenPart, error)
		want  string
	}{
		{"short", Screen{Content: "a\nb\x1b[0m \nc\n \n\n"}, 2, nil, "b \nc"},
		{"empty", Screen{}, 2, nil, ""},
		{"without an ID", Screen{Content: "a", ID: json.RawMessage("null")}, 2, nil, "a"},
		{"in parts", Screen{Content: "a\nb", ID: id, Total: 7}, 9, parts("a\nb\nc\nd", 2), "a\nb\nc\nd"},
		{"long", Screen{Content: long[:100], ID: id, Total: len(long)}, 2, parts(long, 40_000), "a line\nthe end"},
		{"a window", Screen{Content: long[:100], ID: id, Total: len(long)}, 1 << 20, parts(long, 40_000),
			strings.Repeat("a line\n", (ScreenSize-9)/7-1) + "the end"},
		{"nothing more", Screen{Content: "a", ID: id, Total: 9}, 2, func(int) (ScreenPart, error) { return ScreenPart{}, nil }, "a"},
	} {
		if got, err := c.s.Last(c.lines, c.read); err != nil || got != c.want {
			t.Errorf("%s: %d bytes %.60q and %v, want %d bytes", c.what, len(got), got, err, len(c.want))
		}
	}
	s := Screen{Content: "a", ID: id, Total: 9}
	if _, err := s.Last(1, func(int) (ScreenPart, error) { return ScreenPart{}, errors.New("no") }); err == nil {
		t.Error("a failed read gives no error")
	}
	if _, err := s.Last(1, func(int) (ScreenPart, error) { return ScreenPart{Data: "x"}, nil }); err == nil {
		t.Error("a text without an end gives no error")
	}
}

func TestAnswerFile(t *testing.T) {
	d := newRunsTrial(t)
	path := filepath.Join(d.dir, "pi-1.md")
	want := func(what string, run Run, want string) {
		t.Helper()
		run.ID = "pi-1"
		if got := d.AnswerFile(run); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	want("without the file", Run{Mode: Oneshot, Status: Done}, "")
	d.put("pi-1.md", "")
	want("an empty file", Run{Mode: Oneshot, Status: Failed}, "")
	d.put("pi-1.md", "the answer")
	want("done", Run{Mode: Oneshot, Status: Done}, path)
	want("failed", Run{Mode: Oneshot, Status: Failed}, path)
	want("running", Run{Mode: Oneshot, Status: Running}, "")
	want("a partner", Run{Mode: Partner, Status: Done}, "")
}
