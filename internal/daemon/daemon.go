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
	"github.com/evgeny-golubev/raptorpack/internal/paths"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// A daemon of another version has to understand it, so it never changes.
const methodStop = "stop"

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

	cfg, configErr := config.Load(p.Settings())
	file, err := openLog(p.Log())
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	log := slog.New(slog.NewTextHandler(file, &slog.HandlerOptions{Level: cfg.Log.Level.Level}))
	if configErr != nil {
		log.Error("settings not used", "err", configErr)
	}

	s := newServer(version, log)
	s.handle(methodStop, func(context.Context, wire.Hello, json.RawMessage) (any, *wire.Error) {
		stop()
		return nil, nil
	})

	m := newModel(version, log, func() { s.publish(wire.EventStatus, nil) })
	newInbox().handle(s, m.status)

	listener, err := listen(p.Socket())
	if err == nil {
		var following sync.WaitGroup
		following.Go(func() { m.run(ctx, p.Home) })
		defer func() {
			stop()
			waitFor(&following, endTimeout)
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

// Stop stops the running daemon, of any version, and waits until it has ended.
func Stop(ctx context.Context, p paths.Paths) error {
	err := secureFolder(p.State)
	if err == nil {
		_, err = os.Lstat(p.Lock())
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	lock, err := takeLock(ctx, p, true)
	if err != nil {
		return err
	}
	return lock.Close()
}

// Path adds the folders where git, gh, viewers and plugins may be to path,
// since Rex starts programs with a short one.
func Path(path, home string) string {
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
