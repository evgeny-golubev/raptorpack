package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/resume"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/rex/rextest"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// resumeAgents knows sessions by the agent's PID, and fails for the others in broken.
type resumeAgents struct {
	agent.Adapter
	flag     string
	program  string
	sessions map[int]agent.Session
	broken   map[int]bool
}

func (a *resumeAgents) Session(_ context.Context, p agent.Pane) (*agent.Session, error) {
	if a.broken[p.PID] {
		return nil, errors.New("not readable")
	}
	if s, found := a.sessions[p.PID]; found {
		return &s, nil
	}
	return nil, nil
}

func (a *resumeAgents) ResumeArgv(s *agent.Session) []string {
	if s.ID == "" {
		return nil
	}
	return []string{a.program, a.flag, s.ID}
}

// resumeTrial is a recorder on a fake Rex, with a clock and a ps of its own.
type resumeTrial struct {
	*recorder
	side   *sidecarTrial
	t      *testing.T
	rex    *rextest.Server
	claude *resumeAgents
	clock  time.Time
	lines  map[int]string // of ps, by PID
	asked  []int          // PIDs that ps was asked for
}

func startResume(t *testing.T) (d *resumeTrial, session, tab, a, b string) {
	t.Helper()
	s, p, session, tab, a, b := sidecarTab1(t)
	d = &resumeTrial{
		side: startSidecars(t, s, p), t: t, rex: s, clock: time.Unix(1798018200, 0), lines: map[int]string{},
		claude: &resumeAgents{program: "claude", flag: "--resume", sessions: map[int]agent.Session{}, broken: map[int]bool{}},
	}
	d.recorder = d.fresh()
	return d, session, tab, a, b
}

// fresh is the recorder of a daemon that just started.
func (d *resumeTrial) fresh() *recorder {
	adapters := map[agent.Kind]agent.Adapter{
		agent.Claude: d.claude, agent.Codex: &resumeAgents{program: "codex", flag: "resume"}, agent.Grok: &resumeAgents{},
	}
	r := newRecorder(d.side.model, d.side.settings, adapters, d.side.p.State, make(chan struct{}, 1))
	r.now = func() time.Time { return d.clock }
	r.args = func(_ context.Context, pid int) (string, error) {
		d.asked = append(d.asked, pid)
		line, found := d.lines[pid]
		if !found {
			return "", errors.New("no such process")
		}
		return line, nil
	}
	return r
}

// runs puts a program in the pane and waits until the model has it.
func (d *resumeTrial) runs(block string, process rex.Process) {
	d.t.Helper()
	d.rex.SetProcess(block, process)
	d.sees(block, func(p rexPane) bool { return p.pid == pid(process) })
}

func (d *resumeTrial) sees(block string, is func(rexPane) bool) {
	d.t.Helper()
	eventually(d.t, "the pane "+block, func() bool {
		return slices.ContainsFunc(d.side.model.allPanes().panes, func(p rexPane) bool { return p.block == block && is(p) })
	})
}

// restarts gives the fake Rex a new instance and waits until the model has it.
func (d *resumeTrial) restarts() {
	d.t.Helper()
	before := d.side.model.allPanes().instance
	d.rex.SetStarted(d.clock)
	d.rex.Restart()
	eventually(d.t, "the new server", func() bool {
		now := d.side.model.allPanes()
		return now.connected && now.instance != before
	})
}

// shows has the model give these panes until its next change.
func (d *resumeTrial) shows(all rexPanes) {
	d.side.model.mu.Lock()
	defer d.side.model.mu.Unlock()
	d.side.model.all = all
}

// after looks once this much later.
func (d *resumeTrial) after(later time.Duration) time.Duration {
	d.clock = d.clock.Add(later)
	return d.look(testContext(d.t))
}

func (d *resumeTrial) file(name string) (string, resume.Record) {
	d.t.Helper()
	data, err := os.ReadFile(filepath.Join(d.state, name))
	if errors.Is(err, os.ErrNotExist) {
		return "", resume.Record{}
	}
	var rec resume.Record
	uiMust(d.t, err, json.Unmarshal(data, &rec))
	return string(data), rec
}

// wants checks each recorded pane as "kind cwd command".
func (d *resumeTrial) wants(what string, want map[string]string) {
	d.t.Helper()
	_, rec := d.file(resume.File)
	got := map[string]string{}
	for _, p := range rec.Panes {
		got[p.BlockID] = string(p.Kind) + " " + p.Cwd + " " + p.Command
	}
	if len(got) != len(want) || len(rec.Panes) != len(want) {
		d.t.Errorf("%s: %v, want %v", what, got, want)
		return
	}
	for block, line := range want {
		if got[block] != line {
			d.t.Errorf("%s: %s is %q, want %q", what, block, got[block], line)
		}
	}
}

func TestResumeRecordsAgents(t *testing.T) {
	d, session, tab, a, b := startResume(t)
	c := d.rex.AddSplit(a)
	d.claude.sessions[7] = agent.Session{ID: "id-7", Transcript: "/t.jsonl", Folder: "/src/app"}
	d.rex.LabelPane(a, "main")
	d.runs(a, program(7, "/bin/claude", "/src"))
	d.runs(b, program(8, "codex", "/lib"))
	d.runs(c, program(9, "agent", "/lib"))
	d.after(0)
	want := map[string]string{a: "agent /src/app claude --resume id-7", b: "agent /lib codex", c: "agent /lib grok"}
	d.wants("agents", want)
	_, rec := d.file(resume.File)
	entry := resume.Pane{
		SessionID: session, BlockID: a, WindowID: tab, Label: "main", Cwd: "/src/app",
		Kind: resume.Agent, Command: "claude --resume id-7",
	}
	if rec.Instance != d.side.model.status().Rex.InstanceID || rec.SavedAt != d.clock.Unix() || !slices.Contains(rec.Panes, entry) {
		t.Errorf("record %+v", rec)
	}
	if len(d.asked) != 0 {
		t.Errorf("ps asked for %v", d.asked)
	}

	d.claude.broken[7] = true
	d.after(time.Second)
	d.wants("a session that can't be read for now", want)

	d.claude.broken[7] = false
	d.claude.sessions[7] = agent.Session{ID: "id-8", Folder: "/src/app"}
	d.after(time.Second)
	want[a] = "agent /src claude"
	d.wants("a session without a message", want)
}

func TestResumeRecordsPrograms(t *testing.T) {
	d, _, _, a, b := startResume(t)
	c := d.rex.AddSplit(a)
	d.lines = map[int]string{11: "nvim src/app.lua\n", 12: "cat secret\n"}
	d.runs(a, program(11, "/opt/bin/NVIM", "/src"))
	d.runs(b, program(12, "cat", "/src"))
	d.runs(c, rex.Process{Foreground: &rex.Proc{PID: 13, Argv0: "-zsh"}, Ancestors: []rex.Proc{{PID: 1, Cwd: "/up"}}})
	d.after(0)
	shell := "shell /up "
	d.wants("allow_full", map[string]string{a: "program /src nvim src/app.lua", c: shell})
	d.after(time.Second)
	if !slices.Equal(d.asked, []int{11}) {
		t.Errorf("ps asked for %v", d.asked)
	}

	mode := func(mode string) {
		uiMust(t, config.Set(d.side.p.Settings(), "resume.mode", mode))
		d.settings.load()
		d.after(time.Second)
	}
	mode("allow_name")
	d.wants("allow_name", map[string]string{a: "program /src nvim", c: shell})
	mode("any_full")
	d.wants("any_full", map[string]string{a: "program /src nvim src/app.lua", b: "program /src cat secret", c: shell})
}

func TestResumeLeavesOutOurPanes(t *testing.T) {
	d, _, _, a, b := startResume(t)
	hub := d.rex.AddSplit(a)
	d.rex.LabelPane(hub, "Hub: Codex")
	d.runs(hub, program(8, "codex", "/src"))
	for _, flavor := range []string{sidecarFlavor, pondFlavor, dashboardFlavor, routineFormFlavor, questionFormFlavor} {
		block := d.rex.AddSplit(a)
		d.rex.FlavorPane(block, flavor)
		d.runs(block, program(9, "zsh", "/src"))
	}
	d.rex.LabelPane(b, "Sidecar: old")
	d.runs(b, program(9, "zsh", "/src"))
	d.runs(a, program(10, "zsh", "/src"))
	d.after(0)
	d.wants("only the shell", map[string]string{a: "shell /src "})
}

func TestResumeKeepsWhatJustEnded(t *testing.T) {
	d, _, _, a, b := startResume(t)
	d.claude.sessions[7] = agent.Session{ID: "id-7", Transcript: "/t.jsonl"}
	d.lines[11] = "nvim x"
	d.runs(a, program(7, "claude", "/src"))
	d.runs(b, program(11, "nvim", "/src"))
	if next := d.after(0); next != resumeEvery {
		t.Errorf("next look after %v", next)
	}
	d.runs(a, program(1, "-zsh", "/src"))
	d.runs(b, rex.Process{})
	both := map[string]string{a: "agent /src claude --resume id-7", b: "program /src nvim x"}
	if next := d.after(time.Second); next != resumeLeast {
		t.Errorf("next look after %v", next)
	}
	d.wants("just ended", both)
	d.after(9 * time.Second)
	d.wants("9 s later", both)
	d.after(time.Second)
	d.wants("10 s later", map[string]string{a: "shell /src "})
}

func TestResumeWritesOnlyChanges(t *testing.T) {
	d, _, _, a, b := startResume(t)
	d.runs(a, program(1, "zsh", "/one"))
	d.runs(b, program(2, "zsh", "/src"))
	d.after(0)
	before, _ := d.file(resume.File)
	d.after(time.Minute)
	if now, _ := d.file(resume.File); now != before {
		t.Errorf("written again without a change:\n%s", now)
	}
	d.runs(a, program(3, "zsh", "/two"))
	if next := d.after(300 * time.Millisecond); next != 700*time.Millisecond {
		t.Errorf("a look too early waits %v", next)
	}
	if now, _ := d.file(resume.File); now != before {
		t.Error("written twice in a second")
	}
	d.after(700 * time.Millisecond)
	d.wants("a second later", map[string]string{a: "shell /two ", b: "shell /src "})

	d.side.stop()
	before, _ = d.file(resume.File)
	seen := d.side.model.all
	for what, all := range map[string]rexPanes{
		"a lost link":      {instance: seen.instance, sessions: 1, panes: seen.panes[:1]},
		"no session":       {connected: true, instance: seen.instance},
		"a stopped daemon": {connected: true, instance: seen.instance, sessions: 1, panes: seen.panes[:1]},
	} {
		d.side.model.all = all
		ctx, cancel := context.WithCancel(testContext(t))
		if what == "a stopped daemon" {
			cancel()
		}
		d.clock = d.clock.Add(time.Minute)
		d.look(ctx)
		cancel()
		if now, _ := d.file(resume.File); now != before {
			t.Errorf("%s: written\n%s", what, now)
		}
	}
}

func TestResumeRotatesAnotherInstance(t *testing.T) {
	d, _, _, a, b := startResume(t)
	d.lines[11] = "nvim x"
	d.runs(a, program(11, "nvim", "/src"))
	d.runs(b, program(1, "zsh", "/src"))
	d.after(0)

	d.recorder = d.fresh()
	d.after(time.Second)
	if prev, _ := d.file(resume.PrevFile); prev != "" {
		t.Errorf("rotated by a daemon's restart:\n%s", prev)
	}
	before, old := d.file(resume.File)

	d.rex.SetProcess(a, program(2, "zsh", "/src"))
	d.restarts()
	d.sees(a, func(p rexPane) bool { return p.pid == 2 })
	if next := d.after(time.Second); next != resumeEvery {
		t.Errorf("next look after %v", next)
	}
	if prev, _ := d.file(resume.PrevFile); prev != before {
		t.Errorf("kept %q, want %q", prev, before)
	}
	d.wants("the new instance", map[string]string{a: "program /src nvim x", b: "shell /src "})
	if _, rec := d.file(resume.File); rec.Instance == old.Instance {
		t.Errorf("still of %s", rec.Instance)
	}
	d.after(resumeTypes)
	d.wants("nothing typed for long", map[string]string{a: "shell /src ", b: "shell /src "})
}

// Lua types nothing by then, so a later restart mustn't bring it back.
func TestResumeForgetsWhatIsTooLateToType(t *testing.T) {
	d, _, _, a, b := startResume(t)
	d.lines[11] = "nvim x"
	d.runs(a, program(11, "nvim", "/src"))
	d.runs(b, program(1, "zsh", "/src"))
	d.after(0)
	d.rex.SetProcess(a, program(2, "zsh", "/src"))
	d.restarts()
	d.sees(a, func(p rexPane) bool { return p.pid == 2 })
	d.recorder = d.fresh() // a daemon that starts long after Rex
	d.after(resumeTypes)
	d.wants("a late daemon", map[string]string{a: "shell /src ", b: "shell /src "})
}

func TestResumeKeepsWhatIsNotTypedYet(t *testing.T) {
	d, _, _, a, b := startResume(t)
	d.claude.sessions[7] = agent.Session{ID: "id-7", Transcript: "/t.jsonl"}
	d.lines[11] = "nvim x"
	d.runs(a, program(7, "claude", "/src"))
	d.runs(b, program(11, "nvim", "/src"))
	d.after(0)

	d.rex.SetProcess(a, program(1, "-zsh", "/src"))
	d.rex.SetProcess(b, program(2, "-zsh", "/src"))
	d.restarts()
	d.sees(b, func(p rexPane) bool { return p.pid == 2 })
	// Rex can bring a pane back later than another.
	all := d.side.model.allPanes()
	only := all
	only.panes = slices.DeleteFunc(slices.Clone(all.panes), func(p rexPane) bool { return p.block == b })
	d.shows(only)
	d.after(time.Second)
	d.shows(all)
	both := map[string]string{a: "agent /src claude --resume id-7", b: "program /src nvim x"}
	d.wants("a pane that isn't back yet", both)
	d.after(time.Minute)
	d.wants("not typed yet", both)

	d.runs(b, program(12, "less", "/src")) // typed, and the user opened another
	d.after(time.Second)
	both[b] = "program /src less"
	d.restarts()
	d.after(time.Second)
	_, prev := d.file(resume.PrevFile)
	if got := prev.Panes; len(got) != 2 || !slices.ContainsFunc(got, func(p resume.Pane) bool { return p.Command == "claude --resume id-7" }) {
		t.Errorf("after a second restart %+v", got)
	}
	d.wants("after a second restart", both)
}

// A login shell runs programs from its startup files before Lua types.
func TestResumeKeepsWhatIsNotTypedThroughStartupFiles(t *testing.T) {
	for _, mode := range config.ResumeModes {
		d, _, _, a, b := startResume(t)
		uiMust(t, config.Set(d.side.p.Settings(), "resume.mode", mode))
		d.settings.load()
		d.claude.sessions[7] = agent.Session{ID: "id-7", Transcript: "/t.jsonl"}
		d.lines[2], d.lines[11] = "git status", "nvim"
		d.runs(a, program(7, "claude", "/src"))
		d.runs(b, program(11, "nvim", "/src"))
		d.after(0)
		d.rex.SetProcess(a, program(2, "git", "/src"))
		d.rex.SetProcess(b, program(2, "git", "/src"))
		d.restarts()
		d.sees(b, func(p rexPane) bool { return p.pid == 2 })
		held := map[string]string{a: "agent /src claude --resume id-7", b: "program /src nvim"}
		d.after(time.Second)
		d.wants(mode+": git in the startup files", held)
		d.runs(a, program(3, "-zsh", "/src"))
		d.runs(b, program(3, "-zsh", "/src"))
		d.after(time.Second)
		d.wants(mode+": the shell after it", held)
		d.after(resumeTypes)
		d.wants(mode+": nothing typed for long", map[string]string{a: "shell /src ", b: "shell /src "})
	}
}

func TestResumeKeepsWhatWasJustTyped(t *testing.T) {
	d, _, _, a, b := startResume(t)
	d.claude.sessions[7] = agent.Session{ID: "id-7", Transcript: "/t.jsonl", Folder: "/src/app"}
	d.claude.sessions[8] = agent.Session{ID: "id-8", Transcript: "/t.jsonl"}
	d.runs(a, program(7, "claude", "/src"))
	d.runs(b, program(8, "claude", "/src"))
	d.after(0)
	d.rex.SetProcess(a, program(1, "-zsh", "/src"))
	d.rex.SetProcess(b, program(2, "-zsh", "/src"))
	d.restarts()
	d.sees(b, func(p rexPane) bool { return p.pid == 2 })
	d.after(time.Second)

	d.claude.broken[18] = true
	d.runs(a, program(17, "claude", "/src"))
	d.runs(b, program(18, "claude", "/src"))
	typed := map[string]string{a: "agent /src/app claude --resume id-7", b: "agent /src claude --resume id-8"}
	d.after(time.Second)
	d.wants("no session yet", typed)
	d.after(resumeTypes)
	d.wants("still none", typed)

	d.claude.broken[18] = false
	d.claude.sessions[17] = agent.Session{ID: "id-9", Transcript: "/t.jsonl"}
	d.claude.sessions[18] = agent.Session{ID: "id-10"}
	d.after(time.Second)
	d.wants("sessions of their own", map[string]string{a: "agent /src claude --resume id-9", b: "agent /src claude"})
}

func TestResumeHoldsNoOtherAgentsCommand(t *testing.T) {
	d, _, _, a, b := startResume(t)
	d.claude.sessions[7] = agent.Session{ID: "id-7", Transcript: "/t.jsonl"}
	d.runs(a, program(7, "claude", "/src"))
	d.runs(b, program(8, "claude", "/src"))
	d.after(0)
	d.rex.SetProcess(a, program(9, "codex", "/src"))
	d.restarts()
	d.sees(a, func(p rexPane) bool { return p.pid == 9 })
	d.after(time.Second)
	d.wants("codex", map[string]string{a: "agent /src codex", b: "agent /src claude"})
}

func TestResumeRetriesItsFiles(t *testing.T) {
	d, _, _, a, b := startResume(t)
	d.runs(a, program(1, "zsh", "/one"))
	d.runs(b, program(2, "zsh", "/src"))
	uiMust(t, os.Chmod(d.state, 0o500))
	t.Cleanup(func() { _ = os.Chmod(d.state, 0o700) })
	d.after(0)
	uiMust(t, os.Chmod(d.state, 0o700))
	d.after(time.Second)
	d.wants("after a failed save", map[string]string{a: "shell /one ", b: "shell /src "})

	before, _ := d.file(resume.File)
	blocked := filepath.Join(d.state, resume.PrevFile)
	uiMust(t, os.MkdirAll(filepath.Join(blocked, "in it"), 0o700))
	d.restarts()
	d.after(time.Second)
	if now, _ := d.file(resume.File); now != before {
		t.Errorf("the old record overwritten:\n%s", now)
	}
	uiMust(t, os.RemoveAll(blocked))
	d.after(time.Second)
	if prev, _ := d.file(resume.PrevFile); prev != before {
		t.Errorf("kept %q, want %q", prev, before)
	}
}

func TestResumeFollowsItsSetting(t *testing.T) {
	s, p, _, _, a, b := sidecarTab1(t)
	sidecarShell(s, a)
	sidecarShell(s, b)
	t.Setenv("REX_SERVER", "unix://"+s.Socket)
	start(t, p, "1", false)
	there := func(name string) bool {
		_, err := os.Stat(filepath.Join(p.State, name))
		return err == nil
	}
	eventually(t, "the record", func() bool { return there(resume.File) })
	uiMust(t, os.WriteFile(filepath.Join(p.State, resume.PrevFile), []byte("{}"), 0o600))

	c := dial(t, p.Socket(), "cli")
	set := func(on bool) {
		t.Helper()
		uiMust(t, config.Set(p.Settings(), "resume.enabled", on), c.Call(testContext(t), wire.MethodSettingsChanged, nil, nil))
	}
	began := time.Now()
	set(false)
	eventually(t, "no record", func() bool { return !there(resume.File) && !there(resume.PrevFile) })
	if took := time.Since(began); took > resumeEvery/2 {
		t.Errorf("removed after %v", took)
	}
	set(true)
	eventually(t, "the record again", func() bool { return there(resume.File) })
}
