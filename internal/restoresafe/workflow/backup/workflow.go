// Package backup orchestrates the full backup workflow:
//  1. Lock the backup directory exclusively
//  2. Plan the run (package plan), show the plan, and ask to start
//  3. Determine the keys: reuse the current key set or create new keys
//  4. For each source directory: stream TAR → encrypt → split → .enc parts
//     (written as .tmp and renamed once the set is complete)
//  5. Optionally re-read and verify the written sets (verify_after_backup)
//  6. Apply the retention policy; the run writes one log file throughout
package backup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/archive"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/setwriter"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// Run executes the full backup workflow, asking u for decisions and credentials
// and reporting progress to it. Cancelling ctx stops the backup: sets
// completed before are kept, the interrupted one is removed, and the returned
// error matches context.Canceled.
func Run(ctx context.Context, u interact.UI, cfg *config.Config, exeDir string) error {
	// Resolve backup directory (may be relative to exe dir).
	backupDir := fsx.ResolveDir(cfg.BackupDirectory, exeDir)
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return problem.Errorf("The backup directory %s can't be created: %w.", problem.Path(backupDir), err).WithRemedy("Check backup_directory in config.yaml, that its drive is connected, and that you may write to it.")
	}

	lock, err := job.Lock(ctx, u, func() (*fsx.BackupLock, error) { return fsx.AcquireBackupLock(backupDir) })
	if err != nil {
		return err
	}
	defer lock.Release()

	sources := plan.ResolveSources(cfg.SourceDirectories, exeDir, backupDir)

	infos, verifications, err := readSets(backupDir)
	if err != nil {
		return err
	}

	// Determine backup run identifiers.
	runID, err := newRunID(infos)
	if err != nil {
		return err
	}
	date := naming.DateString()

	// Set up logger.
	logPath := naming.LogFileName(backupDir, date, runID)
	log, err := logging.NewLogger(logPath, cfg.LogLevel)
	if err != nil {
		return err
	}
	defer job.CloseLog(u, log)
	u.LogStarted(logPath, log.LivePath())
	for _, a := range cfg.Adjusted {
		// The hero asks to fix the file (CONFIG_ADJUSTED); the log records
		// which value each run used.
		log.Info("Setting adjusted: %s %d in config.yaml is used as %d.", a.Key, a.Value, a.Used)
	}

	removeLeftoverTempParts(backupDir, log)
	for _, name := range verifications.Unread {
		log.Warn("The log %s can't be read. If it names a damaged backup, this backup doesn't know it. Close the program that has it open, or move the log out of the backup directory if the file is damaged; then start a full backup.", name)
	}

	keys, plans, sizes, start, err := choosePlan(u, cfg, backupDir, sources, infos, "")
	if err != nil {
		return err
	}
	var keySet *container.KeySet
	var master []byte
	// refusals counts the YubiKey refusals in a row (GUI spec CR-5).
	refusals := 0
	for {
		if !start {
			log.Info("Backup cancelled by user before start")
			return nil
		}
		job.ReportPhase(u, interact.PhaseUnlocking)
		keySet, master, err = obtainKeys(u, cfg, backupDir, keys, log)
		if err == nil {
			break
		}
		refusals++
		answer := askAfterYubiKeyRefusal(u, keys, err, refusals, log)
		switch answer {
		case interact.RefusalRetry:
			continue
		case interact.RefusalNewKeys:
			refusals = 0
			keys, plans, sizes, start, err = choosePlan(u, cfg, backupDir, sources, infos, yubiKeyRefusedReason)
			if err != nil {
				return err
			}
			continue
		}
		return err
	}
	defer cryptox.ZeroBytes(master)

	op := &operation{cfg: cfg, log: log, logPath: logPath, backupDir: backupDir, date: date, runID: runID, keySet: keySet, master: master, sizes: sizes, before: setsByEntry(infos), verifications: verifications, warnings: len(verifications.Unread)}
	return op.run(ctx, u, sources, plans)
}

// newRunID generates a run ID that is not yet used as chain ID or run ID in
// the backup directory, so a chain ID always identifies one full backup.
func newRunID(infos []catalog.SetInfo) (naming.BackupID, error) {
	used := make(map[string]bool)
	for _, info := range infos {
		used[string(info.Entry.ChainID)] = true
		if info.Header != nil {
			used[info.Header.RunID] = true
		}
	}
	for attempt := 0; attempt < 100; attempt++ {
		id, err := naming.NewBackupID()
		if err != nil {
			return "", err
		}
		if !used[string(id)] {
			return id, nil
		}
	}
	return "", problem.New("Internal error: no unused backup ID was found.")
}

// removeLeftoverTempParts deletes part files an interrupted backup left
// behind with the temporary suffix. It runs under the backup lock, so no other
// backup can be writing them.
func removeLeftoverTempParts(backupDir string, log *logging.Logger) {
	names, err := catalog.ListTempParts(backupDir)
	if err != nil {
		log.Warn("Leftovers of interrupted backups can't be looked for: %v", err)
		return
	}
	for _, name := range names {
		if err := os.Remove(filepath.Join(backupDir, name)); err != nil {
			log.Warn("The leftover %s of an interrupted backup can't be deleted: %v", name, err)
			continue
		}
		log.Info("Removed leftover of an interrupted backup: %s", name)
	}
}

// testHookBeforeVerify, nil outside tests, runs after the sets of a run are
// written and before they are read back or verified.
var testHookBeforeVerify func(backupDir string, written []naming.BackupEntry)

// operation is a backup run whose keys are known: it asks nothing more, so
// tests can drive it with keys they made.
type operation struct {
	cfg       *config.Config
	log       *logging.Logger
	logPath   string
	backupDir string
	// date and runID name the sets of the run.
	date   string
	runID  naming.BackupID
	keySet *container.KeySet
	master []byte
	// sizes are the measured sizes of the folders by backup name, for the
	// progress. The total of a source without one is unknown.
	sizes map[string]folderSize
	// before are the sets in the backup directory when the run started, which
	// the plan was made of; nil in tests that don't look at it.
	before map[naming.BackupEntry]catalog.SetInfo
	// verifications are the results known of these sets.
	verifications *job.Verifications
	// warnings counts the warnings before the run: the logs it can't read.
	warnings int
}

// stepProgress is the progress of the whole backup step: the bytes each
// folder the run backs up is expected to read, in its order. Both slices
// are nil when a source wasn't measured.
type stepProgress struct {
	bytes []int64
	// estimated marks the differentials that aren't finished.
	estimated []bool
}

// countNewFolders adds to the expected size of each differential the files in
// folders that were moved or renamed since its full backup. The plan can't
// know them: the full backup's list of files is encrypted. A full backup that
// can't be read is left to run, which reports it (2.4.0 SF-92).
func (o *operation) countNewFolders(ctx context.Context, sources []plan.Source, plans map[string]*plan.Folder) {
	for _, source := range sources {
		name := source.BackupName
		size := o.sizes[name]
		folder := plans[name]
		if source.Skip || !folder.IsDiff() || len(size.kept) == 0 || ctx.Err() != nil {
			continue
		}
		base, err := loadBase(o.backupDir, folder.Base, o.keySet, o.master)
		if err != nil {
			continue
		}
		if added := archive.NewFolders(size.kept, base.Manifest); added > 0 {
			o.log.Info("[%s] Folders moved or renamed since the full backup: %s more to back up than planned", name, fsx.FormatBytesBinary(uint64(added)))
			size.likely += added
			o.sizes[name] = size
		}
	}
}

func (o *operation) newStepProgress(ctx context.Context, sources []plan.Source, plans map[string]*plan.Folder) stepProgress {
	o.countNewFolders(ctx, sources, plans)
	var s stepProgress
	for _, source := range sources {
		if source.Skip {
			continue
		}
		name := source.BackupName
		size, ok := o.sizes[name]
		if !ok {
			return stepProgress{}
		}
		isDiff := plans[name].IsDiff()
		s.bytes = append(s.bytes, size.toRead(isDiff))
		s.estimated = append(s.estimated, isDiff)
	}
	return s
}

// set replaces the size of folder i (from 0), once its type or what it read
// is known; it is no estimate then.
func (s stepProgress) set(i int, bytes int64) {
	if i < len(s.bytes) {
		s.bytes[i], s.estimated[i] = bytes, false
	}
}

// run backs up sources; u receives the progress and the summary. plans
// decides full or differential per directory; directories without a plan
// (or a nil map) get a full backup.
func (o *operation) run(ctx context.Context, u interact.UI, sources []plan.Source, plans map[string]*plan.Folder) error {
	n := runnableSourceCount(sources)
	dirWord := "directories"
	if n == 1 {
		dirWord = "directory"
	}
	start := time.Now()
	o.log.Info("Backup started - ID: %s, date: %s, %d source %s", string(o.runID), o.date, n, dirWord)
	warningCount := o.warnings
	var written []naming.BackupEntry
	// retentionHold lists directories whose new backup misses unreadable
	// files; their older backups are kept because they may still have them.
	retentionHold := make(map[string]bool)

	// Back up each source directory.
	index := 0
	step := o.newStepProgress(ctx, sources, plans)
	for _, source := range sources {
		if source.Warning != "" {
			o.log.Warn("Source directory warning: %s → %s", source.Resolved, source.Warning)
			warningCount++
		}
		if source.Skip {
			continue
		}

		srcAbs := source.Resolved
		directoryName := source.BackupName

		o.log.Info("Processing source directory: %s", srcAbs)
		o.log.Debug("Directory name in archive: %s", directoryName)

		entry := naming.BackupEntry{DirectoryName: directoryName, ChainID: o.runID, Date: o.date}
		var base *setwriter.Base
		if folder := plans[directoryName]; folder.IsDiff() {
			loaded, err := loadBase(o.backupDir, folder.Base, o.keySet, o.master)
			if err != nil {
				o.log.Warn("  The full backup %s can't be used as base (%v). A full backup is created instead.", folder.Base.Entry.String(), err)
				o.verifications.RecordDamage(o.log, folder.Base.Entry, folder.Base.Header, err)
				warningCount++
			} else {
				base = loaded
				entry = naming.BackupEntry{DirectoryName: directoryName, ChainID: folder.Base.Entry.ChainID, Date: o.date, DiffNumber: folder.DiffNumber}
				o.log.Info("  Backup type: differential %03d of chain %s (%s)", folder.DiffNumber, folder.Base.Entry.ChainID, folder.Reason)
			}
		} else if folder != nil {
			o.log.Info("  Backup type: full (%s)", folder.Reason)
		}
		if base == nil {
			// Also a planned differential whose full backup can't be used: it
			// reads all files now.
			step.set(index, o.sizes[directoryName].full)
		}
		index++
		rep := job.Stamp(u, interact.PhaseBackingUp, index, n, step.bytes)
		stats, err := o.backupDirectory(ctx, rep, srcAbs, entry, base, slices.Contains(step.estimated, true))
		if err != nil {
			return backupFailed(ctx, o.log, start, problem.Errorf("%s wasn't backed up: %w.", directoryName, err))
		}
		step.set(index-1, stats.Read)
		warningCount += stats.warnings()
		if stats.Skipped+stats.Stale > 0 {
			retentionHold[directoryName] = true
		}
		o.log.Fact(stats.fact(entry))
		written = append(written, entry)
	}

	// Optionally verify the freshly written sets before pruning old backups.
	verifyFailed := false
	if testHookBeforeVerify != nil {
		testHookBeforeVerify(o.backupDir, written)
	}
	if !o.cfg.VerifyAfterBackup {
		if failed := o.readBack(written); failed > 0 {
			verifyFailed = true
			warningCount += failed
		}
	} else if len(written) > 0 {
		failed, err := verifyBackupAfterWrite(ctx, u, o.backupDir, written, o.master, o.log)
		if err != nil {
			return backupFailed(ctx, o.log, start, err)
		}
		if failed > 0 {
			verifyFailed = true
			warningCount += failed
		}
	}

	// A cancelled run leaves the older backups alone.
	if err := ctx.Err(); err != nil {
		return backupFailed(ctx, o.log, start, err)
	}

	// Retention is skipped when verification failed so a verified older backup
	// set is never pruned in favour of an unverified new one.
	if verifyFailed {
		o.log.Warn("No old backups were deleted, because the verification of the new backup failed.")
	} else {
		job.ReportPhase(u, interact.PhaseCleaningUp)
		warningCount += o.cleanUp(sources, retentionHold, written)
	}

	if len(retentionHold) > 0 {
		o.log.Warn("Backup completed with warnings: some files couldn't be read and aren't in this backup (see the warnings above).")
	} else {
		o.log.Info("Backup completed")
	}
	result := logging.ResultOK
	if warningCount > 0 {
		result = logging.ResultWarnings
	}
	o.log.Fact(logging.Fact{Kind: logging.FactBackup, Result: result, Warnings: warningCount, Seconds: secondsSince(start)})
	// The log is complete: close it before the result, so that a problem
	// with its file is in the result (RF-109).
	if job.CloseLog(u, o.log) {
		warningCount++
	}
	u.ShowResult(interact.Result{Warnings: warningCount, LogPath: o.logPath})
	return nil
}

// backupFailed returns err, or, when the user cancelled the backup, logs what
// was kept and returns the cancellation.
func backupFailed(ctx context.Context, log *logging.Logger, start time.Time, err error) error {
	if ctx.Err() == nil {
		log.Error("%v", err)
		log.Fact(logging.Fact{Kind: logging.FactBackup, Result: logging.ResultFailed, Error: err.Error(), Seconds: secondsSince(start)})
		return err
	}
	log.Fact(logging.Fact{Kind: logging.FactBackup, Result: logging.ResultCancelled, Seconds: secondsSince(start)})
	log.Warn("Backup cancelled. Backup sets completed before cancelling were kept, an interrupted one was removed, and old backups were not cleaned up.")
	return job.Cancelled("Backup")
}

// secondsSince returns the seconds since start, rounded up, so that a run
// shorter than a second still records a duration (0 means none recorded).
func secondsSince(start time.Time) int64 {
	return int64((time.Since(start) + time.Second - 1) / time.Second)
}
