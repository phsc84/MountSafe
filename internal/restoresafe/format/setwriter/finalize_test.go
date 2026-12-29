package setwriter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
)

// A virus scanner that holds a finished part for a moment must not cost the
// whole backup.
func TestFinalizePartsWaitsForAHeldFile(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "[src]_ABC123_2026-09-26_FULL-001.enc"+naming.TempSuffix)
	if err := os.WriteFile(tmp, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	release := filelock.Hold(t, tmp)
	go func() { time.Sleep(700 * time.Millisecond); release() }()
	if _, err := FinalizeParts([]string{tmp}); err != nil {
		t.Fatalf("FinalizeParts: %v", err)
	}
	if left, _ := catalog.ListTempParts(dir); len(left) != 0 {
		t.Fatalf("not renamed: %v", left)
	}
}

// SF-51: the final names are on the drive before Write returns, and so
// before the caller deletes an older backup; a drive that doesn't take them
// fails the backup.
func TestWriteFlushesTheFinalNames(t *testing.T) {
	ks, master := newKeySet(t)
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := flushNames
	t.Cleanup(func() { flushNames = old })
	for _, gone := range []error{nil, windows.ERROR_NO_SUCH_DEVICE} {
		dir, flushed := t.TempDir(), 0
		flushNames = func(to string, parts []string) error {
			if to != dir || len(parts) != 1 {
				t.Errorf("flushed %v in %s", parts, to)
			}
			for _, p := range parts {
				if _, err := os.Stat(p); err != nil {
					t.Errorf("flushed before it had its name: %v", err)
				}
			}
			flushed++
			return gone
		}
		entry := naming.BackupEntry{DirectoryName: "src", ChainID: "ABC123", Date: "2026-09-26"}
		res, err := Write(context.Background(), Params{SourceDir: src, OutputDir: dir, Entry: entry, RunID: "ABC123", KeySet: *ks, Master: master, SplitSizeBytes: 1 << 20, SyncParts: true})
		if !errors.Is(err, gone) || (res == nil) != (gone != nil) || flushed != 1 {
			t.Errorf("%v: %v, %v, flushed %d times", gone, res, err, flushed)
		}
	}
}
