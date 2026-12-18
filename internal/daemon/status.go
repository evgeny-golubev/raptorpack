package daemon

import (
	"context"
	"slices"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const agentFilesLimit = 2 * time.Second // for all panes of one answer, as `raptorpack status` waits only 5

// agentFiles are what the agents themselves keep of their sessions.
type agentFiles map[agent.Kind]agent.Adapter

// session is nil when none is known, or its files can't be read.
func (f agentFiles) session(ctx context.Context, a wire.AgentPane) *agent.Session {
	adapter := f[agent.Kind(a.Agent)]
	if adapter == nil {
		return nil
	}
	found, err := adapter.Session(ctx, agent.Pane{Identity: identity(a), Folder: a.Folder, Title: a.Title})
	if err != nil {
		return nil
	}
	return found
}

// withStates gives the panes with the states that the files tell when Rex doesn't know.
// Some agents tell a question to the user only in their files, so that wins over Rex
// too. It reads them anew, so it's only for an answer that someone waits for.
func (f agentFiles) withStates(ctx context.Context, panes []wire.AgentPane) []wire.AgentPane {
	ctx, cancel := context.WithTimeout(ctx, agentFilesLimit)
	defer cancel()
	type answer struct {
		pane  int
		found *agent.Session
	}
	answers, asked := make(chan answer, len(panes)), 0
	for i, a := range panes {
		if a.State == rex.PaneBlocked {
			continue
		}
		asked++
		// Another reader can hold an adapter for longer than ctx lasts.
		go func() { answers <- answer{i, f.session(ctx, a)} }()
	}
	all := slices.Clone(panes)
	for range asked {
		select {
		case got := <-answers:
			if got.found == nil || got.found.State == agent.Unknown {
				continue
			}
			if got.found.State == agent.Blocked || all[got.pane].State == rex.PaneUnknown {
				all[got.pane].State = string(got.found.State) // the same words
			}
		case <-ctx.Done():
			return all
		}
	}
	return all
}
