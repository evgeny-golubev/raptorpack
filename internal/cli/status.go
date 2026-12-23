package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const callTimeout = 5 * time.Second // of a call to the daemon

func runStatus(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack status [--json]\n") }
	asJSON := flags.Bool("json", false, "")
	if code, done := parseFlags(flags, args); done {
		return code
	}

	raw, err := fetchStatus()
	var status wire.Status
	if err == nil {
		err = json.Unmarshal(raw, &status)
	}
	if errors.Is(err, wire.ErrNotRunning) {
		err = wire.ErrNotRunning // without the socket's path
	}
	if err != nil {
		printf(stderr, "raptorpack status: %v\n", err)
		return 1
	}
	if *asJSON {
		var out bytes.Buffer
		_ = json.Indent(&out, raw, "", "  ") // it was decoded above
		printf(stdout, "%s\n", out.Bytes())
		return 0
	}
	printStatus(stdout, status)
	return 0
}

func fetchStatus() (json.RawMessage, error) {
	p, err := paths.New()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Role: "status"})
	if err != nil {
		return nil, err
	}
	defer c.Close()
	var raw json.RawMessage
	err = c.Call(ctx, wire.MethodStatus, wire.StatusAsk{OwnStates: true}, &raw)
	return raw, err
}

// callDaemon makes one call to the daemon as role, with no reply.
func callDaemon(role, method string, params any) error {
	return callDaemonWithin(callTimeout, role, method, params)
}

func callDaemonWithin(limit time.Duration, role, method string, params any) error {
	p, err := paths.New()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c, err := wire.Dial(ctx, p.Socket(), wire.Hello{Version: version, Role: role})
	if _, ok := errors.AsType[*wire.VersionError](err); ok {
		return fmt.Errorf("%w. Run raptorpack daemon --replace", err)
	}
	if errors.Is(err, wire.ErrNotRunning) {
		return wire.ErrNotRunning // without the socket's path
	}
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Call(ctx, method, params, nil)
}

func printStatus(w io.Writer, s wire.Status) {
	printf(w, "Daemon  %s\n", s.Version)
	connection := "connected"
	if !s.Rex.Connected {
		connection = "not connected"
		if s.Rex.Error != "" {
			connection += ": " + s.Rex.Error
		}
	}
	printf(w, "Rex     %s\n\n", ui.Clean(strings.TrimSpace(s.Rex.Version+" "+connection)))
	if len(s.Agents) == 0 {
		printf(w, "No agents\n")
		return
	}
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	printf(table, "AGENT\tSTATE\tSESSION\tTAB\tPANE\tPID\tSTARTED\tLAST HOOK\tFOLDER\tTITLE\n")
	for _, a := range s.Agents {
		pid, started, hook, pane := "", "", "", a.BlockID
		if a.PID != 0 {
			pid = strconv.Itoa(a.PID)
		}
		if a.Started != 0 {
			started = time.Unix(a.Started, 0).Format("01-02 15:04")
		}
		if a.HookEvent != "" {
			hook = time.Unix(a.HookAt, 0).Format("01-02 15:04:05") + " " + a.HookEvent
		}
		if a.Label != "" {
			pane += " " + a.Label
		}
		if a.Focused {
			pane += " *"
		}
		cells := []string{agent.Kind(a.Agent).Name(), a.State, a.Session, a.Tab, pane, pid, started, hook, a.Folder, a.Title}
		for i := range cells {
			if cells[i] = ui.Clean(cells[i]); cells[i] == "" {
				cells[i] = "-"
			}
		}
		printf(table, "%s\n", strings.Join(cells, "\t"))
	}
	_ = table.Flush()
	printf(w, "\n* has its session's focus\n")
}
