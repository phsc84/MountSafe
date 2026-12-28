package job

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/drive"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
)

// TestDeletePartsSkipsGoneFilesAndLeavesASetInUseWhole: whichever part
// another program holds, no other part is deleted.
func TestDeletePartsSkipsGoneFilesAndLeavesASetInUseWhole(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "a.enc"), filepath.Join(dir, "gone.enc"), filepath.Join(dir, "b.enc")}
	there := []string{paths[0], paths[2]}
	for _, p := range there {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, held := range there {
		release := filelock.Hold(t, held)
		removed, err := DeleteParts(paths)
		release()
		if err == nil || len(removed) != 0 {
			t.Fatalf("%s in use: removed %v, err %v", held, removed, err)
		}
		for _, p := range there {
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("%s in use: %v", held, err)
			}
		}
	}
	if removed, err := DeleteParts(paths); err != nil || !slices.Equal(removed, []string{"b.enc", "a.enc"}) {
		t.Fatalf("after the lock: removed %v, err %v", removed, err)
	}
}

// TestDeletePartsFailsWhenTheDriveIsGone: the parts on a drive that was
// pulled out aren't deleted (SF-36).
func TestDeletePartsFailsWhenTheDriveIsGone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.enc"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, unplug := drive.Map(t, dir)
	unplug()
	if removed, err := DeleteParts([]string{filepath.Join(root, "a.enc")}); err == nil || len(removed) != 0 {
		t.Fatalf("removed %v, err %v", removed, err)
	}
}
