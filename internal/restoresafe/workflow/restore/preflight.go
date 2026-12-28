package restore

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
)

// restorePreflightItem is a chosen set with the folder it is restored into.
type restorePreflightItem struct {
	job.SelectionItem
	OutputDir    string
	OutputDirErr error // output directory error (already exists, invalid name)
	// OutputDirCode classifies OutputDirErr.
	OutputDirCode interact.Code
	// ExistingDir is the folder that exists: OutputDir, or its "(incomplete)"
	// folder left by an earlier restore.
	ExistingDir string
}

// selections returns the chosen sets of items.
func selections(items []restorePreflightItem) []job.SelectionItem {
	out := make([]job.SelectionItem, len(items))
	for i, item := range items {
		out[i] = item.SelectionItem
	}
	return out
}

// buildRestorePreflight checks the selected sets (job.SelectionPreflight)
// and the folders they are restored into.
func buildRestorePreflight(selected, inventory []catalog.SetInfo, restorePath string) []restorePreflightItem {
	items := make([]restorePreflightItem, 0, len(selected))
	for _, sel := range job.SelectionPreflight(selected, inventory) {
		entry := sel.Entry
		item := restorePreflightItem{SelectionItem: sel, OutputDir: filepath.Join(restorePath, entry.DirectoryName)}
		if nameErr := naming.ValidateBackupEntryName(entry.DirectoryName); nameErr != nil {
			item.OutputDirErr, item.OutputDirCode = nameErr, interact.CodeRestoreTargetInvalid
		} else if dir := existingRestoreDir(item.OutputDir); dir != "" {
			item.ExistingDir = dir
			item.OutputDirErr, item.OutputDirCode = problem.Errorf("The folder %s already exists.", problem.Path(dir)).WithRemedy("Choose another destination, or rename or move the folder."), interact.CodeRestoreTargetExists
		}
		items = append(items, item)
	}
	return items
}

// existingRestoreDir returns the folder a restore into dir can't create
// because it exists: dir itself, or the "(incomplete)" folder an earlier
// restore left; "" when there is none.
func existingRestoreDir(dir string) string {
	for _, d := range []string{dir, naming.IncompleteRestoreDir(dir)} {
		if _, err := os.Lstat(d); err == nil {
			return d
		}
	}
	return ""
}

// restorePreflightReport describes the restore: the selected backups (with
// the full backup a differential needs), the destination, and the directories
// to be created, with the issues that block the restore.
func restorePreflightReport(
	cfg *config.Config,
	backupDir, restorePath string,
	free fsx.FreeSpace,
	items []restorePreflightItem,
	mode config.AuthMode,
	checkYubiKeyConnected func() error,
) interact.Report {
	rows, issues := job.SelectionRows(backupDir, selections(items))
	addError := func(code interact.Code, err error) {
		issues = append(issues, interact.IssueOf(interact.StatusError, code, err))
	}

	estimatedRestoreBytes := estimateRestoreBytes(items)
	destDisplay := displayRestoreOutputDir(restorePath)

	rows = append(rows, interact.Heading("Restore destination"))
	if free.Err != nil {
		rows = append(rows, interact.Item(interact.StatusError, destDisplay))
		addError(interact.CodeFreeSpaceUnknown, problem.Errorf("The free space of the destination %s can't be read: %w.", destDisplay, free.Err))
	} else {
		rows = append(rows, interact.Item(interact.StatusOK, destDisplay))
		if err := validateRestoreTargetSpace(free, items); err != nil {
			addError(interact.CodeSpaceInsufficient, err)
		} else if fsx.IsSpaceInsufficient(estimatedRestoreBytes, free.Bytes) {
			issues = append(issues, interact.Issue{
				Status: interact.StatusWarn, Code: interact.CodeRestoreSpaceUncertain,
				Text:   fmt.Sprintf("The restore of a differential may need more than the %s free.", fsx.FormatBytesBinary(free.Bytes)),
				Remedy: "Once the keys are unlocked, the restore checks this before it writes.",
			})
		}
	}

	issues = append(issues, destinationIssues(restorePath, items)...)

	rows = append(rows, interact.Heading("Restored directory(s)"))
	for _, item := range items {
		status := interact.StatusOK
		if item.OutputDirErr != nil {
			status = interact.StatusError
			addError(item.OutputDirCode, item.OutputDirErr)
		}
		rows = append(rows, interact.Item(status, displayRestoreOutputDir(item.OutputDir)))
	}
	rows = append(rows, job.AuthRows(mode.Label(), mode.UsesYubiKey(), "restore", checkYubiKeyConnected)...)

	summary := []interact.Row{interact.Field("Backup size", "unknown")}
	if estimatedRestoreBytes > 0 {
		summary[0].Text = fsx.FormatBytesBinary(uint64(estimatedRestoreBytes))
	}
	if free.Err != nil {
		summary = append(summary, interact.Field("Free space", problem.Format("unknown (%v)", free.Err)))
	} else {
		summary = append(summary, interact.Field("Free space", fsx.FormatBytesBinary(free.Bytes)))
	}
	summary = append(summary, interact.Field("Log level", strings.ToLower(cfg.LogLevel)))

	return interact.Report{Title: "Restore preflight", Sections: []interact.Section{{Rows: rows}, {Rows: summary}}, Issues: issues}
}

func displayRestoreOutputDir(outputDir string) string {
	absoluteOutputDir, err := filepath.Abs(outputDir)
	if err != nil {
		absoluteOutputDir = filepath.Clean(outputDir)
	}
	return problem.Path(absoluteOutputDir)
}

func validateRestorePreflight(items []restorePreflightItem) error {
	return job.ValidatePreflightItems(
		items,
		func(item restorePreflightItem) bool { return item.Err != nil || item.OutputDirErr != nil },
		"One folder can't be restored.", "%d folders can't be restored.",
		"Solve the problems listed, then start the restore again.",
	)
}

// validateRestoreTargetSpace blocks a restore whose full backups alone don't
// fit into free, the destination's free space. A differential doesn't count:
// it is read with its full backup, and how much of the two it needs, only
// its file list tells (checkSpace). Unknown free space or sizes don't block
// it.
func validateRestoreTargetSpace(free fsx.FreeSpace, items []restorePreflightItem) error {
	full := slices.DeleteFunc(slices.Clone(items), func(item restorePreflightItem) bool { return item.Entry.IsDiff() })
	needed := estimateRestoreBytes(full)
	if free.Err != nil || !fsx.IsSpaceInsufficient(needed, free.Bytes) {
		return nil
	}
	return fsx.InsufficientRestoreSpace(uint64(needed), free.Bytes)
}

// checkSpace refuses a restore point whose files don't fit into free: it
// would fail in the middle of the restore. Unknown free space doesn't block
// it.
func checkSpace(m *manifest.Manifest, free fsx.FreeSpace) error {
	var needed int64
	for _, e := range m.Entries {
		if e.Type == manifest.TypeFile {
			needed += e.Size
		}
	}
	if free.Err != nil || !fsx.IsSpaceInsufficient(needed, free.Bytes) {
		return nil
	}
	return fsx.InsufficientRestoreSpace(uint64(needed), free.Bytes)
}

func estimateRestoreBytes(items []restorePreflightItem) int64 {
	return job.SelectionBytes(selections(items))
}

// readTargetSpace reads the free space of the destination, which may not
// exist yet.
func readTargetSpace(restorePath string) fsx.FreeSpace {
	return freeSpaceFn(existingAncestor(restorePath))
}

// freeSpaceFn reads the free space of the destination; tests fake it.
var freeSpaceFn = fsx.ReadFreeSpace

// existingAncestor returns the nearest folder of path that exists: path
// itself, or the folder it will be created in; path when none exists.
func existingAncestor(path string) string {
	probe := filepath.Clean(path)
	for {
		info, err := os.Stat(probe)
		if err == nil && info.IsDir() {
			return probe
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return path
		}
		probe = parent
	}
}

// fileSystemFn reads the file system of the destination; tests fake it.
var fileSystemFn = fsx.FileSystemName

// fat32Limit is the size from which FAT32 can't store a file: 4 GiB. Tests
// lower it.
var fat32Limit int64 = 4 << 30

// destinationFileSystem returns the file system of the destination, read at
// its nearest folder that exists; "" when it can't be read.
func destinationFileSystem(restorePath string) string {
	name, err := fileSystemFn(existingAncestor(restorePath))
	if err != nil {
		return ""
	}
	return name
}

// destinationIssues checks the file system of the destination (core spec
// 7.2): FAT32 and exFAT round the times, and FAT32 can't store a file of 4
// GiB or more. Before the keys are unlocked, only the size of a restore
// point tells whether it can hold such a file; the restore checks the
// file list before it writes (checkFAT32Sizes).
func destinationIssues(restorePath string, items []restorePreflightItem) []interact.Issue {
	fs := destinationFileSystem(restorePath)
	if !strings.EqualFold(fs, "FAT32") && !strings.EqualFold(fs, "exFAT") {
		return nil
	}
	rounding := "10 milliseconds"
	if strings.EqualFold(fs, "FAT32") {
		rounding = "2 seconds"
	}
	issues := []interact.Issue{{
		Status: interact.StatusWarn, Code: interact.CodeRestoreTimesRounded,
		Text:   fmt.Sprintf("The destination is a %s drive: it keeps the times of the restored files only to %s and has no change time.", fs, rounding),
		Remedy: "The restore still checks every file's checksum. Restore to an NTFS drive to keep the times exactly.",
	}}
	if !strings.EqualFold(fs, "FAT32") {
		return issues
	}
	for _, item := range items {
		if item.Err == nil && item.TotalSizeBytes >= fat32Limit {
			issues = append(issues, interact.Issue{
				Status: interact.StatusWarn, Code: interact.CodeRestoreFileTooLarge,
				Text:   fmt.Sprintf("%s may hold a file of 4 GiB or more, which a FAT32 drive can't store.", item.Entry.DirectoryName),
				Remedy: "Once the keys are unlocked, the restore checks this before it writes. Restore to an NTFS or exFAT drive to be sure.",
			})
		}
	}
	return issues
}

// checkFAT32Sizes refuses a restore point with a file of 4 GiB or more,
// which a FAT32 destination can't store: it would fail in the middle of the
// restore.
func checkFAT32Sizes(m *manifest.Manifest) error {
	for _, e := range m.Entries {
		if e.Type == manifest.TypeFile && e.Size >= fat32Limit {
			return problem.Errorf("%s is %s, too large for the FAT32 drive of the destination, which stores files smaller than 4 GiB only.", problem.Path(e.Path), fsx.FormatBytesBinary(uint64(e.Size))).WithRemedy("Restore to an NTFS or exFAT drive.")
		}
	}
	return nil
}
