package prompts

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/hub"
)

//go:embed notes.js
var notesScript string

// osascript runs notesScript. Tests point it at a stub.
var osascript = realOsascript

const (
	realOsascript = "/usr/bin/osascript"

	notesFile = "notes.json" // the prompts as Notes last had them
	notesLock = "notes.lock" // held while the script runs. A refresh sets its time

	// RefreshLimit leaves the user time to answer macOS, which asks once whether Notes
	// may be controlled.
	RefreshLimit = 3 * time.Minute

	refreshAge = time.Minute
)

var (
	errAccess  = errors.New("macOS doesn't allow it to use Notes. Allow it in System Settings > Privacy & Security > Automation")
	errNoReply = errors.New("the Notes app gave no answer. macOS may be asking you for access to it. Look into Notes before you try again")
	errClosed  = errors.New("the Notes app isn't open")
)

// notes is the folder Prompts in Apple Notes.
type notes struct{ folder string }

func (n notes) list(ctx context.Context) ([]Prompt, error) { return n.run(ctx, "list") }

func (n notes) add(ctx context.Context, title, text string) error {
	_, err := n.run(ctx, "add", title, text)
	return err
}

func (n notes) edit(ctx context.Context, p Prompt) error {
	_, err := n.run(ctx, "edit", p.ID, p.Title, p.Text)
	return err
}

func (n notes) remove(ctx context.Context, id string) error {
	_, err := n.run(ctx, "delete", id)
	return err
}

// run saves the prompts that the script gives. One script runs at a time, so an older
// list never replaces a newer one.
func (n notes) run(ctx context.Context, args ...string) ([]Prompt, error) {
	lock, err := n.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	return n.script(ctx, args...)
}

func (n notes) script(ctx context.Context, args ...string) ([]Prompt, error) {
	if osascript == realOsascript && testing.Testing() {
		return nil, errors.New("a test would reach the real Notes; set its stub")
	}
	cmd := exec.CommandContext(ctx, osascript, append([]string{"-l", "JavaScript", "-"}, args...)...)
	cmd.Stdin = strings.NewReader(notesScript)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, errNoReply
	}
	if err != nil {
		if failed, ok := errors.AsType[*exec.ExitError](err); ok {
			err = errors.New(strings.TrimSpace(string(failed.Stderr)))
		}
		return nil, fmt.Errorf("osascript: %w", err)
	}
	var answer struct {
		Prompts []Prompt
		Error   string
		Access  bool
		Closed  bool
	}
	switch err := json.Unmarshal(out, &answer); {
	case err != nil:
		return nil, fmt.Errorf("an unreadable answer about Notes: %w", err)
	case answer.Access:
		return nil, errAccess
	case answer.Error != "":
		return nil, errors.New(answer.Error)
	case answer.Closed:
		return nil, errClosed
	}
	for i, p := range answer.Prompts {
		answer.Prompts[i].Title, answer.Prompts[i].Text = hub.Plain(p.Title), hub.Plain(p.Text)
	}
	return answer.Prompts, n.save(View{Storage: config.Notes, Prompts: answer.Prompts})
}

func (n notes) lock(ctx context.Context) (*os.File, error) {
	for {
		lock, err := n.tryLock()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return lock, err
		}
		select {
		case <-ctx.Done():
			return nil, errNoReply
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (n notes) tryLock() (*os.File, error) {
	if err := os.MkdirAll(n.folder, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(n.folder, notesLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}

func (n notes) save(v View) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return files.Replace(filepath.Join(n.folder, notesFile), data)
}

// saved gives no prompts and false before the first refresh.
func (n notes) saved() (v View, ok bool, err error) {
	data, err := os.ReadFile(filepath.Join(n.folder, notesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return View{Storage: config.Notes}, false, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &v)
	}
	return v, err == nil, err
}

// Saved never waits for Notes: it gives the prompts as they were read last, and tells
// whether a Refresh is due. The database is read at once and needs none.
func (p *Prompts) Saved(ctx context.Context) (v View, due bool, err error) {
	if p.storage != config.Notes {
		v, err = p.List(ctx)
		return v, false, err
	}
	n := notes{p.folder}
	saved, ok, err := n.saved()
	if err != nil {
		return View{}, false, err
	}
	v = p.view(saved.Prompts)
	v.Problem, v.Loading = saved.Problem, !ok
	return v, older(filepath.Join(n.folder, notesFile)) && older(filepath.Join(n.folder, notesLock)), nil
}

func older(path string) bool {
	info, err := os.Stat(path)
	return err != nil || time.Since(info.ModTime()) >= refreshAge
}

// Refresh reads Notes again and saves the prompts, or what went wrong beside the old
// ones. Without force it leaves Notes closed. It does nothing while a script runs.
func (p *Prompts) Refresh(ctx context.Context, force bool) error {
	if p.storage != config.Notes {
		return nil
	}
	n := notes{p.folder}
	lock, err := n.tryLock()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	} else if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	now := time.Now()
	if err := os.Chtimes(lock.Name(), now, now); err != nil {
		return err
	}
	saved, ok, err := n.saved()
	if err != nil {
		return err
	}
	args := []string{"list"}
	if !force && ok && saved.Problem == "" {
		args = append(args, "--if-running")
	}
	_, err = n.script(ctx, args...)
	if err == nil || errors.Is(err, errClosed) {
		return nil
	}
	saved.Problem = err.Error()
	return errors.Join(err, n.save(saved))
}
