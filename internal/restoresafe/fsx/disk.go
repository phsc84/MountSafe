//go:build windows

package fsx

import (
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"

	"golang.org/x/sys/windows"
)

// QueryDiskSpace returns the free bytes available to this user and the total
// size of the filesystem containing path.
func QueryDiskSpace(path string) (free, total uint64, err error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, problem.Errorf("Windows doesn't allow the path %s.", problem.Path(path)).WithCause(err)
	}

	var totalNumberOfFreeBytes uint64
	err = windows.GetDiskFreeSpaceEx(pathPtr, &free, &total, &totalNumberOfFreeBytes)
	if err != nil {
		return 0, 0, problem.Errorf("The free space of %s can't be read: %w.", problem.Path(path), err).WithRemedy("Check that the drive is connected and that you may read it.")
	}
	return free, total, nil
}

// FileSystemName returns the name of the file system that holds path, as
// Windows reports it: "NTFS", "ReFS", "FAT32", "exFAT", or that of a network
// share's server. path must exist. The drive it leads to counts: Windows
// names the local drive for a symbolic link to a network folder.
func FileSystemName(path string) (string, error) {
	root, err := volumeRoot(path)
	if err != nil {
		return "", problem.Errorf("The drive of %s can't be read: %w.", problem.Path(path), err)
	}
	name := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, nil, &name[0], uint32(len(name))); err != nil {
		return "", problem.Errorf("The drive of %s can't be read: %w.", problem.Path(path), err)
	}
	return windows.UTF16ToString(name), nil
}

// volumeRoot returns the root of the drive or share that path, which exists,
// leads to, ending in \ and NUL.
func volumeRoot(path string) ([]uint16, error) {
	p, err := windows.UTF16PtrFromString(FinalPath(path))
	if err != nil {
		return nil, err
	}
	root := make([]uint16, windows.MAX_LONG_PATH)
	if err := windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return nil, err
	}
	return root, nil
}

// FreeSpace is the free space of a file system, read once: a plan, its
// checks and its report show the same number. Err is set when it can't be
// read.
type FreeSpace struct {
	Bytes uint64
	Err   error
}

// ReadFreeSpace reads the free space of the file system containing path.
func ReadFreeSpace(path string) FreeSpace {
	free, _, err := QueryDiskSpace(path)
	return FreeSpace{Bytes: free, Err: err}
}

// Known returns the free bytes, or -1 when they are unknown.
func (f FreeSpace) Known() int64 {
	if f.Err != nil {
		return -1
	}
	return int64(f.Bytes)
}
