package fsx

import (
	"errors"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procNtFlushBuffersFileEx = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtFlushBuffersFileEx")

// flushDataOnly is FLUSH_FLAGS_FILE_DATA_ONLY: Windows writes the data of
// the file, but neither its metadata nor the cache of the drive.
const flushDataOnly = 1

// Flusher brings files that were written into a folder from the memory of
// this PC to the drive, so that a power cut can't take their content.
type Flusher struct {
	dir string
	// together is set on NTFS and ReFS: File writes only the data, and
	// Finish does the rest once for all files, which takes much less time.
	together bool
}

// NewFlusher returns the Flusher for files below dir, which exists. The
// drive the path leads to counts: a symbolic link on this PC can lead to a
// network drive.
func NewFlusher(dir string) *Flusher {
	dir = FinalPath(dir)
	return newFlusher(dir, onNetwork(dir))
}

// newFlusher returns the Flusher for dir; network tells that it is on a
// network drive. There, each file is flushed completely, also when the
// server has NTFS: Windows sends what it holds of a file to the server after
// the file was closed, and nobody learns when the server no longer takes it.
func newFlusher(dir string, network bool) *Flusher {
	name, err := FileSystemName(dir)
	return &Flusher{dir: dir, together: !network && err == nil && (name == "NTFS" || name == "ReFS")}
}

// File flushes f, which is open for writing.
func (fl *Flusher) File(f *os.File) error {
	if fl.together {
		var status windows.IO_STATUS_BLOCK
		if r, _, _ := procNtFlushBuffersFileEx.Call(f.Fd(), flushDataOnly, 0, 0, uintptr(unsafe.Pointer(&status))); uint32(r) == 0 {
			return nil
		}
	}
	return flushed(f.Sync()) // a drive that is gone fails here, with a reason
}

// Finish completes the flushes of all files: it writes the journal of the
// file system and empties the cache of the drive.
func (fl *Flusher) Finish() error {
	if !fl.together {
		return nil
	}
	fail := func(err error) error { return &os.PathError{Op: "flush", Path: fl.dir, Err: err} }
	p, err := windows.UTF16PtrFromString(fl.dir)
	if err != nil {
		return fail(err)
	}
	// The right to write a file into the folder is enough.
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(p, windows.FILE_WRITE_DATA|windows.SYNCHRONIZE, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fail(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	if err := flushed(windows.FlushFileBuffers(h)); err != nil {
		return fail(err)
	}
	return nil
}

// Renamed brings the names of files to the drive that were just renamed;
// their content is there already. On NTFS and ReFS that is the journal. FAT
// and exFAT have none, and Windows writes their folders in any order: a power
// cut could undo a rename but not a deletion made after it. There, and on a
// network drive, flushing a file writes its name too.
func (fl *Flusher) Renamed(paths []string) error {
	if fl.together {
		return fl.Finish()
	}
	for _, p := range paths {
		if err := flushWhenFree(p, 500*time.Millisecond, 30*time.Second); err != nil {
			return err
		}
	}
	return nil
}

// flushWhenFree flushes the file at path. A virus scanner may hold a new
// file for a moment and allow no writers: then it tries again until timeout.
func flushWhenFree(path string, wait, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err == nil {
			return errors.Join(flushed(f.Sync()), f.Close())
		}
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil // a drive that lets nobody change a finished file
		}
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(wait)
	}
}

// flushed returns err, the result of a flush, unless the file system doesn't
// know flushes, as some virtual drives don't.
func flushed(err error) error {
	if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		return nil
	}
	return err
}

// onNetwork reports whether path, which exists, is on a network drive.
func onNetwork(path string) bool {
	root, err := volumeRoot(path)
	return err == nil && windows.GetDriveType(&root[0]) == windows.DRIVE_REMOTE
}
