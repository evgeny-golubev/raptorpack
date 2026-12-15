package daemon

import (
	"errors"
	"io/fs"
	"os"
	"runtime/debug"
)

// The log and the one before it stay under 5 MB together.
const maxLog = 5_000_000 / 2

// logFile isn't safe for several goroutines at once; slog's handler writes one
// line at a time.
type logFile struct {
	path string
	file *os.File
	size int64
}

func openLog(path string) (*logFile, error) {
	l := &logFile{path: path}
	return l, l.open()
}

func (l *logFile) open() error {
	file, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err == nil {
		// Rex may start the daemon with stderr going nowhere, and a crash
		// would leave no trace.
		err = debug.SetCrashOutput(file, debug.CrashOptions{})
	}
	if err != nil {
		_ = file.Close()
		return err
	}
	if l.file != nil {
		_ = l.file.Close()
	}
	l.file, l.size = file, info.Size()
	return nil
}

func (l *logFile) Write(line []byte) (int, error) {
	if l.size > 0 && l.size+int64(len(line)) > maxLog {
		if err := os.Rename(l.path, l.path+".old"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.file.Write(line)
	l.size += int64(n)
	return n, err
}

func (l *logFile) Close() error { return l.file.Close() }
