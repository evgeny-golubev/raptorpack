package daemon

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/transcript"
)

const (
	changesEvery = 5 * time.Second  // between two readings, unless the turn changed
	ChangesLimit = 15 * time.Second // of one reading: it runs several git commands and gh
)

// changesOn says whether the Changes tab is on, and so whether changes are read.
func (f *follower) changesOn() bool { return slices.Contains(f.settings().Plugins, "changes") }

// turnOf gives what tells that the member's turn changed.
func turnOf(m *member) (seq, edits int) {
	if v := m.view; v != nil && v.state != nil {
		return v.state.Turn.Seq, v.state.Turn.Edits
	}
	return 0, 0
}

// changesDue says whether the member's changes are to be read again.
func changesDue(m *member, now time.Time) bool {
	seq, edits := turnOf(m)
	return m.changesAt.IsZero() || !now.Before(m.changesAt.Add(changesEvery)) || seq != m.changesSeq || edits != m.changesEdits
}

// readChanges reads the member's changes in the background when that is due and
// the tab is on. It waits until the member's folder is known to git.
func (f *follower) readChanges(ctx context.Context, m *member) {
	if !f.changesOn() {
		m.changes, m.changesAt = nil, time.Time{}
		return
	}
	j, now := job{m, "changes"}, time.Now()
	if f.busy[j] || m.git.folder == "" || m.git.folder != m.folder() || !changesDue(m, now) {
		return
	}
	m.changesAt = now
	m.changesSeq, m.changesEdits = turnOf(m)
	c := changes.Context{Agent: m.pane.Agent, Cwd: m.git.folder}
	if m.git.dir != "" {
		c.Repo = m.git.root
	}
	if v := m.view; v == nil || v.state == nil {
		// Before its first message a session has no transcript, and no turn either.
		c.TurnUnknown = m.session == nil || m.session.Transcript != ""
	} else {
		c.Turn = turnFiles(v.state.Turn, c.Cwd, cmp.Or(c.Repo, c.Cwd))
	}
	pr := m.prLookup
	f.start(ctx, j, ChangesLimit, func(limited context.Context) func() {
		d, lookup := changes.Read(limited, c, pr)
		return func() {
			f.dirty = f.dirty || m.changes == nil || !reflect.DeepEqual(d, *m.changes)
			m.changes, m.prLookup = &d, lookup
		}
	})
}

// turnFiles are the files that a turn changed, in the order of their first
// change. The agent runs in cwd, and a patch names them as seen from root.
func turnFiles(turn transcript.Turn, cwd, root string) []changes.TurnFile {
	files := make([]changes.TurnFile, 0, len(turn.Order))
	for _, path := range turn.Order {
		edit := turn.Files[path]
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		file := changes.TurnFile{
			Path: path, Status: "M", Added: edit.Added, Removed: edit.Removed,
			Cut: edit.Cut || len(edit.Hunks) == 0, // not every agent tells what it changed
		}
		switch {
		case edit.Deleted:
			file.Status = "D"
		case edit.Created:
			file.Status = "A"
		}
		if len(edit.Hunks) > 0 {
			file.Patch = turnPatch(transcript.ShortPath(path, root), edit.Hunks)
		}
		files = append(files, file)
	}
	return files
}

func turnPatch(name string, hunks []transcript.Hunk) string {
	var b strings.Builder
	// Without the first line, delta takes a/ and b/ for two names, as a rename.
	fmt.Fprintf(&b, "diff --git a/%[1]s b/%[1]s\n--- a/%[1]s\n+++ b/%[1]s\n", name)
	for _, h := range hunks {
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
		for _, line := range h.Lines {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
