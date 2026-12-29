package backup

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/archive"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact/interacttest"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

func TestRunnableSourceCountCountsOnlyRunnablePlans(t *testing.T) {
	t.Parallel()
	plans := []plan.Source{
		{Resolved: "A"},
		{Resolved: "B", Skip: true},
		{Resolved: "C", Err: errors.New("inaccessible")},
		{Resolved: "D"},
	}

	got := runnableSourceCount(plans)
	if got != 2 {
		t.Fatalf("expected runnable count 2, got %d", got)
	}
}

func TestValidateSourceDirectoriesIncludesFailureCount(t *testing.T) {
	t.Parallel()
	err := validateSourceDirectories([]plan.Source{{Resolved: "A", Err: errors.New("bad")}, {Resolved: "B", Err: errors.New("bad")}})
	if err == nil {
		t.Fatal("expected preflight validation error, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "2 folders can't be backed up.") {
		t.Fatalf("expected failure count in message, got %q", msg)
	}
}

func TestEstimatePartCount(t *testing.T) {
	t.Parallel()
	const kib = 1 << 10
	for _, tc := range []struct {
		name  string
		size  int64
		files int
		split int64
		want  int64
	}{
		{"nothing", 0, 0, 100, 0},
		{"rounds up", 1, 0, 100, 1},
		{"5 % on top", 2000, 0, 100, 21},
		{"5 % on top, rounded up", 1000, 0, 100, 11},
		{"2 KiB per file", 0, 3, 2 * kib, 3},
		{"size and files", 200 * kib, 100, 10 * kib, 41},
		{"no split size", 100, 1, 0, 0},
		{"negative split size", 100, 1, -5, 0},
	} {
		if got := estimatePartCount(tc.size, tc.files, tc.split); got != tc.want {
			t.Errorf("%s: %d parts, want %d", tc.name, got, tc.want)
		}
	}
}

func TestPartCountAdvisoryWarnsOnlyWhenApproachingLimit(t *testing.T) {
	t.Parallel()
	if a := partCountAdvisory(partCountWarnThreshold - 1); a != "" {
		t.Fatalf("expected no advisory below threshold, got %q", a)
	}
	if a := partCountAdvisory(partCountWarnThreshold); a == "" {
		t.Fatal("expected advisory at warn threshold, got empty")
	}
	if a := partCountAdvisory(naming.MaxPartSequence); a == "" {
		t.Fatal("expected advisory at the limit, got empty")
	}
	if a := partCountAdvisory(naming.MaxPartSequence + 1); a != "" {
		t.Fatalf("expected no advisory over the limit (hard-stopped elsewhere), got %q", a)
	}
}

// The limit counts what a set stores beside the files' contents: with tiny
// files, that is most of it (SF-33).
func TestValidateBackupPartCount(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	cfg := &config.Config{SplitSizeMB: 1}
	sources := []plan.Source{
		{Resolved: `C:\Docs`, BackupName: "Docs"},
		{Resolved: `C:\Skipped`, BackupName: "Skipped", Skip: true},
		{Resolved: `C:\Errored`, BackupName: "Errored", Err: errors.New("inaccessible")},
	}
	for name, tc := range map[string]struct {
		measure  archive.SourceMeasure
		rejected bool
	}{
		"small":               {archive.SourceMeasure{Total: 5, Files: 1}, false},
		"too large":           {archive.SourceMeasure{Total: 1000 * mib, Files: 1}, true},
		"exactly the limit":   {archive.SourceMeasure{Total: 951 * mib}, false},
		"one over the limit":  {archive.SourceMeasure{Total: 952 * mib}, true},
		"tiny files, fits":    {archive.SourceMeasure{Total: 500_000, Files: 500_000}, false},
		"tiny files, doesn't": {archive.SourceMeasure{Total: 520_000, Files: 520_000}, true},
	} {
		err := validateBackupPartCount(cfg, sources, sourceSizes{measures: map[string]archive.SourceMeasure{"Docs": tc.measure, "Skipped": {Total: 5000 * mib}}})
		if (err != nil) != tc.rejected {
			t.Errorf("%s: got %v, want rejected %v", name, err, tc.rejected)
		}
		if err != nil && (!strings.Contains(err.Error(), "one backup can have") || !strings.Contains(err.Error(), "split_size_mb")) {
			t.Errorf("%s: the remedy isn't clear: %q", name, err)
		}
	}
	if err := validateBackupPartCount(cfg, sources, sourceSizes{}); err != nil {
		t.Errorf("sources that weren't measured: %v", err)
	}
}

func TestProposalReportOmitsPartCountWhenWellBelowLimit(t *testing.T) {
	t.Parallel()
	tempRoot := t.TempDir()
	backupDir := filepath.Join(tempRoot, "target")
	sourceDir := filepath.Join(tempRoot, "source")
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		t.Fatalf("failed to create target dir: %v", err)
	}
	if err := os.MkdirAll(sourceDir, 0o750); err != nil {
		t.Fatalf("failed to create source dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "one.bin"), []byte("12345"), 0o600); err != nil {
		t.Fatalf("failed to write source file: %v", err)
	}

	cfg := &config.Config{SplitSizeMB: 64, RetentionKeep: 0, AuthenticationMode: config.AuthModePassword, LogLevel: "info"}
	sources := []plan.Source{{Resolved: sourceDir, BackupName: filepath.Base(sourceDir)}}

	var sb strings.Builder
	interacttest.WriteReport(&sb, firstBackup(cfg, backupDir, sources).report(func() error { return nil }))
	output := sb.String()

	// A tiny source is nowhere near the part limit, so the summary should stay
	// quiet about part counts - neither the old info line nor the advisory.
	if strings.Contains(output, "Parts per dir") {
		t.Fatalf("did not expect a parts-per-directory line for a small backup, got: %q", output)
	}
	if strings.Contains(output, "approaching the") {
		t.Fatalf("did not expect a part-limit advisory for a small backup, got: %q", output)
	}
}

func TestProposalReportShowsErrorSourceAndWarnSource(t *testing.T) {
	t.Parallel()
	backupDir := t.TempDir()
	cfg := &config.Config{SplitSizeMB: 64, RetentionKeep: 0, AuthenticationMode: config.AuthModePassword, LogLevel: "info"}
	sources := []plan.Source{
		{Resolved: filepath.Join(backupDir, "Docs"), BackupName: "CustomDocs", Err: errors.New("access denied")},
		{Resolved: filepath.Join(backupDir, "Photos"), Warning: "Large source"},
	}

	var sb strings.Builder
	interacttest.WriteReport(&sb, firstBackup(cfg, backupDir, sources).report(func() error { return nil }))
	output := sb.String()

	if !strings.Contains(output, "[ERROR]") {
		t.Fatalf("expected [ERROR] line for source with error, got: %q", output)
	}
	if !strings.Contains(output, "access denied") {
		t.Fatalf("expected error message in output, got: %q", output)
	}
	if !strings.Contains(output, "→ backup name: CustomDocs") {
		t.Fatalf("expected custom backup name in error section, got: %q", output)
	}
	if !strings.Contains(output, "[WARN]") {
		t.Fatalf("expected [WARN] line for source with warning, got: %q", output)
	}
	if !strings.Contains(output, "Large source") {
		t.Fatalf("expected warning message in output, got: %q", output)
	}
}

func TestProposalReportShowsYubiKeyOKAfterAuthentication(t *testing.T) {
	t.Parallel()
	tempRoot := t.TempDir()
	backupDir := filepath.Join(tempRoot, "target")
	sourceDir := filepath.Join(tempRoot, "source")
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		t.Fatalf("failed to create target dir: %v", err)
	}
	if err := os.MkdirAll(sourceDir, 0o750); err != nil {
		t.Fatalf("failed to create source dir: %v", err)
	}

	cfg := &config.Config{SplitSizeMB: 64, RetentionKeep: 2, AuthenticationMode: config.AuthModePasswordYubiKey, LogLevel: "debug"}
	sources := []plan.Source{{Resolved: sourceDir, BackupName: filepath.Base(sourceDir)}}

	var sb strings.Builder
	interacttest.WriteReport(&sb, firstBackup(cfg, backupDir, sources).report(func() error { return nil }))
	output := sb.String()

	authLine := "Authentication: password + YubiKey"
	okLine := "  [OK] YubiKey connected. Keep it connected for the backup."
	logLine := "Log level          : debug"
	authIdx := strings.Index(output, authLine)
	okIdx := strings.Index(output, okLine)
	logIdx := strings.Index(output, logLine)
	if authIdx < 0 || okIdx < 0 || logIdx < 0 {
		t.Fatalf("expected authentication/OK/log lines in output, got: %q", output)
	}
	if !(authIdx < okIdx && okIdx < logIdx) {
		t.Fatalf("expected OK after authentication, log after OK, got: %q", output)
	}
	if strings.Contains(output, "[WARN]") {
		t.Fatalf("did not expect WARN when YubiKey is detected, got: %q", output)
	}
}

func TestProposalReportShowsYubiKeyWarnAfterAuthentication(t *testing.T) {
	t.Parallel()
	tempRoot := t.TempDir()
	backupDir := filepath.Join(tempRoot, "target")
	sourceDir := filepath.Join(tempRoot, "source")
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		t.Fatalf("failed to create target dir: %v", err)
	}
	if err := os.MkdirAll(sourceDir, 0o750); err != nil {
		t.Fatalf("failed to create source dir: %v", err)
	}

	cfg := &config.Config{SplitSizeMB: 64, RetentionKeep: 2, AuthenticationMode: config.AuthModePasswordYubiKey, LogLevel: "debug"}
	sources := []plan.Source{{Resolved: sourceDir, BackupName: filepath.Base(sourceDir)}}

	var sb strings.Builder
	interacttest.WriteReport(&sb, firstBackup(cfg, backupDir, sources).report(func() error { return errors.New("no YubiKey detected") }))
	output := sb.String()

	authLine := "Authentication: password + YubiKey"
	warnLine := "  [WARN] YubiKey not connected. Connect it before you start the backup."
	logLine := "Log level          : debug"
	authIdx := strings.Index(output, authLine)
	warnIdx := strings.Index(output, warnLine)
	logIdx := strings.Index(output, logLine)
	if authIdx < 0 || warnIdx < 0 || logIdx < 0 {
		t.Fatalf("expected authentication/WARN/log lines in output, got: %q", output)
	}
	if !(authIdx < warnIdx && warnIdx < logIdx) {
		t.Fatalf("expected WARN after authentication, log after WARN, got: %q", output)
	}
	if strings.Contains(output, "[OK] YubiKey connected") {
		t.Fatalf("did not expect OK when YubiKey is not detected, got: %q", output)
	}
}

func TestProposalReportOrdersSourceBeforeTargetAndPlacesNeededSpaceInSummary(t *testing.T) {
	t.Parallel()

	tempRoot := t.TempDir()
	backupDir := filepath.Join(tempRoot, "target")
	sourceDir := filepath.Join(tempRoot, "source")
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		t.Fatalf("failed to create target dir: %v", err)
	}
	if err := os.MkdirAll(sourceDir, 0o750); err != nil {
		t.Fatalf("failed to create source dir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(sourceDir, "one.bin"), []byte("12345"), 0o600); err != nil {
		t.Fatalf("failed to write source file: %v", err)
	}

	cfg := &config.Config{SplitSizeMB: 64, RetentionKeep: 0, AuthenticationMode: config.AuthModePassword, LogLevel: "debug"}
	sources := []plan.Source{{Resolved: sourceDir, BackupName: filepath.Base(sourceDir)}}

	var sb strings.Builder
	interacttest.WriteReport(&sb, firstBackup(cfg, backupDir, sources).report(func() error { return nil }))
	output := sb.String()

	sourceIdx := strings.Index(output, "Source directory(s):")
	targetIdx := strings.Index(output, "Backup directory:")
	if sourceIdx < 0 || targetIdx < 0 {
		t.Fatalf("expected Source directory(s) and Backup directory sections, got: %q", output)
	}
	if sourceIdx > targetIdx {
		t.Fatalf("expected Source directory(s) section before Backup directory section, got: %q", output)
	}
	if !strings.Contains(output, "Needed space       : 5 B") {
		t.Fatalf("expected needed space line in summary section, got: %q", output)
	}
	if strings.Contains(output, "Needed disk space (total):") {
		t.Fatalf("did not expect needed disk space line in source section, got: %q", output)
	}
	if !strings.Contains(output, "  [OK] "+sourceDir) {
		t.Fatalf("expected single-space [OK] source line, got: %q", output)
	}

	sourceEntryIdx := strings.Index(output, "  [OK] "+sourceDir)
	neededIdx := strings.Index(output, "Needed space       : 5 B")
	if sourceEntryIdx < 0 || neededIdx < 0 {
		t.Fatalf("expected source entry and needed disk space lines, got: %q", output)
	}
	if neededIdx <= targetIdx {
		t.Fatalf("expected needed space summary after backup directory section, got: %q", output)
	}
}

func TestBackupPreflightIssuesCollectsEveryFailedCheck(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sourceDir := filepath.Join(root, "huge")
	if err := os.MkdirAll(sourceDir, 0o750); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SplitSizeMB: 1}
	partErr := validateBackupPartCount(cfg, []plan.Source{{Resolved: sourceDir, BackupName: "huge"}}, sourceSizes{measures: map[string]archive.SourceMeasure{"huge": {Total: 1 << 40}}})
	sources := []plan.Source{{Resolved: sourceDir, BackupName: filepath.Base(sourceDir)}, {Resolved: filepath.Join(root, "gone"), Err: errors.New("not found")}}

	issues, err := backupPreflightIssues(fsx.ReadFreeSpace(root), sources, estimateBackupSpace(cfg, root, sources, nil), partErr, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "One folder can't be backed up.") {
		t.Fatalf("expected the source error first, got %v", err)
	}
	if len(issues) != 2 || issues[0].Status != interact.StatusError || !strings.Contains(issues[1].Text, "one backup can have") {
		t.Fatalf("expected source and part count issues, got %+v", issues)
	}
	if issues[0].Code != interact.CodeSourceInvalid || issues[1].Code != interact.CodePartLimit {
		t.Fatalf("expected codes %s and %s, got %+v", interact.CodeSourceInvalid, interact.CodePartLimit, issues)
	}

	if issues, err := backupPreflightIssues(fsx.ReadFreeSpace(root), nil, spaceEstimate{}, nil, nil); err != nil || len(issues) != 0 {
		t.Fatalf("no sources to check: got %+v, %v", issues, err)
	}
}

// Two YubiKeys block a backup whose keys need a YubiKey (decision 12).
// Not parallel: it replaces the count of connected YubiKeys.
func TestSeveralYubiKeysBlockTheBackup(t *testing.T) {
	prev := countYubiKeysFn
	t.Cleanup(func() { countYubiKeysFn = prev })
	countYubiKeysFn = func() (int, error) { return 2, nil }

	yk := &config.Config{AuthenticationMode: config.AuthModeYubiKey}
	pw := &config.Config{AuthenticationMode: config.AuthModePassword}
	err := severalYubiKeys(yk, plan.Keys{})
	if err == nil || !strings.Contains(err.Error(), "2 YubiKeys are connected") {
		t.Fatalf("new YubiKey keys: %v", err)
	}
	if severalYubiKeys(pw, plan.Keys{}) != nil {
		t.Fatal("new password keys need no YubiKey")
	}
	// The existing keys decide, not the configuration.
	if severalYubiKeys(pw, plan.Keys{Existing: &container.KeySet{AuthMode: config.AuthModePasswordYubiKey}}) == nil {
		t.Fatal("existing YubiKey keys")
	}
	if severalYubiKeys(yk, plan.Keys{Existing: &container.KeySet{AuthMode: config.AuthModePassword}}) != nil {
		t.Fatal("existing password keys")
	}
	countYubiKeysFn = func() (int, error) { return 1, nil }
	if severalYubiKeys(yk, plan.Keys{}) != nil {
		t.Fatal("one YubiKey")
	}

	issues, blockErr := backupPreflightIssues(fsx.ReadFreeSpace(t.TempDir()), nil, spaceEstimate{}, nil, err)
	if blockErr == nil || len(issues) != 1 || issues[0].Code != interact.CodeYubiKeysConnected || issues[0].Status != interact.StatusError || issues[0].Remedy == "" {
		t.Fatalf("the issue must block: %+v, %v", issues, blockErr)
	}
}

func TestProposalReportStructure(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := &config.Config{SplitSizeMB: 64, AuthenticationMode: config.AuthModeYubiKey, LogLevel: "info"}
	sources := []plan.Source{{Resolved: root, BackupName: filepath.Base(root)}, {Resolved: filepath.Join(root, "gone"), Err: errors.New("not found")}}

	r := proposal{cfg: cfg, backupDir: root, sources: sources, keys: plan.Keys{NewKeysReason: "No existing keys"}, free: fsx.ReadFreeSpace(root)}.report(func() error { return errors.New("no") })
	if r.Title != "Backup preflight" || len(r.Sections) != 2 {
		t.Fatalf("unexpected report: %+v", r)
	}
	var statuses []interact.Status
	for _, row := range r.Sections[0].Rows {
		if row.Kind == interact.RowItem {
			statuses = append(statuses, row.Status)
		}
	}
	// Sources OK and ERROR, backup directory OK, YubiKey WARN, two key notes.
	want := []interact.Status{interact.StatusOK, interact.StatusError, interact.StatusOK, interact.StatusWarn, interact.StatusInfo, interact.StatusInfo}
	if len(statuses) != len(want) {
		t.Fatalf("item statuses %v, want %v", statuses, want)
	}
	for i := range want {
		if statuses[i] != want[i] {
			t.Fatalf("item statuses %v, want %v", statuses, want)
		}
	}
}

func TestEstimateBackupSpaceMeasuresRunnableSources(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	srcA := filepath.Join(root, "A")
	srcB := filepath.Join(root, "B")
	for dir, content := range map[string]string{srcA: "12345", srcB: "1234567890"} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f.bin"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	notADir := filepath.Join(root, "file")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sources := []plan.Source{
		{Resolved: srcA, BackupName: filepath.Base(srcA)},
		{Resolved: srcB, Skip: true},
		{Resolved: filepath.Join(root, "missing"), Err: os.ErrNotExist},
		{Resolved: filepath.Join(root, "gone")},
	}

	est := estimateBackupSpace(&config.Config{}, filepath.Join(root, "Backups"), sources, nil)
	if est.full != 5 || est.likely != 5 || est.anyDiff || len(est.folders) != 1 {
		t.Fatalf("unexpected estimate %+v", est)
	}
	if len(est.warnings) != 1 || !strings.Contains(est.warnings[0], "gone") {
		t.Fatalf("expected a warning for the unreadable source, got %#v", est.warnings)
	}
	if est.neededText() != "5 B" {
		t.Fatalf("full backups show one size, got %q", est.neededText())
	}
}

func TestEstimateBackupSpaceCountsOnlyChangedFilesForDifferentials(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := filepath.Join(root, "Docs")
	if err := os.MkdirAll(src, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "new.txt"), []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The full backup was made after the file was written: nothing changed
	// since. A full backup made in the past counts the file as changed.
	base := func(created time.Time) map[string]*plan.Folder {
		return map[string]*plan.Folder{"Docs": {Base: &catalog.SetInfo{Header: &container.Header{CreatedUTC: created.UTC().Format(time.RFC3339)}}}}
	}
	sources := []plan.Source{{Resolved: src, BackupName: filepath.Base(src)}}

	est := estimateBackupSpace(&config.Config{}, root, sources, base(time.Now().Add(time.Hour)))
	if !est.anyDiff || est.full != 10 || est.likely != 0 {
		t.Fatalf("unchanged since the full backup: %+v", est)
	}
	est = estimateBackupSpace(&config.Config{}, root, sources, base(time.Now().Add(-time.Hour)))
	if est.full != 10 || est.likely != 10 {
		t.Fatalf("written after the full backup: %+v", est)
	}
	if got := est.neededText(); got != "about 10 B (files changed since the full backup); up to 10 B if everything is backed up again" {
		t.Fatalf("unexpected text %q", got)
	}

	// The user chose a full backup: the measurement is reused, counting all
	// files.
	sizes := measureSources(&config.Config{}, root, sources, base(time.Now().Add(time.Hour)))
	if est := sizes.estimate(map[string]*plan.Folder{"Docs": {}}); est.anyDiff || est.likely != 10 || !reflect.DeepEqual(est.folders["Docs"], folderSize{full: 10, likely: 10, files: 1, kept: map[string]int64{}}) {
		t.Fatalf("full backup instead of the differential: %+v", est)
	}
}

func TestValidateTargetSpaceForBackupFailsOnlyWhenTheEstimateDoesNotFit(t *testing.T) {
	t.Parallel()
	free := fsx.FreeSpace{Bytes: 10 << 30}
	tooMuch := int64(free.Bytes) + 1<<30

	cases := []struct {
		name     string
		est      spaceEstimate
		wantErr  bool
		wantWarn bool
	}{
		{"fits", spaceEstimate{full: 1, likely: 1}, false, false},
		{"full backup too large", spaceEstimate{full: tooMuch, likely: tooMuch}, true, false},
		{"differential estimate too large", spaceEstimate{full: tooMuch, likely: tooMuch, anyDiff: true}, true, false},
		{"differential fits only by its estimate", spaceEstimate{full: tooMuch, likely: 1, anyDiff: true}, false, true},
	}
	for _, c := range cases {
		warning, err := validateTargetSpaceForBackup(free, c.est)
		if (err != nil) != c.wantErr || (warning != "") != c.wantWarn {
			t.Errorf("%s: warning %q, error %v", c.name, warning, err)
		}
		if warning != "" && !strings.Contains(warning, "Moved or renamed files count as new") {
			t.Errorf("%s: the warning must explain the risk: %q", c.name, warning)
		}
	}

	// Unknown free space never blocks.
	if w, err := validateTargetSpaceForBackup(fsx.FreeSpace{Err: errors.New("no drive")}, spaceEstimate{full: tooMuch, likely: tooMuch}); err != nil || w != "" {
		t.Fatalf("unknown free space: %q, %v", w, err)
	}
}

func TestBackupPreflightIssuesWarnsForALargeDifferential(t *testing.T) {
	t.Parallel()
	free := fsx.FreeSpace{Bytes: 10 << 30}
	est := spaceEstimate{full: int64(free.Bytes) + 1<<30, likely: 1, anyDiff: true}
	issues, err := backupPreflightIssues(free, nil, est, nil, nil)
	if err != nil || len(issues) != 1 || issues[0].Status != interact.StatusWarn || issues[0].Code != interact.CodeSpaceEstimateOnly {
		t.Fatalf("expected one warning and no error, got %+v, %v", issues, err)
	}
}

func TestSourceProblemCode(t *testing.T) {
	t.Parallel()
	missing := plan.ResolveSources([]string{filepath.Join(t.TempDir(), "gone")}, "", "")
	if got := sourceProblemCode(missing); got != interact.CodeSourceMissing {
		t.Fatalf("missing directory: got %s", got)
	}
	if got := sourceProblemCode([]plan.Source{{Err: errors.New("not a directory")}}); got != interact.CodeSourceInvalid {
		t.Fatalf("other problem: got %s", got)
	}
}

// estimateBackupSpace measures the sources and estimates the space plans
// need.
func estimateBackupSpace(cfg *config.Config, backupDir string, sources []plan.Source, plans map[string]*plan.Folder) spaceEstimate {
	return measureSources(cfg, backupDir, sources, plans).estimate(plans)
}

// firstBackup is the proposal of a first backup of sources: new keys, every
// folder a full backup.
func firstBackup(cfg *config.Config, backupDir string, sources []plan.Source) proposal {
	return proposal{cfg: cfg, backupDir: backupDir, sources: sources, keys: plan.Keys{NewKeysReason: "No existing keys found in the backup directory"}, est: estimateBackupSpace(cfg, backupDir, sources, nil), free: fsx.ReadFreeSpace(backupDir)}
}

func TestKeyPlanForSaysWhichKeysLockTheBackups(t *testing.T) {
	t.Parallel()

	existing := &container.KeySet{AuthMode: config.AuthModePasswordYubiKey, CreatedUTC: "2026-03-14T09:00:00Z"}
	if kp := keyPlanFor(&config.Config{}, plan.Keys{Existing: existing}); kp.New || !kp.Password || !kp.YubiKey {
		t.Fatalf("existing password and YubiKey keys: %+v", kp)
	}
	yubiOnly := &container.KeySet{AuthMode: config.AuthModeYubiKey}
	if kp := keyPlanFor(&config.Config{}, plan.Keys{Existing: yubiOnly}); kp.Password || !kp.YubiKey {
		t.Fatalf("existing YubiKey-only keys: %+v", kp)
	}
	// With a YubiKey, new keys always get a recovery code.
	cfg := &config.Config{AuthenticationMode: config.AuthModePasswordYubiKey}
	if kp := keyPlanFor(cfg, plan.Keys{NewKeysReason: "authentication_mode changed"}); !kp.New || kp.NewKeysReason != "authentication_mode changed" || !kp.Password || !kp.YubiKey || !kp.RecoveryCode {
		t.Fatalf("new keys with a YubiKey: %+v", kp)
	}
	if kp := keyPlanFor(&config.Config{}, plan.Keys{}); kp.YubiKey || kp.RecoveryCode {
		t.Fatalf("new password keys without recovery_code: %+v", kp)
	}
}
