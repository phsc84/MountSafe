package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/recovery"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/filelock"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// A run with on_unreadable_file: skip says for every file what became of it:
// a new file that can't be read is missing, one the full backup has keeps
// that version, and the older backups of the folder stay.
func TestOperationRunSaysWhatItCouldNotRead(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	env.run(t, "OPS040")
	infos, err := catalog.Inventory(env.backupDir)
	if err != nil || len(infos) != 1 {
		t.Fatalf("inventory: %v, %d sets", err, len(infos))
	}
	createFile(t, filepath.Join(env.srcDir, "new.txt"), "new")
	createFile(t, filepath.Join(env.srcDir, "sample.txt"), "changed since the full backup")
	createFile(t, filepath.Join(env.srcDir, "cache.tmp"), "excluded")
	filelock.Hold(t, filepath.Join(env.srcDir, "new.txt"))
	filelock.Hold(t, filepath.Join(env.srcDir, "sample.txt"))
	exclude, err := config.NewExcludeMatcher([]string{"*.tmp"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := *env.cfg
	cfg.OnUnreadableFile, cfg.ExcludeMatcher, cfg.RetentionKeep = "skip", exclude, 1

	log, out := testutil.NewLog(t, "info")
	op := &operation{cfg: &cfg, log: log, logPath: env.logPath, backupDir: env.backupDir, date: "2026-06-01", runID: "OPS041", keySet: env.ks, master: env.master}
	name := env.sources[0].BackupName
	sources := []plan.Source{env.sources[0], {Resolved: `X:\gone`, BackupName: "gone", Skip: true, Warning: "it doesn't exist"}}
	ui := &interacttest.Script{}
	if err := op.run(context.Background(), ui, sources, map[string]*plan.Folder{name: {Base: &infos[0], DiffNumber: 1}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Skipped (couldn't be read): new.txt",
		"Older version kept (couldn't be read): sample.txt",
		"[source] 1 file(s)/directory(s) couldn't be read and aren't in this backup.",
		"[source] 1 file(s) couldn't be read; this backup contains their older version from the full backup.",
		"Excluded by pattern: 1 file(s)/directory(s)",
		`Source directory warning: X:\gone`,
		"Backup completed with warnings",
	} {
		if !strings.Contains(out(), want) {
			t.Errorf("the log lacks %q", want)
		}
	}
	if len(ui.Results) != 1 || ui.Results[0].Warnings != 2 {
		t.Errorf("one warning for the source, one for the unread files: %+v", ui.Results)
	}
	if t.Failed() {
		t.Log(out())
	}
}

// A set that is gone when the run verifies it is a failed verification, and
// so is one that can't be read to its end; a cancelled verification is
// neither.
func TestVerifyBackupAfterWriteFailures(t *testing.T) {
	fx := testutil.NewBackupFixture(t, []byte("op-pw"))
	gone := naming.BackupEntry{DirectoryName: "gone", ChainID: "ABC123", Date: "2026-05-31"}
	log, out := testutil.NewLog(t, "info")
	var reports []interact.Progress
	rep := recordProgress{Script: &interacttest.Script{}, reports: &reports}
	failed, err := verifyBackupAfterWrite(context.Background(), rep, fx.BackupDir, []naming.BackupEntry{gone, fx.Entry}, fx.Master, log)
	if err != nil || failed != 1 {
		t.Fatalf("%d failed, %v", failed, err)
	}
	if !strings.Contains(out(), "The verification of the new backup of [gone] failed") || strings.Contains(out(), "The new backup is verified") {
		t.Errorf("log: %q", out())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if failed, err := verifyBackupAfterWrite(ctx, nil, fx.BackupDir, []naming.BackupEntry{fx.Entry}, fx.Master, log); !errors.Is(err, context.Canceled) || failed != 0 {
		t.Errorf("cancelled: %d failed, %v", failed, err)
	}
}

// A run cancelled before its cleanup leaves the older backups alone, whether
// it verifies or not.
func TestOperationRunCancelledBeforeTheCleanup(t *testing.T) {
	for _, verify := range []bool{false, true} {
		env := newOperationEnv(t, "operation payload")
		env.cfg.VerifyAfterBackup, env.cfg.RetentionKeep = verify, 1
		ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
		old := naming.BackupEntry{DirectoryName: "source", ChainID: "OLD001", Date: "2026-05-01"}
		testutil.WriteFullSet(t, env.srcDir, env.backupDir, old, ks, master)
		ctx, cancel := context.WithCancel(context.Background())
		prev := testHookBeforeVerify
		testHookBeforeVerify = func(string, []naming.BackupEntry) { cancel() }
		op := &operation{cfg: env.cfg, log: env.logger, logPath: env.logPath, backupDir: env.backupDir, date: "2026-05-31", runID: "OPS050", keySet: ks, master: master}
		ui := &interacttest.Script{}
		err := op.run(ctx, ui, env.sources, nil)
		testHookBeforeVerify = prev
		env.logger.Close()
		if !errors.Is(err, context.Canceled) || len(ui.Results) != 0 {
			t.Errorf("verify %v: got %v, results %+v", verify, err, ui.Results)
		}
		if parts, err := catalog.CollectParts(env.backupDir, old); err != nil || len(parts) == 0 {
			t.Errorf("verify %v: the older backup is gone (%v)", verify, err)
		}
	}
}

// An old backup another program holds open isn't deleted; the run says so
// and ends with a warning, not as failed.
func TestOperationRunWarnsWhenOldBackupsStay(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	env.cfg.RetentionKeep = 1
	ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
	old := naming.BackupEntry{DirectoryName: "source", ChainID: "OLD001", Date: "2026-05-01"}
	testutil.WriteFullSet(t, env.srcDir, env.backupDir, old, ks, master)
	parts, err := catalog.CollectParts(env.backupDir, old)
	if err != nil {
		t.Fatal(err)
	}
	holdAgainstDelete(t, parts[0])
	output := env.run(t, "OPS060")
	if !strings.Contains(output, "Old backups weren't cleaned up") || !strings.Contains(output, "Backup completed\n") {
		t.Errorf("log: %q", output)
	}
	if len(env.ui.Results) != 1 || env.ui.Results[0].Warnings != 1 {
		t.Errorf("results: %+v", env.ui.Results)
	}
}

// Logs that can't be deleted are a line in the log, no failure.
func TestCleanupGoesOnWhenALogCannotBeDeleted(t *testing.T) {
	env := newRetentionEnv(t)
	env.writeFull(t, "Docs", "ONE001", "2026-03-14")
	orphan := naming.LogFileName(env.dir, "2026-01-01", "OLD001")
	createFile(t, orphan, "a log")
	if err := os.Mkdir(naming.LogFileName(env.dir, "2026-01-02", "OLD002"), 0o750); err != nil {
		t.Fatal(err)
	}
	release := holdAgainstDelete(t, orphan)
	log, out := testutil.NewLog(t, "info")
	if err := applyRetentionPolicy(env.dir, knownSets{}, 1, 0, docsSources(), nil, log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out(), "Old logs can't be deleted") {
		t.Errorf("log: %q", out())
	}
	release()
	deleted, err := deleteOrphanLogFiles(env.dir)
	if err != nil || len(deleted) != 1 || deleted[0] != filepath.Base(orphan) {
		t.Errorf("deleted %q, %v; a folder with a log's name stays", deleted, err)
	}
	if err := applyRetentionPolicy(filepath.Join(env.dir, "gone"), knownSets{}, 1, 0, docsSources(), nil, log); err == nil {
		t.Error("a missing backup directory must be an error")
	}
}

// Whatever fails while keys are created, no keys come back.
func TestEnrollKeySetReturnsNothingWhenAStepFails(t *testing.T) {
	good := [2]string{"plum kite vexes jolt", "plum kite vexes jolt"}
	broken := errors.New("broken")
	for _, tc := range []struct {
		name  string
		mode  config.AuthMode
		pws   [][2]string
		setup func(*enrollStub)
		want  string
	}{
		{"the password question is cancelled", config.AuthModePassword, nil, nil, "no scripted answer"},
		{"the YubiKey refuses", config.AuthModeYubiKey, nil, func(*enrollStub) {
			combineWithPasswordFn = func([]byte, bool) ([]byte, yubikey.ChallengeData, error) {
				return nil, yubikey.ChallengeData{}, broken
			}
		}, "broken"},
		{"the YubiKey's data is invalid", config.AuthModeYubiKey, nil, func(*enrollStub) {
			combineWithPasswordFn = func([]byte, bool) ([]byte, yubikey.ChallengeData, error) {
				return make([]byte, 32), yubikey.ChallengeData{}, nil
			}
		}, "can't be registered"},
		{"no random numbers for the code", config.AuthModePassword, [][2]string{good}, func(*enrollStub) {
			generateRecoveryCodeFn = func() (recovery.Code, error) { return recovery.Code{}, broken }
		}, "broken"},
	} {
		s := &enrollStub{passwords: tc.pws}
		stubEnrollment(t, s)
		if tc.setup != nil {
			tc.setup(s)
		}
		cfg := &config.Config{AuthenticationMode: tc.mode, RecoveryCode: true, PasswordMinLength: 12, Argon2: testutil.FastArgon2Config}
		ks, master, _, err := enroll(t, s, cfg)
		if err == nil || !strings.Contains(err.Error(), tc.want) || ks != nil || master != nil {
			t.Errorf("%s: keys %v, %v", tc.name, ks != nil, err)
		}
	}
}

// refusesCode is a user who cancels when the recovery code is shown.
type refusesCode struct{ *interacttest.Script }

func (refusesCode) ShowRecoveryCode([]byte) error { return context.Canceled }

func TestEnrollKeySetStopsWhenTheCodeIsNotConfirmed(t *testing.T) {
	s := &enrollStub{passwords: [][2]string{{"plum kite vexes jolt", "plum kite vexes jolt"}}}
	stubEnrollment(t, s)
	var shown []byte
	prev := displayRecoveryCodeFn
	t.Cleanup(func() { displayRecoveryCodeFn = prev })
	displayRecoveryCodeFn = func(c recovery.Code) []byte { shown = c.Display(); return shown }
	cfg := &config.Config{AuthenticationMode: config.AuthModePassword, RecoveryCode: true, PasswordMinLength: 12, Argon2: testutil.FastArgon2Config}
	ks, master, err := enrollKeySet(refusesCode{s.ui}, cfg, nil)
	if !errors.Is(err, context.Canceled) || ks != nil || master != nil {
		t.Fatalf("got %v", err)
	}
	if strings.Trim(string(shown), "\x00") != "" {
		t.Error("the code that was shown stays in memory")
	}
}

// A slot that doesn't unlock the new keys stops the enrollment.
func TestProveSlotRefusesAWrongSecret(t *testing.T) {
	t.Parallel()
	ks, master := testutil.NewPasswordKeySet(t, []byte("right"))
	if err := proveSlot(ks, master, 0, newSlot{slotType: container.SlotPassword, secret: []byte("right")}); err != nil {
		t.Error(err)
	}
	if err := proveSlot(ks, master, 0, newSlot{slotType: container.SlotPassword, secret: []byte("wrong")}); err == nil || !strings.Contains(err.Error(), "slot 0 doesn't unlock") {
		t.Errorf("a wrong secret: %v", err)
	}
	other := append([]byte(nil), master...)
	other[0] ^= 1
	if err := proveSlot(ks, other, 0, newSlot{slotType: container.SlotPassword, secret: []byte("right")}); err == nil {
		t.Error("a slot of another master key was accepted")
	}
}

func TestProveKeySetNeedsTheSetItCameFrom(t *testing.T) {
	t.Parallel()
	env := newRetentionEnv(t)
	source := env.writeFull(t, "Docs", "AAA001", "2026-09-01")
	if err := proveKeySet(env.dir, source, env.ks, env.master); err != nil {
		t.Fatal(err)
	}
	if err := proveKeySet(env.dir, source, env.ks, env.master[:8]); err == nil {
		t.Error("a master key of the wrong length was accepted")
	}
	wrong := append([]byte(nil), env.master...)
	wrong[0] ^= 1
	if err := proveKeySet(env.dir, source, env.ks, wrong); err == nil {
		t.Error("another master key was accepted")
	}
	for _, p := range env.parts(t, source) {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	err := proveKeySet(env.dir, source, env.ks, env.master)
	if _, remedy := problem.Split(err); err == nil || !strings.Contains(err.Error(), "can't be checked") || !strings.Contains(remedy, "New keys + full backup") {
		t.Errorf("a set that is gone: %v", err)
	}
}

func TestLoadBaseNeedsAReadableFullBackup(t *testing.T) {
	t.Parallel()
	fx := testutil.NewBackupFixture(t, []byte("pw"))
	infos, err := catalog.Inventory(fx.BackupDir)
	if err != nil || len(infos) != 1 {
		t.Fatalf("inventory: %v, %d sets", err, len(infos))
	}
	if _, err := loadBase(fx.BackupDir, &infos[0], fx.KeySet, fx.Master[:8]); err == nil {
		t.Error("a master key of the wrong length was accepted")
	}
	wrong := append([]byte(nil), fx.Master...)
	wrong[0] ^= 1
	if _, err := loadBase(fx.BackupDir, &infos[0], fx.KeySet, wrong); err == nil {
		t.Error("another master key was accepted")
	}
	if _, err := loadBase(t.TempDir(), &infos[0], fx.KeySet, fx.Master); err == nil {
		t.Error("a base that isn't there was accepted")
	}
}

// runScript runs a backup of env with cfg and returns the script and the log.
func runScript(t *testing.T, env *previewEnv, cfg *config.Config, ui *interacttest.Script) (string, error) {
	t.Helper()
	cfg.BackupDirectory = env.dir
	err := Run(context.Background(), ui, cfg, "")
	log, readErr := os.ReadFile(ui.LogPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(log), err
}

func TestRunLogsAdjustedSettings(t *testing.T) {
	env := newPreviewEnv(t, 0, 0)
	cfg := *env.cfg
	cfg.Adjusted = []config.Adjustment{{Key: "retention_keep", Value: -3, Used: 1}}
	log, err := runScript(t, env, &cfg, &interacttest.Script{Starts: []interact.BackupStart{interact.BackupCancel}})
	if err != nil || !strings.Contains(log, "Setting adjusted: retention_keep -3 in config.yaml is used as 1.") {
		t.Errorf("%v, log %q", err, log)
	}
	if _, err := runScript(t, env, &cfg, &interacttest.Script{}); err == nil {
		t.Error("a question that fails must end the run")
	}
}

// A set dated in the future is named in the plan.
func TestPlanNamesASetOfTheFuture(t *testing.T) {
	env := newPreviewEnv(t, 0, 0)
	env.writeLargeFull(t, "AAA001", "2026-09-01")
	infos, err := catalog.Inventory(env.dir)
	if err != nil || len(infos) != 1 {
		t.Fatalf("inventory: %v, %d sets", err, len(infos))
	}
	infos[0].Header.CreatedUTC = time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	ui := &interacttest.Script{Starts: []interact.BackupStart{interact.BackupCancel}}
	sources := plan.ResolveSources(env.cfg.SourceDirectories, "", "")
	if _, _, _, start, err := choosePlan(ui, env.cfg, env.dir, sources, infos, ""); err != nil || start {
		t.Fatalf("start %v, %v", start, err)
	}
	if !slices.ContainsFunc(ui.BackupPlans[0].Issues, func(i interact.Issue) bool { return i.Code == interact.CodeSetFutureDate }) {
		t.Errorf("the plan has %+v", ui.BackupPlans[0].Issues)
	}
}

func TestLeftoverPartThatIsInUseStays(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	temp := filepath.Join(dir, "[Docs]_ABC123_2026-03-18_FULL-001.enc.tmp")
	createFile(t, temp, "x")
	holdAgainstDelete(t, temp)
	log, out := testutil.NewLog(t, "info")
	removeLeftoverTempParts(dir, log)
	if !strings.Contains(out(), "of an interrupted backup can't be deleted") {
		t.Errorf("log: %q", out())
	}
	assertExists(t, temp)
}

// The preflight shows the settings a user chose, and that the free space
// isn't known.
func TestProposalReportShowsWhatWasConfigured(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	cfg := &config.Config{SplitSizeMB: 64, AuthenticationMode: config.AuthModePassword, LogLevel: "info", OnUnreadableFile: "skip", Exclude: []string{"*.tmp", "Cache"}, VerifyAfterBackup: true}
	p := firstBackup(cfg, t.TempDir(), []plan.Source{{Resolved: src, BackupName: filepath.Base(src)}})
	p.free.Err = errors.New("no answer")
	var sb strings.Builder
	interacttest.WriteReport(&sb, p.report(func() error { return nil }))
	for _, want := range []string{"unknown (no answer)", "*.tmp, Cache", "skip and warn (skip)", "enabled"} {
		if !strings.Contains(sb.String(), want) {
			t.Errorf("the report lacks %q:\n%s", want, sb.String())
		}
	}
}
