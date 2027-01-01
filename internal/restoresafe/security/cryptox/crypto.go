// Package cryptox provides the cryptographic primitives of container format 2:
// Argon2id key derivation, key wrapping, HKDF subkeys, and authenticated
// streaming encryption.
//
// # Design decisions
//
// Algorithm: AES-256-GCM
//   - Industry standard authenticated encryption (AEAD)
//   - Provides both confidentiality AND integrity/authenticity
//   - Detects tampering or wrong keys at decryption time
//
// KDF: Argon2id (RFC 9106)
//   - Winner of the Password Hashing Competition (2015)
//   - Memory-hard → resistant to GPU/ASIC brute-force
//   - Used to derive a key-encryption key (KEK) per key slot; the KEK wraps the
//     random master key of a key set (see package container)
//   - Default parameters: DefaultArgon2Params (docs/SPEC-kdf.md 4.1)
//
// Subkeys: HKDF-SHA256
//   - The data and manifest section keys of every backup set are derived from
//     the key set master key, salted with the set's header hash, so every set
//     and every section has its own key
//
// Stream chunking
//   - Section plaintext is split into fixed-size chunks (ChunkSize = 8 MB)
//   - Each chunk gets its own nonce derived deterministically from the chunk
//     index, preventing nonce reuse within a stream
//   - A 1-byte flag field and 4-byte big-endian length prefix are written before
//     each encrypted chunk
//   - The caller-supplied AAD prefix, the chunk index, and the flags are GCM
//     associated data, binding the chunk to its set header and section as well
//     as chunk order and the final-chunk marker to authentication
//   - This avoids temp files and limits RAM usage to ~2× ChunkSize
package cryptox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime/debug"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"

	"golang.org/x/crypto/argon2"
)

const (
	// SaltLen is the byte length of Argon2id salts.
	SaltLen = 32
	// KeyLen is the AES-256 key length in bytes.
	KeyLen = 32
	// NonceLen is the GCM nonce length.
	NonceLen = 12
	// ChunkSize is the plaintext chunk size for streaming.
	ChunkSize = 8 * 1024 * 1024 // 8 MB
	// chunkPrefixLen is the per-chunk framing: 1 flag byte + 4 length bytes.
	chunkPrefixLen = 5
	// gcmTagLen is the GCM authentication tag length.
	gcmTagLen = 16
	// maxEncryptedChunkSize is the largest valid GCM-sealed chunk payload.
	maxEncryptedChunkSize = ChunkSize + gcmTagLen
	// chunkFlagFinal marks the final authenticated chunk in a stream.
	chunkFlagFinal = byte(1)
)

// The read limits of the Argon2id parameters (KDF spec 4.3): what a key slot
// from a backup is accepted with. This package owns the limits because it
// owns the key-derivation function (argon2.IDKey). Memory is in KiB, as in
// the on-disk format.
//
// They don't judge strength: every key set an earlier version wrote is within
// them. ValidateArgon2Params enforces them on every derivation so that hostile
// or corrupted header values cannot ask for absurd amounts of memory or cause
// a panic (parallelism 0 via the uint8 truncation). The threads maximum also
// keeps the value within the uint8 range argon2 requires.
const (
	MinArgonTime     = 1
	MaxArgonTime     = 20
	MinArgonMemoryKB = 64 * 1024        // 64 MiB
	MaxArgonMemoryKB = 32 * 1024 * 1024 // 32 GiB
	MinArgonThreads  = 1
	MaxArgonThreads  = 255
)

// The enrollment limits (KDF spec 4.2): what new keys should be created with.
const (
	EnrollMinArgonTime     = 1
	EnrollMaxArgonTime     = 10
	EnrollMinArgonMemoryKB = 4 * 1024 * 1024  // 4 GiB
	EnrollMaxArgonMemoryKB = 32 * 1024 * 1024 // 32 GiB
	EnrollMinArgonThreads  = 1
	EnrollMaxArgonThreads  = 16
)

// Argon2Params holds the Argon2id key-derivation parameters.
type Argon2Params struct {
	Time     uint32 // number of iterations (passes over memory)
	MemoryKB uint32 // working memory in kibibytes
	Threads  uint8  // degree of parallelism
}

// DefaultArgon2Params are RestoreSafe's default key-derivation parameters:
// 4 GiB of memory, 2 passes, 4 threads (KDF spec 4.1). These values are the
// single source of truth for the defaults applied when config.yaml omits the
// argon2 settings.
var DefaultArgon2Params = Argon2Params{
	Time:     2,
	MemoryKB: 4 * 1024 * 1024,
	Threads:  4,
}

// ErrWrongPassword is returned when a key slot cannot be opened: the password,
// YubiKey response, or recovery code does not match.
var ErrWrongPassword = errors.New("Wrong password or YubiKey")

// ErrCorrupted is returned when an encrypted chunk fails authentication after
// the key was already verified, i.e. the backup data was modified or damaged.
var ErrCorrupted = errors.New("The backup data is damaged or was modified")

// ErrMalformed is the cause of the errors about an encrypted stream whose
// blocks don't have the right form: it is damaged as well, but where nothing
// needs the key to see it.
var ErrMalformed = errors.New("The backup data doesn't have the right form")

// ValidateArgon2Params reports whether the Argon2id parameters fall within the
// read limits. Values are taken as uint32 so raw header fields can be
// validated before the uint8 truncation of Threads: a stored thread count of
// 256 truncates to 0, so validating the post-truncation value would mask it.
// context and remedy are interpolated so the message reads naturally for both
// the header and the configuration path.
func ValidateArgon2Params(time, memoryKB, threads uint32, context, remedy string) error {
	switch {
	case time < MinArgonTime || time > MaxArgonTime:
		return problem.Errorf("Invalid Argon2 time %s: %d (allowed %d-%d).", context, time, MinArgonTime, MaxArgonTime).WithRemedy(remedy)
	case memoryKB < MinArgonMemoryKB || memoryKB > MaxArgonMemoryKB:
		return problem.Errorf("Invalid Argon2 memory %s: %d KiB (allowed %d-%d).", context, memoryKB, MinArgonMemoryKB, MaxArgonMemoryKB).WithRemedy(remedy)
	case threads < MinArgonThreads || threads > MaxArgonThreads:
		return problem.Errorf("Invalid Argon2 threads %s: %d (allowed %d-%d).", context, threads, MinArgonThreads, MaxArgonThreads).WithRemedy(remedy)
	}
	return nil
}

// RandomBytes returns n cryptographically random bytes.
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, problem.Errorf("Internal error: no random bytes: %w.", err)
	}
	return b, nil
}

// DeriveKEK derives a 256-bit key-encryption key from secret and salt with
// Argon2id. The parameters are validated first so invalid values can never
// reach argon2.IDKey.
func DeriveKEK(secret, salt []byte, params Argon2Params) ([]byte, error) {
	if len(salt) != SaltLen {
		return nil, fmt.Errorf("Invalid Argon2 salt length: %d (want %d).", len(salt), SaltLen)
	}
	if err := ValidateArgon2Params(params.Time, params.MemoryKB, uint32(params.Threads), "in key derivation parameters", "Adjust the argon2 settings in config.yaml."); err != nil {
		return nil, err
	}
	key := argon2.IDKey(secret, salt, params.Time, params.MemoryKB, params.Threads, KeyLen)
	if params.MemoryKB >= releaseAboveKB {
		// The next derivation would otherwise get its memory next to this
		// one's, which is garbage but not yet collected: twice as much.
		debug.FreeOSMemory()
	}
	return key, nil
}

// releaseAboveKB is the memory of a derivation from which DeriveKEK gives it
// back to Windows at once; for less, the collector is soon enough.
const releaseAboveKB = 512 * 1024

// SealKey encrypts plaintext (a key) with kek under nonce and aad.
func SealKey(kek, nonce, plaintext, aad []byte) ([]byte, error) {
	gcm, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	if len(nonce) != NonceLen {
		return nil, fmt.Errorf("Invalid nonce length: %d (want %d).", len(nonce), NonceLen)
	}
	return gcm.Seal(nil, nonce, plaintext, aad), nil
}

// OpenKey decrypts a key sealed with SealKey. It returns ErrWrongPassword when
// authentication fails, which is the expected outcome for a wrong credential.
func OpenKey(kek, nonce, ciphertext, aad []byte) ([]byte, error) {
	gcm, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	if len(nonce) != NonceLen {
		return nil, fmt.Errorf("Invalid nonce length: %d (want %d).", len(nonce), NonceLen)
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrWrongPassword
	}
	return plaintext, nil
}

// DeriveSubkey derives a 256-bit subkey from master with HKDF-SHA256.
func DeriveSubkey(master, salt []byte, info string) ([]byte, error) {
	if len(master) != KeyLen {
		return nil, fmt.Errorf("Invalid master key length: %d (want %d).", len(master), KeyLen)
	}
	key, err := hkdf.Key(sha256.New, master, salt, info, KeyLen)
	if err != nil {
		return nil, problem.Errorf("Internal error: no section key: %w.", err)
	}
	return key, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeyLen {
		return nil, fmt.Errorf("Invalid key length: %d (want %d).", len(key), KeyLen)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, problem.Errorf("Internal error: no AES cipher: %w.", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, problem.Errorf("Internal error: no GCM cipher: %w.", err)
	}
	return gcm, nil
}

// EncryptStream reads plaintext from src, encrypts it with key, and writes the
// chunk stream to dst. aadPrefix is prepended to every chunk's associated data.
// The function streams data in ChunkSize chunks so that arbitrarily large
// inputs are processed with constant memory. An empty input produces a single
// empty final chunk.
//
// The key must be unique per stream: the chunk nonce is a counter starting at
// 0, so reusing a key for a second stream would reuse (key, nonce) pairs.
// Package container guarantees this by deriving a fresh subkey per set and
// section.
func EncryptStream(dst io.Writer, src io.Reader, key, aadPrefix []byte) error {
	gcm, err := newGCM(key)
	if err != nil {
		return err
	}

	buf := make([]byte, ChunkSize)
	chunks := newChunkParams(aadPrefix)
	out := make([]byte, chunkPrefixLen, chunkPrefixLen+maxEncryptedChunkSize)
	var chunkIndex uint64
	for {
		n, readErr := io.ReadFull(src, buf)
		if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) && !errors.Is(readErr, io.EOF) {
			return readErr
		}

		isFinal := errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF)
		if err := writeEncryptedChunk(dst, gcm, chunks, out, chunkIndex, buf[:n], isFinal); err != nil {
			return err
		}
		if isFinal {
			return nil
		}
		chunkIndex++
	}
}

// DecryptStream reads a chunk stream written by EncryptStream from src,
// decrypts it with key, and writes plaintext to dst. src must end exactly after
// the final chunk; trailing bytes are rejected. Authentication failures return
// ErrCorrupted.
func DecryptStream(dst io.Writer, src io.Reader, key, aadPrefix []byte) error {
	gcm, err := newGCM(key)
	if err != nil {
		return err
	}

	var chunkIndex uint64
	sawFinal := false
	chunks := newChunkParams(aadPrefix)
	encrypted := make([]byte, 0, maxEncryptedChunkSize)
	var prefix [chunkPrefixLen]byte

	for {
		if _, err := io.ReadFull(src, prefix[:1]); err != nil {
			if errors.Is(err, io.EOF) {
				if sawFinal {
					return nil
				}
				return problem.New("The backup data ends too early.").WithRemedy("Check that the backup's files are complete and that you may read them.").WithCause(ErrMalformed)
			}
			return blockUnread(err)
		}
		if sawFinal {
			return problem.New("The backup data goes on after its end.").WithRemedy("Use an unmodified backup created by RestoreSafe.").WithCause(ErrMalformed)
		}
		flags := prefix[0]
		if flags != 0 && flags != chunkFlagFinal {
			return problem.Errorf("The backup data is damaged: a block has the invalid type %d.", flags).WithRemedy("Use an unmodified backup created by RestoreSafe.").WithCause(ErrMalformed)
		}

		if _, err := io.ReadFull(src, prefix[1:]); err != nil {
			return blockUnread(err)
		}
		length := binary.BigEndian.Uint32(prefix[1:])
		if length < gcmTagLen || length > maxEncryptedChunkSize {
			return problem.Errorf("The backup data is damaged: a block has the invalid length %d.", length).WithRemedy("Use an unmodified backup created by RestoreSafe.").WithCause(ErrMalformed)
		}

		encrypted = encrypted[:length]
		if _, err := io.ReadFull(src, encrypted); err != nil {
			return blockUnread(err)
		}

		plaintext, err := gcm.Open(encrypted[:0], chunks.nonce(chunkIndex), encrypted, chunks.aad(chunkIndex, flags))
		if err != nil {
			return ErrCorrupted
		}
		if flags != chunkFlagFinal && len(plaintext) != ChunkSize {
			return problem.Errorf("The backup data is damaged: a block has the invalid size %d.", len(plaintext)).WithRemedy("Use an unmodified backup created by RestoreSafe.").WithCause(ErrMalformed)
		}

		if len(plaintext) > 0 {
			if _, err := dst.Write(plaintext); err != nil {
				return err
			}
		}

		sawFinal = flags == chunkFlagFinal
		chunkIndex++
	}
}

// blockUnread returns the error of a block that can't be read. One that the
// stream ends in has lost its end, or its length is damaged.
func blockUnread(err error) error {
	ends := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
	if ends {
		err = io.ErrUnexpectedEOF // io.EOF has no words for the user
	}
	e := problem.Errorf("The backup data can't be read: %w.", err).WithRemedy("Check that the backup's files are complete and that you may read them.")
	if ends {
		return e.WithCause(ErrMalformed)
	}
	return e
}

// writeEncryptedChunk seals plaintext and writes the chunk prefix and the
// ciphertext with one Write. out is the stream's buffer of length
// chunkPrefixLen and capacity chunkPrefixLen+maxEncryptedChunkSize; Seal
// appends to it, so that no chunk allocates.
func writeEncryptedChunk(w io.Writer, gcm cipher.AEAD, chunks *chunkParams, out []byte, index uint64, plaintext []byte, isFinal bool) error {
	var flags byte
	if isFinal {
		flags = chunkFlagFinal
	}

	out = gcm.Seal(out[:chunkPrefixLen], chunks.nonce(index), plaintext, chunks.aad(index, flags))
	out[0] = flags
	binary.BigEndian.PutUint32(out[1:chunkPrefixLen], uint32(len(out)-chunkPrefixLen))
	if _, err := w.Write(out); err != nil {
		return err
	}
	return nil
}

// chunkParams builds the nonce and the associated data of each chunk of one
// stream in buffers it reuses. A returned slice is valid until the next call.
type chunkParams struct {
	nonceBuf [NonceLen]byte
	aadBuf   []byte
}

func newChunkParams(aadPrefix []byte) *chunkParams {
	p := &chunkParams{aadBuf: make([]byte, len(aadPrefix)+9)}
	copy(p.aadBuf, aadPrefix)
	return p
}

// nonce derives a deterministic 12-byte nonce from the chunk index
// (low 8 bytes = index, high 4 bytes = 0).
//
// A counter nonce is safe because every stream is encrypted with its own key
// (see EncryptStream), while chunks within a stream are numbered by a strictly
// increasing counter. No (key, nonce) pair is ever reused.
func (p *chunkParams) nonce(index uint64) []byte {
	binary.BigEndian.PutUint64(p.nonceBuf[4:], index)
	return p.nonceBuf[:]
}

// aad builds the GCM associated data for a chunk: the caller's prefix,
// the 8-byte chunk index, and the 1-byte flags field.
//
// The prefix binds each chunk to its set header and section (package
// container passes header hash + section ID). The flags byte binds the
// final-chunk marker to authentication so that clearing it on the real last
// chunk (to hide a dropped tail) fails gcm.Open; truncation that removes whole
// trailing chunks is caught by the sawFinal check in DecryptStream. The index
// is defense-in-depth; the counter nonce already encodes it.
func (p *chunkParams) aad(index uint64, flags byte) []byte {
	n := len(p.aadBuf) - 9
	binary.BigEndian.PutUint64(p.aadBuf[n:], index)
	p.aadBuf[n+8] = flags
	return p.aadBuf
}
