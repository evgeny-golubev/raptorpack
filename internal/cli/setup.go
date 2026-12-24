package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/daemon"
	"github.com/evgeny-golubev/raptorpack/internal/setup"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

func runSetup(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(stderr, "Usage: raptorpack setup [--yes] [--dry-run] [--only id,…] [--import] [--dev]\n")
	}
	var o setup.SetupOptions
	flags.BoolVar(&o.Yes, "yes", false, "")
	flags.BoolVar(&o.DryRun, "dry-run", false, "")
	flags.BoolVar(&o.Import, "import", false, "")
	flags.BoolVar(&o.Dev, "dev", false, "")
	// An empty list is an unknown ID, and not every item.
	flags.Func("only", "", func(ids string) error {
		o.Only = append(o.Only, strings.Split(ids, ",")...)
		return nil
	})
	if code, done := parseInstall(flags, args, stdin, stderr, &o.Yes, &o.DryRun); done {
		return code
	}
	env, err := setupEnv()
	if err == nil {
		ctx := context.Background()
		o.StopDaemon = func() (func(), bool, error) {
			lock, ran, err := daemon.StopAndHold(ctx, env.Paths)
			if err != nil {
				return nil, ran, err
			}
			return func() { _ = lock.Close() }, ran, nil
		}
		o.StartDaemon = func() error { return startDaemon(ctx, env.Paths.Socket()) }
		o.ReplaceDaemon = func() (bool, error) { return replaceDaemon(ctx, env.Paths) }
		err = setup.Setup(env, o, stdin, stdout)
	}
	return exitCode("setup", err, stderr)
}

func runUninstall(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { printf(stderr, "Usage: raptorpack uninstall [--yes] [--purge]\n") }
	var o setup.UninstallOptions
	flags.BoolVar(&o.Yes, "yes", false, "")
	flags.BoolVar(&o.Purge, "purge", false, "")
	if code, done := parseInstall(flags, args, stdin, stderr, &o.Yes); done {
		return code
	}
	env, err := setupEnv()
	if err == nil {
		stop := func() (func(), error) { return daemon.StopForUninstall(context.Background(), env.Paths) }
		err = setup.Uninstall(env, o, stop, stdin, stdout)
	}
	return exitCode("uninstall", err, stderr)
}

// parseInstall is done when the arguments are wrong, or when there is nobody to
// ask and none of the silent flags is set.
func parseInstall(flags *flag.FlagSet, args []string, stdin io.Reader, stderr io.Writer, silent ...*bool) (code int, done bool) {
	if code, done := parseFlags(flags, args); done {
		return code, true
	}
	for _, set := range silent {
		if *set {
			return 0, false
		}
	}
	if isTerminal(stdin) {
		return 0, false
	}
	hint := "run it in a terminal, or use --yes to go on without questions"
	if flags.Name() == "setup" {
		hint += ", or --dry-run to only see the changes"
	}
	printf(stderr, "raptorpack %s: it can't ask here: %s\n", flags.Name(), hint)
	return 2, true
}

// parseFlags is done when the arguments are wrong or only ask for help.
func parseFlags(flags *flag.FlagSet, args []string) (code int, done bool) {
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0, true
	} else if err != nil {
		return 2, true
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return 2, true
	}
	return 0, false
}

func exitCode(name string, err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	for line := range strings.SplitSeq(strings.TrimSpace(err.Error()), "\n") {
		printf(stderr, "raptorpack %s: %s\n", name, ui.Clean(line))
	}
	if errors.Is(err, setup.ErrUnknownItem) || errors.Is(err, setup.ErrNoCheckout) {
		return 2
	}
	return 1
}

func isTerminal(r io.Reader) bool {
	file, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	// Agents run commands with /dev/null, which is a device too.
	null, err := os.Stat(os.DevNull)
	return err == nil && !os.SameFile(info, null)
}
