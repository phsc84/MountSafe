// Package health runs the startup health check (configuration, directories,
// YubiKey, backup inventory and keys) and computes the snapshot of the
// backup state that the user interface shows.
package health

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// Injectable for tests.
var (
	checkYubiKeyConnected = yubikey.CheckConnected
	countYubiKeys         = yubikey.CountConnected
	queryDiskSpace        = fsx.QueryDiskSpace
)

type healthSeverity int

const (
	healthWarn healthSeverity = iota
	healthError
)

// healthItem is one finding that a problem or a note of the snapshot shows.
// What is fine, and what the snapshot shows in another way (no backup yet,
// the sets that can't be used), is none.
type healthItem struct {
	Severity healthSeverity
	Code     interact.Code
	Detail   string
	// Blocks is set when no backup can be made until it is solved.
	Blocks bool
}

// blocksBackup reports whether a finding keeps a backup from being made.
func blocksBackup(items []healthItem) bool {
	return slices.ContainsFunc(items, func(item healthItem) bool { return item.Blocks })
}

// inspection is what the health check read, once, for the findings and for
// the snapshot.
type inspection struct {
	items      []healthItem
	configPath string
	backupDir  string
	sources    []plan.Source
	inventory  inventory
	// yubiKeyConnected is nil when the configuration uses no YubiKey.
	yubiKeyConnected *bool
}

// inventory is the content of the backup directory.
type inventory struct {
	infos []catalog.SetInfo
	// err is set when the directory could not be scanned.
	err           error
	legacy, temps []string
}

func inspect(cfg *config.Config, exeDir, configPath string, now time.Time) inspection {
	in := inspection{
		configPath: problem.Path(configPath),
		backupDir:  fsx.ResolveDir(cfg.BackupDirectory, exeDir),
	}
	in.sources = plan.ResolveSources(cfg.SourceDirectories, exeDir, in.backupDir)
	in.items = append(in.items, checkConfigFileHealth(in.configPath)...)
	in.items = append(in.items, checkArgon2Health(cfg)...)
	in.items = append(in.items, checkAdjustedSettings(cfg)...)
	in.items = append(in.items, sourceItems(in.sources)...)
	in.items = append(in.items, checkBackupDirectoryHealth(in.backupDir)...)

	yubiKeyItems, connected := checkYubiKeyHealth(cfg)
	in.items = append(in.items, yubiKeyItems...)
	in.yubiKeyConnected = connected

	in.inventory = scanInventory(in.backupDir)
	in.items = append(in.items, inventoryItems(cfg, in.inventory, now)...)
	return in
}

func sourceItems(sources []plan.Source) []healthItem {
	var items []healthItem
	for _, src := range sources {
		switch {
		case src.Err != nil:
			items = append(items, healthItem{
				Severity: healthError,
				Code:     job.SourceProblemCode(src.Err),
				Detail:   problem.Format("%s → %v", src.Resolved, src.Err),
				Blocks:   true,
			})
		case src.Nested:
			items = append(items, healthItem{
				Severity: healthWarn,
				Code:     interact.CodeSourceNested,
				Detail:   fmt.Sprintf("%s → %s", src.Resolved, src.Note),
			})
		case src.Warning != "":
			items = append(items, healthItem{
				Severity: healthWarn,
				Code:     interact.CodeSourceDuplicate,
				Detail:   fmt.Sprintf("%s → %s", src.Resolved, src.Warning),
			})
		}
	}
	return items
}

// checkArgon2Health surfaces a warning for each argon2 setting that new keys
// shouldn't or can't be created with (KDF spec 5.1). The keys in use, restore
// and verify don't depend on them.
func checkArgon2Health(cfg *config.Config) []healthItem {
	findings := cfg.Argon2.Findings()
	items := make([]healthItem, 0, len(findings))
	for _, f := range findings {
		code := interact.CodeArgon2NotAdvised
		if f.OutOfRange {
			code = interact.CodeArgon2OutOfRange
		}
		items = append(items, healthItem{Severity: healthWarn, Code: code, Detail: f.Text()})
	}
	return items
}

// checkAdjustedSettings surfaces a warning for each setting Load used with a
// safe value instead of the file's (CONFIG_ADJUSTED, refactoring after 2.1.0
// RF-123).
func checkAdjustedSettings(cfg *config.Config) []healthItem {
	items := make([]healthItem, 0, len(cfg.Adjusted))
	for _, a := range cfg.Adjusted {
		items = append(items, healthItem{
			Severity: healthWarn,
			Code:     interact.CodeConfigAdjusted,
			Detail:   fmt.Sprintf("%s: %d in config.yaml is used as %d. Set %d or more in config.yaml.", a.Key, a.Value, a.Used, a.Used),
		})
	}
	return items
}

func checkConfigFileHealth(configPathDisplay string) []healthItem {
	if _, err := os.Stat(configPathDisplay); err != nil {
		return []healthItem{{
			Severity: healthError,
			Code:     interact.CodeConfigInvalid,
			Detail:   problem.Format("%s → %v. Check that config.yaml exists and that you may read it.", configPathDisplay, err),
			Blocks:   true,
		}}
	}
	return nil
}

// checkBackupDirectoryHealth checks that the backup directory can be written.
// A missing directory is created by the first backup, unless the drive or
// share it is on is missing: that is an unreachable backup directory (e.g. a
// disconnected USB drive).
func checkBackupDirectoryHealth(backupDir string) []healthItem {
	info, err := os.Stat(backupDir)
	if err != nil {
		if !os.IsNotExist(err) {
			return []healthItem{{
				Severity: healthError,
				Code:     interact.CodeBackupDirUnreachable,
				Detail:   problem.Format("%s → %v. Check backup_directory in config.yaml and that you may read it.", backupDir, err),
				Blocks:   true,
			}}
		}
		if root := volumeRoot(backupDir); root != "" {
			if _, rootErr := os.Stat(root); rootErr != nil {
				return []healthItem{{
					Severity: healthError,
					Code:     interact.CodeBackupDirUnreachable,
					Detail:   fmt.Sprintf("%s → the drive or share %s isn't available. Connect the drive or check the network connection.", backupDir, root),
					Blocks:   true,
				}}
			}
		}
		return nil
	}

	if !info.IsDir() {
		return []healthItem{{
			Severity: healthError,
			Code:     interact.CodeBackupDirNotWritable,
			Detail:   fmt.Sprintf("%s is a file, not a folder. Set backup_directory to a folder.", backupDir),
			Blocks:   true,
		}}
	}
	return probeWriteAccess(backupDir)
}

// volumeRoot returns the root of the drive or share of path ("E:\",
// "\\server\share\"), or "" when path has none.
func volumeRoot(path string) string {
	volume := filepath.VolumeName(filepath.Clean(path))
	if volume == "" {
		return ""
	}
	return volume + string(filepath.Separator)
}

// probeWriteAccess creates and removes a temporary file in the backup
// directory to confirm write and delete access.
func probeWriteAccess(backupDir string) []healthItem {
	probe, err := os.CreateTemp(backupDir, ".restoresafe-health-*.tmp")
	if err != nil {
		return []healthItem{{
			Severity: healthError,
			Code:     interact.CodeBackupDirNotWritable,
			Detail:   problem.Format("%s can't be written: %v. Adjust write permissions or choose a different backup_directory.", problem.Path(backupDir), err),
			Blocks:   true,
		}}
	}
	probePath := probe.Name()
	probe.Close()
	if err := os.Remove(probePath); err != nil {
		return []healthItem{{
			Severity: healthWarn,
			Code:     interact.CodeBackupDirNotWritable,
			Detail:   problem.Format("The test file of the write check can't be deleted: %v. Check delete permissions in backup_directory.", err),
		}}
	}
	return nil
}

// checkYubiKeyHealth reports whether the YubiKey the configuration needs is
// connected; connected is nil when no YubiKey is used.
func checkYubiKeyHealth(cfg *config.Config) (items []healthItem, connected *bool) {
	if !cfg.UseYubiKey() {
		return nil, nil
	}

	ok := checkYubiKeyConnected() == nil
	if !ok {
		return []healthItem{{
			Severity: healthWarn,
			Code:     interact.CodeYubiKeyNotConnected,
			Detail:   "YubiKey not connected. Connect the YubiKey before running backup, restore, or verify.",
		}}, &ok
	}
	if n, err := countYubiKeys(); err == nil && n > 1 {
		// New keys would register the one the user touches; a restore or
		// verification isn't affected.
		items = append(items, healthItem{
			Severity: healthError,
			Code:     interact.CodeYubiKeysConnected,
			Detail:   yubikey.SeveralError(n).Error(),
			Blocks:   true,
		})
	}
	return items, &ok
}

func scanInventory(backupDir string) inventory {
	infos, err := catalog.Inventory(backupDir)
	inv := inventory{infos: infos, err: err}
	if err == nil {
		inv.legacy, _ = catalog.ListLegacyFiles(backupDir)
		inv.temps, _ = catalog.ListTempParts(backupDir)
	}
	return inv
}

// inventoryItems reports a backup directory whose content can't be read, and
// keys the configuration no longer fits, so that the next backup creates new
// ones.
func inventoryItems(cfg *config.Config, inv inventory, now time.Time) []healthItem {
	if inv.err != nil && !errors.Is(inv.err, os.ErrNotExist) {
		return []healthItem{{
			Severity: healthError,
			Code:     interact.CodeBackupDirUnreachable,
			Detail:   problem.Format("%v", inv.err),
		}}
	}
	ks := catalog.CurrentKeySet(inv.infos, now)
	if ks == nil {
		return nil
	}
	reason := catalog.KeySetMismatch(cfg, ks)
	if reason == "" {
		return nil
	}
	return []healthItem{{
		Severity: healthWarn,
		Code:     interact.CodeNewKeysNeeded,
		Detail:   fmt.Sprintf("Current keys %s. %s: the next backup creates new keys and full backups.", ks.Summary(), reason),
	}}
}
