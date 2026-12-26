package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/evgeny-golubev/raptorpack/internal/hub"
	"github.com/evgeny-golubev/raptorpack/internal/routine"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// handleOpen is for `raptorpack routine open`, which the sidecar and the Dashboard run.
func (r *routines) handleOpen(to *server, dash *dashOpener, answers *sidecars) {
	open := func(ctx context.Context, who talker, p wire.RoutineOpen) (any, error) {
		if err := r.userOnly(ctx, who, "open", p.Name); err != nil {
			return nil, err
		}
		found, err := r.all.Get(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		run, err := runToOpen(found, p.Run)
		if err != nil {
			return nil, err
		}
		block := cmp.Or(p.Block, who.pane)
		if run.State != routine.Running {
			text, err := runText(found.Name, run)
			if err != nil {
				return nil, err
			}
			return nil, answers.openAnswer(r.hubs.ctx, ctx, block, found.Name, text)
		}
		if err := r.hubs.goTo(ctx, run); err != nil {
			return nil, err
		}
		return nil, dash.closeOne(ctx, block, true)
	}
	r.hubs.talk.serve(to, map[string]talkMethod{wire.MethodRoutineOpen: taking(open)})
}

// runToOpen is the run with the ID, or without one that which goes on, else the newest.
func runToOpen(r routine.Routine, id int64) (routine.Run, error) {
	if id != 0 {
		i, err := runIndex(r, id)
		if err != nil {
			return routine.Run{}, err
		}
		return r.Runs[i], nil
	}
	if len(r.Runs) == 0 {
		return routine.Run{}, fmt.Errorf("%s has no runs yet", r.Name)
	}
	i := slices.IndexFunc(r.Runs, func(run routine.Run) bool { return run.State == routine.Running })
	return r.Runs[max(0, i)], nil
}

// runText is what an ended run has to read, safe for a terminal.
func runText(name string, run routine.Run) (string, error) {
	text := run.Answer
	switch {
	case run.State == routine.Skipped:
		return "", fmt.Errorf("run %d of %s was skipped, as the one before it was still going", run.ID, name)
	case run.State == routine.Failed:
		text = "Failed: " + run.Error + "\n"
		if run.Answer != "" {
			text += "\n" + run.Answer
		}
	case text == "":
		return "", fmt.Errorf("run %d of %s gave no answer", run.ID, name)
	}
	return hub.Plain(text), nil
}

// goTo shows the agent of a run that goes on.
func (h *hubs) goTo(ctx context.Context, run routine.Run) error {
	switch {
	case run.HubRun == "" && run.Block == "":
		return errors.New("the run is just starting, so try again")
	case run.HubRun == "":
		return h.jump(ctx, run.Block)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	started, at, err := h.opened(run.HubRun)
	if err != nil {
		return err
	}
	defer h.talk.tell()
	return h.show(at, started.Block, "the agent")
}

// openAnswer opens a routine's answer in a float over the tab of block, in place of the last
// one. It opens nothing once req, the call's context, is done.
func (s *sidecars) openAnswer(ctx, req context.Context, block, name, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := req.Err(); err != nil {
		return err
	}
	if _, _, ok := s.ready(); !ok {
		return errNoRex
	}
	panes := s.model.allPanes().panes
	i := slices.IndexFunc(panes, func(p rexPane) bool { return p.block == block })
	if i < 0 {
		return errors.New("the pane to open the answer over isn't in Rex: name one with --block")
	}
	if err := s.closeAnswer(ctx); err != nil {
		return err
	}
	var err error
	s.answer, err = s.view(ctx, text, openPane{
		session: panes[i].session, tab: panes[i].window, label: viewLabel + ui.Clean(name), folder: s.home, bounds: hubBounds, focus: true,
	})
	return err
}

func (s *sidecars) closeAnswer(ctx context.Context) error {
	if s.answer == "" {
		return nil
	}
	if err := s.close(ctx, s.ui.panes(s.instance)[s.answer].Session, s.answer); err != nil {
		return err
	}
	s.answer = ""
	return nil
}
