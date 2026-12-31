// Package daemon is the one process that holds raptorpack's live state.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/config"
	"github.com/evgeny-golubev/raptorpack/internal/files"
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/snap"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// A daemon of another version has to understand it, so it never changes.
const methodStop = "stop"

// methodUninstall closes the sidecars, the ponds and our Dashboards and stops, since
// their Lua would start the daemon again.
const methodUninstall = "uninstall"

const (
	lockTimeout = 5 * time.Second
	lockPoll    = 20 * time.Millisecond
)

var errRunning = errors.New("another daemon is running")

// Run is the daemon, until ctx ends, a signal comes or a client stops it. When
// another one runs it returns nil at once, or takes over with replace.
func Run(ctx context.Context, p paths.Paths, version string, replace bool) error {
	ctx, stopSignals := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stopSignals()
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	if err := os.MkdirAll(p.State, 0o700); err != nil {
		return err
	}
	if err := secureFolder(p.State); err != nil {
		return err
	}
	// Released last, after the socket is gone, or it would be the next
	// daemon's socket that goes.
	lock, err := takeLock(ctx, p, replace)
	if errors.Is(err, errRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	file, err := openLog(p.Log())
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	level := &slog.LevelVar{}
	log := slog.New(slog.NewTextHandler(file, &slog.HandlerOptions{Level: level}))
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	writer, err := snap.New(p.Snap(), time.Now)
	if err != nil {
		return err
	}
	// The Lua blocks run this binary, since Rex gives them a short PATH.
	if err := files.Replace(p.SnapBin(), []byte(binary)); err != nil {
		return err
	}
	current := &settings{path: p.Settings(), log: log, level: level}
	current.load()
	ui, err := loadUI(p.UI())
	if err != nil {
		log.Warn("open panes and answers forgotten", "err", err)
	}

	s := newServer(version, log)
	s.handle(methodStop, func(context.Context, wire.Hello, json.RawMessage) (any, *wire.Error) {
		stop()
		return nil, nil
	})

	woken, pondWoken, resumeWoken := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	var conversation *talk
	var asked *questions
	m := newModel(version, log, func() {
		wake(woken)
		wake(pondWoken)
		wake(resumeWoken)
		conversation.tell()
		asked.focusChanged()
	})
	conversation = newTalk(ctx, p.Database(), m, ui, binary)
	m.showed = func() { conversation.look(m.seen()) }
	m.linked = func(up bool) {
		if err := writer.SetLink(up); err != nil {
			log.Warn("snapshots not rewritten", "err", err)
		}
	}
	defer conversation.close()
	conversation.handle(s)
	from := newSources(p)
	hubs := newHubs(ctx, conversation, p, from.adapters)
	hubs.handle(s)
	dash := newDashOpener(hubs, current)
	dash.handle(s)
	hubs.handleMessage(s)
	scheduled := newRoutines(hubs)
	scheduled.handle(s)
	conversation.answerFile, conversation.files = p.HubAnswer, from.adapters
	texts := newInbox()
	texts.files = from.adapters
	asked = newQuestions(from.adapters, m.status)
	asked.auto = newAutopilot(current, ui, log)
	asked.handle(s, conversation, scheduled.asAgent)
	asked.handleAsk(s, hubs, scheduled.asAgent)
	hubs.visited = asked.visited
	hubs.handleJump(s, dash)
	asked.handleAutopilot(s, conversation, scheduled.asAgent)
	texts.toolRan = asked.toolRan
	texts.handle(s, m.status, conversation.delivered)
	removePatches(p.State, log)
	sidecars := newSidecars(m, from, current, ui, binary, p.Home, p.State, woken)
	feed := newSnapfeed(ctx, m, conversation, from, writer, current.cached)
	sidecars.feed = feed
	sidecars.recorder = resumeWoken
	resuming := newRecorder(m, current, from.adapters, p.State, resumeWoken)
	reading := newDashboards(m, conversation, from, writer, current.cached, dash.opened)
	dash.woken, feed.dashboard = reading.woken, reading.woken
	panelRoutines := newRoutineView(conversation, feed.refresh)
	feed.routines, reading.routines = panelRoutines, panelRoutines
	feed.asks, reading.asks = asked, asked
	sidecars.handle(ctx, s)
	scheduled.handleOpen(s, dash, sidecars)
	strips := newPonds(sidecars, pondWoken)
	strips.handle(ctx, s)
	s.handle(methodUninstall, func(ctx context.Context, _ wire.Hello, _ json.RawMessage) (any, *wire.Error) {
		sidecars.closeAll(ctx)
		strips.closeAll(ctx)
		dash.closeAll()
		hubs.closeForms()
		stop()
		return nil, nil
	})

	listener, err := listen(p.Socket())
	if err == nil {
		var following sync.WaitGroup
		following.Go(func() { m.run(ctx, p.Home) })
		following.Go(func() { sidecars.run(ctx) })
		following.Go(func() { strips.run(ctx) })
		following.Go(func() { writer.Run(ctx) })
		following.Go(func() { conversation.run(ctx) })
		following.Go(func() { conversation.deliver(ctx, texts, from.adapters) })
		following.Go(func() { asked.run(ctx) })
		following.Go(func() { asked.watch(ctx, feed.refresh) })
		following.Go(func() { hubs.run(ctx) })
		following.Go(func() { scheduled.run(ctx) })
		following.Go(func() { panelRoutines.run(ctx) })
		following.Go(func() { reading.run(ctx) })
		following.Go(func() { resuming.run(ctx) })
		defer func() {
			stop()
			waitFor(&following, endTimeout)
			waitFor(&scheduled.background, endTimeout)
		}()
		log.Info("started", "version", version, "pid", os.Getpid())
		err = s.serve(ctx, listener)
	}
	if err != nil {
		log.Error("stopped", "err", err)
		return err
	}
	log.Info("stopped")
	return nil
}

// settings is config.toml. Every change of ours goes through it.
type settings struct {
	path  string
	log   *slog.Logger
	level *slog.LevelVar

	mu      sync.Mutex
	loaded  bool
	current config.Config
	failure string
}

// load reads the file again. With an error in it the settings from before stay,
// or the defaults at the start.
func (s *settings) load() config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := config.Load(s.path)
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	if failure != "" && failure != s.failure {
		s.log.Error("settings not used", "err", err)
	}
	s.failure = failure
	if err == nil || !s.loaded {
		s.current, s.loaded = next, true
		s.level.Set(next.Log.Level.Level)
	}
	return s.current
}

// cached is what load last read, without reading the file again.
func (s *settings) cached() config.Config {
	s.mu.Lock()
	loaded, current := s.loaded, s.current
	s.mu.Unlock()
	if !loaded {
		return s.load()
	}
	return current
}

// autopilot fails while the file has an error, though its other settings stay as before.
func (s *settings) autopilot() (config.Autopilot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != "" {
		return config.Autopilot{}, errors.New(s.failure)
	}
	return s.current.Autopilot, nil
}

func (s *settings) setAutoShow(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return config.Set(s.path, "sidecar.auto_show", on)
}

// Stop stops the running daemon, of any version, waits until it has ended, and
// tells whether one ran.
func Stop(ctx context.Context, p paths.Paths) (ran bool, err error) {
	err = secureFolder(p.State)
	if err == nil {
		_, err = os.Lstat(p.Lock())
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	lock, ran, err := stop(ctx, p)
	if err != nil {
		return ran, err
	}
	return ran, lock.Close()
}

// StopForUninstall is StopAndHold that first has the daemon close its blocks. A
// daemon that doesn't know how is stopped all the same. Without a state folder
// it makes none.
func StopForUninstall(ctx context.Context, p paths.Paths) (unlock func(), err error) {
	callCtx, cancel := context.WithTimeout(ctx, lockTimeout)
	if c, err := wire.Dial(callCtx, p.Socket(), wire.Hello{Role: "stop"}); err == nil {
		_ = c.Call(callCtx, methodUninstall, nil, nil)
		c.Close()
	}
	cancel()
	if _, err := os.Lstat(p.State); errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil
	}
	lock, _, err := StopAndHold(ctx, p)
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.Close() }, nil
}

// StopAndHold is Stop that keeps the lock, so that no daemon starts until its
// Close.
func StopAndHold(ctx context.Context, p paths.Paths) (lock *os.File, ran bool, err error) {
	if err := os.MkdirAll(p.State, 0o700); err != nil {
		return nil, false, err
	}
	if err := secureFolder(p.State); err != nil {
		return nil, false, err
	}
	return stop(ctx, p)
}

// stop tells by the lock whether a daemon ran, since one that is starting has
// the lock before it listens.
func stop(ctx context.Context, p paths.Paths) (*os.File, bool, error) {
	if lock, err := tryLock(p.Lock()); !errors.Is(err, errRunning) {
		return lock, false, err
	}
	lock, err := takeLock(ctx, p, true)
	return lock, true, err
}

// Path adds the folders where git, gh, viewers and plugins may be to path,
// since Rex starts programs with a short one. RAPTORPACK_FIXED_PATH=1 keeps
// path, so hermetic tests can't reach the real programs.
func Path(path, home string) string {
	if os.Getenv("RAPTORPACK_FIXED_PATH") == "1" {
		return path
	}
	folders := filepath.SplitList(path)
	for _, folder := range []string{
		"/opt/homebrew/bin", "/usr/local/bin",
		filepath.Join(home, ".local", "bin"), filepath.Join(home, ".cargo", "bin"),
	} {
		if !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	return strings.Join(folders, string(filepath.ListSeparator))
}

// secureFolder keeps other users away from the socket, which takes commands
// from everyone who can open it.
func secureFolder(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s must be a folder, not a link or a file", path)
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); !ok || int(owner.Uid) != os.Geteuid() {
		return fmt.Errorf("%s belongs to another user", path)
	}
	if info.Mode().Perm() == 0o700 {
		return nil
	}
	return os.Chmod(path, 0o700)
}

// takeLock returns the locked file, whose Close releases it. When another
// daemon has it, it is asked to stop, or without replace gives errRunning. One
// that doesn't listen is starting or stopping, so that is tried again.
func takeLock(ctx context.Context, p paths.Paths, replace bool) (*os.File, error) {
	ctx, cancel := context.WithTimeout(ctx, lockTimeout)
	defer cancel()
	for {
		lock, err := tryLock(p.Lock())
		if !errors.Is(err, errRunning) {
			return lock, err
		}
		if replace {
			err = askToStop(ctx, p.Socket())
			if refused, ok := errors.AsType[*wire.Error](err); ok {
				return nil, fmt.Errorf("the running daemon doesn't stop: %w", refused)
			}
			if errors.Is(err, wire.ErrSandboxed) {
				return nil, err
			}
		} else if conn, dialErr := net.Dial("unix", p.Socket()); dialErr == nil {
			_ = conn.Close()
			return nil, errRunning
		}
		select {
		case <-ctx.Done():
			if replace {
				return nil, fmt.Errorf("the running daemon didn't stop: %w", ctx.Err())
			}
			return nil, errRunning
		case <-time.After(lockPoll):
		}
	}
}

func tryLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return file, nil
	}
	_ = file.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, errRunning
	}
	return nil, fmt.Errorf("lock %s: %w", path, err)
}

func askToStop(ctx context.Context, socket string) error {
	c, err := wire.Dial(ctx, socket, wire.Hello{Role: "stop"})
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Call(ctx, methodStop, nil, nil)
}

// listen replaces a socket that a killed daemon left. Only the one with the
// lock may call it.
func listen(socket string) (net.Listener, error) {
	if info, err := os.Lstat(socket); err == nil && info.Mode().Type() == fs.ModeSocket {
		if err := os.Remove(socket); err != nil {
			return nil, err
		}
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return listener, nil
}
