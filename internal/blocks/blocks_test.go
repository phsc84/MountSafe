//go:build windows

package blocks

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"

	"golang.org/x/sys/windows"
)

var (
	key        = bytes.Repeat([]byte{7}, cryptox.KeyLen)
	headerHash = bytes.Repeat([]byte{9}, 32)
)

func random(n int) []byte {
	b := make([]byte, n)
	r := rand.NewChaCha8([32]byte{1})
	r.Read(b) //nolint:errcheck // never fails
	return b
}

// encrypt is RestoreSafe's own writer of a section.
func encrypt(t testing.TB, content []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := cryptox.EncryptStream(&out, bytes.NewReader(content), key, append(slices.Clone(headerHash), sectionData)); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func section(t testing.TB, stored []byte, blocks int) *Section {
	t.Helper()
	s, err := NewSection(bytes.NewReader(stored), 0, int64(len(stored)), key, headerHash, NewCache(blocks))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestSameAsRestoreSafe reads what RestoreSafe encrypted, for sizes around
// the borders of blocks.
func TestSameAsRestoreSafe(t *testing.T) {
	all := random(2*Size + 1)
	for _, size := range []int{0, 1, Size - 1, Size, Size + 1, 2 * Size, 2*Size + 1} {
		s := section(t, encrypt(t, all[:size]), 2)
		if s.Size() != int64(size) {
			t.Errorf("%d bytes: size %d", size, s.Size())
		}
		got, err := io.ReadAll(io.NewSectionReader(s, 0, s.Size()+10))
		if err != nil || !bytes.Equal(got, all[:size]) {
			t.Errorf("%d bytes: other content, %v", size, err)
		}
	}
}

func TestReadAnywhere(t *testing.T) {
	content := random(3*Size + 12345)
	s := section(t, encrypt(t, content), 2)
	r := rand.New(rand.NewPCG(3, 4))
	check := func(off, n int) {
		t.Helper()
		p := make([]byte, n)
		c, err := s.ReadAt(p, int64(off))
		want := content[min(off, len(content)):min(off+n, len(content))]
		if !bytes.Equal(p[:c], want) || (err == nil) != (len(want) == n) || err != nil && !errors.Is(err, io.EOF) {
			t.Errorf("%d bytes at %d: %d, %v", n, off, c, err)
		}
	}
	for range 200 {
		check(r.IntN(len(content)), r.IntN(70000))
	}
	check(Size-1, 2)
	check(Size-1, Size+2)
	check(len(content), 1)
	check(len(content)+5, 1)
	check(len(content)-1, 1)
	if _, err := s.ReadAt(make([]byte, 1), -1); err == nil {
		t.Error("a negative position could be read")
	}
}

// TestManyAtOnce reads with more goroutines than the cache has blocks; the
// race detector watches in CI.
func TestManyAtOnce(t *testing.T) {
	content := random(4*Size + 99)
	s := section(t, encrypt(t, content), 2)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(uint64(i), 1))
			p := make([]byte, 5000)
			for range 40 {
				off := r.IntN(len(content) - len(p))
				if _, err := s.ReadAt(p, int64(off)); err != nil || !bytes.Equal(p, content[off:off+len(p)]) {
					t.Errorf("at %d: %v", off, err)
					return
				}
			}
		})
	}
	wg.Wait()
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if len(s.cache.blocks) > 2 || len(s.cache.recent) != len(s.cache.blocks) {
		t.Errorf("the cache holds %d blocks", len(s.cache.blocks))
	}
}

// TestDamage changes one byte at a time, everywhere it can matter: the block
// fails, the others stay readable.
func TestDamage(t *testing.T) {
	content := random(2*Size + 100)
	stored := encrypt(t, content)
	for name, at := range map[string]int{
		"flags":           storedSize,
		"length":          storedSize + 3,
		"first byte":      storedSize + prefixLen,
		"in the middle":   storedSize + Size/2,
		"tag":             2*storedSize - 1,
		"high length bit": storedSize + 1,
	} {
		t.Run(name, func(t *testing.T) {
			bad := slices.Clone(stored)
			bad[at] ^= 1
			s := section(t, bad, 1)
			p := make([]byte, 10)
			for range 2 { // an error isn't remembered as content
				if _, err := s.ReadAt(p, Size+5); !errors.Is(err, cryptox.ErrCorrupted) {
					t.Errorf("the damaged block: %v", err)
				}
			}
			for _, off := range []int{0, 2 * Size} {
				if _, err := s.ReadAt(p, int64(off)); err != nil || !bytes.Equal(p, content[off:off+10]) {
					t.Errorf("another block, at %d: %v", off, err)
				}
			}
		})
	}
}

// TestForeignBlocks: blocks in another place, of another set, with another
// key, or without their end are refused.
func TestForeignBlocks(t *testing.T) {
	content := random(2*Size + 100)
	stored := encrypt(t, content)
	fails := func(name string, stored, key, hash []byte, off int64) {
		t.Helper()
		s, err := NewSection(bytes.NewReader(stored), 0, int64(len(stored)), key, hash, NewCache(1))
		if err == nil {
			_, err = s.ReadAt(make([]byte, 1), off)
		}
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	swapped := slices.Concat(stored[storedSize:2*storedSize], stored[:storedSize], stored[2*storedSize:])
	fails("swapped, first", swapped, key, headerHash, 0)
	fails("swapped, second", swapped, key, headerHash, Size)
	fails("another key", stored, bytes.Repeat([]byte{8}, cryptox.KeyLen), headerHash, 0)
	fails("another header", stored, key, bytes.Repeat([]byte{1}, 32), 0)
	fails("the last block is missing", stored[:2*storedSize], key, headerHash, 0)
	fails("the end of the last block is missing", stored[:len(stored)-1], key, headerHash, 2*Size)
	fails("nothing", nil, key, headerHash, 0)
}

func writeParts(t *testing.T, content []byte, sizes ...int) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, n := range sizes {
		p := filepath.Join(dir, string(rune('a'+i)))
		if err := os.WriteFile(p, content[:n], 0o600); err != nil {
			t.Fatal(err)
		}
		content = content[n:]
		paths = append(paths, p)
	}
	return paths
}

func TestPartsReadAcrossFiles(t *testing.T) {
	content := random(1000)
	p, err := OpenParts(writeParts(t, content, 100, 1, 399, 500))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Size() != 1000 {
		t.Errorf("size %d", p.Size())
	}
	for off := 0; off < 1000; off += 33 {
		for _, n := range []int{0, 1, 99, 450, 1000 - off} {
			b := make([]byte, min(n, 1000-off))
			if c, err := p.ReadAt(b, int64(off)); err != nil || c != len(b) || !bytes.Equal(b, content[off:off+len(b)]) {
				t.Fatalf("%d bytes at %d: %d, %v", len(b), off, c, err)
			}
		}
	}
	if _, err := p.ReadAt(make([]byte, 2), 999); err == nil {
		t.Error("read past the end")
	}
	if _, err := p.ReadAt(make([]byte, 2), -1); err == nil {
		t.Error("read before the start")
	}
	p.Close()
	if _, err := p.ReadAt(make([]byte, 2), 0); !errors.Is(err, os.ErrClosed) {
		t.Errorf("read after closing: %v", err)
	}
}

// TestPartsAreProtected: nobody can delete, rename or change an open part;
// after Close they can.
func TestPartsAreProtected(t *testing.T) {
	paths := writeParts(t, random(10), 5, 5)
	p, err := OpenParts(paths)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range paths {
		if os.Remove(name) == nil || os.Rename(name, name+"x") == nil || os.WriteFile(name, nil, 0o600) == nil {
			t.Errorf("%s could be changed", name)
		}
		if _, err := os.ReadFile(name); err != nil {
			t.Errorf("others can't read it: %v", err)
		}
	}
	p.Close()
	for _, name := range paths {
		if err := os.Remove(name); err != nil {
			t.Errorf("after closing: %v", err)
		}
	}
}

func TestOpenPartsClosesAfterAnError(t *testing.T) {
	paths := writeParts(t, random(10), 5, 5)
	if _, err := OpenParts(append(paths, paths[0]+"-missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing part: %v", err)
	}
	if _, err := OpenParts([]string{"a\x00b"}); !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("an impossible name: %v", err)
	}
	if err := os.Remove(paths[0]); err != nil {
		t.Errorf("a part stayed open: %v", err)
	}
}

// TestLostConnection: a part whose handle is of no use any more is opened
// again; if the file isn't the same any more, the read fails.
func TestLostConnection(t *testing.T) {
	content := random(1000)
	paths := writeParts(t, content, 1000)
	p, err := OpenParts(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	read := func() error {
		b := make([]byte, 10)
		_, err := p.ReadAt(b, 500)
		if err == nil && !bytes.Equal(b, content[500:510]) {
			t.Error("other content")
		}
		return err
	}
	p.files[0].file.Close()
	if err := read(); err != nil {
		t.Errorf("the file is there: %v", err)
	}
	if err := os.Remove(paths[0]); err == nil {
		t.Error("the file opened again isn't protected")
	}

	p.files[0].file.Close()
	if err := os.Rename(paths[0], paths[0]+"x"); err != nil {
		t.Fatal(err)
	}
	if err := read(); !errors.Is(err, os.ErrClosed) { // why the read failed says more than the missing file
		t.Errorf("the file is gone: %v", err)
	}
	if err := os.WriteFile(paths[0], content[:999], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := read(); !errors.Is(err, errChanged) {
		t.Errorf("a file of another size: %v", err)
	}
	os.Remove(paths[0]) //nolint:errcheck
	if err := os.Rename(paths[0]+"x", paths[0]); err != nil {
		t.Fatal(err)
	}
	if err := read(); err != nil {
		t.Errorf("the file is back: %v", err)
	}
}

// failing fails its first reads.
type failing struct {
	r    io.ReaderAt
	left int
}

func (f *failing) ReadAt(p []byte, off int64) (int, error) {
	if f.left > 0 {
		f.left--
		return 0, errors.New("the drive is gone")
	}
	return f.r.ReadAt(p, off)
}

func TestReadAgainAfterAnError(t *testing.T) {
	content := random(100)
	stored := encrypt(t, content)
	s, err := NewSection(&failing{bytes.NewReader(stored), 1}, 0, int64(len(stored)), key, headerHash, NewCache(1))
	if err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 100)
	if _, err := s.ReadAt(p, 0); err == nil {
		t.Error("the first read must fail")
	}
	if _, err := s.ReadAt(p, 0); err != nil || !bytes.Equal(p, content) {
		t.Errorf("the second read: %v", err)
	}
}

// TestCloseOverwrites: closing the cache leaves nothing decrypted behind,
// and a block in use stays whole until it is released.
func TestCloseOverwrites(t *testing.T) {
	content := random(Size + 100)
	s := section(t, encrypt(t, content), 4)
	var kept []byte
	err := s.Block(0, func(b []byte) error {
		s.cache.Close()
		if !bytes.Equal(b, content[:Size]) {
			t.Error("a block in use was overwritten")
		}
		kept = b
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(kept, func(b byte) bool { return b != 0 }) {
		t.Error("the content is still in memory")
	}
	for range 2 {
		if _, err := s.ReadAt(make([]byte, 1), 0); !errors.Is(err, os.ErrClosed) {
			t.Errorf("read after closing: %v", err)
		}
	}
}

func FuzzReadAt(f *testing.F) {
	content := random(Size + 5000)
	s := section(f, encrypt(f, content), 2)
	f.Add(int64(0), uint16(10))
	f.Add(int64(Size-5), uint16(10))
	f.Add(int64(len(content)-1), uint16(2))
	f.Fuzz(func(t *testing.T, off int64, n uint16) {
		p := make([]byte, n)
		c, err := s.ReadAt(p, off)
		if off < 0 {
			if err == nil {
				t.Error("a negative position")
			}
			return
		}
		from := min(off, int64(len(content)))
		want := content[from:min(from+int64(n), int64(len(content)))]
		if !bytes.Equal(p[:c], want) || c < len(p) != (err != nil) {
			t.Errorf("%d bytes at %d: %d, %v", n, off, c, err)
		}
	})
}

// TestPartOfNoUse: when the part can't be read after opening it again either,
// the read fails, and the file that failed is closed.
func TestPartOfNoUse(t *testing.T) {
	paths := writeParts(t, random(1000), 1000)
	p, err := OpenParts(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Another program locks the bytes, as a server can.
	other, err := os.Open(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := windows.LockFileEx(windows.Handle(other.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1000, 0, new(windows.Overlapped)); err != nil {
		t.Fatal(err)
	}
	failed := p.files[0].file
	if _, err := p.ReadAt(make([]byte, 10), 0); !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		t.Errorf("locked bytes: %v", err)
	}
	if err := failed.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("the file that failed stayed open: %v", err)
	}
	other.Close()
	if _, err := p.ReadAt(make([]byte, 10), 0); err != nil {
		t.Errorf("after the lock: %v", err)
	}
}

// counting counts the reads that reach it.
type counting struct {
	r     io.ReaderAt
	reads int
}

func (c *counting) ReadAt(p []byte, off int64) (int, error) {
	c.reads++
	return c.r.ReadAt(p, off)
}

// TestCacheKeepsTheLastUsed: the cache holds as many blocks as it may, drops
// the one used longest ago, and overwrites it.
func TestCacheKeepsTheLastUsed(t *testing.T) {
	stored := encrypt(t, random(3*Size))
	r := &counting{r: bytes.NewReader(stored)}
	s, err := NewSection(r, 0, int64(len(stored)), key, headerHash, NewCache(2))
	if err != nil {
		t.Fatal(err)
	}
	c := s.cache
	content := map[int64][]byte{}
	for _, step := range []struct {
		block int64
		reads int
	}{{0, 1}, {1, 2}, {0, 2}, {2, 3}, {0, 3}, {1, 4}} { // block 2 takes the place of 1, not of 0
		if err := s.Block(step.block, func(b []byte) error { content[step.block] = b; return nil }); err != nil {
			t.Fatal(err)
		}
		if r.reads != step.reads {
			t.Errorf("after block %d: %d reads, want %d", step.block, r.reads, step.reads)
		}
		if step.reads == 3 && slices.ContainsFunc(content[1], func(b byte) bool { return b != 0 }) {
			t.Fatal("the content of a dropped block is still in memory")
		}
	}
	if len(c.free) != 1 {
		t.Errorf("%d buffers are kept for the next blocks", len(c.free))
	}
	c.Close()
	if len(c.free) != 0 || len(c.blocks) != 0 {
		t.Errorf("after closing: %d buffers, %d blocks", len(c.free), len(c.blocks))
	}
}

// TestCacheKeepsFewBuffers: blocks in use go over the limit, and afterwards
// at most two of their buffers stay.
func TestCacheKeepsFewBuffers(t *testing.T) {
	s := section(t, encrypt(t, random(4*Size)), 1)
	var use func(n int64) error
	use = func(n int64) error {
		if n == 4 {
			return nil
		}
		return s.Block(n, func([]byte) error { return use(n + 1) })
	}
	if err := use(0); err != nil {
		t.Fatal(err)
	}
	if len(s.cache.recent) != 1 || len(s.cache.free) != 2 {
		t.Errorf("%d blocks and %d free buffers", len(s.cache.recent), len(s.cache.free))
	}
}

// waiting fails its reads once it may go on.
type waiting struct{ goOn chan struct{} }

func (w waiting) ReadAt([]byte, int64) (int, error) {
	<-w.goOn
	return 0, errors.New("the drive is gone")
}

// TestErrorForAllWhoWait: who waits for a block another goroutine reads gets
// its error too, and nobody keeps the block.
func TestErrorForAllWhoWait(t *testing.T) {
	w := waiting{make(chan struct{})}
	s, err := NewSection(w, 0, overhead+10, key, headerHash, NewCache(1))
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- s.Block(0, func([]byte) error { return nil }) }()
	}
	uses := func() int {
		s.cache.mu.Lock()
		defer s.cache.mu.Unlock()
		if b := s.cache.blocks[blockKey{s, 0}]; b != nil {
			return b.uses
		}
		return 0
	}
	for end := time.Now().Add(10 * time.Second); uses() != 2; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("nobody waits")
		}
	}
	close(w.goOn)
	for range 2 {
		if err := <-errs; err == nil {
			t.Error("no error")
		}
	}
	if len(s.cache.recent) != 0 || len(s.cache.free) != 1 {
		t.Errorf("%d blocks and %d free buffers", len(s.cache.recent), len(s.cache.free))
	}
}

// TestSectionRefuses: blocks that don't exist, and an impossible key.
func TestSectionRefuses(t *testing.T) {
	stored := encrypt(t, random(10))
	s := section(t, stored, 1)
	for _, n := range []int64{-1, 1, 2} {
		if err := s.Block(n, func([]byte) error { return nil }); !errors.Is(err, io.EOF) {
			t.Errorf("block %d: %v", n, err)
		}
	}
	if _, err := NewSection(bytes.NewReader(stored), 0, int64(len(stored)), key[:5], headerHash, NewCache(1)); err == nil {
		t.Error("a key of 5 bytes is accepted")
	}
}
