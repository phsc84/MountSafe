package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/setwriter"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
)

// loadBase opens the full backup a differential is based on and decrypts and
// validates its manifest. The base must use the unlocked key set.
func loadBase(backupDir string, info *catalog.SetInfo, keySet *container.KeySet, master []byte) (*setwriter.Base, error) {
	if info.Header.KeySet.ID != keySet.ID {
		return nil, fmt.Errorf("it uses different keys")
	}
	set, err := catalog.OpenSet(backupDir, info.Entry)
	if err != nil {
		return nil, err
	}
	defer set.Close()
	keys, err := set.SectionKeys(master)
	if err != nil {
		return nil, err
	}
	defer keys.Zero()
	m, sum, err := set.ReadManifest(keys)
	if err != nil {
		return nil, err
	}
	return &setwriter.Base{Header: set.Header, Manifest: m, ManifestSHA256: sum}, nil
}

// backupDirectory writes one backup set of srcDir into the backup directory: a
// differential of base, or a full backup when base is nil. It returns the
// files it skipped as unreadable and the size of the set. stepEstimated is
// Progress.StepEstimated of its reports.
func (o *operation) backupDirectory(ctx context.Context, rep interact.ProgressReporter, srcDir string, entry naming.BackupEntry, base *setwriter.Base, stepEstimated bool) (setStats, error) {
	var inBytes, outBytes, outWriteCalls atomic.Int64
	counters := fsx.StreamCounters{In: &inBytes, Out: &outBytes, Calls: &outWriteCalls}
	var progressLog *logging.Logger
	if o.log.DebugEnabled() {
		progressLog = o.log
	}
	stopProgress := job.StartProgressTracking(progressLog, entry.DirectoryName, "encrypted", counters)
	defer stopProgress()

	excludeDirs := []string{o.backupDir}
	var done atomic.Int64
	progress := interact.Progress{Item: entry.DirectoryName, Set: entry, Total: o.sizes[entry.DirectoryName].toRead(base != nil), Estimated: base != nil, StepEstimated: stepEstimated}
	stopReport := job.TrackProgress(rep, progress, &done)
	defer func() {
		if stopReport != nil {
			stopReport()
		}
	}()

	o.log.Debug("Starting TAR creation and encryption for: %s", srcDir)
	res, err := setwriter.Write(ctx, setwriter.Params{
		SourceDir:      srcDir,
		ExcludeDirs:    excludeDirs,
		OutputDir:      o.backupDir,
		Entry:          entry,
		Base:           base,
		RunID:          o.runID,
		KeySet:         *o.keySet,
		Master:         o.master,
		SplitSizeBytes: o.cfg.SplitSizeMB * 1024 * 1024,
		SyncParts:      true,
		Exclude:        o.cfg.ExcludeMatcher,
		SkipUnreadable: o.cfg.SkipUnreadableFiles(),
		OnSkip: func(rel, reason string, stale bool) {
			if stale {
				o.log.Warn("  Older version kept (couldn't be read): %s → %s", rel, reason)
				return
			}
			o.log.Warn("  Skipped (couldn't be read): %s → %s", rel, reason)
		},
		OnLeftOut: func(rel, what string) {
			o.log.Info("  Not backed up (%s): %s", what, rel)
		},
		OnPartOpened: func(seq int, path string) {
			o.log.Info("  Part %03d: %s", seq, filepath.Base(path))
		},
		Counters: counters,
		Progress: &done,
	})
	if err != nil {
		return setStats{}, err
	}

	o.logPartSummary(res.Parts, entry.DirectoryName, counters)
	o.log.Info("  Backed up: %d file(s), %d directory(s), %s", res.Manifest.Files, res.Manifest.Dirs, fsx.FormatBytesBinary(uint64(res.Manifest.TotalBytes)))
	if base != nil {
		o.log.Info("  Differential: %d new or changed file(s) stored (%s), %d unchanged file(s) in the full backup", res.Stats.Stored, fsx.FormatBytesBinary(uint64(res.Manifest.DataBytes)), res.Stats.Unchanged)
	}
	if n := res.Stats.Excluded; n > 0 {
		o.log.Info("  Excluded by pattern: %d file(s)/directory(s)", n)
	}
	if n := res.Stats.Vanished; n > 0 {
		o.log.Info("  Deleted while the backup was running: %d file(s)/directory(s) (not in this backup)", n)
	}
	if n := res.Stats.Links; n > 0 {
		o.log.Info("  [%s] %d link(s) aren't backed up; RestoreSafe never follows a link (see above).", entry.DirectoryName, n)
	}
	if n := res.Stats.Other; n > 0 {
		o.log.Warn("  [%s] %d socket(s), pipe(s) or device(s) aren't backed up; they hold no data (see above).", entry.DirectoryName, n)
	}
	if n := res.Stats.BadNames; n > 0 {
		o.log.Warn("  [%s] %d file(s) or folder(s) aren't backed up because Windows can't restore their names; rename them to back them up (see above).", entry.DirectoryName, n)
	}
	if n := res.Stats.Skipped; n > 0 {
		o.log.Warn("  [%s] %d file(s)/directory(s) couldn't be read and aren't in this backup.", entry.DirectoryName, n)
	}
	if n := res.Stats.Stale; n > 0 {
		o.log.Warn("  [%s] %d file(s) couldn't be read; this backup contains their older version from the full backup.", entry.DirectoryName, n)
	}
	size := partsSize(res.Parts)
	// The last report of the step carries the size of the set (GUI spec BR-4).
	stopReport()
	stopReport = nil
	if rep != nil {
		progress.Done, progress.Written = done.Load(), size
		rep.Progress(progress)
	}
	return setStats{Skipped: res.Stats.Skipped, Stale: res.Stats.Stale, LeftOut: res.Stats.Links, Other: res.Stats.Other, BadNames: res.Stats.BadNames, Bytes: size, Read: done.Load(), Nonce: res.Header.FactNonce()}, nil
}

// setStats is what backupDirectory reports about the set it wrote.
type setStats struct {
	// Skipped counts the files and directories that could not be read.
	Skipped int
	// Stale counts the files that could not be read and keep their older
	// version from the full backup.
	Stale int
	// LeftOut counts the links the walk didn't record, Other the sockets,
	// pipes and devices.
	LeftOut, Other int
	// BadNames counts the files and folders it left out because Windows
	// can't restore their names.
	BadNames int
	// Bytes is the size of the set's part files.
	Bytes int64
	// Read is the size of the source files read into the set.
	Read int64
	// Nonce is the set's FactNonce.
	Nonce string
}

// warnings counts the kinds of warnings the set has. Only files that couldn't
// be read hold back retention: what is left out by its name or because it
// holds no data is left out by the next backup too.
func (s setStats) warnings() int {
	n := 0
	for _, count := range []int{s.Skipped + s.Stale, s.BadNames, s.Other} {
		if count > 0 {
			n++
		}
	}
	return n
}

// fact is the fact of the set entry for the run's log.
func (s setStats) fact(entry naming.BackupEntry) logging.Fact {
	result := logging.ResultOK
	if s.warnings() > 0 {
		result = logging.ResultWarnings
	}
	return logging.Fact{Kind: logging.FactSet, Result: result, Set: entry.String(), Nonce: s.Nonce, Skipped: s.Skipped, Stale: s.Stale, LeftOut: s.LeftOut, Other: s.Other, BadNames: s.BadNames, Bytes: s.Bytes}
}

// partsSize returns the total size of the part files; a part that cannot be
// read counts as 0, as the size only feeds the run's facts.
func partsSize(paths []string) int64 {
	var total int64
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			total += fi.Size()
		}
	}
	return total
}
