// Package pond is the built-in plugin that shows a tab's agents, subagents,
// background jobs and programs as pixel crabs.
package pond

import (
	"cmp"
	"context"
	"errors"
	"io"
	"reflect"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
)

const (
	frameEvery = 250 * time.Millisecond
	stillEvery = time.Second // for the time texts, as in 1.x
	jobsEvery  = 3 * time.Second
)

// Run is the plugin's program. It returns when in ends or says shutdown.
func Run(in io.Reader, out io.Writer) error {
	return serve(in, out, newJobs())
}

func serve(in io.Reader, out io.Writer, j *jobs) (err error) {
	defer plugin.Recovered(&err)
	ctx, end := context.WithCancel(context.Background())
	defer end()
	p := &pond{ctx: ctx, out: out, jobs: j}
	defer p.setVisible(false)

	messages := plugin.Messages(ctx, in)
	for p.err == nil {
		select {
		case m := <-messages:
			if errors.Is(m.Err, io.EOF) || m.Message == (plugin.Shutdown{}) {
				return nil
			}
			if m.Err != nil {
				return m.Err
			}
			p.take(m.Message)
		case <-ticks(p.frames):
			p.frame++
		case <-ticks(p.polls):
			p.poll()
		}
		p.show()
	}
	return p.err
}

// pond is the plugin's state, which belongs to the goroutine of serve. The
// tickers run only while the pond is visible.
type pond struct {
	ctx  context.Context
	out  io.Writer
	err  error // ends the plugin
	jobs *jobs

	cols, rows int
	visible    bool
	tab        plugin.Tab
	found      map[string][]job // the jobs by agent pane, from the last poll

	frames, polls *time.Ticker
	every         time.Duration // of frames
	frame         int
	mainBlock     string
	sent          *plugin.Render
}

func ticks(t *time.Ticker) <-chan time.Time {
	if t == nil {
		return nil
	}
	return t.C
}

func (p *pond) send(m plugin.Message) { p.err = cmp.Or(p.err, plugin.Send(p.out, m)) }

func (p *pond) take(m plugin.Message) {
	switch m := m.(type) {
	case plugin.Init:
		p.cols, p.rows = m.Cols, m.Rows
	case plugin.Resize:
		p.cols, p.rows = m.Cols, m.Rows
	case plugin.Visible:
		p.setVisible(m.Visible)
	case plugin.Tab:
		if reflect.DeepEqual(m, p.tab) {
			return
		}
		p.tab = m
		// While hidden, the next show polls.
		if p.visible {
			p.poll()
			p.polls.Reset(jobsEvery)
		}
	case plugin.Click:
		if m.ID != "" { // only a crab with a pane has one, and it's the pane's block
			p.send(plugin.Focus{Block: m.ID})
		}
	case plugin.Key:
		p.send(plugin.Unused(m))
	}
}

// setVisible starts the frames and the job polls with a poll, or stops them, so
// a hidden pond runs nothing.
func (p *pond) setVisible(visible bool) {
	if visible == p.visible {
		return
	}
	p.visible = visible
	if visible {
		p.frames, p.polls, p.every = time.NewTicker(frameEvery), time.NewTicker(jobsEvery), frameEvery
		p.poll()
		return
	}
	p.frames.Stop()
	p.polls.Stop()
	p.frames, p.polls = nil, nil
}

// poll reads the agents' background jobs. When ps fails, the last ones stay.
func (p *pond) poll() {
	if found, err := p.jobs.of(p.ctx, p.tab.Agents, time.Now().Unix()); err == nil {
		p.found = found
	}
}

// show draws the pond while it's visible, and sends the rows when they
// changed: a still frame sends nothing. Frames come less often while nothing
// moves.
func (p *pond) show() {
	if !p.visible || p.cols <= 0 || p.rows <= 0 {
		return
	}
	rows, mainBlock, moving := scene(p.cols, p.rows, p.tab, p.found, p.frame, time.Now().Unix(), p.mainBlock)
	p.mainBlock = mainBlock
	every := stillEvery
	if moving {
		every = frameEvery
	}
	if every != p.every {
		p.every = every
		p.frames.Reset(every)
	}
	r := plugin.Render{Rows: rows}
	if p.sent != nil && reflect.DeepEqual(r, *p.sent) {
		return
	}
	p.sent = &r
	p.send(r)
}
