package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// TestMain lets the test binary also play the plugins.
func TestMain(m *testing.M) {
	if os.Getenv("HOST_TEST_PLUGIN") != "" {
		play(os.Args[1])
		return
	}
	os.Exit(m.Run())
}

func play(part string) {
	say := func(m Message) {
		if err := Send(os.Stdout, m); err != nil {
			os.Exit(9)
		}
	}
	messages := NewReader(os.Stdin)
	switch part {
	case "plugin-run": // as the built-in plugins are started
		fmt.Print("{broken\n", `{"type":"sparkle"}`, "\n", `{"type":"key","key":"a"}`, "\n")
		say(Log{"a message"})
		fmt.Fprint(os.Stderr, "\x1b[31mred\x1b[0m error\n")
		for {
			m, err := messages.Read()
			if err != nil {
				os.Exit(8)
			}
			if m == (Shutdown{}) {
				_ = os.WriteFile("ended", []byte(strings.Join(os.Args[1:], " ")), 0o600)
				return
			}
			line, _ := Encode(m)
			say(Notify{strings.TrimSpace(string(line))})
		}
	case "silent":
		for {
			if _, err := messages.Read(); err != nil {
				return
			}
		}
	case "crash":
		for {
			m, err := messages.Read()
			if c, ok := m.(Context); ok {
				say(Notify{c.Cwd})
			}
			if _, ok := m.(Visible); ok || err != nil {
				fmt.Fprint(os.Stderr, "first\nit broke: 5\n\n")
				os.Exit(3)
			}
		}
	case "tabs":
		for {
			m, err := messages.Read()
			switch {
			case err != nil:
				return
			case m == Key{"focus"}:
				say(Focus{"b1"})
			case m == Key{"crash"}:
				os.Exit(3)
			}
			if tab, ok := m.(Tab); ok {
				say(Notify{tab.Agents[0].Name})
			}
		}
	case "late":
		say(Notify{"ready"})
		for m := Message(nil); m != (Shutdown{}); {
			m, _ = messages.Read()
		}
		say(Notify{"too late"})
	case "actions":
		for {
			m, err := messages.Read()
			if err != nil {
				os.Exit(8)
			}
			c, ok := m.(Call)
			switch {
			case !ok:
			case c.Action == "echo":
				say(Render{}) // for the sidecar alone
				say(Result{ID: "0", Error: "nobody asked"})
				say(Result{ID: c.ID, Result: []byte(`{"text":"` + c.Args["text"] + `"}`)})
			case c.Action == "fail":
				say(Result{ID: c.ID, Error: "\x1b[31mno\x1b[0m list"})
			case c.Action == "crash":
				fmt.Fprint(os.Stderr, "it broke\n")
				os.Exit(3)
			}
		}
	case "end":
	case "deaf":
		time.Sleep(time.Minute)
	case "flood":
		for {
			say(Notify{"again"})
		}
	case "long line":
		for {
			fmt.Print(strings.Repeat("x", 10_000))
		}
	case "noise":
		for {
			fmt.Fprintln(os.Stderr, "noise")
		}
	case "polite":
		term := make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGTERM)
		say(Notify{"ready"})
		<-term
		_ = os.WriteFile("terminated", nil, 0o600)
	case "stubborn":
		signal.Ignore(syscall.SIGTERM) // sleep inherits this
		say(Notify{strconv.Itoa(leave(false))})
		time.Sleep(time.Minute)
	case "parent", "runaway":
		say(Notify{strconv.Itoa(leave(part == "runaway"))})
		fmt.Fprint(os.Stderr, "no more")
		os.Exit(1)
	}
}

// leave starts a program that holds the plugin's output open.
func leave(ownGroup bool) (pid int) {
	cmd := exec.Command("/bin/sleep", "60")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: ownGroup}
	if err := cmd.Start(); err != nil {
		os.Exit(7)
	}
	return cmd.Process.Pid
}

type crash struct {
	text  string
	final bool
}

type running struct {
	*Host
	t       *testing.T
	got     chan Message
	crashes chan crash
	log     bytes.Buffer // read it after stop
	stop    func()       // returns when Run has
}

func playing(t *testing.T, part string) Plugin {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Plugin{Manifest: Manifest{Name: "test", Command: []string{binary, part}}}
}

func isolateHost(t *testing.T) {
	t.Helper()
	testenv.Isolate(t)
	t.Setenv("HOST_TEST_PLUGIN", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0") // or each plugin takes a second to end
}

func newHost(t *testing.T, p Plugin) *running {
	t.Helper()
	r := &running{t: t, got: make(chan Message, 1000), crashes: make(chan crash, 100)}
	r.Host = NewHost(p, filepath.Join(t.TempDir(), "data"), slog.New(slog.NewTextHandler(&r.log, nil)),
		func(m Message) { r.got <- m },
		func(text string, final bool) { r.crashes <- crash{text, final} })
	return r
}

func (r *running) run() {
	ctx, cancel := context.WithCancel(context.Background())
	var ended sync.WaitGroup
	ended.Go(func() { r.Run(ctx) })
	r.stop = func() {
		cancel()
		ended.Wait()
	}
	r.t.Cleanup(r.stop)
}

func wait[T any](t *testing.T, what string, from <-chan T) T {
	t.Helper()
	select {
	case got := <-from:
		return got
	case <-time.After(20 * time.Second):
		t.Fatalf("not in time: %s", what)
		panic("unreachable")
	}
}

func (r *running) expect(want ...string) {
	r.t.Helper()
	for _, text := range want {
		if got := wait(r.t, text, r.got); got != (Notify{text}) {
			r.t.Errorf("got %+v, want %s", got, text)
		}
	}
}

func (r *running) expectCrash(want crash) {
	r.t.Helper()
	if got := wait(r.t, want.text, r.crashes); got != want {
		r.t.Errorf("crashed with %+v, want %+v", got, want)
	}
}

func (r *running) pid() int {
	r.t.Helper()
	m := wait(r.t, "a process ID", r.got)
	pid, err := strconv.Atoi(m.(Notify).Text)
	if err != nil {
		r.t.Fatal(err)
	}
	return pid
}

func gone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

func TestHostRunsBuiltIn(t *testing.T) {
	isolateHost(t)
	t.Setenv("PATH", "")
	folder := filepath.Join(t.TempDir(), "with a space")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(folder, "raptor pack")
	symlink(t, playing(t, "").Command[0], binary)

	r := newHost(t, BuiltIn(binary)[0])
	r.Send(Context{Agent: "claude", Cwd: "/old"})
	r.Send(Context{Agent: "codex", Cwd: "/repo"})
	r.Send(Resize{40, 50})
	r.Send(Visible{true})
	r.run()
	r.expect(
		`{"type":"init","protocol":1,"theme":"codex","cols":40,"rows":50,"data_dir":"`+r.dataDir+`"}`,
		`{"type":"context","agent":"codex","cwd":"/repo","repo":"","turn_files":[],"last_prompt_at":0,"session_id":"","window_id":""}`,
		`{"type":"resize","cols":40,"rows":50}`,
		`{"type":"visible","visible":true}`,
	)
	if !r.Send(Key{"j"}) || !r.Send(Click{"a"}) {
		t.Error("a message wasn't taken")
	}
	r.expect(`{"type":"key","key":"j"}`, `{"type":"click","id":"a"}`)
	r.stop()

	if args, err := os.ReadFile(filepath.Join(r.dataDir, "ended")); err != nil || string(args) != "plugin-run changes" {
		t.Errorf("ended in its data folder with %q, %v", args, err)
	}
	if len(r.got) > 0 || len(r.crashes) > 0 {
		t.Errorf("%d more messages and %d crashes", len(r.got), len(r.crashes))
	}
	log := r.log.String()
	for _, want := range []string{`msg="plugin's message" plugin=changes text="a message"`, `text="red error"`, "broken message"} {
		if !strings.Contains(log, want) {
			t.Errorf("%s isn't in the log:\n%s", want, log)
		}
	}
	if strings.Contains(log, "\x1b") {
		t.Errorf("escape sequence in the log: %q", log)
	}
}

func TestHostRunsInFolder(t *testing.T) {
	isolateHost(t)
	folder := folderWith(t, good)
	write(t, filepath.Join(folder, "notes"), `#!/bin/sh
echo '{"type":"notify","text":"'"$PWD $1"'"}'
while read -r line; do :; done
`, 0o755)
	p, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	r := newHost(t, p)
	r.run()
	r.expect(folder + " --fast")
}

func TestHostStartsTheInstalledVersion(t *testing.T) {
	isolateHost(t)
	folder := folderWith(t, good)
	write(t, filepath.Join(folder, "notes"), "#!/bin/sh\nexit 1\n", 0o755)
	p, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	r := newHost(t, p)
	r.delay = time.Hour
	r.run()
	r.expectCrash(crash{"ended with exit status 1", false})
	write(t, filepath.Join(folder, "new"), `#!/bin/sh
echo '{"type":"notify","text":"new"}'
while read -r line; do :; done
`, 0o755)
	write(t, filepath.Join(folder, "plugin.toml"), strings.Replace(good, "./notes", "./new", 1), 0o600)
	r.Send(Visible{true})
	r.expect("new")
}

func TestHostRefusesAnotherPlugin(t *testing.T) {
	isolateHost(t)
	folder := folderWith(t, good)
	write(t, filepath.Join(folder, "notes"), "#!/bin/sh\nexit 1\n", 0o755)
	p, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(folder, "plugin.toml"), strings.Replace(good, `"notes"`, `"other"`, 1), 0o600)
	r := newHost(t, p)
	r.delay = time.Hour
	r.run()
	r.expectCrash(crash{folder + ` has the plugin "other" now, and not "notes"`, false})
}

func TestHostDropsWhatComesTooLate(t *testing.T) {
	isolateHost(t)
	r := newHost(t, playing(t, "late"))
	r.run()
	r.expect("ready")
	r.stop()
	if len(r.got) > 0 {
		t.Errorf("after the end came %+v", <-r.got)
	}
}

func TestHostSilent(t *testing.T) {
	isolateHost(t)
	r := newHost(t, playing(t, "silent"))
	r.unread = 50 * time.Millisecond
	r.run()
	select {
	case got := <-r.crashes:
		t.Errorf("a plugin with nothing to say: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestHostCrash(t *testing.T) {
	isolateHost(t)
	r := newHost(t, playing(t, "crash"))
	r.delay = time.Millisecond
	r.Send(Context{Cwd: "/first"})
	r.Send(Visible{true})
	r.run()
	four := func(cwd string) {
		t.Helper()
		for i := range 4 {
			r.expect(cwd)
			r.expectCrash(crash{"it broke: 5", i == 3})
		}
	}
	four("/first")

	if r.Send(Key{"j"}) {
		t.Error("a key was taken without a process")
	}
	r.Send(Context{Cwd: "/second"})
	r.Send(Visible{true})
	r.Send(Visible{false})
	select {
	case got := <-r.got:
		t.Errorf("started without being shown again: %+v", got)
	case <-time.After(50 * time.Millisecond):
	}
	r.Send(Visible{true})
	four("/second")
}

func TestHostShownBeforeRestart(t *testing.T) {
	isolateHost(t)
	r := newHost(t, playing(t, "end"))
	r.delay = time.Hour
	r.run()
	r.expectCrash(crash{"ended with exit status 0", false})
	r.Send(Visible{true})
	r.expectCrash(crash{"ended with exit status 0", false})
}

func TestHostDelays(t *testing.T) {
	testenv.Isolate(t)
	r := newHost(t, Plugin{})
	for range 2 {
		for i, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
			if delay, final := r.countCrash(); delay != want || final {
				t.Errorf("crash %d: %s, final %v", i+1, delay, final)
			}
		}
		if _, final := r.countCrash(); !final {
			t.Error("restarted a fourth time")
		}
		r.Send(Visible{false})
		r.Send(Visible{true})
	}
}

func TestHostCannotStart(t *testing.T) {
	isolateHost(t)
	r := newHost(t, Plugin{Manifest: Manifest{Command: []string{"/nonexistent/program"}}})
	r.delay = time.Hour
	r.run()
	if got := wait(t, "the failure", r.crashes); !strings.Contains(got.text, "no such file") || got.final {
		t.Errorf("%+v", got)
	}
}

func TestHostCall(t *testing.T) {
	isolateHost(t)
	r := newHost(t, playing(t, "actions"))
	r.delay = time.Millisecond
	r.run()
	ctx := t.Context()
	if result, err := r.Call(ctx, "echo", map[string]string{"text": "milk"}); err != nil || string(result) != `{"text":"milk"}` {
		t.Errorf("echo: %s, %v", result, err)
	}
	if got := wait(t, "the render", r.got); !reflect.DeepEqual(got, Render{}) || len(r.got) > 0 {
		t.Errorf("for the sidecar came %+v, and %d more", got, len(r.got))
	}
	long := map[string]string{"text": strings.Repeat("x", MaxLine)}
	brief, cancelBrief := context.WithTimeout(ctx, 5*time.Second)
	defer cancelBrief()
	if _, err := r.Call(brief, "echo", long); !errors.Is(err, ErrTooLong) {
		t.Errorf("a call over the limit: %v", err)
	}
	if _, err := r.Call(ctx, "fail", nil); fmt.Sprint(err) != "no list" {
		t.Errorf("an error: %v", err)
	}
	slow, cancel := context.WithTimeoutCause(ctx, 50*time.Millisecond, errors.New("too slow"))
	defer cancel()
	if _, err := r.Call(slow, "nothing", nil); fmt.Sprint(err) != "too slow" {
		t.Errorf("no answer: %v", err)
	}
	if _, err := r.Call(ctx, "crash", nil); fmt.Sprint(err) != "it broke. "+MayBeDone {
		t.Errorf("a crash: %v", err)
	}
	r.expectCrash(crash{"it broke", false})
	var result []byte
	var err error
	testenv.Eventually(t, "the restart", func() bool {
		result, err = r.Call(ctx, "echo", map[string]string{"text": "again"})
		return !errors.Is(err, ErrNotTaken)
	})
	if err != nil || string(result) != `{"text":"again"}` {
		t.Errorf("after the restart: %s, %v", result, err)
	}

	r.stop()
	if _, err := r.Call(ctx, "echo", nil); !errors.Is(err, ErrNotTaken) {
		t.Errorf("after the end: %v", err)
	}
	if r.Send(Key{"j"}) {
		t.Error("a key was taken after the end")
	}
}

// TestHostCallEnds has a call wait while the host ends.
func TestHostCallEnds(t *testing.T) {
	isolateHost(t)
	r := newHost(t, playing(t, "actions"))
	r.run()
	answer := make(chan error, 1)
	go func() {
		_, err := r.Call(t.Context(), "nothing", nil)
		answer <- err
	}()
	testenv.Eventually(t, "the call", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.calls) == 1
	})
	r.stop()
	if err := wait(t, "the answer", answer); fmt.Sprint(err) != errEnded.Error()+". "+MayBeDone {
		t.Errorf("got %v", err)
	}
}

func TestHostWaiting(t *testing.T) {
	testenv.Isolate(t)
	r := newHost(t, Plugin{})
	r.Send(Call{ID: "early"})
	r.Send(Visible{true})
	r.Send(Context{Agent: "pi"})
	first := r.begin()
	r.Send(Context{Agent: "codex"}) // before the first ones are written
	if want := []Message{Init{Protocol: 1, Theme: "pi", DataDir: r.dataDir}, Context{Agent: "pi"}, Resize{}, Visible{true}}; !reflect.DeepEqual(first, want) {
		t.Errorf("at the start: %+v", first)
	}
	if want := []Message{Call{ID: "early"}, Context{Agent: "codex"}}; !reflect.DeepEqual(r.waiting, want) {
		t.Errorf("after the first ones: %+v", r.waiting)
	}
	r.waiting = nil

	for i := range 1000 {
		r.Send(Resize{i, i})
		r.Send(Context{LastPromptAt: int64(i)})
	}
	r.Send(Click{"old"})
	r.Send(Context{Cwd: "/new"})
	if want := []Message{Resize{999, 999}, Click{"old"}, Context{Cwd: "/new"}}; !reflect.DeepEqual(r.waiting, want) {
		t.Errorf("waiting: %+v", r.waiting)
	}
	taken := 1
	for r.Send(Key{"j"}) {
		taken++
	}
	if taken > maxWaiting {
		t.Errorf("%d events wait", taken)
	}
	if !r.Send(Visible{false}) {
		t.Error("too many events keep out the tab's state")
	}
}

func TestHostEndsBadPlugins(t *testing.T) {
	for part, want := range map[string]string{
		"deaf":      errUnread.Error(),
		"flood":     errFlood.Error(),
		"noise":     errFlood.Error(),
		"long line": ErrTooLong.Error(),
	} {
		t.Run(part, func(t *testing.T) {
			isolateHost(t)
			r := newHost(t, playing(t, part))
			r.grace, r.delay = 20*time.Millisecond, time.Hour
			switch part {
			case "deaf":
				r.unread = 50 * time.Millisecond
				r.Send(Context{Cwd: strings.Repeat("x", 500_000)}) // more than a pipe takes
			case "flood", "noise":
				r.maxFlood = 1_000_000
			}
			r.run()
			r.expectCrash(crash{want, false})
			r.stop()
			if lines := strings.Count(r.log.String(), "\n"); lines > maxLogged+2 {
				t.Errorf("%d lines in the log", lines)
			}
			if part == "noise" && !strings.Contains(r.log.String(), "left out") {
				t.Error("the log doesn't tell that lines are missing")
			}
		})
	}
}

// TestFloodInALongLine has a plugin that writes too much amid a line and then
// nothing more.
func TestFloodInALongLine(t *testing.T) {
	isolateHost(t)
	h := newHost(t, playing(t, "polite"))
	for _, first := range []int{100, 4096} { // less than bufio.Reader has room for, and all of it
		out, plugin := io.Pipe()
		t.Cleanup(func() { _ = plugin.Close() })
		ended := make(chan error, 1)
		go func() {
			_, err := h.readErrors(metered{out, &rate{per: time.Hour}, first + 50})
			ended <- err
		}()
		for _, n := range []int{first, 100} {
			if _, err := plugin.Write(bytes.Repeat([]byte("x"), n)); err != nil {
				t.Fatal(err)
			}
		}
		if err := wait(t, "the end", ended); !errors.Is(err, errFlood) {
			t.Errorf("%d bytes and then 100: %v", first, err)
		}
	}
}

func TestHostTerminates(t *testing.T) {
	isolateHost(t)
	r := newHost(t, playing(t, "polite"))
	r.grace = time.Second
	r.run()
	r.expect("ready")
	r.stop()
	if _, err := os.Stat(filepath.Join(r.dataDir, "terminated")); err != nil {
		t.Error(err)
	}
}

func TestHostKills(t *testing.T) {
	isolateHost(t)
	r := newHost(t, playing(t, "stubborn"))
	r.grace = 50 * time.Millisecond
	r.run()
	child := r.pid()
	r.stop()
	testenv.Eventually(t, "the end of the plugin's child", func() bool { return gone(child) })
	if len(r.crashes) > 0 {
		t.Error("ending it counts as a crash")
	}
}

func TestHostCrashLeavesChild(t *testing.T) {
	for _, part := range []string{"parent", "runaway"} {
		t.Run(part, func(t *testing.T) {
			isolateHost(t)
			r := newHost(t, playing(t, part))
			r.grace, r.delay = 500*time.Millisecond, time.Hour
			r.run()
			child := r.pid()
			if part == "runaway" {
				defer func() { _ = syscall.Kill(child, syscall.SIGKILL) }()
			}
			r.expectCrash(crash{"no more", false})
			if part == "parent" {
				testenv.Eventually(t, "the child's end", func() bool { return gone(child) })
			}
		})
	}
}

func tabOf(name string) Tab { return Tab{Agents: []TabAgent{{Name: name}}} }

func tabbed() Plugin { return Plugin{Manifest: Manifest{Needs: []string{"tab"}}} }

func (r *running) waitingNow() []Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.waiting)
}

func TestHostTabAfterRestart(t *testing.T) {
	isolateHost(t)
	p := playing(t, "tabs")
	p.Needs = []string{"tab"}
	r := newHost(t, p)
	r.delay, r.tabEvery = time.Millisecond, 0
	r.Send(Visible{true})
	r.Send(tabOf("one"))
	r.run()
	r.expect("one")
	r.Send(tabOf("two"))
	r.expect("two")
	r.Send(Key{"focus"})
	if got := wait(t, "the focus", r.got); got != (Focus{"b1"}) {
		t.Errorf("got %+v", got)
	}
	r.Send(Key{"crash"})
	r.expectCrash(crash{"ended with exit status 3", false})
	r.expect("two")
}

func TestHostTabWhileHidden(t *testing.T) {
	testenv.Isolate(t)
	r := newHost(t, tabbed())
	r.tabEvery = 0
	if !r.Send(tabOf("old")) || !r.Send(tabOf("new")) {
		t.Error("a tab wasn't taken")
	}
	start := []Message{Init{Protocol: 1, DataDir: r.dataDir}, Context{}, Resize{}}
	if got := r.begin(); !reflect.DeepEqual(got, append(slices.Clone(start), Visible{})) {
		t.Errorf("hidden at the start: %+v", got)
	}
	r.Send(Visible{true})
	if want := []Message{tabOf("new"), Visible{true}}; !reflect.DeepEqual(r.waiting, want) {
		t.Errorf("shown: %+v", r.waiting)
	}
	r.Send(Visible{false})
	if want := []Message{Visible{false}}; !reflect.DeepEqual(r.waiting, want) {
		t.Errorf("hidden before it was taken: %+v", r.waiting)
	}
	r.Send(Visible{true})
	if want := []Message{tabOf("new"), Visible{true}}; !reflect.DeepEqual(r.waiting, want) {
		t.Errorf("shown again: %+v", r.waiting)
	}
	if got := r.begin(); !reflect.DeepEqual(got, append(slices.Clone(start), tabOf("new"), Visible{true})) || len(r.waiting) > 0 {
		t.Errorf("restarted: %+v, then %+v", got, r.waiting)
	}
	r.Send(Visible{false})
	r.Send(Visible{true})
	if want := []Message{Visible{true}}; !reflect.DeepEqual(r.waiting, want) {
		t.Errorf("shown with nothing new: %+v", r.waiting)
	}
}

func TestHostTabThrottled(t *testing.T) {
	testenv.Isolate(t)
	r := newHost(t, tabbed())
	r.tabEvery = time.Hour
	r.Send(Visible{true})
	for _, name := range []string{"one", "two", "three"} {
		r.Send(tabOf(name))
	}
	if want := []Message{Visible{true}, tabOf("one")}; !reflect.DeepEqual(r.waitingNow(), want) {
		t.Errorf("within the time: %+v", r.waitingNow())
	}

	r = newHost(t, tabbed())
	r.tabEvery = 20 * time.Millisecond
	r.Send(Visible{true})
	for _, name := range []string{"one", "two", "three"} {
		r.Send(tabOf(name))
	}
	want := []Message{Visible{true}, tabOf("three")}
	testenv.Eventually(t, "the last tab", func() bool { return reflect.DeepEqual(r.waitingNow(), want) })
}

func TestHostTabNotNeeded(t *testing.T) {
	testenv.Isolate(t)
	r := newHost(t, Plugin{})
	r.tabEvery = 0
	r.Send(Visible{true})
	if r.Send(tabOf("one")) {
		t.Error("a tab was taken")
	}
	if slices.ContainsFunc(r.waiting, isTab) || slices.ContainsFunc(r.begin(), isTab) {
		t.Errorf("a tab was sent: %+v", r.waiting)
	}
}
