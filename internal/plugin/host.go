package plugin

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

const (
	maxRestarts = 3
	maxWaiting  = 256 // keys, clicks, inputs and calls for a slow plugin
	maxText     = 500 // bytes of a plugin's text in the log or in Crashed
	maxLogged   = 100 // of its texts in the log, each minute

	// A held key that renders the largest tab 30 times a second stays below it.
	maxFlood    = 400_000_000 // bytes in floodTime
	floodTime   = 10 * time.Second
	messageCost = 100_000 // bytes that each message counts for on top, as short ones take time too
)

// Grace is how long a plugin has to end by itself after shutdown, before TERM.
const Grace = 2 * time.Second

// MayBeDone ends the error of a call that didn't get its answer.
const MayBeDone = "The action may have been done all the same"

var (
	errUnread = errors.New("it doesn't read its messages")
	errFlood  = errors.New("it writes too much")
	errEnded  = errors.New("the plugin has ended")

	// ErrNotTaken is when Send would return false.
	ErrNotTaken = errors.New("the plugin doesn't run, or has too many messages to read")
)

// Host runs one process of a plugin and starts it again after a crash. Make it
// with NewHost, call Run once, and Send from any goroutine.
type Host struct {
	plugin   Plugin
	dataDir  string
	log      *slog.Logger
	received func(Message)
	crashed  func(text string, final bool)

	grace    time.Duration // to end by itself, then half of it after TERM
	unread   time.Duration // for the plugin to take one message
	delay    time.Duration // before the first restart, doubled for each one after it
	maxFlood int           // bytes in floodTime
	tabEvery time.Duration // at least between two Tabs

	logged rate
	woken  chan struct{} // there is a message to write
	shown  chan struct{} // the tab is shown again

	mu      sync.Mutex
	open    bool // messages are taken: it runs or is about to
	waiting []Message
	crashes int // since the tab was last shown
	context Context
	size    Resize
	visible Visible
	calls   map[string]chan Result // by the ID of the Call
	called  int                    // calls so far, for their IDs

	needsTab bool
	tab      Tab
	hasTab   bool        // tab was sent to the host
	tabDue   bool        // the plugin hasn't got tab yet
	tabSent  time.Time   // when the last Tab was queued
	tabTimer *time.Timer // queues tab when tabEvery is over
}

// NewHost doesn't start anything yet. What is sent before Run is there when the
// plugin starts.
//
// received gets every message for the app: Render, Unused, Badge, Open,
// AskInput, Notify and Focus. crashed gets one line about why the plugin ended,
// and final when it isn't started again until its tab is shown. Both are called
// by Run, so they must not wait for it, and the plugin waits for received.
func NewHost(p Plugin, dataDir string, log *slog.Logger, received func(Message), crashed func(text string, final bool)) *Host {
	return &Host{
		plugin: p, dataDir: dataDir, log: log.With("plugin", p.Name), received: received, crashed: crashed,
		grace: Grace, unread: 10 * time.Second, delay: time.Second, maxFlood: maxFlood, tabEvery: 250 * time.Millisecond,
		logged: rate{per: time.Minute}, woken: make(chan struct{}, 1), shown: make(chan struct{}, 1),
		open: true, calls: map[string]chan Result{}, needsTab: slices.Contains(p.Needs, "tab"),
	}
}

// Send never blocks. A Context, Resize, Visible or Tab replaces the one before it,
// and a restarted plugin gets the last ones again, so don't change a sent Context
// or Tab. A Tab goes only to a plugin with the need "tab", at most every tabEvery,
// and waits while the plugin is hidden. Every other message is lost when Send
// returns false: the plugin doesn't run, or has too many to read.
func (h *Host) Send(m Message) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sendLocked(m)
}

func (h *Host) sendLocked(m Message) bool {
	switch m := m.(type) {
	case Tab:
		return h.keepTab(m)
	case Context:
		h.context = m
	case Resize:
		h.size = m
	case Visible:
		shown, hidden := m.Visible && !h.visible.Visible, !m.Visible && h.visible.Visible
		h.visible = m
		if shown {
			h.crashes = 0
			wake(h.shown)
			h.queueTab() // before Visible, so the plugin draws the new tab at once
		}
		if hidden && slices.ContainsFunc(h.waiting, isTab) {
			h.waiting = slices.DeleteFunc(h.waiting, isTab)
			h.tabDue = true
		}
	}
	if !h.open {
		return false
	}
	if isState(m) {
		h.waiting = slices.DeleteFunc(h.waiting, func(old Message) bool { return old.kind() == m.kind() })
	} else if len(h.waiting) >= maxWaiting {
		return false
	}
	h.waiting = append(h.waiting, m)
	wake(h.woken)
	return true
}

// Call asks for an action and waits for its result, until ctx ends with its cause.
// It fails with ErrNotTaken when Send would return false, at once with ErrTooLong
// when its line would be over MaxLine, and with the reason when the process ends
// before it answers, which says that the action may have been done.
func (h *Host) Call(ctx context.Context, action string, args map[string]string) (json.RawMessage, error) {
	h.mu.Lock()
	h.called++
	id := strconv.Itoa(h.called)
	call := Call{ID: id, Action: action, Args: args}
	if _, err := Encode(call); err != nil {
		h.mu.Unlock()
		return nil, fmt.Errorf("the call can't be sent to the plugin: %w", err)
	}
	if !h.sendLocked(call) {
		h.mu.Unlock()
		return nil, ErrNotTaken
	}
	answer := make(chan Result, 1)
	h.calls[id] = answer
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.calls, id)
	}()

	select {
	case r := <-answer:
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Result, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// answer drops a result that nobody waits for, as one that came too late.
func (h *Host) answer(r Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if waiting := h.calls[r.ID]; waiting != nil {
		waiting <- r
		delete(h.calls, r.ID)
	}
}

// failCalls is for the end of a process, which answers none of them any more.
func (h *Host) failCalls(why string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, waiting := range h.calls {
		// The caller mustn't try again: an agent would add a task twice.
		waiting <- Result{ID: id, Error: why + ". " + MayBeDone}
		delete(h.calls, id)
	}
}

func (h *Host) keepTab(t Tab) bool {
	if !h.needsTab {
		return false
	}
	h.tab, h.hasTab, h.tabDue = t, true, true
	h.queueTab()
	return h.open
}

// queueTab queues the kept tab when the plugin hasn't got it and is shown, or
// later when the last one was queued less than tabEvery ago.
func (h *Host) queueTab() {
	if !h.needsTab || !h.tabDue || !h.visible.Visible || !h.open || h.tabTimer != nil {
		return
	}
	if wait := h.tabEvery - time.Since(h.tabSent); wait > 0 {
		h.tabTimer = time.AfterFunc(wait, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.tabTimer = nil
			h.queueTab()
		})
		return
	}
	h.tabDue, h.tabSent = false, time.Now()
	h.waiting = append(slices.DeleteFunc(h.waiting, isTab), h.tab)
	wake(h.woken)
}

func isState(m Message) bool {
	switch m.(type) {
	case Context, Resize, Visible, Tab:
		return true
	}
	return false
}

func isTab(m Message) bool {
	_, ok := m.(Tab)
	return ok
}

func wake(waiter chan struct{}) {
	select {
	case waiter <- struct{}{}:
	default:
	}
}

// Run runs the plugin until ctx ends, and returns when its process group is gone.
// That takes up to twice the grace, 4 seconds. From then on nothing is taken.
func (h *Host) Run(ctx context.Context) {
	defer h.close()
	for {
		why := h.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		delay, final := h.countCrash()
		h.log.Warn("plugin ended", "why", why, "final", final)
		h.crashed(why, final)
		h.failCalls(why) // after crashed, so a caller that tries again finds what crashed did
		var restart <-chan time.Time
		if !final {
			restart = time.After(delay)
		}
		select {
		case <-ctx.Done():
			return
		case <-restart:
		case <-h.shown:
		}
		h.reopen()
	}
}

func (h *Host) countCrash() (delay time.Duration, final bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open, h.waiting = false, nil
	select {
	case <-h.shown: // before this crash
	default:
	}
	h.crashes++
	return h.delay << (h.crashes - 1), h.crashes > maxRestarts
}

func (h *Host) close() {
	h.mu.Lock()
	h.open, h.waiting = false, nil
	h.mu.Unlock()
	h.failCalls(errEnded.Error())
}

func (h *Host) reopen() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open = true
}

// begin gives what a new process needs before the messages that wait already. These
// don't wait with them, where Send would replace one and so change the order. A
// hidden plugin gets its tab when it is shown.
func (h *Host) begin() []Message {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.waiting = slices.DeleteFunc(h.waiting, isState)
	first := []Message{
		Init{Protocol: protocolVersion, Theme: h.context.Agent, Cols: h.size.Cols, Rows: h.size.Rows, DataDir: h.dataDir},
		h.context, h.size,
	}
	if h.needsTab && h.hasTab {
		h.tabDue = !h.visible.Visible
		if !h.tabDue {
			first = append(first, h.tab)
			h.tabSent = time.Now()
		}
	}
	return append(first, h.visible)
}

// next waits for a message. It's Shutdown once ctx has ended.
func (h *Host) next(ctx context.Context) Message {
	for ctx.Err() == nil {
		if m := h.take(); m != nil {
			return m
		}
		select {
		case <-ctx.Done():
		case <-h.woken:
		}
	}
	return Shutdown{}
}

func (h *Host) take() Message {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.waiting) == 0 {
		return nil
	}
	m := h.waiting[0]
	h.waiting = h.waiting[1:]
	return m
}

// runOnce returns why the process ended.
func (h *Host) runOnce(ctx context.Context) string {
	p, err := h.start()
	if err != nil {
		return clip(err.Error())
	}
	ending, end := context.WithCancelCause(ctx)
	defer end(nil)

	used := &rate{per: floodTime}
	var lastError string
	var reading, writing sync.WaitGroup
	reading.Go(func() { end(h.receive(ctx, metered{p.stdout, used, h.maxFlood})) })
	reading.Go(func() {
		var err error
		if lastError, err = h.readErrors(metered{p.stderr, used, h.maxFlood}); err != nil {
			end(err)
		}
	})
	writing.Go(func() { h.write(ending, p.stdin, end) })

	select {
	case <-p.exited:
	case <-ending.Done(): // so write sends Shutdown
		if !p.endsWithin(h.grace) {
			p.signal(syscall.SIGTERM)
			p.endsWithin(h.grace / 2)
		}
	}
	p.signal(syscall.SIGKILL) // also for what the plugin started and left behind
	<-p.exited

	_ = p.stdin.Close()
	// A program that left the process group may hold the output open.
	late := time.AfterFunc(h.grace/2, p.closeOutput)
	reading.Wait()
	late.Stop()
	p.closeOutput()
	end(nil)
	writing.Wait()

	if why := context.Cause(ending); !errors.Is(why, context.Canceled) {
		return why.Error()
	}
	return cmp.Or(lastError, "ended with "+p.state)
}

type process struct {
	pid            int
	stdin          io.WriteCloser
	stdout, stderr io.ReadCloser
	exited         chan struct{}
	state          string // once exited is closed, such as "exit status 1"
}

func (h *Host) start() (*process, error) {
	if err := os.MkdirAll(h.dataDir, 0o700); err != nil {
		return nil, err
	}
	if h.plugin.Folder != "" { // another version may have been installed since
		p, err := Load(h.plugin.Folder)
		if err == nil && p.Name != h.plugin.Name {
			err = fmt.Errorf("%s has the plugin %q now, and not %q", p.Folder, p.Name, h.plugin.Name)
		}
		if err != nil {
			return nil, err
		}
		h.mu.Lock()
		h.plugin, h.needsTab = p, slices.Contains(p.Needs, "tab")
		h.mu.Unlock()
	}
	argv, err := h.plugin.Argv()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = cmp.Or(h.plugin.Folder, h.dataDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p := &process{exited: make(chan struct{})}
	if p.stdin, err = cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if p.stdout, err = cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	if p.stderr, err = cmd.StderrPipe(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p.pid = cmd.Process.Pid
	go func() {
		// cmd.Wait would close the pipes before the last error line is read.
		state, err := cmd.Process.Wait()
		if p.state = state.String(); err != nil {
			p.state = err.Error()
		}
		close(p.exited)
	}()
	return p, nil
}

func (p *process) endsWithin(limit time.Duration) bool {
	select {
	case <-p.exited:
		return true
	case <-time.After(limit):
		return false
	}
}

// signal reaches the whole process group. An error means that it's gone.
func (p *process) signal(s syscall.Signal) { _ = syscall.Kill(-p.pid, s) }

func (p *process) closeOutput() {
	_ = p.stdout.Close()
	_ = p.stderr.Close()
}

// write sends what waits, until ctx ends or the plugin has closed its
// input. It calls end when the plugin must be ended.
func (h *Host) write(ctx context.Context, stdin io.WriteCloser, end context.CancelCauseFunc) {
	defer func() { _ = stdin.Close() }() // some plugins only wait for this
	for first := h.begin(); ; {
		var m Message
		if len(first) > 0 {
			m, first = first[0], first[1:]
		} else {
			m = h.next(ctx)
		}
		stuck := time.AfterFunc(h.unread, func() { end(errUnread) })
		err := Send(stdin, m)
		stuck.Stop()
		if errors.Is(err, ErrTooLong) {
			h.note("message not sent to the plugin", m.kind()+": "+err.Error())
			continue
		}
		if _, last := m.(Shutdown); last || err != nil {
			end(nil)
			return
		}
	}
}

// receive reads until the plugin closes its output, or returns why it must be
// ended. What comes after ctx has ended is dropped.
func (h *Host) receive(ctx context.Context, stdout metered) error {
	for r := NewReader(stdout); ; {
		m, err := r.Read()
		if err != nil && !errors.Is(err, ErrBadLine) {
			return unlessClosed(err)
		}
		if err := stdout.spend(messageCost); err != nil {
			return err
		}
		if err != nil {
			h.note("broken message from the plugin", err.Error())
			continue
		}
		switch m := m.(type) {
		case Log:
			h.note("plugin's message", m.Text)
		case Result:
			h.answer(m)
		case Render, Unused, Badge, Open, AskInput, Notify, Focus:
			if ctx.Err() == nil {
				h.received(m)
			}
		}
	}
}

// readErrors logs standard error and returns its last line that isn't empty.
func (h *Host) readErrors(stderr io.Reader) (last string, err error) {
	for r := bufio.NewReader(stderr); ; {
		line, more, err := r.ReadLine()
		if err != nil {
			return last, unlessClosed(err)
		}
		if text := clip(string(line)); strings.TrimSpace(text) != "" {
			last = text
			h.note("plugin's standard error", text)
		}
		for more && err == nil {
			_, more, err = r.ReadLine()
		}
	}
}

func unlessClosed(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}

func (h *Host) note(what, text string) {
	switch logged := h.logged.add(1); {
	case logged <= maxLogged:
		h.log.Info(what, "text", clip(text))
	case logged == maxLogged+1:
		h.log.Warn("plugin logs too much, so the rest of this minute is left out")
	}
}

func clip(text string) string { return ui.Clean(text[:min(len(text), maxText)]) }

// metered is a plugin's output, which fails with errFlood over max.
type metered struct {
	io.Reader
	used *rate
	max  int
}

func (m metered) Read(b []byte) (int, error) {
	// bufio.Reader.ReadLine may have dropped the error of the last call.
	if flood := m.spend(0); flood != nil {
		return 0, flood
	}
	n, err := m.Reader.Read(b)
	if flood := m.spend(n); flood != nil {
		return 0, flood
	}
	return n, err
}

func (m metered) spend(n int) error {
	if m.used.add(n) > m.max {
		return errFlood
	}
	return nil
}

// rate adds up what is used in each span of time.
type rate struct {
	per time.Duration

	mu    sync.Mutex
	since time.Time
	used  int
}

func (r *rate) add(n int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now := time.Now(); now.Sub(r.since) > r.per {
		r.since, r.used = now, 0
	}
	r.used += n
	return r.used
}
