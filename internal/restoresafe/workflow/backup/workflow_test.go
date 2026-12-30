package backup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/inventory"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"

	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// runBackupDirectory writes one full set of a small source and returns the
// log content.
func runBackupDirectory(t *testing.T, level string) (string, string) {
	t.Helper()
	tempRoot := t.TempDir()
	sourceDir := filepath.Join(tempRoot, "source")
	backupDir := filepath.Join(tempRoot, "target")
	createFile(t, filepath.Join(sourceDir, "sample.txt"), "hello")
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(backupDir, fmt.Sprintf("test-%d.log", time.Now().UnixNano()))
	logger, err := logging.NewLogger(logPath, level)
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	ks, master := testutil.NewPasswordKeySet(t, []byte("pw"))
	cfg := &config.Config{SplitSizeMB: 1}
	entry := naming.BackupEntry{DirectoryName: "source", ChainID: "ORD123", Date: "2026-03-18"}
	op := &operation{cfg: cfg, log: logger, backupDir: backupDir, runID: "ORD123", keySet: ks, master: master}
	_, backupErr := op.backupDirectory(context.Background(), nil, sourceDir, entry, nil, false)
	logger.Close()
	if backupErr != nil {
		t.Fatalf("backupDirectory failed: %v", backupErr)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}
	return string(data), backupDir
}

func TestBackupDirectoryWritesCompleteSet(t *testing.T) {
	_, backupDir := runBackupDirectory(t, "info")
	info := inventory.Find(t, backupDir, naming.BackupEntry{DirectoryName: "source", ChainID: "ORD123", Date: "2026-03-18"})
	if !info.Complete() {
		t.Fatalf("expected a complete set, got %v", info.Err)
	}
}

func TestBackupDirectoryLogsTarCreationAtDebugLevel(t *testing.T) {
	logContent, _ := runBackupDirectory(t, "debug")
	if !strings.Contains(logContent, "Starting TAR creation and encryption for:") {
		t.Fatalf("expected TAR creation debug line in log, got: %q", logContent)
	}
}

func TestBackupDirectoryLogsIODiagnosticsAtDebugLevel(t *testing.T) {
	logContent, _ := runBackupDirectory(t, "debug")
	if !strings.Contains(logContent, "I/O diagnostics") {
		t.Fatalf("expected I/O diagnostics lines in log, got: %q", logContent)
	}
	if !strings.Contains(logContent, "Part 001 size:") {
		t.Fatalf("expected per-part size line in log, got: %q", logContent)
	}
}

func TestBackupDirectoryLogsPartNamesAtInfoLevel(t *testing.T) {
	logContent, _ := runBackupDirectory(t, "info")

	partIdx := strings.Index(logContent, "Part 001: [source]_ORD123_2026-03-18_FULL-001.enc")
	createdIdx := strings.Index(logContent, "Created: 1 part file(s)")
	if partIdx < 0 || createdIdx < 0 {
		t.Fatalf("expected part and created lines in log, got: %q", logContent)
	}
	if createdIdx < partIdx {
		t.Fatalf("expected created summary after part lines, got: %q", logContent)
	}
	if !strings.Contains(logContent, "Backed up: 1 file(s), 0 directory(s)") {
		t.Fatalf("expected file summary in log, got: %q", logContent)
	}
	if strings.Contains(logContent, "I/O diagnostics") {
		t.Fatalf("did not expect I/O diagnostics at info level, got: %q", logContent)
	}
}

func TestRunReturnsErrorWhenBackupDirCannotBeCreated(t *testing.T) {
	t.Parallel()
	// Use an existing file as the target path so MkdirAll fails.
	base := t.TempDir()
	filePath := filepath.Join(base, "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("failed to create file: %v", err)
	}
	// Append a subdir to the file path — MkdirAll will fail.
	cfg := &config.Config{BackupDirectory: filepath.Join(filePath, "sub")}
	err := Run(context.Background(), &interacttest.Script{}, cfg, "")
	if err == nil {
		t.Fatal("expected error when target dir cannot be created, got nil")
	}
	if !strings.Contains(err.Error(), "can't be created: ") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunReturnsErrorWhenAllSourcesFail(t *testing.T) {
	t.Parallel()
	backupDir := t.TempDir()
	cfg := &config.Config{
		BackupDirectory:   backupDir,
		SourceDirectories: []string{filepath.Join(backupDir, "nonexistent-source")},
	}
	err := Run(context.Background(), &interacttest.Script{}, cfg, "")
	if err == nil {
		t.Fatal("expected error when all sources fail, got nil")
	}
	if !strings.Contains(err.Error(), "One folder can't be backed up.") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunCancelsBackupWhenUserEntersN(t *testing.T) {
	t.Parallel()
	sourceDir := t.TempDir()
	backupDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(sourceDir, "f.txt"), []byte("data"), 0o600); err != nil {
		t.Fatalf("failed to create source file: %v", err)
	}

	cfg := &config.Config{
		BackupDirectory:   backupDir,
		SourceDirectories: []string{sourceDir},
	}
	ui := &interacttest.Script{Starts: []interact.BackupStart{interact.BackupCancel}}
	runErr := Run(context.Background(), ui, cfg, "")
	if runErr != nil {
		t.Fatalf("expected nil error on cancel, got: %v", runErr)
	}
	if log, err := os.ReadFile(ui.LogPath); err != nil || !strings.Contains(string(log), "Backup cancelled by user before start") {
		t.Fatalf("expected the cancellation in the log, got: %q (%v)", log, err)
	}
	if len(ui.BackupPlans) != 1 || !ui.BackupPlans[0].Keys.New {
		t.Fatalf("expected a plan with new keys, got: %+v", ui.BackupPlans)
	}
}

func TestRemoveLeftoverTempPartsDeletesOnlyTempParts(t *testing.T) {
	dir := t.TempDir()
	temp := filepath.Join(dir, "[Docs]_ABC123_2026-03-18_FULL-001.enc.tmp")
	keep := filepath.Join(dir, "[Docs]_ABC123_2026-03-18_FULL-001.enc")
	other := filepath.Join(dir, "notes.tmp")
	for _, p := range []string{temp, keep, other} {
		createFile(t, p, "x")
	}
	removeLeftoverTempParts(dir, nil)
	assertNotExists(t, temp)
	assertExists(t, keep)
	assertExists(t, other)
}

func TestNewRunIDAvoidsUsedIDs(t *testing.T) {
	t.Parallel()
	used := make([]catalog.SetInfo, 0)
	for i := 0; i < 5; i++ {
		id, _ := naming.NewBackupID()
		used = append(used, catalog.SetInfo{Entry: naming.BackupEntry{ChainID: id}})
	}
	id, err := newRunID(used)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range used {
		if u.Entry.ChainID == id {
			t.Fatalf("newRunID returned used ID %s", id)
		}
	}
}

func TestRemoveLeftoverTempPartsWarnsWhenItCannotLook(t *testing.T) {
	t.Parallel()
	log, out := testutil.NewLog(t, "info")
	removeLeftoverTempParts(filepath.Join(t.TempDir(), "missing"), log)
	if !strings.Contains(out(), "can't be looked for") {
		t.Fatalf("expected a warning for an unreadable directory, got %q", out())
	}
}

type operationEnv struct {
	srcDir    string
	backupDir string
	logPath   string
	logger    *logging.Logger
	cfg       *config.Config
	sources   []plan.Source
	// ui is the UI of the last run.
	ui *interacttest.Script
	// ks and master are the keys of the last run.
	ks     *container.KeySet
	master []byte
}

func newOperationEnv(t *testing.T, payload string) *operationEnv {
	t.Helper()
	tempRoot := t.TempDir()
	env := &operationEnv{
		srcDir:    filepath.Join(tempRoot, "source"),
		backupDir: filepath.Join(tempRoot, "target"),
	}
	createFile(t, filepath.Join(env.srcDir, "sample.txt"), payload)
	if err := os.MkdirAll(env.backupDir, 0o750); err != nil {
		t.Fatal(err)
	}
	env.sources = plan.ResolveSources([]string{env.srcDir}, "", "")
	env.logPath = filepath.Join(env.backupDir, "operation.log")
	logger, err := logging.NewLogger(env.logPath, "info")
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	env.logger = logger
	env.cfg = &config.Config{SplitSizeMB: 1, Argon2: testutil.FastArgon2Config}
	return env
}

func (env *operationEnv) run(t *testing.T, id naming.BackupID) string {
	t.Helper()
	ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
	op := &operation{cfg: env.cfg, log: env.logger, logPath: env.logPath, backupDir: env.backupDir, date: "2026-05-31", runID: id, keySet: ks, master: master}
	env.ks, env.master = ks, master
	env.ui = &interacttest.Script{}
	err := op.run(context.Background(), env.ui, env.sources, nil)
	env.logger.Close()
	if err != nil {
		t.Fatalf("backup run failed: %v", err)
	}
	log, err := os.ReadFile(env.logPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(log)
}

// A folder that was renamed after the plan (RF-132): the message names it
// once, in words a user knows, and says what to do.
func TestOperationRunWordsAFolderThatIsGone(t *testing.T) {
	env := newOperationEnv(t, "payload")
	if err := os.Rename(env.srcDir, env.srcDir+"-renamed"); err != nil {
		t.Fatal(err)
	}
	ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
	op := &operation{cfg: env.cfg, log: env.logger, logPath: env.logPath, backupDir: env.backupDir, date: "2026-05-31", runID: "GONE01", keySet: ks, master: master}
	err := op.run(context.Background(), &interacttest.Script{}, env.sources, nil)
	env.logger.Close()
	text, remedy := problem.Split(err)
	if want := "source wasn't backed up: the folder " + env.srcDir + " doesn't exist any more."; text != want {
		t.Errorf("message %q\nwant    %q", text, want)
	}
	if !strings.Contains(remedy, "change source_directories in config.yaml") || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("remedy %q of %v", remedy, err)
	}
	testutil.CheckMessage(t, err)
	if lines := testutil.LogErrors(t, env.logPath); len(lines) != 1 || !strings.HasPrefix(lines[0], strings.TrimSuffix(text, ".")) || !strings.Contains(lines[0], "Windows error 2") || !strings.Contains(lines[0], "Remedy: If you moved") {
		t.Errorf("the log has the same words, the error number and the remedy, got %q", lines)
	}
}

// TestOperationRunWritesCompleteSet exercises the operation half of the
// backup workflow directly: with the key set passed in, no password prompt or
// stdin mocking is required.
func TestOperationRunWritesCompleteSet(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	output := env.run(t, "OPS001")
	if !strings.Contains(output, "Backup completed\n") {
		t.Fatalf("expected completion message in output, got: %q", output)
	}
	info := inventory.Find(t, env.backupDir, naming.BackupEntry{DirectoryName: "source", ChainID: "OPS001", Date: "2026-05-31"})
	if !info.Complete() {
		t.Fatalf("expected complete set, got %v", info.Err)
	}
}

// TestOperationRunVerifiesAfterBackup runs a backup with
// verify_after_backup enabled and confirms the freshly written set is
// re-read, decrypted, and checked in the same run.
func TestOperationRunVerifiesAfterBackup(t *testing.T) {
	env := newOperationEnv(t, "verify payload")
	env.cfg.VerifyAfterBackup = true
	output := env.run(t, "OPS002")
	if !strings.Contains(output, "The new backup is verified") {
		t.Fatalf("expected verification success message in output, got: %q", output)
	}
	if !strings.Contains(output, "Backup completed\n") {
		t.Fatalf("expected completion message in output, got: %q", output)
	}
}

func TestOperationRunShowsTheResultWithItsLog(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	env.run(t, "OPS004")

	if r := env.ui.Results; len(r) != 1 || r[0].LogPath != env.logPath || r[0].Warnings != 0 {
		t.Fatalf("expected one result with the log file, got: %+v", r)
	}
	info := inventory.Find(t, env.backupDir, naming.BackupEntry{DirectoryName: "source", ChainID: "OPS004", Date: "2026-05-31"})
	if !info.Complete() {
		t.Fatalf("set not complete in backup directory: %v", info.Err)
	}
	if temps, _ := catalog.ListTempParts(env.backupDir); len(temps) != 0 {
		t.Fatalf("temporary parts left behind: %v", temps)
	}
}

// TestOperationRunLogsTheLinksItLeavesOut: a junction inside the source is
// not backed up; the log names it and the set's fact counts it, which the
// result card reads (core spec 6.4.1, RF-118).
func TestOperationRunLogsTheLinksItLeavesOut(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	link := filepath.Join(env.srcDir, "linked")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, t.TempDir()).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	output := env.run(t, "OPS006")
	if !strings.Contains(output, "Not backed up (link): linked") || !strings.Contains(output, "1 link(s) aren't backed up") {
		t.Fatalf("the log doesn't name the link: %q", output)
	}
	facts, err := logging.ReadFacts(env.logPath)
	if err != nil {
		t.Fatal(err)
	}
	if f := facts.Sets[naming.BackupEntry{DirectoryName: "source", ChainID: "OPS006", Date: "2026-05-31"}.String()]; f.LeftOut != 1 || f.Result != logging.ResultOK {
		t.Fatalf("set fact %+v, want 1 left out and no warning", f)
	}
}

// TestOperationRunWarnsOfASocketFile: a socket file holds no data and can't
// be opened. With the default on_unreadable_file, the backup goes on with a
// warning, and retention isn't held back (core spec 6.4.1, SF-99).
func TestOperationRunWarnsOfASocketFile(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	// The path of a socket may have 108 characters at most: made in a short
	// folder, moved into the source.
	dir, err := os.MkdirTemp("", "rs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "agent.sock"), Net: "unix"})
	if err != nil {
		t.Skipf("no socket files here: %v", err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
	if err := os.Rename(filepath.Join(dir, "agent.sock"), filepath.Join(env.srcDir, "agent.sock")); err != nil {
		t.Fatal(err)
	}
	output := env.run(t, "OPS008")
	if !strings.Contains(output, "Not backed up (not a file or folder): agent.sock") || !strings.Contains(output, "1 socket(s), pipe(s) or device(s) aren't backed up") || !strings.Contains(output, "Backup completed\n") {
		t.Fatalf("the log: %q", output)
	}
	facts, err := logging.ReadFacts(env.logPath)
	if err != nil {
		t.Fatal(err)
	}
	if f := facts.Sets[naming.BackupEntry{DirectoryName: "source", ChainID: "OPS008", Date: "2026-05-31"}.String()]; f.Other != 1 || f.LeftOut != 0 || f.Unread() != 0 || f.Result != logging.ResultWarnings {
		t.Fatalf("set fact %+v, want 1 other entry and a warning", f)
	}
	if r := env.ui.Results; len(r) != 1 || r[0].Warnings != 1 {
		t.Fatalf("results %+v, want one warning", r)
	}
}

// TestOperationRunLeavesOutNamesWindowsCantRestore: a file named aux is
// not backed up; the log names it, the set's fact counts it as a warning,
// and, unlike an unreadable file, it doesn't hold back retention (core spec
// 5.2.1, RF-121).
func TestOperationRunLeavesOutNamesWindowsCantRestore(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	if err := os.WriteFile(`\\?\`+filepath.Join(env.srcDir, "aux"), []byte("int main;"), 0o600); err != nil {
		t.Fatal(err)
	}
	output := env.run(t, "OPS007")
	if !strings.Contains(output, "Not backed up (name Windows can't restore): aux") || !strings.Contains(output, "1 file(s) or folder(s) aren't backed up because Windows can't restore their names") {
		t.Fatalf("the log doesn't name the file: %q", output)
	}
	if !strings.Contains(output, "Backup completed\n") {
		t.Fatalf("a name Windows can't restore must not hold back retention: %q", output)
	}
	facts, err := logging.ReadFacts(env.logPath)
	if err != nil {
		t.Fatal(err)
	}
	if f := facts.Sets[naming.BackupEntry{DirectoryName: "source", ChainID: "OPS007", Date: "2026-05-31"}.String()]; f.BadNames != 1 || f.Result != logging.ResultWarnings {
		t.Fatalf("set fact %+v, want 1 bad name and a warning", f)
	}
	if r := env.ui.Results; len(r) != 1 || r[0].Warnings != 1 {
		t.Fatalf("results %+v, want one warning", r)
	}
}

// TestOperationRunReportsALogLeftInTemp makes the log's append to the
// backup directory fail (its path is a directory): the backup still
// succeeds, its result counts the problem as a warning, and the UI learns
// where the run's lines are, before the result (RF-109).
func TestOperationRunReportsALogLeftInTemp(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	if err := os.Mkdir(env.logPath, 0o750); err != nil {
		t.Fatal(err)
	}
	ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
	op := &operation{cfg: env.cfg, log: env.logger, logPath: env.logPath, backupDir: env.backupDir, date: "2026-05-31", runID: "OPS005", keySet: ks, master: master}
	ui := &interacttest.Script{}
	if err := op.run(context.Background(), ui, env.sources, nil); err != nil {
		t.Fatalf("backup run failed: %v", err)
	}
	if len(ui.LogFailures) != 1 {
		t.Fatalf("log failures = %+v, want one", ui.LogFailures)
	}
	f := ui.LogFailures[0]
	t.Cleanup(func() { os.Remove(f.Kept) })
	if f.Kind != interact.LogKept || f.Kept == "" {
		t.Fatalf("failure = %+v, want the copy in TEMP", f)
	}
	data, err := os.ReadFile(f.Kept)
	if err != nil || !strings.Contains(string(data), "Backup completed\n") {
		t.Fatalf("the copy in TEMP lacks the run's lines: %v", err)
	}
	if len(ui.Results) != 1 || ui.Results[0].Warnings != 1 {
		t.Fatalf("the result doesn't count the problem as a warning: %+v", ui.Results)
	}
}

// TestVerifyBackupAfterWriteReportsCorruptPart confirms a corrupted part is
// reported as a verification failure and the backup files are left in place.
func TestVerifyBackupAfterWriteReportsCorruptPart(t *testing.T) {
	fx := testutil.NewBackupFixture(t, []byte("op-pw"))
	parts, err := catalog.CollectParts(fx.BackupDir, fx.Entry)
	if err != nil || len(parts) < 2 {
		t.Fatalf("expected several parts, got %d (err: %v)", len(parts), err)
	}
	data, err := os.ReadFile(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	data[100] ^= 0xFF
	if err := os.WriteFile(parts[1], data, 0o600); err != nil {
		t.Fatal(err)
	}

	failures, _ := verifyBackupAfterWrite(context.Background(), nil, fx.BackupDir, []naming.BackupEntry{fx.Entry}, fx.Master, nil)
	if failures != 1 {
		t.Fatalf("expected 1 verification failure, got %d", failures)
	}
	remaining, _ := catalog.CollectParts(fx.BackupDir, fx.Entry)
	if len(remaining) != len(parts) {
		t.Fatalf("expected backup files to be kept (%d), got %d", len(parts), len(remaining))
	}
}

// recordProgress records the progress reports a Script drops.
type recordProgress struct {
	*interacttest.Script
	reports *[]interact.Progress
}

func (r recordProgress) Progress(p interact.Progress) { *r.reports = append(*r.reports, p) }

// A differential whose full backup is gone when the backup reaches it (the
// owner deleted its files after the plan was shown) becomes a full backup,
// and the progress says which set is written, so the window shows FULL, not
// the plan's DIFF.
func TestOperationRunReportsAFullBackupWhenTheBaseIsGone(t *testing.T) {
	env := newOperationEnv(t, "operation payload")
	env.run(t, "OPS010")
	infos, err := catalog.Inventory(env.backupDir)
	if err != nil || len(infos) != 1 {
		t.Fatalf("inventory: %v, %d sets", err, len(infos))
	}
	base := infos[0]
	for _, p := range base.Parts {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}

	log, out := testutil.NewLog(t, "info")
	ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
	op := &operation{cfg: env.cfg, log: log, logPath: env.logPath, backupDir: env.backupDir, date: "2026-06-01", runID: "OPS011", keySet: ks, master: master}
	plans := map[string]*plan.Folder{env.sources[0].BackupName: {Base: &base, DiffNumber: 1, Reason: "the full backup is recent"}}
	var reports []interact.Progress
	if err := op.run(context.Background(), recordProgress{Script: &interacttest.Script{}, reports: &reports}, env.sources, plans); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out(), "can't be used as base") {
		t.Fatalf("the log must say why: %q", out())
	}
	var written []naming.BackupEntry
	for _, p := range reports {
		if p.Phase == interact.PhaseBackingUp {
			written = append(written, p.Set)
		}
	}
	if len(written) == 0 || written[len(written)-1].IsDiff() || written[len(written)-1].ChainID != "OPS011" {
		t.Fatalf("the progress must name the full backup written, got %+v", written)
	}
}

// The progress of a differential counts the files it stores, not those
// unchanged since the full backup: its total is the plan's estimate, and
// a moved file, which the estimate misses, adds to it (GUI spec BR-3).
// When the full backup can't be used, the total is that of all files.
func TestOperationRunCountsWhatADifferentialReads(t *testing.T) {
	for _, tc := range []struct {
		name     string
		baseGone bool
		likely   int64
		want     int64
	}{
		{"as estimated", false, 7, 7},
		{"more than estimated", false, 2, 7},
		{"less than estimated", false, 12, 7},
		{"full backup gone", true, 7, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newOperationEnv(t, "operation payload")
			env.run(t, "OPS030")
			infos, err := catalog.Inventory(env.backupDir)
			if err != nil || len(infos) != 1 {
				t.Fatalf("inventory: %v, %d sets", err, len(infos))
			}
			base := infos[0]
			if tc.baseGone {
				for _, p := range base.Parts {
					if err := os.Remove(p); err != nil {
						t.Fatal(err)
					}
				}
			}
			createFile(t, filepath.Join(env.srcDir, "new.txt"), "changed")

			log, _ := testutil.NewLog(t, "info")
			ks, master := testutil.NewPasswordKeySet(t, []byte("op-pw"))
			if !tc.baseGone {
				ks, master = env.ks, env.master
			}
			name := env.sources[0].BackupName
			op := &operation{cfg: env.cfg, log: log, logPath: env.logPath, backupDir: env.backupDir, date: "2026-06-01", runID: "OPS031", keySet: ks, master: master,
				sizes: map[string]folderSize{name: {full: 24, likely: tc.likely}}}
			plans := map[string]*plan.Folder{name: {Base: &base, DiffNumber: 1}}
			var reports []interact.Progress
			if err := op.run(context.Background(), recordProgress{Script: &interacttest.Script{}, reports: &reports}, env.sources, plans); err != nil {
				t.Fatal(err)
			}
			var last interact.Progress
			for _, p := range reports {
				if p.Phase == interact.PhaseBackingUp {
					last = p
				}
			}
			if last.Set.IsDiff() == tc.baseGone || last.Estimated == tc.baseGone || last.StepEstimated == tc.baseGone {
				t.Fatalf("type of the set: %+v", last)
			}
			if last.Done != tc.want || last.StepDone != tc.want || last.StepTotal != tc.want || last.StepFraction() != 1 {
				t.Fatalf("the last report must end at the %d bytes read: %+v", tc.want, last)
			}
		})
	}
}

// Core spec 9, condition 2: a set that can't be read back after it was
// written is not a finished backup, also without verify_after_backup.
func TestOperationRunReportsASetThatCantBeReadBack(t *testing.T) {
	env := newOperationEnv(t, "payload")
	prev := testHookBeforeVerify
	t.Cleanup(func() { testHookBeforeVerify = prev })
	testHookBeforeVerify = func(dir string, _ []naming.BackupEntry) {
		parts := encFiles(t, dir)
		fi, err := os.Stat(parts[len(parts)-1])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(parts[len(parts)-1], fi.Size()-10); err != nil {
			t.Fatal(err)
		}
	}
	log := env.run(t, "ABC123")
	if env.ui.Results[0].Warnings == 0 || !strings.Contains(log, "can't be read back") {
		t.Fatalf("the run reported success:\n%s", log)
	}
}
