package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
// contain. known is what the run knows of the sets it found. written are the
// sets of this run, which are never deleted. It records what it removed as a
// cleanup fact.
func applyRetentionPolicy(backupDir string, known knownSets, retentionKeep, keepDifferentials int, sources []plan.Source, hold map[string]bool, log *logging.Logger, written ...naming.BackupEntry) error {
	if retentionKeep <= 0 && keepDifferentials <= 0 {
		log.Info("Cleanup old data disabled (retention_keep=%d, retention_keep_differentials=%d)", retentionKeep, keepDifferentials)
		return nil
	}
	if !anyUsableSource(sources) {
		return nil
	}

	infos, verifications, err := readSets(backupDir)
	if err != nil {
		return err
	}
	if len(verifications.Unread) > 0 {
		err := problem.Errorf("the log %s can't be read, and it may name a damaged backup", verifications.Unread[0])
		log.Warn("No old backups were deleted: %v.", err)
		log.Fact(logging.Fact{Kind: logging.FactCleanup, Result: logging.ResultWarnings, Error: err.Error()})
		return nil
	}
	if known.before != nil {
		var arrived []string
		infos, arrived = withoutArrivals(infos, known.before, written)
		for _, set := range arrived {
			log.Info("Kept with its chain: %s. Its files were put into the backup directory while the backup was running.", set)
		}
	}
	removals, err := plan.Retention(sources, infos, plan.Rules{Keep: retentionKeep, KeepDiffs: keepDifferentials, Now: time.Now(), Written: written, Usable: known.usable})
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

// readSets returns the sets in backupDir, those known to be damaged marked,
// and the verification results it knows that from.
func readSets(backupDir string) ([]catalog.SetInfo, *job.Verifications, error) {
	infos, err := catalog.Inventory(backupDir)
	if err != nil {
		return nil, nil, err
	}
	verifications, err := job.ReadVerifications(backupDir, infos)
	if err != nil {
		return nil, nil, err
	}
	verifications.Mark(infos)
	return infos, verifications, nil
}

// knownSets is what a run knows of the sets it found in the backup directory.
type knownSets struct {
	// before are the sets at its start (setsByEntry): a chain with others is
	// left whole (withoutArrivals); nil leaves none out.
	before map[naming.BackupEntry]catalog.SetInfo
	// usable is plan.Rules.Usable.
	usable func(catalog.SetInfo) bool
}

// setsByEntry returns infos by their entries, never nil.
func setsByEntry(infos []catalog.SetInfo) map[naming.BackupEntry]catalog.SetInfo {
	sets := make(map[naming.BackupEntry]catalog.SetInfo, len(infos))
	for _, info := range infos {
		sets[info.Entry] = info
	}
	return sets
}

// withoutArrivals returns infos without the chains that hold a set which
// neither the run wrote nor before has as it is now, and the names of those
// sets: the user put them into the backup directory during the run, perhaps
// moved, so that there is no other copy. The plan the user confirmed didn't
// list them, so nothing of their chains is deleted (SF-98). The next plan
// does.
func withoutArrivals(infos []catalog.SetInfo, before map[naming.BackupEntry]catalog.SetInfo, written []naming.BackupEntry) (rest []catalog.SetInfo, arrived []string) {
	chains := make(map[string]bool)
	for _, info := range infos {
		if slices.Contains(written, info.Entry) {
			continue
		}
		if known, ok := before[info.Entry]; !ok || !slices.Equal(known.Parts, info.Parts) || known.SizeBytes != info.SizeBytes || known.Complete() != info.Complete() {
			chains[info.Entry.ChainKey()] = true
			arrived = append(arrived, info.Entry.String())
		}
	}
	for _, info := range infos {
		if !chains[info.Entry.ChainKey()] {
			rest = append(rest, info)
		}
	}
	return rest, arrived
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
// carries its ID as chain ID, or while it says that a remaining set is damaged,
// and 1.x logs next to 1.x backups are kept. So is a log that can't be read: it
// may say that, too. A set whose header can't be read doesn't name its run, so
// every log of its date is kept.
func deleteOrphanLogFiles(backupDir string) ([]string, error) {
	infos, err := catalog.Inventory(backupDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	verifications, err := job.ReadVerifications(backupDir, infos)
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool)
	for _, run := range verifications.Mark(infos) {
		active[string(run)] = true
	}
	for _, name := range verifications.Unread {
		_, run, _ := naming.ParseLogFileName(name)
		active[string(run)] = true
	}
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
