package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/drive"
)

// TestRetentionFailsWhenTheDriveIsGone: the drive is pulled out between two
// old sets. The cleanup fails instead of counting the sets still on the drive
// as deleted (SF-36). It sets testHookBeforeRemoval, so it doesn't run in
// parallel.
func TestRetentionFailsWhenTheDriveIsGone(t *testing.T) {
	env := newRetentionEnv(t)
	older := env.writeFull(t, "Docs", "AAA001", "2026-03-13")
	env.writeDiffs(t, older, 2)
	env.writeFull(t, "Docs", "BBB002", "2026-03-14")
	root, unplug := drive.Map(t, env.dir)
	testHookBeforeRemoval = func(set naming.BackupEntry) {
		if set.DiffNumber == 1 {
			unplug()
		}
	}
	t.Cleanup(func() { testHookBeforeRemoval = nil })

	log, logPath := fileLogger(t)
	err := applyRetentionPolicy(root, knownSets{}, 1, 0, docsSources(), nil, log)
	log.Close()
	if err == nil || !strings.Contains(err.Error(), "can't be deleted") {
		t.Errorf("the cleanup must fail, got %v", err)
	}
	facts, _ := logging.ReadFacts(logPath)
	if f := facts.Cleanup; f == nil || f.Result != logging.ResultFailed || f.Removed != 1 {
		t.Errorf("expected a failed cleanup of 1 set, got %+v", f)
	}
	infos, err := catalog.Inventory(env.dir)
	if err != nil || len(infos) != 3 {
		t.Errorf("expected the full backup, its first differential and the new one, got %d sets, %v", len(infos), err)
	}
}

// TestRetentionGoesOnAfterACrash: RestoreSafe ended while it deleted an old
// full backup, whose first part is still there. What is left never counts as
// a backup and doesn't stop later cleanups. It stays until the user deletes
// it: a backup that is being moved back looks the same (SF-98).
func TestRetentionGoesOnAfterACrash(t *testing.T) {
	env := newRetentionEnv(t)
	src := filepath.Join(t.TempDir(), "Docs")
	createFile(t, filepath.Join(src, "big.bin"), testutil.RandomText(3<<20))
	older := naming.BackupEntry{DirectoryName: "Docs", ChainID: "AAA001", Date: "2026-03-13"}
	testutil.WriteFullSet(t, src, env.dir, older, env.ks, env.master)
	surplus := env.writeFull(t, "Docs", "AAB002", "2026-03-13")
	surplusParts := env.parts(t, surplus)
	newer := env.writeFull(t, "Docs", "BBB002", "2026-03-14")
	parts := env.parts(t, older)
	if len(parts) < 2 {
		t.Fatalf("the old backup must have several parts, got %v", parts)
	}
	if err := os.Remove(parts[len(parts)-1]); err != nil {
		t.Fatal(err)
	}

	infos, err := catalog.Inventory(env.dir)
	if err != nil || len(infos) != 3 {
		t.Fatalf("%d sets, %v", len(infos), err)
	}
	for _, info := range infos {
		if info.Complete() != (info.Entry != older) {
			t.Errorf("%s: complete %v, %v", info.Entry, info.Complete(), info.Err)
		}
	}
	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range surplusParts {
		assertNotExists(t, p)
	}
	for _, p := range append(env.parts(t, newer), parts[:len(parts)-1]...) {
		assertExists(t, p)
	}
}

// TestDeleteOrphanLogFilesKeepsTheLogOfAnUnreadableSet: the header of a
// differential names its run. While it can't be read, the logs of its date
// are kept.
func TestDeleteOrphanLogFilesKeepsTheLogOfAnUnreadableSet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	createFile(t, naming.PartFileName(dir, naming.BackupEntry{DirectoryName: "Docs", ChainID: "AAA001", Date: "2026-03-15", DiffNumber: 1}, 1), "damaged")
	log := naming.LogFileName(dir, "2026-03-15", "RUN001")
	orphan := naming.LogFileName(dir, "2026-03-13", "RUN002")
	createFile(t, log, "log of the differential")
	createFile(t, orphan, "orphan")

	deleted, err := deleteOrphanLogFiles(dir)
	if err != nil || len(deleted) != 1 {
		t.Fatalf("deleted %v, %v", deleted, err)
	}
	assertExists(t, log)
	assertNotExists(t, orphan)
}
