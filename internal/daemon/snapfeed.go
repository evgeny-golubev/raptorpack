package daemon

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/evgeny-golubev/raptorpack/internal/snap"
)

const sidecarKind = "sidecar"

// snapfeed writes the snapshot file of each sidecar's window, for the Lua block
// to read.
type snapfeed struct {
	ctx    context.Context
	model  *model
	talk   *talk
	from   *sources
	writer *snap.Writer

	mu    sync.Mutex
	feeds map[string]*feeding // by the sidecar's block
}

type feeding struct {
	name string // of the files
	stop context.CancelFunc
	done chan struct{}
}

// newSnapfeed's followers end with ctx at the latest.
func newSnapfeed(ctx context.Context, m *model, t *talk, from *sources, writer *snap.Writer) *snapfeed {
	return &snapfeed{ctx: ctx, model: m, talk: t, from: from, writer: writer, feeds: map[string]*feeding{}}
}

func (s *snapfeed) start(block, window string) {
	s.stop(block)
	name := snap.FileName(window)
	ctx, cancel := context.WithCancel(s.ctx)
	f := &feeding{name: name, stop: cancel, done: make(chan struct{})}
	follow := newFollower(s.model, s.talk, s.from, block, func(data json.RawMessage) {
		if err := s.writer.Write(name, sidecarKind, data); err != nil {
			s.model.log.Warn("snapshot not written", "window", window, "err", err)
		}
	})
	s.mu.Lock()
	s.feeds[block] = f
	s.mu.Unlock()
	go func() {
		defer close(f.done)
		follow.run(ctx)
	}()
}

// stop returns once the follower can write no more, so the files stay gone.
func (s *snapfeed) stop(block string) {
	s.mu.Lock()
	f := s.feeds[block]
	delete(s.feeds, block)
	shared := false // with another sidecar in the window
	for _, other := range s.feeds {
		shared = shared || f != nil && other.name == f.name
	}
	s.mu.Unlock()
	if f == nil {
		return
	}
	f.stop()
	<-f.done
	if shared {
		return
	}
	if err := s.writer.Remove(f.name); err != nil {
		s.model.log.Warn("snapshot not removed", "file", f.name, "err", err)
	}
}
