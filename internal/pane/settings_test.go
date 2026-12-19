package pane

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/testenv"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// settingsTrial is the screen on a file of its own, with the plugins changes,
// notes, tasks and the broken one "old".
type settingsTrial struct {
	*pane
	t      *testing.T
	path   string
	closed bool
}

func newSettings(t *testing.T, file string) *settingsTrial {
	t.Helper()
	s := &settingsTrial{t: t, path: filepath.Join(t.TempDir(), "config.toml")}
	if file != "" {
		s.write(file)
	}
	s.pane = &pane{content: &settingsScreen{path: s.path, plugins: s.list, close: func() { s.closed = true }}}
	s.Update(tea.WindowSizeMsg{Width: 61, Height: 24})
	return s
}

func (s *settingsTrial) list() ([]Plugin, error) {
	c, err := config.Load(s.path)
	if err != nil {
		return nil, err
	}
	known := map[string]Plugin{
		"changes": {Title: "Changes"}, "notes": {Title: "My\x1b[2J\u202e notes"}, "tasks": {Title: "Tasks"}, "pond": {Title: "Crabs"},
		"old": {Error: "plugin.toml: protocol must be 1,\x1b[31m not 7"},
	}
	var list []Plugin
	for _, name := range append(slices.Clone(c.Plugins), "changes", "notes", "old", "tasks") {
		if !slices.ContainsFunc(list, func(p Plugin) bool { return p.Name == name }) {
			plugin := known[name]
			plugin.Name = name
			list = append(list, plugin)
		}
	}
	return list, nil
}

func (s *settingsTrial) write(text string) {
	s.t.Helper()
	must(s.t, os.WriteFile(s.path, []byte(text), 0o600))
}

func (s *settingsTrial) file(want string) {
	s.t.Helper()
	if got, err := os.ReadFile(s.path); err != nil || string(got) != want {
		s.t.Errorf("the file is\n%s%v\nwant\n%s", got, err, want)
	}
}

func (s *settingsTrial) press(names ...string) {
	for _, name := range names {
		switch name {
		case "shift+up":
			s.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift})
		case "shift+down":
			s.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
		default:
			keys(s.pane, name)
		}
	}
}

// look is the timer.
func (s *settingsTrial) look() { s.Update(tickMsg(s.due)) }

func (s *settingsTrial) shows(want string) {
	s.t.Helper()
	if got := strings.TrimSpace(strings.Join(screen(s.t, s.pane), "\n")); got != strings.TrimSpace(want) {
		s.t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestSettingsShown(t *testing.T) {
	s := newSettings(t, "plugins = [\"notes\", \"changes\"]\n[sidecar]\nauto_show = false\n")
	s.press("j", "j")
	s.shows(`
╭ Sidecar ─────────────────────────────────────────────────╮
│   ○ Auto-show  opens in every tab with a coding agent    │
│     Width  of the tab                            ← 30% → │
╰──────────────────────────────────────────────────────────╯

╭ Plugins ───────────────────── in the order of their tabs ╮
│ › ✓ My notes                                           ↓ │
│   ✓ Changes                                          ↑   │
│   ○ old                                                  │
│     plugin.toml: protocol must be 1, not 7               │
│   ○ Tasks                                                │
╰──────────────────────────────────────────────────────────╯

╭ Dashboard ───────────────────────────────────────────────╮
│     Opens in  without --tab or --float           a float │
╰──────────────────────────────────────────────────────────╯







Space change · ←/→ width · J/K move a plugin · Esc close`)
}

func TestSettingsChange(t *testing.T) {
	s := newSettings(t, "")
	s.press("space")
	s.file("[sidecar]\nauto_show = false\n")
	has(t, s.pane, "› ○ Auto-show")
	s.press("enter", "left") // the arrows are for the width only
	s.file("[sidecar]\nauto_show = true\n")
	s.press("down", "right", "right", "left", "space")
	s.file("[sidecar]\nwidth = 35\nauto_show = true\n")

	// An edit by hand while the screen is open stays, and shows by itself.
	s.write("# mine\nsidecar.width = 88 # wide\nlog.level = \"debug\"\n")
	s.look()
	has(t, s.pane, "← 88% →")
	s.press("right", "right")
	s.file("# mine\nsidecar.width = 90 # wide\nlog.level = \"debug\"\n")
	s.write("sidecar.width = 13\n")
	s.press("left", "left") // also right before a change
	s.file("sidecar.width = 10\n")

	s.press("j", "space", "j", "j", "j", "space", "k")
	s.file("plugins = [\"changes\", \"tasks\"]\nsidecar.width = 10\n")
	s.press("k", "k", "k", "k", "k")
	has(t, s.pane, "› ✓ Auto-show")

	for _, id := range []string{autoShowID, narrowerID, widerID, widerID, "plugin:changes", "plugin:notes"} {
		clickID(t, s.pane, id)
	}
	s.file("sidecar.auto_show = false\nplugins = [\"tasks\", \"notes\"]\nsidecar.width = 20\n")
	has(t, s.pane, "› ✓ My notes")
}

func TestSettingsDashboard(t *testing.T) {
	s := newSettings(t, "")
	s.press("j", "j", "j", "j", "j", "j", "j", "j") // past the plugins
	has(t, s.pane, "›   Opens in  without --tab or --float           a float")
	s.press("space")
	s.file("[dashboard]\nopen = \"tab\"\n")
	has(t, s.pane, "a tab")
	s.press("enter")
	s.file("[dashboard]\nopen = \"float\"\n")

	s.write("dashboard.open = \"tab\" # mine\n")
	s.look()
	has(t, s.pane, "a tab")
	s.press("k")
	clickID(t, s.pane, dashboardID)
	s.file("dashboard.open = \"float\" # mine\n")
	has(t, s.pane, "›   Opens in")
}

func TestSettingsPond(t *testing.T) {
	s := newSettings(t, "plugins = [\"pond\"]\n")
	s.press("j", "j", "j", "j", "j", "j", "j") // past the plugins
	s.shows(`
╭ Sidecar ─────────────────────────────────────────────────╮
│   ✓ Auto-show  opens in every tab with a coding agent    │
│     Width  of the tab                            ← 30% → │
╰──────────────────────────────────────────────────────────╯

╭ Plugins ───────────────────── in the order of their tabs ╮
│   ✓ Crabs                                                │
│   ○ Changes                                              │
│   ○ My notes                                             │
│   ○ old                                                  │
│     plugin.toml: protocol must be 1, not 7               │
│   ○ Tasks                                                │
╰──────────────────────────────────────────────────────────╯

╭ Crabs ───────────────────────────────────────────────────╮
│ › ✓ Auto-show  opens in every tab with an agent          │
╰──────────────────────────────────────────────────────────╯

╭ Dashboard ───────────────────────────────────────────────╮
│     Opens in  without --tab or --float           a float │
╰──────────────────────────────────────────────────────────╯


Space change · ←/→ width · J/K move a plugin · Esc close`)
	s.press("space")
	s.file("plugins = [\"pond\"]\n\n[pond]\nauto_show = false\n")
	has(t, s.pane, "› ○ Auto-show  opens in every tab with an agent")
	has(t, s.pane, "✓ Auto-show  opens in every tab with a coding agent")
	clickID(t, s.pane, pondAutoShowID)
	s.file("plugins = [\"pond\"]\n\n[pond]\nauto_show = true\n")

	// Turned off while its setting is selected, the one in its place is selected.
	s.write("plugins = [\"changes\"]\n[pond]\nauto_show = false\n")
	s.look()
	hasnt(t, s.pane, "with an agent")
	has(t, s.pane, "›   Opens in")
}

func TestSettingsReorder(t *testing.T) {
	s := newSettings(t, "plugins = [\"changes\", \"notes\", \"tasks\"]\n")
	order := func(want string) {
		t.Helper()
		s.file("plugins = [\"" + strings.ReplaceAll(want, " ", `", "`) + "\"]\n")
	}
	s.press("J", "j", "j", "K") // Auto-show has no place, and changes is the first
	order("changes notes tasks")
	s.press("J")
	order("notes changes tasks")
	s.press("shift+down", "J") // it stays selected
	order("notes tasks changes")
	has(t, s.pane, "› ✓ Changes")
	s.press("shift+up")
	order("notes changes tasks")
	clickID(t, s.pane, "up:tasks")
	order("notes tasks changes")
	has(t, s.pane, "› ✓ Tasks")
	clickID(t, s.pane, "down:notes")
	order("tasks notes changes")

	// Another program turned it off, and the screen hasn't looked since.
	s.write("plugins = [\"tasks\", \"changes\"]\n")
	s.press("K")
	order("tasks changes")
	has(t, s.pane, "› ○ My notes")
}

func TestSettingsPluginWithAProblem(t *testing.T) {
	s := newSettings(t, "plugins = [\"old\", \"gone\"]\n")
	has(t, s.pane, "✓ old")
	s.press("j", "j", "space") // off goes always
	s.file("plugins = [\"gone\"]\n")
	has(t, s.pane, "› ○ old")
	s.press("space")
	s.file("plugins = [\"gone\"]\n")
	has(t, s.pane, "old can't be turned on until its problem is solved.")
	s.press("k")
	hasnt(t, s.pane, "can't be turned on")
	s.press("k", "k", "space") // gone isn't in the list any more
	s.file("plugins = []\n")
	has(t, s.pane, "› ○ Changes")

	s = newSettings(t, "plugins = [\"changes\", \"gone\", \"tasks\"]\n")
	s.press("j", "j", "j")
	has(t, s.pane, "› ✓ gone")
	s.write("plugins = [\"changes\", \"tasks\"]\n")
	s.press("space") // not for the one that is there now
	s.file("plugins = [\"changes\", \"tasks\"]\n")
	has(t, s.pane, "› ✓ Tasks")
}

func TestSettingsOfABrokenFile(t *testing.T) {
	const broken = "# mine\nplugins = [\"notes\"]\nsidecar.width = \"wide\"\n"
	s := newSettings(t, "plugins = [\"notes\"]\n")
	s.press("j", "j")
	s.write(broken)
	all := []string{"space", "enter", "left", "right", "J", "K", "shift+up", "shift+down", "j", "k"}
	s.press(all...) // the first one comes before the screen knows
	s.file(broken)
	has(t, s.pane, "line 3")
	has(t, s.pane, "Nothing can be changed here until that is right.")
	hasnt(t, s.pane, "Plugins")
	for y := range s.height {
		press(s.pane, 5, y)
	}
	s.file(broken)

	s.write("plugins = [\"notes\", \"changes\"]\n")
	s.look()
	has(t, s.pane, "› ✓ My notes")
	hasnt(t, s.pane, "Nothing can be changed")

	// A click on what was there before the file broke.
	s.write(broken)
	clickID(t, s.pane, "plugin:changes")
	s.file(broken)
	has(t, s.pane, "line 3")

	s = newSettings(t, broken)
	s.press(all...)
	s.file(broken)
	if s.press("esc"); !s.closed {
		t.Error("Esc doesn't close it")
	}
}

func TestSettingsThatCantBeSaved(t *testing.T) {
	s := newSettings(t, "plugins = [\"notes\"]\n")
	must(t, os.Chmod(s.path, 0o400))
	s.press("space")
	has(t, s.pane, "Not saved:")
	has(t, s.pane, "› ✓ Auto-show")
	s.file("plugins = [\"notes\"]\n")
	s.look()
	has(t, s.pane, "Not saved:")
	s.press("j")
	hasnt(t, s.pane, "Not saved:")

	s.pane.content.(*settingsScreen).plugins = func() ([]Plugin, error) { return nil, errors.New("no folder") }
	s.look()
	has(t, s.pane, "no folder")
}

func TestSettingsInASmallPane(t *testing.T) {
	s := newSettings(t, "plugins = [\"notes\", \"changes\", \"tasks\", \"old\"]\n")
	for _, size := range [][2]int{{1, 1}, {3, 4}, {20, 3}, {30, 7}, {61, 7}} {
		s.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		s.press("j", "J", "k")
		if got := screen(t, s.pane); len(got) != size[1] {
			t.Errorf("%v: %q", size, got)
		}
	}
	s.press("j", "j", "j", "j", "j")
	has(t, s.pane, "› ✓ old")
	has(t, s.pane, "must be 1, not 7")
	wheel(s.pane, tea.MouseWheelUp)
	wheel(s.pane, tea.MouseWheelUp)
	wheel(s.pane, tea.MouseWheelUp)
	has(t, s.pane, "Auto-show")
	s.look()
	has(t, s.pane, "Auto-show")
	s.press("k")
	has(t, s.pane, "› ")
}

// TestSettingsClose runs the program on a pipe, so it never touches a real
// terminal.
func TestSettingsClose(t *testing.T) {
	testenv.Isolate(t)
	in, keyboard, err := os.Pipe()
	must(t, err)
	defer func() { _, _ = in.Close(), keyboard.Close() }()
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	must(t, err)
	defer func() { _ = out.Close() }()
	written := func(part string) bool {
		data, err := os.ReadFile(out.Name())
		must(t, err)
		return strings.Contains(string(data), part)
	}
	startFake(t, "1", map[string]string{wire.MethodSubscribe: "null"})
	ended := make(chan error, 1)
	go func() {
		o := Options{Socket: socketPath(), Version: "1", Block: "me", Input: in, Output: out}
		ended <- Settings(t.Context(), o, filepath.Join(t.TempDir(), "config.toml"), func() ([]Plugin, error) { return nil, nil })
	}()
	testenv.Eventually(t, "the first picture", func() bool { return written("\x1b[?1049h") })
	_, err = keyboard.WriteString(",")
	must(t, err)
	select {
	case err := <-ended:
		must(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
	}
	if !written("\x1b[?1049l") {
		t.Error("the terminal isn't as before")
	}
}
