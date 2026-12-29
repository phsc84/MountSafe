package setwriter

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
)

// Two names that differ only in case, as in a folder WSL made
// case-sensitive, or that lower-case to the same text ("İ" and "i"): the
// manifest can hold only one of them. The backup leaves the other out and
// reports it instead of failing after everything was written.
func TestWriteLeavesOutANameThatDiffersOnlyInCase(t *testing.T) {
	t.Parallel()

	src, backupDir := t.TempDir(), t.TempDir()
	for _, name := range []string{"i.txt", "\u0130.txt", "other.txt"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if des, _ := os.ReadDir(src); len(des) != 3 {
		t.Skip("the file system folds these names")
	}
	ks, master := newKeySet(t)
	entry := naming.BackupEntry{DirectoryName: "src", ChainID: "ABC123", Date: "2026-09-26"}
	var leftOut []string
	res, err := Write(context.Background(), Params{
		SourceDir: src, OutputDir: backupDir, Entry: entry, RunID: "ABC123",
		KeySet: *ks, Master: master, SplitSizeBytes: 1 << 20,
		OnLeftOut: func(rel, _ string) { leftOut = append(leftOut, rel) },
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if len(leftOut) != 1 || res.Stats.BadNames != 1 || res.Manifest.Files != 2 {
		t.Fatalf("left out %q, stats %+v, files %d", leftOut, res.Stats, res.Manifest.Files)
	}
}

// The same names in different folders don't collide, whatever the walk has
// seen deeper down in between.
func TestWriteKeepsEqualNamesInDifferentFolders(t *testing.T) {
	t.Parallel()

	src, backupDir := t.TempDir(), t.TempDir()
	for _, name := range []string{"a/x/f.txt", "a/y/F.TXT", "b/x/f.txt", "f.txt"} {
		p := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ks, master := newKeySet(t)
	res, err := Write(context.Background(), Params{
		SourceDir: src, OutputDir: backupDir, Entry: naming.BackupEntry{DirectoryName: "src", ChainID: "ABC123", Date: "2026-09-26"}, RunID: "ABC123",
		KeySet: *ks, Master: master, SplitSizeBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Manifest.Files != 4 || res.Stats.BadNames != 0 {
		t.Fatalf("files %d, left out %d; want 4 and 0", res.Manifest.Files, res.Stats.BadNames)
	}
}
