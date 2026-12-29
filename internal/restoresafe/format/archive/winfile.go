// Package archive produces and consumes the TAR stream inside a backup set's
// data section, together with the manifest entries that describe it.
package archive

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"

	"golang.org/x/sys/windows"
)

// fileBasicInfo mirrors the Windows FILE_BASIC_INFO structure.
type fileBasicInfo struct {
	CreationTime   int64
	LastAccessTime int64
	LastWriteTime  int64
	ChangeTime     int64
	FileAttributes uint32
	_              uint32 // padding to 8-byte alignment
}

// basicInfo is the metadata RestoreSafe records per entry. Times are UTC
// nanoseconds since the Unix epoch.
type basicInfo struct {
	CreationTime int64
	ModTime      int64
	ChangeTime   int64
	Attributes   uint32 // restorable subset (manifest.AttrMask)
}

// filetimeEpochDelta is the number of 100 ns intervals between 1601-01-01
// (FILETIME epoch) and 1970-01-01 (Unix epoch).
const filetimeEpochDelta = 116444736000000000

// filetimeToUnixNano returns ft as nanoseconds since 1970. Times before 1677
// and after 2262, which some programs write by mistake, don't fit; they come
// out as another time, from which unixNanoToFiletime finds them again.
func filetimeToUnixNano(ft int64) int64 {
	if ft == 0 {
		return 0
	}
	return (ft - filetimeEpochDelta) * 100
}

// unixNanoToFiletime is the reverse of filetimeToUnixNano. Every time is a
// multiple of 100 ns. One that didn't fit is off by 2^64, and so has a
// remainder that tells in which direction (2.4.0 SF-61).
func unixNanoToFiletime(ns int64) windows.Filetime {
	if ns == 0 {
		return windows.Filetime{}
	}
	ft := ns/100 + filetimeEpochDelta
	switch (ns%100 + 100) % 100 {
	case 16: // before 1677: 2^64 too much
		ft = filetimeEpochDelta - int64(uint64(-ns)/100)
	case 84: // after 2262: 2^64 too little
		ft = filetimeEpochDelta + int64(uint64(ns)/100)
	}
	return windows.Filetime{LowDateTime: uint32(ft), HighDateTime: uint32(ft >> 32)}
}

func basicInfoFromHandle(h windows.Handle) (basicInfo, error) {
	var fbi fileBasicInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&fbi)), uint32(unsafe.Sizeof(fbi))); err != nil {
		return basicInfo{}, err
	}
	return basicInfo{
		CreationTime: filetimeToUnixNano(fbi.CreationTime),
		ModTime:      filetimeToUnixNano(fbi.LastWriteTime),
		ChangeTime:   filetimeToUnixNano(fbi.ChangeTime),
		Attributes:   fbi.FileAttributes & manifest.AttrMask,
	}, nil
}

// statBasic reads the metadata of a file or directory without opening it for
// reading, so it works for files locked by other processes.
func statBasic(path string) (basicInfo, error) {
	h, err := openForAttributes(path, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return basicInfo{}, err
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	return basicInfoFromHandle(h)
}

// statFile reads the size and the metadata of a file as statBasic does.
func statFile(path string) (int64, basicInfo, error) {
	h, err := openForAttributes(path, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return 0, basicInfo{}, err
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return 0, basicInfo{}, err
	}
	meta, err := basicInfoFromHandle(h)
	return int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow), meta, err
}

func openForAttributes(path string, access uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(extendedPath(path))
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(
		p,
		access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
}

// setTimes sets creation and last-write time of a file or directory. The last
// access time is left to the file system.
func setTimes(path string, creation, modTime int64) error {
	h, err := openForAttributes(path, windows.FILE_WRITE_ATTRIBUTES)
	if err != nil {
		return problem.Errorf("The times of %s can't be set: %w.", problem.Path(path), err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	return setHandleTimes(h, path, creation, modTime)
}

// setHandleTimes sets creation and last-write time through h, an open handle
// of path with the right to write attributes; path names it in the error. A
// creation time of 0 means that the source had none. A modTime of 0 is
// 1970-01-01: every file has a last-write time, and archives made to be
// reproducible carry this one.
func setHandleTimes(h windows.Handle, path string, creation, modTime int64) error {
	var ctime *windows.Filetime
	if creation != 0 {
		ft := unixNanoToFiletime(creation)
		ctime = &ft
	}
	wtime := unixNanoToFiletime(modTime)
	if modTime == 0 {
		wtime = windows.NsecToFiletime(0)
	}
	if err := windows.SetFileTime(h, ctime, nil, &wtime); err != nil {
		return problem.Errorf("The times of %s can't be set: %w.", problem.Path(path), err)
	}
	return nil
}

// setAttributes applies the restorable attribute bits. Attributes outside
// manifest.AttrMask are never set.
func setAttributes(path string, attrs uint32) error {
	attrs &= manifest.AttrMask
	if attrs == 0 {
		return nil
	}
	p, err := windows.UTF16PtrFromString(extendedPath(path))
	if err != nil {
		return err
	}
	current, err := windows.GetFileAttributes(p)
	if err != nil {
		return problem.Errorf("The attributes of %s can't be read: %w.", problem.Path(path), err)
	}
	if err := windows.SetFileAttributes(p, current|attrs); err != nil {
		return problem.Errorf("The attributes of %s can't be set: %w.", problem.Path(path), err)
	}
	return nil
}

// openSource opens a file to back up for reading. os.Open asks for backup
// semantics, and with them a process that holds the backup privilege (an
// elevated administrator) passes the share-mode check: it would read files
// that other programs hold locked, possibly while they are being written.
// openSource asks for none, so a locked file is unreadable whether
// RestoreSafe runs elevated or not, and on_unreadable_file decides
// (refactoring 2.0 RF-59). The share mode is that of os.Open.
func openSource(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(extendedPath(path))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// openForWriting reports whether another program has the file at path open
// and may write to it: Windows then refuses to open it for a reader that
// allows no writers. Without backup semantics, as in openSource, which would
// pass that check. When Windows gives no answer, it counts as open: reading
// the file then says what is wrong (2.4.0 SF-62).
func openForWriting(path string) bool {
	p, err := windows.UTF16PtrFromString(extendedPath(path))
	if err != nil {
		return true
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_DATA, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return true
	}
	windows.CloseHandle(h) //nolint:errcheck
	return false
}

// extendedPath adds the \\?\ prefix to a long absolute path, as os.Open
// does, so CreateFile opens it even where Windows' long-path support is off.
// Paths shorter than 248 characters are left as they are.
func extendedPath(path string) string {
	if len(path) < 248 || !filepath.IsAbs(path) || strings.HasPrefix(path, `\\?\`) {
		return path
	}
	path = filepath.Clean(path)
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}

// checkNotReparsePoint refuses a folder of the restore destination that is a
// reparse point (a junction or a symbolic link): another process could swap
// a folder RestoreSafe created for one, to send the restored files
// elsewhere. GetFileAttributes does not follow the last path element.
func checkNotReparsePoint(dir string) error {
	p, err := windows.UTF16PtrFromString(extendedPath(dir))
	if err != nil {
		return err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return problem.Errorf("The restore folder %s can't be checked: %w.", problem.Path(dir), err).WithRemedy("Check that you may read the restore destination.")
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return problem.Errorf("The restore folder %s is a link to another place (a junction or symbolic link).", problem.Path(dir)).WithRemedy("Restore into a normal folder, and check which program changed this one.")
	}
	return nil
}
