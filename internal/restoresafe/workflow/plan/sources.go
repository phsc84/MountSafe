package plan

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// Source is one configured source directory, resolved and checked.
type Source struct {
	// Resolved is the absolute path.
	Resolved       string
	normalizedPath string // cached result of fsx.NormalizePathKey(Resolved)
	// BackupName is the directory name in the backup file names, with an
	// alias when several sources share a base name. ResolveSources always
	// sets it.
	BackupName string
	// Warning is set for an identical duplicate of an earlier source.
	Warning string
	// Skip is set for an identical duplicate; it is not backed up again.
	Skip bool
	// Note says how the folder overlaps another one (core spec 6.4.2): the
	// backup directory inside it is left out, or it lies inside another
	// source and is backed up there too. Information, not a problem.
	Note string
	// Nested is set when it lies inside another source (SOURCE_NESTED).
	Nested bool
	// Err is set when the directory cannot be backed up.
	Err error
}

// ResolveSources resolves the configured source directories (relative paths
// against exeDir), checks them, marks identical duplicates, notes how they
// overlap each other and backupDir, and assigns the backup names. Paths are
// compared as Windows resolves them, through junctions and without regard to
// case (core spec 6.4.2); backupDir "" skips its checks.
func ResolveSources(sourceDirectories []string, exeDir, backupDir string) []Source {
	result := make([]Source, 0, len(sourceDirectories))
	final := make([]string, 0, len(sourceDirectories))
	for _, src := range sourceDirectories {
		resolved := fsx.ResolveDir(src, exeDir)
		status := Source{Resolved: resolved}
		status.Err = fsx.ValidateSourceDirectory(resolved)
		if status.Err == nil {
			status.Err = checkSourceName(resolved)
		}
		f := resolved
		if status.Err == nil {
			f = fsx.FinalPath(resolved)
		}
		status.normalizedPath = fsx.NormalizePathKey(f)
		result = append(result, status)
		final = append(final, f)
	}
	markIdenticalSourceDuplicates(result, final)
	noteOverlaps(result, final, backupDir)
	assignSourceBackupNames(result)
	checkBackupNames(result)
	return result
}

// maxNameLength is how long Windows lets a file name be, in UTF-16 units.
const maxNameLength = 255

// checkBackupNames refuses the sources whose backup would fail only after
// the password was entered (2.4.0 SF-60): a restore couldn't create a folder
// of its name, or the names of its files would be too long.
func checkBackupNames(sources []Source) {
	for i := range sources {
		s := &sources[i]
		if s.Err != nil || s.Skip {
			continue
		}
		longest := naming.PartFileName("", naming.BackupEntry{DirectoryName: s.BackupName, ChainID: "ABC123", Date: "2026-01-31", DiffNumber: 1}, 1) + naming.TempSuffix
		if naming.ValidateBackupEntryName(s.BackupName) != nil {
			s.Err = problem.Errorf("Windows reserves the folder name %q for a device or changes it, so it can't be restored.", s.BackupName).WithRemedy("Rename the folder.")
		} else if n := len(utf16.Encode([]rune(longest))); n > maxNameLength {
			s.Err = problem.Errorf("The names of its backup files would have %d characters; Windows allows %d.", n, maxNameLength).WithRemedy("Give the folder a shorter name. If another source has the same name, the folders it lies in count, too.")
		}
	}
}

// checkSourceName refuses a source whose folder has no name a backup could
// have.
func checkSourceName(resolved string) error {
	if naming.DirectoryBaseName(resolved) != string(filepath.Separator) {
		return nil
	}
	return problem.New("This is a whole drive or network share, which has no folder name for its backup.").WithRemedy("Put the folders in it under source_directories in config.yaml.")
}

// markIdenticalSourceDuplicates marks the sources that repeat an earlier one;
// final are their final paths.
func markIdenticalSourceDuplicates(sources []Source, final []string) {
	seenByPath := make(map[string]int)
	for i := range sources {
		if sources[i].Err != nil {
			continue
		}

		pathKey := sources[i].normalizedPath
		if firstIndex, exists := seenByPath[pathKey]; exists && fsx.SameFolder(final[firstIndex], final[i]) {
			sources[i].Skip = true
			sources[i].Warning = fmt.Sprintf(fsx.SourceDuplicateWarningFmt, sources[firstIndex].Resolved)
			continue
		}

		seenByPath[pathKey] = i
	}
}

// noteOverlaps checks the sources that can be backed up against the backup
// directory and each other (core spec 6.4.2): a source inside the backup
// directory would back up the backups and is refused; the backup directory
// inside a source is left out of it; a source inside another is backed up
// twice. final are the final paths of sources.
func noteOverlaps(sources []Source, final []string, backupDir string) {
	backupFinal := ""
	if backupDir != "" {
		backupFinal = fsx.FinalPath(backupDir)
	}
	for i := range sources {
		s := &sources[i]
		if s.Err != nil || s.Skip {
			continue
		}
		if backupFinal != "" && fsx.IsWithin(final[i], backupFinal) {
			s.Err = problem.Errorf("The folder lies inside the backup directory %s: its backup would hold the backups.", problem.Path(backupDir)).WithRemedy("Remove it from source_directories in config.yaml, or choose another backup_directory.")
			continue
		}
		if backupFinal != "" && fsx.IsWithin(backupFinal, final[i]) {
			s.Note = fmt.Sprintf(backupDirInsideNote, problem.Path(backupDir))
		}
	}
	for i := range sources {
		s := &sources[i]
		if s.Err != nil || s.Skip {
			continue
		}
		for j, outer := range sources {
			if j == i || outer.Err != nil || outer.Skip || s.normalizedPath == outer.normalizedPath || !fsx.IsWithin(final[i], final[j]) {
				continue
			}
			s.Nested = true
			note := fmt.Sprintf(nestedNote, problem.Path(outer.Resolved))
			if s.Note != "" {
				note = s.Note + "; " + note
			}
			s.Note = note
			break
		}
	}
}

// The notes of noteOverlaps.
const (
	backupDirInsideNote = "the backup directory %s inside it is left out"
	nestedNote          = "it lies inside %s and is backed up there too"
)

func assignSourceBackupNames(sources []Source) {
	grouped := groupSourcesByBasename(sources)
	assignNamesByGroup(sources, grouped)
	fillMissingBackupNames(sources)
}

// groupSourcesByBasename maps each base directory name, in lower case, to the indices of the sources that share it.
// Windows takes "[Data]_…" and "[data]_…" as the same file, so names that differ only in case are the same name.
// A source that can't be backed up now, such as one on a drive that isn't connected, counts too: the other would
// lose its alias, and with it its backups, until it is back (2.4.0 SF-106). Repeated sources and whole drives,
// which get no backup, don't count.
func groupSourcesByBasename(sources []Source) map[string][]int {
	grouped := make(map[string][]int)
	unusable := make(map[string]bool) // by path
	for i, source := range sources {
		base := naming.DirectoryBaseName(source.Resolved)
		if source.Skip || base == string(filepath.Separator) || (source.Err != nil && unusable[source.normalizedPath]) {
			continue
		}
		unusable[source.normalizedPath] = source.Err != nil
		key := strings.ToLower(base)
		grouped[key] = append(grouped[key], i)
	}
	return grouped
}

// assignNamesByGroup assigns BackupNames from the grouped index map.
// Unique base names are used directly; duplicate base names get a path-alias suffix.
// Alias collisions mark both sources with an error, unless they have one.
func assignNamesByGroup(sources []Source, grouped map[string][]int) {
	for _, indices := range grouped {
		if len(indices) == 1 {
			sources[indices[0]].BackupName = naming.DirectoryBaseName(sources[indices[0]].Resolved)
			continue
		}

		aliasOwners := make(map[string]int)
		for _, index := range indices {
			pathAlias := sourceAliasFromFullPath(sources[index].Resolved)
			backupName := fmt.Sprintf("%s__from__%s", naming.DirectoryBaseName(sources[index].Resolved), pathAlias)
			sources[index].BackupName = backupName

			if ownerIndex, exists := aliasOwners[strings.ToLower(backupName)]; exists {
				ownerPath := sources[ownerIndex].Resolved
				currentPath := sources[index].Resolved
				err := problem.Errorf("%s and %s would both be backed up as %s.", problem.Path(ownerPath), problem.Path(currentPath), backupName).WithRemedy("Rename one of the two folders.")
				for _, s := range []*Source{&sources[ownerIndex], &sources[index]} {
					if s.Err == nil {
						s.Err = err
					}
				}
				continue
			}

			aliasOwners[strings.ToLower(backupName)] = index
		}
	}
}

// fillMissingBackupNames names the sources without a backup of their own: one
// that repeats another like that one, a whole drive after itself.
func fillMissingBackupNames(sources []Source) {
	nameByPath := make(map[string]string)
	for _, s := range sources {
		if s.BackupName != "" {
			nameByPath[s.normalizedPath] = s.BackupName
		}
	}
	for i := range sources {
		s := &sources[i]
		if s.BackupName == "" {
			s.BackupName = nameByPath[s.normalizedPath]
		}
		if s.BackupName == "" {
			s.BackupName = naming.DirectoryBaseName(s.Resolved)
		}
	}
}

// sourceAliasFromFullPath returns the alias of the absolute path: its volume
// and parent directories ("C_Users_Anna").
func sourceAliasFromFullPath(path string) string {
	cleaned := filepath.Clean(path)
	volumeName := filepath.VolumeName(cleaned)
	volume := strings.TrimSuffix(volumeName, ":")

	withoutVolume := strings.TrimPrefix(cleaned, volumeName)
	withoutVolume = strings.TrimLeft(withoutVolume, "\\/")

	rawSegments := strings.FieldsFunc(withoutVolume, func(r rune) bool {
		return r == '\\' || r == '/'
	})
	if len(rawSegments) > 0 {
		rawSegments = rawSegments[:len(rawSegments)-1]
	}

	parts := make([]string, 0, len(rawSegments)+1)
	if normalized := sanitizeAliasPart(volume); normalized != "" {
		parts = append(parts, normalized)
	}

	for _, segment := range rawSegments {
		if normalized := sanitizeAliasPart(segment); normalized != "" {
			parts = append(parts, normalized)
		}
	}

	return strings.Join(parts, "_")
}

func sanitizeAliasPart(part string) string {
	trimmed := strings.TrimSpace(part)
	if trimmed == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(trimmed))

	for _, r := range trimmed {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			for _, by := range []byte(string(r)) {
				fmt.Fprintf(&b, "~%02X~", by)
			}
		}
	}

	return b.String()
}
