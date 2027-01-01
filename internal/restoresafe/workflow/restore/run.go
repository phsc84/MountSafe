// Package restore restores the backup sets the user chose before Run (with
// the full backup a differential needs) into a destination folder:
//  1. Lock the backup directory shared, so no backup runs at the same time
//  2. Check the sets and the destination, show the plan, and ask to start
//  3. Unlock the keys (password and/or YubiKey, or the recovery code; up to
//     3 attempts)
//  4. Decrypt, extract, and check every file against its manifest hash
package restore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/restorepoint"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/unlock"
)

// Request is what the user chose to restore.
type Request struct {
	// Sets are the backup sets to restore; each is restored into its own
	// folder, named like the backed-up folder.
	Sets []naming.BackupEntry
	// Destination is the folder the sets are restored into.
	Destination string
}

// Run executes the restore of req, asking u for confirmation and credentials
// and reporting progress to it. Cancelling ctx stops the restore; the
// returned error then matches context.Canceled.
func Run(ctx context.Context, u interact.UI, cfg *config.Config, exeDir string, req Request) error {
	backupDir := fsx.ResolveDir(cfg.BackupDirectory, exeDir)
	if strings.TrimSpace(req.Destination) == "" {
		return problem.New("No restore destination chosen.").WithRemedy("Choose the folder to restore into.")
	}
	restorePath := req.Destination

	sel, err := job.OpenSelection(ctx, u, cfg, backupDir, req.Sets)
	if err != nil {
		return err
	}
	defer sel.Close()

	keys := &sel.First().Header.KeySet
	preflight := buildRestorePreflight(sel.Selected, sel.Inventory, restorePath)
	free := readTargetSpace(restorePath)
	details := restorePreflightReport(cfg, backupDir, restorePath, free, preflight, keys.AuthMode, yubikey.CheckConnected)
	sel.AddLockIssue(&details)
	u.ShowRestorePlan(restorePlan(preflight, restorePath, free, keys, details))
	if err := validateRestorePreflight(preflight); err != nil {
		return err
	}
	if err := validateRestoreTargetSpace(free, preflight); err != nil {
		return err
	}

	masters, ok, err := job.ConfirmAndUnlock(u, sel, "Restore")
	if err != nil || !ok {
		return err
	}
	defer masters.Zero()

	op := &operation{selected: sel.Selected, inventory: sel.Inventory, verifications: sel.Verifications, backupDir: backupDir, restorePath: restorePath, logPath: sel.LogPath, masters: masters, log: sel.Log}
	op.fat32 = strings.EqualFold(destinationFileSystem(restorePath), "FAT32")
	return op.run(ctx, u, sel.Warnings)
}

// operation is a restore whose keys are unlocked: it asks nothing more, so
// tests can drive it with master keys they made.
type operation struct {
	// selected are the sets to restore; inventory is the backup directory's,
	// where the full backup of a differential is found.
	selected, inventory []catalog.SetInfo
	verifications       *job.Verifications
	backupDir           string
	// restorePath is the destination; every set is restored into a folder
	// of its name inside it.
	restorePath string
	logPath     string
	masters     unlock.MasterKeys
	log         *logging.Logger
	// fat32 is set when the destination is a FAT32 drive, which can't
	// store a file of 4 GiB or more (checkFAT32Sizes).
	fat32 bool
}

// run restores the selected sets; u receives the progress and the summary.
func (o *operation) run(ctx context.Context, u interact.UI, warningCount int) error {
	job.LogStart(o.log, "Restore", o.selected)

	unread, err := o.restoreAll(ctx, u)
	if err != nil {
		if ctx.Err() != nil {
			o.log.Warn("Restore cancelled. Directories restored before cancelling are complete; a directory that was being restored is incomplete (see the warning above).")
			return job.Cancelled("Restore")
		}
		o.log.Error("%v", err)
		return err
	}
	if unread > 0 {
		warningCount++
	}

	o.log.Info("Restore completed.")
	if job.CloseLog(u, o.log) {
		warningCount++
	}
	u.ShowResult(interact.Result{Warnings: warningCount, LogPath: o.logPath})
	return nil
}

// restoreAll restores each selected set and returns the number of files
// that are missing from the restore points or restored in an older version,
// and of names not restored (restoreEntry). It stops when ctx is cancelled
// and reports its progress to rep.
func (o *operation) restoreAll(ctx context.Context, rep interact.ProgressReporter) (int, error) {
	skipped := 0
	sizes := job.RestorePointSizes(o.selected, o.inventory)
	err := job.EachRestorePoint(o.selected, o.inventory, func(n int, info catalog.SetInfo, base *naming.BackupEntry) error {
		missing, err := o.restoreEntry(ctx, job.Stamp(rep, interact.PhaseRestoring, n, len(o.selected), sizes), info.Entry, base, o.masters[info.Header.KeySet.ID])
		if err != nil {
			return problem.Errorf("%s wasn't restored: %w.", info.Entry.DirectoryName, err)
		}
		skipped += missing
		return nil
	})
	if err != nil {
		return 0, err
	}
	return skipped, nil
}

// restoreEntry decrypts one backup set (for a differential together with its
// full backup base) and extracts it into the destination, checking every file against
// its manifest hash. It returns the number of files that could not be read
// during backup: missing from the restore point, or restored in an older
// version (stale), and the files and folders not restored because Windows
// doesn't allow their names. A restore fact records the counts.
func (o *operation) restoreEntry(ctx context.Context, rep interact.ProgressReporter, entry naming.BackupEntry, base *naming.BackupEntry, master []byte) (int, error) {
	if err := naming.ValidateBackupEntryName(entry.DirectoryName); err != nil {
		return 0, err
	}
	set, baseSet, parts, closeAll, err := job.OpenRestorePoint(o.backupDir, entry, base)
	if err != nil {
		return 0, err
	}
	defer closeAll()

	o.log.Info("Processing backup directory: %s", entry.DirectoryName)

	// The restore writes into "<name> (incomplete)" and renames it to
	// "<name>" only once every file is checked (core spec 7.2.1), so a
	// folder under the final name is always complete. Both are created or
	// renamed by calls that fail when the target exists, re-enforcing the
	// preflight against a folder that appeared since, or two entries with
	// the same name; os.MkdirAll would silently merge into an existing tree.
	outDir := filepath.Join(o.restorePath, entry.DirectoryName)
	workDir := naming.IncompleteRestoreDir(outDir)
	// Cancelled before the first byte: leave no empty, incomplete folder.
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(o.restorePath, 0o750); err != nil {
		return 0, problem.Errorf("The folder %s can't be created: %w.", problem.Path(o.restorePath), err).WithRemedy("Check that its drive is connected and that you may write to it, or choose another destination.")
	}
	exists := func(dir string) error {
		return problem.Errorf("The folder %s already exists.", problem.Path(dir)).WithRemedy("Choose another destination, or rename or move the folder.")
	}
	if _, err := os.Lstat(outDir); err == nil {
		return 0, exists(outDir)
	}
	if err := os.Mkdir(workDir, 0o750); err != nil {
		if errors.Is(err, os.ErrExist) {
			return 0, exists(workDir)
		}
		return 0, problem.Errorf("The folder %s can't be created: %w.", problem.Path(workDir), err).WithRemedy("Check that its drive is connected and that you may write to it, or choose another destination.")
	}

	var done atomic.Int64
	stopReport := job.TrackProgress(rep, interact.Progress{Item: entry.DirectoryName, Total: restorepoint.SectionSize(set, baseSet)}, &done)
	refused := false
	out := restorepoint.Output{Log: o.log, Done: &done, Check: func(m *manifest.Manifest) error {
		err := checkSpace(m, readTargetSpace(o.restorePath))
		if err == nil && o.fat32 {
			err = checkFAT32Sizes(m)
		}
		refused = err != nil
		return err
	}, OnBaseError: func(err error) {
		o.verifications.RecordDamage(o.log, *base, baseSet.Header, err)
	}}
	m, noMetadata, err := restorepoint.Restore(ctx, set, baseSet, master, workDir, out)
	stopReport()
	if refused {
		// Nothing was written into it.
		os.Remove(workDir) //nolint:errcheck
		return 0, err
	}
	if err != nil {
		o.verifications.RecordDamage(o.log, entry, set.Header, err)
		// A cancel is the user's choice, not a failure.
		incomplete := o.log.Error
		if ctx.Err() != nil {
			incomplete = o.log.Warn
		}
		incomplete("  The restore of [%s] is INCOMPLETE: %s may contain only part of the backup.", entry.DirectoryName, problem.Path(workDir))
		return 0, err
	}
	o.log.Info("  Restored: %d file(s), %d directory(s) from %d part file(s) - [%s] restored and checked", m.Footer.Files, m.Footer.Dirs, parts, entry.DirectoryName)
	kept := ""
	if err := fsx.RenameWhenFree(workDir, outDir); err != nil {
		kept = workDir
		o.log.Warn("  [%s] is complete and checked, but its folder couldn't be renamed: %v. Rename %s to %s.", entry.DirectoryName, err, problem.Path(workDir), filepath.Base(outDir))
	}
	stale := restorepoint.ReportStaleFiles(m, entry.DirectoryName, o.log)
	skipped := restorepoint.ReportSkippedFiles(m, entry.DirectoryName, o.log)
	badNames := restorepoint.ReportUnrestorableNames(m, entry.DirectoryName, o.log)
	metadata := restorepoint.ReportMetadataFailures(noMetadata, entry.DirectoryName, o.log)
	warnings := skipped + stale + badNames + metadata
	if kept != "" {
		warnings++
	}
	if warnings > 0 {
		o.log.Fact(logging.Fact{Kind: logging.FactRestore, Result: logging.ResultWarnings, Set: entry.String(), Skipped: skipped, Stale: stale, BadNames: badNames, NoMetadata: metadata, Kept: kept})
	}
	return warnings, nil
}
