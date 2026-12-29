package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// testHookBeforeRemoval, nil outside tests, runs before the parts of an old
// set are deleted.
var testHookBeforeRemoval func(set naming.BackupEntry)

// applyRetentionPolicy deletes the backup sets that plan.Retention selects
// for the source directories, then the log files no longer needed. Files
// that do not follow the RestoreSafe 2 naming scheme (including 1.x backups)
// are never touched. Directories in hold are left untouched: their newest
// backup misses files that could not be read, which older backups may still
// contain. written are the sets of this run, which are never deleted. It
// records what it removed as a cleanup fact.
func applyRetentionPolicy(backupDir string, retentionKeep, keepDifferentials int, sources []plan.Source, hold map[string]bool, log *logging.Logger, written ...naming.BackupEntry) error {
	if retentionKeep <= 0 && keepDifferentials <= 0 {
		log.Info("Cleanup old data disabled (retention_keep=%d, retention_keep_differentials=%d)", retentionKeep, keepDifferentials)
		return nil
	}
	if !anyUsableSource(sources) {
		return nil
	}

	infos, err := catalog.Inventory(backupDir)
	if err != nil {
		return err
	}
	removals, err := plan.Retention(sources, infos, retentionKeep, keepDifferentials, time.Now(), written...)
	var unreadable *plan.UnreadableSetError
	if errors.As(err, &unreadable) {
		log.Warn("No old backups were deleted: %v", err)
		log.Warn("RestoreSafe deletes old backups only when it can read every backup of a folder.")
		log.Fact(logging.Fact{Kind: logging.FactCleanup, Result: logging.ResultWarnings, Error: err.Error()})
		return nil
	}
	if err != nil {
		return err
	}

	// The "Cleanup old data" header is logged lazily, immediately before the
	// first deletion, so retention stays silent when there is nothing to remove.
	headerShown := false
	policy := retentionSummary(retentionKeep, keepDifferentials)
	logDeleted := func(names []string) {
		for _, name := range names {
			if !headerShown {
				log.Info("Cleanup old data (retention: %s)", policy)
				headerShown = true
			}
			log.Info("  Deleted: %s", name)
		}
	}

	directories := make([]string, 0, len(removals))
	for directory := range removals {
		directories = append(directories, directory)
	}
	sort.Strings(directories)
	removed := logging.Fact{Kind: logging.FactCleanup, Result: logging.ResultOK}
	for _, directory := range directories {
		if hold[directory] {
			log.Warn("Cleanup old data skipped for [%s]: files that couldn't be read are missing in the new backup, so older backups are kept.", directory)
			continue
		}
		for _, info := range removals[directory] {
			if testHookBeforeRemoval != nil {
				testHookBeforeRemoval(info.Entry)
			}
			deleted, err := job.DeleteParts(info.Parts)
			logDeleted(deleted)
			if err != nil {
				err = problem.Errorf("The old backup %s can't be deleted: %w.", info.Entry.String(), err).WithRemedy("Check that you may delete files in the backup directory and that no program uses them.")
				removed.Result, removed.Error = logging.ResultFailed, err.Error()
				log.Fact(removed)
				return err
			}
			removed.Removed++
			removed.Bytes += info.SizeBytes
		}
	}

	deletedLogs, err := deleteOrphanLogFiles(backupDir)
	if err != nil {
		log.Warn("Old logs can't be deleted: %v", err)
	}
	logDeleted(deletedLogs)

	log.Fact(removed)

	if !headerShown {
		log.Info("Cleanup old data (retention: %s) - nothing to delete", policy)
	}
	return nil
}

// anyUsableSource reports whether at least one source directory can take part
// in retention.
func anyUsableSource(sources []plan.Source) bool {
	for _, src := range sources {
		if src.Err == nil {
			return true
		}
	}
	return false
}

// retentionSummary describes the retention settings, e.g.
// "keep 3 chain(s), all differentials".
func retentionSummary(retentionKeep, keepDifferentials int) string {
	chains := "all chains"
	if retentionKeep > 0 {
		chains = fmt.Sprintf("%d chain(s)", retentionKeep)
	}
	diffs := "all differentials"
	if keepDifferentials > 0 {
		diffs = fmt.Sprintf("%d differential(s) per chain", keepDifferentials)
	}
	return "keep " + chains + ", " + diffs
}

// deleteOrphanLogFiles removes log files whose backup run no longer has any
// backup set, returning the base names of the log files it deleted. A log is
// kept while any remaining set was written by its run (header run ID) or
// carries its ID as chain ID, and 1.x logs next to 1.x backups are kept. A set
// whose header can't be read doesn't name its run, so every log of its date
// is kept.
func deleteOrphanLogFiles(backupDir string) ([]string, error) {
	infos, err := catalog.Inventory(backupDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	active := make(map[string]bool)
	unknownRun := make(map[string]bool) // by date
	for _, info := range infos {
		active[string(info.Entry.ChainID)] = true
		if info.Header != nil {
			active[info.Header.RunID] = true
		} else {
			unknownRun[info.Entry.Date] = true
		}
	}

	des, err := os.ReadDir(backupDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	legacyLogs := make(map[string]bool)
	for _, de := range des {
		if name, ok := naming.LegacyLogFileName(de.Name()); ok {
			legacyLogs[name] = true
		}
	}

	var deleted []string
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		date, runID, isLog := naming.ParseLogFileName(de.Name())
		if !isLog || active[string(runID)] || unknownRun[date] || legacyLogs[de.Name()] {
			continue
		}
		if err := os.Remove(filepath.Join(backupDir, de.Name())); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return deleted, err
		}
		deleted = append(deleted, de.Name())
	}
	return deleted, nil
}
