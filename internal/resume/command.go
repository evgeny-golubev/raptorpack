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

// AgentCommand is the text that brings an agent back, or "" when nothing should be
// typed. argv is its adapter's ResumeArgv, or its plain program name alone before it
// has a session.
func AgentCommand(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	words := make([]string, len(argv))
	for i, arg := range argv {
		switch {
		case agent.ValidID(arg) || flag.MatchString(arg):
			words[i] = arg
		case filepath.IsAbs(arg) && !strings.ContainsFunc(arg, isControl):
			words[i] = quote(arg)
		default:
			return ""
		}
	}
	return strings.Join(words, " ")
}

// ProgramCommand is the text that brings a program back, or "" when nothing should
// be typed. args is its command line from `ps -ww -o args=`.
func ProgramCommand(name, args string, mode config.ResumeMode) string {
	if !safeName.MatchString(name) {
		return ""
	}
	if mode != config.AnyFull && !slices.Contains(Programs, name) {
		return ""
	}
	if mode == config.AllowName {
		return name
	}
	line := strings.TrimPrefix(strings.TrimSpace(args), "-")
	if !safeLine.MatchString(line) {
		return name
	}
	return line
}

// quote puts s in single quotes for a POSIX shell.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }
