//go:build windows

package winfsp

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dispatcherThreads is how many requests are answered at once. A read can
// wait for the network, and must not hold up the others.
const dispatcherThreads = 16

// Drive is a mounted FS.
type Drive struct {
	fs     FS
	lib    *library
	handle uintptr // FSP_FILE_SYSTEM*
	letter string
	sd     *windows.SECURITY_DESCRIPTOR
	stop   sync.Once
	pin    runtime.Pinner

	mu   sync.Mutex
	open map[uint64]int // open handles of files by node ID

	// Lost is closed when the drive ended by itself, for example because
	// WinFsp was removed.
	Lost     chan struct{}
	lostOnce sync.Once
	closing  atomic.Bool
}

// drives finds the Drive of a callback by its FSP_FILE_SYSTEM*.
var drives sync.Map

// Mount shows fs as the drive letter, such as "P:". Only the current Windows
// user can read it.
func Mount(fs FS, letter string) (*Drive, error) {
	lib, err := load()
	if err != nil {
		return nil, err
	}
	// WinFsp doesn't refuse a taken letter in every session: its drive would
	// hide the other one, even C:.
	if taken, err := letterTaken(letter); err != nil {
		return nil, err
	} else if taken {
		return nil, ErrLetterTaken
	}
	sd, err := ownerReadsOnly()
	if err != nil {
		return nil, err
	}
	d := &Drive{fs: fs, lib: lib, letter: letter, sd: sd, open: map[uint64]int{}, Lost: make(chan struct{})}

	params := volumeParams{
		SectorSize:               4096,
		SectorsPerAllocationUnit: 1,
		MaxComponentLength:       255,
		VolumeSerialNumber:       0x4D53_0001,
		FileInfoTimeout:          infinite, // nothing on the drive ever changes
		Flags:                    flagCasePreservedNames | flagUnicodeOnDisk | flagPersistentAcls | flagReadOnlyVolume | flagFlushAndPurgeOnCleanup,
	}
	params.Version = uint16(unsafe.Sizeof(params))
	copy(params.FileSystemName[:], windows.StringToUTF16("MountSafe"))

	device, err := windows.UTF16PtrFromString("WinFsp.Disk")
	if err != nil {
		return nil, err
	}
	mountPoint, err := windows.UTF16PtrFromString(letter)
	if err != nil {
		return nil, err
	}
	ops := callbacks()
	d.pin.Pin(ops) // WinFsp keeps the pointer
	if status, _, _ := syscall.SyscallN(lib.create, uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&params)), uintptr(unsafe.Pointer(ops)), uintptr(unsafe.Pointer(&d.handle))); uint32(status) != statusSuccess {
		d.pin.Unpin()
		return nil, fmt.Errorf("WinFsp can't create the drive: %w", windows.NTStatus(status))
	}
	drives.Store(d.handle, d)
	if status, _, _ := syscall.SyscallN(lib.setMountPoint, d.handle, uintptr(unsafe.Pointer(mountPoint))); uint32(status) != statusSuccess {
		d.release()
		if uint32(status) == statusObjectNameTaken {
			return nil, ErrLetterTaken
		}
		return nil, fmt.Errorf("the drive letter %s can't be used: %w", letter, windows.NTStatus(status))
	}
	if status, _, _ := syscall.SyscallN(lib.start, d.handle, dispatcherThreads); uint32(status) != statusSuccess {
		d.release()
		return nil, fmt.Errorf("WinFsp can't start the drive: %w", windows.NTStatus(status))
	}
	return d, nil
}

// ErrLetterTaken says that another drive has the letter.
var ErrLetterTaken = errors.New("the drive letter is in use")

// letterTaken says whether a drive has the letter, such as "P:".
func letterTaken(letter string) (bool, error) {
	if len(letter) != 2 || letter[0] < 'A' || letter[0] > 'Z' || letter[1] != ':' {
		return false, fmt.Errorf("%q is no drive letter", letter)
	}
	used, err := windows.GetLogicalDrives()
	if err != nil {
		return false, fmt.Errorf("Windows doesn't name the drives: %w", err)
	}
	return used&(1<<(letter[0]-'A')) != 0, nil
}

// Letter is the letter with its colon, such as "P:".
func (d *Drive) Letter() string { return d.letter }

// Close removes the drive. Programs that still have files open on it get
// errors from then on. It returns when no request runs any more.
func (d *Drive) Close() {
	d.stop.Do(func() {
		d.closing.Store(true)
		syscall.SyscallN(d.lib.stop, d.handle) //nolint:errcheck // returns nothing
		d.release()
	})
}

func (d *Drive) release() {
	drives.Delete(d.handle)                  // first, as the next drive may get the same handle
	syscall.SyscallN(d.lib.remove, d.handle) //nolint:errcheck // returns nothing
	d.pin.Unpin()
}

// OpenFiles returns the paths of the files programs have open.
func (d *Drive) OpenFiles() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	paths := make([]string, 0, len(d.open))
	for id := range d.open {
		paths = append(paths, d.fs.ByID(id).Path())
	}
	return paths
}

func (d *Drive) opened(n Node) {
	d.mu.Lock()
	d.open[n.ID()]++
	d.mu.Unlock()
}

func (d *Drive) cleaned(n Node) {
	d.mu.Lock()
	if d.open[n.ID()]--; d.open[n.ID()] <= 0 {
		delete(d.open, n.ID())
	}
	d.mu.Unlock()
}

// ownerReadsOnly is the security descriptor of everything on the drive: the
// current user may read and run, nobody may do anything else.
func ownerReadsOnly() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("Windows doesn't name the current user: %w", err)
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "G:" + sid + "D:P(A;;0x1200a9;;;" + sid + ")")
	if err != nil {
		return nil, fmt.Errorf("Windows can't restrict the drive to the current user: %w", err)
	}
	return sd, nil
}
