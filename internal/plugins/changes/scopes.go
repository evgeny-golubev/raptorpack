package changes

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/evgeny-golubev/raptorpack/internal/plugin"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

type scope string

const (
	lastTurn    scope = "Last Turn"
	uncommitted scope = "Uncommitted"
	onPR        scope = "PR"
	onBranch    scope = "Branch"
)

// patchMode is the mode of a row that shows its file's patch from the context.
// The other modes are those of plugin.Open.
const patchMode = "patch"

type row struct {
	path string // as shown: from the top of the repository, if it's in there
	mark string // git's letter for the change
	mode string
	turn plugin.TurnFile // only in Last Turn
}

type group struct {
	title string
	rows  []row
}

// listing is what a scope shows.
type listing struct {
	scopes         []scope // the ones there are
	scope          scope   // the one that this is
	groups         []group // without empty ones
	merged         []row   // in Uncommitted, each file once, for the tree
	added, removed int
	note           string // for when there are no groups
	problem        string // why the scope can't be shown
	base           string // the commit for rows with the mode "base"
	versus         string // what base is, as shown
}

// folderOf is where git runs for the selected agent.
func folderOf(c plugin.Context) string { return cmp.Or(c.Repo, c.Cwd) }

// list reads the wanted scope, or the one that takes its place when it isn't
// there. s is the status of folderOf(c).
func list(ctx context.Context, c plugin.Context, s status, pr lookup, want scope) (listing, error) {
	folder := folderOf(c)
	t, err := findTarget(ctx, folder, s, pr.of(folder, s.branch))
	if err != nil {
		return listing{}, err
	}
	head := "HEAD"
	if s.branch != "" && !s.commits {
		if head, err = emptyTree(ctx, folder); err != nil {
			return listing{}, err
		}
	}
	scopes := scopesOf(s, t.scope)
	var out listing
	picked := pick(scopes, want)
	switch picked {
	case lastTurn:
		out = turnListing(c, s)
		out.base = head
	case uncommitted:
		out, err = uncommittedListing(ctx, folder, s, head)
	default:
		out, err = targetListing(ctx, folder, s, t)
	}
	out.scopes, out.scope = scopes, picked
	return out, err
}

// scopesOf are the scopes there are. third is onPR, onBranch or empty.
func scopesOf(s status, third scope) []scope {
	switch {
	case s.branch == "":
		return []scope{lastTurn}
	case third == "":
		return []scope{lastTurn, uncommitted}
	}
	return []scope{lastTurn, uncommitted, third}
}

// pick gives the wanted scope if it's there. PR and Branch stand in for each
// other.
func pick(scopes []scope, want scope) scope {
	if slices.Contains(scopes, want) {
		return want
	}
	if (want == onPR || want == onBranch) && len(scopes) == 3 {
		return scopes[2]
	}
	return scopes[0]
}

// target is what the third scope compares with.
type target struct {
	scope   scope  // empty when there is no third scope
	ref     string // empty when there is nothing to compare with
	name    string // as shown
	missing string // the branches that were looked for
}

func findTarget(ctx context.Context, folder string, s status, pr *pullRequest) (target, error) {
	if !s.commits {
		return target{}, nil
	}
	if pr != nil {
		t := target{onPR, "origin/" + pr.base, fmt.Sprintf("%s · #%d", pr.base, pr.number), pr.base}
		found, err := exists(ctx, folder, t.ref)
		if !found {
			t.ref = pr.base
		}
		return t, err
	}
	ref, err := defaultBranch(ctx, folder)
	name := strings.TrimPrefix(ref, "origin/")
	if name == s.branch {
		return target{}, err
	}
	return target{onBranch, ref, name, "main or master"}, err
}

func turnListing(c plugin.Context, s status) listing {
	out := listing{note: "No edits since your last prompt."}
	switch {
	case c.Agent == "":
		out.note = "No agent is selected."
	case c.TurnUnknown:
		out.note = "The last turn isn't known: the agent's session wasn't found, or is still being read."
	}
	folder := folderOf(c)
	var rows []row
	for _, f := range c.TurnFiles {
		// git knows a file by its path without links.
		path := filepath.Join(realFolder(filepath.Dir(f.Path)), filepath.Base(f.Path))
		if !strings.HasPrefix(path, folder+"/") {
			path = f.Path
		}
		r := row{path: transcript.ShortPath(path, folder), mark: f.Status, mode: patchMode, turn: f}
		changed := slices.IndexFunc(s.files, func(f file) bool { return f.path == r.path })
		if f.Cut && changed >= 0 {
			r.mode = s.mode(s.files[changed])
		}
		rows = append(rows, r)
		out.added += f.Added
		out.removed += f.Removed
	}
	out.groups = groupsOf(group{"Changed", rows})
	return out
}

// realFolder follows links, also on the way to a folder that is gone.
func realFolder(path string) string {
	real, err := filepath.EvalSymlinks(path)
	parent := filepath.Dir(path)
	if err == nil || parent == path {
		return cmp.Or(real, path)
	}
	return filepath.Join(realFolder(parent), filepath.Base(path))
}

// mode is the one that shows all of a file's uncommitted changes.
func (s status) mode(f file) string {
	switch {
	case f.untracked():
		return "untracked"
	case !s.commits:
		return "base" // the empty tree
	}
	return "head"
}

func uncommittedListing(ctx context.Context, folder string, s status, head string) (listing, error) {
	out := s.uncommitted()
	out.base = head
	var err error
	out.added, out.removed, err = totals(ctx, folder, s, head)
	return out, err
}

func (s status) uncommitted() listing {
	var staged, unstaged, merged []row
	for _, f := range s.files {
		if f.untracked() {
			r := untrackedRow(f)
			unstaged, merged = append(unstaged, r), append(merged, r)
			continue
		}
		mark := f.y
		if f.y == " " {
			mark = f.x
		} else {
			unstaged = append(unstaged, row{path: f.path, mark: f.y, mode: "unstaged"})
		}
		if f.x != " " {
			staged = append(staged, row{path: f.path, mark: f.x, mode: "staged"})
		}
		merged = append(merged, row{path: f.path, mark: mark, mode: s.mode(f)})
	}
	return listing{
		groups: groupsOf(group{"Staged", staged}, group{"Unstaged", unstaged}),
		merged: merged,
		note:   "No uncommitted changes.",
	}
}

func untrackedRow(f file) row { return row{path: f.path, mark: "A", mode: "untracked"} }

func groupsOf(groups ...group) []group {
	return slices.DeleteFunc(groups, func(g group) bool { return len(g.rows) == 0 })
}

// targetListing has everything since the branch left t, uncommitted changes
// included.
func targetListing(ctx context.Context, folder string, s status, t target) (listing, error) {
	base := ""
	found, err := exists(ctx, folder, t.ref)
	if found {
		base, err = askGit(ctx, folder, "merge-base", "HEAD", t.ref)
	}
	if err != nil {
		return listing{}, err
	}
	if base == "" {
		return listing{problem: "No " + t.missing + " branch to compare with."}, nil
	}
	names, err := git(ctx, folder, "diff", "--name-status", "-z", base)
	if err != nil {
		return listing{}, err
	}
	out := listing{
		groups: groupsOf(group{"Changed", branchRows(names, s.files)}),
		note:   "No changes on this branch.",
		base:   base,
		versus: t.name,
	}
	out.added, out.removed, err = totals(ctx, folder, s, base)
	return out, err
}

// branchRows reads git diff --name-status -z, which leaves out the untracked
// files.
func branchRows(names string, files []file) []row {
	var rows []row
	fields := split(names)
	for i := 0; i+1 < len(fields); i += 2 {
		mark := fields[i][:min(1, len(fields[i]))] // a rename is R100
		if renamed(mark) {
			i++ // the old path
		}
		if i+1 < len(fields) {
			rows = append(rows, row{path: fields[i+1], mark: mark, mode: "base"})
		}
	}
	for _, f := range files {
		if f.untracked() {
			rows = append(rows, untrackedRow(f))
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int { return cmp.Compare(a.path, b.path) })
	return rows
}

// totals counts the changed lines since against, uncommitted ones included.
func totals(ctx context.Context, folder string, s status, against string) (added, removed int, err error) {
	out, err := git(ctx, folder, "diff", "--numstat", "-z", against)
	if err != nil {
		return 0, 0, err
	}
	added, removed = countLines(out)
	return added + untrackedLines(folder, s.files), removed, nil
}
