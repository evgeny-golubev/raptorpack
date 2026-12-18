package tasks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"sync"
	"syscall"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

// source is what makes the Tasks and the Reminders plugin differ.
type source struct {
	reminders bool
	provider  Provider
	stateFile string // in data_dir
}

func (s source) name() string {
	if s.reminders {
		return "Reminders"
	}
	return "Google Tasks"
}

// tabTitle is the plugin's title in plugin.BuiltIn.
func (s source) tabTitle() string {
	if s.reminders {
		return "Reminders"
	}
	return "Tasks"
}

const tasksUsage = "usage: raptorpack plugin-run tasks [login | import-client <file>]"

// RunTasks is the Tasks plugin's program, for Google Tasks. With arguments it
// signs in, or stores an OAuth client's file in the Keychain.
func RunTasks(args []string, in io.Reader, out io.Writer) error {
	src := source{provider: google{}, stateFile: googleStateFile}
	if len(args) == 0 {
		return serve(src, in, out)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch {
	case len(args) == 1 && args[0] == "login":
		if err := src.provider.Login(ctx); err != nil {
			return err
		}
		_, err := fmt.Fprintln(out, "Signed in to Google Tasks.")
		return err
	case len(args) == 2 && args[0] == "import-client":
		if err := importClient(ctx, args[1]); err != nil {
			return err
		}
		_, err := fmt.Fprintf(out, "Stored the client in the Keychain. Delete %s now, and sign in with `raptorpack plugin-run tasks login`.\n", args[1])
		return err
	}
	return errors.New(tasksUsage)
}

// RunReminders is the Reminders plugin's program.
func RunReminders(args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 {
		return errors.New("reminders takes no arguments")
	}
	return serve(source{reminders: true, provider: reminders{}, stateFile: remindersStateFile}, in, out)
}

// serve speaks the protocol until in ends or says shutdown.
func serve(src source, in io.Reader, out io.Writer) (err error) {
	defer recovered(&err)
	ctx, end := context.WithCancel(context.Background())
	p := &program{src: src, out: out, ctx: ctx, results: make(chan plugin.Result)}
	defer p.close()
	defer end()

	messages := make(chan message)
	go read(ctx, in, messages)
	for p.err == nil {
		select {
		case m := <-messages:
			if errors.Is(m.err, io.EOF) || m.Message == (plugin.Shutdown{}) {
				return nil
			}
			if m.err != nil {
				return m.err
			}
			p.take(m.Message)
		case r := <-p.results:
			p.send(r)
		case <-p.changed():
		}
		p.show()
	}
	return p.err
}

// recovered makes a panic an error, as the app shows the last line of standard
// error. The trace before it is for the log.
func recovered(err *error) {
	if p := recover(); p != nil {
		debug.PrintStack()
		*err = fmt.Errorf("it broke: %v", p)
	}
}

type message struct {
	plugin.Message
	err error
}

func read(ctx context.Context, in io.Reader, to chan<- message) {
	for r := plugin.NewReader(in); ; {
		m, err := r.Read()
		if errors.Is(err, plugin.ErrBadLine) {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case to <- message{m, err}:
		}
		if err != nil {
			return
		}
	}
}

// program is the plugin's state, which belongs to the goroutine of serve. The
// syncer and the tab come with init, which has data_dir.
type program struct {
	src     source
	out     io.Writer
	err     error // ends the plugin
	ctx     context.Context
	results chan plugin.Result
	calls   sync.WaitGroup

	sync    *syncer
	tab     *tab
	actions actions
	visible bool

	lastRender *plugin.Render
	lastBadge  string
}

func (p *program) send(m plugin.Message) {
	if p.err == nil {
		p.err = plugin.Send(p.out, m)
	}
	if r, ok := m.(plugin.Render); ok {
		p.lastRender = &r
	}
}

func (p *program) sendAll(msgs []plugin.Message) {
	for _, m := range msgs {
		p.send(m)
	}
}

// changed is nil, which never gives a value, before init.
func (p *program) changed() <-chan struct{} {
	if p.sync == nil {
		return nil
	}
	return p.sync.Changed()
}

// close waits for the actions, which end with ctx, and then the syncer.
func (p *program) close() {
	p.calls.Wait()
	if p.sync != nil {
		p.sync.Close()
	}
}

func (p *program) take(m plugin.Message) {
	if init, ok := m.(plugin.Init); ok && p.tab == nil {
		statePath := filepath.Join(init.DataDir, p.src.stateFile)
		p.sync = newSyncer(p.src.provider, statePath)
		p.tab = newTab(p.sync, p.src.reminders)
		p.tab.review = &dailyReview{}
		p.tab.cols = init.Cols
		p.actions = actions{src: p.src, statePath: statePath}
		return
	}
	if p.tab == nil {
		return
	}
	switch m := m.(type) {
	case plugin.Context:
		p.tab.lastPromptAt = m.LastPromptAt
		p.tab.notePrompt()
	case plugin.Resize:
		p.tab.cols = m.Cols
	case plugin.Visible:
		p.visible = m.Visible
		p.sync.SetVisible(m.Visible)
	case plugin.Key:
		p.sendAll(p.tab.key(m.Key))
	case plugin.Click:
		p.sendAll(p.tab.click(m.ID))
	case plugin.Input:
		p.sendAll(p.tab.answer(m))
	case plugin.Call:
		// A provider can take longer than the app waits for a message to be read.
		p.calls.Go(func() {
			r := p.actions.call(p.ctx, m)
			select {
			case p.results <- r:
			case <-p.ctx.Done():
			}
		})
	}
}

// show sends the rows while the tab is shown, and the badge, each when it
// changed.
func (p *program) show() {
	if p.tab == nil {
		return
	}
	if p.visible && p.tab.cols > 0 {
		if r := p.tab.render(); p.lastRender == nil || !reflect.DeepEqual(r, *p.lastRender) {
			p.send(r)
		}
	}
	badge := ""
	// No badge while the tab asks to sign in or to be set up.
	if m, s := p.tab.current(); m != nil && !signInProblem(s.problem) {
		badge = m.badge(s.reviewDue, len(s.saved.Proposals) > 0)
	}
	if badge != p.lastBadge {
		p.lastBadge = badge
		p.send(plugin.Badge{Text: badge})
	}
}
