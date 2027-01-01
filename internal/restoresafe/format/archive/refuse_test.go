package archive

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"

	"golang.org/x/sys/windows"
)

// tarEntry is one entry of a TAR stream a test crafts.
type tarEntry struct {
	name string
	data string
	typ  byte
	size int64 // the header's size; -1 means len(data)
}

func craftTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		size := e.size
		if size < 0 {
			size = int64(len(e.data))
		}
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Typeflag: typ, Size: size, Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.data)); err != nil && !errors.Is(err, tar.ErrWriteTooLong) {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil && !strings.Contains(err.Error(), "missed writing") {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// alphaManifest backs up a source with one file a.txt = "alpha".
func alphaManifest(t *testing.T) *manifest.Manifest {
	t.Helper()
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	m, _ := build(t, src)
	return m
}

func TestExtractSectionRefusesWhatRestoreSafeNeverWrites(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		tar  []tarEntry
		want string
	}{
		{"a file twice", []tarEntry{{name: "a.txt", data: "alpha", size: -1}, {name: "a.txt", data: "alpha", size: -1}}, "holds a.txt twice"},
		{"a size the manifest does not have", []tarEntry{{name: "a.txt", data: "alphabet", size: -1}}, "in the backup's file list"},
		{"a directory entry", []tarEntry{{name: "a.txt", typ: tar.TypeDir, size: 0}}, "something other than a file"},
		{"a file not in the manifest", []tarEntry{{name: "b.txt", data: "beta", size: -1}}, "isn't in the backup's file list"},
	} {
		m := alphaManifest(t)
		err := restore(t, m, craftTar(t, tc.tar...), t.TempDir(), true)
		// It counts as damage, so that the next backup is a full one (SF-116).
		if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.Is(err, cryptox.ErrMalformed) {
			t.Fatalf("%s: expected an error with %q that means damage, got %v", tc.name, tc.want, err)
		}
	}
}

func TestExtractSectionRefusesATruncatedStream(t *testing.T) {
	t.Parallel()

	m := alphaManifest(t)
	data := craftTar(t, tarEntry{name: "a.txt", data: "alpha", size: -1})
	r := NewRestorer(m, t.TempDir(), true)
	err := r.ExtractSection(bytes.NewReader(data[:100]), DecideOwn(m)) // inside the first header
	if err == nil || !strings.Contains(err.Error(), "The backup data can't be read: it ends too early") || !errors.Is(err, cryptox.ErrMalformed) {
		t.Fatalf("expected a TAR read error, got %v", err)
	}
}

func TestExtractRefusesToOverwriteAFileInTheDestination(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	m, data := build(t, src)
	dest := t.TempDir()
	mustWrite(t, filepath.Join(dest, "a.txt"), []byte("the user's file"))

	err := restore(t, m, data, dest, false)
	if err == nil || !strings.Contains(err.Error(), "can't be created: it already exists") {
		t.Fatalf("expected the existing file to be refused, got %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(got) != "the user's file" {
		t.Fatalf("the existing file was changed to %q", got)
	}
}

func TestStaleFilesAndDecideFromBaseFollowTheManifest(t *testing.T) {
	t.Parallel()

	m := &manifest.Manifest{Entries: []manifest.Entry{
		{Path: "dir", Type: manifest.TypeDir},
		{Path: "dir/full.txt", Type: manifest.TypeFile, Origin: manifest.OriginFull},
		{Path: "dir/stale.txt", Type: manifest.TypeFile, Origin: manifest.OriginFull, Stale: true},
		{Path: "dir/new.txt", Type: manifest.TypeFile, Origin: manifest.OriginDiff},
	}}
	if got := StaleFiles(m); len(got) != 1 || got[0] != "dir/stale.txt" {
		t.Fatalf("StaleFiles = %v", got)
	}

	at := func(off int64) *int64 { return &off }
	base := &manifest.Manifest{Entries: []manifest.Entry{
		{Path: "dir", Type: manifest.TypeDir},
		{Path: "dir/full.txt", Type: manifest.TypeFile, Origin: manifest.OriginFull, Offset: at(0)},
		{Path: "dir/stale.txt", Type: manifest.TypeFile, Origin: manifest.OriginFull, Offset: at(1024)},
		{Path: "dir/new.txt", Type: manifest.TypeFile, Origin: manifest.OriginFull, Offset: at(2048)},
		{Path: "dir/gone.txt", Type: manifest.TypeFile, Origin: manifest.OriginFull, Offset: at(3072)},
		{Path: "dir/void.txt", Type: manifest.TypeSkipped, Reason: "locked", Void: true},
	}}
	decide := DecideFromBase(m, base)
	for name, want := range map[string]struct {
		action Action
		offset int64 // -1: no entry
	}{
		"dir/full.txt":  {ActionExtract, 0},
		"dir/stale.txt": {ActionExtract, 1024}, // the older version comes from the full backup
		"dir/new.txt":   {ActionSkip, 2048},    // superseded by the differential
		"dir/gone.txt":  {ActionSkip, 3072},    // deleted since the full backup
		"dir/void.txt":  {ActionSkip, -1},      // a void entry of the full backup
	} {
		e, action, err := decide(name)
		offset := int64(-1)
		if e != nil && e.Offset != nil {
			offset = *e.Offset
		}
		if err != nil || action != want.action || offset != want.offset || (action == ActionExtract && e.Path != name) {
			t.Fatalf("decide(%q) = %v, %v, %v; want %v at %d", name, e, action, err, want.action, want.offset)
		}
	}
	if _, _, err := decide("dir/other.txt"); err == nil || !strings.Contains(err.Error(), "isn't in the backup's file list") {
		t.Fatalf("a TAR entry the full backup's manifest doesn't list: got %v", err)
	}
}

// A TAR entry must start where the manifest places it, and only zeros may
// follow the end-of-archive marker (core 7.4).
func TestExtractSectionBindsOffsetsAndTheEndOfTheArchive(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	mustWrite(t, filepath.Join(src, "b.txt"), []byte("beta"))
	m, data := build(t, src)
	var a *manifest.Entry
	for i := range m.Entries {
		if m.Entries[i].Path == "a.txt" {
			a = &m.Entries[i]
		}
	}
	if err := restore(t, m, data, t.TempDir(), true); err != nil {
		t.Fatalf("the stream as written: %v", err)
	}

	shifted := *a.Offset + blockSize
	a.Offset = &shifted
	err := restore(t, m, data, t.TempDir(), true)
	if err == nil || !strings.Contains(err.Error(), `a.txt starts at byte 0`) {
		t.Fatalf("an entry shifted by one block: got %v", err)
	}
	*a.Offset = 0

	swapped := craftTar(t, tarEntry{name: "b.txt", data: "beta", size: -1}, tarEntry{name: "a.txt", data: "alpha", size: -1})
	if err := restore(t, m, swapped, t.TempDir(), true); err == nil || !strings.Contains(err.Error(), "by the backup's file list") {
		t.Fatalf("entries in another order: got %v", err)
	}

	padded := append(append([]byte{}, data...), make([]byte, 4096)...)
	if err := restore(t, m, padded, t.TempDir(), true); err != nil {
		t.Fatalf("zero padding after the end of the archive: %v", err)
	}
	trailing := append(append([]byte{}, data...), make([]byte, 600)...)
	trailing[len(trailing)-1] = 'x'
	for _, verifyOnly := range []bool{true, false} {
		err := restore(t, m, trailing, t.TempDir(), verifyOnly)
		if err == nil || !strings.Contains(err.Error(), "goes on after its end") {
			t.Fatalf("verifyOnly=%v, data after the end of the archive: got %v", verifyOnly, err)
		}
	}
}

func TestExtractReportsContentCutOffInsideAFile(t *testing.T) {
	t.Parallel()

	m := alphaManifest(t)
	data := craftTar(t, tarEntry{name: "a.txt", data: "alpha", size: -1})
	cut := data[:512+3] // the header and three of the five bytes
	for _, verifyOnly := range []bool{true, false} {
		dest := t.TempDir()
		r := NewRestorer(m, dest, verifyOnly)
		err := r.ExtractSection(bytes.NewReader(cut), DecideOwn(m))
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("verifyOnly=%v: expected the cut-off content to be reported, got %v", verifyOnly, err)
		}
		if _, err := os.Stat(filepath.Join(dest, "a.txt")); !os.IsNotExist(err) {
			t.Fatalf("verifyOnly=%v: the cut-off a.txt must not be left (core 7.7), got %v", verifyOnly, err)
		}
	}
}

// A file whose content fails its checksum is deleted, so no file with wrong
// content stays under its real name (core spec 7.7).
func TestExtractDeletesAFileThatFailsItsChecksum(t *testing.T) {
	t.Parallel()

	m := alphaManifest(t)
	dest := t.TempDir()
	err := restore(t, m, craftTar(t, tarEntry{name: "a.txt", data: "alphx", size: -1}), dest, false)
	if err == nil || !strings.Contains(err.Error(), "doesn't match its checksum") {
		t.Fatalf("expected the checksum error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("a.txt with wrong content must be deleted, got %v", err)
	}
}

func TestCreateDirectoriesRefusesAFolderThatExists(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "nested", "a.txt"), []byte("alpha"))
	m, _ := build(t, src)
	dest := t.TempDir()
	if err := os.Mkdir(filepath.Join(dest, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	err := NewRestorer(m, dest, false).CreateDirectories()
	if err == nil || !strings.Contains(err.Error(), "can't be created: it already exists") {
		t.Fatalf("expected the existing folder to be refused, got %v", err)
	}
}

func TestNormalizeExcludesKeepsOnlyFoldersInsideTheSource(t *testing.T) {
	t.Parallel()

	src := filepath.Join(t.TempDir(), "src")
	inside := filepath.Join(src, "backup")
	got := normalizeExcludes(src, []string{"", filepath.Join(src, "..", "other"), filepath.Dir(src), inside + string(filepath.Separator)})
	if len(got) != 1 || got[0] != inside {
		t.Fatalf("normalizeExcludes = %v, want only %s", got, inside)
	}
}

func TestUnreadableFileErrorKeepsItsCause(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	locked := filepath.Join(src, "mail.pst")
	mustWrite(t, locked, []byte("mail"))
	filelock.Hold(t, locked)

	_, _, err := buildWith(t, BuildOptions{SourceDir: src})
	var unreadable *unreadableError
	if !errors.As(err, &unreadable) || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("expected the sharing violation inside the unreadable-file error, got %v", err)
	}
}

// failingWriter takes n bytes, then fails like a full disk.
type failingWriter struct{ n int }

var errDiskFull = errors.New("disk full")

func (w *failingWriter) Write(p []byte) (int, error) {
	if len(p) > w.n {
		k := w.n
		w.n = 0
		return k, errDiskFull
	}
	w.n -= len(p)
	return len(p), nil
}

// fullDisk writes n bytes to w, then fails like a full disk.
type fullDisk struct {
	w io.Writer
	n int
}

func (d *fullDisk) Write(p []byte) (int, error) {
	if len(p) <= d.n {
		d.n -= len(p)
		return d.w.Write(p)
	}
	k, err := d.w.Write(p[:d.n])
	d.n = 0
	if err != nil {
		return k, err
	}
	return k, errDiskFull
}

// A full disk during a restore (fault matrix in internal/e2e): the write
// error ends the section, the partly written file is deleted, and no later
// file is created. The restore workflow
// marks any such error INCOMPLETE (e2e TestDamagedSetIsRefused/bit in data).
// Not parallel: it sets a test hook.
func TestRestoreStopsWhenTheDestinationIsFull(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.bin"), bytes.Repeat([]byte{7}, 200_000))
	mustWrite(t, filepath.Join(src, "b.txt"), []byte("after a"))
	m, tarData := build(t, src)
	t.Cleanup(func() { testHookRestoreWriter = nil })

	// At the first byte, and in the middle of a.bin.
	for _, n := range []int{0, 100_000} {
		testHookRestoreWriter = func(f io.Writer) io.Writer { return &fullDisk{w: f, n: n} }
		dest := t.TempDir()
		err := restore(t, m, tarData, dest, false)
		if !errors.Is(err, errDiskFull) || !strings.Contains(err.Error(), "can't be written") || !strings.Contains(err.Error(), "a.bin") {
			t.Fatalf("destination full after %d bytes: expected the write error naming a.bin, got %v", n, err)
		}
		if _, err := os.Stat(filepath.Join(dest, "a.bin")); !os.IsNotExist(err) {
			t.Errorf("destination full after %d bytes: the partly written a.bin must be deleted (core 7.7), got %v", n, err)
		}
		if _, err := os.Stat(filepath.Join(dest, "b.txt")); !os.IsNotExist(err) {
			t.Errorf("destination full after %d bytes: the restore must stop before b.txt, got %v", n, err)
		}
	}
}

func TestBuildTarStopsWhenTheOutputFails(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.bin"), bytes.Repeat([]byte{7}, 200_000))

	// In the header, in the content, and in the padding of the last block.
	for _, n := range []int{100, 100_000, 200_512 + 100} {
		mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src})
		err := BuildTar(context.Background(), &failingWriter{n: n}, BuildOptions{SourceDir: src}, mb)
		if !errors.Is(err, errDiskFull) || !strings.Contains(err.Error(), "can't be written") {
			t.Fatalf("output failing after %d bytes: expected the write error, got %v", n, err)
		}
	}
}

func TestBuildTarReportsAMissingSourceFolder(t *testing.T) {
	t.Parallel()

	src := filepath.Join(t.TempDir(), "gone")
	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "gone", SourcePath: src})
	err := BuildTar(context.Background(), &bytes.Buffer{}, BuildOptions{SourceDir: src}, mb)
	if err == nil || !strings.Contains(err.Error(), "gone doesn't exist any more") {
		t.Fatalf("expected the missing folder to be reported, got %v", err)
	}
}

func TestBuildTarCountsProgressAndStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	mustWrite(t, filepath.Join(src, "dir", "b.bin"), bytes.Repeat([]byte{1}, 3000))

	var progress atomic.Int64
	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src})
	if err := BuildTar(context.Background(), &bytes.Buffer{}, BuildOptions{SourceDir: src, Progress: &progress}, mb); err != nil {
		t.Fatal(err)
	}
	if got := progress.Load(); got != 3005 {
		t.Fatalf("progress = %d, want the 3005 bytes of the files", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mb = manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src})
	if err := BuildTar(ctx, &bytes.Buffer{}, BuildOptions{SourceDir: src}, mb); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// TestRestoreGoesOnWhenTheDestinationRefusesTimes: a destination that
// refuses times or attributes, as some network shares do, doesn't fail the
// restore; the file and folder are named for a warning each, the other
// files keep their times (core spec 7.2, SF-21).
func TestRestoreGoesOnWhenTheDestinationRefusesTimes(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	mustWrite(t, filepath.Join(src, "nested", "b.txt"), []byte("beta"))
	old := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	setFileTimes(t, filepath.Join(src, "a.txt"), old, old)
	m, tarData := build(t, src)

	refused := errors.New("the share refuses it")
	testHookSetMetadata = func(path string) error {
		if strings.HasSuffix(path, "b.txt") || strings.HasSuffix(path, "nested") {
			return refused
		}
		return nil
	}
	t.Cleanup(func() { testHookSetMetadata = nil })

	dest := t.TempDir()
	r := NewRestorer(m, dest, false)
	if err := r.CreateDirectories(); err != nil {
		t.Fatal(err)
	}
	if err := r.ExtractSection(bytes.NewReader(tarData), DecideOwn(m)); err != nil {
		t.Fatalf("a refused time must not fail the restore: %v", err)
	}
	if err := r.Finish(); err != nil {
		t.Fatalf("a refused time must not fail the restore: %v", err)
	}
	var got []string
	for _, f := range r.MetadataFailures() {
		if !errors.Is(f.Err, refused) {
			t.Errorf("%s: expected the refusal as reason, got %v", f.Path, f.Err)
		}
		got = append(got, f.Path)
	}
	if strings.Join(got, "|") != "nested/b.txt|nested" {
		t.Fatalf("expected b.txt, then its folder, got %q", got)
	}
	if content, err := os.ReadFile(filepath.Join(dest, "nested", "b.txt")); err != nil || string(content) != "beta" {
		t.Fatalf("b.txt must be restored with its content: %q, %v", content, err)
	}
	if fi, err := os.Stat(filepath.Join(dest, "a.txt")); err != nil || !fi.ModTime().Equal(old) {
		t.Fatalf("a.txt must keep its time: %v, %v", fi, err)
	}
}
