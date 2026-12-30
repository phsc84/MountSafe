package backup

import (
	"fmt"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/archive"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// spaceWarning is the warning for a differential that fits by its estimate
// but not if it stored every file again.
func spaceWarning(est spaceEstimate, freeBytes uint64) string {
	return fmt.Sprintf("Enough free space in the backup directory for the files changed since the full backup (about %s), but not if everything is backed up again (up to %s; free: %s). Moved or renamed files count as new. If the space runs out, the backup stops and removes the unfinished backup set.",
		fsx.FormatBytesBinary(uint64(est.likely)), fsx.FormatBytesBinary(uint64(est.full)), fsx.FormatBytesBinary(freeBytes))
}

// validateTargetSpaceForBackup checks the free space of the backup
// directory: an error when even the estimate does not fit, a warning when
// only the estimate fits.
func validateTargetSpaceForBackup(free fsx.FreeSpace, est spaceEstimate) (warning string, err error) {
	if free.Err != nil {
		return "", nil
	}
	if fsx.IsSpaceInsufficient(est.likely, free.Bytes) {
		return "", fsx.InsufficientBackupSpace(uint64(est.likely), free.Bytes)
	}
	if est.anyDiff && fsx.IsSpaceInsufficient(est.full, free.Bytes) {
		return spaceWarning(est, free.Bytes), nil
	}
	return "", nil
}

const (
	// partCountSafetyMarginPercent and partCountBytesPerFile inflate the size
	// of a source before estimating its part count: a set also holds, for
	// each file, a TAR header, its padding and an entry in the file list,
	// and a small tag per chunk. With many tiny files, that is far more than
	// the files themselves.
	partCountSafetyMarginPercent = 5
	partCountBytesPerFile        = 2 << 10

	// partCountWarnThreshold is the estimated part count at which the
	// preflight warns that a source is approaching the limit, so users can
	// raise split_size_mb before a growing backup eventually crosses it.
	partCountWarnThreshold = naming.MaxPartSequence * 9 / 10
)

// estimatePartCount returns the number of parts that a full backup of a
// source with sizeBytes in files files is expected to need. splitSizeBytes
// <= 0 yields 0.
func estimatePartCount(sizeBytes int64, files int, splitSizeBytes int64) int64 {
	if splitSizeBytes <= 0 {
		return 0
	}
	stored := sizeBytes + sizeBytes*partCountSafetyMarginPercent/100 + int64(files)*partCountBytesPerFile
	return (stored + splitSizeBytes - 1) / splitSizeBytes
}

// partCountAdvisory returns a preflight warning when the largest source is near
// (but not over) the part limit. Over-limit backups are hard-stopped by
// validateBackupPartCount with a clear error, so they return no advisory here.
func partCountAdvisory(maxPartCount int64) string {
	if maxPartCount > naming.MaxPartSequence || maxPartCount < partCountWarnThreshold {
		return ""
	}
	return fmt.Sprintf(
		"The largest folder needs about %d of the %d files one backup can have. Set a larger split_size_mb in config.yaml before it grows further.",
		maxPartCount, naming.MaxPartSequence,
	)
}

// validateBackupPartCount rejects backups that would produce more part files
// than the naming scheme can represent (see naming.MaxPartSequence). Each source
// directory is written as its own sequence of parts starting at 1, so the limit
// is checked per source, from what was measured of it. A source that could not
// be measured is left to the backup itself, which stops at the limit.
func validateBackupPartCount(cfg *config.Config, sources []plan.Source, sizes sourceSizes) error {
	for _, source := range sources {
		m, ok := sizes.measures[source.BackupName]
		if !ok || source.Skip {
			continue
		}
		parts := estimatePartCount(m.Total, m.Files, cfg.SplitSizeMB*1024*1024)
		if parts > naming.MaxPartSequence {
			return problem.Errorf("The backup of %s (%s) would need about %d files of %d MB; one backup can have %d.", problem.Path(source.Resolved), fsx.FormatBytesBinary(uint64(m.Total)), parts, cfg.SplitSizeMB, naming.MaxPartSequence).WithRemedy("Set a larger split_size_mb in config.yaml, or back up its subfolders one by one.")
		}
	}
	return nil
}

// spaceEstimate is the space a backup run needs, estimated from the sources
// before the password is asked (the list of files in a full backup is
// encrypted, so the exact changes of a differential are not known yet).
type spaceEstimate struct {
	// full is the size of all files: what the run stores if every
	// differential stored every file again.
	full int64
	// likely counts all files of full backups and, for differentials, the
	// files written, created or changed since their full backup (see
	// archive.MeasureSource).
	likely int64
	// anyDiff is set when a directory gets a differential.
	anyDiff bool
	// folders are full and likely per backup name.
	folders map[string]folderSize
	// warnings name sources that could not be measured.
	warnings []string
}

// folderSize is the measured size of one source directory, with what its
// backup leaves out and what it downloads (archive.SourceMeasure).
type folderSize struct {
	full, likely                     int64
	files                            int
	leftOut, other, badNames, online int
	onlineBytes                      int64
	// kept is archive.SourceMeasure.Kept.
	kept map[string]int64
}

// toRead returns the bytes a backup of the folder is expected to read:
// the files changed since the full backup for a differential, or all files.
func (s folderSize) toRead(isDiff bool) int64 {
	if isDiff {
		return s.likely
	}
	return s.full
}

// sourceSizes are the sizes of the source directories, measured once and
// reused for every plan the user looks at.
type sourceSizes struct {
	// names are the measured backup names, in source order.
	names []string
	// measures hold the size of all files and of those changed since the
	// base of the differential planned when they were measured.
	measures map[string]archive.SourceMeasure
	// diffs are the backup names whose Changed is relative to a base.
	diffs    map[string]bool
	warnings []string
}

// measureSourceFn measures a source; a variable so that tests can count the
// walks of a backup (refactoring 2.2 RF-143).
var measureSourceFn = archive.MeasureSource

// measureSources measures every source that will be backed up, once,
// following the exclude patterns. For a directory that gets a differential
// in plans, it also counts the files changed since the full backup.
func measureSources(cfg *config.Config, backupDir string, sources []plan.Source, plans map[string]*plan.Folder) sourceSizes {
	sizes := sourceSizes{measures: make(map[string]archive.SourceMeasure), diffs: make(map[string]bool)}
	for _, src := range sources {
		if src.Err != nil || src.Skip {
			continue
		}
		name := src.BackupName
		var since time.Time
		if folder := plans[name]; folder.IsDiff() {
			since = folder.Base.Created()
			sizes.diffs[name] = true
		}
		m, err := measureSourceFn(archive.BuildOptions{SourceDir: src.Resolved, ExcludeDirs: []string{backupDir}, Exclude: cfg.ExcludeMatcher}, since)
		if err != nil {
			sizes.warnings = append(sizes.warnings, problem.Format("%s (%v)", src.Resolved, err))
			continue
		}
		sizes.names = append(sizes.names, name)
		sizes.measures[name] = m
	}
	return sizes
}

// estimate returns the space needed by plans: a differential is expected to
// store its changed files, a full backup all files.
func (s sourceSizes) estimate(plans map[string]*plan.Folder) spaceEstimate {
	est := spaceEstimate{folders: make(map[string]folderSize), warnings: s.warnings}
	for _, name := range s.names {
		m := s.measures[name]
		size := folderSize{full: m.Total, likely: m.Total, files: m.Files, leftOut: m.LeftOut, other: m.Other, badNames: m.BadNames, online: m.Online, onlineBytes: m.OnlineBytes, kept: m.Kept}
		if plans[name].IsDiff() && s.diffs[name] {
			size.likely = m.Changed
			est.anyDiff = true
		}
		est.full += size.full
		est.likely += size.likely
		est.folders[name] = size
	}
	return est
}

// neededText describes the needed space for the preflight.
func (est spaceEstimate) neededText() string {
	if !est.anyDiff {
		return fsx.FormatBytesBinary(uint64(est.full))
	}
	return fmt.Sprintf("about %s (files changed since the full backup); up to %s if everything is backed up again",
		fsx.FormatBytesBinary(uint64(est.likely)), fsx.FormatBytesBinary(uint64(est.full)))
}
