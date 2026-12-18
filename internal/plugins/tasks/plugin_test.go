package tasks

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

// app is the sidecar's side of the protocol, for a plugin that serve runs with
// a fake provider in a bubble of fake time.
type app struct {
	t         *testing.T
	in        *io.PipeWriter
	out       *outBuffer
	ended     chan error
	f         *fakeProvider
	statePath string
	today     string
	called    int
}

type outBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *outBuffer) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

// pluginTest runs test with a plugin that has had its init. The lists are made
// for the bubble's today, and state, when not nil, is the state file before
// the start.
func pluginTest(t *testing.T, reminders bool, lists func(today string) []list, state func(*savedState), test func(t *testing.T, a *app)) {
	testenv.Isolate(t)
	src := source{reminders: reminders, stateFile: GoogleStateFile}
	if reminders {
		src.stateFile = RemindersStateFile
	}
	dataDir := t.TempDir()
	statePath := filepath.Join(dataDir, src.stateFile)
	if state != nil {
		if _, err := changeState(statePath, state); err != nil {
			t.Fatal(err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		today := time.Now().Format(dateLayout)
		f := newFakeProvider(lists(today)...)
		src.provider = f
		in, toPlugin := io.Pipe()
		a := &app{t: t, in: toPlugin, out: &outBuffer{}, ended: make(chan error, 1), f: f, statePath: statePath, today: today}
		go func() {
			err := serve(src, in, a.out)
			_ = in.Close()
			a.ended <- err
		}()
		// Also after a Fatal: the end of input ends the plugin as shutdown does.
		defer func() {
			_ = toPlugin.Close()
			if err := <-a.ended; err != nil {
				t.Errorf("the plugin ended with %v", err)
			}
		}()
		a.send(plugin.Init{Protocol: 1, Theme: "claude", Cols: 80, Rows: 40, DataDir: dataDir})
		test(t, a)
		a.send(plugin.Shutdown{})
	})
}

// send sends each message and waits until the plugin has done what it can.
func (a *app) send(msgs ...plugin.Message) {
	a.t.Helper()
	for _, m := range msgs {
		if err := plugin.Send(a.in, m); err != nil {
			a.t.Fatal(err)
		}
		synctest.Wait()
	}
}

// take gives the messages that came since the last take.
func (a *app) take() []plugin.Message {
	a.t.Helper()
	synctest.Wait()
	a.out.mu.Lock()
	defer a.out.mu.Unlock()
	var msgs []plugin.Message
	for r := plugin.NewReader(bytes.NewReader(a.out.b.Bytes())); ; {
		m, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			a.t.Fatal(err)
		}
		msgs = append(msgs, m)
	}
	a.out.b.Reset()
	return msgs
}

// kinds names the messages but the renders, whose number depends on how the
// syncer's signals meet: "badge 2", "ask add: <title>", "unused g".
func kinds(msgs []plugin.Message) string {
	var out []string
	for _, m := range msgs {
		switch m := m.(type) {
		case plugin.Render:
		case plugin.Badge:
			out = append(out, "badge "+m.Text)
		case plugin.AskInput:
			out = append(out, "ask "+m.ID+": "+m.Title)
		case plugin.Unused:
			out = append(out, "unused "+m.Key)
		default:
			out = append(out, fmt.Sprintf("%T", m))
		}
	}
	return strings.Join(out, ", ")
}

// expectTaken checks the messages that came, and gives the text of the last
// render, which has to be there.
func (a *app) expectTaken(want string) string {
	a.t.Helper()
	msgs := a.take()
	if got := kinds(msgs); got != want {
		a.t.Errorf("got %q, want %q", got, want)
	}
	text := ""
	for _, m := range msgs {
		if r, ok := m.(plugin.Render); ok {
			text = screenText(sent(a.t, r, 80))
		}
	}
	if text == "" {
		a.t.Errorf("no render in %q", kinds(msgs))
	}
	return text
}

func (a *app) expectNothing() {
	a.t.Helper()
	if msgs := a.take(); len(msgs) > 0 {
		a.t.Errorf("sent %d messages: %q", len(msgs), kinds(msgs))
	}
}

func TestPluginFirstRows(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		a.expectNothing() // until the tab is shown
		if calls := a.f.takeCalls(); len(calls) != 0 {
			t.Errorf("calls before the tab is shown: %q", calls)
		}
		a.send(plugin.Visible{Visible: true})
		text := a.expectTaken("badge 2")
		has(t, text, "Piano practice", "first rows")
		has(t, text, "Reply to the landlord", "first rows")

		a.send(plugin.Resize{Cols: 40, Rows: 20})
		if r := a.take(); len(r) != 1 {
			t.Errorf("after a resize: %q", kinds(r))
		} else {
			sent(t, r[0].(plugin.Render), 40)
		}
		a.send(plugin.Visible{Visible: false}, plugin.Resize{Cols: 60, Rows: 20})
		a.expectNothing()
	})
}

func TestPluginRemindersHiddenList(t *testing.T) {
	hidden := func(st *savedState) { st.HiddenLists = map[string]bool{"L2": true} }
	pluginTest(t, true, keysReminders, hidden, func(t *testing.T, a *app) {
		a.send(plugin.Visible{Visible: true})
		text := a.expectTaken("badge 2")
		has(t, text, "Swim", "Reminders")
		hasnt(t, text, "Ship it", "Reminders with Work hidden")
	})
}

func TestPluginSignIn(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		a.f.fail("tasks", fmt.Errorf("google tasks: %w", ErrSignIn))
		a.send(plugin.Visible{Visible: true})
		has(t, a.expectTaken(""), "Sign-in needed · press L to sign in", "signed out")

		// A key makes the daily review due, hence the !.
		a.send(plugin.Key{Key: "L"})
		has(t, a.expectTaken("badge 2!"), "Piano practice", "signed in")
		if calls := a.f.takeCalls(); strings.Join(calls, ", ") != "tasks, login, tasks" {
			t.Errorf("calls %q", calls)
		}
	})
}

func TestPluginKeysAndInput(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		a.send(plugin.Visible{Visible: true})
		a.take()
		a.f.takeCalls()

		// A key makes the daily review due, hence the !.
		a.send(plugin.Key{Key: "a"})
		a.expectTaken("ask add: " + entryTitles[entryAdd] + ", badge 2!")
		a.send(typed(entryAdd, "B. Buy milk"))
		has(t, a.expectTaken("badge 3!"), "Buy milk", "added")
		if calls := a.f.takeCalls(); len(calls) == 0 || calls[0] != "add L B. Buy milk parent= previous=" {
			t.Errorf("calls %q", calls)
		}

		a.send(plugin.Key{Key: "g"})
		a.expectTaken("unused g")
		a.send(plugin.Input{ID: "gone"}, plugin.Click{ID: "nothing"})
		a.expectTaken("")
	})
}

func TestPluginContext(t *testing.T) {
	pluginTest(t, false, keysGoogle, nil, func(t *testing.T, a *app) {
		a.send(plugin.Visible{Visible: true})
		a.take()
		// A prompt today makes the daily review due.
		a.send(plugin.Context{Agent: "claude", LastPromptAt: time.Now().Unix()})
		has(t, a.expectTaken("badge 2!"), "Daily review due", "after a prompt")
		if st := readState(a.statePath); st.Prompted != a.today {
			t.Errorf("prompted %q", st.Prompted)
		}
	})
}

func TestPluginEnds(t *testing.T) {
	testenv.Isolate(t)
	for name, end := range map[string]string{"shutdown": `{"type":"shutdown"}` + "\n", "end of input": ""} {
		t.Run(name, func(t *testing.T) {
			lines := `{"type":"init","protocol":1,"cols":80,"rows":40,"data_dir":"` + t.TempDir() + `"}` + "\nnot JSON\n" + end
			var out bytes.Buffer
			src := source{provider: newFakeProvider(), stateFile: GoogleStateFile}
			if err := serve(src, strings.NewReader(lines), &out); err != nil || out.Len() != 0 {
				t.Errorf("error %v, sent %q", err, out.String())
			}
		})
	}
}

// shutdownTest runs a shown Google Tasks plugin with provider, presses x, which
// marks a task done, and gives how long the plugin took to end after shutdown.
func shutdownTest(t *testing.T, provider func(f *fakeProvider) Provider, prepare func(f *fakeProvider)) (f *fakeProvider, statePath string, took time.Duration) {
	testenv.Isolate(t)
	dataDir := t.TempDir()
	statePath = filepath.Join(dataDir, GoogleStateFile)
	synctest.Test(t, func(t *testing.T) {
		f = newFakeProvider(keysGoogle(time.Now().Format(dateLayout))...)
		in, toPlugin := io.Pipe()
		ended := make(chan error, 1)
		go func() {
			err := serve(source{provider: provider(f), stateFile: GoogleStateFile}, in, io.Discard)
			_ = in.Close()
			ended <- err
		}()
		send := func(m plugin.Message) {
			if err := plugin.Send(toPlugin, m); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		send(plugin.Init{Protocol: 1, Theme: "claude", Cols: 80, Rows: 40, DataDir: dataDir})
		send(plugin.Visible{Visible: true})
		f.takeCalls()
		prepare(f)
		send(plugin.Key{Key: "x"})
		start := time.Now()
		send(plugin.Shutdown{})
		if err := <-ended; err != nil {
			t.Errorf("the plugin ended with %v", err)
		}
		took = time.Since(start)
		_ = toPlugin.Close()
		time.Sleep(plugin.Grace) // for what the plugin left behind to end
	})
	return f, statePath, took
}

func TestPluginShutdownSendsChanges(t *testing.T) {
	asIs := func(f *fakeProvider) Provider { return f }
	f, statePath, took := shutdownTest(t, asIs, func(f *fakeProvider) {
		release := f.hold("update")
		time.AfterFunc(time.Second, func() { close(release) })
	})
	if calls := f.takeCalls(); len(calls) != 1 || !strings.HasPrefix(calls[0], "update L ") {
		t.Errorf("calls %q", calls)
	}
	if took != time.Second || readState(statePath).ChangedAt == 0 {
		t.Errorf("ended after %v, state %+v", took, readState(statePath))
	}
}

func TestPluginShutdownLeavesHungProvider(t *testing.T) {
	var release chan struct{} // made in the bubble, so a wait for it counts as blocked
	deaf := func(f *fakeProvider) Provider {
		release = make(chan struct{})
		return deafProvider{f, release}
	}
	// The update ends once the plugin did, so the bubble can end.
	_, _, took := shutdownTest(t, deaf, func(*fakeProvider) {
		time.AfterFunc(plugin.Grace, func() { close(release) })
	})
	if took != drainLimit+endLimit {
		t.Errorf("ended after %v", took)
	}
}

func TestRunArguments(t *testing.T) {
	g := stubGoogle(t)
	g.keychain.store("client", "")
	for _, args := range [][]string{{"nope"}, {"import-client"}, {"login", "now"}} {
		if err := RunTasks(args, nil, io.Discard); err == nil || err.Error() != tasksUsage {
			t.Errorf("tasks %q: %v", args, err)
		}
	}
	if err := RunReminders([]string{"login"}, nil, io.Discard); err == nil {
		t.Error("reminders takes an argument")
	}

	// Without a client it stops before it listens or opens the browser.
	if err := RunTasks([]string{"login"}, nil, io.Discard); !errors.Is(err, ErrNotSetUp) || len(g.pages) != 0 {
		t.Errorf("login: %v, opened %q", err, g.pages)
	}

	var out strings.Builder
	file := clientFile(t, `{"installed":{"client_id":"my-id","client_secret":"s"}}`)
	if err := RunTasks([]string{"import-client", file}, nil, &out); err != nil {
		t.Fatal(err)
	}
	has(t, out.String(), "Stored the client in the Keychain. Delete "+file, "import-client")
	has(t, g.keychain.input(), "my-id", "the Keychain's input")
}
