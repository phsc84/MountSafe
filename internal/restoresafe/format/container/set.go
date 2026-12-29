package container

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sync/atomic"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
)

// Section IDs, part of every chunk's associated data.
const (
	sectionData     = byte(0x01)
	sectionManifest = byte(0x02)
)

// readBufferSize is the read-ahead used when streaming a section from disk.
const readBufferSize = 4 * 1024 * 1024

func sectionAAD(headerHash []byte, section byte) []byte {
	aad := make([]byte, 0, len(headerHash)+1)
	aad = append(aad, headerHash...)
	return append(aad, section)
}

// Write writes a complete set to dst: header, data section (encrypting data
// until EOF), manifest section, and trailer, which it returns. manifestFn is
// called after data is fully consumed and must write the serialized manifest
// to its writer.
// splitSize is the part size of the split writer behind dst, used to record
// the part count in the trailer (<= 0 means a single part).
func Write(dst io.Writer, h *Header, master []byte, splitSize int64, data io.Reader, manifestFn func(io.Writer) error) (Trailer, error) {
	encoded, err := h.Encode()
	if err != nil {
		return Trailer{}, err
	}
	headerHash := HashHeader(encoded)
	keys, err := DeriveSectionKeys(master, headerHash)
	if err != nil {
		return Trailer{}, err
	}
	defer keys.Zero()

	var written atomic.Int64
	cw := &fsx.CountingWriter{W: dst, Total: &written}
	if _, err := cw.Write(encoded); err != nil {
		return Trailer{}, err
	}

	dataOffset := written.Load()
	if err := cryptox.EncryptStream(cw, data, keys.Data, sectionAAD(headerHash, sectionData)); err != nil {
		return Trailer{}, err
	}
	dataLength := written.Load() - dataOffset

	manifestOffset := written.Load()
	if err := encryptManifest(cw, manifestFn, keys.Manifest, sectionAAD(headerHash, sectionManifest)); err != nil {
		return Trailer{}, err
	}
	manifestLength := written.Load() - manifestOffset

	total := written.Load() + TrailerLen
	parts := int64(1)
	if splitSize > 0 {
		parts = (total + splitSize - 1) / splitSize
	}
	trailer := Trailer{
		DataOffset:     dataOffset,
		DataLength:     dataLength,
		ManifestOffset: manifestOffset,
		ManifestLength: manifestLength,
		PartCount:      int(parts),
	}
	if _, err := cw.Write(trailer.Encode()); err != nil {
		return Trailer{}, err
	}
	return trailer, nil
}

// errManifestStopped ends the other side of a manifest pipe when one side
// stopped early.
var errManifestStopped = errors.New("manifest stream stopped")

// encryptManifest streams what manifestFn writes through a pipe into
// EncryptStream, so that the serialized manifest is never held in memory as a
// whole (SPEC-core section 5.3).
func encryptManifest(dst io.Writer, manifestFn func(io.Writer) error, key, aad []byte) error {
	pr, pw := io.Pipe()
	fnErr := make(chan error, 1)
	go func() {
		err := manifestFn(pw)
		pw.CloseWithError(err) //nolint:errcheck // always nil
		fnErr <- err
	}()

	encErr := cryptox.EncryptStream(dst, pr, key, aad)
	pr.CloseWithError(errManifestStopped) //nolint:errcheck // always nil; ends manifestFn when EncryptStream failed
	if err := <-fnErr; err != nil && !errors.Is(err, errManifestStopped) {
		return err
	}
	return encErr
}

// Set is an opened, structurally checked backup set.
type Set struct {
	Paths      []string
	Header     *Header
	HeaderHash []byte
	Trailer    Trailer
	parts      *partsReader
}

// Open reads the header and trailer of the set formed by paths (in part
// order) and checks the set's structure. It needs no key. A set whose trailer
// is missing or inconsistent returns an *ErrIncomplete error.
func Open(paths []string) (*Set, error) {
	if len(paths) == 0 {
		return nil, incompleteErr("its files are missing")
	}
	pr, err := newPartsReader(paths)
	if err != nil {
		return nil, err
	}
	s, err := openParts(pr, paths)
	if err != nil {
		pr.Close() //nolint:errcheck
		return nil, err
	}
	return s, nil
}

func openParts(pr *partsReader, paths []string) (*Set, error) {
	h, encoded, trailer, err := readStructure(pr, pr.Size(), len(paths))
	if err != nil {
		return nil, err
	}
	return &Set{Paths: paths, Header: h, HeaderHash: HashHeader(encoded), Trailer: trailer, parts: pr}, nil
}

// readStructure reads and checks the header and trailer of a set of size
// bytes in parts part files.
func readStructure(r io.ReaderAt, size int64, parts int) (*Header, []byte, Trailer, error) {
	h, encoded, err := ReadHeader(io.NewSectionReader(r, 0, size))
	if err != nil {
		return nil, nil, Trailer{}, err
	}
	if size < int64(len(encoded))+TrailerLen {
		return nil, nil, Trailer{}, incompleteErr("its last file is too short")
	}
	raw := make([]byte, TrailerLen)
	if _, err := r.ReadAt(raw, size-TrailerLen); err != nil {
		return nil, nil, Trailer{}, err
	}
	trailer, err := DecodeTrailer(raw)
	if err != nil {
		return nil, nil, Trailer{}, err
	}
	if err := trailer.check(int64(len(encoded)), size, parts); err != nil {
		return nil, nil, Trailer{}, err
	}
	return h, encoded, trailer, nil
}

// Close releases the open part file handle.
func (s *Set) Close() error {
	if s == nil || s.parts == nil {
		return nil
	}
	return s.parts.Close()
}

// SectionKeys derives this set's section keys from the key set master key.
func (s *Set) SectionKeys(master []byte) (*SectionKeys, error) {
	return DeriveSectionKeys(master, s.HeaderHash)
}

func (s *Set) sectionReader(offset, length int64) io.Reader {
	return bufio.NewReaderSize(io.NewSectionReader(s.parts, offset, length), readBufferSize)
}

// ReadManifest decrypts, parses, and validates the manifest section and checks
// it against the set header. It also returns the hex SHA-256 of the plaintext
// manifest. The manifest streams from decryption into the parser, so that the
// serialized manifest is never held in memory as a whole.
func (s *Set) ReadManifest(keys *SectionKeys) (*manifest.Manifest, string, error) {
	pr, pw := io.Pipe()
	hash := sha256.New()
	decErr := make(chan error, 1)
	go func() {
		err := cryptox.DecryptStream(io.MultiWriter(hash, pw), s.sectionReader(s.Trailer.ManifestOffset, s.Trailer.ManifestLength), keys.Manifest, sectionAAD(s.HeaderHash, sectionManifest))
		pw.CloseWithError(err) //nolint:errcheck // always nil
		decErr <- err
	}()

	m, parseErr := manifest.Decode(pr)
	pr.CloseWithError(errManifestStopped) //nolint:errcheck // always nil; ends the decryption when Decode stopped early
	// A decryption error comes first: the parser then saw only a cut-off
	// manifest.
	if err := <-decErr; err != nil && !errors.Is(err, errManifestStopped) {
		return nil, "", sectionErr("manifest", err)
	}
	if parseErr != nil {
		return nil, "", parseErr
	}
	h := s.Header
	mh := m.Header
	if mh.SetType != h.SetType || mh.ChainID != h.ChainID || mh.DiffNumber != h.DiffNumber || mh.DirectoryName != h.DirectoryName {
		return nil, "", problem.New("The file list of the backup doesn't belong to its header.").WithRemedy("Use an unmodified backup created by RestoreSafe.")
	}
	return m, hex.EncodeToString(hash.Sum(nil)), nil
}

// ProveKeySet decrypts the first chunk of the manifest section and nothing
// more. A chunk that authenticates proves that the whole header, every slot of
// its key set included, was written by someone who knew the master key the
// section keys came from (core spec 4.4.1); a slot that unlocks proves only
// itself. It returns cryptox.ErrCorrupted when the chunk doesn't
// authenticate.
func (s *Set) ProveKeySet(keys *SectionKeys) error {
	err := cryptox.DecryptStream(firstChunkOnly{}, s.sectionReader(s.Trailer.ManifestOffset, s.Trailer.ManifestLength), keys.Manifest, sectionAAD(s.HeaderHash, sectionManifest))
	if errors.Is(err, errManifestStopped) {
		return nil
	}
	return err
}

// firstChunkOnly stops a decryption at the first plaintext it receives, which
// DecryptStream passes on only after the chunk authenticated.
type firstChunkOnly struct{}

func (firstChunkOnly) Write([]byte) (int, error) { return 0, errManifestStopped }

// DecryptData streams the decrypted data section (a TAR stream) to dst.
func (s *Set) DecryptData(keys *SectionKeys, dst io.Writer) error {
	err := cryptox.DecryptStream(dst, s.sectionReader(s.Trailer.DataOffset, s.Trailer.DataLength), keys.Data, sectionAAD(s.HeaderHash, sectionData))
	if err != nil {
		return sectionErr("data", err)
	}
	return nil
}

func sectionErr(section string, err error) error {
	if errors.Is(err, cryptox.ErrCorrupted) {
		return problem.Errorf("%w (in its %s section).", cryptox.ErrCorrupted, section).WithRemedy("Use another backup, or a copy of these files.")
	}
	return err
}
