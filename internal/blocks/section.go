//go:build windows

package blocks

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"io"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
)

// The layout of a block (core spec 4.5): one byte of flags, four bytes of
// length, the encrypted content and its tag. Only the last block of a
// section is shorter than the others, and only it has the final flag.
const (
	prefixLen  = 5
	tagLen     = 16
	overhead   = prefixLen + tagLen
	storedSize = overhead + cryptox.ChunkSize
	finalFlag  = 1

	// Size is the content of every block but the last.
	Size = cryptox.ChunkSize

	// sectionData is the ID of the data section.
	sectionData = 1
)

// Section is the data section of a set, decrypted: the TAR stream with the
// file contents.
type Section struct {
	r      io.ReaderAt
	off    int64
	count  int64 // blocks
	size   int64 // of the content
	aead   cipher.AEAD
	prefix []byte // the header hash and the ID of the section
	cache  *Cache
}

// NewSection returns the data section that lies at off in r, length bytes
// long. key is its key; the caller may zero it afterwards.
func NewSection(r io.ReaderAt, off, length int64, key, headerHash []byte, cache *Cache) (*Section, error) {
	rest := length % storedSize
	if length < overhead || rest < overhead {
		return nil, problem.New("The backup data ends too early.").WithRemedy("Use another backup, or a copy of these files.")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, problem.Errorf("The backup can't be decrypted: %w.", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, problem.Errorf("The backup can't be decrypted: %w.", err)
	}
	whole := length / storedSize
	return &Section{
		r: r, off: off, count: whole + 1, size: whole*Size + rest - overhead,
		aead: aead, prefix: append(append([]byte{}, headerHash...), sectionData), cache: cache,
	}, nil
}

// Size is the size of the content.
func (s *Section) Size() int64 { return s.size }

// load reads block n into buf, checks and decrypts it in place, and returns
// its content. buf has room for storedSize bytes.
func (s *Section) load(n int64, buf []byte) ([]byte, error) {
	content := int64(Size)
	last := n == s.count-1
	if last {
		content = s.size - n*Size
	}
	stored := buf[:overhead+content]
	if _, err := s.r.ReadAt(stored, s.off+n*storedSize); err != nil {
		return nil, err
	}
	var flags byte
	if last {
		flags = finalFlag
	}
	if stored[0] != flags || int64(binary.BigEndian.Uint32(stored[1:prefixLen])) != content+tagLen {
		return nil, damaged()
	}
	var nonce [cryptox.NonceLen]byte
	binary.BigEndian.PutUint64(nonce[4:], uint64(n))
	aad := binary.BigEndian.AppendUint64(append([]byte{}, s.prefix...), uint64(n))
	aad = append(aad, flags)
	plain, err := s.aead.Open(stored[prefixLen:prefixLen], nonce[:], stored[prefixLen:], aad)
	if err != nil {
		return nil, damaged()
	}
	return plain, nil
}

func damaged() error {
	return problem.Errorf("%w.", cryptox.ErrCorrupted).WithRemedy("Use another backup, or a copy of these files.")
}

// Block calls use with the content of block n. The slice is valid only
// until use returns.
func (s *Section) Block(n int64, use func(content []byte) error) error {
	if n < 0 || n >= s.count {
		return io.EOF
	}
	b, err := s.cache.get(s, n)
	if err != nil {
		return err
	}
	defer s.cache.release(b)
	return use(b.content)
}

// ReadAt reads the content at off, as io.ReaderAt.
func (s *Section) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, io.ErrUnexpectedEOF
	}
	total := 0
	for len(p) > 0 {
		if off >= s.size {
			return total, io.EOF
		}
		var n int
		if err := s.Block(off/Size, func(content []byte) error {
			n = copy(p, content[off%Size:])
			return nil
		}); err != nil {
			return total, err
		}
		p, off, total = p[n:], off+int64(n), total+n
	}
	return total, nil
}
