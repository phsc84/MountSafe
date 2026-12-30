package health

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/testutil"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

func TestCheckConfigFileHealth(t *testing.T) {
	t.Parallel()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	items := checkConfigFileHealth(filepath.ToSlash(configPath))
	if len(items) != 1 || items[0].Severity != healthError || items[0].Code != interact.CodeConfigInvalid || !blocksBackup(items) {
		t.Fatalf("a missing config.yaml is an error that blocks, got: %#v", items)
	}
	if err := os.WriteFile(configPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if items := checkConfigFileHealth(filepath.ToSlash(configPath)); len(items) != 0 {
		t.Fatalf("expected nothing for an existing config.yaml, got: %#v", items)
	}
}

func passwordConfig() *config.Config {
	return &config.Config{AuthenticationMode: config.AuthModePassword}
}

func hasItem(items []healthItem, severity healthSeverity, code interact.Code, contains string) bool {
	for _, item := range items {
		if item.Severity == severity && item.Code == code && strings.Contains(item.Detail, contains) {
			return true
		}
	}
	return false
}

// itemsOf returns the findings of the health check; there is no config.yaml
// in exeDir, which is the first of them.
func itemsOf(cfg *config.Config, exeDir string) []healthItem {
	return inspect(cfg, exeDir, filepath.Join(exeDir, "config.yaml"), time.Now()).items
}

// itemsOfInventory returns the findings about the content of backupDir.
func itemsOfInventory(cfg *config.Config, backupDir string) []healthItem {
	return inventoryItems(cfg, scanInventory(backupDir), time.Now())
}

func TestInventoryItemsWarnOfNewKeysOnly(t *testing.T) {
	if items := itemsOfInventory(passwordConfig(), t.TempDir()); len(items) != 0 {
		t.Fatalf("expected nothing for an empty backup directory, got: %#v", items)
	}
	if items := itemsOfInventory(passwordConfig(), filepath.Join(t.TempDir(), "missing")); len(items) != 0 {
		t.Fatalf("expected nothing for a backup directory that doesn't exist yet, got: %#v", items)
	}
	fx := testutil.NewBackupFixture(t, []byte("pw"))
	if items := itemsOfInventory(passwordConfig(), fx.BackupDir); len(items) != 0 {
		t.Fatalf("expected nothing for a complete set with fitting keys, got: %#v", items)
	}
	yubiCfg := &config.Config{AuthenticationMode: config.AuthModePasswordYubiKey}
	items := itemsOfInventory(yubiCfg, fx.BackupDir)
	if len(items) != 1 || !hasItem(items, healthWarn, interact.CodeNewKeysNeeded, "Current keys created ") || !strings.Contains(items[0].Detail, "creates new keys") {
		t.Fatalf("expected a warning about new keys after the mode changed, got: %#v", items)
	}
}

// A backup directory whose content can't be read is an error, but only the
// check of the directory itself blocks a backup.
func TestInventoryItemsReportAnUnreadableDirectory(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	items := inventoryItems(passwordConfig(), inventory{err: os.ErrPermission}, time.Now())
	if len(items) != 1 || items[0].Severity != healthError || items[0].Code != interact.CodeBackupDirUnreachable || blocksBackup(items) {
		t.Fatalf("got: %#v", items)
	}
	if items := checkBackupDirectoryHealth(file); !hasItem(items, healthError, interact.CodeBackupDirNotWritable, "is a file") || !blocksBackup(items) {
		t.Fatalf("a file as the backup directory blocks, got: %#v", items)
	}
}

// The snapshot names 1.x backups, leftovers and a set whose files are broken.
func TestSnapshotNamesWhatElseIsInTheBackupDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	broken := naming.BackupEntry{DirectoryName: "Other", ChainID: "ORP001", Date: "2026-03-14"}
	for _, name := range []string{"[Docs]_2026-01-01_OLD001-001.enc", "[Docs]_ABC123_2026-03-14_FULL-001.enc.tmp", filepath.Base(naming.PartFileName(dir, broken, 1))} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("not a RestoreSafe backup"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := passwordConfig()
	cfg.BackupDirectory = dir
	s := TakeSnapshot(Params{Config: cfg, ExeDir: dir, ConfigPath: filepath.Join(dir, "config.yaml"), Now: time.Now()})
	find := func(problems []Problem, code interact.Code, contains string) bool {
		for _, p := range problems {
			if p.Code == code && strings.Contains(p.Detail, contains) {
				return true
			}
		}
		return false
	}
	if !find(s.Notes, interact.CodeLegacyBackups, "1.x backups found (1 file(s))") || !find(s.Notes, interact.CodeLeftoverTempFiles, "1 leftover file(s)") {
		t.Errorf("notes: %+v", s.Notes)
	}
	if !find(s.Problems, interact.CodeSetIncomplete, broken.String()) {
		t.Errorf("problems: %+v", s.Problems)
	}
}

// Core spec 9 (SF-98): retention deletes no incomplete set, so the health
// check names the old ones too, once each: a full backup that differentials
// need is named by their problem.
func TestIncompleteSetsNamesTheOldOnesToo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(id naming.BackupID, diff int, mtime time.Time, complete bool) catalog.SetInfo {
		info := catalog.SetInfo{Entry: naming.BackupEntry{DirectoryName: "Docs", ChainID: id, Date: "2026-03-10", DiffNumber: diff}}
		part := naming.PartFileName(dir, info.Entry, 1)
		if err := os.WriteFile(part, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(part, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		info.Parts = []string{part}
		if complete {
			info.Header = &container.Header{CreatedUTC: mtime.UTC().Format(time.RFC3339Nano)}
		} else {
			info.Err = &container.ErrIncomplete{Reason: "no trailer"}
		}
		return info
	}
	now := time.Now()
	newest := at("NEWEST", 0, now.Add(-time.Hour), true)
	infos := []catalog.SetInfo{
		at("CRASHD", 0, now, false), newest,
		at("MOVING", 0, now.Add(-48*time.Hour), false),
		at("NEEDED", 1, now.Add(-47*time.Hour), true), at("NEEDED", 0, now.Add(-48*time.Hour), false),
	}
	folders := []FolderStatus{{Source: plan.Source{BackupName: "Docs"}, Newest: &newest}}
	got := map[naming.BackupID]interact.Code{}
	for _, p := range incompleteSets(folders, infos) {
		got[p.Set.ChainID] = p.Code
	}
	want := map[naming.BackupID]interact.Code{"CRASHD": interact.CodeIncompleteNewest, "MOVING": interact.CodeIncompleteOlder}
	if !maps.Equal(got, want) {
		t.Fatalf("problems %v, want %v", got, want)
	}
}

func TestCheckArgon2HealthWarnsOfSettingsForNewKeys(t *testing.T) {
	t.Parallel()

	items := checkArgon2Health(&config.Config{Argon2: config.Argon2{Time: 99, MemoryMB: 512, Threads: 4}})
	if len(items) != 2 || items[0].Code != interact.CodeArgon2OutOfRange || items[1].Code != interact.CodeArgon2NotAdvised {
		t.Fatalf("expected a setting out of range and one not advised, got %#v", items)
	}
	for _, item := range items {
		if item.Severity != healthWarn || !strings.Contains(item.Detail, "argon2.") {
			t.Errorf("unexpected item %#v", item)
		}
	}
	// Restores and backups with the current keys go on.
	if blocksBackup(items) {
		t.Error("an argon2 setting must not block anything by itself")
	}
}

func TestCheckArgon2HealthSilentWithTheDefaults(t *testing.T) {
	t.Parallel()

	if items := checkArgon2Health(&config.Config{}); len(items) != 0 {
		t.Fatalf("expected no argon2 health items with the defaults, got: %#v", items)
	}
}

func TestInspectFindsNothingInAHealthyConfig(t *testing.T) {
	exeDir := t.TempDir()
	source := filepath.Join(exeDir, "Documents")
	backup := filepath.Join(exeDir, "Backups")
	for _, dir := range []string{source, backup} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(exeDir, "config.yaml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SourceDirectories: []string{source}, BackupDirectory: backup, SplitSizeMB: 64, LogLevel: "info"}
	if items := itemsOf(cfg, exeDir); len(items) != 0 {
		t.Fatalf("expected no findings, got: %#v", items)
	}

	cfg.SourceDirectories = append(cfg.SourceDirectories, filepath.Join(exeDir, "Missing"))
	if items := itemsOf(cfg, exeDir); len(items) != 1 || items[0].Code != interact.CodeSourceMissing || !blocksBackup(items) {
		t.Fatalf("a missing source blocks a backup, got: %#v", items)
	}
}

func TestInspectWarnsOnTrueIdenticalDuplicateSource(t *testing.T) {
	t.Parallel()

	exeDir := t.TempDir()
	shared := filepath.Join(exeDir, "root-a", "Documents")
	target := filepath.Join(exeDir, "target")

	if err := os.MkdirAll(shared, 0o750); err != nil {
		t.Fatalf("failed to create shared source: %v", err)
	}
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatalf("failed to create backup directory: %v", err)
	}

	cfg := &config.Config{
		SourceDirectories: []string{shared, shared},
		BackupDirectory:   target,
		SplitSizeMB:       64,
		LogLevel:          "info",
	}

	items := itemsOf(cfg, exeDir)
	if !hasItem(items, healthWarn, interact.CodeSourceDuplicate, "the same folder as") {
		t.Fatalf("expected a warning about the identical duplicate, got: %#v", items)
	}
	if blocksBackup(items[1:]) { // items[0]: there is no config.yaml
		t.Fatalf("a duplicate must not block a backup: %#v", items)
	}
}

func TestInspectNoAliasCollisionForEncodedSpecialCharacters(t *testing.T) {
	t.Parallel()

	exeDir := t.TempDir()
	first := filepath.Join(exeDir, "Root-A", "Documents")
	second := filepath.Join(exeDir, "Root_A", "Documents")
	third := filepath.Join(exeDir, "Root A", "Documents")
	fourth := filepath.Join(exeDir, "Root.A", "Documents")
	fifth := filepath.Join(exeDir, "Root~A", "Documents")
	target := filepath.Join(exeDir, "target")

	if err := os.MkdirAll(first, 0o750); err != nil {
		t.Fatalf("failed to create first source: %v", err)
	}
	if err := os.MkdirAll(second, 0o750); err != nil {
		t.Fatalf("failed to create second source: %v", err)
	}
	if err := os.MkdirAll(third, 0o750); err != nil {
		t.Fatalf("failed to create third source: %v", err)
	}
	if err := os.MkdirAll(fourth, 0o750); err != nil {
		t.Fatalf("failed to create fourth source: %v", err)
	}
	if err := os.MkdirAll(fifth, 0o750); err != nil {
		t.Fatalf("failed to create fifth source: %v", err)
	}
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatalf("failed to create backup directory: %v", err)
	}

	cfg := &config.Config{
		SourceDirectories: []string{first, second, third, fourth, fifth},
		BackupDirectory:   target,
		SplitSizeMB:       64,
		LogLevel:          "info",
	}

	for _, item := range itemsOf(cfg, exeDir)[1:] { // [0]: there is no config.yaml
		t.Errorf("five folders with different aliases are fine, got: %#v", item)
	}
}
