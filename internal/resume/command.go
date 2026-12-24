package resume

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/config"
)

// Programs come back in allow_full and allow_name modes; any_full brings back
// any program. 1.x's default list.
var Programs = []string{
	"nvim", "vim", "vi", "nano", "less", "man", "htop", "btop", "top",
	"watch", "lazygit", "tig", "k9s", "ssh",
}

// ps drops the quoting, so a command line with shell syntax in it could run
// differently when typed back: `ssh h 'a && b'` would run b here.
var (
	safeLine = regexp.MustCompile(`^[A-Za-z0-9 \-._/:=@,+%~]+$`)
	safeName = regexp.MustCompile(`^[A-Za-z0-9\-._+]+$`)
	flag     = regexp.MustCompile(`^--?[A-Za-z][A-Za-z0-9-]*$`)
)

// Command is the text that brings a pane back, or "" when nothing should be
// typed. For an agent, argv is its adapter's ResumeArgv, or its plain program
// name alone before it has a session. For a program, argv is its name alone
// and args its command line from `ps -ww -o args=`.
func Command(kind Kind, argv []string, args string, mode config.ResumeMode) string {
	switch kind {
	case Agent:
		return agentCommand(argv)
	case Program:
		if len(argv) == 0 {
			return ""
		}
		return programCommand(argv[0], args, mode)
	}
	return ""
}

func agentCommand(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	words := make([]string, len(argv))
	for i, arg := range argv {
		switch {
		case agent.ValidID(arg) || flag.MatchString(arg):
			words[i] = arg
		case filepath.IsAbs(arg) && !strings.ContainsFunc(arg, isControl):
			words[i] = Quote(arg)
		default:
			return ""
		}
	}
	return strings.Join(words, " ")
}

func programCommand(name, args string, mode config.ResumeMode) string {
	if !safeName.MatchString(name) {
		return ""
	}
	if mode != "any_full" && !slices.Contains(Programs, name) {
		return ""
	}
	if mode == "allow_name" {
		return name
	}
	line := strings.TrimPrefix(strings.TrimSpace(args), "-")
	if !safeLine.MatchString(line) {
		return name
	}
	return line
}

// Quote puts s in single quotes for a POSIX shell.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }
