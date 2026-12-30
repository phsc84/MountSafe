package archive

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

// SourceMeasure is the size of the regular files BuildTar would back up
// from a source directory.
type SourceMeasure struct {
	// Total counts all of them: what a full backup stores.
	Total int64
	// Files is their number.
	Files int
	// Changed counts those whose last-write, creation or change time is at
	// or after the time given to MeasureSource: an estimate of what a
	// differential stores. It misses files in a folder that was moved or
	// renamed (they keep their times but have a new path), and on FAT and
	// exFAT, which have no change time, also files that were moved or renamed
	// themselves or got old times.
	Changed int64
	// Kept holds, for each folder below the source with files that Changed
	// leaves out, their size, by its manifest path; nil with a zero since.
	// NewFolders tells from it what Changed misses.
	Kept map[string]int64
	// LeftOut counts the links the backup leaves out, Other the sockets,
	// pipes and devices (core spec 6.4.1), BadNames the files and folders
	// whose names Windows can't restore (5.2.1).
	LeftOut  int
	Other    int
	BadNames int
	// Online counts the cloud files whose data is not on the device, and
	// OnlineBytes their size: the backup downloads them by reading them.
	Online      int
	OnlineBytes int64
}

// MeasureSource measures the files BuildTar would back up for opts,
// following the same exclude rules; entries that cannot be read are left
// out. With a zero since, Changed equals Total. It reads only directory
// listings, no file contents. The error is set when the source directory
// itself cannot be read.
func MeasureSource(opts BuildOptions, since time.Time) (SourceMeasure, error) {
	var m SourceMeasure
	srcDir := resolveRoot(filepath.Clean(opts.SourceDir))
	if _, err := os.Stat(srcDir); err != nil {
		return m, err
	}
	excludes := normalizeExcludes(srcDir, opts.ExcludeDirs)
	sinceNano := since.UnixNano()
	// Copies on some network drives keep the old creation time too: only the
	// change time tells that they are new (2.4.0 SF-91).
	changed := make(map[string]bool)
	list := func(dir string) {
		if !since.IsZero() {
			addChangedIn(dir, since, changed)
		}
	}
	list(srcDir)
	if !since.IsZero() {
		m.Kept = make(map[string]int64)
	}
	_ = walk(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == srcDir {
			return nil
		}
		rel, relErr := filepath.Rel(srcDir, path)
		if relErr != nil {
			return nil
		}
		if isExcluded(path, excludes) || opts.Exclude.Match(filepath.ToSlash(rel), isWalkedDir(d)) {
			return skipDirOrNil(d)
		}
		if manifest.CheckWindowsName(filepath.ToSlash(rel)) != nil {
			m.BadNames++
			return skipDirOrNil(d)
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		kind, err := kindAt(path, d, info)
		switch {
		case err != nil:
			return nil
		case kind == kindDir:
			list(path)
			return nil
		case kind == kindLink:
			m.LeftOut++
			return nil
		case kind != kindFile:
			m.Other++
			return nil
		}
		if attributesOf(info)&attrRecallOnDataAccess != 0 {
			m.Online++
			m.OnlineBytes += info.Size()
		}
		m.Files++
		m.Total += info.Size()
		if since.IsZero() || newestTime(info) >= sinceNano || changed[path] {
			m.Changed += info.Size()
		} else if dir := filepath.Dir(rel); dir != "." {
			m.Kept[filepath.ToSlash(dir)] += info.Size()
		}
		return nil
	})
	return m, nil
}

// NewFolders returns the size of the files in kept (SourceMeasure.Kept) whose
// folder is not in base, the manifest of the full backup: it was moved or
// renamed since, so the differential stores its files again.
func NewFolders(kept map[string]int64, base *manifest.Manifest) int64 {
	known := make(map[string]bool)
	for i := range base.Entries {
		if e := &base.Entries[i]; e.Type == manifest.TypeDir {
			known[e.Path] = true
		}
	}
	var size int64
	for dir, bytes := range kept {
		if !known[dir] {
			size += bytes
		}
	}
	return size
}

// newestTime returns the later of a file's last-write and creation time, in
// nanoseconds since 1970.
func newestTime(info fs.FileInfo) int64 {
	t := info.ModTime().UnixNano()
	if attr, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		t = max(t, attr.CreationTime.Nanoseconds())
	}
	return t
}
