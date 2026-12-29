//go:build windows

package blocks

import (
	"errors"
	"io"
	"os"
	"sort"
	"sync"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"

	"golang.org/x/sys/windows"
)

// Parts are the part files of a set as one io.ReaderAt. All of them are open
// from Open to Close, and nobody can delete, rename or change them meanwhile.
// Many goroutines may read at once.
type Parts struct {
	files []*part
	size  int64
}

type part struct {
	path  string
	start int64 // where it begins in the set
	size  int64

	mu     sync.RWMutex
	file   *os.File
	closed bool
}

// errChanged says that a part is no longer the one that was opened.
var errChanged = errors.New("the file is another one than before")

// OpenParts opens the part files paths, in their order.
func OpenParts(paths []string) (*Parts, error) {
	p := &Parts{}
	for _, name := range paths {
		f, err := openPart(name)
		if err != nil {
			p.Close()
			return nil, problem.Errorf("The backup file %s can't be opened: %w.", problem.Path(name), err).WithRemedy("Check that the file exists and that you may read it.")
		}
		p.files = append(p.files, &part{path: name, start: p.size, file: f})
		fi, err := f.Stat()
		if err != nil {
			p.Close()
			return nil, problem.Errorf("The backup file %s can't be read: %w.", problem.Path(name), err).WithRemedy("Check that the file exists and that you may read it.")
		}
		p.files[len(p.files)-1].size = fi.Size()
		p.size += fi.Size()
	}
	return p, nil
}

// openPart opens a file so that others can only read it: a deletion fails as
// long as it is open.
func openPart(name string) (*os.File, error) {
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(wide, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_RANDOM_ACCESS, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), name), nil
}

// Size is the size of all parts together.
func (p *Parts) Size() int64 { return p.size }

// Close closes the files; reads fail from then on.
func (p *Parts) Close() {
	for _, f := range p.files {
		f.mu.Lock()
		f.closed = true
		if f.file != nil {
			f.file.Close() //nolint:errcheck // it was only read
			f.file = nil
		}
		f.mu.Unlock()
	}
}

// ReadAt fills b from off, or fails.
func (p *Parts) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(b)) > p.size {
		return 0, io.ErrUnexpectedEOF
	}
	total := 0
	for len(b) > 0 {
		i := sort.Search(len(p.files), func(i int) bool { return p.files[i].start > off }) - 1
		f := p.files[i]
		n := min(int64(len(b)), f.start+f.size-off)
		if err := f.read(b[:n], off-f.start); err != nil {
			return total, problem.Errorf("The backup file %s can't be read: %w.", problem.Path(f.path), err).WithRemedy("Check the drive or the network connection, then try again.")
		}
		b, off, total = b[n:], off+n, total+int(n)
	}
	return total, nil
}

// read fills b. When the connection to the drive was lost, the open file is
// of no use any more: it is opened again and tried once more.
func (f *part) read(b []byte, off int64) error {
	f.mu.RLock()
	file, closed := f.file, f.closed
	var err error
	if file != nil {
		_, err = file.ReadAt(b, off)
	}
	f.mu.RUnlock()
	if closed {
		return os.ErrClosed
	}
	if file != nil && err == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return os.ErrClosed
	}
	if f.file == file { // else another goroutine opened it again already
		again, openErr := f.reopen()
		if openErr != nil {
			if err != nil && !errors.Is(openErr, errChanged) {
				return err // why the read failed says more
			}
			return openErr
		}
		f.file = again
	}
	_, err = f.file.ReadAt(b, off)
	return err
}

// reopen opens the part again and closes the file that failed.
func (f *part) reopen() (*os.File, error) {
	file, err := openPart(f.path)
	if err != nil {
		return nil, err
	}
	fi, err := file.Stat()
	if err == nil && fi.Size() != f.size {
		err = errChanged
	}
	if err != nil {
		file.Close() //nolint:errcheck
		return nil, err
	}
	if f.file != nil {
		f.file.Close() //nolint:errcheck
	}
	return file, nil
}
