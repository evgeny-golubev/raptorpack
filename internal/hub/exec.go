package hub

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

const (
	// endGrace is how long a stopped agent has to end, and how long the output
	// may stay open after the agent's end. A program that the agent left running
	// can hold it open for ever.
	endGrace = 2 * time.Second
	// lateSignal is how long after the agent's end we may still get a signal. A
	// closing pane can end the agent first, and the run counts as stopped then.
	lateSignal = 100 * time.Millisecond

	streamOption = "--claude-stream"

	// ExitNotFound is a shell's exit code for a command that it can't find.
	ExitNotFound = 127
)

// Exec is a run as `raptorpack hub-exec` gets it.
type Exec struct {
	Dir    string // where the run's files are: <ID>.md, <ID>.err and <ID>.exit
	ID     string
	Mode   Mode
	Folder string        // the agent's
	Limit  time.Duration // of a oneshot, in whole seconds, 0 for none
	Label  string        // what Rex shows with the run's state
	Stream bool          // the agent prints Claude's events, see Command.Argv
	Argv   []string
}

// Args is the command line that runs e, without the program.
func (e Exec) Args() []string {
	limit := strconv.Itoa(int(e.Limit / time.Second))
	args := []string{"hub-exec", e.Dir, e.ID, string(cmp.Or(e.Mode, Oneshot)), e.Folder, limit, e.Label}
	if e.Stream {
		args = append(args, streamOption)
	}
	return append(append(args, "--"), e.Argv...)
}

// ParseExec reads the arguments of `raptorpack hub-exec`.
func ParseExec(args []string) (Exec, error) {
	const before = 6 // the arguments that are always there
	var e Exec
	if len(args) < before {
		return e, errors.New("arguments are missing")
	}
	limit, err := strconv.Atoi(args[4])
	e = Exec{
		Dir: args[0], ID: args[1], Mode: Mode(args[2]), Folder: args[3],
		Limit: time.Duration(limit) * time.Second, Label: args[5],
	}
	rest := args[before:]
	if len(rest) > 0 && rest[0] == streamOption {
		e.Stream, rest = true, rest[1:]
	}
	switch {
	case len(rest) < 2 || rest[0] != "--" || rest[1] == "":
		return e, errors.New("the agent's command is missing")
	case err != nil || limit < 0:
		return e, fmt.Errorf("%q isn't a number of seconds", args[4])
	case !filepath.IsAbs(e.Dir) || !filepath.IsAbs(e.Folder):
		return e, errors.New("the folders must be full paths")
	case e.ID == "" || strings.HasPrefix(e.ID, ".") || strings.Contains(e.ID, "/"):
		return e, fmt.Errorf("%q can't be a run's ID", e.ID)
	case !slices.Contains([]Mode{Oneshot, Interactive, Partner}, e.Mode):
		return e, fmt.Errorf("unsupported mode: %s", e.Mode)
	}
	e.Argv = rest[1:]
	return e, nil
}

// Run runs the agent as a direct child, records how it ended, and returns the
// exit code. It needs a process and a process group of its own, as it changes the
// folder, and ends the whole group when the run is stopped.
//
// The agent stays in our process group, which the terminal sends Ctrl-C, a new
// window size and the hang-up to, and where Rex finds it.
func (e Exec) Run(stdin, stdout, stderr *os.File) int {
	signals := make(chan os.Signal, 32)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGTSTP, syscall.SIGCHLD)
	// Else the first write to a closed terminal would end us. The agent would
	// inherit an ignored signal, but not a caught one.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)

	agent, err := e.start(stdin, stdout, stderr)
	if err != nil {
		e.complain(stderr, err)
		return e.finish(stdout, startCode(err))
	}

	var limit, settled <-chan time.Time
	if e.Mode == Oneshot && e.Limit > 0 {
		limit = time.After(e.Limit)
	}
	var code int
	var saveErr error
	stopped := false
	stop := func(status Status, stopCode int, s syscall.Signal) (recorded bool) {
		stopped, code = true, stopCode
		// First of all, since Rex kills a closed pane a second after its SIGHUP.
		recorded = e.record(status, stopCode)
		_ = syscall.Kill(0, s)
		time.AfterFunc(endGrace, func() { _ = syscall.Kill(0, syscall.SIGKILL) })
		return recorded
	}
	for open := 2; ; { // the agent and its output
		select {
		case s := <-signals:
			switch s := s.(syscall.Signal); {
			case s == syscall.SIGCHLD:
				// No shell here would resume an agent that suspends itself.
				_ = syscall.Kill(0, syscall.SIGCONT)
			case s == syscall.SIGTSTP || stopped:
			case e.Mode != Oneshot && (s == syscall.SIGINT || s == syscall.SIGQUIT):
				// Typed for the agent, which may go on.
			default:
				stop(Stopped, 128+int(s), s)
			}
		case <-limit:
			if !stopped && stop(Timeout, 124, syscall.SIGTERM) {
				e.report(stdout, "error")
			}
		case agentCode := <-agent.ended:
			if !stopped {
				code = agentCode
			}
			time.AfterFunc(endGrace, agent.closeOutput)
			open--
		case saveErr = <-agent.saved:
			open--
		case <-settled:
			if stopped {
				if othersInGroup() {
					// They ignored the signal, and the SIGKILL of stop ends them and us.
					time.Sleep(endGrace)
				}
				return code
			}
			if code == 0 && saveErr != nil {
				e.complain(stderr, fmt.Errorf("the answer wasn't saved: %w", saveErr))
				code = 1
			}
			return e.finish(stdout, code)
		}
		if open == 0 && settled == nil {
			limit, settled = nil, time.After(lateSignal)
		}
	}
}

// running is a started agent. Each channel gets one value.
type running struct {
	ended  chan int   // its exit code
	saved  chan error // once the output has ended: why the answer wasn't saved
	output []io.Closer
}

func (r *running) closeOutput() {
	for _, pipe := range r.output {
		_ = pipe.Close()
	}
}

func (e Exec) start(stdin, stdout, stderr *os.File) (*running, error) {
	if err := os.MkdirAll(e.Dir, 0o700); err != nil {
		return nil, err
	}
	// The daemon takes the agent's folder from our process.
	if err := os.Chdir(e.Folder); err != nil {
		return nil, err
	}
	cmd := exec.Command(e.Argv[0], e.Argv[1:]...)
	cmd.Dir = e.Folder // for $PWD
	// With the token Rex would resume the agent without us.
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(v string) bool { return strings.HasPrefix(v, "OSC7577_TOKEN=") })
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr

	agent := &running{ended: make(chan int, 1), saved: make(chan error, 1)}
	save := func() error { return nil }
	if e.Mode == Oneshot {
		var err error
		if save, err = e.saveOutput(cmd, agent, stdout, stderr); err != nil {
			return nil, err
		}
		// An interactive agent reports its own state, and this would outlast every turn.
		e.report(stdout, "working")
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { agent.saved <- save() }()
	go func() {
		// cmd.Wait would close the output before all of it is read.
		state, err := cmd.Process.Wait()
		if err != nil {
			agent.ended <- 1
			return
		}
		agent.ended <- exitCode(state)
	}()
	return agent, nil
}

// saveOutput gives cmd pipes for its output. Once cmd has started, save shows and
// saves what comes, until the pipes end or are closed.
func (e Exec) saveOutput(cmd *exec.Cmd, agent *running, stdout, stderr *os.File) (save func() error, err error) {
	cmd.Stdout, cmd.Stderr = nil, nil
	out, outErr := cmd.StdoutPipe()
	errOut, errErr := cmd.StderrPipe()
	answer, answerErr := os.OpenFile(e.path(".md"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	messages, messagesErr := os.OpenFile(e.path(".err"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err := errors.Join(outErr, errErr, answerErr, messagesErr); err != nil {
		return nil, err
	}
	agent.output = []io.Closer{out, errOut}
	show := tee
	if e.Stream {
		show = showClaudeStream
	}
	return func() error {
		var messagesRead sync.WaitGroup
		messagesRead.Go(func() { _ = errors.Join(tee(untilClosed{errOut}, stderr, messages), messages.Close()) })
		err := show(untilClosed{out}, stdout, answer)
		messagesRead.Wait()
		return errors.Join(err, answer.Close())
	}, nil
}

// untilClosed is a pipe that just ends when we close it.
type untilClosed struct{ io.Reader }

func (u untilClosed) Read(p []byte) (int, error) {
	n, err := u.Reader.Read(p)
	if errors.Is(err, os.ErrClosed) {
		err = io.EOF
	}
	return n, err
}

// tee shows and saves output until it ends, as showClaudeStream does for Claude's
// events: what fails to show is ignored, and what fails to save is an error, but
// only at the end.
func tee(output io.Reader, pane io.Writer, file *os.File) error {
	var saveErr error
	buffer := make([]byte, 32<<10)
	for {
		n, err := output.Read(buffer)
		if _, failed := file.Write(buffer[:n]); saveErr == nil {
			saveErr = failed
		}
		_, _ = pane.Write(buffer[:n])
		if errors.Is(err, io.EOF) {
			return saveErr
		}
		if err != nil {
			return errors.Join(saveErr, err)
		}
	}
}

func (e Exec) path(extension string) string { return filepath.Join(e.Dir, e.ID+extension) }

// finish records how the agent ended by itself, and returns the code.
func (e Exec) finish(stdout *os.File, code int) int {
	status, state := Done, "done"
	if code != 0 {
		status, state = Failed, "error"
	}
	if e.record(status, code) {
		e.report(stdout, state)
	}
	return code
}

// record writes "<status> <exit code> <seconds since 1970>" to <ID>.exit, whole or
// not at all. The first record stays, and for any other it returns false.
func (e Exec) record(status Status, code int) bool {
	// Without a sync, which can take longer than Rex leaves us.
	temp := filepath.Join(e.Dir, "."+e.ID+".exit.tmp")
	defer func() { _ = os.Remove(temp) }()
	err := os.WriteFile(temp, fmt.Appendf(nil, "%s %d %d\n", status, code, time.Now().Unix()), 0o600)
	return err == nil && os.Link(temp, e.path(".exit")) == nil
}

// report tells Rex the run's state, in a record of its own beside the agent's.
func (e Exec) report(terminal *os.File, state string) {
	label := base64.StdEncoding.EncodeToString([]byte(e.Label))
	_, _ = fmt.Fprintf(terminal, "\x1b]7501;state=%s:id=hub:app=raptorpack:msg=%s\a", state, label)
}

// complain shows why a run failed, and adds it to <ID>.err, since the pane closes.
func (e Exec) complain(stderr *os.File, why error) {
	text := "raptorpack: " + ui.Clean(why.Error()) + "\n"
	_, _ = stderr.WriteString(text)
	file, err := os.OpenFile(e.path(".err"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = file.WriteString(text)
	_ = file.Close()
}

// startCode is a shell's exit code for a command that didn't start.
func startCode(err error) int {
	if _, ok := errors.AsType[*exec.Error](err); ok || errors.Is(err, exec.ErrNotFound) {
		return ExitNotFound
	}
	return 1
}

// othersInGroup tells whether a process other than us is left in our process group.
func othersInGroup() bool {
	const zombie = 5 // SZOMB of macOS, an ended process that waits for its parent
	group, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", syscall.Getpgrp())
	return err != nil || slices.ContainsFunc(group, func(p unix.KinfoProc) bool {
		return int(p.Proc.P_pid) != os.Getpid() && p.Proc.P_stat != zombie
	})
}

func exitCode(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}
