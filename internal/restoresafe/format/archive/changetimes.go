package archive

import (
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fullDirInfo mirrors the fixed part of the Windows FILE_FULL_DIR_INFO
// structure; the name follows it.
type fullDirInfo struct {
	NextEntryOffset uint32
	FileIndex       uint32
	fileTimes       [3]int64 // creation, last access, last write
	ChangeTime      int64
	EndOfFile       int64
	AllocationSize  int64
	FileAttributes  uint32
	FileNameLength  uint32 // in bytes
	EaSize          uint32
}

// fullDirNameOffset is where the name starts, without the padding Go adds at
// the end of fullDirInfo.
const fullDirNameOffset = unsafe.Offsetof(fullDirInfo{}.EaSize) + unsafe.Sizeof(fullDirInfo{}.EaSize)

// listBufferSize is what one call of a listing returns at most; 64 KB is
// also the most an SMB server has to support.
const listBufferSize = 64 * 1024

// addChangedIn adds to changed the paths of the entries of dir whose change
// time is at or after since. os.ReadDir reads that time but doesn't pass it
// on, and asking for it file by file would take a round trip each on a
// network drive. What can't be listed is left out.
func addChangedIn(dir string, since time.Time, changed map[string]bool) {
	p, err := windows.UTF16PtrFromString(extendedPath(dir))
	if err != nil {
		return
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	sinceNano := since.UnixNano()
	buf := make([]uint64, listBufferSize/8) // aligned as the structure needs it
	base := unsafe.Pointer(&buf[0])
	for windows.GetFileInformationByHandleEx(h, windows.FileFullDirectoryInfo, (*byte)(base), listBufferSize) == nil {
		for offset := uintptr(0); ; {
			info := (*fullDirInfo)(unsafe.Add(base, offset))
			if filetimeToUnixNano(info.ChangeTime) >= sinceNano {
				name := unsafe.Slice((*uint16)(unsafe.Add(base, offset+fullDirNameOffset)), info.FileNameLength/2)
				changed[filepath.Join(dir, windows.UTF16ToString(name))] = true
			}
			if info.NextEntryOffset == 0 {
				break
			}
			offset += uintptr(info.NextEntryOffset)
		}
	}
}
