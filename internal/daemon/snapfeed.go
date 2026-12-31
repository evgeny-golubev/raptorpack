package daemon

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
)

const sidecarKind = "sidecar"

// snapfeed writes the snapshot file of each window that a block reads, such as
// a sidecar or a pond. One follower feeds all the readers of a window.
type snapfeed struct {
	ctx      context.Context
	model    *model
	talk     *talk
	from     *sources
	writer   *snap.Writer
	settings func() config.Config

	routines  *routineView // nil in most tests, as the next two
	asks      *questions
	dashboard chan struct{} // woken when the settings, routines or held questions changed

	mu      sync.Mutex
	feeds   map[string]*feeding // by window
	windows map[string]string   // of each reader block
}

type feeding struct {
	name    string // of the files
	readers map[string]bool
	follow  *follower
	stop    context.CancelFunc
	done    chan struct{}
}

// newSnapfeed's followers end with ctx at the latest.
func newSnapfeed(ctx context.Context, m *model, t *talk, from *sources, writer *snap.Writer, settings func() config.Config) *snapfeed {
	return &snapfeed{
		ctx: ctx, model: m, talk: t, from: from, writer: writer, settings: settings,
		feeds: map[string]*feeding{}, windows: map[string]string{},
	}
}

// start feeds the reader block from this window's file, and stops its feed of
// another window.
func (s *snapfeed) start(reader, window string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if was, found := s.windows[reader]; found && was == window {
		return
	}
	s.drop(reader)
	s.windows[reader] = window
	if f := s.feeds[window]; f != nil {
		f.readers[reader] = true
		return
	}
	name := snap.FileName(window)
	ctx, cancel := context.WithCancel(s.ctx)
	follow := newFollower(s.model, s.talk, s.from, window, s.settings, func(data json.RawMessage) {
		if err := s.writer.Write(name, sidecarKind, data); err != nil {
			s.model.log.Warn("snapshot not written", "window", window, "err", err)
		}
	})
	follow.routines, follow.asks = s.routines, s.asks
	f := &feeding{name: name, readers: map[string]bool{reader: true}, follow: follow, stop: cancel, done: make(chan struct{})}
	s.feeds[window] = f
	go func() {
		defer close(f.done)
		follow.run(ctx)
	}()
}

// feed is the one of the reader's window, or nil.
func (s *snapfeed) feed(reader string) *feeding {
	s.mu.Lock()
	defer s.mu.Unlock()
	window, found := s.windows[reader]
	if !found {
		return nil
	}
	return s.feeds[window]
}

// refresh has every follower and the Dashboard look again at once, as the
// settings, routines or held questions changed.
func (s *snapfeed) refresh() {
	wake(s.dashboard)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.feeds {
		wake(f.follow.woken)
	}
}

// pin shows that agent in the details of the sidecar's window, and is false
// when the sidecar has no feed.
func (s *snapfeed) pin(sidecar, agent string) bool {
	f := s.feed(sidecar)
	if f == nil {
		return false
	}
	f.follow.pin(agent)
	return true
}

func (s *snapfeed) stop(reader string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop(reader)
}

// drop ends the reader's feed of its window. With the window's last reader it
// returns once the follower can write no more, so the files stay gone; it holds
// the lock until then, so a new feed of the window can't write them meanwhile.
func (s *snapfeed) drop(reader string) {
	window, found := s.windows[reader]
	if !found {
		return
	}
	delete(s.windows, reader)
	f := s.feeds[window]
	delete(f.readers, reader)
	if len(f.readers) > 0 {
		return
	}
	delete(s.feeds, window)
	f.stop()
	<-f.done
	if err := s.writer.Remove(f.name); err != nil {
		s.model.log.Warn("snapshot not removed", "file", f.name, "err", err)
	}
}
