//go:build windows

package view

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"sync"
	"unicode/utf8"

	"github.com/phsc84/mountsafe/internal/blocks"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// file is the content of a file in a data section.
type file struct {
	name   string // in the file list, for the TAR header and messages
	size   int64
	hash   string
	data   *blocks.Section
	header int64 // where its TAR header begins

	mu    sync.Mutex
	start int64 // where its content begins; 0 until the header was read
	// The checksum so far, of the first summed bytes. It goes on whenever a
	// block is read that holds the next byte, so that reading a file from
	// start to end checks it, also with several reads at once.
	sum      hash.Hash
	summed   int64
	checked  bool
	mismatch bool
}

func isEOF(err error) bool { return errors.Is(err, io.EOF) }

// ReadAt reads from the file, as io.ReaderAt. A file that fits into one
// block is checked against its checksum before anything of it is handed
// out; a larger one before its last bytes are, if it was read from the start.
func (f *file) ReadAt(p []byte, off int64) (int, error) {
	if off >= f.size {
		return 0, io.EOF
	}
	start, err := f.open()
	if err != nil {
		return 0, err
	}
	if f.size <= blocks.Size {
		if err := f.checkWhole(start); err != nil {
			return 0, err
		}
	}
	end := min(off+int64(len(p)), f.size)
	total := 0
	for off < end {
		var n int
		err := f.data.Block((start+off)/blocks.Size, func(content []byte) error {
			if err := f.goOn(start, (start+off)/blocks.Size, content); err != nil {
				return err
			}
			n = copy(p[total:total+int(end-off)], content[(start+off)%blocks.Size:])
			return nil
		})
		if err != nil {
			return total, err
		}
		off, total = off+int64(n), total+n
	}
	if total < len(p) {
		return total, io.EOF
	}
	return total, nil
}

// open reads the TAR header and returns where the content begins. The header
// must be that of this file.
func (f *file) open() (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.start != 0 {
		return f.start, nil
	}
	r := &counter{r: io.NewSectionReader(f.data, f.header, f.data.Size()-f.header)}
	h, err := tar.NewReader(r).Next()
	if err != nil {
		var known *problem.Error
		if errors.As(err, &known) {
			return 0, err
		}
		return 0, f.wrong()
	}
	if h.Typeflag != tar.TypeReg || listedName(h.Name) != f.name || h.Size != f.size || f.header+r.n+f.size > f.data.Size() {
		return 0, f.wrong()
	}
	f.start = f.header + r.n
	return f.start, nil
}

func (f *file) wrong() error {
	return problem.Errorf("%s isn't where the backup's file list says.", problem.Path(f.name)).WithRemedy("Use an unmodified backup created by RestoreSafe.")
}

// listedName is a name of the TAR stream in the form of the file list: in
// backups made before RestoreSafe 2.4, half of a surrogate pair is replaced
// there (core spec 5.2.1).
func listedName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	return string([]rune(name))
}

// checkWhole reads the blocks of the file until its checksum is compared.
func (f *file) checkWhole(start int64) error {
	for {
		f.mu.Lock()
		checked, mismatch, next := f.checked, f.mismatch, f.summed
		f.mu.Unlock()
		switch {
		case mismatch:
			return f.differs()
		case checked:
			return nil
		}
		n := (start + next) / blocks.Size
		if err := f.data.Block(n, func(content []byte) error { return f.goOn(start, n, content) }); err != nil {
			return err
		}
	}
}

// goOn adds the file's part of block n to the checksum if it is the next
// one, and compares the checksum when the file is complete.
func (f *file) goOn(start, n int64, content []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mismatch {
		return f.differs()
	}
	if f.checked || (start+f.summed)/blocks.Size != n {
		return nil
	}
	if f.sum == nil {
		f.sum = sha256.New()
	}
	from := (start + f.summed) % blocks.Size
	to := min(from+f.size-f.summed, int64(len(content)))
	f.sum.Write(content[from:to]) //nolint:errcheck // never fails
	f.summed += to - from
	if f.summed < f.size {
		return nil
	}
	if hex.EncodeToString(f.sum.Sum(nil)) != f.hash {
		f.mismatch = true
		return f.differs()
	}
	f.checked, f.sum = true, nil
	return nil
}

func (f *file) differs() error {
	return problem.Errorf("The content of %s doesn't match its checksum.", problem.Path(f.name)).WithRemedy("The backup is damaged; use another backup.")
}

// counter counts what is read through it.
type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
