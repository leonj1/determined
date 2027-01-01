package clients

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// clock is the slice of time-reading behaviour FileLogSink needs. Declaring it
// locally keeps clients free of any dependency on the services package.
type clock interface {
	Now() time.Time
}

// FileLogSink writes each iteration to its own timestamped file in a directory.
type FileLogSink struct {
	dir   string
	clock clock
}

// NewFileLogSink constructs a FileLogSink writing into dir.
func NewFileLogSink(dir string, clock clock) FileLogSink {
	return FileLogSink{dir: dir, clock: clock}
}

// OpenIteration creates <dir>/iter-NNNN-YYYYMMDD-HHMMSS.log for the iteration,
// adding a numeric suffix if an invocation already claimed that name.
func (s FileLogSink) OpenIteration(iteration int) (io.WriteCloser, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	stamp := s.clock.Now().Format("20060102-150405")
	stem := fmt.Sprintf("iter-%04d-%s", iteration, stamp)
	return createUniqueLog(s.dir, stem, ".log")
}

// OpenVerification creates a separate verifier log for the iteration, adding a
// numeric suffix if an invocation already claimed that name.
func (s FileLogSink) OpenVerification(iteration int) (io.WriteCloser, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	stamp := s.clock.Now().Format("20060102-150405")
	stem := fmt.Sprintf("iter-%04d-verify-%s", iteration, stamp)
	return createUniqueLog(s.dir, stem, ".log")
}

// createUniqueLog exclusively creates stem+ext, falling back to numbered names
// so a second invocation in the same second never truncates an existing log.
func createUniqueLog(dir, stem, ext string) (io.WriteCloser, error) {
	for attempt := 1; ; attempt++ {
		name := stem + ext
		if attempt > 1 {
			name = fmt.Sprintf("%s-%d%s", stem, attempt, ext)
		}
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
}
