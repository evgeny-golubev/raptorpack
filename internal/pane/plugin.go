package pane

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// Strip draws the strip of a pane plugin, whose rows fill all of the pane.
func Strip(ctx context.Context, o Options, name string) error {
	// The strip's rows come without a subscription, and the follower needs one.
	return run(ctx, o, &pluginStrip{name: name}, wire.EventStatus)
}

type pluginStrip struct {
	name string
	last wire.StripRows
	rows []ui.Row // of last.Render

	// What this connection was told.
	attached bool
	told     plugin.Resize
}

// layout has the plugin's rows, or its error, from the top and only as many as
// fit, so that nothing scrolls.
func (s *pluginStrip) layout(p *pane, cols, height int, _ time.Time) layout {
	// All of the height, also while a notice covers the bottom: with fewer rows
	// the daemon would make the strip taller.
	s.tell(p, plugin.Resize{Cols: cols, Rows: p.height})
	rows := s.rows
	if s.last.Error != "" {
		rows = (&pluginTab{PluginTab: wire.PluginTab{Error: s.last.Error, Stopped: s.last.Stopped}}).problem(cols)
	}
	return layout{rows: rows[:min(len(rows), height)]}
}

// tell attaches the pane on a new connection, and then gives the daemon its size
// after each change.
func (s *pluginStrip) tell(p *pane, size plugin.Resize) {
	switch {
	case p.client == nil || s.attached && size == s.told:
		return
	case s.attached:
		p.call(wire.MethodStripResize, size, nil)
	default:
		p.call(wire.MethodStripAttach, wire.StripAttach{Plugin: s.name, Cols: size.Cols, Rows: size.Rows}, nil)
	}
	s.attached, s.told = true, size
}

func (s *pluginStrip) wait(*pane, time.Time) time.Duration { return maxWait }

// connected keeps the last rows until the daemon sends new ones.
func (s *pluginStrip) connected(*pane) { s.attached = false }

func (s *pluginStrip) event(p *pane, e wire.Event) {
	if e.Name != wire.EventStripRows {
		return
	}
	var rows wire.StripRows
	var render plugin.Render
	if !p.decode(e.Data, &rows) || len(rows.Render) > 0 && !p.decode(rows.Render, &render) {
		return
	}
	s.last, s.rows = rows, nil
	theme := ui.ThemeOf("")
	for _, row := range render.Rows {
		s.rows = append(s.rows, row.UI(theme))
	}
}

func (s *pluginStrip) key(p *pane, msg tea.KeyPressMsg) {
	p.call(wire.MethodStripKey, plugin.Key{Key: msg.String()}, nil)
}

func (s *pluginStrip) paste(*pane, string) {}

func (s *pluginStrip) click(p *pane, id string) {
	p.call(wire.MethodStripClick, plugin.Click{ID: id}, nil)
}
