// Package view shows a file or a diff in a float, with the viewers that are
// installed.
package view

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Screen is where the viewers run.
type Screen struct {
	In       io.Reader
	Out, Err io.Writer

	// Daemon makes one call to the daemon. Without it leaf isn't offered.
	Daemon func(ctx context.Context, method string, params, result any) error

	size func() size // replaced in tests
}

// size is zero without a terminal.
type size struct{ rows, cols uint16 }

const (
	// -c draws from the top row, where a short text would otherwise sit at the
	// bottom, and -~ leaves the rows after its end blank. -R lets only colours
	// through, so a file can't move the cursor or clear the screen.
	lessOptions = "-cR~"
	lessPrompt  = "-Pq closes"

	binaryLook = 8192 // bytes
	sideBySide = 120  // columns, below which most lines of each side would wrap
)

// File shows the file at path. line is 0 for none.
func File(ctx context.Context, s Screen, path string, line int) error {
	return untilClosed(ctx, func(ctx context.Context) error { return s.file(ctx, path, line) })
}

func (s Screen) file(ctx context.Context, path string, line int) error {
	s.settle(ctx)

	// No viewer takes a full path for an option or a URL.
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	binary, err := isBinary(path)
	if err != nil {
		return s.notice(ctx, "Can't show "+files.Briefly(path, err).Error())
	}
	if line == 0 && leafReads(path) {
		s.offerLeaf(ctx)
	}
	leaf := find("leaf")
	if leaf && line == 0 && leafReads(path) && s.run(ctx, nil, "leaf", "open", path) == nil {
		return nil
	}
	if binary && !leaf && leafReads(path) {
		return s.notice(ctx, filepath.Base(path)+" needs leaf to be shown: brew install "+leafFormula)
	}
	if binary {
		return s.notice(ctx, "This is a binary file, so it isn't shown: "+filepath.Base(path))
	}

	if find("bat") {
		pager, args := "less "+lessOptions, []string{"--paging=always", "--style=numbers", "--color=always"}
		if line > 0 {
			pager += fmt.Sprintf(" +%dg", line)
			args = append(args, "--highlight-line="+strconv.Itoa(line))
		}
		return s.run(ctx, nil, "bat", append(args, "--pager="+pager, "--", path)...)
	}
	args := []string{"-N", lessOptions, "-Pbat is not installed so this is plain text - to get colours run brew install bat - q closes"}
	if line > 0 {
		args = append(args, fmt.Sprintf("+%dg", line))
	}
	return s.run(ctx, nil, "less", append(args, "--", path)...)
}

// leafReads tells whether leaf shows a file with this name better than bat does.
func leafReads(path string) bool {
	return slices.Contains([]string{
		".md", ".markdown", ".mdown", ".mkd", ".pdf", ".epub", ".html", ".htm",
		".docx", ".pptx", ".xlsx", ".xls", ".ods", ".csv", ".tsv",
		".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".heic",
	}, strings.ToLower(filepath.Ext(path)))
}

func isBinary(path string) (bool, error) {
	// Opening a pipe would wait for its other end.
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("not a file")
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	start, err := io.ReadAll(io.LimitReader(f, binaryLook))
	return bytes.IndexByte(start, 0) >= 0, err
}

// Diff is what `raptorpack diff` shows. git runs in the current folder.
type Diff struct {
	Mode string // staged, unstaged, head, base, untracked, or patch for a patch file
	Path string
	Base string // the commit to compare with, only for base
}

// ParseDiff reads the arguments of `raptorpack diff`.
func ParseDiff(args []string) (Diff, error) {
	var d Diff
	if len(args) != 2 && (len(args) != 3 || args[0] != "base") {
		return d, errors.New("wrong number of arguments")
	}
	d.Mode, d.Path = args[0], args[1]
	if len(args) == 3 {
		d.Base = args[2]
	}
	return d, d.check()
}

// Args is the command line that shows d, without the program.
func (d Diff) Args() ([]string, error) {
	args := []string{"diff", d.Mode, d.Path}
	if d.Mode == "base" {
		args = append(args, d.Base)
	}
	return args, d.check()
}

func (d Diff) check() error {
	if !slices.Contains([]string{"staged", "unstaged", "head", "base", "untracked", "patch"}, d.Mode) {
		return fmt.Errorf("unknown mode %q", d.Mode)
	}
	if d.Path == "" {
		return errors.New("the path is empty")
	}
	if d.Mode == "base" && (d.Base == "" || strings.HasPrefix(d.Base, "-") || strings.ContainsFunc(d.Base, unicode.IsSpace)) {
		return fmt.Errorf("%q can't be a commit to compare with", d.Base)
	}
	return nil
}

// gitArgs end with "--" and the path.
func (d Diff) gitArgs() []string {
	// A name such as [id].tsx is no pattern, and the user's own diff program
	// gives no patch.
	// A bare repository that came with a clone could start programs of its own.
	args := []string{"-c", "safe.bareRepository=explicit", "--no-optional-locks", "--literal-pathspecs", "diff", "--no-color", "--no-ext-diff"}
	switch d.Mode {
	case "staged":
		args = append(args, "--cached")
	case "head":
		args = append(args, "HEAD")
	case "base":
		args = append(args, d.Base)
	case "untracked":
		// git shows the path as it's written here, and would read "-" from its
		// standard input.
		path := cmp.Or(d.fromHere(), d.Path)
		if path == "-" {
			path = "./-"
		}
		return append(args, "--no-index", "--", os.DevNull, path)
	}
	return append(args, "--", d.Path)
}

// fromHere is the path as seen from the current folder, or empty when it isn't in
// there.
func (d Diff) fromHere() string {
	if !filepath.IsAbs(d.Path) {
		return filepath.Clean(d.Path)
	}
	here, err := os.Getwd()
	if err == nil {
		here, err = filepath.EvalSymlinks(here)
	}
	if err != nil {
		return ""
	}
	path, err := filepath.Rel(here, d.Path)
	if err != nil || !filepath.IsLocal(path) {
		return ""
	}
	return path
}

// oldPath is the one that git finds the file was renamed from, or empty.
func (d Diff) oldPath(ctx context.Context) string {
	args := d.gitArgs()
	args = append(args[:len(args)-2], "--name-status", "-z", "--diff-filter=R", "--")
	out, _ := exec.CommandContext(ctx, "git", args...).Output()
	fields, path := strings.Split(string(out), "\x00"), d.fromHere()
	for i := 0; i+2 < len(fields); i += 3 {
		if fields[i+2] == path {
			return fields[i+1]
		}
	}
	return ""
}

// folderLink is the patch of a new link that leads to a folder, or empty. git would
// look for a file named null in there.
func (d Diff) folderLink() string {
	target, err := os.Readlink(d.Path)
	if info, gone := os.Stat(d.Path); err != nil || gone != nil || !info.IsDir() {
		return ""
	}
	return fmt.Sprintf("diff --git a/%[1]s b/%[1]s\nnew file mode 120000\n--- /dev/null\n+++ b/%[1]s\n"+
		"@@ -0,0 +1 @@\n+%[2]s\n\\ No newline at end of file\n", ui.Clean(cmp.Or(d.fromHere(), d.Path)), ui.Clean(target))
}

func (d Diff) read(ctx context.Context) ([]byte, error) {
	if d.Mode == "patch" {
		file, _, err := transcript.OpenFile(d.Path)
		if err != nil {
			return nil, files.Briefly(d.Path, err)
		}
		defer func() { _ = file.Close() }()
		return io.ReadAll(file)
	}
	if d.Mode == "untracked" {
		if text := d.folderLink(); text != "" {
			return []byte(text), nil
		}
		if info, err := os.Lstat(d.Path); err == nil && info.IsDir() {
			return nil, fmt.Errorf("%s is a folder, such as another repository inside this one", filepath.Base(d.Path))
		}
	}
	args := d.gitArgs()
	text, err := exec.CommandContext(ctx, "git", args...).Output()
	if d.Mode != "untracked" && bytes.Contains(text, []byte("\nnew file mode ")) {
		// With only the new path, all of a renamed file would show as new.
		if old := d.oldPath(ctx); old != "" {
			text, err = exec.CommandContext(ctx, "git", append(args, old)...).Output()
		}
	}
	if failed, ok := errors.AsType[*exec.ExitError](err); ok {
		// With --no-index, 1 only says that the files differ.
		if failed.ExitCode() == 1 && len(text) > 0 {
			return text, nil
		}
		if len(failed.Stderr) > 0 {
			err = errors.New(string(failed.Stderr))
		}
	}
	return text, err
}

var hunk = regexp.MustCompile(`(?m)^@@`)

// Show shows the diff until the user closes it.
func (d Diff) Show(ctx context.Context, s Screen) error {
	if err := d.check(); err != nil {
		return err
	}
	return untilClosed(ctx, func(ctx context.Context) error { return s.diff(ctx, d) })
}

func (s Screen) diff(ctx context.Context, d Diff) error {
	text, err := d.read(ctx)
	s.settle(ctx)
	if err != nil {
		return s.notice(ctx, "Can't show the diff: "+err.Error())
	}
	if len(bytes.TrimSpace(text)) == 0 {
		return s.notice(ctx, "No differences.")
	}

	if hunk.Match(text) {
		s.offerLeaf(ctx)
		if find("leaf") && s.leafDiff(ctx, text) == nil {
			return nil
		}
	}
	if find("delta") {
		return s.deltaDiff(ctx, text)
	}
	if find("bat") {
		coloured, err := output(ctx, text, "bat", "--language=diff", "--paging=never", "--style=plain", "--color=always")
		if err == nil {
			text = coloured
		}
	}
	return s.less(ctx, text)
}

// leafDiff gives leaf a file that stays until it ends, since its r key reads it
// again.
func (s Screen) leafDiff(ctx context.Context, text []byte) error {
	patch, err := os.CreateTemp("", "raptorpack-*.patch")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(patch.Name()) }()
	_, err = patch.Write(text)
	if err = errors.Join(err, patch.Close()); err != nil {
		return err
	}
	return s.run(ctx, nil, "leaf", "diff", "--patch", patch.Name())
}

// deltaDiff draws the diff again when the size changes: delta formats for one
// width, and less can't change that.
func (s Screen) deltaDiff(ctx context.Context, text []byte) error {
	for {
		drawn := s.now()
		page, err := delta(ctx, text, int(drawn.cols))
		if err != nil {
			page = text
		}
		shown, cancel := context.WithCancel(ctx)
		go func() {
			s.waitForResize(shown, drawn)
			cancel()
		}()
		err = s.less(shown, page)
		resized := shown.Err() != nil && ctx.Err() == nil
		cancel()
		if err == nil || !resized {
			return err
		}
	}
}

func delta(ctx context.Context, text []byte, cols int) ([]byte, error) {
	if cols == 0 {
		cols = 80
	}
	args := []string{
		"--paging=never", "--width=" + strconv.Itoa(cols), "--line-numbers",
		"--line-numbers-left-format={nm:>4} ", "--line-numbers-right-format={np:>4} ",
		"--line-numbers-minus-style=red", "--line-numbers-plus-style=green", "--line-numbers-zero-style=dim",
		"--file-style=bold", "--file-decoration-style=none", "--hunk-header-style=omit",
	}
	if cols >= sideBySide {
		args = append(args, "--side-by-side")
	}
	return output(ctx, text, "delta", args...)
}

func (s Screen) notice(ctx context.Context, text string) error {
	return s.less(ctx, []byte("\n  "+ui.Clean(strings.TrimSpace(text))+"\n"))
}

func (s Screen) less(ctx context.Context, text []byte) error {
	return s.run(ctx, bytes.NewReader(text), "less", lessOptions, lessPrompt)
}

func find(program string) bool {
	_, err := exec.LookPath(program)
	return err == nil
}

// run runs a viewer until the user closes it. input is nil for the terminal's.
func (s Screen) run(ctx context.Context, input io.Reader, program string, args ...string) error {
	if input == nil {
		input = s.In
	}
	cmd := command(ctx, program, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, s.Out, s.Err
	return cmd.Run()
}

func output(ctx context.Context, input []byte, program string, args ...string) ([]byte, error) {
	cmd := command(ctx, program, args...)
	cmd.Stdin = bytes.NewReader(input)
	return cmd.Output()
}

func command(ctx context.Context, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	// The user's own LESS may have -F, which closes a short text at once, and
	// LESSOPEN runs a shell, which -L turns off.
	cmd.Env = append(os.Environ(), "LESS=-L", "LESSCHARSET=utf-8")
	// TERM lets a viewer put the terminal back.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// untilClosed ends show with the float, which is no error. Ctrl+C is for the
// viewer, which may live on.
func untilClosed(ctx context.Context, show func(context.Context) error) error {
	ignored := make(chan os.Signal, 1)
	signal.Notify(ignored, syscall.SIGINT)
	defer signal.Stop(ignored)
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	if err := show(ctx); ctx.Err() == nil {
		return err
	}
	return nil
}

func (s Screen) now() size {
	if s.size != nil {
		return s.size()
	}
	file, ok := s.Out.(*os.File)
	if !ok {
		return size{}
	}
	window, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return size{}
	}
	return size{window.Row, window.Col}
}

// settle waits until the float has had its size for 150 ms. Rex opens it with 80
// columns and 24 rows and changes that a moment later. A pane can really be that
// small, so this gives up after a second.
func (s Screen) settle(ctx context.Context) {
	const step = 50 * time.Millisecond
	last, same := s.now(), 0
	for range 20 {
		if last == (size{}) || same >= 3 && last != (size{24, 80}) || !sleep(ctx, step) {
			return
		}
		if now := s.now(); now == last {
			same++
		} else {
			last, same = now, 0
		}
	}
}

// waitForResize returns once the size isn't drawn any more and has settled.
func (s Screen) waitForResize(ctx context.Context, drawn size) {
	last := drawn
	for sleep(ctx, 250*time.Millisecond) {
		now := s.now()
		if now != drawn && now == last {
			return
		}
		last = now
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
