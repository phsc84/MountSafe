//go:build windows

// Package letter gives drive letters to tests, each to one test at a time.
package letter

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

// Reserve returns the first free letter from first to last, such as "P:",
// and keeps it until the test ends. Other processes run tests at the same
// time, and WinFsp doesn't refuse a taken letter everywhere, so a name of
// Windows stands for the letter. It is the name the drives of RestoreSafe's
// tests use too (internal/restoresafe/testutil/drive).
func Reserve(t testing.TB, first, last rune) string {
	t.Helper()
	step := rune(1)
	if first > last {
		step = -1
	}
	for c := first; c != last+step; c += step {
		if reserve(t, c) {
			return string(c) + ":"
		}
	}
	t.Skip("no free drive letter")
	return ""
}

func reserve(t testing.TB, c rune) bool {
	t.Helper()
	name, err := windows.UTF16PtrFromString("TestDrive-" + string(c))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateMutex(nil, false, name)
	if h == 0 {
		t.Fatal(err)
	}
	// Only now: a test that ended meanwhile has removed its drive.
	used, usedErr := windows.GetLogicalDrives()
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || usedErr != nil || used&(1<<(c-'A')) != 0 {
		windows.CloseHandle(h) //nolint:errcheck
		return false
	}
	t.Cleanup(func() { windows.CloseHandle(h) }) //nolint:errcheck
	return true
}
