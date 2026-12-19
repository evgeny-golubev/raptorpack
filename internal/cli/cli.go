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
		{"daemon", "Run the daemon, --replace takes over; daemon stop ends it", runDaemon},
		{"dashboard", "Show every agent in Rex where dashboard.open says, --float or --tab, --for <block> on that pane's tab", runDashboard},
		{"doctor", "Check the installation and say how to fix it, --json for scripts", runDoctor},
		{"help", "Show this list", runHelp},
		{"hold", "Leave a request to the user: hold 42 \"why\"", runHold},
		{"hook", "Called by the agents' own hooks", runHook},
		{"hub", "Run other agents in this tab: hub run codex \"task\" --wait 600, hub read ID", runHub},
		{"pane", "Draw one of our panes: pane session, pane dashboard, pane settings, pane plugin <name>", runPane},
		{"plugin", "Turn plugins on and off, install and remove them, or call their actions: plugin list, plugin call tasks list", runPlugin},
		{"read", "Show the newest messages, --thread t7 or --request 42 only those", runRead},
		{"say", "Add a note for the other agents, which wakes nobody: say \"text\"", runSay},
		{"settings", "Open the settings in a float over the tab", runSettings},
		{"setup", "Install the Rex plugin, the agents' hooks and status lines, --dry-run only shows, --import copies 1.x's settings, tasks and chats", runSetup},
		{"sidecar", "Open or close the tab's sidecar: sidecar toggle, sidecar auto-show on|off", runSidecar},
		{"status", "Show the daemon, Rex and the agents, --json for scripts", runStatus},
		{"strip", "Open or close a pane plugin's strip in the tab: strip toggle [<plugin>] (pond by default), strip auto-show on|off", runStrip},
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
		{"diff", "Show a diff in a float", runDiff},
		{"hook-test", "Give a pane's agent a text through its hooks", runHookTest},
		{"hub-exec", "Run a Hub agent in its pane", runHubExec},
		{"install-leaf", "Open view --install-leaf in a float", runInstallLeaf},
		{"plugin-run", "Run a built-in plugin for the daemon", runPluginRun},
		{"statusline", "Called by the agents' own status lines", runStatusline},
		{"view", "Show a file in a float", runView},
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
