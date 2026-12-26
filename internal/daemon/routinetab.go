package daemon

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// routineTab finds the tab for a run of the routine, or opens one in the background:
// the one with its tab name, else one with an agent in its folder. Hold mu.
func (h *hubs) routineTab(r routine.Routine) (runTab, error) {
	if _, err := h.folder(r.Folder, "", ""); err != nil {
		return runTab{}, err
	}
	target, err := filepath.EvalSymlinks(r.Folder) // Rex tells a program's folder without links
	if err != nil {
		return runTab{}, err
	}
	server := h.model.status().Rex
	if !server.Connected {
		return runTab{}, errNoRex
	}
	views, err := newDashOpener(h, nil).views()
	if err != nil {
		return runTab{}, err
	}
	inFolder, withAgent := map[string]bool{}, map[string]bool{} // tabs
	for _, p := range h.model.allPanes().panes {
		if p.cwd == r.Folder || p.cwd == target {
			inFolder[p.window] = true
			withAgent[p.window] = withAgent[p.window] || p.agent.Kind != ""
		}
	}

	sessions := slices.DeleteFunc(slices.Clone(views), func(v rex.View) bool {
		if r.Session != "" {
			return v.Label != r.Session
		}
		return !slices.ContainsFunc(v.Windows, func(w rex.Window) bool { return inFolder[w.WindowID] })
	})
	if r.Session == "" && len(sessions) == 0 && len(views) > 0 {
		sessions = views[:1]
	}
	name := cmp.Or(r.Tab, filepath.Base(r.Folder))
	session, window := findTab(sessions, r.LastWindow, func(w rex.Window) bool { return w.Label == name })
	if window == "" {
		session, window = findTab(sessions, r.LastWindow, func(w rex.Window) bool { return withAgent[w.WindowID] })
	}
	if window == "" {
		if len(sessions) > 0 {
			session = sessions[0].SessionID
		}
		session, window, err = h.opener.openShell(h.ctx, session, cmp.Or(r.Session, filepath.Base(r.Folder)), name, r.Folder)
		if err != nil {
			return runTab{}, err
		}
	}
	tab, err := h.knownTab(server, window)
	return runTab{tab, server, session}, err
}

// findTab gives the tab last when it fits, else the first one that does, or nothing.
func findTab(sessions []rex.View, last string, fits func(rex.Window) bool) (session, window string) {
	for _, v := range sessions {
		for _, w := range v.Windows {
			if fits(w) && (window == "" || w.WindowID == last) {
				session, window = v.SessionID, w.WindowID
			}
		}
	}
	return session, window
}

// knownTab waits until the conversation has the tab, which it gets from the model.
func (h *hubs) knownTab(server wire.RexStatus, window string) (threads.Tab, error) {
	late := time.After(h.newTab)
	for {
		news := h.talk.next()
		if err := h.talk.update(h.ctx); err != nil {
			return threads.Tab{}, err
		}
		tab, err := h.talk.threads.TabOf(h.ctx, window)
		switch {
		case err != nil:
			return threads.Tab{}, err
		case h.model.status().Rex != server:
			return threads.Tab{}, errNoRex
		case tab.ID != 0:
			return tab, nil
		}
		select {
		case <-h.ctx.Done():
			return threads.Tab{}, h.ctx.Err()
		case <-news:
		case <-late:
			return threads.Tab{}, fmt.Errorf("the conversation doesn't know the tab %s after %s, so try again", window, h.newTab)
		}
	}
}
