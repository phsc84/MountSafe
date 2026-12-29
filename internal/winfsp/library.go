//go:build windows

package winfsp

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The oldest WinFsp MountSafe works with: 2.2 fixes several vulnerabilities
// (spec 6).
const (
	MinMajor = 2
	MinMinor = 2
)

// ErrMissing says that WinFsp isn't installed.
var ErrMissing = errors.New("WinFsp isn't installed")

// ErrOutdated is an installed WinFsp that is older than 2.2.
type ErrOutdated struct{ Major, Minor int }

func (e *ErrOutdated) Error() string {
	return fmt.Sprintf("WinFsp %d.%d is installed, %d.%d or newer is needed", e.Major, e.Minor, MinMajor, MinMinor)
}

// library holds the functions of winfsp-x64.dll.
type library struct {
	create, remove, setMountPoint, start, stop, addDirInfo uintptr
}

var (
	loadMu sync.Mutex
	loaded *library
)

// installDir asks the registry where WinFsp is installed; tests replace it.
var installDir = func() (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\WinFsp`, registry.QUERY_VALUE|registry.WOW64_32KEY)
	if err != nil {
		return "", err
	}
	defer k.Close() //nolint:errcheck
	dir, _, err := k.GetStringValue("InstallDir")
	return dir, err
}

// Check reports whether a usable WinFsp is installed: ErrMissing,
// *ErrOutdated, or the reason why it can't be loaded.
func Check() error {
	_, err := load()
	return err
}

// load loads the DLL from the folder WinFsp is installed in, and from
// nowhere else. A failure isn't remembered, so installing WinFsp while the
// program runs is enough.
func load() (*library, error) {
	loadMu.Lock()
	defer loadMu.Unlock()
	if loaded != nil {
		return loaded, nil
	}
	dir, err := installDir()
	if errors.Is(err, registry.ErrNotExist) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, fmt.Errorf("the registry doesn't say where WinFsp is: %w", err)
	}
	if !filepath.IsAbs(dir) {
		return nil, ErrMissing
	}
	dll, err := windows.LoadLibraryEx(filepath.Join(dir, "bin", "winfsp-x64.dll"), 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if errors.Is(err, windows.ERROR_MOD_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, fmt.Errorf("WinFsp can't be loaded: %w", err)
	}
	lib, err := functions(dll)
	if err != nil {
		// Else the user couldn't replace the DLL with a newer one, and this
		// program would go on seeing the old one.
		windows.FreeLibrary(dll) //nolint:errcheck
		return nil, err
	}
	loaded = lib
	return lib, nil
}

// functions finds what MountSafe calls in the DLL, if its version will do.
func functions(dll windows.Handle) (*library, error) {
	version, err := windows.GetProcAddress(dll, "FspVersion")
	if err != nil {
		return nil, fmt.Errorf("WinFsp can't be used: %w", err)
	}
	var v uint32
	if status, _, _ := syscall.SyscallN(version, uintptr(unsafe.Pointer(&v))); uint32(status) != statusSuccess {
		return nil, fmt.Errorf("WinFsp doesn't tell its version: %w", windows.NTStatus(status))
	}
	if err := checkVersion(v); err != nil {
		return nil, err
	}
	lib := &library{}
	for _, f := range []struct {
		name string
		to   *uintptr
	}{
		{"FspFileSystemCreate", &lib.create},
		{"FspFileSystemDelete", &lib.remove},
		{"FspFileSystemSetMountPoint", &lib.setMountPoint},
		{"FspFileSystemStartDispatcher", &lib.start},
		{"FspFileSystemStopDispatcher", &lib.stop},
		{"FspFileSystemAddDirInfo", &lib.addDirInfo},
	} {
		if *f.to, err = windows.GetProcAddress(dll, f.name); err != nil {
			return nil, fmt.Errorf("WinFsp can't be used: %w", err)
		}
	}
	return lib, nil
}

// checkVersion refuses a version older than MinMajor.MinMinor; v holds the
// major version in its upper half.
func checkVersion(v uint32) error {
	major, minor := int(v>>16), int(v&0xFFFF)
	if major < MinMajor || major == MinMajor && minor < MinMinor {
		return &ErrOutdated{Major: major, Minor: minor}
	}
	return nil
}
