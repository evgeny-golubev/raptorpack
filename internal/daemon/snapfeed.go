package daemon

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
)

const sidecarKind = "sidecar"

// snapfeed writes the snapshot file of each sidecar's window, for the Lua block
// to read.
type snapfeed struct {
	ctx      context.Context
	model    *model
	talk     *talk
	from     *sources
	writer   *snap.Writer
	settings func() config.Config

	mu    sync.Mutex
	feeds map[string]*feeding // by the sidecar's block
}

type feeding struct {
	name   string // of the files
	follow *follower
	stop   context.CancelFunc
	done   chan struct{}
}

// newSnapfeed's followers end with ctx at the latest.
func newSnapfeed(ctx context.Context, m *model, t *talk, from *sources, writer *snap.Writer, settings func() config.Config) *snapfeed {
	return &snapfeed{ctx: ctx, model: m, talk: t, from: from, writer: writer, settings: settings, feeds: map[string]*feeding{}}
}

func (s *snapfeed) start(block, window string) {
	s.stop(block)
	name := snap.FileName(window)
	ctx, cancel := context.WithCancel(s.ctx)
	follow := newFollower(s.model, s.talk, s.from, block, s.settings, func(data json.RawMessage) {
		if err := s.writer.Write(name, sidecarKind, data); err != nil {
			s.model.log.Warn("snapshot not written", "window", window, "err", err)
		}
	})
	f := &feeding{name: name, follow: follow, stop: cancel, done: make(chan struct{})}
	s.mu.Lock()
	s.feeds[block] = f
	s.mu.Unlock()
	go func() {
		defer close(f.done)
		follow.run(ctx)
	}()
}

// refresh has every follower look again at once, as the settings changed.
func (s *snapfeed) refresh() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.feeds {
		wake(f.follow.woken)
	}
}

// pin shows that agent in the sidecar's details, and is false when the sidecar
// has no feed.
func (s *snapfeed) pin(sidecar, agent string) bool {
	s.mu.Lock()
	f := s.feeds[sidecar]
	s.mu.Unlock()
	if f == nil {
		return false
	}
	f.follow.pin(agent)
	return true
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
