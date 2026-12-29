package fsx

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32Memory                         = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx               = kernel32Memory.NewProc("GlobalMemoryStatusEx")
	procGetPhysicallyInstalledSystemMemory = kernel32Memory.NewProc("GetPhysicallyInstalledSystemMemory")
)

const gib = 1 << 30

// Memory is what this PC has, in bytes (KDF spec 4.4).
type Memory struct {
	// Installed is the memory built in; Total what Windows can use of it:
	// less by what the firmware and an integrated GPU reserve.
	Installed, Total uint64
	// Available is the physical memory free now, Commit what Windows can
	// promise now without growing the page file.
	Available, Commit uint64
}

// memoryStatusEx is MEMORYSTATUSEX.
type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

// QueryMemory returns the memory of this PC.
func QueryMemory() (Memory, error) {
	ms := memoryStatusEx{}
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r == 0 {
		return Memory{}, err
	}
	var installedKB uint64
	if r, _, _ := procGetPhysicallyInstalledSystemMemory.Call(uintptr(unsafe.Pointer(&installedKB))); r == 0 {
		installedKB = 0
	}
	return memoryOf(installedKB<<10, ms.TotalPhys, ms.AvailPhys, ms.AvailPageFile), nil
}

// memoryOf returns the Memory of the figures of Windows. Without the
// installed memory (0), it is the total rounded up to the next GiB.
func memoryOf(installed, total, available, commit uint64) Memory {
	if installed == 0 {
		installed = (total + gib - 1) / gib * gib
	}
	return Memory{Installed: installed, Total: total, Available: available, Commit: commit}
}

// ProbeCommit reports whether Windows can provide size bytes now, growing
// the page file if it has to. It gives them back at once: nothing is
// reserved for the caller.
func ProbeCommit(size uint64) bool {
	addr, err := windows.VirtualAlloc(0, uintptr(size), windows.MEM_RESERVE|windows.MEM_COMMIT, windows.PAGE_READWRITE)
	if err != nil {
		return false
	}
	windows.VirtualFree(addr, 0, windows.MEM_RELEASE) //nolint:errcheck
	return true
}
