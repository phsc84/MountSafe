package archive

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// On FAT and exFAT the times of a file change only when the program that
// wrote it closes it (core spec 6.8, SF-49).

// openWithoutTimes opens path for writing in such a way that its times stay
// as they are when it is written, as on FAT and exFAT.
func openWithoutTimes(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	info := struct {
		Creation, Access, Write, Change int64
		Attributes                      uint32
	}{-1, -1, -1, -1, 0}
	if err := windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		t.Fatal(err)
	}
	return f
}

func setLateTimes(t *testing.T, late bool) {
	old := lateTimes
	lateTimes = func(string) bool { return late }
	t.Cleanup(func() { lateTimes = old })
}

func writeAll(t *testing.T, f *os.File, char string) {
	t.Helper()
	if _, err := f.WriteAt([]byte(strings.Repeat(char, 4096)), 0); err != nil {
		t.Fatal(err)
	}
}

func buildSet(t *testing.T, ctx context.Context, src string, base *manifest.Manifest) (*manifest.Manifest, BuildStats, []byte, error) {
	t.Helper()
	return buildSetOf(t, ctx, src, base, time.Now().Add(time.Hour))
}

// buildSetOf is buildSet with the time the full backup was started; buildSet
// says that it was long after the last change of any file.
func buildSetOf(t *testing.T, ctx context.Context, src string, base *manifest.Manifest, baseTime time.Time) (*manifest.Manifest, BuildStats, []byte, error) {
	t.Helper()
	header := manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src}
	if base != nil {
		header.SetType, header.DiffNumber = manifest.SetTypeDiff, 1
	}
	mb := manifest.NewBuilder(header)
	var stats BuildStats
	var tarBuf bytes.Buffer
	if err := BuildTar(ctx, &tarBuf, BuildOptions{SourceDir: src, SkipUnreadable: true, Stats: &stats, Base: base, BaseTime: baseTime}, mb); err != nil {
		return nil, stats, nil, err
	}
	return roundTrip(t, mb), stats, tarBuf.Bytes(), nil
}

func TestDifferentialReadsAFileOpenForWriting(t *testing.T) {
	src := t.TempDir()
	path := filepath.Join(src, "db.bin")
	mustWrite(t, path, []byte(strings.Repeat("x", 4096)))
	mustWrite(t, filepath.Join(src, "closed.txt"), []byte("closed"))
	full, _, _, err := buildSet(t, context.Background(), src, nil)
	if err != nil {
		t.Fatal(err)
	}

	f := openWithoutTimes(t, path)
	writeAll(t, f, "y")
	for _, late := range []bool{false, true} {
		setLateTimes(t, late)
		_, stats, data, err := buildSet(t, context.Background(), src, full)
		if err != nil {
			t.Fatal(err)
		}
		// Without late times the test shows that size and times are the same.
		want := BuildStats{Unchanged: 2}
		if late {
			want = BuildStats{Unchanged: 1, Stored: 1}
		}
		if stats.Unchanged != want.Unchanged || stats.Stored != want.Stored || bytes.Contains(data, []byte("yyyy")) != late {
			t.Errorf("late times %v: %+v", late, stats)
		}
	}
	f.Close()
	if _, stats, _, err := buildSet(t, context.Background(), src, full); err != nil || stats.Stored != 0 {
		t.Errorf("no program has a file open: %+v, %v", stats, err)
	}
}

func TestBuildTarReadsAFileOpenForWritingTwice(t *testing.T) {
	src := t.TempDir()
	path := filepath.Join(src, "db.bin")
	mustWrite(t, path, []byte(strings.Repeat("x", 4096)))
	f := openWithoutTimes(t, path)
	setLateTimes(t, true)

	m, stats, _, err := buildSet(t, context.Background(), src, nil)
	if e := entryOf(m, "db.bin"); err != nil || e == nil || e.Type != manifest.TypeFile || stats.Skipped != 0 {
		t.Fatalf("open, but not written: %+v, %+v, %v", e, stats, err)
	}

	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src})
	out := onContent(func() { writeAll(t, f, "y") })
	if err := BuildTar(context.Background(), out, BuildOptions{SourceDir: src, SkipUnreadable: true, Stats: &stats}, mb); err != nil {
		t.Fatal(err)
	}
	if e := entryOf(roundTrip(t, mb), "db.bin"); e == nil || e.Type != manifest.TypeSkipped || !strings.Contains(e.Reason, "changed while it was backed up") || stats.Skipped != 1 {
		t.Fatalf("written during the copy: %+v, %+v", e, stats)
	}
}

// onContent is a TAR output that is called when the content of the file
// arrives in it.
type onContent func()

func (do onContent) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("xxxx")) {
		do()
	}
	return len(p), nil
}

func TestBuildTarStopsAfterACancelWhileCopying(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "only.txt"), nil)
	ctx, cancel := context.WithCancel(context.Background())
	testHookCopy = func(string) { cancel() }
	t.Cleanup(func() { testHookCopy = nil })
	if _, _, _, err := buildSet(t, ctx, src, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestLateTimes(t *testing.T) {
	if dir := t.TempDir(); lateTimes(dir) {
		t.Errorf("the times in %s are said to come late", dir)
	}
	for meta, want := range map[basicInfo]bool{{ChangeTime: 1}: false, {}: true} {
		if got := (&tarBuilder{}).timesComeLate(meta); got != want {
			t.Errorf("%+v: %v", meta, got)
		}
	}
}

func TestOpenForWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a")
	mustWrite(t, path, []byte("x"))
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if openForWriting(path) {
		t.Error("no program has it open for writing")
	}
	f := openWithoutTimes(t, path)
	if !openForWriting(path) {
		t.Error("a program has it open for writing")
	}
	f.Close()
	if openForWriting(path) {
		t.Error("the program closed it")
	}
}
