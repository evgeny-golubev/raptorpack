package pane

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	settingsEvery = time.Second // between two looks at the file
	widthStep     = 5
)

// Click IDs. The first four and pluginPrefix with a name are also what can be
// selected.
const (
	autoShowID     = "auto_show"
	widthID        = "width"
	pondAutoShowID = "pond_auto_show"
	dashboardID    = "dashboard"
	narrowerID     = "narrower"
	widerID        = "wider"
	moveUpPrefix   = "up:"
	moveDownPrefix = "down:"
)

// Plugin is one that the settings can turn on and off.
type Plugin struct {
	Name  string
	Title string
	Error string // why it can't be loaded, or empty
}

// Settings draws the settings screen until the user closes it. path is the
// settings file, and plugins lists those that are on, in the order of their tabs,
// and then the others.
func Settings(ctx context.Context, o Options, path string, plugins func() ([]Plugin, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return run(ctx, o, &settingsScreen{path: path, plugins: plugins, close: cancel}, wire.EventStatus)
}

type settingsScreen struct {
	path    string
	plugins func() ([]Plugin, error)
	close   func()

	current config.Config
	list    []Plugin
	err     error // why they can't be read now, and so not changed

	selected string
	at       int    // where it is, for when it goes
	failed   string // why the last change wasn't made
}

func (s *settingsScreen) read() {
	current, err := config.Load(s.path)
	var list []Plugin
	if err == nil {
		list, err = s.plugins()
	}
	if s.err = err; err != nil {
		return
	}
	s.current, s.list = current, list
	ids := []string{autoShowID, widthID}
	for _, plugin := range list {
		ids = append(ids, pluginPrefix+plugin.Name)
	}
	if s.pondOn() {
		ids = append(ids, pondAutoShowID)
	}
	ids = append(ids, dashboardID)
	if at := slices.Index(ids, s.selected); at >= 0 {
		s.at = at
	}
	s.at = min(s.at, len(ids)-1)
	s.selected = ids[s.at]
}

// pondOn is whether the pond's settings are shown.
func (s *settingsScreen) pondOn() bool { return slices.Contains(s.current.Plugins, "pond") }

// ready reads again before a change, as another program may have changed the file.
// It is false when that can't be read, or no longer has what is selected.
func (s *settingsScreen) ready() bool {
	s.failed = ""
	wanted := s.selected
	s.read()
	return s.err == nil && s.selected == wanted
}

func (s *settingsScreen) key(p *pane, msg tea.KeyPressMsg) {
	key := msg.String()
	if key == "esc" || key == "," {
		s.close()
		return
	}
	if !s.ready() {
		p.scrollKey(key)
		return
	}
	p.away = false
	switch key {
	case "j", "down":
		s.move(1)
	case "k", "up":
		s.move(-1)
	case "space", "enter":
		s.toggle()
	case "left":
		s.widen(-widthStep)
	case "right":
		s.widen(widthStep)
	case "J", "shift+down":
		s.reorder(1)
	case "K", "shift+up":
		s.reorder(-1)
	default:
		p.scrollKey(key)
	}
}

func (s *settingsScreen) click(_ *pane, id string) {
	up, isUp := strings.CutPrefix(id, moveUpPrefix)
	down, isDown := strings.CutPrefix(id, moveDownPrefix)
	switch {
	case isUp:
		s.selected = pluginPrefix + up
	case isDown:
		s.selected = pluginPrefix + down
	case id == narrowerID || id == widerID:
		s.selected = widthID
	default:
		s.selected = id
	}
	if !s.ready() {
		return
	}
	switch {
	case isUp:
		s.reorder(-1)
	case isDown:
		s.reorder(1)
	case id == narrowerID:
		s.widen(-widthStep)
	case id == widerID:
		s.widen(widthStep)
	default:
		s.toggle()
	}
}

func (s *settingsScreen) move(step int) {
	// read finds the selected one by its place, and not beyond the last one.
	s.selected, s.at = "", max(0, s.at+step)
}

// plugin is the selected one, or nil.
func (s *settingsScreen) plugin() *Plugin {
	for i := range s.list {
		if pluginPrefix+s.list[i].Name == s.selected {
			return &s.list[i]
		}
	}
	return nil
}

func (s *settingsScreen) toggle() {
	switch s.selected {
	case autoShowID:
		s.saved(config.Set(s.path, "sidecar.auto_show", !s.current.Sidecar.AutoShow))
		return
	case pondAutoShowID:
		s.saved(config.Set(s.path, "pond.auto_show", !s.current.Pond.AutoShow))
		return
	case dashboardID:
		open := config.Tab
		if s.current.Dashboard.Open == config.Tab {
			open = config.Float
		}
		s.saved(config.Set(s.path, "dashboard.open", string(open)))
		return
	}
	plugin := s.plugin()
	if plugin == nil {
		return
	}
	on := !slices.Contains(s.current.Plugins, plugin.Name)
	if on && plugin.Error != "" {
		s.failed = plugin.Name + " can't be turned on until its problem is solved."
		return
	}
	_, err := config.SetPlugin(s.path, plugin.Name, on)
	s.saved(err)
}

// reorder moves the selected plugin's tab. One that is off has no place.
func (s *settingsScreen) reorder(step int) {
	if plugin := s.plugin(); plugin != nil {
		s.saved(config.MovePlugin(s.path, plugin.Name, step))
	}
}

func (s *settingsScreen) widen(step int) {
	if s.selected == widthID {
		width := int(s.current.Sidecar.Width) + step
		s.saved(config.Set(s.path, "sidecar.width", max(config.MinWidth, min(width, config.MaxWidth))))
	}
}

func (s *settingsScreen) saved(err error) {
	if err != nil {
		s.failed = "Not saved: " + err.Error()
	}
}

func (s *settingsScreen) layout(_ *pane, cols, _ int, _ time.Time) layout {
	s.read()
	dim := ui.Style{Dim: true}
	if s.err != nil {
		rows := append(ui.Wrap(s.err.Error(), cols, ui.Style{Colour: ui.Red}), nil)
		rows = append(rows, ui.Wrap("Nothing can be changed here until that is right. This screen looks again every second.", cols, dim)...)
		return layout{rows: rows, bottom: ui.Wrap("Esc closes", cols, dim)}
	}

	var l layout
	box := func(title string, right ui.Row, body func(cols int, add func(id string, item ...ui.Row))) {
		top := len(l.rows) + 1
		l.rows = append(l.rows, ui.Box{Title: title, Right: right, Ink: ui.Ink{Colour: ui.Grey}}.Rows(cols, func(cols int) []ui.Row {
			var rows []ui.Row
			body(cols, func(id string, item ...ui.Row) {
				if id == s.selected {
					l.selected = &[2]int{top + len(rows), top + len(rows) + len(item) - 1}
				}
				rows = append(rows, item...)
			})
			return rows
		})...)
	}
	box("Sidecar", nil, func(cols int, add func(string, ...ui.Row)) {
		add(autoShowID, s.row(autoShowID, cols, ui.Row{
			onOff(s.current.Sidecar.AutoShow), ui.Text("Auto-show", ui.Style{}),
			ui.Text("  opens in every tab with a coding agent", dim),
		}, nil))
		width := append(button("←", narrowerID), ui.Text(fmt.Sprintf(" %d%%", s.current.Sidecar.Width), ui.Style{}))
		add(widthID, s.row(widthID, cols, ui.Row{
			ui.Text("  Width", ui.Style{}), ui.Text("  of the tab", dim),
		}, append(width, button("→", widerID)...)))
	})
	l.rows = append(l.rows, nil)
	box("Plugins", ui.Row{ui.Text("in the order of their tabs", dim)}, func(cols int, add func(string, ...ui.Row)) {
		for _, plugin := range s.list {
			add(pluginPrefix+plugin.Name, s.pluginRows(plugin, cols)...)
		}
	})
	l.rows = append(l.rows, nil)
	if s.pondOn() {
		box("Crabs", nil, func(cols int, add func(string, ...ui.Row)) {
			add(pondAutoShowID, s.row(pondAutoShowID, cols, ui.Row{
				onOff(s.current.Pond.AutoShow), ui.Text("Auto-show", ui.Style{}),
				ui.Text("  opens in every tab with an agent", dim),
			}, nil))
		})
		l.rows = append(l.rows, nil)
	}
	box("Dashboard", nil, func(cols int, add func(string, ...ui.Row)) {
		add(dashboardID, s.row(dashboardID, cols, ui.Row{
			ui.Text("  Opens in", ui.Style{}), ui.Text("  without --tab or --float", dim),
		}, button("a "+string(s.current.Dashboard.Open), dashboardID)))
	})

	if s.failed != "" {
		l.bottom = ui.Wrap(s.failed, cols, ui.Style{Colour: ui.Red})
	}
	l.bottom = append(l.bottom, ui.Wrap("Space change · ←/→ width · J/K move a plugin · Esc close", cols, dim)...)
	return l
}

func (s *settingsScreen) pluginRows(plugin Plugin, cols int) []ui.Row {
	at := slices.Index(s.current.Plugins, plugin.Name)
	up, down := ui.Row{ui.Text("  ", ui.Style{})}, ui.Row{ui.Text("  ", ui.Style{})}
	if at > 0 {
		up = button("↑", moveUpPrefix+plugin.Name)
	}
	if at >= 0 && at < len(s.current.Plugins)-1 {
		down = button("↓", moveDownPrefix+plugin.Name)
	}
	left := ui.Row{onOff(at >= 0), ui.Text(cmp.Or(plugin.Title, plugin.Name), ui.Style{})}
	rows := []ui.Row{s.row(pluginPrefix+plugin.Name, cols, left, append(up, down...))}
	if plugin.Error != "" {
		for _, line := range ui.Wrap(plugin.Error, max(1, cols-4), ui.Style{Colour: ui.Red}) {
			rows = append(rows, append(ui.Row{ui.Text("    ", ui.Style{})}, line...))
		}
	}
	return rows
}

// row has right at its end. A click anywhere else in it is one on id.
func (s *settingsScreen) row(id string, cols int, left, right ui.Row) ui.Row {
	cursor := ui.Text("  ", ui.Style{})
	if id == s.selected {
		cursor = ui.Text("› ", ui.Style{Colour: ui.Aqua})
	}
	row := append(ui.Row{cursor}, left...).WithID(id)
	return append(row.Pad(cols-right.Width()), right...)
}

func onOff(on bool) ui.Span {
	if on {
		return ui.Text("✓ ", ui.Style{Colour: ui.Green})
	}
	return ui.Text("○ ", ui.Style{Dim: true})
}

func button(text, id string) ui.Row {
	return ui.Row{ui.Text(" "+text, ui.Style{Colour: ui.Aqua})}.WithID(id)
}

func (s *settingsScreen) wait(*pane, time.Time) time.Duration { return settingsEvery }
func (s *settingsScreen) connected(*pane)                     {}
func (s *settingsScreen) event(*pane, wire.Event)             {}
func (s *settingsScreen) paste(*pane, string)                 {}
