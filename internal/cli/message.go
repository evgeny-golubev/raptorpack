package cli

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// runMessage is for the Dashboard's Lua, which has asked the user for the text.
func runMessage(args []string, _ io.Reader, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("message", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack message --dashboard BLOCK --agent BLOCK -- TEXT\n") }
	dashboard, agent := flags.String("dashboard", "", ""), flags.String("agent", "", "")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if *dashboard == "" || *agent == "" || flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	return exitCode("message", sendMessage(*dashboard, wire.DashboardMessage{Block: *agent, Message: flags.Arg(0)}), stderr)
}

func sendMessage(dashboard string, message wire.DashboardMessage) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	c, err := talkDialAs(ctx, dashboard, false)
	if err != nil {
		return readable(err)
	}
	defer c.Close()
	err = c.Call(ctx, wire.MethodDashboardMessage, message, nil)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, wire.ErrGone) {
		return errors.New("the RaptorPack daemon gave no answer, so look at the agent before you send this again")
	}
	return err
}
