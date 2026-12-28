// The multi-part writer: Writer distributes a continuous byte stream across
// fixed-size part files.

package container

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// SplitWriteBufferSize is the buffered writer size used before split output writes.
const SplitWriteBufferSize = 32 * 1024 * 1024

// NameFunc is called to produce the file path for each part.
// seq is the 1-based sequence number.
type NameFunc func(seq int) string

// Writer writes data to a series of sequentially named files.
// Each file is at most maxBytes bytes. When a file is full, it is closed and
// the next file is opened transparently.
type Writer struct {
	nameFunc     NameFunc
	maxBytes     int64
	seq          int
	written      int64
	current      *os.File
	paths        []string
	onPartOpened func(seq int, path string)
	syncOnClose  bool
}

// NewWriter creates a Writer. maxBytes is the maximum number of bytes per part.
// By default each finalized part is flushed to disk before being closed; use
// SetSyncOnClose to disable this when durability is enforced elsewhere.
func NewWriter(nameFunc NameFunc, maxBytes int64) *Writer {
	return &Writer{
		nameFunc:    nameFunc,
		maxBytes:    maxBytes,
		syncOnClose: true,
	}
}

// SetPartOpenedHook registers a callback invoked when a new part file is opened.
func (s *Writer) SetPartOpenedHook(hook func(seq int, path string)) {
	s.onPartOpened = hook
}

// SetSyncOnClose controls whether each finalized part is flushed to disk with
// Sync before it is closed. It defaults to true. Disable it only where
// durability does not matter, such as in tests.
func (s *Writer) SetSyncOnClose(enabled bool) {
	s.syncOnClose = enabled
}

// Write implements io.Writer. It splits data across files as needed.
func (s *Writer) Write(p []byte) (int, error) {
	if s.maxBytes <= 0 {
		return 0, problem.Errorf("The size of the backup's files is invalid: %d bytes.", s.maxBytes).WithRemedy("Set split_size_mb in config.yaml to a value greater than 0.")
	}

	total := 0
	for len(p) > 0 {
		if s.current == nil {
			if err := s.openNext(); err != nil {
				return total, err
			}
		}

		remaining := s.maxBytes - s.written
		n := int64(len(p))
		if n > remaining {
			n = remaining
		}

		written, err := s.current.Write(p[:n])
		total += written
		s.written += int64(written)
		p = p[written:]

		if err != nil {
			return total, writeError(s.current.Name(), err)
		}

		if s.written >= s.maxBytes {
			if err := s.closeCurrent(); err != nil {
				return total, err
			}
		}
	}
	return total, nil
}

// Close closes the current open part file (if any).
func (s *Writer) Close() error {
	return s.closeCurrent()
}

// Paths returns the paths of all created part files in order.
func (s *Writer) Paths() []string {
	return s.paths
}

func (s *Writer) openNext() error {
	// The preflight only estimates the number of parts. A part above the
	// limit has a name nothing reads, so the set would look incomplete.
	if s.seq >= naming.MaxPartSequence {
		return problem.Errorf("The backup needs more than %d files of %d MB.", naming.MaxPartSequence, s.maxBytes>>20).WithRemedy("Set a larger split_size_mb in config.yaml, then start the backup again.")
	}
	s.seq++
	path := filepath.Clean(s.nameFunc(s.seq))

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return writeError(path, err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return writeError(path, err)
	}

	s.current = f
	s.written = 0
	s.paths = append(s.paths, path)
	if s.onPartOpened != nil {
		s.onPartOpened(s.seq, path)
	}
	return nil
}

func (s *Writer) closeCurrent() error {
	if s.current == nil {
		return nil
	}

	// Flush part data to disk before closing so a completed backup survives a
	// power loss. The names follow once the parts have their final ones
	// (fsx.Flusher.Renamed).
	path := s.current.Name()
	var syncErr error
	if s.syncOnClose {
		syncErr = s.current.Sync()
	}
	closeErr := s.current.Close()
	s.current = nil
	if err := errors.Join(syncErr, closeErr); err != nil {
		if syncErr != nil {
			err = syncErr // the close fails for the same reason
		}
		return writeError(path, err)
	}
	return nil
}

// writeError returns the error of a part file that can't be written.
func writeError(path string, err error) error {
	return problem.Errorf("The backup file %s can't be written: %w.", problem.Path(path), err).WithRemedy("Check the free space of the backup directory, and the connection to its drive.")
}
