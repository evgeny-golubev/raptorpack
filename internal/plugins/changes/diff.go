package changes

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"time"
)

// Diff gives the patch of the file at path in the scope scopeID of d: the turn's
// own patch for a Last Turn row, else what git diff says in d.Root.
func Diff(ctx context.Context, d Data, scopeID, path string) (string, error) {
	i := slices.IndexFunc(d.Scopes, func(s Scope) bool { return s.ID == scopeID })
	if i < 0 {
		return "", fmt.Errorf("no scope %q", scopeID)
	}
	s := d.Scopes[i]
	j := slices.IndexFunc(s.Files, func(f File) bool { return f.Path == path })
	if j < 0 {
		return "", fmt.Errorf("no file %q in %s", path, s.Name)
	}
	f := s.Files[j]
	var args []string
	switch f.Mode {
	case patchMode:
		return f.Patch, nil
	case untrackedMode:
		return diffUntracked(ctx, d.Root, path)
	case headMode:
		args = []string{"--literal-pathspecs", "diff", "HEAD", "--", path}
	case baseMode:
		args = []string{"--literal-pathspecs", "diff", s.Base, "--", path}
	default:
		return "", fmt.Errorf("no diff for %q in %s", path, s.Name)
	}
	if f.From != "" {
		args = append(args, f.From)
	}
	return git(ctx, d.Root, args...)
}

// diffUntracked compares the file with nothing. git diff --no-index exits 1 when
// there are differences, which git's run takes for a failure, and also when it
// can't read the file.
func diffUntracked(ctx context.Context, folder, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, runLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-c", "safe.bareRepository=explicit", "--no-pager", "--no-optional-locks",
		"diff", "--no-index", "--", "/dev/null", path)
	cmd.Dir = folder
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if failed, ok := errors.AsType[*exec.ExitError](err); ok && failed.ExitCode() == 1 && len(out) > 0 {
		return string(out), nil
	}
	if err != nil {
		return "", fmt.Errorf("git: %w: %s", cmp.Or(ctx.Err(), err), bytes.TrimSpace(stderr.Bytes()))
	}
	return string(out), nil
}
