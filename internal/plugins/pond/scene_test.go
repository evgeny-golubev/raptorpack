package pond

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// plainLines are the rows' text, one string a row.
func plainLines(rows []plugin.Row) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		for _, s := range row {
			out[i] += s.Text
		}
	}
	return out
}

// lineOf is the row holding text, or -1.
func lineOf(lines []string, text string) int {
	return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, text) })
}

func idsOf(rows []plugin.Row) map[string]bool {
	ids := map[string]bool{}
	for _, row := range rows {
		for _, s := range row {
			if s.ID != "" {
				ids[s.ID] = true
			}
		}
	}
	return ids
}

func exit(n int) *int { return &n }

func TestPaneTile(t *testing.T) {
	go1 := paneTile(plugin.TabPane{Program: "go", Cwd: "/src/app"})
	if go1.colour != colours["build"] || go1.accent != "#00ADD8" || go1.outfit != "builder" {
		t.Errorf("go's body stays build yellow, with its accent: %+v", go1)
	}
	shell := paneTile(plugin.TabPane{Program: "-zsh", Cwd: "/src/app/"})
	if shell.state != asleep || shell.name != "app" || shell.detail != "zzz" || shell.since != 0 {
		t.Errorf("idle shell: %+v", shell)
	}
	failed := paneTile(plugin.TabPane{Program: "-zsh", Cwd: "/src/app", Exit: exit(2)})
	if failed.outfit != "fire" || failed.state != busy || failed.detail != "exit 2!" || failed.colour != colours["shell"] {
		t.Errorf("failed shell: %+v", failed)
	}
	if ok := paneTile(plugin.TabPane{Program: "zsh", Cwd: "/src/app", Exit: exit(0)}); ok.detail != "✓ zzz" || ok.state != asleep {
		t.Errorf("shell after a good command: %+v", ok)
	}
	if root := paneTile(plugin.TabPane{Program: "zsh", Cwd: "/"}); root.name != "zsh" {
		t.Errorf("no folder: %+v", root)
	}
	editor := paneTile(plugin.TabPane{Program: "/opt/homebrew/bin/nvim", Cwd: "/src/app", Started: 40})
	if editor.outfit != "coder" || editor.state != busy || editor.name != "nvim" || editor.detail != "app" || editor.since != 40 {
		t.Errorf("editor: %+v", editor)
	}

	served := paneTile(plugin.TabPane{Program: "node", Cwd: "/src/app", Port: 5173})
	if served.outfit != "server" || served.colour != colours["server"] || served.detail != ":5173" || served.name != "node" || served.accent != "#5FA04E" {
		t.Errorf("a port makes a server: %+v", served)
	}
	shellPort := paneTile(plugin.TabPane{Program: "-zsh", Cwd: "/src/app", Port: 5173})
	if shellPort.outfit != "server" || shellPort.state != busy || shellPort.detail != ":5173" {
		t.Errorf("a shell holding a port is a server: %+v", shellPort)
	}
	if named := paneTile(plugin.TabPane{Program: "postgres", Cwd: "/src/app"}); named.outfit != "server" || named.detail != "app" {
		t.Errorf("the name list without ports: %+v", named)
	}
	if node := paneTile(plugin.TabPane{Program: "node", Cwd: "/src/app"}); node.outfit != "builder" {
		t.Errorf("no port keeps its kind: %+v", node)
	}
}

func TestJobTile(t *testing.T) {
	for _, tc := range []struct {
		j            job
		outfit, name string
		state        state
		colour       string
	}{
		{job{name: "CI checks", kind: "monitor", detail: "Claude's monitor", state: busy}, "lookout", "CI checks", busy, colours["monitor"]},
		{job{name: "xcodebuild", kind: "program", detail: "Claude's shell", state: busy}, "builder", "xcodebuild", busy, colours["build"]},
		{job{name: "waiting", kind: "shell", detail: "Claude's shell", state: asleep}, "sleeper", "waiting", asleep, colours["shell"]},
		{job{name: "shell", kind: "shell", detail: "Claude's shell", state: busy}, "plain", "shell", busy, colours["shell"]},
	} {
		k := jobTile(tc.j, 1000)
		if k.outfit != tc.outfit || k.name != tc.name || k.state != tc.state || k.colour != tc.colour || k.detail != tc.j.detail || k.since != 1000 {
			t.Errorf("%s: %+v", tc.name, k)
		}
	}
}

// Same crabs group, keeping the longest uptime; busy ones show it.
func TestGroup(t *testing.T) {
	running := jobTree(
		[4]any{10, 1, 0, "claude"},
		[4]any{25, 10, 0, "/bin/zsh"},
		[4]any{26, 25, 0, "sleep"},
		[4]any{11, 10, 90, "/bin/zsh"},
		[4]any{12, 11, 0, "/bin/bash"},
		[4]any{13, 12, 30, "/Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild"},
		[4]any{14, 10, 0, "/bin/zsh"},
		[4]any{15, 14, 0, "tail"},
		[4]any{17, 10, 0, "/bin/zsh"},
		[4]any{18, 17, 0, "sleep"},
		[4]any{21, 10, 300, "/bin/zsh"},
		[4]any{22, 21, 0, "xcodebuild"},
		[4]any{23, 10, 0, "/bin/zsh"},
		[4]any{24, 23, 0, "sleep"},
	)
	var tiles []tile
	for _, j := range jobsOf(10, running, nil, jobsNow, agent.Claude) {
		tiles = append(tiles, jobTile(j, jobsNow))
	}
	grouped := group(tiles, jobsNow)
	if len(grouped) != 3 {
		t.Fatalf("groups: %+v", grouped)
	}
	if grouped[0].name != "xcodebuild ×2" || grouped[0].extra != "up 5m" {
		t.Errorf("build group with the longest uptime: %+v", grouped[0])
	}
	if grouped[1].name != "monitor" {
		t.Errorf("busy crabs before waiting ones: %+v", grouped[1])
	}
	if grouped[2].name != "waiting ×3" || grouped[2].extra != "" {
		t.Errorf("waiting group last, with no uptime: %+v", grouped[2])
	}
	kept := group([]tile{{crab: crab{state: busy}, name: "a", extra: "up 1h"}}, 0)
	if kept[0].extra != "up 1h" || kept[0].name != "a" {
		t.Errorf("an extra stays: %+v", kept[0])
	}
}

func TestDuration(t *testing.T) {
	for seconds, want := range map[int64]string{-5: "0s", 9: "9s", 240: "4m", 3600: "1h", 8040: "2h14m", 86400: "1d", 3*86400 + 5*3600 + 60: "3d5h"} {
		if got := duration(seconds); got != want {
			t.Errorf("duration(%d) = %q, want %q", seconds, got, want)
		}
	}
}

func sceneView() view {
	v := view{main: &tile{
		crab: crab{outfit: "cowboy", state: busy}, name: "demo session", detail: "Opus 5.5", extra: "up 3h51m",
	}}
	for i := 1; i <= 12; i++ {
		s := asleep
		if i%2 == 0 {
			s = busy
		}
		v.crabs = append(v.crabs, tile{crab: crab{outfit: "plain", state: s, colour: colours["shell"]}, name: fmt.Sprintf("crab%d", i)})
	}
	return v
}

// The scene: the big crab with its name, model and uptime, then the small
// crabs, with a +N crab for the ones that don't fit.
func TestScene(t *testing.T) {
	v := sceneView()
	rows := v.draw(160, 4, 3)
	lines := plainLines(rows)
	if len(lines) != 4 || strings.TrimSpace(lines[3]) != "" {
		t.Errorf("a spare row stays blank at the bottom: %q", lines)
	}
	text := strings.Join(lines, "\n")
	if !strings.ContainsFunc(text, func(r rune) bool { return r >= 0x1CD00 && r <= 0x1CDE5 }) {
		t.Error("no octants")
	}
	for _, want := range []string{"demo session", "Opus 5.5", "up 3h51m"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in %q", want, text)
		}
	}
	plus := regexp.MustCompile(`\+(\d+)`).FindStringSubmatch(text)
	if plus == nil {
		t.Fatalf("no +N crab in %q", text)
	}
	hidden, _ := strconv.Atoi(plus[1])
	if shown := len(regexp.MustCompile(`crab\d+`).FindAllString(text, -1)); shown+hidden != 12 {
		t.Errorf("+%d with %d crabs shown", hidden, shown)
	}
	// A 2-row pane with room for one crab shows only the +N crab, named and
	// labelled.
	lines = plainLines((view{crabs: v.crabs}).draw(30, 2, 0))
	if len(lines) != 2 || !strings.HasSuffix(lines[0], " +12") || !strings.HasSuffix(lines[1], " more crabs") {
		t.Errorf("a 2-row pane: %q", lines)
	}
	if text := strings.Join(lines, "\n"); strings.Contains(text, "crab1") {
		t.Errorf("a crab besides the +N: %q", text)
	}

	// A taller pane wraps the crabs onto more rows instead of a +N.
	lines = plainLines(v.draw(160, 12, 3))
	text = strings.Join(lines, "\n")
	if strings.Contains(text, "+") {
		t.Errorf("a +N when rows fit: %q", text)
	}
	if lineOf(lines, "crab12") <= lineOf(lines, "crab1 ") {
		t.Errorf("crab12 not on a lower row: %q", lines)
	}
	if lineOf(lines, "demo session") != 0 {
		t.Errorf("rows don't fill the pane: %q", lines)
	}

	// A crab whose label doesn't fit after the main crab starts the next row.
	two := view{main: v.main, crabs: []tile{{crab: crab{outfit: "plain", state: busy, colour: colours["shell"]}, name: "second"}}}
	lines = plainLines(two.draw(36, 8, 0))
	if lineOf(lines, "second") != lineOf(lines, "demo session")+4 {
		t.Errorf("not wrapped to the next row: %q", lines)
	}
	text = strings.Join(plainLines(two.draw(36, 4, 0)), "\n")
	if strings.Contains(text, "second") || strings.Contains(text, "+") {
		t.Errorf("no room in a one-row pane, and no +N: %q", text)
	}
	if text := strings.Join(plainLines((view{crabs: two.crabs}).draw(12, 8, 0)), "\n"); !strings.Contains(text, "sec") {
		t.Errorf("a narrow pane shows no crab: %q", text)
	}
	if got := (view{}).draw(0, 0, 0); len(got) != 0 {
		t.Errorf("an empty pond of no size: %q", plainLines(got))
	}
	if got := v.draw(0, 0, 0); len(got) != 0 {
		t.Errorf("a pond of no size: %q", plainLines(got))
	}
}

func TestSceneGradientLabel(t *testing.T) {
	for _, tc := range []struct {
		kind        agent.Kind
		first, last string
	}{
		{agent.Agy, "#4285F4", "#34A853"},
		{agent.Cursor, "#0D9488", "#99F6E4"},
	} {
		theme := ui.ThemeOf(tc.kind)
		v := view{main: &tile{crab: crab{outfit: "robot", state: busy, colour: string(theme.Accent), gradient: theme.Ink.Gradient}, name: "Antigravity"}}
		var fgs []string
		for _, s := range v.draw(60, 4, 0)[0] {
			if strings.ContainsAny(s.Text, "Ay") {
				fgs = append(fgs, s.Fg)
			}
		}
		if !slices.Contains(fgs, tc.first) || !slices.Contains(fgs, tc.last) {
			t.Errorf("%s label isn't from %s to %s: %v", tc.kind, tc.first, tc.last, fgs)
		}
	}
}

func sceneTab() plugin.Tab {
	return plugin.Tab{
		Agents: []plugin.TabAgent{
			{Block: "block:1", Agent: "claude", Name: "first", Model: "claude-opus-5-5", Effort: "high", State: "working", Started: 1000 - 7200},
			{Block: "block:2", Agent: "codex", Model: "gpt-test", State: "idle", Subagents: []plugin.TabSubagent{{Type: "worker", Description: "Fix tests", Started: 900}}},
		},
		Panes: []plugin.TabPane{
			{Block: "block:1", Label: "claude"},
			{Block: "block:2", Label: "codex"},
			{Block: "block:3", Program: "-zsh", Cwd: "/src/shell"},
			{Block: "block:4", Program: "nvim", Cwd: "/src/app", Started: 400},
		},
	}
}

func TestGather(t *testing.T) {
	jobs := map[string][]job{
		"block:1": {{name: "xcodebuild", kind: "program", detail: "Claude's shell", age: 60, state: busy}},
		"block:9": {{name: "gone", kind: "program", detail: "x", state: busy}},
	}
	v, mainBlock := gather(sceneTab(), jobs, 1000, "")
	if mainBlock != "block:1" || v.main == nil || v.main.name != "first" || v.main.detail != "Opus 5.5" || v.main.extra != "up 2h" ||
		v.main.state != busy || v.main.outfit != "royal" || v.main.block != "block:1" {
		t.Fatalf("no agent focused: the first is main: %q %+v", mainBlock, v.main)
	}
	var names []string
	for _, k := range v.crabs {
		names = append(names, k.name+"|"+k.detail+"|"+k.extra+"|"+k.block)
	}
	want := []string{
		"xcodebuild|Claude's shell|up 1m|",
		"Fix tests|worker|up 1m|",
		"Codex|gpt-test||block:2",
		"nvim|app|up 10m|block:4",
		"shell|zzz||block:3",
	}
	if !slices.Equal(names, want) {
		t.Errorf("crabs:\n got %q\nwant %q", names, want)
	}
	if codex := v.crabs[2]; codex.state != idle || codex.outfit != "robot" {
		t.Errorf("idle codex: %+v", codex)
	}

	tab := sceneTab()
	if _, mainBlock = gather(tab, nil, 1000, "block:2"); mainBlock != "block:2" {
		t.Errorf("the last main stays main: %q", mainBlock)
	}
	tab.Agents[1].Focused = true
	v, mainBlock = gather(tab, nil, 1000, "block:1")
	if mainBlock != "block:2" || v.main.name != "Codex" {
		t.Errorf("the focused agent is main: %q %+v", mainBlock, v.main)
	}
	if v, mainBlock = gather(plugin.Tab{}, nil, 1000, "block:1"); v.main != nil || len(v.crabs) != 0 || mainBlock != "block:1" {
		t.Errorf("an empty tab: %+v %q", v, mainBlock)
	}
}

func TestSceneClicks(t *testing.T) {
	jobs := map[string][]job{"block:1": {{name: "make", kind: "program", detail: "Claude's shell", state: busy}}}
	rows, mainBlock, _ := scene(200, 4, sceneTab(), jobs, 0, 1000, "")
	if mainBlock != "block:1" {
		t.Errorf("main %q", mainBlock)
	}
	ids := idsOf(rows)
	want := map[string]bool{"block:1": true, "block:2": true, "block:3": true, "block:4": true}
	if !maps.Equal(ids, want) {
		t.Errorf("click IDs %v, want %v", ids, want)
	}
	for _, s := range rows[0] {
		if strings.Contains(s.Text, "make") && s.ID != "" {
			t.Errorf("a job's crab has a click ID: %+v", s)
		}
	}
}

func TestSceneMoving(t *testing.T) {
	still := plugin.Tab{Agents: []plugin.TabAgent{{Block: "block:1", Agent: "claude", State: "idle"}}}
	if _, _, moving := scene(80, 4, still, nil, 5, 1000, ""); moving {
		t.Error("an idle crab between blinks moves")
	}
	for _, frame := range []int{20, 21} {
		if _, _, moving := scene(80, 4, still, nil, frame, 1000, ""); !moving {
			t.Errorf("frame %d: an idle crab's blink doesn't move", frame)
		}
	}
	still.Panes = []plugin.TabPane{{Block: "block:2", Program: "nvim"}}
	if _, _, moving := scene(80, 4, still, nil, 5, 1000, ""); !moving {
		t.Error("a busy crab doesn't move")
	}
	if _, _, moving := scene(80, 4, plugin.Tab{}, nil, 0, 1000, ""); moving {
		t.Error("an empty pond moves")
	}
}
