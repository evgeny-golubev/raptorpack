package daemon

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/evgeny-golubev/raptorpack/internal/plugins/changes"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// diffShare is the diff split's part of the sidecar's width.
const diffShare = 0.5

// changes are those that the sidecar shows now, and false when it has no feed.
func (s *snapfeed) changes(sidecar string) (changes.Data, bool) {
	s.mu.Lock()
	f := s.feeds[sidecar]
	s.mu.Unlock()
	if f == nil {
		return changes.Data{}, false
	}
	f.follow.mu.Lock()
	defer f.follow.mu.Unlock()
	if f.follow.shownChanges == nil {
		return changes.Data{}, true
	}
	return *f.follow.shownChanges, true
}

// diff opens the diff of a file that the sidecar shows in a split on its left,
// in place of its last one. The split's `diff --view` removes the patch file.
// It opens nothing once req, the call's context, is done: the caller gave up.
func (s *sidecars) diff(ctx, req context.Context, p wire.SidecarDiff) *wire.Error {
	data, found := s.feed.changes(p.Sidecar)
	if !found {
		return &wire.Error{Code: wire.CodeNoAgent, Message: "no sidecar " + p.Sidecar}
	}
	limited, cancel := context.WithTimeout(req, ChangesLimit)
	text, err := changes.Diff(limited, data, p.Scope, p.Path)
	cancel()
	if err != nil {
		return &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := req.Err(); err != nil {
		return &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
	}
	_, ours, ok := s.ready()
	if !ok {
		return &wire.Error{Code: wire.CodeNoAgent, Message: "the daemon isn't connected to Rex"}
	}
	side, found := ours[p.Sidecar]
	if !found {
		return &wire.Error{Code: wire.CodeNoAgent, Message: "no sidecar " + p.Sidecar}
	}
	if old, found := s.diffs[p.Sidecar]; found {
		if err := s.close(ctx, side.Session, old); err != nil {
			return &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
		}
		delete(s.diffs, p.Sidecar)
	}
	file, err := writePatch(s.state, text)
	if err != nil {
		return &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
	}
	block, err := s.opener.open(ctx, openPane{
		instance: s.instance, session: side.Session, tab: side.Tab, label: diffLabel + filepath.Base(p.Path),
		folder: data.Root, args: []string{"diff", "--view", file},
		anchor: p.Sidecar, direction: rex.SplitHorizontal, side: "before", beside: p.Sidecar,
		share: func(string) float64 { return diffShare },
	})
	if err != nil {
		_ = os.Remove(file)
		return &wire.Error{Code: wire.CodeFailed, Message: err.Error()}
	}
	s.diffs[p.Sidecar] = block
	return nil
}

func diffFolder(state string) string { return filepath.Join(state, "diff") }

// writePatch keeps the text away from other users, as it can hold secrets.
func writePatch(state, text string) (string, error) {
	folder := diffFolder(state)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(folder, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(folder, "*.patch")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(text)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// removePatches removes the patch files that no diff split read, as a daemon
// that stopped before can have left some.
func removePatches(state string, log *slog.Logger) {
	found, _ := filepath.Glob(filepath.Join(diffFolder(state), "*.patch"))
	for _, file := range found {
		if err := os.Remove(file); err != nil {
			log.Warn("patch file not removed", "file", file, "err", err)
		}
	}
}
