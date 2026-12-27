package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/plugins/prompts"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	promptsHelp = `Usage: raptorpack prompts list [--json]
       raptorpack prompts show PROMPT [--json]
       raptorpack prompts add TITLE TEXT
       raptorpack prompts edit PROMPT [--title TITLE] [--text TEXT]
       raptorpack prompts delete PROMPT
       raptorpack prompts copy PROMPT

PROMPT is an ID from the list, or the title. A TEXT of - is read from standard input.
They are kept in a database, or in the folder Prompts of Apple Notes after
` + "`raptorpack settings set prompts.storage notes`" + `.
`
	// The sidecar waits 10 seconds for a command.
	promptsLimit = 8 * time.Second

	realPbcopy = "/usr/bin/pbcopy"
)

// pbcopy takes the clipboard's new text. Tests point it at a stub.
var pbcopy = realPbcopy

type promptsCall struct {
	ctx    context.Context
	kept   *prompts.Prompts
	stdin  io.Reader
	stdout io.Writer

	json, cached, refresh, force bool
	title, text                  *string // nil when not given
	block                        string
}

func runPrompts(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	usage := func() int {
		printf(stderr, "%s", promptsHelp)
		return 2
	}
	if len(args) == 0 {
		return usage()
	}
	c := &promptsCall{stdin: stdin, stdout: stdout}
	flags := flag.NewFlagSet("prompts", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&c.json, "json", false, "")
	flags.BoolVar(&c.cached, "cached", false, "")
	flags.BoolVar(&c.refresh, "refresh", false, "")
	flags.BoolVar(&c.force, "force", false, "")
	flags.StringVar(&c.block, "block", "", "")
	flags.Func("title", "", func(value string) error { c.title = &value; return nil })
	flags.Func("text", "", func(value string) error { c.text = &value; return nil })
	rest, err := mixedArgs(flags, args[1:])
	verbs := map[string]struct {
		least, most int
		run         func(args []string) error
	}{
		"list": {0, 0, c.list}, "show": {1, 1, c.show}, "add": {2, 2, c.add}, "edit": {1, 1, c.edit},
		"delete": {1, 1, c.delete}, "copy": {1, 1, c.copy},
		"refresh": {0, 0, c.refreshNow}, "ask": {1, 2, c.ask}, // for list --cached and the sidecar
	}
	verb, known := verbs[args[0]]
	switch {
	case args[0] == "--help" || args[0] == "-h" || errors.Is(err, flag.ErrHelp):
		printf(stdout, "%s", promptsHelp)
		return 0
	case err != nil:
		printf(stderr, "raptorpack prompts: %s\n", ui.Clean(err.Error()))
		return usage()
	case !known || len(rest) < verb.least || len(rest) > verb.most:
		return usage()
	}
	p, err := paths.New()
	if err == nil {
		var settings config.Config
		if settings, err = config.Load(p.Settings()); err == nil {
			c.kept = prompts.New(settings.Prompts.Storage, p.PluginData("prompts"))
			limit := promptsLimit
			if args[0] == "refresh" {
				limit = prompts.RefreshLimit
			}
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			c.ctx = ctx
			err = verb.run(rest)
		}
	}
	return exitCode("prompts "+args[0], err, stderr)
}

// mixedArgs takes flags before and after the other arguments, up to a --.
func mixedArgs(flags *flag.FlagSet, args []string) (rest []string, err error) {
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		left := flags.Args()
		if len(left) == 0 {
			return rest, nil
		}
		if at := len(args) - len(left); at > 0 && args[at-1] == "--" {
			return append(rest, left...), nil
		}
		rest, args = append(rest, left[0]), left[1:]
	}
}

func (c *promptsCall) list([]string) error {
	if !c.cached {
		v, err := c.kept.List(c.ctx)
		if err != nil {
			return err
		}
		return c.print(v)
	}
	v, due, err := c.kept.Saved(c.ctx)
	if err != nil {
		return err
	}
	if due || c.refresh {
		args := []string{"prompts", "refresh"}
		if c.refresh {
			args = append(args, "--force")
		}
		if err := startDetached(args, nil); err != nil {
			return fmt.Errorf("start the refresh: %w", err)
		}
	}
	return c.print(v)
}

func (c *promptsCall) print(v prompts.View) error {
	if c.json {
		return json.NewEncoder(c.stdout).Encode(v)
	}
	if len(v.Prompts) == 0 {
		printf(c.stdout, "There are no prompts yet.\n")
	}
	for _, p := range v.Prompts {
		printf(c.stdout, "%s  %s\n", ui.Clean(p.ID), ui.Clean(p.Title))
	}
	return nil
}

func (c *promptsCall) find(name string) (prompts.Prompt, error) {
	v, err := c.kept.List(c.ctx)
	if err != nil {
		return prompts.Prompt{}, err
	}
	return v.Find(name)
}

func (c *promptsCall) show(args []string) error {
	p, err := c.find(args[0])
	if err != nil {
		return err
	}
	if c.json {
		return json.NewEncoder(c.stdout).Encode(p)
	}
	printf(c.stdout, "%s\n", ui.Visible(p.Text))
	return nil
}

func (c *promptsCall) words(text string) (string, error) {
	if text != "-" {
		return text, nil
	}
	data, err := io.ReadAll(io.LimitReader(c.stdin, prompts.MaxText+1))
	return string(data), err
}

func (c *promptsCall) add(args []string) error {
	text, err := c.words(args[1])
	if err != nil {
		return err
	}
	return c.kept.Add(c.ctx, args[0], text)
}

func (c *promptsCall) edit(args []string) error {
	if c.title == nil && c.text == nil {
		return errors.New("say what to change with --title or --text")
	}
	p, err := c.find(args[0])
	if err != nil {
		return err
	}
	if c.title != nil {
		p.Title = *c.title
	}
	if c.text != nil {
		if p.Text, err = c.words(*c.text); err != nil {
			return err
		}
	}
	return c.kept.Edit(c.ctx, p)
}

// delete prints the prompts that are left with --json, for the sidecar.
func (c *promptsCall) delete(args []string) error {
	v, _, err := c.kept.Saved(c.ctx)
	if err != nil {
		return err
	}
	p, err := v.Find(args[0])
	if err != nil || p.ID != args[0] { // a title may have moved to another note since
		if p, err = c.find(args[0]); err != nil {
			return err
		}
	}
	if err := c.kept.Delete(c.ctx, p.ID); err != nil || !c.json {
		return err
	}
	if v, _, err = c.kept.Saved(c.ctx); err != nil {
		return err
	}
	return c.print(v)
}

func (c *promptsCall) copy(args []string) error {
	v, _, err := c.kept.Saved(c.ctx)
	if err != nil {
		return err
	}
	p, err := v.Find(args[0])
	if err != nil {
		return err
	}
	if pbcopy == realPbcopy && testing.Testing() {
		return errors.New("a test would change the real clipboard; set its stub")
	}
	cmd := exec.CommandContext(c.ctx, pbcopy)
	cmd.Env = []string{"LC_ALL=en_US.UTF-8"} // else pbcopy garbles what isn't ASCII
	cmd.Stdin = strings.NewReader(p.Text)
	return cmd.Run()
}

func (c *promptsCall) refreshNow([]string) error { return c.kept.Refresh(c.ctx, c.force) }

// ask opens the float that adds or edits a prompt.
func (c *promptsCall) ask(args []string) error {
	p := wire.RoutineAsk{Action: args[0] + "-prompt"}
	switch {
	case args[0] == "add" && len(args) == 1:
	case args[0] == "edit" && len(args) == 2 && c.title != nil:
		p.Name, p.Title = args[1], *c.title
	default:
		return errors.New("say add, or edit with a prompt's ID and --title")
	}
	client, err := talkDialAs(c.ctx, c.block, true)
	if err != nil {
		return readable(err)
	}
	defer client.Close()
	return client.Call(c.ctx, wire.MethodRoutineAsk, p, nil)
}
