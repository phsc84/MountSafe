package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
)

// writeVerifyFact writes the result of a verification of set into the log of
// run.
func writeVerifyFact(t *testing.T, dir string, run naming.BackupEntry, set naming.BackupEntry, result string) string {
	t.Helper()
	path := naming.LogFileName(dir, run.Date, run.ChainID)
	log, err := logging.NewLogger(path, "info")
	if err != nil {
		t.Fatal(err)
	}
	log.Fact(logging.Fact{Kind: logging.FactVerify, Result: result, Set: set.String()})
	log.Close()
	return path
}

// A verification found the newest full backup damaged. The next backup was a
// differential of it, which can't be restored either, and it ended without a
// warning (SF-107). It starts a new chain instead, the older good backup
// stays, and the plan says both.
func TestBackupAfterAFailedVerificationStartsANewChain(t *testing.T) {
	env := newPreviewEnv(t, 2, 0)
	good := env.writeLargeFull(t, "AAA001", "2026-09-01")
	bad := env.writeLargeFull(t, "BBB002", "2026-09-10")
	env.writeDiffs(t, bad, 1)
	log := writeVerifyFact(t, env.dir, bad, bad, logging.ResultFailed)

	previewed, deleted := env.previewAndRun(t, "y")
	assertPreviewMatches(t, previewed, deleted, 0)
	names := env.setNames(t)
	if len(names) != 4 || strings.Contains(strings.Join(names, " "), "DIFF002") {
		t.Fatalf("want a new full backup beside %s and the chain of %s, got %v", good, bad, names)
	}
	assertExists(t, log)

	// A later verification that finds nothing counts instead.
	writeVerifyFact(t, env.dir, bad, bad, logging.ResultOK)
	previewed, deleted = env.previewAndRun(t, "f")
	assertPreviewMatches(t, previewed, deleted, 3)
}

// The log that says a set is damaged stays as long as the set, also when the
// sets of its run are gone: a differential deleted by hand after its
// verification named its full backup.
func TestTheLogThatNamesADamagedSetStays(t *testing.T) {
	env := newRetentionEnv(t)
	set := env.writeFull(t, "Docs", "ABC123", "2026-03-14")
	gone := naming.BackupEntry{DirectoryName: "Docs", ChainID: "GGG777", Date: "2026-03-20"}
	kept := writeVerifyFact(t, env.dir, gone, set, logging.ResultFailed)
	deleted, err := deleteOrphanLogFiles(env.dir)
	if err != nil || len(deleted) != 0 {
		t.Fatalf("deleted %v, %v", deleted, err)
	}
	writeVerifyFact(t, env.dir, gone, set, logging.ResultOK)
	deleted, err = deleteOrphanLogFiles(env.dir)
	if err != nil || len(deleted) != 1 || deleted[0] != filepath.Base(kept) {
		t.Fatalf("deleted %v, %v; want the log without a set or damage", deleted, err)
	}
}

// A log that another program has locked may name a damaged backup: the run
// says that it can't know, and deletes nothing (SF-115).
func TestBackupWarnsOfALogItCantRead(t *testing.T) {
	env := newPreviewEnv(t, 2, 0)
	env.writeLargeFull(t, "AAA001", "2026-09-01")
	env.writeLargeFull(t, "BBB002", "2026-09-10")
	newest := env.writeLargeFull(t, "CCC003", "2026-09-20")
	log := writeVerifyFact(t, env.dir, newest, newest, logging.ResultFailed)
	release := filelock.Hold(t, log)
	before := env.setNames(t)
	_, deleted := env.previewAndRun(t, "y")
	release()
	if len(deleted) != 0 || len(env.setNames(t)) != len(before)+1 {
		t.Errorf("deleted %v of %v", deleted, before)
	}
	runs, err := filepath.Glob(filepath.Join(env.dir, "*.log"))
	if err != nil {
		t.Fatal(err)
	}
	warned := false
	for _, run := range runs {
		facts, err := logging.ReadFacts(run)
		if err != nil {
			t.Fatal(err)
		}
		if facts.Backup != nil && run != log {
			warned = facts.Backup.Result == logging.ResultWarnings && facts.Cleanup != nil && facts.Cleanup.Result == logging.ResultWarnings
		}
	}
	if !warned {
		t.Errorf("the run ended without a warning: %v", runs)
	}
}

// A log that can't be read may be the only one that names a damaged backup,
// so the cleanup of old logs leaves it (SF-117).
func TestAnOldLogThatCantBeReadStays(t *testing.T) {
	env := newPreviewEnv(t, 2, 0)
	log := naming.LogFileName(env.dir, "2026-01-01", "GONE01")
	if err := os.WriteFile(log, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	release := filelock.Hold(t, log)
	deleted, err := deleteOrphanLogFiles(env.dir)
	release()
	if err != nil || len(deleted) != 0 {
		t.Errorf("deleted %v, %v", deleted, err)
	}
	if deleted, err = deleteOrphanLogFiles(env.dir); err != nil || len(deleted) != 1 {
		t.Errorf("once it can be read: deleted %v, %v", deleted, err)
	}
}
