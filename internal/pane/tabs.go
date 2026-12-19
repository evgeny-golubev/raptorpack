package pane

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// Click IDs start with one of these on the tabs and in a plugin's rows, so that
// no plugin can make one of the pane's own.
const (
	tabPrefix    = "tab:"
	pluginPrefix = "plugin:"
)

const gearID = "settings" // the click ID of the ⚙

const maxTyped = 10_000 // bytes

// tabs are the plugins beside Session.
type tabs struct {
	plugins   []*pluginTab
	shown     string              // a plugin's name, or empty for Session
	positions map[string]position // of the tabs behind, by name

	// What this connection has said, and what it was told.
	listed bool // an event with the plugins came
	told   wire.PluginShow
}

type pluginTab struct {
	wire.PluginTab
	render   *plugin.Render // nil until the first one
	question *question      // nil without an open one

	// The render's rows in the colours of an agent, nil until they are drawn.
	rows []ui.Row
	kind agent.Kind
}

// plugin is the shown one, or nil for Session.
func (t *tabs) plugin() *pluginTab { return t.named(t.shown) }

func (t *tabs) named(name string) *pluginTab {
	for _, tab := range t.plugins {
		if tab.Name == name {
			return tab
		}
	}
	return nil
}

// connected is for a new connection, where every plugin is a new process.
func (t *tabs) connected() {
	t.listed, t.told = false, wire.PluginShow{}
	for _, tab := range t.plugins {
		tab.question = nil
	}
}

func (t *tabs) setPlugins(p *pane, data json.RawMessage) {
	var list wire.PluginTabs
	if !p.decode(data, &list) {
		return
	}
	var plugins []*pluginTab
	for _, now := range list.Plugins {
		tab := t.named(now.Name)
		if tab == nil {
			tab = &pluginTab{}
		}
		tab.PluginTab = now
		plugins = append(plugins, tab)
	}
	t.plugins = plugins
	if t.plugin() == nil {
		t.show(p, "")
	}
}

func (t *tabs) show(p *pane, name string) {
	if name == t.shown {
		return
	}
	if tab := t.plugin(); tab != nil && tab.question != nil {
		tab.answer(p, nil)
	}
	t.positions[t.shown] = p.position
	t.shown, p.position = name, t.positions[name]
}

// tell has the daemon know which tab is shown, and how much room it has.
func (t *tabs) tell(p *pane, show wire.PluginShow) {
	if p.client != nil && show != t.told {
		t.told = show
		p.call(wire.MethodPluginShow, show, nil)
	}
}

// event takes the events about plugins. Those of one that is off are too late.
func (t *tabs) event(p *pane, e wire.Event) {
	switch e.Name {
	case wire.EventPluginTabs:
		t.listed = true
		t.setPlugins(p, e.Data)
	case wire.EventPluginRender:
		var event wire.PluginRender
		var render plugin.Render
		if p.decode(e.Data, &event) && p.decode(event.Render, &render) {
			t.setRender(p, t.named(event.Plugin), &render)
		}
	case wire.EventPluginAsk:
		var ask wire.PluginAsk
		if !p.decode(e.Data, &ask) {
			return
		}
		if tab := t.named(ask.Plugin); tab != nil {
			tab.question = newQuestion(ask.Question)
		}
	case wire.EventPluginNotice:
		var notice wire.PluginNotice
		if p.decode(e.Data, &notice) {
			p.say(notice.Text)
		}
	}
}

func (t *tabs) setRender(p *pane, tab *pluginTab, render *plugin.Render) {
	if tab == nil {
		return
	}
	if tab == t.plugin() && p.back && !sameSelection(tab.render, render) {
		p.away = false
	}
	tab.render, tab.rows = render, nil
}

func sameSelection(a, b *plugin.Render) bool {
	if a == nil || a.Selected == nil || b.Selected == nil {
		return false
	}
	rows := func(r *plugin.Render) []plugin.Row { return r.Rows[r.Selected[0] : r.Selected[1]+1] }
	return *a.Selected == *b.Selected && reflect.DeepEqual(rows(a), rows(b))
}

// key takes the keys for the open question, then those for the tabs, and then
// sends the plugin its own. It is false for a key that nothing here takes.
func (t *tabs) key(p *pane, msg tea.KeyPressMsg) bool {
	tab, key := t.plugin(), msg.String()
	if tab != nil && tab.question != nil {
		tab.typed(p, msg)
		return true
	}
	if len(t.plugins) > 0 && t.tabKey(p, key) {
		return true
	}
	if tab == nil || p.client == nil {
		return false
	}
	p.back = true
	p.call(wire.MethodPluginKey, plugin.Key{Key: key}, nil)
	return true
}

func (t *tabs) tabKey(p *pane, key string) bool {
	names := []string{""}
	for _, tab := range t.plugins {
		names = append(names, tab.Name)
	}
	at := slices.Index(names, t.shown)
	switch {
	case key == "tab" || key == "right":
		at++
	case key == "left":
		at--
	case len(key) == 1 && key >= "1" && key <= "9":
		if at = int(key[0] - '1'); at >= len(names) {
			return true
		}
	default:
		return false
	}
	t.show(p, names[(at+len(names))%len(names)])
	return true
}

// click is false for an ID of Session.
func (t *tabs) click(p *pane, id string) bool {
	if id == gearID {
		openSettings(p)
		return true
	}
	if name, ok := strings.CutPrefix(id, tabPrefix); ok {
		t.show(p, name)
		return true
	}
	if id, ok := strings.CutPrefix(id, pluginPrefix); ok {
		p.back = true
		p.call(wire.MethodPluginClick, plugin.Click{ID: id}, nil)
		return true
	}
	return false
}

func (t *tabs) paste(text string) {
	if tab := t.plugin(); tab != nil && tab.question != nil {
		tab.question.add(strings.TrimRight(text, "\r\n"))
	}
}

// bar has the tabs, the position in the rows when there is room, and the gear.
// Session alone has only the gear.
func (t *tabs) bar(cols int, position string) ui.Row {
	gear := ui.Row{ui.Text(" ", ui.Style{}), ui.Text("⚙", ui.Style{Dim: true}), ui.Text(" ", ui.Style{})}.WithID(gearID)
	room := max(0, cols-gear.Width())
	label := func(name, text string) ui.Row {
		style := ui.Style{Dim: name != t.shown, Reverse: name == t.shown}
		return ui.Row{ui.Text(" "+text+" ", style)}.WithID(tabPrefix + name)
	}
	if len(t.plugins) == 0 {
		return append(ui.Row{}.Pad(room), gear...)
	}
	bar := label("", "Session")
	for _, tab := range t.plugins {
		text := tab.Title
		if tab.Badge != "" {
			text += " " + tab.Badge
		}
		next := label(tab.Name, text)
		if tab.Name == t.shown && bar.Width()+1+next.Width() > room {
			bar = ui.Row{ui.Text("…", ui.Style{Dim: true})} // those before have no room
		}
		bar = append(bar, ui.Text(" ", ui.Style{}))
		bar = append(bar, next...)
	}
	if position != "" && bar.Width()+2+ui.Width(position) <= room {
		bar = append(bar.Pad(room-ui.Width(position)), ui.Text(position, ui.Style{Dim: true}))
	}
	return append(bar.Pad(room), gear...)
}

// layout draws the tab in height rows, and gives how many of them its plugin's
// rows have.
func (t *pluginTab) layout(cols, height int, kind agent.Kind) (layout, int) {
	theme := ui.ThemeOf(kind)
	var l layout
	if t.question != nil {
		l.bottom = t.question.rows(cols, theme)
	} else if t.Error == "" && t.render != nil && len(t.render.Footer) > 0 {
		l.bottom = []ui.Row{pluginRow(t.render.Footer, theme)}
	}
	room := max(1, height-len(l.bottom))
	if t.Error != "" {
		l.rows = t.problem(cols)
		return l, room
	}
	if t.render == nil {
		l.rows = []ui.Row{{ui.Text("Starting "+t.Title+"…", ui.Style{Dim: true})}}
		return l, room
	}
	if t.rows == nil || t.kind != kind {
		t.rows, t.kind = make([]ui.Row, len(t.render.Rows)), kind
		for i, row := range t.render.Rows {
			t.rows[i] = pluginRow(row, theme)
		}
	}
	pinned := t.render.Pinned
	if pinned+min(1, len(t.rows)-pinned) > room {
		pinned = 0 // or the rest could never be seen
	}
	l.pinned, l.rows = t.rows[:pinned], t.rows[pinned:]
	if s := t.render.Selected; s != nil && s[1] >= pinned {
		l.selected = &[2]int{max(0, s[0]-pinned), s[1] - pinned}
	}
	return l, room
}

func pluginRow(row plugin.Row, theme ui.Theme) ui.Row {
	out := row.UI(theme)
	for i := range out {
		if out[i].ID != "" {
			out[i].ID = pluginPrefix + out[i].ID
		}
	}
	return out
}

func (t *pluginTab) problem(cols int) []ui.Row {
	rows := ui.Wrap(t.Error, cols, ui.Style{Colour: ui.Red})
	if t.Stopped {
		rows = append(rows, nil)
		rows = append(rows, ui.Wrap("To start it again, show another tab and then this one.", cols, ui.Style{Dim: true})...)
	}
	return rows
}

// typed is a key for the open question.
func (t *pluginTab) typed(p *pane, msg tea.KeyPressMsg) {
	switch q := t.question; msg.String() {
	case "enter":
		t.answer(p, &q.text)
	case "esc":
		t.answer(p, nil)
	case "backspace":
		q.text = q.text[:lastChar(q.text)]
	default:
		q.add(msg.Text)
	}
}

// answer closes the question. The text is nil when the user cancelled it.
func (t *pluginTab) answer(p *pane, text *string) {
	p.back = true
	p.call(wire.MethodPluginInput, plugin.Input{ID: t.question.id, Text: text}, nil)
	t.question = nil
}

// question is a line of text that a plugin asks for.
type question struct {
	id, title string
	text      string // typed so far
}

func newQuestion(q *wire.PluginQuestion) *question {
	if q == nil {
		return nil
	}
	asked := &question{id: q.ID, title: q.Title}
	asked.add(q.Value)
	return asked
}

func (q *question) add(text string) {
	room := max(0, maxTyped-len(q.text))
	q.text += ui.Clean(strings.ToValidUTF8(text[:min(len(text), room)], ""))
}

func (q *question) rows(cols int, theme ui.Theme) []ui.Row {
	title := ui.Row{ui.Text(q.title, ui.Style{Colour: theme.Accent, Bold: true})}
	hint := ui.Text("  Enter accepts · Esc cancels", ui.Style{Dim: true})
	if title.Width()+ui.Width(hint.Text()) <= cols {
		title = append(title, hint)
	}
	return []ui.Row{title, {
		ui.Text("› ", ui.Style{Colour: theme.Accent}), ui.Text(end(q.text, cols-3), ui.Style{}), ui.Text("▏", ui.Style{}),
	}}
}

// end is as much of the end of clean text as fits in cols columns.
func end(text string, cols int) string {
	for width := ui.Width(text); width > cols && text != ""; {
		char, w := ansi.FirstGraphemeCluster(text, ansi.GraphemeWidth)
		text, width = text[len(char):], width-w
	}
	return text
}

// lastChar is where the last character of text starts, as the user sees it.
func lastChar(text string) int {
	last := 0
	for at := 0; at < len(text); {
		char, _ := ansi.FirstGraphemeCluster(text[at:], ansi.GraphemeWidth)
		last, at = at, at+len(char)
	}
	return last
}
