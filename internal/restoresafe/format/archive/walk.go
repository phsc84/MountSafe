package archive

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
)

// What the walk records of each entry (core spec 6.4.1): it classifies an
// entry by its attributes and, for a reparse point, its tag, not by what os
// reports as regular. Go reports every reparse tag it doesn't know as
// irregular, also the cloud files of OneDrive and iCloud, which hold the
// user's data; Windows disguises them as plain files for RestoreSafe today,
// but the walk doesn't depend on it.

// entryKind says how the walk handles an entry.
type entryKind int

const (
	// kindFile and kindDir hold data: they are recorded, a directory is
	// walked.
	kindFile entryKind = iota
	kindDir
	// kindLink is a name surrogate (symbolic link, junction, mount point) or
	// an app alias: left out, never followed, counted and logged.
	kindLink
	// kindOther is a socket, pipe, device or other non-file: left out,
	// counted and logged with a warning.
	kindOther
)

// The words that name, for the log, why the walk left an entry out.
const (
	linkWords  = "link"
	otherWords = "not a file or folder"
	// badNameWords: Windows can't restore its name.
	badNameWords = "name Windows can't restore"
	// sameNameWords: another entry in its folder has the same name but for
	// case.
	sameNameWords = "another name in its folder differs only in case"
)

const (
	// reparseTagNameSurrogate is the bit IsReparseTagNameSurrogate tests:
	// the reparse point names another file or folder.
	reparseTagNameSurrogate = 0x20000000
	// attrRecallOnDataAccess marks a cloud file whose data is not on the
	// device: reading it downloads it.
	attrRecallOnDataAccess = 0x00400000
)

// Reparse tags of entries that hold no data and can't be opened, although
// they are no name surrogates (2.4.0 SF-99).
const (
	// reparseTagAppExecLink is an app alias, such as python.exe in
	// %LOCALAPPDATA%\Microsoft\WindowsApps: it leads to the program of an app.
	reparseTagAppExecLink = 0x8000001B
	// The socket files of Windows and WSL, and WSL's pipes and devices.
	reparseTagUnixSocket  = 0x80000023
	reparseTagWSLPipe     = 0x80000024
	reparseTagWSLCharDev  = 0x80000025
	reparseTagWSLBlockDev = 0x80000026
)

// holdsNoData reports whether tag is one of a socket, pipe or device.
func holdsNoData(tag uint32) bool {
	switch tag {
	case reparseTagUnixSocket, reparseTagWSLPipe, reparseTagWSLCharDev, reparseTagWSLBlockDev:
		return true
	}
	return false
}

// kindOf classifies an entry from its attributes and its reparse tag (0
// without reparse point); regular is whether os reports a regular file.
func kindOf(attrs, tag uint32, regular bool) entryKind {
	reparse := attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	switch {
	case reparse && tag&reparseTagNameSurrogate != 0:
		return kindLink
	case attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
		return kindDir
	case reparse && tag == reparseTagAppExecLink:
		return kindLink
	case reparse && holdsNoData(tag):
		return kindOther
	case reparse || regular:
		return kindFile
	}
	return kindOther
}

// fileAttributeTagInfo mirrors FILE_ATTRIBUTE_TAG_INFO.
type fileAttributeTagInfo struct {
	FileAttributes uint32
	ReparseTag     uint32
}

// reparseTag reads the reparse tag of path without following it and
// without reading its data, so a cloud file is not downloaded.
func reparseTag(path string) (uint32, error) {
	h, err := openForAttributes(path, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	var info fileAttributeTagInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return 0, err
	}
	return info.ReparseTag, nil
}

// attributesOf returns the Windows attributes of an entry the walk listed.
func attributesOf(info fs.FileInfo) uint32 {
	if a, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return a.FileAttributes
	}
	if info.IsDir() {
		return windows.FILE_ATTRIBUTE_DIRECTORY
	}
	return 0
}

// classify classifies the entry at path the walk listed with info. The tag
// is read only for a reparse point; an error reading it makes the entry
// unreadable.
func classify(path string, info fs.FileInfo) (entryKind, error) {
	attrs := attributesOf(info)
	var tag uint32
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		var err error
		if tag, err = reparseTag(path); err != nil {
			return kindOther, err
		}
	}
	return kindOf(attrs, tag, info.Mode().IsRegular()), nil
}

// irregular is an entry with a reparse point that fs reports as irregular,
// classified once. Otherwise a tag that can't be read for a moment could
// make the walk record a folder but not descend into it, and the backup
// would lack its files without a word.
type irregular struct {
	fs.DirEntry
	kind entryKind
	err  error
}

// classified returns d as the walk passes it on: an irregular entry with its
// kind.
func classified(path string, d fs.DirEntry) fs.DirEntry {
	if d.IsDir() || d.Type()&fs.ModeIrregular == 0 {
		return d
	}
	info, err := d.Info()
	if err != nil {
		return irregular{d, kindOther, err}
	}
	kind, err := classifyFn(path, info)
	return irregular{d, kind, err}
}

// classifyFn is classify; tests replace it.
var classifyFn = classify

// kindAt is the kind of the entry d of the walk.
func kindAt(path string, d fs.DirEntry, info fs.FileInfo) (entryKind, error) {
	if i, ok := d.(irregular); ok {
		return i.kind, i.err
	}
	return classifyFn(path, info)
}

// isWalkedDir reports whether the walk descends into d: a directory, also
// one whose reparse point holds data, which fs reports as irregular.
func isWalkedDir(d fs.DirEntry) bool {
	if d == nil {
		return false
	}
	i, ok := d.(irregular)
	return d.IsDir() || (ok && i.err == nil && i.kind == kindDir)
}

// walk is filepath.WalkDir, except that it also descends into a directory
// whose reparse point holds data (isWalkedDir); like WalkDir, it follows no
// link below root; root itself may be one that resolveRoot couldn't resolve.
// The code follows filepath.WalkDir, with isWalkedDir for d.IsDir.
func walk(root string, fn fs.WalkDirFunc) error {
	info, err := os.Stat(root)
	if err != nil {
		err = fn(root, nil, err)
	} else {
		err = walkDir(root, fs.FileInfoToDirEntry(info), fn)
	}
	if err == filepath.SkipDir || err == filepath.SkipAll {
		return nil
	}
	return err
}

func walkDir(path string, d fs.DirEntry, fn fs.WalkDirFunc) error {
	d = classified(path, d)
	dir := isWalkedDir(d)
	if err := fn(path, d, nil); err != nil || !dir {
		if err == filepath.SkipDir && dir {
			err = nil // the directory is skipped
		}
		return err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		// A second call reports the error of the listing.
		if err = fn(path, d, err); err != nil {
			if err == filepath.SkipDir {
				err = nil
			}
			return err
		}
	}
	for _, e := range entries {
		if err := walkDir(filepath.Join(path, e.Name()), e, fn); err != nil {
			if err == filepath.SkipDir {
				break
			}
			return err
		}
	}
	return nil
}

// skipDirOrNil returns filepath.SkipDir for an entry the walk would descend
// into, so that it doesn't; nil for any other entry, for which SkipDir
// would skip the rest of its directory.
func skipDirOrNil(d fs.DirEntry) error {
	if isWalkedDir(d) {
		return filepath.SkipDir
	}
	return nil
}

// resolveRoot returns the folder a source directory stands for: itself,
// or, when it is a junction, symbolic link or mount point (a redirected
// Documents folder), its target, resolved once (core spec 6.4.1). The walk
// follows no link, so without this a linked source would be backed up
// empty. A path that can't be resolved, as on some virtual drives, whose
// final paths Windows doesn't know, is returned as it is.
func resolveRoot(dir string) string {
	if fi, err := os.Lstat(dir); err != nil || fi.IsDir() {
		return dir
	}
	if target, ok := resolvePath(dir); ok {
		return target
	}
	return dir
}

// resolvePath is fsx.ResolvePath; tests replace it.
var resolvePath = fsx.ResolvePath
