package container

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
)

var errDiskFull = errors.New("disk full")

// limitedWriter takes room bytes and then fails, like a full disk.
type limitedWriter struct{ room int }

func (w *limitedWriter) Write(p []byte) (int, error) {
	if len(p) > w.room {
		n := w.room
		w.room = 0
		return n, errDiskFull
	}
	w.room -= len(p)
	return len(p), nil
}

// Wherever the disk is full, in the header, the data, the manifest or the
// trailer, Write reports it and never returns a trailer.
func TestWriteReportsAFullDiskAtEveryByte(t *testing.T) {
	t.Parallel()

	ks, master := newPasswordKeySet(t, "pw")
	h, err := NewHeader(manifest.SetTypeFull, "ABC123", "ABC123", "Documents", "2026-09-26", *ks)
	if err != nil {
		t.Fatal(err)
	}
	mf := testManifest(t, h, 5)
	write := func(dst io.Writer) (Trailer, error) {
		return Write(dst, h, master, 0, strings.NewReader("hello"), func(w io.Writer) error {
			_, err := w.Write(mf)
			return err
		})
	}
	var whole bytes.Buffer
	if _, err := write(&whole); err != nil {
		t.Fatal(err)
	}
	for room := range whole.Len() {
		if trailer, err := write(&limitedWriter{room}); !errors.Is(err, errDiskFull) || trailer != (Trailer{}) {
			t.Fatalf("room for %d of %d bytes: %+v, %v", room, whole.Len(), trailer, err)
		}
	}
	if _, err := write(&limitedWriter{whole.Len()}); err != nil {
		t.Fatalf("room for all bytes: %v", err)
	}
}

func TestWriteReportsWhatStopsIt(t *testing.T) {
	t.Parallel()

	ks, master := newPasswordKeySet(t, "pw")
	broken := errors.New("broken")
	noManifest := func(io.Writer) error { return nil }
	for name, tc := range map[string]struct {
		date     string
		master   []byte
		data     io.Reader
		manifest func(io.Writer) error
		want     string
	}{
		"a header that is invalid": {"yesterday", master, strings.NewReader(""), noManifest, "header is invalid"},
		"a key of the wrong size":  {"2026-09-26", master[1:], strings.NewReader(""), noManifest, "Invalid master key length"},
		"the source of the data":   {"2026-09-26", master, io.MultiReader(strings.NewReader("x"), failingReader{broken}), noManifest, "broken"},
		"the file list":            {"2026-09-26", master, strings.NewReader(""), func(io.Writer) error { return broken }, "broken"},
	} {
		h, err := NewHeader(manifest.SetTypeFull, "ABC123", "ABC123", "Documents", tc.date, *ks)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Write(io.Discard, h, tc.master, 0, tc.data, tc.manifest); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want an error containing %q", name, err, tc.want)
		}
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestEncodeRefusesATooLargeHeader(t *testing.T) {
	t.Parallel()

	ks, _ := newPasswordKeySet(t, "pw")
	ks.Slots[0].Label = strings.Repeat("x", maxHeaderJSON)
	h, err := NewHeader(manifest.SetTypeFull, "ABC123", "ABC123", "Documents", "2026-09-26", *ks)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Encode(); err == nil || !strings.Contains(err.Error(), "header") {
		t.Fatalf("got %v", err)
	}
}

func TestReadHeaderReportsAnEndTooEarly(t *testing.T) {
	t.Parallel()

	ks, _ := newPasswordKeySet(t, "pw")
	h, err := NewHeader(manifest.SetTypeFull, "ABC123", "ABC123", "Documents", "2026-09-26", *ks)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := h.Encode()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, headerPrefixLen - 1, headerPrefixLen, len(encoded) - 1} {
		if _, _, err := ReadHeader(bytes.NewReader(encoded[:n])); err == nil || !strings.Contains(err.Error(), "can't be read") {
			t.Errorf("%d of %d bytes: %v", n, len(encoded), err)
		}
	}
	invalid := bytes.Replace(encoded, []byte("2026-09-26"), []byte("26-09-2026"), 1)
	if _, _, err := ReadHeader(bytes.NewReader(invalid)); err == nil || !strings.Contains(err.Error(), "invalid date") {
		t.Errorf("an invalid date: %v", err)
	}
	// The other bytes of the prefix are part of the format.
	if want := binary.BigEndian.AppendUint32([]byte("RSBKP\x00\x02\x00"), uint32(len(encoded)-headerPrefixLen)); !bytes.Equal(encoded[:headerPrefixLen], want) {
		t.Errorf("prefix %q, want %q", encoded[:headerPrefixLen], want)
	}
}

func TestDecodeTrailerRefusesOtherLengthsAndReservedBytes(t *testing.T) {
	t.Parallel()

	raw := Trailer{DataOffset: 1, PartCount: 1}.Encode()
	if _, err := DecodeTrailer(raw[1:]); err == nil || !strings.Contains(err.Error(), "wrong length") {
		t.Errorf("a byte short: %v", err)
	}
	if _, err := DecodeTrailer(append(raw, 0)); err == nil || !strings.Contains(err.Error(), "wrong length") {
		t.Errorf("a byte long: %v", err)
	}
}

// A part that changes or vanishes while a set is open is reported, never read
// as if it had ended there.
func TestPartsReaderReportsPartsThatChange(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	var paths []string
	for i, content := range []string{"abcd", "efgh"} {
		p := filepath.Join(dir, string(rune('1'+i)))
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	if _, err := newPartsReader(append(paths, filepath.Join(dir, "3"))); err == nil || !strings.Contains(err.Error(), "can't be read") {
		t.Errorf("a missing part: %v", err)
	}
	r, err := newPartsReader(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	buf := make([]byte, 6)
	if n, err := r.ReadAt(buf, 1); err != nil || n != 6 || string(buf) != "bcdefg" {
		t.Errorf("across the parts: %q, %d, %v", buf, n, err)
	}
	if n, err := r.ReadAt(buf, 6); err != io.EOF || n != 2 || string(buf[:n]) != "gh" {
		t.Errorf("past the end: %q, %d, %v", buf[:n], n, err)
	}
	if _, err := r.ReadAt(buf, -1); err == nil {
		t.Error("a negative offset was read")
	}
	// Reading in part 2 closed part 1, so it can be changed and deleted.
	if err := os.Truncate(paths[0], 2); err != nil {
		t.Fatal(err)
	}
	if n, err := r.ReadAt(buf, 0); err == nil || n != 2 || !strings.Contains(err.Error(), "changed while it was read") {
		t.Errorf("a shorter part: %d, %v", n, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Errorf("a second Close: %v", err)
	}
	if err := os.Remove(paths[0]); err != nil {
		t.Fatalf("the part is still open: %v", err)
	}
	if _, err := r.ReadAt(buf, 0); err == nil || !strings.Contains(err.Error(), "can't be opened") {
		t.Errorf("a deleted part: %v", err)
	}
}

func TestOpenWithoutPartsAndCloseOfNothing(t *testing.T) {
	t.Parallel()

	var inc *ErrIncomplete
	if _, err := Open(nil); !errors.As(err, &inc) {
		t.Errorf("no parts: %v", err)
	}
	if _, err := Open([]string{filepath.Join(t.TempDir(), "missing.enc")}); err == nil {
		t.Error("a missing file was opened")
	}
	short := filepath.Join(t.TempDir(), "short.enc")
	ks, _ := newPasswordKeySet(t, "pw")
	h, err := NewHeader(manifest.SetTypeFull, "ABC123", "ABC123", "Documents", "2026-09-26", *ks)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := h.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(short, append(encoded, make([]byte, TrailerLen-1)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open([]string{short}); !errors.As(err, &inc) || !strings.Contains(err.Error(), "too short") {
		t.Errorf("no room for the end: %v", err)
	}
	var none *Set
	if err := none.Close(); err != nil {
		t.Error(err)
	}
	if err := (&Set{}).Close(); err != nil {
		t.Error(err)
	}
	var keys *SectionKeys
	keys.Zero()
}

// The file list must belong to the header it is stored with.
func TestReadManifestRefusesTheFileListOfAnotherBackup(t *testing.T) {
	t.Parallel()

	ks, master := newPasswordKeySet(t, "pw")
	newHeader := func(chain, name string) *Header {
		h, err := NewHeader(manifest.SetTypeFull, chain, "ABC123", name, "2026-09-26", *ks)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := newHeader("ABC123", "Documents")
	for name, tc := range map[string]struct {
		list []byte
		want string
	}{
		"another chain":    {testManifest(t, newHeader("XYZ999", "Documents"), 1), "doesn't belong"},
		"another folder":   {testManifest(t, newHeader("ABC123", "Pictures"), 1), "doesn't belong"},
		"not a file list":  {[]byte("{]"), ""},
		"its own":          {testManifest(t, h, 1), "none"},
		"cut off half way": {testManifest(t, h, 1)[:40], ""},
	} {
		p := filepath.Join(t.TempDir(), "set.enc")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Write(f, h, master, 0, strings.NewReader("x"), func(w io.Writer) error {
			_, err := w.Write(tc.list)
			return err
		})
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
		set, err := Open([]string{p})
		if err != nil {
			t.Fatal(err)
		}
		keys, err := set.SectionKeys(master)
		if err != nil {
			t.Fatal(err)
		}
		m, _, err := set.ReadManifest(keys)
		if tc.want == "none" {
			if err != nil || m == nil {
				t.Errorf("%s: %v", name, err)
			}
		} else if err == nil || m != nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, %v", name, m, err)
		}
		if err := set.DecryptData(keys, &limitedWriter{0}); !errors.Is(err, errDiskFull) {
			t.Errorf("%s: a full disk while restoring: %v", name, err)
		}
		if err := set.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestAddSlotRefusesParametersOutsideTheLimits(t *testing.T) {
	t.Parallel()

	ks, master := newPasswordKeySet(t, "pw")
	bad := testParams
	bad.MemoryKB = 1
	if err := ks.AddSlot(master, SlotRecovery, "Recovery code", []byte("x"), bad, nil, ""); err == nil || len(ks.Slots) != 1 {
		t.Fatalf("added %d slots, %v", len(ks.Slots), err)
	}
	ks.Slots[0].KDF.MemoryKiB = 1
	if _, err := ks.Unlock(0, []byte("pw")); err == nil {
		t.Error("a slot with parameters outside the limits unlocked")
	}
}

func TestSettingsAreThoseOfTheRegularSlot(t *testing.T) {
	t.Parallel()

	ks := KeySet{AuthMode: config.AuthModePassword, Slots: []Slot{
		{Type: SlotRecovery, KDF: KDF{Time: 9, MemoryKiB: 9 * 1024, Threads: 9}},
		{Type: SlotPassword, KDF: KDF{Time: 3, MemoryKiB: 64 * 1024, Threads: 2}},
	}}
	if got, want := ks.Settings(), (config.Argon2{Time: 3, MemoryMB: 64, Threads: 2}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := (&KeySet{AuthMode: config.AuthModePassword}).Settings(); got != (config.Argon2{}) {
		t.Errorf("no slots: %+v", got)
	}
}

func TestSectionKeysNeedAMasterKey(t *testing.T) {
	t.Parallel()

	if _, err := DeriveSectionKeys(make([]byte, cryptox.KeyLen-1), make([]byte, 32)); err == nil {
		t.Error("derived from a key that is too short")
	}
}
