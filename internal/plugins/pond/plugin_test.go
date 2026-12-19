package pond

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

// app is the host's side of the protocol, for a pond that serve runs with a
// fake ps in a bubble of fake time.
type app struct {
	t      *testing.T
	in     *io.PipeWriter
	out    *outBuffer
	ps     atomic.Int64 // calls of the fake ps
	psFail atomic.Bool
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

// pondTest runs test with a pond of 80x4 cells that has had its init.
func pondTest(t *testing.T, test func(t *testing.T, a *app)) {
	synctest.Test(t, func(t *testing.T) {
		in, toPlugin := io.Pipe()
		a := &app{t: t, in: toPlugin, out: &outBuffer{}}
		j := newJobs()
		j.processes = func(context.Context) (map[int]agent.Process, error) {
			a.ps.Add(1)
			if a.psFail.Load() {
				return nil, errors.New("ps failed")
			}
			return map[int]agent.Process{11: {Parent: 10, Argv0: "/bin/zsh"}, 12: {Parent: 11, Argv0: "make"}}, nil
		}
		ended := make(chan error, 1)
		go func() {
			err := serve(in, a.out, j)
			_ = in.Close()
			ended <- err
		}()
		defer func() {
			_ = toPlugin.Close()
			if err := <-ended; err != nil {
				t.Errorf("the plugin ended with %v", err)
			}
		}()
		a.send(plugin.Init{Protocol: 1, Cols: 80, Rows: 4})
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

// wait lets fake time pass.
func (a *app) wait(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// take names the messages since the last take: "render", "focus block:2",
// "unused j".
func (a *app) take() string {
	a.t.Helper()
	synctest.Wait()
	a.out.mu.Lock()
	defer a.out.mu.Unlock()
	var out []string
	for r := plugin.NewReader(bytes.NewReader(a.out.b.Bytes())); ; {
		m, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			a.t.Fatal(err)
		}
		switch m := m.(type) {
		case plugin.Render:
			out = append(out, "render")
		case plugin.Focus:
			out = append(out, "focus "+m.Block)
		case plugin.Unused:
			out = append(out, "unused "+m.Key)
		default:
			out = append(out, fmt.Sprintf("%T", m))
		}
	}
	a.out.b.Reset()
	return strings.Join(out, ", ")
}

// renders counts the renders in what take gave, and fails on anything else.
func (a *app) renders() int {
	a.t.Helper()
	got := a.take()
	if got == "" {
		return 0
	}
	n := strings.Count(got, "render")
	if n != len(strings.Split(got, ", ")) {
		a.t.Errorf("more than renders: %q", got)
	}
	return n
}

var (
	// The idle agent has no pid, so it has no busy job either.
	idleTab = plugin.Tab{Agents: []plugin.TabAgent{{Block: "block:1", Agent: "claude", State: "idle"}}}
	busyTab = plugin.Tab{
		Agents: []plugin.TabAgent{{Block: "block:1", Agent: "claude", State: "working", Pid: 10}},
		Panes:  []plugin.TabPane{{Block: "block:2", Program: "nvim", Cwd: "/src/app"}},
	}
)

func TestPondHidden(t *testing.T) {
	pondTest(t, func(t *testing.T, a *app) {
		a.send(busyTab, plugin.Resize{Cols: 100, Rows: 5})
		a.wait(10 * time.Second)
		if got := a.take(); got != "" || a.ps.Load() != 0 {
			t.Errorf("a hidden pond sent %q and ran ps %d times", got, a.ps.Load())
		}
		a.send(plugin.Visible{Visible: true})
		if n := a.renders(); n != 1 || a.ps.Load() != 1 {
			t.Errorf("on show: %d renders, %d ps", n, a.ps.Load())
		}
		a.send(plugin.Visible{Visible: false})
		a.take()
		a.wait(10 * time.Second)
		if got := a.take(); got != "" || a.ps.Load() != 1 {
			t.Errorf("hidden again: %q, %d ps", got, a.ps.Load())
		}
	})
}

func TestPondFrames(t *testing.T) {
	pondTest(t, func(t *testing.T, a *app) {
		a.send(idleTab, plugin.Visible{Visible: true})
		// Frame 0 closes the idle crab's eyes and frame 1 opens them.
		a.wait(frameEvery)
		if n := a.renders(); n != 2 {
			t.Errorf("%d renders for a blink", n)
		}
		// From frame 2 nothing moves, so the frames come every second, and frame
		// 20 is 18 seconds later.
		a.wait(frameEvery + 17*time.Second)
		if n := a.renders(); n != 0 {
			t.Errorf("a still pond sent %d renders", n)
		}
		a.wait(stillEvery)
		if n := a.renders(); n != 1 {
			t.Errorf("%d renders for the next blink", n)
		}
		a.wait(frameEvery)
		if n := a.renders(); n != 1 {
			t.Errorf("%d renders for the blink's end", n)
		}

		a.send(busyTab)
		a.take()
		a.wait(4 * frameEvery)
		if n := a.renders(); n < 3 {
			t.Errorf("a busy pond sent %d renders in a second", n)
		}
	})
}

func TestPondJobs(t *testing.T) {
	pondTest(t, func(t *testing.T, a *app) {
		a.send(plugin.Visible{Visible: true}, idleTab)
		if a.ps.Load() != 2 {
			t.Errorf("%d ps on show and tab", a.ps.Load())
		}
		a.send(idleTab)
		if a.ps.Load() != 2 {
			t.Errorf("the same tab again ran ps: %d", a.ps.Load())
		}
		a.wait(jobsEvery)
		if a.ps.Load() != 3 {
			t.Errorf("%d ps after 3 s", a.ps.Load())
		}
		a.send(busyTab)
		a.wait(2 * time.Second) // the tab started the 3 s again
		if a.ps.Load() != 4 {
			t.Errorf("%d ps after a tab change", a.ps.Load())
		}
		a.wait(time.Second)
		if a.ps.Load() != 5 {
			t.Errorf("%d ps 3 s after the tab change", a.ps.Load())
		}
		if lines := plainLines(a.sent(t).Rows); !strings.Contains(strings.Join(lines, "\n"), "make") {
			t.Errorf("no job crab in %q", lines)
		}

		a.send(plugin.Visible{Visible: false}, idleTab)
		a.wait(time.Minute)
		if a.ps.Load() != 5 {
			t.Errorf("%d ps while hidden", a.ps.Load())
		}
		a.send(plugin.Visible{Visible: true})
		if a.ps.Load() != 6 {
			t.Errorf("%d ps on show", a.ps.Load())
		}
	})
}

func TestPondKeepsJobsWhenPsFails(t *testing.T) {
	pondTest(t, func(t *testing.T, a *app) {
		a.send(busyTab, plugin.Visible{Visible: true})
		if lines := plainLines(a.sent(t).Rows); !strings.Contains(strings.Join(lines, "\n"), "make") {
			t.Fatalf("no job crab in %q", lines)
		}
		a.psFail.Store(true)
		before := a.ps.Load()
		a.wait(jobsEvery + frameEvery)
		if a.ps.Load() != before+1 {
			t.Errorf("%d ps after a failed one, want %d", a.ps.Load(), before+1)
		}
		if lines := plainLines(a.sent(t).Rows); !strings.Contains(strings.Join(lines, "\n"), "make") {
			t.Errorf("the job crab went with a failed ps: %q", lines)
		}
	})
}

func TestPondZeroSize(t *testing.T) {
	pondTest(t, func(t *testing.T, a *app) {
		a.send(busyTab, plugin.Visible{Visible: true})
		a.take()
		a.send(plugin.Resize{Cols: 1000, Rows: 0}) // as the host sends a pane without rows
		a.wait(4 * frameEvery)
		if got := a.take(); got != "" {
			t.Errorf("a pond without rows sent %q", got)
		}
		a.send(plugin.Resize{Cols: 80, Rows: 4})
		if n := a.renders(); n == 0 {
			t.Error("no render after the rows came back")
		}
	})
}

type failingWriter struct{}

var errWrite = errors.New("the host went away")

func (failingWriter) Write([]byte) (int, error) { return 0, errWrite }

func TestPondEndsWhenSendFails(t *testing.T) {
	var in bytes.Buffer
	for _, m := range []plugin.Message{plugin.Init{Protocol: 1, Cols: 80, Rows: 4}, busyTab, plugin.Visible{Visible: true}} {
		if err := plugin.Send(&in, m); err != nil {
			t.Fatal(err)
		}
	}
	j := newJobs()
	j.processes = func(context.Context) (map[int]agent.Process, error) { return nil, nil }
	if err := serve(&in, failingWriter{}, j); !errors.Is(err, errWrite) {
		t.Errorf("serve ended with %v, want %v", err, errWrite)
	}
}

// sent is the last render since the last take, which it does.
func (a *app) sent(t *testing.T) plugin.Render {
	t.Helper()
	synctest.Wait()
	a.out.mu.Lock()
	data := bytes.Clone(a.out.b.Bytes())
	a.out.b.Reset()
	a.out.mu.Unlock()
	var last plugin.Render
	for r := plugin.NewReader(bytes.NewReader(data)); ; {
		m, err := r.Read()
		if err != nil {
			break
		}
		if render, ok := m.(plugin.Render); ok {
			last = render
		}
	}
	return last
}

func TestPondClick(t *testing.T) {
	pondTest(t, func(t *testing.T, a *app) {
		a.send(busyTab, plugin.Visible{Visible: true})
		ids := idsOf(a.sent(t).Rows)
		if !ids["block:1"] || !ids["block:2"] {
			t.Fatalf("click IDs %v", ids)
		}
		a.send(plugin.Click{ID: "block:2"}, plugin.Click{ID: ""}, plugin.Key{Key: "j"})
		if got := a.take(); got != "focus block:2, unused j" {
			t.Errorf("got %q", got)
		}
	})
}

func TestPondEnds(t *testing.T) {
	var out bytes.Buffer
	if err := Run(strings.NewReader(""), &out); err != nil || out.Len() != 0 {
		t.Errorf("at the end of input: %v, %q", err, out.String())
	}
	if err := Run(strings.NewReader("{\"type\":\"shutdown\"}\n"), &out); err != nil || out.Len() != 0 {
		t.Errorf("on shutdown: %v, %q", err, out.String())
	}
}
