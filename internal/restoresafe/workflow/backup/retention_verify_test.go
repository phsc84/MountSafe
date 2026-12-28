package backup

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
)

// A backup whose verification after writing fails deletes no old backup,
// although retention would delete one (core spec 9): a damaged new set must
// never replace a good old one (refactoring 2.2 RF-153). Not parallel: it
// sets a test hook of the package.
func TestOperationRunKeepsOldChainsWhenTheVerificationFails(t *testing.T) {
	env := newOperationEnv(t, strings.Repeat("retention payload ", 4096))
	env.cfg.VerifyAfterBackup = true
	env.cfg.RetentionKeep = 2
	ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))

	run := func(id naming.BackupID) (string, *interacttest.Script) {
		t.Helper()
		log, out := testutil.NewLog(t, "info")
		op := &operation{cfg: env.cfg, log: log, logPath: env.logPath, backupDir: env.backupDir, date: "2026-05-31", runID: id, keySet: ks, master: master}
		ui := &interacttest.Script{}
		if err := op.run(context.Background(), ui, env.sources, nil); err != nil {
			t.Fatalf("run %s: %v", id, err)
		}
		return out(), ui
	}
	run("RVF001")
	run("RVF002")

	damaged := 0
	testHookBeforeVerify = func(backupDir string, written []naming.BackupEntry) {
		if backupDir != env.backupDir {
			return
		}
		for _, entry := range written {
			parts, err := catalog.CollectParts(backupDir, entry)
			if err != nil || len(parts) == 0 {
				t.Errorf("parts of %s: %v", entry, err)
				return
			}
			data, err := os.ReadFile(parts[0])
			if err != nil {
				t.Error(err)
				return
			}
			data[len(data)/2] ^= 0xFF
			if err := os.WriteFile(parts[0], data, 0o600); err != nil {
				t.Error(err)
				return
			}
			damaged++
		}
	}
	t.Cleanup(func() { testHookBeforeVerify = nil })
	out, ui := run("RVF003")
	if damaged != 1 {
		t.Fatalf("the hook damaged %d sets, want 1", damaged)
	}

	infos, err := catalog.Inventory(env.backupDir)
	if err != nil {
		t.Fatal(err)
	}
	chains := map[naming.BackupID]bool{}
	for _, info := range infos {
		chains[info.Entry.ChainID] = true
	}
	for _, id := range []naming.BackupID{"RVF001", "RVF002", "RVF003"} {
		if !chains[id] {
			t.Errorf("chain %s was deleted; left: %v", id, chains)
		}
	}
	if !strings.Contains(out, "No old backups were deleted, because the verification of the new backup failed.") {
		t.Errorf("the log doesn't say why nothing was deleted:\n%s", out)
	}
	if r := ui.Results; len(r) != 1 || r[0].Warnings < 1 {
		t.Errorf("the result doesn't count the failed verification: %+v", r)
	}
}

// The same three runs without the damage: retention deletes the oldest
// chain, so the test above sees the verification, not a retention that
// deletes nothing anyway.
func TestOperationRunDeletesTheOldestChainWhenTheVerificationPasses(t *testing.T) {
	t.Parallel()
	env := newOperationEnv(t, "retention payload")
	env.cfg.VerifyAfterBackup = true
	env.cfg.RetentionKeep = 2
	ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
	for _, id := range []naming.BackupID{"RVP001", "RVP002", "RVP003"} {
		log, _ := testutil.NewLog(t, "info")
		op := &operation{cfg: env.cfg, log: log, logPath: env.logPath, backupDir: env.backupDir, date: "2026-05-31", runID: id, keySet: ks, master: master}
		if err := op.run(context.Background(), &interacttest.Script{}, env.sources, nil); err != nil {
			t.Fatalf("run %s: %v", id, err)
		}
	}
	infos, err := catalog.Inventory(env.backupDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range infos {
		if info.Entry.ChainID == "RVP001" {
			t.Fatalf("the oldest chain was kept: %v", infos)
		}
	}
	if len(infos) != 2 {
		t.Fatalf("want 2 chains left, got %d", len(infos))
	}
}

// Two backups dated later than the one of the run, as after a clock that was
// ahead: the run must not delete what it has just written (SF-42). They are
// written behind its back, which dates them later. Not parallel: it sets a
// test hook of the package.
func TestOperationRunNeverDeletesItsOwnBackup(t *testing.T) {
	env := newOperationEnv(t, "retention payload")
	env.cfg.RetentionKeep = 2
	ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
	var own naming.BackupEntry
	testHookBeforeVerify = func(backupDir string, written []naming.BackupEntry) {
		if backupDir != env.backupDir || len(written) != 1 {
			return
		}
		own = written[0]
		for _, id := range []naming.BackupID{"LATER1", "LATER2"} {
			later := own
			later.ChainID = id
			testutil.WriteFullSet(t, env.sources[0].Resolved, backupDir, later, ks, master)
		}
	}
	t.Cleanup(func() { testHookBeforeVerify = nil })

	log, _ := testutil.NewLog(t, "info")
	op := &operation{cfg: env.cfg, log: log, logPath: env.logPath, backupDir: env.backupDir, date: "2026-05-31", runID: "THISRN", keySet: ks, master: master}
	if err := op.run(context.Background(), &interacttest.Script{}, env.sources, nil); err != nil {
		t.Fatal(err)
	}
	infos, err := catalog.Inventory(env.backupDir)
	if err != nil {
		t.Fatal(err)
	}
	left := map[naming.BackupID]bool{}
	for _, info := range infos {
		left[info.Entry.ChainID] = true
	}
	if own.ChainID != "THISRN" || len(left) != 2 || !left["THISRN"] || !left["LATER2"] {
		t.Errorf("left %v after the run %s", left, own.ChainID)
	}
}
