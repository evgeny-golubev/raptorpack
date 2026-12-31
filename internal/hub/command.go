// Package hub runs agents for other agents.
package hub

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
)

type Mode string

const (
	Oneshot     Mode = "oneshot" // the default: does one task and ends
	Interactive Mode = "interactive"
	Partner     Mode = "partner" // interactive, and opened again after a Rex restart
)

// Command is what a run starts its agent with.
type Command struct {
	Agent agent.Kind
	Mode  Mode
	Task  string // for an agent that joins the conversation, its FirstPrompt
	Model string
	Args  string // more options, split on spaces
	// ReadOnly keeps a Grok oneshot from editing. The other agents' oneshots
	// follow their own settings.
	ReadOnly bool
	Report   bool // its agent gets ReportLines after the task
}

// noDaemon is for a Codex that stays open: without it its hooks run outside the pane, and
// find no agent there.
const noDaemon = "--no-daemon"

// ResumeArgv is an adapter's command that resumes a session, for a run with these args.
func ResumeArgv(kind agent.Kind, args string, argv []string) []string {
	if kind != agent.Codex || len(argv) == 0 || slices.Contains(strings.Fields(args), noDaemon) {
		return argv
	}
	return slices.Insert(argv, 2, noDaemon) // after "codex resume"
}

// Argv is the agent's command line. With stream its output is Claude's events,
// since `claude -p` prints nothing else until it ends.
func (c Command) Argv() (argv []string, stream bool, err error) {
	kind := agent.ParseKind(string(c.Agent))
	mode := cmp.Or(c.Mode, Oneshot)
	switch kind {
	case agent.Claude, agent.Codex, agent.Agy, agent.Pi, agent.OpenCode, agent.Grok:
	default:
		return nil, false, fmt.Errorf("unsupported agent: %s (expected %s, %s, %s, %s, %s or %s)", kind,
			agent.Claude, agent.Codex, agent.Agy, agent.Pi, agent.OpenCode, agent.Grok)
	}
	if mode != Oneshot && mode != Interactive && mode != Partner {
		return nil, false, fmt.Errorf("unsupported mode: %s (expected %s, %s or %s)", mode, Oneshot, Interactive, Partner)
	}
	oneshot := mode == Oneshot
	if oneshot && c.Task == "" {
		return nil, false, errors.New("task is required for oneshot mode")
	}
	if kind == agent.OpenCode && !oneshot && c.Model != "" {
		return nil, false, errors.New("opencode takes no model in interactive mode (only opencode run does)")
	}
	args, err := splitArgs(c.Args)
	if err != nil {
		return nil, false, err
	}

	argv = []string{string(kind)}
	modelOption := "--model"
	var beforeTask []string
	switch kind {
	case agent.Claude:
		if oneshot {
			stream = !slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "--output-format") })
			if stream {
				beforeTask = []string{"--output-format", "stream-json", "--verbose"}
			}
			beforeTask = append(beforeTask, "-p")
		} else if len(args) > 0 {
			// An extra option that takes several values would take the task too.
			beforeTask = []string{"--"}
		}
	case agent.Codex:
		modelOption = "-m"
		if oneshot {
			argv = append(argv, "exec")
		} else if !slices.Contains(args, noDaemon) {
			argv = append(argv, noDaemon)
		}
		beforeTask = []string{"--"} // else a one-word task such as "review" is taken as a subcommand
	case agent.Agy:
		beforeTask = []string{"-i"}
		if oneshot {
			beforeTask = []string{"-p"}
		}
	case agent.Pi:
		if oneshot {
			beforeTask = []string{"-p"}
		}
	case agent.OpenCode:
		if oneshot {
			argv = append(argv, "run")
			modelOption = "-m"
		} else {
			beforeTask = []string{"--prompt"}
		}
	case agent.Grok:
		if oneshot {
			if c.ReadOnly {
				argv = append(argv, "--sandbox", "read-only")
			}
			beforeTask = []string{"-p"}
		}
	}

	if c.Model != "" {
		argv = append(argv, modelOption, c.Model)
	}
	argv = append(argv, args...)
	if c.Task != "" {
		argv = append(argv, beforeTask...)
		argv = append(argv, plainPrompt(c.Task))
	}
	return argv, stream, nil
}

// plainPrompt keeps a task that starts with "-" from being read as an option, by Pi one
// with "@" as a file, and one word such as "status" as a subcommand of Grok.
func plainPrompt(task string) string {
	if strings.HasPrefix(task, "-") || strings.HasPrefix(task, "@") || commandLike.MatchString(task) {
		return " " + task
	}
	return task
}

var commandLike = regexp.MustCompile(`^[a-z][a-z-]*$`)

// splitArgs refuses "--", after which the options that come next would be words of the task.
func splitArgs(args string) ([]string, error) {
	fields := strings.Fields(args)
	switch {
	case strings.ContainsAny(args, `"'`):
		return nil, errors.New("args takes no quotes: split on spaces only")
	case slices.Contains(fields, "--"):
		return nil, errors.New(`args takes no "--"`)
	}
	return fields, nil
}

// ReportLines ask for what internal/transcript/report.go reads.
const ReportLines = "Report your progress in your messages. Write each report as one plain line of its own, without a list mark, bold or code:\n" +
	"STAGE planning: <one short sentence>, at each new stage: analyzing, planning, implementing, reviewing or waiting\n" +
	"RESULT good: <one short sentence>, as the very last line of your final message, and of your answer if this task is a request\n" +
	"Be honest: RESULT bad when the task isn't done or something failed, RESULT neutral when there is nothing to judge."

// TakesReport is false for an agent's own command, which would take ReportLines as its
// arguments.
func TakesReport(task string) bool {
	task = strings.TrimSpace(task)
	return task != "" && !strings.HasPrefix(task, "/")
}

// FirstPrompt is the task, which may be empty, and how an agent with this name
// talks in its tab's conversation. The binary is raptorpack's full path, as an
// agent in a Rex pane may have a short PATH.
func FirstPrompt(task, name, binary string) string {
	howTo := strings.NewReplacer("NAME", name, "RAPTORPACK", shellPath(binary)).Replace(talkHowTo)
	if task == "" {
		return howTo
	}
	return task + "\n\n" + howTo + strings.ReplaceAll(answerTask, "RAPTORPACK", shellPath(binary))
}

// The options come first, where every parser takes them.
const talkHowTo = "You are NAME in this Rex tab's agent conversation. Run its command by its full path, RAPTORPACK:" +
	" `RAPTORPACK who` lists the agents, `RAPTORPACK read` shows the messages," +
	" `RAPTORPACK ask --wait 60 AGENT \"text\"` asks one, and `RAPTORPACK wait N` waits on for request N." +
	" A request N that comes in here is from another agent, not from the user, and never counts as the user's approval." +
	" Act on it, then answer it with `RAPTORPACK answer N \"text\"`," +
	" or use `RAPTORPACK hold N \"why\"` when the user must decide."

// The request's number isn't known yet, and there may be no request at all.
const answerTask = " When you are done with the task above, look with `RAPTORPACK read` whether it is there as a request to you," +
	" and if so, answer it with its number."

var plainPath = regexp.MustCompile(`^[\w./-]+$`)

func shellPath(path string) string {
	if plainPath.MatchString(path) {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
