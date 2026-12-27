package cli

import (
	"context"
	"errors"
	"flag"
	"io"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// runMessage is for the Lua of the Dashboard, which has asked the user for the text, and of the
// sidecar's Prompts tab.
func runMessage(args []string, _ io.Reader, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("message", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(stderr, "Usage: raptorpack message --dashboard BLOCK|--sidecar BLOCK --agent BLOCK [--insert] -- TEXT\n")
	}
	dashboard, agent := flags.String("dashboard", "", ""), flags.String("agent", "", "")
	sidecar, insert := flags.String("sidecar", "", ""), flags.Bool("insert", false, "")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if (*dashboard == "") == (*sidecar == "") || *agent == "" || flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	return exitCode("message", sendMessage(*dashboard+*sidecar, wire.DashboardMessage{Block: *agent, Message: flags.Arg(0), Insert: *insert}), stderr)
}

func sendMessage(block string, message wire.DashboardMessage) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	c, err := talkDialAs(ctx, block, false)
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
