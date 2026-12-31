// Package cli holds raptorpack's commands, one file each.
package cli

import (
	"fmt"
	"io"

	buildversion "github.com/evgeny-golubev/raptorpack/internal/version"
)

var version = buildversion.String()

type command struct {
	name    string
	summary string
	run     func(args []string, stdin io.Reader, stdout, stderr io.Writer) int
}

func commands() []command {
	return []command{
		{"answer", "Answer a request: answer 42 \"text\"", runAnswer},
		{"ask", "Ask other agents: ask codex-1 \"text\", --wait 60 waits for the answers", runAsk},
		{"cancel", "Take a request back: cancel 42", runCancel},
		{"daemon", "Run the daemon, --replace takes over, --ensure starts one unless it runs; daemon stop ends it", runDaemon},
		{"dashboard", "Open or focus the Agent Dashboard: dashboard [--float|--tab] [--for BLOCK], dashboard close --block BLOCK", runDashboard},
		{"diff", "Open a file's diff beside a sidecar: diff --sidecar BLOCK --scope ID PATH", runDiff},
		{"doctor", "Check the installation and say how to fix it, --json for scripts", runDoctor},
		{"focus", "Go to an agent's pane: focus --agent BLOCK, --dashboard BLOCK closes that Dashboard float", runFocus},
		{"help", "Show this list", runHelp},
		{"hold", "Leave a request to the user: hold 42 \"why\"", runHold},
		{"hook", "Called by the agents' own hooks", runHook},
		{"hub", "Run other agents in this tab: hub run codex \"task\" --wait 600, hub read ID", runHub},
		{"pond", "Open or close the tab's crab pond: pond toggle", runPond},
		{"prompts", "Keep prompts to use again: prompts list, prompts add TITLE TEXT, prompts edit PROMPT --text TEXT, prompts delete PROMPT", runPrompts},
		{"read", "Show the newest messages, --thread t7 or --request 42 only those", runRead},
		{"routine", "Start saved prompts on a schedule or by hand: routine list, routine add NAME --agent codex --schedule \"0 9 * * 1-5\" -- \"task\"", runRoutine},
		{"say", "Add a note for the other agents, which wakes nobody: say \"text\"", runSay},
		{"select", "Show an agent's details in a sidecar without moving the focus: select --sidecar BLOCK --agent BLOCK", runSelect},
		{"settings", "Show or change a setting as JSON: settings list, settings get KEY, settings set KEY VALUE", runSettings},
		{"setup", "Install the Rex plugin, the agents' hooks and status lines, --dry-run only shows, --import copies the settings, tasks and chats of 1.x, --dev links a checkout's Lua", runSetup},
		{"sidecar", "Open or close the tab's sidecar: sidecar toggle, sidecar auto-show on|off", runSidecar},
		{"status", "Show the daemon, Rex and the agents, --json for scripts", runStatus},
		{"tasks", "Read or change the Tasks and Reminders tabs' tasks as JSON: tasks list, tasks add TEXT, tasks done --list ID TASK, tasks login, --reminders for Reminders", runTasks},
		{"uninstall", "Remove what setup installed, --purge also the settings and the state", runUninstall},
		{"update", "Install the latest release and refresh what setup installed, --check only says what's new", runUpdate},
		{"version", "Show the version", runVersion},
		{"wait", "Wait for the answers to requests: wait 42, wait t7", runWait},
		{"who", "List the tab's agents and say which one you are", runWho},
	}
}

// hidden are the commands that help doesn't list.
func hidden() []command {
	return []command{
		{"hook-test", "Give a pane's agent a text through its hooks", runHookTest},
		{"hub-exec", "Run a Hub agent in its pane", runHubExec},
		{"message", "Type the user's message or prompt into an agent's pane", runMessage},
		{"question", "Show or answer a question that Claude asks the user", runQuestion},
		{"statusline", "Called by the agents' own status lines", runStatusline},
	}
}

// Main runs the command that args names and returns the exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		return runHelp(nil, stdin, stdout, stderr)
	}
	for _, c := range append(commands(), hidden()...) {
		if c.name == args[0] {
			return c.run(args[1:], stdin, stdout, stderr)
		}
	}
	printf(stderr, "raptorpack: unknown command %q, see raptorpack help\n", args[0])
	return 2
}

func runHelp(_ []string, _ io.Reader, stdout, _ io.Writer) int {
	printf(stdout, "Usage: raptorpack <command> [arguments]\n\nCommands:\n")
	for _, c := range commands() {
		printf(stdout, "  %-10s %s\n", c.name, c.summary)
	}
	return 0
}

func runVersion(_ []string, _ io.Reader, stdout, _ io.Writer) int {
	printf(stdout, "raptorpack %s\n", version)
	return 0
}

func printf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
