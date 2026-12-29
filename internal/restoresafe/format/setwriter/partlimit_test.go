package setwriter

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/inventory"
)

// naming.MaxPartSequence: a set with more parts could never be read again,
// so writing one must fail instead of reporting a finished backup.
func TestWriteFailsAboveThePartLimit(t *testing.T) {
	t.Parallel()

	src, backupDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.bin"), bytes.Repeat([]byte{7}, 1100*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	ks, master := newKeySet(t)
	entry := naming.BackupEntry{DirectoryName: "src", ChainID: "ABC123", Date: "2026-09-26"}
	_, err := Write(context.Background(), Params{
		SourceDir: src, OutputDir: backupDir, Entry: entry, RunID: "ABC123",
		KeySet: *ks, Master: master, SplitSizeBytes: 1024,
	})
	if err == nil {
		t.Fatalf("Write reported success, but the set can't be read: %v", inventory.Find(t, backupDir, entry).Err)
	}
	if des, _ := os.ReadDir(backupDir); len(des) != 0 {
		t.Fatalf("%d files left behind", len(des))
	}
}
