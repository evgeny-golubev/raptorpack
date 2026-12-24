package resume

import (
	"testing"

	"github.com/evgeny-golubev/raptorpack/internal/config"
)

const uuid = "0b9f6c2e-3d4a-4f1b-9c8d-7e6f5a4b3c2d"

func TestAgentCommand(t *testing.T) {
	tests := []struct {
		argv []string
		want string
	}{
		{[]string{"claude", "--resume", uuid}, "claude --resume " + uuid},
		{[]string{"codex", "resume", "thread_01"}, "codex resume thread_01"},
		{[]string{"agy", "--conversation", uuid}, "agy --conversation " + uuid},
		{[]string{"pi", "--session", "/home/u/.pi/s.jsonl"}, "pi --session '/home/u/.pi/s.jsonl'"},
		{[]string{"opencode", "--session", "ses_1a2b"}, "opencode --session ses_1a2b"},
		{[]string{"cursor-agent", "--resume", uuid}, "cursor-agent --resume " + uuid},
		{[]string{"cursor-agent"}, "cursor-agent"},
		{[]string{"claude", "--resume", "id;rm"}, ""},
		{[]string{"claude", "--resume", "$(x)"}, ""},
		{[]string{"claude", "--resume", "a b"}, ""},
		{[]string{"pi", "--session", "/tmp/a\nb"}, ""},
		{[]string{"pi", "--session", "rel/s.jsonl"}, ""},
		{nil, ""},
	}
	for _, tt := range tests {
		if got := Command(Agent, tt.argv, "", "allow_name"); got != tt.want {
			t.Errorf("Command(agent, %q) = %q, want %q", tt.argv, got, tt.want)
		}
	}
}

func TestProgramCommand(t *testing.T) {
	tests := []struct {
		mode config.ResumeMode
		name string
		args string
		want string
	}{
		{"allow_full", "nvim", "nvim src/app.lua", "nvim src/app.lua"},
		{"allow_full", "ssh", "ssh user@host -p 22", "ssh user@host -p 22"},
		{"allow_full", "nvim", "-nvim", "nvim"},
		{"allow_full", "nvim", "nvim 'a b'", "nvim"},
		{"allow_full", "nvim", `nvim "a"`, "nvim"},
		{"allow_full", "nvim", "nvim $HOME", "nvim"},
		{"allow_full", "nvim", "nvim a;b", "nvim"},
		{"allow_full", "nvim", "nvim a&", "nvim"},
		{"allow_full", "nvim", "nvim a|b", "nvim"},
		{"allow_full", "nvim", "nvim *.go", "nvim"},
		{"allow_full", "nvim", "nvim a\nb", "nvim"},
		{"allow_full", "nvim", "", "nvim"},
		{"allow_full", "make", "make test", ""},
		{"allow_name", "nvim", "nvim src/app.lua", "nvim"},
		{"allow_name", "make", "make test", ""},
		{"any_full", "make", "make test", "make test"},
		{"any_full", "make", "make a;b", "make"},
		{"any_full", "a;b", "a;b", ""},
	}
	for _, tt := range tests {
		if got := Command(Program, []string{tt.name}, tt.args, tt.mode); got != tt.want {
			t.Errorf("Command(program, %s, %q, %s) = %q, want %q", tt.name, tt.args, tt.mode, got, tt.want)
		}
	}
	if got := Command(Program, nil, "nvim x", "any_full"); got != "" {
		t.Errorf("Command(program, no name) = %q, want none", got)
	}
}

func TestShellCommand(t *testing.T) {
	for _, mode := range config.ResumeModes {
		if got := Command(Shell, []string{"zsh"}, "-zsh", config.ResumeMode(mode)); got != "" {
			t.Errorf("Command(shell, %s) = %q, want none", mode, got)
		}
	}
}

func TestQuote(t *testing.T) {
	tests := map[string]string{
		"/Users/me/My Files/s.jsonl": `'/Users/me/My Files/s.jsonl'`,
		"/Users/me/it's/s.jsonl":     `'/Users/me/it'\''s/s.jsonl'`,
	}
	for in, want := range tests {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Command(Agent, []string{"pi", "--session", "/a b/it's"}, "", ""); got != `pi --session '/a b/it'\''s'` {
		t.Errorf("pi with a space and a quote = %q", got)
	}
}
