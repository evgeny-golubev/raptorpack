package view

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/evgeny-golubev/raptorpack/internal/ui"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const (
	leafFormula  = "deepanshumishraa/tap/leaf"
	leafQuestion = "\n  leaf isn't installed. It shows diffs, Markdown, pictures and documents better.\n\n" +
		"  i  Install it now: brew install " + leafFormula + "\n" +
		"  n  Not now\n" +
		"  d  Don't ask again\n"

	fileWaits = 30 * time.Second // for a key, before the file is shown without one
	noneWaits = time.Hour
)

// InstallLeaf asks whether to install leaf, also after an earlier "Don't ask
// again".
func InstallLeaf(ctx context.Context, s Screen) error {
	return untilClosed(ctx, func(ctx context.Context) error {
		s.settle(ctx)
		if find("leaf") {
			return s.notice(ctx, "leaf is installed already.")
		}
		if !find("brew") {
			return s.notice(ctx, "Homebrew isn't installed. https://leaf.dipxsy.app has other ways to install leaf.")
		}
		if err := s.askLeaf(ctx, noneWaits, ""); err != nil || !find("leaf") {
			return err
		}
		return s.notice(ctx, "leaf is installed. Diffs, Markdown, pictures and documents open in it from now on.")
	})
}

// offerLeaf is for what leaf would show better. It asks once in a tab, and only
// when the answer can be saved and Homebrew is there.
func (s Screen) offerLeaf(ctx context.Context) {
	if find("leaf") || !find("brew") || s.Daemon == nil {
		return
	}
	var offer wire.LeafOffer
	if err := s.Daemon(ctx, wire.MethodLeafOffer, nil, &offer); err != nil || !offer.Ask {
		return
	}
	// The daemon logs an answer that it can't save.
	_ = s.askLeaf(ctx, fileWaits, fmt.Sprintf("\n  Without an answer, it opens without leaf in %.0f seconds.\n", fileWaits.Seconds()))
}

func (s Screen) askLeaf(ctx context.Context, limit time.Duration, note string) error {
	answer := s.key(ctx, limit, leafQuestion+note)
	if answer != 'i' && answer != 'd' {
		return nil
	}
	err := wire.ErrNotRunning
	if s.Daemon != nil {
		err = s.Daemon(ctx, wire.MethodLeafNever, wire.LeafNever{On: answer == 'd'}, nil)
	}
	if answer == 'i' {
		s.installLeaf(ctx, limit)
		return nil
	}
	if err != nil {
		return fmt.Errorf("the answer wasn't saved: %w", err)
	}
	return nil
}

// installLeaf shows Homebrew's output, and waits after a failure, since the next
// viewer clears the screen.
func (s Screen) installLeaf(ctx context.Context, limit time.Duration) {
	_, _ = io.WriteString(s.Out, "\n")
	err := s.run(ctx, nil, "brew", "install", leafFormula)
	if find("leaf") {
		return
	}
	if err == nil {
		err = errors.New("it isn't there after the installation")
	}
	s.key(ctx, limit, "\n  leaf wasn't installed: "+ui.Clean(err.Error())+". Press any key to go on.\n")
}

// key shows the text and waits for a key. It gives 0 without one in time, and
// without a terminal.
func (s Screen) key(ctx context.Context, limit time.Duration, text string) byte {
	in, ok := s.In.(*os.File)
	if !ok {
		return 0
	}
	terminal := int(in.Fd())
	before, err := unix.IoctlGetTermios(terminal, unix.TIOCGETA)
	if err != nil {
		return 0
	}
	// Reads return at once, also without a key: one that waits in the background
	// would take the next viewer's first key.
	now := *before
	now.Lflag &^= unix.ICANON | unix.ECHO | unix.ISIG
	now.Cc[unix.VMIN], now.Cc[unix.VTIME] = 0, 0
	if err := unix.IoctlSetTermios(terminal, unix.TIOCSETA, &now); err != nil {
		return 0
	}
	defer func() { _ = unix.IoctlSetTermios(terminal, unix.TIOCSETA, before) }()
	typed := make([]byte, 16) // a special key sends several bytes at once
	typedKey := func() bool {
		n, _ := unix.Read(terminal, typed)
		return n > 0
	}
	for typedKey() { // what was typed before the question is no answer to it
	}

	_, _ = io.WriteString(s.Out, text)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for !typedKey() {
		if !sleep(ctx, 30*time.Millisecond) {
			return 0
		}
	}
	return typed[0]
}
