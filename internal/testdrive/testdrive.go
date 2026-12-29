//go:build windows

// Package testdrive mounts drives for tests.
package testdrive

import (
	"errors"
	"os"
	"testing"

	"github.com/phsc84/mountsafe/internal/winfsp"

	"golang.org/x/sys/windows"
)

// Need skips a test on a machine without WinFsp, except where
// MOUNTSAFE_NEEDS_WINFSP says that it must be there.
func Need(t testing.TB) {
	t.Helper()
	if err := winfsp.Check(); err != nil {
		if os.Getenv("MOUNTSAFE_NEEDS_WINFSP") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
}

// Mount shows fs under a free letter, until the test ends. Tests of other
// packages run at the same time and look for letters from Y: down, so this
// looks from G: up. It stops before M:, where network drives often begin.
func Mount(t testing.TB, fs winfsp.FS) *winfsp.Drive {
	t.Helper()
	Need(t)
	used, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	for c := 'G'; c <= 'L'; c++ {
		if used&(1<<(c-'A')) != 0 {
			continue
		}
		d, err := winfsp.Mount(fs, string(c)+":")
		if errors.Is(err, winfsp.ErrLetterTaken) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	t.Skip("no free drive letter")
	return nil
}
