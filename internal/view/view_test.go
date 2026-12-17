package view

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/testenv"
)

const (
	awkward = `it's a "b" $(c); d`
	change  = "--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n"
	noHunk  = "Binary files a/x and b/x differ\n"

	// What the stubs do after they print their name and arguments.
	copies = "/bin/cat"
	fails  = "exit 3"
	lives  = "trap 'exit 4' TERM; echo up; while :; do /bin/sleep 0.02; done"
)

// stub puts a program on PATH that prints how it was called, and then runs more.
func stub(t *testing.T, name, more string) {
	t.Helper()
	script := "#!/bin/sh\nprintf '%s' " + name + "\nprintf ' [%s]' \"$@\"\necho\n" + more + "\n"
	write(t, filepath.Join(os.Getenv("PATH"), name), script, 0o700)
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func TestFile(t *testing.T) {
	const (
		plain = "less [-N] [-cR~] [-Pbat is not installed so this is plain text - to get colours run brew install bat - q closes]"
		bat   = "bat [--paging=always] [--style=numbers] [--color=always]"
		says  = "less [-cR~] [-Pq closes]\n\n  "
	)
	for _, c := range []struct {
		name, file, text string
		line             int
		programs         string
		want             string // PATH/ stands for the file's folder
	}{
		{"leaf", "a.MD", "# a", 0, "leaf bat less", "leaf [open] [PATH/a.MD]\n"},
		{"leaf and a picture", "a.png", "\x89PNG\x00", 0, "leaf bat less", "leaf [open] [PATH/a.png]\n"},
		{"code is not for leaf", "a.go", "package a", 0, "leaf bat less", bat + " [--pager=less -cR~] [--] [PATH/a.go]\n"},
		{"leaf has no lines", "a.md", "# a", 7, "leaf bat less", bat + " [--highlight-line=7] [--pager=less -cR~ +7g] [--] [PATH/a.md]\n"},
		{"leaf fails", "a.md", "# a", 0, "leaf! bat less", "leaf [open] [PATH/a.md]\n" + bat + " [--pager=less -cR~] [--] [PATH/a.md]\n"},
		{"no leaf", "a.md", "# a", 0, "bat less", bat + " [--pager=less -cR~] [--] [PATH/a.md]\n"},
		{"only less", "a.md", "# a", 0, "less", plain + " [--] [PATH/a.md]\n"},
		{"only less, a line", "a.go", "package a", 7, "less", plain + " [+7g] [--] [PATH/a.go]\n"},
		{"awkward name, leaf", awkward + ".md", "# a", 0, "leaf", "leaf [open] [PATH/" + awkward + ".md]\n"},
		{"awkward name, bat", awkward, "a", 0, "bat less", bat + " [--pager=less -cR~] [--] [PATH/" + awkward + "]\n"},
		{"awkward name, less", awkward, "a", 0, "less", plain + " [--] [PATH/" + awkward + "]\n"},
		{"name like an option", "--help", "a", 0, "less", plain + " [--] [PATH/--help]\n"},
		{"empty", "a.go", "", 0, "less", plain + " [--] [PATH/a.go]\n"},
		{"picture without leaf", "a.png", "\x89PNG\x00", 0, "bat less", says + "a.png needs leaf to be shown: brew install deepanshumishraa/tap/leaf\n"},
		{"picture that leaf can't read", "a.png", "\x00", 0, "leaf! bat less", "leaf [open] [PATH/a.png]\n" + says + "This is a binary file, so it isn't shown: a.png\n"},
		{"binary", "a.bin", "ELF\x00", 0, "leaf bat less", says + "This is a binary file, so it isn't shown: a.bin\n"},
		{"escape in a name", "a\x1b[2J", "\x00", 0, "less", says + "This is a binary file, so it isn't shown: a\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			testenv.Isolate(t)
			folder := t.TempDir()
			t.Chdir(folder)
			programs(t, c.programs, "")
			write(t, c.file, c.text, 0o600)
			var out strings.Builder
			if err := File(t.Context(), Screen{Out: &out, Err: &out}, c.file, c.line); err != nil {
				t.Error(err)
			}
			here, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.ReplaceAll(out.String(), here+"/", "PATH/"); got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

// programs makes stubs for names, where "leaf!" is one that fails.
func programs(t *testing.T, names, more string) {
	t.Helper()
	for name := range strings.FieldsSeq(names) {
		does := more
		if name == "less" {
			does = `case "$*" in *--*) ;; *) /bin/cat ;; esac` // text without a file
		}
		name, failing := strings.CutSuffix(name, "!")
		if failing {
			does = fails
		}
		stub(t, name, does)
	}
}

func TestFileThatCannotBeShown(t *testing.T) {
	testenv.Isolate(t)
	folder := t.TempDir()
	pipe := filepath.Join(folder, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	stub(t, "less", copies)
	stub(t, "leaf", "")
	for path, want := range map[string]string{
		filepath.Join(folder, "gone.md"): "Can't show gone.md: no such file or directory",
		folder:                           "Can't show " + filepath.Base(folder) + ": not a file",
		pipe:                             "Can't show pipe: not a file",
	} {
		var out strings.Builder
		if err := File(t.Context(), Screen{Out: &out}, path, 0); err != nil || !strings.HasSuffix(out.String(), "\n  "+want+"\n") {
			t.Errorf("%s: %q, %v", path, out.String(), err)
		}
	}
	testenv.Isolate(t)
	if err := File(t.Context(), Screen{}, folder, 0); err == nil || !strings.Contains(err.Error(), `"less"`) {
		t.Errorf("without less: %v", err)
	}
}

func TestPatchIsAPipe(t *testing.T) {
	testenv.Isolate(t)
	stub(t, "less", copies)
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	err := (Diff{Mode: "patch", Path: pipe}).Show(t.Context(), Screen{Out: &out})
	if err != nil || !strings.HasSuffix(out.String(), "\n  Can't show the diff: pipe: not a file\n") {
		t.Errorf("%q, %v", out.String(), err)
	}
}

func TestDiffViewers(t *testing.T) {
	const (
		less     = "less [-cR~] [-Pq closes]\n"
		delta80  = "delta [--paging=never] [--width=80] [--line-numbers] [--line-numbers-left-format={nm:>4} ] [--line-numbers-right-format={np:>4} ] [--line-numbers-minus-style=red] [--line-numbers-plus-style=green] [--line-numbers-zero-style=dim] [--file-style=bold] [--file-decoration-style=none] [--hunk-header-style=omit]\n"
		coloured = "bat [--language=diff] [--paging=never] [--style=plain] [--color=always]\n"
	)
	for _, c := range []struct{ name, text, programs, want string }{
		{"leaf", change, "leaf delta bat less", "leaf [diff] [--patch] [TEMP]\n" + change},
		{"nothing for leaf", noHunk, "leaf delta bat less", less + delta80 + noHunk},
		{"leaf fails", change, "leaf! delta less", "leaf [diff] [--patch] [TEMP]\n" + less + delta80 + change},
		{"delta", change, "delta bat less", less + delta80 + change},
		{"delta fails", change, "delta! less", less + change},
		{"bat", change, "bat less", less + coloured + change},
		{"bat fails", change, "bat! less", less + change},
		{"only less", change, "less", less + change},
		{"empty", "\n", "leaf delta bat less", less + "\n  No differences.\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			testenv.Isolate(t)
			temp := t.TempDir()
			t.Setenv("TMPDIR", temp)
			programs(t, c.programs, copies)
			if slices.Contains(strings.Fields(c.programs), "leaf") {
				stub(t, "leaf", `/bin/cat "$3"`)
			}
			patch := filepath.Join(t.TempDir(), awkward)
			write(t, patch, c.text, 0o600)
			var out strings.Builder
			if err := (Diff{Mode: "patch", Path: patch}).Show(t.Context(), Screen{Out: &out, Err: &out}); err != nil {
				t.Error(err)
			}
			got := out.String()
			if before, after, ok := strings.Cut(got, "["+temp); ok {
				_, after, _ = strings.Cut(after, "]")
				got = before + "[TEMP]" + after
			}
			if got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
			if left, err := os.ReadDir(temp); err != nil || len(left) > 0 {
				t.Errorf("left %v, %v", left, err)
			}
			if _, err := os.Stat(patch); err != nil {
				t.Errorf("the patch is gone: %v", err)
			}
		})
	}
}

func TestDiffArguments(t *testing.T) {
	for _, c := range []struct {
		diff      Diff
		args, git string // git's after the options that all modes have
	}{
		{Diff{Mode: "staged", Path: awkward}, "staged|" + awkward, "--cached|--|" + awkward},
		{Diff{Mode: "unstaged", Path: "-a"}, "unstaged|-a", "--|-a"},
		{Diff{Mode: "head", Path: "a"}, "head|a", "HEAD|--|a"},
		{Diff{Mode: "base", Path: "a", Base: "origin/main"}, "base|a|origin/main", "origin/main|--|a"},
		{Diff{Mode: "untracked", Path: "a"}, "untracked|a", "--no-index|--|/dev/null|a"},
		{Diff{Mode: "untracked", Path: "-"}, "untracked|-", "--no-index|--|/dev/null|./-"},
		{Diff{Mode: "patch", Path: "/a"}, "patch|/a", ""},
	} {
		args, err := c.diff.Args()
		if err != nil || strings.Join(args, "|") != "diff|"+c.args {
			t.Errorf("%+v: %q, %v", c.diff, args, err)
			continue
		}
		if back, err := ParseDiff(args[1:]); err != nil || back != c.diff {
			t.Errorf("%q gives %+v, %v", args, back, err)
		}
		const all = "-c|safe.bareRepository=explicit|--no-optional-locks|--literal-pathspecs|diff|--no-color|--no-ext-diff|"
		if got := strings.Join(c.diff.gitArgs(), "|"); c.git != "" && got != all+c.git {
			t.Errorf("%+v: git %s", c.diff, got)
		}
	}
	for _, args := range []string{
		"", "staged", "staged|a|b", "base|a", "base|a|b|c", "nope|a", "staged|", "patch|",
		"base|a|", "base|a|--output=x", "base|a|x y", "base|a|x\ty", "base|a|x\n",
	} {
		if d, err := ParseDiff(strings.Split(args, "|")); err == nil {
			t.Errorf("%q gives %+v", args, d)
		}
	}
	for _, d := range []Diff{{}, {Mode: "base", Path: "a"}, {Mode: "base", Path: "a", Base: "-R"}} {
		if args, err := d.Args(); err == nil {
			t.Errorf("%+v gives %q", d, args)
		}
		if err := d.Show(t.Context(), Screen{}); err == nil {
			t.Errorf("%+v is shown", d)
		}
	}
}

// TestGit has the real git, in a repository of its own.
func TestGit(t *testing.T) {
	testenv.Isolate(t)
	testenv.Git(t)
	stub(t, "less", copies)
	// As a float's folder can be, which the paths from the daemon aren't.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(link)
	here, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
	}
	show := func(d Diff) string {
		t.Helper()
		var out strings.Builder
		if err := d.Show(t.Context(), Screen{Out: &out, Err: &out}); err != nil {
			t.Fatalf("%+v: %v", d, err)
		}
		return out.String()
	}

	run("init", "-q")
	for _, name := range []string{awkward, "[id].tsx", "i.tsx", "gone", "same"} {
		write(t, name, "first\n", 0o600)
	}
	long := strings.Repeat("line\n", 20)
	write(t, "old", long, 0o600)
	write(t, "pic", "\x00first", 0o600)
	run("add", ".")
	run("commit", "-qm", "first")
	run("tag", "start")
	write(t, awkward, "second\n", 0o600)
	run("commit", "-qam", "second")
	write(t, awkward, "third\n", 0o600)
	run("mv", "old", "moved "+awkward)
	write(t, "moved "+awkward, long+"more\n", 0o600)
	run("add", ".")
	for _, name := range []string{awkward, "[id].tsx", "i.tsx"} {
		write(t, name, "fourth\n", 0o600)
	}
	write(t, "pic", "\x00second", 0o600)
	write(t, "new "+awkward, "new\n", 0o600)
	write(t, "none", "", 0o600)
	write(t, "-", "dash\n", 0o600)
	for _, revision := range []string{"HEAD", "start"} {
		write(t, revision, "a file\n", 0o600)
	}
	if err := os.Mkdir("sub", 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join("sub", "new"), "new\n", 0o600)
	for name, target := range map[string]string{"to a folder": "sub", "to a file": "same"} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside")
	write(t, outside, "outside\n", 0o600)
	if err := os.Remove("gone"); err != nil {
		t.Fatal(err)
	}
	// Neither may change what is read.
	run("config", "color.diff", "always")
	run("config", "diff.external", "false")

	for _, c := range []struct {
		diff       Diff
		has, lacks string
	}{
		{Diff{Mode: "staged", Path: awkward}, "\n-second\n+third\n", ""},
		{Diff{Mode: "unstaged", Path: awkward}, "\n-third\n+fourth\n", ""},
		{Diff{Mode: "head", Path: awkward}, "\n-second\n+fourth\n", ""},
		{Diff{Mode: "base", Path: awkward, Base: "start"}, "\n-first\n+fourth\n", ""},
		{Diff{Mode: "head", Path: "gone"}, "\n-first\n", ""},
		{Diff{Mode: "head", Path: "[id].tsx"}, "[id].tsx", "i.tsx b/i.tsx"},
		{Diff{Mode: "unstaged", Path: "pic"}, "Binary files", ""},
		{Diff{Mode: "unstaged", Path: "same"}, "\n  No differences.\n", ""},
		{Diff{Mode: "untracked", Path: "new " + awkward}, "\n+new\n", "Can't"},
		{Diff{Mode: "untracked", Path: filepath.Join(here, "sub", "new")}, "\n+++ b/sub/new\n", "Can't"},
		{Diff{Mode: "untracked", Path: filepath.Join(here, "to a folder")}, "\n+++ b/to a folder\n@@ -0,0 +1 @@\n+sub\n", "Can't"},
		{Diff{Mode: "untracked", Path: "to a file"}, "@@ -0,0 +1 @@\n+same\n", "Can't"},
		{Diff{Mode: "untracked", Path: outside}, "+outside\n", "Can't"},
		{Diff{Mode: "untracked", Path: "./-"}, "\n+dash\n", "Can't"},
		{Diff{Mode: "untracked", Path: filepath.Join(here, "-")}, "\n+dash\n", "Can't"},
		{Diff{Mode: "untracked", Path: filepath.Join(here, "sub")}, "\n  Can't show the diff: sub is a folder", "null"},
		{Diff{Mode: "staged", Path: filepath.Join(here, "moved "+awkward)}, "\n+more\n", "+line"},
		{Diff{Mode: "head", Path: "moved " + awkward}, "\nrename from old\n", "+line"},
		{Diff{Mode: "base", Path: "moved " + awkward, Base: "start"}, "\n+more\n", "+line"},
		{Diff{Mode: "untracked", Path: "none"}, "new file mode", "Can't"},
		{Diff{Mode: "untracked", Path: "nowhere"}, "\n  Can't show the diff: ", ""},
		{Diff{Mode: "base", Path: "a", Base: "nowhere"}, "\n  Can't show the diff: fatal: ", ""},
		{Diff{Mode: "patch", Path: "nowhere"}, "\n  Can't show the diff: nowhere: no such file", ""},
	} {
		if got := show(c.diff); !strings.Contains(got, c.has) || c.lacks != "" && strings.Contains(got, c.lacks) {
			t.Errorf("%+v: %q", c.diff, got)
		}
	}
}

// TestLessSettings has settings of the user's that would close less at once, or
// run a shell.
func TestLessSettings(t *testing.T) {
	testenv.Isolate(t)
	t.Setenv("LESS", "-F")
	stub(t, "less", `echo "$LESS $LESSCHARSET"`)
	var out strings.Builder
	if err := (Screen{Out: &out}).notice(t.Context(), "a"); err != nil || !strings.HasSuffix(out.String(), "\n-L utf-8\n") {
		t.Errorf("%q, %v", out.String(), err)
	}
}

func TestSettle(t *testing.T) {
	for _, c := range []struct {
		name  string
		sizes []size // the last one stays
		looks int
	}{
		{"no terminal", []size{{}}, 1},
		{"final already", []size{{40, 100}}, 4},
		{"grows", []size{{24, 80}, {24, 80}, {24, 80}, {24, 80}, {24, 80}, {40, 100}}, 9},
		{"grows in steps", []size{{24, 80}, {30, 90}, {30, 90}, {40, 100}}, 7},
		{"really small", []size{{24, 80}}, 21},
	} {
		looks := 0
		s := Screen{size: func() size {
			looks++
			return c.sizes[min(looks, len(c.sizes))-1]
		}}
		if s.settle(t.Context()); looks != c.looks {
			t.Errorf("%s: %d looks, want %d", c.name, looks, c.looks)
		}
	}
}

func TestDeltaDrawsAgain(t *testing.T) {
	testenv.Isolate(t)
	marker := filepath.Join(t.TempDir(), "up")
	stub(t, "delta", "")
	// The first less stays until it's ended, the second one is closed at once.
	stub(t, "less", "/bin/cat; [ -e '"+marker+"' ] && exit; echo >'"+marker+"'\n"+lives)
	var grown atomic.Bool
	go func() {
		for !grown.Load() && t.Context().Err() == nil {
			_, err := os.Stat(marker)
			grown.Store(err == nil)
			time.Sleep(5 * time.Millisecond)
		}
	}()
	var out strings.Builder
	s := Screen{Out: &out, size: func() size {
		if grown.Load() {
			return size{40, 200}
		}
		return size{30, 100}
	}}
	if err := s.deltaDiff(t.Context(), []byte(change)); err != nil {
		t.Fatal(err)
	}
	first, second, _ := strings.Cut(out.String(), "up\n")
	if !strings.Contains(first, "[--width=100]") || strings.Contains(first, "side-by-side") ||
		!strings.Contains(second, "[--width=200]") || !strings.Contains(second, "[--side-by-side]") {
		t.Errorf("first %q, then %q", first, second)
	}
}

// TestFloatCloses has a viewer that runs when the signal of a closed float comes.
func TestFloatCloses(t *testing.T) {
	testenv.Isolate(t)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	stub(t, "leaf", strings.Replace(lives, "done", "echo still; done", 1))
	stub(t, "less", "")
	patch := filepath.Join(t.TempDir(), "patch")
	write(t, patch, change, 0o600)
	closed := false
	out := &signalled{when: "up\n"}
	out.does = func() {
		// Ctrl+C doesn't end it, so it goes on for a while, and HUP does.
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		out.when, out.next = strings.Repeat("still\n", 20), func() {
			closed = true
			_ = syscall.Kill(os.Getpid(), syscall.SIGHUP)
		}
	}
	if err := (Diff{Mode: "patch", Path: patch}).Show(t.Context(), Screen{Out: out}); err != nil {
		t.Error(err)
	}
	if !closed {
		t.Errorf("Ctrl+C ended it: %q", out.text.String())
	}
	if strings.Contains(out.text.String(), "less") {
		t.Errorf("went on after the float closed: %q", out.text.String())
	}
	if left, err := os.ReadDir(temp); err != nil || len(left) > 0 {
		t.Errorf("left %v, %v", left, err)
	}
}

// signalled does something once a text was written to it, and then may do more.
type signalled struct {
	text       bytes.Buffer
	when       string
	does, next func()
}

func (s *signalled) Write(data []byte) (int, error) {
	n, err := s.text.Write(data)
	if s.does != nil && strings.Contains(s.text.String(), s.when) {
		s.does()
		s.does, s.next = s.next, nil
	}
	return n, err
}
