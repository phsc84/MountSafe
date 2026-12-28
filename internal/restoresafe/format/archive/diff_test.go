package archive

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
)

func buildDiff(t *testing.T, opts BuildOptions) (*manifest.Manifest, []byte) {
	t.Helper()
	mb := manifest.NewBuilder(manifest.Header{SetType: manifest.SetTypeDiff, ChainID: "ABC123", DiffNumber: 1, DirectoryName: "src", SourcePath: opts.SourceDir})
	var buf bytes.Buffer
	if err := BuildTar(context.Background(), &buf, opts, mb); err != nil {
		t.Fatalf("BuildTar (differential): %v", err)
	}
	return roundTrip(t, mb), buf.Bytes()
}

func entryByPath(m *manifest.Manifest) map[string]manifest.Entry {
	out := make(map[string]manifest.Entry, len(m.Entries))
	for _, e := range m.Entries {
		out[e.Path] = e
	}
	return out
}

func TestDifferentialDetectsChanges(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "same.txt"), []byte("unchanged"))
	mustWrite(t, filepath.Join(src, "grow.txt"), []byte("short"))
	mustWrite(t, filepath.Join(src, "touch.txt"), []byte("same content"))
	mustWrite(t, filepath.Join(src, "sneaky.txt"), []byte("original"))
	mustWrite(t, filepath.Join(src, "gone.txt"), []byte("deleted later"))
	mustWrite(t, filepath.Join(src, "dir", "keep.txt"), []byte("keep"))
	base, _ := build(t, src)
	baseEntries := entryByPath(base)

	mustWrite(t, filepath.Join(src, "grow.txt"), []byte("much longer now"))
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(src, "touch.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	// Same size, new content, old last-write time restored: only the NTFS
	// change time reveals the edit.
	sneaky := filepath.Join(src, "sneaky.txt")
	mustWrite(t, sneaky, []byte("tampered"))
	orig := baseEntries["sneaky.txt"]
	if err := setTimes(sneaky, orig.CreationTime, orig.ModTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(src, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(src, "new.txt"), []byte("brand new"))

	var stats BuildStats
	m, tarData := buildDiff(t, BuildOptions{SourceDir: src, Base: base, Stats: &stats})
	got := entryByPath(m)

	for _, p := range []string{"same.txt", "dir/keep.txt"} {
		if e := got[p]; e.Origin != manifest.OriginFull || e.Offset != nil || e.Hash != baseEntries[p].Hash {
			t.Fatalf("%s must refer to the full backup, got %+v", p, e)
		}
	}
	for _, p := range []string{"grow.txt", "touch.txt", "sneaky.txt", "new.txt"} {
		if e := got[p]; e.Origin != manifest.OriginDiff || e.Offset == nil {
			t.Fatalf("%s must be stored in the differential, got %+v", p, e)
		}
	}
	if _, ok := got["gone.txt"]; ok {
		t.Fatal("deleted file must not be in the differential manifest")
	}
	if stats.Unchanged != 2 || stats.Stored != 4 {
		t.Fatalf("unexpected stats %+v", stats)
	}
	if m.Footer.DataBytes != int64(len("much longer now")+len("same content")+len("tampered")+len("brand new")) {
		t.Fatalf("unexpected data bytes %d", m.Footer.DataBytes)
	}

	// The differential's own section verifies on its own.
	r := NewRestorer(m, "", true)
	r.ExpectOwnContentOnly()
	if err := r.ExtractSection(bytes.NewReader(tarData), DecideOwn(m)); err != nil {
		t.Fatalf("verify own section: %v", err)
	}
	if err := r.Finish(); err != nil {
		t.Fatalf("finish own section: %v", err)
	}
}

// The progress of a differential counts the files it reads, not those
// unchanged since the full backup (GUI spec BR-3).
func TestDifferentialProgressLeavesOutUnchangedFiles(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "same.bin"), bytes.Repeat([]byte{1}, 3000))
	base, _ := build(t, src)
	mustWrite(t, filepath.Join(src, "new.txt"), []byte("new"))

	var progress atomic.Int64
	buildDiff(t, BuildOptions{SourceDir: src, Base: base, Progress: &progress})
	if got := progress.Load(); got != 3 {
		t.Fatalf("progress = %d, want the 3 bytes of new.txt", got)
	}
}

func TestDifferentialKeepsOlderVersionOfLockedChangedFile(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	db := filepath.Join(src, "busy.db")
	mustWrite(t, db, []byte("version 1"))
	mustWrite(t, filepath.Join(src, "fresh.db"), []byte("x"))
	base, _ := build(t, src)

	mustWrite(t, db, []byte("version 2 longer"))
	mustWrite(t, filepath.Join(src, "new.db"), []byte("new"))
	filelock.Hold(t, db)
	filelock.Hold(t, filepath.Join(src, "new.db"))

	var stale []string
	var stats BuildStats
	m, _ := buildDiff(t, BuildOptions{
		SourceDir: src, Base: base, SkipUnreadable: true, Stats: &stats,
		OnSkip: func(rel, _ string, isStale bool) {
			if isStale {
				stale = append(stale, rel)
			}
		},
	})
	got := entryByPath(m)
	if e := got["busy.db"]; !e.Stale || e.Origin != manifest.OriginFull || e.Size != int64(len("version 1")) {
		t.Fatalf("locked changed file must keep the full backup's version, got %+v", e)
	}
	if e := got["new.db"]; e.Type != manifest.TypeSkipped {
		t.Fatalf("locked new file must be skipped, got %+v", e)
	}
	if len(stale) != 1 || stats.Stale != 1 || stats.Skipped != 1 || m.Footer.Stale != 1 {
		t.Fatalf("unexpected report: stale=%v stats=%+v footer=%+v", stale, stats, m.Footer)
	}
}

// Core spec D6 (SF-8): on FAT and exFAT, without a change time (0), a file
// whose creation time or attributes changed is stored again.
func TestUnchangedComparesCreationTimeAndAttributes(t *testing.T) {
	t.Parallel()

	base := &manifest.Entry{Size: 10, ModTime: 1000, ChangeTime: 0, CreationTime: 500, Attributes: 0}
	same := basicInfo{ModTime: 1000, ChangeTime: 0, CreationTime: 500, Attributes: 0}
	if !unchanged(base, 10, same) {
		t.Fatal("equal metadata must count as unchanged")
	}
	hidden := same
	hidden.Attributes = manifest.AttrHidden
	readOnly := same
	readOnly.Attributes = manifest.AttrReadOnly
	created := same
	created.CreationTime = 600
	for name, meta := range map[string]basicInfo{"hidden": hidden, "read-only": readOnly, "creation time": created} {
		if unchanged(base, 10, meta) {
			t.Errorf("%s changed: must be stored again", name)
		}
	}
}

// Core spec 7.5 step 1 (SF-9): every file a differential takes from its
// full backup must be there, as it is in the target, before anything is
// written.
func TestCheckBaseReferencesFindsABrokenReference(t *testing.T) {
	t.Parallel()

	off := int64(0)
	baseFile := manifest.Entry{Path: "a.txt", Type: manifest.TypeFile, Size: 3, Hash: "aa", Offset: &off}
	base := &manifest.Manifest{Entries: []manifest.Entry{{Path: "dir", Type: manifest.TypeDir}, baseFile}}
	ref := manifest.Entry{Path: "a.txt", Type: manifest.TypeFile, Size: 3, Hash: "aa", Origin: manifest.OriginFull}
	own := manifest.Entry{Path: "b.txt", Type: manifest.TypeFile, Size: 1, Hash: "bb", Origin: manifest.OriginDiff, Offset: &off}
	stale := ref
	stale.Stale = true

	if err := CheckBaseReferences(&manifest.Manifest{Entries: []manifest.Entry{ref, own}}, base); err != nil {
		t.Fatalf("a sound reference: %v", err)
	}
	if err := CheckBaseReferences(&manifest.Manifest{Entries: []manifest.Entry{stale}}, base); err != nil {
		t.Fatalf("a stale file refers to the full backup too: %v", err)
	}
	for name, mutate := range map[string]func(e *manifest.Entry){
		"missing":        func(e *manifest.Entry) { e.Path = "other.txt" },
		"another size":   func(e *manifest.Entry) { e.Size = 4 },
		"another hash":   func(e *manifest.Entry) { e.Hash = "ab" },
		"a folder there": func(e *manifest.Entry) { e.Path = "dir" },
	} {
		target := ref
		mutate(&target)
		err := CheckBaseReferences(&manifest.Manifest{Entries: []manifest.Entry{target}}, base)
		if err == nil || !strings.Contains(err.Error(), target.Path) {
			t.Errorf("%s: expected an error naming %s, got %v", name, target.Path, err)
		}
	}
	noContent := *base
	noContent.Entries = []manifest.Entry{{Path: "a.txt", Type: manifest.TypeFile, Size: 3, Hash: "aa"}}
	if err := CheckBaseReferences(&manifest.Manifest{Entries: []manifest.Entry{ref}}, &noContent); err == nil {
		t.Error("a base entry without content in the full backup's data must be refused")
	}
}
