package cli

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/setup"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

func runDoctor(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack doctor [--json]\n") }
	asJSON := flags.Bool("json", false, "")
	wait := flags.Bool("wait", false, "") // for the palette's float
	if code, done := parseFlags(flags, args); done {
		return code
	}
	if *wait {
		defer func() {
			printf(stdout, "\nPress Enter to close")
			_, _ = stdin.Read(make([]byte, 1))
		}()
	}

	env, err := setupEnv()
	if err != nil {
		printf(stderr, "raptorpack doctor: %v\n", err)
		return 1
	}
	report := setup.Doctor(context.Background(), env, version)
	if *asJSON {
		out, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			printf(stderr, "raptorpack doctor: %v\n", err)
			return 1
		}
		printf(stdout, "%s\n", out)
	} else {
		printReport(stdout, report)
	}
	if len(report.Problems) > 0 {
		return 1
	}
	return 0
}

// setupEnv keeps the path that raptorpack was called by, which for Homebrew is
// a link that stays the same after an update.
func setupEnv() (setup.Env, error) {
	p, err := paths.New()
	if err != nil {
		return setup.Env{}, err
	}
	binary, err := os.Executable()
	if err != nil {
		return setup.Env{}, err
	}
	return setup.NewEnv(p, binary), nil
}

func printReport(w io.Writer, r setup.Report) {
	daemon := "not running"
	if r.Daemon.Error != "" {
		daemon = "doesn't answer"
	} else if r.Daemon.Running {
		daemon = r.Daemon.Version + " running"
	}
	rex := "not connected"
	if r.Rex.Connected {
		rex = strings.TrimSpace(r.Rex.Version + " connected")
	}
	printf(w, "RaptorPack  %s\nDaemon      %s\nRex         %s", r.Version, ui.Clean(daemon), ui.Clean(rex))
	if r.Rex.Revision != 0 {
		printf(w, ", API revision %d", r.Rex.Revision)
	}
	if r.Lua.Installed != "" {
		lua := r.Lua.Installed
		if r.Lua.Dev {
			lua += " from a checkout"
		}
		if r.Lua.Loaded != "" {
			lua += ", last started as " + r.Lua.Loaded
		}
		printf(w, "\nRex plugin  %s", ui.Clean(lua))
	}

	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	printf(table, "\n\nITEM\tSTATE\t\n")
	for _, it := range r.Items {
		state := string(it.State)
		if it.State == setup.Absent || it.State == setup.Unavailable {
			state = "not installed"
		}
		printf(table, "%s\t%s\t%s\n", it.Title, state, ui.Clean(it.Reason))
	}
	_ = table.Flush()
	printf(table, "\nAGENT\tVERSION\n")
	for _, a := range r.Agents {
		agentVersion := a.Version
		if !a.Installed {
			agentVersion = "not installed"
		} else if a.Error != "" {
			agentVersion = "unknown: " + a.Error
		}
		printf(table, "%s\t%s\n", a.Agent.Name(), ui.Clean(agentVersion))
	}
	_ = table.Flush()

	for _, hint := range r.Hints {
		printf(w, "\nNote: %s\n", ui.Clean(hint))
	}
	if len(r.Problems) == 0 {
		printf(w, "\nNothing is broken.\n")
	}
	for _, p := range r.Problems {
		printf(w, "\nProblem: %s\n    Fix: %s\n", ui.Clean(p.What), ui.Clean(p.Fix))
	}
}
