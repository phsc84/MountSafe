package backup

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// damageEnv makes backups of one folder with retention_keep 2.
type damageEnv struct {
	*operationEnv
	ks     *container.KeySet
	master []byte
}

func newDamageEnv(t *testing.T) *damageEnv {
	env := &damageEnv{operationEnv: newOperationEnv(t, "retention payload")}
	env.cfg.RetentionKeep = 2
	env.ks, env.master = testutil.NewPasswordKeySet(t, []byte("op-pw"))
	return env
}

// back runs a backup, a full one without plans, and returns its log and its
// number of warnings.
func (env *damageEnv) back(t *testing.T, id naming.BackupID, plans map[string]*plan.Folder) (string, int) {
	t.Helper()
	log, out := testutil.NewLog(t, "info")
	op := &operation{cfg: env.cfg, log: log, logPath: env.logPath, backupDir: env.backupDir, date: "2026-05-31", runID: id, keySet: env.ks, master: env.master}
	ui := &interacttest.Script{}
	if err := op.run(context.Background(), ui, env.sources, plans); err != nil {
		t.Fatalf("run %s: %v", id, err)
	}
	return out(), ui.Results[0].Warnings
}

func (env *damageEnv) set(t *testing.T, id naming.BackupID) catalog.SetInfo {
	t.Helper()
	infos, err := catalog.Inventory(env.backupDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range infos {
		if info.Entry.ChainID == id && !info.Entry.IsDiff() {
			return info
		}
	}
	t.Fatalf("no full backup %s in %v", id, infos)
	return catalog.SetInfo{}
}

// damage changes a byte in the file list of the full backup id. Its
// structure stays whole, so it still counts as complete.
func (env *damageEnv) damage(t *testing.T, id naming.BackupID) {
	t.Helper()
	info := env.set(t, id)
	f, err := os.OpenFile(info.Parts[0], os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	at, b := info.Trailer.ManifestOffset+info.Trailer.ManifestLength/2, []byte{0}
	if _, err := f.ReadAt(b, at); err != nil {
		t.Fatal(err)
	}
	b[0] ^= 0xFF
	if _, err := f.WriteAt(b, at); err != nil {
		t.Fatal(err)
	}
	if !env.set(t, id).Complete() {
		t.Fatal("the damage must not show in the structure")
	}
}

// fulls returns the chains that are left, sorted.
func (env *damageEnv) fulls(t *testing.T) []string {
	t.Helper()
	infos, err := catalog.Inventory(env.backupDir)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, info := range infos {
		ids = append(ids, string(info.Entry.ChainID))
	}
	slices.Sort(ids)
	return ids
}

func (env *damageEnv) want(t *testing.T, log string, ids ...string) {
	t.Helper()
	if got := env.fulls(t); !slices.Equal(got, ids) {
		t.Fatalf("left %v, want %v\n%s", got, ids, log)
	}
}

func damageFacts(log string) int {
	return strings.Count(log, `"kind":"`+logging.FactVerify+`","result":"`+logging.ResultFailed+`"`)
}

// A planned differential whose full backup turns out damaged becomes a full
// backup. The damaged one must not count as one of the two to keep: retention
// deleted the older good backup, which the plan didn't list (SF-105). The
// run after it must not delete it either.
func TestRetentionKeepsAGoodBackupWhenTheBaseIsDamaged(t *testing.T) {
	t.Parallel()
	env := newDamageEnv(t)
	env.back(t, "AGOOD1", nil)
	env.back(t, "BDAMG1", nil)
	env.damage(t, "BDAMG1")

	infos, err := catalog.Inventory(env.backupDir)
	if err != nil {
		t.Fatal(err)
	}
	plans := plan.Folders(env.cfg, infos, env.sources, plan.Keys{Existing: env.ks}, false, time.Now())
	if folder := plans[env.sources[0].BackupName]; !folder.IsDiff() || folder.Base.Entry.ChainID != "BDAMG1" {
		t.Fatalf("the plan must be a differential of the damaged backup, got %+v", folder)
	}
	if removes := plan.RetentionPreview(env.cfg, infos, env.sources, plans, time.Now()); len(removes) != 0 {
		t.Fatalf("the plan removes %v", removes)
	}

	log, warnings := env.back(t, "CNEW01", plans)
	env.want(t, log, "AGOOD1", "BDAMG1", "CNEW01")
	if warnings == 0 || !strings.Contains(log, "can't be used as base") || !strings.Contains(log, "doesn't count as one of the backups to keep") {
		t.Errorf("%d warnings, and the log doesn't say why:\n%s", warnings, log)
	}
	if damageFacts(log) == 0 {
		t.Errorf("the damage isn't recorded for the health check:\n%s", log)
	}

	// Two good ones are newer now: the damaged one goes with the oldest.
	log, warnings = env.back(t, "DNEW02", nil)
	env.want(t, log, "CNEW01", "DNEW02")
	if warnings != 0 {
		t.Errorf("%d warnings:\n%s", warnings, log)
	}
}

// A differential run finds the damage too, when it is about to delete the
// backup before the damaged one; the one it then keeps is checked as well.
func TestRetentionLooksAtEveryBackupItCounts(t *testing.T) {
	t.Parallel()
	env := newDamageEnv(t)
	env.cfg.RetentionKeep = 0
	for _, id := range []naming.BackupID{"AOLD01", "BGOOD1", "CDAMG1", "DDAMG2", "ENEWER"} {
		env.back(t, id, nil)
	}
	env.damage(t, "CDAMG1")
	env.damage(t, "DDAMG2")
	env.cfg.RetentionKeep = 2
	base := env.set(t, "ENEWER")
	plans := map[string]*plan.Folder{env.sources[0].BackupName: {Base: &base, DiffNumber: 1}}
	log, warnings := env.back(t, "RUN001", plans)
	env.want(t, log, "BGOOD1", "CDAMG1", "DDAMG2", "ENEWER", "ENEWER")
	if warnings != 2 || damageFacts(log) != 2 {
		t.Errorf("%d warnings and %d facts, want 2 of each:\n%s", warnings, damageFacts(log), log)
	}
}

// Nothing to delete, nothing to look at: the cleanup reads no file list then.
func TestRetentionReadsNoBackupWhenItDeletesNone(t *testing.T) {
	t.Parallel()
	env := newDamageEnv(t)
	env.cfg.RetentionKeep = 3
	env.back(t, "AGOOD1", nil)
	env.back(t, "BDAMG1", nil)
	env.damage(t, "BDAMG1")
	log, warnings := env.back(t, "CNEW01", nil)
	env.want(t, log, "AGOOD1", "BDAMG1", "CNEW01")
	if warnings != 0 {
		t.Errorf("%d warnings:\n%s", warnings, log)
	}
}

// The run can't read a backup that has other keys, so that one counts: new
// keys would otherwise keep every older backup for good.
func TestRetentionCountsABackupWithOtherKeys(t *testing.T) {
	t.Parallel()
	env := newDamageEnv(t)
	env.back(t, "AOLD01", nil)
	env.back(t, "BOLD02", nil)
	env.ks, env.master = testutil.NewPasswordKeySet(t, []byte("new-pw"))
	log, warnings := env.back(t, "CNEW01", nil)
	env.want(t, log, "BOLD02", "CNEW01")
	if warnings != 0 || damageFacts(log) != 0 {
		t.Errorf("%d warnings:\n%s", warnings, log)
	}
}

// A backup that can't be opened now isn't damaged: nothing is recorded, but
// it doesn't count as kept in this run.
func TestRetentionDoesntCallAMissingBackupDamaged(t *testing.T) {
	t.Parallel()
	env := newDamageEnv(t)
	env.back(t, "AGOOD1", nil)
	base := env.set(t, "AGOOD1")
	if err := os.Remove(base.Parts[0]); err != nil {
		t.Fatal(err)
	}
	log, warnings := env.back(t, "BNEW01", map[string]*plan.Folder{env.sources[0].BackupName: {Base: &base, DiffNumber: 1}})
	if warnings != 1 || damageFacts(log) != 0 {
		t.Errorf("%d warnings, %d facts; want 1 and 0:\n%s", warnings, damageFacts(log), log)
	}
}
