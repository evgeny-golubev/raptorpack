package pond

import (
	"reflect"
	"slices"
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Programs get crabs by what they do.
func TestProgramKind(t *testing.T) {
	for _, tc := range []struct{ argv0, kind, name string }{
		{"/opt/homebrew/bin/nvim", "editor", "nvim"},
		{"-zsh", "shell", "zsh"},
		{"go", "build", "go"},
		{"/Applications/ChatGPT.app/Contents/Resources/codex", "agent", "codex"},
		{"weird", "other", "weird"},
		{"(zsh)", "shell", "zsh"},
		{"cursor-agent", "agent", "cursor-agent"},
		{"/Users/me/.local/bin/agy", "agent", "agy"},
		{"/usr/bin/Git", "git", "Git"},
		{"", "other", ""},
	} {
		if kind, name := programKind(tc.argv0); kind != tc.kind || name != tc.name {
			t.Errorf("programKind(%q) = %q, %q, want %q, %q", tc.argv0, kind, name, tc.kind, tc.name)
		}
	}
}

// A program's brand colour goes on its outfit's accent; its body keeps its
// kind's colour.
func TestKindCrab(t *testing.T) {
	kind, name := programKind("/usr/local/go/bin/go")
	goCrab := kindCrab(kind, name)
	want := crab{outfit: "builder", state: busy, colour: colours["build"], accent: "#00ADD8"}
	if !reflect.DeepEqual(goCrab, want) {
		t.Errorf("go crab: %+v", goCrab)
	}
	if got := kindCrab("build", "make").accent; got != "" {
		t.Errorf("make has a brand colour: %q", got)
	}
	if got := kindCrab("server", "node"); got.outfit != "server" || got.colour != colours["server"] || got.accent != "#5FA04E" {
		t.Errorf("node on a port: %+v", got)
	}
	if got := kindCrab("other", "weird"); got.outfit != "plain" || got.colour != colours["other"] {
		t.Errorf("other: %+v", got)
	}
}

// Claude dresses by model and effort, the other agents by effort.
func TestAgentOutfits(t *testing.T) {
	for _, tc := range []struct {
		kind          agent.Kind
		model, effort string
		want          string
	}{
		{agent.Claude, "claude-fable-5-1", "high", "wizard"},
		{agent.Claude, "claude-opus-5-5", "max", "scientist"},
		{agent.Claude, "claude-opus-5-5", "xhigh", "painter"},
		{agent.Claude, "claude-opus-5-5", "HIGH", "royal"},
		{agent.Claude, "claude-opus-5-5", "low", "ninja"},
		{agent.Claude, "claude-opus-5-5", "medium", "cowboy"},
		{agent.Claude, "claude-opus-5-5", "", "cowboy"},
		{agent.Claude, "claude-sonnet-5-5", "", "musician"},
		{agent.Claude, "claude-haiku-4-5", "", "gardener"},
		{agent.Claude, "", "", "plain"},
		{agent.Codex, "gpt-test", "medium", "robot"},
		{agent.Codex, "gpt-test", "xhigh", "scientist"},
		{agent.Codex, "gpt-test", "low", "ninja"},
		{agent.Codex, "gpt-test", "minimal", "ninja"},
		{agent.Codex, "gpt-test", "", "robot"},
		{agent.Agy, "gemini-test", "", "robot"},
		{agent.Pi, "claude-x", "high", "scientist"},
		{agent.OpenCode, "big", "low", "ninja"},
		{agent.Cursor, "gpt-5", "", "robot"},
		{agent.Cursor, "claude-4.5-opus", "", "robot"},
		{agent.Cursor, "gpt-5", "high", "scientist"},
	} {
		if got := agentOutfit(tc.kind, tc.model, tc.effort); got != tc.want {
			t.Errorf("agentOutfit(%s, %q, %q) = %q, want %q", tc.kind, tc.model, tc.effort, got, tc.want)
		}
	}
}

// Agents and their subagents wear their agent's theme.
func TestAgentColours(t *testing.T) {
	for _, tc := range []struct {
		kind          agent.Kind
		main, sub     string
		gradientStops int
	}{
		{agent.Claude, "#D97757", "#E89A7F", 3},
		{agent.Codex, "#4B7BFF", "#93A8FF", 2},
		{agent.Agy, "#4285F4", "#8AB4F8", 4},
		{agent.Pi, "#E06C9F", "#EE9BC0", 3},
		{agent.OpenCode, "#C9D1D9", "#E4E8EC", 3},
		{agent.Cursor, "#2DD4BF", "#99F6E4", 3},
	} {
		k := agentCrab(tc.kind, "gpt-5", "")
		if k.colour != tc.main || len(k.gradient) != tc.gradientStops || k.state != "" {
			t.Errorf("%s crab: %+v", tc.kind, k)
		}
		if !slices.Equal(k.gradient, ui.ThemeOf(tc.kind).Ink.Gradient) {
			t.Errorf("%s gradient isn't its theme's", tc.kind)
		}
		sub := subagentCrab(tc.kind, "Explore", "")
		if sub.colour != tc.sub || sub.gradient != nil || sub.state != busy || sub.outfit != "explorer" {
			t.Errorf("%s subagent: %+v", tc.kind, sub)
		}
	}
	if got := agentCrab(agent.Claude, "claude-opus-5-5", "max").outfit; got != "scientist" {
		t.Errorf("claude crab outfit: %q", got)
	}
}

// A subagent dresses by the first word of its type, then its task, that names
// an outfit; otherwise by a pick from the text that stays the same. The picks
// are worked out outside this code.
func TestSubagentOutfit(t *testing.T) {
	for _, tc := range []struct{ agentType, task, want string }{
		{"Explore", "", "explorer"},
		{"Plan", "", "planner"},
		{"general-purpose", "Review the crab pond diff", "lookout"},
		{"general-purpose", "Debugging the watcher", "diver"},
		{"general-purpose", "Docker setup", "server"},
		{"general-purpose", "Write docs", "musician"},
		{"general-purpose", "Open PRs", "git"},
		{"general-purpose", "Price list", "coder"}, // "pr" counts only whole; picked by the text
		{"general-purpose", "Zebra quokka", "robot"},
		{"", "xyzzy", "git"},
	} {
		if got := subagentOutfit(tc.agentType, tc.task); got != tc.want {
			t.Errorf("subagentOutfit(%q, %q) = %q, want %q", tc.agentType, tc.task, got, tc.want)
		}
	}
}

// Every outfit these hand out has a sprite.
func TestOutfitsDraw(t *testing.T) {
	names := slices.Concat(subagentOutfits, []string{"plain", "wizard", "painter", "royal", "cowboy", "musician", "gardener"})
	for _, o := range outfitOfKind {
		names = append(names, o)
	}
	for _, name := range names {
		if _, ok := outfits[name]; !ok {
			t.Errorf("no sprite for %q", name)
		}
	}
}
