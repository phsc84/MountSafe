package job

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
)

// A restore or verification starts the same way: lock, inventory, the
// chosen sets, the log; then the start question and the unlock (RF-103).
func TestOpenSelectionConfirmAndUnlock(t *testing.T) {
	t.Parallel()
	fx := testutil.NewBackupFixture(t, []byte("start-pw"))
	u := interacttest.Starting(string(fx.Password))

	sel, err := OpenSelection(context.Background(), u, fx.Config(), fx.BackupDir, []naming.BackupEntry{fx.Entry})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Selected) != 1 || sel.First().Entry != fx.Entry || len(sel.Inventory) == 0 || sel.Warnings != 0 {
		t.Fatalf("selection %+v", sel)
	}
	if u.LiveLog == "" || u.LiveLog != sel.Log.LivePath() {
		t.Fatalf("the UI must learn the live file, got %q", u.LiveLog)
	}
	if u.LogPath != sel.LogPath || sel.LogPath != naming.LogFileName(fx.BackupDir, sel.First().Header.Date, naming.BackupID(sel.First().Header.RunID)) {
		t.Fatalf("log %q, UI told %q", sel.LogPath, u.LogPath)
	}
	var r interact.Report
	sel.AddLockIssue(&r)
	if len(r.Issues) != 0 || sel.Warnings != 0 {
		t.Fatalf("no lock issue adds nothing: %+v", r)
	}

	masters, ok, err := ConfirmAndUnlock(u, sel, "Restore")
	if err != nil || !ok || len(masters) != 1 {
		t.Fatalf("ConfirmAndUnlock = %d keys, %v, %v", len(masters), ok, err)
	}
	masters.Zero()
	if len(u.Questions) == 0 || u.Questions[0] != "start" {
		t.Fatalf("questions %q", u.Questions)
	}

	// Close releases the lock: a backup can take it.
	sel.Close()
	lock, err := fsx.AcquireBackupLock(fx.BackupDir)
	if err != nil {
		t.Fatalf("the lock must be released: %v", err)
	}
	lock.Release()
}

func TestConfirmAndUnlockDeclinedOrRefused(t *testing.T) {
	t.Parallel()
	fx := testutil.NewBackupFixture(t, []byte("start-pw"))

	declined := &interacttest.Script{Starts: []interact.BackupStart{interact.BackupCancel}}
	sel, err := OpenSelection(context.Background(), declined, fx.Config(), fx.BackupDir, []naming.BackupEntry{fx.Entry})
	if err != nil {
		t.Fatal(err)
	}
	masters, ok, err := ConfirmAndUnlock(declined, sel, "Verification")
	sel.Close()
	if err != nil || ok || masters != nil {
		t.Fatalf("a declined start is no error and unlocks nothing: %v, %v", ok, err)
	}
	if log, _ := os.ReadFile(sel.LogPath); !strings.Contains(string(log), "Verification cancelled by user before start") {
		t.Fatalf("log %q", log)
	}

	wrong := interacttest.Starting("wrong", "wrong", "wrong")
	sel, err = OpenSelection(context.Background(), wrong, fx.Config(), fx.BackupDir, []naming.BackupEntry{fx.Entry})
	if err != nil {
		t.Fatal(err)
	}
	defer sel.Close()
	if _, ok, err := ConfirmAndUnlock(wrong, sel, "Restore"); err == nil || ok {
		t.Fatalf("wrong passwords must fail the unlock, got %v, %v", ok, err)
	}
}

// A lock another process holds is an issue of the plan, logged and counted.
func TestAddLockIssueCountsIt(t *testing.T) {
	t.Parallel()
	log, out := testutil.NewLog(t, "info")
	issue := &interact.Issue{Status: interact.StatusWarn, Text: "Another RestoreSafe window is backing up."}
	sel := &Selection{Log: log, lockIssue: issue}
	var r interact.Report
	sel.AddLockIssue(&r)
	if len(r.Issues) != 1 || sel.Warnings != 1 || !strings.Contains(out(), "Another RestoreSafe window") {
		t.Fatalf("report %+v, warnings %d, log %q", r, sel.Warnings, out())
	}
}

// A set that isn't there, or a backup directory that can't be read, ends
// the start and releases the lock.
func TestOpenSelectionReleasesTheLockOnError(t *testing.T) {
	t.Parallel()
	fx := testutil.NewBackupFixture(t, []byte("start-pw"))
	missing := naming.BackupEntry{DirectoryName: "Gone", ChainID: "ZZZ999", Date: "2026-01-01"}
	if _, err := OpenSelection(context.Background(), &interacttest.Script{}, fx.Config(), fx.BackupDir, []naming.BackupEntry{missing}); err == nil {
		t.Fatal("expected an unknown set to be refused")
	}
	lock, err := fsx.AcquireBackupLock(fx.BackupDir)
	if err != nil {
		t.Fatalf("the lock must be released after an error: %v", err)
	}
	lock.Release()

	if _, err := OpenSelection(context.Background(), &interacttest.Script{}, fx.Config(), filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Fatal("expected a backup directory that doesn't exist to be refused")
	}
}

// A selection that fails gives the lock back.
func TestOpenSelectionThatFails(t *testing.T) {
	t.Parallel()
	fx := testutil.NewBackupFixture(t, []byte("start-pw"))
	gone := fx.Entry
	gone.Date = "2001-01-01"
	if sel, err := OpenSelection(context.Background(), interacttest.Starting(string(fx.Password)), fx.Config(), fx.BackupDir, []naming.BackupEntry{gone}); err == nil {
		t.Fatalf("a set that isn't there was selected: %+v", sel)
	}
	lock, err := fsx.AcquireBackupLock(fx.BackupDir)
	if err != nil {
		t.Fatalf("the lock must be released: %v", err)
	}
	// The lock is this process's own, which Lock takes for one left behind
	// and waits for; the user cancels that.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpenSelection(cancelled, interacttest.Starting(string(fx.Password)), fx.Config(), fx.BackupDir, []naming.BackupEntry{fx.Entry}); !errors.Is(err, context.Canceled) {
		t.Errorf("a selection while a backup holds the lock: %v", err)
	}
	lock.Release()
}

// Without a log, the operation goes on with a warning.
func TestOpenSelectionWithoutALog(t *testing.T) {
	fx := testutil.NewBackupFixture(t, []byte("start-pw"))
	t.Setenv("TMP", filepath.Join(t.TempDir(), "gone"))
	sel, err := OpenSelection(context.Background(), interacttest.Starting(string(fx.Password)), fx.Config(), fx.BackupDir, []naming.BackupEntry{fx.Entry})
	if err != nil {
		t.Fatal(err)
	}
	defer sel.Close()
	if sel.Warnings != 1 {
		t.Errorf("%d warnings without a log, want 1", sel.Warnings)
	}
}
