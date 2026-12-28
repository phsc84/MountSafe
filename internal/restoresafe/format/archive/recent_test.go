package archive

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// A program can write a file twice within the resolution of its times (core
// spec 6.8, SF-53): the content is then another one, the times are the same.

func TestDifferentialReadsAFileWrittenJustBeforeTheFullBackup(t *testing.T) {
	src := t.TempDir()
	path := filepath.Join(src, "db.bin")
	mustWrite(t, path, []byte(strings.Repeat("x", 4096)))
	mustWrite(t, filepath.Join(src, "same.txt"), []byte("same"))
	full, _, _, err := buildSet(t, context.Background(), src, nil)
	if err != nil {
		t.Fatal(err)
	}
	last := entryOf(full, "db.bin")
	f := openWithoutTimes(t, path)
	writeAll(t, f, "y")
	f.Close()

	written := time.Unix(0, max(last.ModTime, last.ChangeTime))
	for _, c := range []struct {
		started   time.Time // of the full backup
		unchanged int
	}{
		{written, 1},
		{written.Add(-time.Minute), 1},
		{written.Add(clockMargin - time.Second), 1},
		{written.Add(clockMargin + time.Minute), 2}, // its times decide
	} {
		_, stats, data, err := buildSetOf(t, context.Background(), src, full, c.started)
		if err != nil {
			t.Fatal(err)
		}
		if stats.Unchanged != c.unchanged || stats.Stored != 2-c.unchanged || bytes.Contains(data, []byte("yyyy")) != (c.unchanged == 1) {
			t.Errorf("full backup started %s after the write: %+v", c.started.Sub(written), stats)
		}
	}
}

func TestHoldsNeedsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a")
	mustWrite(t, path, []byte("x"))
	const sumOfX = "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881"
	b := &tarBuilder{ctx: context.Background(), buf: make([]byte, 16)}
	b.opts.BaseTime = time.Unix(1000, 0)
	at := time.Unix(1000, 0).UnixNano()
	for name, c := range map[string]struct {
		path, hash string
		want       bool
	}{
		"same":    {path, sumOfX, true},
		"other":   {path, strings.Repeat("0", 64), false},
		"no hash": {path, "x", false},
		"no file": {path + "-missing", sumOfX, false},
	} {
		if got := b.holds(c.path, &manifest.Entry{Size: 1, ModTime: at, Hash: c.hash}); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Where the times come late, a program that wrote the file just before the
// copy and once more during it leaves the same times.
func TestBuildTarReadsAFileWrittenJustNowTwice(t *testing.T) {
	for _, age := range []time.Duration{0, time.Hour} {
		src := t.TempDir()
		path := filepath.Join(src, "db.bin")
		mustWrite(t, path, []byte(strings.Repeat("x", 4096)))
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		setLateTimes(t, true)
		out := onContent(func() {
			f := openWithoutTimes(t, path)
			writeAll(t, f, "y")
			f.Close()
		})
		mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src})
		var stats BuildStats
		if err := BuildTar(context.Background(), out, BuildOptions{SourceDir: src, SkipUnreadable: true, Stats: &stats}, mb); err != nil {
			t.Fatal(err)
		}
		// A file last written an hour ago would get new times.
		if want := map[bool]int{true: 1}[age == 0]; stats.Skipped != want {
			t.Errorf("last written %s ago: %+v", age, stats)
		}
	}
}
