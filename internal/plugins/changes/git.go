// Package changes reads what the Changes tab shows: what the agent changed in its
// last turn, what isn't committed, and what is on the branch or its pull request.
package changes

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	runLimit = 10 * time.Second
	prEvery  = 5 * time.Minute
	prRetry  = 30 * time.Second // after a failure, then twice as long each time up to prEvery

	// Untracked files are read to count their lines, so not all of them.
	countedFiles = 50
	countedSize  = 1 << 20

	detached = "HEAD (no branch)" // as git status says it
)

// run starts a program from PATH, which the daemon has made long enough.
func run(ctx context.Context, limit time.Duration, folder, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = folder
	cmd.Env = append(cmd.Environ(), "LC_ALL=C") // readStatus looks into git's messages
	cmd.WaitDelay = time.Second                 // a child of the program may hold its output open
	out, err := cmd.Output()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if failed, ok := errors.AsType[*exec.ExitError](err); ok && len(failed.Stderr) > 0 {
		err = fmt.Errorf("%w: %s", err, bytes.TrimSpace(failed.Stderr))
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", program, err)
	}
	return string(out), nil
}

// git refuses a bare repository inside a project: a clone can bring one, and its
// settings can name programs that git then starts.
func git(ctx context.Context, folder string, args ...string) (string, error) {
	safe := []string{"-c", "safe.bareRepository=explicit", "--no-pager", "--no-optional-locks"}
	return run(ctx, runLimit, folder, "git", append(safe, args...)...)
}

// askGit is git for a question that it answers with exit code 1 for no, such as for
// a branch that isn't there. The answer is empty then.
func askGit(ctx context.Context, folder string, args ...string) (string, error) {
	out, err := git(ctx, folder, args...)
	if failed, ok := errors.AsType[*exec.ExitError](err); ok && failed.ExitCode() == 1 {
		return "", nil
	}
	return strings.TrimSpace(out), err
}

// status is what git status tells. It is empty outside a repository.
type status struct {
	branch  string // empty outside a repository
	commits bool   // whether the branch has one yet
	files   []file
}

type file struct {
	x, y string // git's letters for the staged and the unstaged change
	path string // from the top of the repository
	from string // the old path of a rename or copy
}

func (f file) untracked() bool { return f.x == "?" }

// readStatus gives an error when git can't tell. The last status may still be right
// then.
func readStatus(ctx context.Context, folder string) (status, error) {
	if folder == "" {
		return status{}, nil
	}
	out, err := git(ctx, folder, "status", "--porcelain", "--branch", "-z", "--untracked-files=all")
	if err != nil {
		// The last two are about a bare repository, also one that a .git file points to.
		for _, outside := range []string{"not a git repository (", "safe.bareRepository", "must be run in a work tree"} {
			if strings.Contains(err.Error(), outside) {
				return status{}, nil
			}
		}
		return status{}, err
	}
	return parseStatus(out), nil
}

func parseStatus(out string) status {
	fields := split(out)
	branch, unborn := strings.CutPrefix(strings.TrimPrefix(fields[0], "## "), "No commits yet on ")
	branch, _, _ = strings.Cut(branch, "...")
	s := status{branch: branch, commits: !unborn}
	for i := 1; i < len(fields); i++ {
		field := fields[i]
		if len(field) < len("XY p") {
			continue
		}
		f := file{x: field[:1], y: field[1:2], path: field[3:]}
		if (renamed(f.x) || renamed(f.y)) && i+1 < len(fields) {
			i++
			f.from = fields[i]
		}
		s.files = append(s.files, f)
	}
	return s
}

// split gives the fields of git's -z output.
func split(out string) []string {
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}

// renamed tells whether git names two paths for a change with this letter.
func renamed(mark string) bool { return mark == "R" || mark == "C" }

// countLines reads git diff --numstat -z.
func countLines(out string) (added, removed int) {
	fields := split(out)
	for i := 0; i < len(fields); i++ {
		parts := strings.SplitN(fields[i], "\t", 3)
		if len(parts) < 3 {
			continue
		}
		// A binary file has "-" for both.
		a, _ := strconv.Atoi(parts[0])
		r, _ := strconv.Atoi(parts[1])
		added, removed = added+a, removed+r
		if parts[2] == "" {
			i += 2 // a rename has its two paths in fields of their own
		}
	}
	return added, removed
}

// untrackedLines counts the lines of the untracked files, which git diff leaves
// out.
func untrackedLines(folder string, files []file) int {
	total, read := 0, 0
	for _, f := range files {
		if read == countedFiles {
			break
		}
		if f.untracked() {
			read++
			total += linesIn(filepath.Join(folder, f.path))
		}
	}
	return total
}

func linesIn(path string) int {
	info, err := os.Lstat(path) // a link has no lines of its own
	if err != nil || !info.Mode().IsRegular() || info.Size() > countedSize {
		return 0
	}
	f, _, err := transcript.OpenFile(path)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	text, err := io.ReadAll(io.LimitReader(f, countedSize))
	if err != nil || len(text) == 0 || bytes.IndexByte(text, 0) >= 0 {
		return 0
	}
	lines := bytes.Count(text, []byte("\n"))
	if text[len(text)-1] != '\n' {
		lines++
	}
	return lines
}

// defaultBranch is where origin/HEAD points, or else main or master, or empty.
func defaultBranch(ctx context.Context, folder string) (string, error) {
	ref, err := askGit(ctx, folder, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
	if err != nil || ref != "" {
		return ref, err
	}
	for _, name := range []string{"main", "master"} {
		if found, err := exists(ctx, folder, name); err != nil || found {
			return name, err
		}
	}
	return "", nil
}

func exists(ctx context.Context, folder, ref string) (bool, error) {
	commit, err := askGit(ctx, folder, "rev-parse", "--verify", "--quiet", ref)
	return commit != "", err
}

// emptyTree stands in for HEAD in a repository without commits. Its name depends on
// the repository's kind of hash.
func emptyTree(ctx context.Context, folder string) (string, error) {
	out, err := git(ctx, folder, "hash-object", "-t", "tree", os.DevNull)
	return strings.TrimSpace(out), err
}

type pullRequest struct {
	number int
	base   string // a branch
}

type place struct{ folder, branch string }

// Lookup is the last answer about the open pull request of one branch.
type Lookup struct {
	place
	at    time.Time
	found *pullRequest
	retry time.Duration // until the next call when gh failed, or zero
}

// again asks gh. When that fails, what was known of the branch stays. Without gh or
// a login, or outside GitHub, it always fails, so the calls get rarer.
func (l Lookup) again(ctx context.Context, at place) Lookup {
	out, err := run(ctx, runLimit, at.folder, "gh", "pr", "view", "--json", "number,baseRefName,state")
	next := Lookup{place: at, at: time.Now(), found: parsePullRequest(out)}
	failed := err != nil && !strings.Contains(err.Error(), "no pull requests found")
	// gh looks up the branch itself, which may be another one than at.branch by now.
	branch, err := git(ctx, at.folder, "branch", "--show-current")
	if failed || err != nil || strings.TrimSpace(branch) != at.branch {
		next.found, next.retry = l.found, min(max(2*l.retry, prRetry), prEvery)
	}
	return next
}

func (l Lookup) due(s status) bool {
	return s.commits && s.branch != detached && time.Since(l.at) >= cmp.Or(l.retry, prEvery)
}

// The base becomes an argument of git, so it must not read as an option.
var branchName = regexp.MustCompile(`^[^-\s]\S*$`)

func parsePullRequest(out string) *pullRequest {
	var pr struct {
		Number int    `json:"number"`
		Base   string `json:"baseRefName"`
		State  string `json:"state"`
	}
	if json.Unmarshal([]byte(out), &pr) != nil || pr.State != "OPEN" || pr.Number < 1 || !branchName.MatchString(pr.Base) {
		return nil
	}
	return &pullRequest{pr.Number, pr.Base}
}
