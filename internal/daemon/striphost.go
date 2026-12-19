package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	minStripRows = 3    // that a strip shows
	maxStripSize = 1000 // columns or rows that a plugin is told of
)

// stripHosts runs the plugin of each open strip, and joins it with the strip's
// pane while that is connected. Nothing in here waits while it holds mu, since
// the plugins' processes wait for it.
type stripHosts struct {
	model   *model
	from    *sources
	ui      *uiState
	paths   paths.Paths
	find    func(name string) (plugin.Plugin, error)
	log     *slog.Logger
	running *sync.WaitGroup // the plugins' processes, which the daemon waits for
	woken   chan struct{}   // the strips', for a pane that attached and a share that is due
	daemon  context.Context // ends the plugins. Nil starts none, as for strips without the daemon's methods

	mu    sync.Mutex
	hosts map[string]*stripHost // by the strip's pane
	panes map[string]*stripPane // the connected ones, by their block ID
}

// stripHost is the plugin of one strip. All but its first fields belong to
// stripHosts.mu.
type stripHost struct {
	block, name string
	host        *plugin.Host // nil when the plugin can't be loaded
	info        *tabInfo
	needsTab    bool            // its plugin has the need "tab"
	ctx         context.Context // ends with the plugin
	end         context.CancelFunc
	woken       chan struct{} // the tab or its agents' sessions changed
	log         *slog.Logger

	rows     wire.StripRows
	size     plugin.Resize // the last one for the plugin
	share    float64       // what the strip leaves to the panes above it
	shareDue bool          // share changed since the strips last set it
	focusTo  *string       // the pane that the plugin asked to focus last, while a focus is under way
}

// stripPane is a connection of a strip's pane.
type stripPane struct {
	client *client
	name   string // the plugin it attached as
	size   plugin.Resize
	woken  chan struct{} // its rows changed
}

func newStripHosts(m *model, from *sources, ui *uiState, p paths.Paths, find func(string) (plugin.Plugin, error), running *sync.WaitGroup, woken chan struct{}) *stripHosts {
	return &stripHosts{
		model: m, from: from, ui: ui, paths: p, find: find, log: m.log, running: running, woken: woken,
		hosts: map[string]*stripHost{}, panes: map[string]*stripPane{},
	}
}

// handle adds the methods of the strips' panes.
func (s *stripHosts) handle(to *server) {
	to.handleInOrder(wire.MethodStripAttach, func(ctx context.Context, c *client, params json.RawMessage) (any, *wire.Error) {
		var a wire.StripAttach
		if json.Unmarshal(params, &a) != nil || a.Plugin == "" || c.hello.Block == "" {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "only a Rex pane can attach, with its plugin"}
		}
		recorded, known := s.ui.panes(s.model.status().Rex.InstanceID)[c.hello.Block]
		if known && recorded.Plugin != a.Plugin || !s.attach(ctx, c, a.Plugin, plugin.Resize{Cols: a.Cols, Rows: a.Rows}) {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: "this pane's strip is another plugin's"}
		}
		return nil, nil
	})
	handleStrip[plugin.Key](to, s, wire.MethodStripKey)
	handleStrip[plugin.Click](to, s, wire.MethodStripClick)
	handleStrip[plugin.Resize](to, s, wire.MethodStripResize)
}

func handleStrip[M plugin.Message](to *server, s *stripHosts, method string) {
	to.handleInOrder(method, func(_ context.Context, c *client, params json.RawMessage) (any, *wire.Error) {
		var m M
		if json.Unmarshal(params, &m) != nil || !s.toPlugin(c, m) {
			return nil, &wire.Error{Code: wire.CodeBadParams, Message: method + " needs its params, after " + wire.MethodStripAttach}
		}
		return nil, nil
	})
}

// attach sends the pane its rows until ctx ends or the pane attaches again. It
// tells false when the strip in the pane runs another plugin. One that runs none
// yet may be a strip whose opening got no answer.
func (s *stripHosts) attach(ctx context.Context, c *client, name string, size plugin.Resize) bool {
	block := c.hello.Block
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.hosts[block]; h != nil && h.name != name {
		return false
	}
	size = sane(size)
	p := s.panes[block]
	again := p != nil && p.client == c
	if !again {
		if p != nil {
			wake(p.woken) // its sender ends, as the pane isn't its own anymore
		}
		p = &stripPane{client: c, woken: make(chan struct{}, 1)}
		s.panes[block] = p
		c.calls.Go(func() { s.sendRows(ctx, block, p) })
	}
	p.name, p.size = name, size
	if h := s.hosts[block]; h != nil {
		s.resized(h, size)
	}
	wake(p.woken)
	wake(s.woken) // so that the strips find a pane whose opening got no answer
	return true
}

// sane keeps a pane's size within what a plugin can draw.
func sane(size plugin.Resize) plugin.Resize {
	return plugin.Resize{Cols: min(max(size.Cols, 0), maxStripSize), Rows: min(max(size.Rows, 0), maxStripSize)}
}

// toPlugin tells false when c isn't the attached connection of its pane.
func (s *stripHosts) toPlugin(c *client, m plugin.Message) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.panes[c.hello.Block]
	if p == nil || p.client != c {
		return false
	}
	h := s.hosts[c.hello.Block]
	if size, ok := m.(plugin.Resize); ok {
		size = sane(size)
		p.size = size
		if h != nil {
			s.resized(h, size)
		}
		return true
	}
	if h != nil && h.host != nil {
		h.host.Send(m) // a key that no process can take has no other use
	}
	return true
}

// resized gives the plugin the pane's size, and the strip a larger share when
// it has fewer than minStripRows rows. That share is reckoned from stripAbove,
// so a strip that the user dragged smaller doesn't grow with each report.
func (s *stripHosts) resized(h *stripHost, size plugin.Resize) {
	if h.host != nil && size != h.size {
		h.size = size
		h.host.Send(size)
	}
	if size.Rows <= 0 || size.Rows >= minStripRows {
		return
	}
	if share := 1 - (1-stripAbove)*minStripRows/float64(size.Rows); share < h.share {
		h.share, h.shareDue = share, true
		wake(s.woken)
	}
}

// sendRows sends the pane its rows after each change, at most every
// pluginEvents.
func (s *stripHosts) sendRows(ctx context.Context, block string, p *stripPane) {
	defer s.detach(block, p)
	var sent []byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.woken:
		}
		rows, attached := s.rowsOf(block, p)
		if !attached {
			return
		}
		if data, _ := json.Marshal(rows); !bytes.Equal(data, sent) { // text and bytes can't fail
			sent = data
			p.client.sendEvent(wire.EventStripRows, data)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pluginEvents):
		}
	}
}

func (s *stripHosts) rowsOf(block string, p *stripPane) (wire.StripRows, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.panes[block] != p {
		return wire.StripRows{}, false
	}
	if h := s.hosts[block]; h != nil {
		return h.rows, true
	}
	return wire.StripRows{}, true
}

func (s *stripHosts) detach(block string, p *stripPane) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.panes[block] == p {
		delete(s.panes, block)
	}
}

// attachedAs tells whether the pane is connected as a strip of the plugin.
func (s *stripHosts) attachedAs(block, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.panes[block]
	return p != nil && p.name == name
}

func (s *stripHosts) has(block string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hosts[block] != nil
}

// sync runs the plugins of these strips, by their panes, and ends the others.
func (s *stripHosts) sync(want map[string]string) {
	s.mu.Lock()
	var gone []string
	for block, h := range s.hosts {
		if want[block] != h.name {
			gone = append(gone, block)
		}
	}
	s.mu.Unlock()
	for _, block := range gone {
		s.stop(block)
	}
	for block, name := range want {
		s.start(block, name)
	}
}

// start runs the plugin of the strip in the pane, unless it runs already.
func (s *stripHosts) start(block, name string) {
	if s.daemon == nil || s.has(block) {
		return
	}
	found, err := s.find(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hosts[block] != nil {
		return
	}
	ctx, end := context.WithCancel(s.daemon)
	h := &stripHost{
		block: block, name: name, ctx: ctx, end: end, woken: make(chan struct{}, 1), log: s.log.With("pane", block), share: stripAbove,
	}
	s.hosts[block] = h
	s.wakePane(block)
	if err != nil {
		h.rows.Error = ui.Clean(err.Error())
		return
	}
	h.info, h.needsTab = newTabInfo(s.model, s.from, s.ui, h.woken), slices.Contains(found.Needs, "tab")
	h.host = plugin.NewHost(found, s.paths.PluginData(name), h.log,
		func(m plugin.Message) { s.received(h, m) },
		func(text string, final bool) { s.crashed(h, text, final) })
	if p := s.panes[block]; p != nil {
		s.resized(h, p.size)
	}
	s.running.Go(func() { h.host.Run(ctx) })
	s.running.Go(func() { s.follow(ctx, h) })
}

// stop ends the plugin of the strip in the pane.
func (s *stripHosts) stop(block string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.hosts[block]; h != nil {
		h.end()
		delete(s.hosts, block)
		s.wakePane(block)
	}
}

func (s *stripHosts) wakePane(block string) {
	if p := s.panes[block]; p != nil {
		wake(p.woken)
	}
}

// follow gives the plugin its tab while that is shown, until ctx ends.
func (s *stripHosts) follow(ctx context.Context, h *stripHost) {
	defer s.model.watchPanes(h.woken, func() bool { return true })()
	var sent *plugin.Tab
	visible := false
	for ctx.Err() == nil {
		var next <-chan time.Time
		shown := s.model.tab(h.block).active
		if shown && h.needsTab { // the sessions of a hidden tab aren't read
			data, due := h.info.of(ctx, h.block)
			if sent == nil || !reflect.DeepEqual(data, *sent) {
				sent = &data
				h.host.Send(data)
			}
			if !due.IsZero() {
				next = time.After(time.Until(due))
			}
		}
		if shown != visible {
			visible = shown
			h.host.Send(plugin.Visible{Visible: visible})
		}
		select {
		case <-ctx.Done():
		case <-h.woken:
		case <-next:
		}
	}
}

func (s *stripHosts) received(h *stripHost, m plugin.Message) {
	switch m := m.(type) {
	case plugin.Render:
		data, _ := json.Marshal(m) // text and numbers can't fail
		s.setRows(h, func(r *wire.StripRows) {
			if len(data) > snapshotLimit {
				r.Error, r.Stopped = "this plugin has too much to show", false
				return
			}
			*r = wire.StripRows{Render: data}
		})
	case plugin.Focus:
		s.mu.Lock()
		idle := h.focusTo == nil
		h.focusTo = &m.Block
		s.mu.Unlock()
		if idle {
			s.running.Go(func() { s.focus(h) })
		}
	}
}

// focus gives the focus to the pane that the plugin asked for last. One focus
// at a time, as each reads every session from Rex.
func (s *stripHosts) focus(h *stripHost) {
	for {
		s.mu.Lock()
		to := h.focusTo
		s.mu.Unlock()
		if err := h.info.focus(h.ctx, h.block, *to); err != nil && h.ctx.Err() == nil {
			h.log.Warn("pane not focused", "plugin", h.name, "to", *to, "err", err)
		}
		s.mu.Lock()
		last := h.focusTo == to || h.ctx.Err() != nil
		if last {
			h.focusTo = nil
		}
		s.mu.Unlock()
		if last {
			return
		}
	}
}

func (s *stripHosts) crashed(h *stripHost, text string, final bool) {
	s.setRows(h, func(r *wire.StripRows) { r.Error, r.Stopped = text, final })
}

func (s *stripHosts) setRows(h *stripHost, change func(*wire.StripRows)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hosts[h.block] == h {
		change(&h.rows)
		s.wakePane(h.block)
	}
}

// share is what the strip in the pane leaves to the panes above it.
func (s *stripHosts) share(block string) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.hosts[block]; h != nil {
		return h.share
	}
	return stripAbove
}

// takeShareDue tells whether the strip's share changed since it was last asked.
func (s *stripHosts) takeShareDue(block string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[block]
	if h == nil || !h.shareDue {
		return false
	}
	h.shareDue = false
	return true
}
