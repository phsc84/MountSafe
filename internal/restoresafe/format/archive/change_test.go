package archive

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// buildWithHook backs up src with SkipUnreadable while change alters the file
// named target at the moment of hook (testHookOpen or testHookCopy), then
// restores the result into a new folder. Tests with hooks don't run in
// parallel.
func buildWithHook(t *testing.T, src, target string, hook *func(string), change func(path string)) (*manifest.Manifest, BuildStats, string) {
	t.Helper()
	var stats BuildStats
	*hook = func(path string) {
		if filepath.Base(path) == target {
			change(path)
		}
	}
	t.Cleanup(func() { testHookOpen, testHookCopy = nil, nil })

	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src})
	var tarBuf bytes.Buffer
	if err := BuildTar(context.Background(), &tarBuf, BuildOptions{SourceDir: src, SkipUnreadable: true, Stats: &stats}, mb); err != nil {
		t.Fatalf("BuildTar: %v", err)
	}
	m := roundTrip(t, mb)
	dest := t.TempDir()
	if err := restore(t, m, tarBuf.Bytes(), dest, false); err != nil {
		t.Fatalf("restore: %v", err)
	}
	return m, stats, dest
}

func entryOf(m *manifest.Manifest, p string) *manifest.Entry {
	for i := range m.Entries {
		if m.Entries[i].Path == p {
			return &m.Entries[i]
		}
	}
	return nil
}

func TestBuildTarFileVanishesBeforeItIsRead(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "gone.txt"), []byte("here at the walk"))
	mustWrite(t, filepath.Join(src, "kept.txt"), []byte("kept"))
	change := func(path string) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	m, stats, dest := buildWithHook(t, src, "gone.txt", &testHookOpen, change)

	if stats.Vanished != 1 || entryOf(m, "gone.txt") != nil {
		t.Fatalf("a vanished file is counted and left out: stats %+v, entry %+v", stats, entryOf(m, "gone.txt"))
	}
	if data, _ := os.ReadFile(filepath.Join(dest, "kept.txt")); string(data) != "kept" {
		t.Fatalf("the other file restored as %q", data)
	}
}

func TestBuildTarFileShrinksWhileRead(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "log.txt"), []byte(strings.Repeat("x", 4096)))
	mustWrite(t, filepath.Join(src, "z-after.txt"), []byte("after"))
	change := func(path string) {
		if err := os.Truncate(path, 100); err != nil {
			t.Fatal(err)
		}
	}
	m, stats, dest := buildWithHook(t, src, "log.txt", &testHookCopy, change)

	e := entryOf(m, "log.txt")
	if e == nil || e.Type != manifest.TypeSkipped || !e.Void || !strings.Contains(e.Reason, "became smaller") || stats.Skipped != 1 {
		t.Fatalf("a file that shrank is skipped with a void TAR entry: %+v, stats %+v", e, stats)
	}
	// The TAR stream stays valid: the file after it restores.
	if data, _ := os.ReadFile(filepath.Join(dest, "z-after.txt")); string(data) != "after" {
		t.Fatalf("the file after the void entry restored as %q", data)
	}
	if _, err := os.Stat(filepath.Join(dest, "log.txt")); !os.IsNotExist(err) {
		t.Fatal("the skipped file must not be restored")
	}
}

func TestBuildTarFileGrowsWhileRead(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "log.txt"), []byte("short"))
	mustWrite(t, filepath.Join(src, "z-after.txt"), []byte("after"))
	change := func(path string) {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(" and longer"); err != nil {
			t.Fatal(err)
		}
	}
	m, _, dest := buildWithHook(t, src, "log.txt", &testHookCopy, change)

	e := entryOf(m, "log.txt")
	if e == nil || e.Type != manifest.TypeSkipped || !e.Void || !strings.Contains(e.Reason, "grew") {
		t.Fatalf("a file that grew is skipped with a void TAR entry: %+v", e)
	}
	if data, _ := os.ReadFile(filepath.Join(dest, "z-after.txt")); string(data) != "after" {
		t.Fatalf("the file after the void entry restored as %q", data)
	}
}

// A folder deleted while the backup runs: when a.txt is opened, the folder
// b, which the walk lists next, is gone. It is counted as vanished, like a
// file deleted in the meantime, and the backup goes on.
func TestBuildTarCountsAFolderThatVanishes(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), []byte("alpha"))
	mustWrite(t, filepath.Join(src, "b", "c.txt"), []byte("gamma"))
	m, stats, _ := buildWithHook(t, src, "a.txt", &testHookOpen, func(string) {
		if err := os.RemoveAll(filepath.Join(src, "b")); err != nil {
			t.Fatal(err)
		}
	})
	if stats.Vanished != 1 || stats.Skipped != 0 || entryOf(m, "b/c.txt") != nil || entryOf(m, "a.txt") == nil {
		t.Fatalf("the vanished folder: stats %+v, entries %+v", stats, m.Entries)
	}
}

// rewriteInPlace writes new content of the same size into path, as a program
// that saves a file in place does. It waits for the clock to tick first:
// Windows stamps file times with the time of the last tick, and the times
// read before the copy must be older.
func rewriteInPlace(t *testing.T) func(path string) {
	return func(path string) {
		time.Sleep(50 * time.Millisecond)
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteAt([]byte(strings.Repeat("y", 4096)), 0); err != nil {
			t.Fatal(err)
		}
	}
}

// Core spec 6.5 (SF-4): a file rewritten in place, at the same size, while
// it is copied is unreadable: listed with on_unreadable_file: skip.
func TestBuildTarFileRewrittenWhileRead(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "db.bin"), []byte(strings.Repeat("x", 4096)))
	mustWrite(t, filepath.Join(src, "z-after.txt"), []byte("after"))
	m, stats, dest := buildWithHook(t, src, "db.bin", &testHookCopy, rewriteInPlace(t))

	e := entryOf(m, "db.bin")
	if e == nil || e.Type != manifest.TypeSkipped || !e.Void || !strings.Contains(e.Reason, "changed while it was backed up") || stats.Skipped != 1 {
		t.Fatalf("a file rewritten during the copy is skipped with a void TAR entry: %+v, stats %+v", e, stats)
	}
	if data, _ := os.ReadFile(filepath.Join(dest, "z-after.txt")); string(data) != "after" {
		t.Fatalf("the file after the void entry restored as %q", data)
	}
	if _, err := os.Stat(filepath.Join(dest, "db.bin")); !os.IsNotExist(err) {
		t.Fatal("the skipped file must not be restored")
	}
}

// ... and refused with on_unreadable_file: fail.
func TestBuildTarRefusesAFileRewrittenWhileRead(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "db.bin"), []byte(strings.Repeat("x", 4096)))
	rewrite := rewriteInPlace(t)
	testHookCopy = func(path string) { rewrite(path) }
	t.Cleanup(func() { testHookCopy = nil })

	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeFull, ChainID: "ABC123", DirectoryName: "src", SourcePath: src})
	err := BuildTar(context.Background(), io.Discard, BuildOptions{SourceDir: src}, mb)
	if err == nil || !strings.Contains(err.Error(), "changed while it was backed up") || !strings.Contains(err.Error(), "db.bin") {
		t.Fatalf("expected the backup to stop, got %v", err)
	}
}

// A file that only is read keeps its times: it is backed up as usual.
func TestBuildTarKeepsAFileReadByAnotherProgram(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "doc.txt"), []byte("content"))
	m, _, dest := buildWithHook(t, src, "doc.txt", &testHookCopy, func(path string) {
		if _, err := os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	})
	if e := entryOf(m, "doc.txt"); e == nil || e.Type != manifest.TypeFile {
		t.Fatalf("a file only read is backed up: %+v", e)
	}
	if data, _ := os.ReadFile(filepath.Join(dest, "doc.txt")); string(data) != "content" {
		t.Fatalf("restored as %q", data)
	}
}
